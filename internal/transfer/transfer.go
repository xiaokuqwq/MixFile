package transfer

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/sharecode"
	"github.com/xiaokuqwq/MixFile/internal/store"
)

type TaskStatus string

const (
	TaskRunning   TaskStatus = "running"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCanceled  TaskStatus = "canceled"
)

type Task struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"` // "upload" | "download"
	FileName    string     `json:"file_name"`
	TotalBytes  int64      `json:"total_bytes"`
	DoneBytes   int64      `json:"done_bytes"`
	SpeedBPS    int64      `json:"speed_bps"`
	Status      TaskStatus `json:"status"`
	ShareCode   string     `json:"share_code,omitempty"`
	SavedPath   string     `json:"saved_path,omitempty"`
	DedupHit    bool       `json:"dedup_hit,omitempty"`
	Error       string     `json:"error,omitempty"`
	StartedAt   int64      `json:"started_at"`
	FinishedAt  int64      `json:"finished_at,omitempty"`
	cancel      context.CancelFunc
	doneAtomic  *atomic.Int64
}

type Manager struct {
	store *store.Store
	mu    sync.RWMutex
	tasks []*Task
}

func NewManager(st *store.Store) *Manager {
	return &Manager{store: st}
}

func (m *Manager) ListTasks() []Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Task, len(m.tasks))
	now := time.Now().UnixMilli()
	for i, t := range m.tasks {
		cp := *t
		cp.cancel = nil
		cp.doneAtomic = nil
		cp.DoneBytes = t.doneAtomic.Load()
		elapsed := now - t.StartedAt
		if t.FinishedAt > 0 {
			elapsed = t.FinishedAt - t.StartedAt
		}
		if elapsed > 0 && cp.DoneBytes > 0 {
			cp.SpeedBPS = cp.DoneBytes * 1000 / elapsed
		}
		out[i] = cp
	}
	return out
}

func (m *Manager) CancelTask(id string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.tasks {
		if t.ID == id && t.cancel != nil {
			t.cancel()
		}
	}
}

func (m *Manager) ClearCompleted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.tasks[:0]
	for _, t := range m.tasks {
		if t.Status == TaskRunning {
			kept = append(kept, t)
		}
	}
	m.tasks = kept
}

func (m *Manager) addTask(kind, fileName string, total int64, cancel context.CancelFunc) *Task {
	b, _ := crypto.RandomBytes(6)
	t := &Task{
		ID:         fmt.Sprintf("t_%x", b),
		Kind:       kind,
		FileName:   fileName,
		TotalBytes: total,
		Status:     TaskRunning,
		StartedAt:  time.Now().UnixMilli(),
		cancel:     cancel,
		doneAtomic: &atomic.Int64{},
	}
	m.mu.Lock()
	m.tasks = append([]*Task{t}, m.tasks...)
	if len(m.tasks) > 200 {
		m.tasks = m.tasks[:200]
	}
	m.mu.Unlock()
	return t
}

// UploadStream uploads a reader in parallel encrypted chunks with bounded memory (fixes Issue #16)
// and optional MD5 deduplication (Issue #61).
func (m *Manager) UploadStream(
	ctx context.Context,
	r io.Reader,
	fileName string,
	fileSize int64,
	folder string,
	endpointID string,
) (store.FileRecord, *Task, error) {
	ctx, cancel := context.WithCancel(ctx)
	task := m.addTask("upload", fileName, fileSize, cancel)

	settings := m.store.GetSettings()
	eps := m.store.ActiveEndpoints(endpointID)
	if len(eps) == 0 {
		err := errors.New("没有已启用的上传线路，请先在「自定义线路」添加并启用线路")
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}

	primary := eps[0]
	primary.Normalize()
	chunkSize := primary.ChunkSizeKB * 1024
	if chunkSize <= 0 {
		chunkSize = settings.DefaultChunkKB * 1024
	}
	if chunkSize <= 0 {
		chunkSize = 1024 * 1024
	}
	concurrency := primary.Concurrency
	if concurrency <= 0 {
		concurrency = settings.DefaultConcurrency
	}
	if concurrency <= 0 {
		concurrency = 6
	}

	// Generate random 32-byte AES-256 key for this file (MixFile standard).
	keyBytes, err := crypto.RandomBytes(32)
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}
	aead, err := crypto.NewGCM(keyBytes)
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}

	type chunkJob struct {
		idx  int
		data []byte
		pool *[]byte
	}
	type chunkRes struct {
		idx      int
		url      string
		referer  string
		headSize int
		err      error
	}

	jobs := make(chan chunkJob, concurrency)
	results := make(chan chunkRes, concurrency)
	var wg sync.WaitGroup

	// Bounded worker pool keeps peak RSS flat even for multi-GB or 3,000+ file batches.
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				u, ref, hs, _, uerr := endpoint.UploadWithFailover(ctx, eps, job.data, aead)
				crypto.PutBuffer(job.pool)
				if uerr == nil {
					task.doneAtomic.Add(int64(len(job.data)))
				}
				results <- chunkRes{idx: job.idx, url: u, referer: ref, headSize: hs, err: uerr}
			}
		}()
	}

	// Collect results asynchronously
	var (
		resMu     sync.Mutex
		chunkURLs = map[int]string{}
		firstRef  string
		firstHead int
		firstErr  error
	)
	resDone := make(chan struct{})
	go func() {
		defer close(resDone)
		for res := range results {
			resMu.Lock()
			if res.err != nil && firstErr == nil {
				firstErr = res.err
				cancel()
			} else if res.err == nil {
				chunkURLs[res.idx] = res.url
				if firstRef == "" && res.referer != "" {
					firstRef = res.referer
				}
				if firstHead == 0 && res.headSize > 0 {
					firstHead = res.headSize
				}
			}
			resMu.Unlock()
		}
	}()

	// Stream reader into fixed-size pooled chunks while computing streaming MD5.
	md5Hasher := md5.New()
	var totalRead int64
	chunkIdx := 0
	for {
		if ctx.Err() != nil {
			break
		}
		bufPtr := crypto.GetBuffer(chunkSize)
		buf := (*bufPtr)[:chunkSize]
		n, rerr := io.ReadFull(r, buf)
		if n > 0 {
			_, _ = md5Hasher.Write(buf[:n])
			totalRead += int64(n)
			select {
			case jobs <- chunkJob{idx: chunkIdx, data: buf[:n], pool: bufPtr}:
				chunkIdx++
			case <-ctx.Done():
				crypto.PutBuffer(bufPtr)
			}
		} else {
			crypto.PutBuffer(bufPtr)
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			resMu.Lock()
			if firstErr == nil {
				firstErr = rerr
			}
			resMu.Unlock()
			cancel()
			break
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	<-resDone

	if firstErr != nil {
		st := TaskFailed
		if errors.Is(firstErr, context.Canceled) {
			st = TaskCanceled
		}
		m.finishTask(task, st, "", "", firstErr)
		return store.FileRecord{}, task, firstErr
	}

	if chunkIdx == 0 {
		// Empty file: upload one empty chunk so MixFile protocol stays valid.
		u, ref, hs, _, uerr := endpoint.UploadWithFailover(ctx, eps, []byte{}, aead)
		if uerr != nil {
			m.finishTask(task, TaskFailed, "", "", uerr)
			return store.FileRecord{}, task, uerr
		}
		chunkURLs[0] = u
		firstRef = ref
		firstHead = hs
		chunkIdx = 1
	}

	orderedURLs := make([]string, chunkIdx)
	for i := 0; i < chunkIdx; i++ {
		orderedURLs[i] = chunkURLs[i]
	}

	// Upload MixFile gzipped index manifest (encrypted with same file key).
	index := &sharecode.MixFileIndex{
		ChunkSize: chunkSize,
		FileSize:  totalRead,
		Version:   1,
		FileList:  orderedURLs,
	}
	indexBytes, err := index.MarshalIndex()
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}
	indexURL, indexRef, indexHead, _, err := endpoint.UploadWithFailover(ctx, eps, indexBytes, aead)
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", fmt.Errorf("上传索引文件失败: %w", err))
		return store.FileRecord{}, task, err
	}
	if firstRef == "" {
		firstRef = indexRef
	}
	if firstHead == 0 {
		firstHead = indexHead
	}

	info := &sharecode.MixShareInfo{
		FileName: fileName,
		FileSize: totalRead,
		HeadSize: firstHead,
		URL:      indexURL,
		Key:      crypto.EncodeBase62(keyBytes),
		Referer:  firstRef,
	}
	longCode, err := info.ShareCode(false)
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}
	shortCode, _ := info.ShareCode(true)

	rec, err := m.store.AddFile(store.FileRecord{
		Name:       fileName,
		Size:       totalRead,
		Folder:     folder,
		ShareCode:  longCode,
		ShortCode:  shortCode,
		EndpointID: primary.ID,
		MD5:        hex.EncodeToString(md5Hasher.Sum(nil)),
	})
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return store.FileRecord{}, task, err
	}
	task.TotalBytes = totalRead
	task.doneAtomic.Store(totalRead)
	m.finishTask(task, TaskCompleted, longCode, "", nil)
	return rec, task, nil
}

// UploadLocalFile uploads a local file with optional fast MD5 deduplication (Issue #61).
func (m *Manager) UploadLocalFile(ctx context.Context, filePath, folder, endpointID string) (store.FileRecord, *Task, error) {
	st, err := os.Stat(filePath)
	if err != nil {
		return store.FileRecord{}, nil, err
	}
	if st.IsDir() {
		return store.FileRecord{}, nil, errors.New("暂不支持直接将目录作为单文件上传")
	}
	fileName := filepath.Base(filePath)
	settings := m.store.GetSettings()

	if settings.EnableMD5Dedup {
		if md5Hex, herr := hashFileMD5(filePath); herr == nil {
			if existing, ok := m.store.FindByMD5(md5Hex); ok {
				// Instant dedup! Add record in target folder reusing existing share code.
				rec, aerr := m.store.AddFile(store.FileRecord{
					Name:       fileName,
					Size:       existing.Size,
					Folder:     folder,
					ShareCode:  existing.ShareCode,
					ShortCode:  existing.ShortCode,
					EndpointID: existing.EndpointID,
					MD5:        md5Hex,
				})
				if aerr == nil {
					_, cancel := context.WithCancel(ctx)
					task := m.addTask("upload", fileName, existing.Size, cancel)
					task.DedupHit = true
					task.doneAtomic.Store(existing.Size)
					m.finishTask(task, TaskCompleted, rec.ShareCode, "", nil)
					return rec, task, nil
				}
			}
		}
	}

	f, err := os.Open(filePath)
	if err != nil {
		return store.FileRecord{}, nil, err
	}
	defer f.Close()
	return m.UploadStream(ctx, f, fileName, st.Size(), folder, endpointID)
}

func hashFileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	bufPtr := crypto.GetBuffer(64 * 1024)
	defer crypto.PutBuffer(bufPtr)
	if _, err := io.CopyBuffer(h, f, *bufPtr); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ResolveIndex fetches and decrypts the MixFileIndex for a share code.
func (m *Manager) ResolveIndex(ctx context.Context, code string) (*sharecode.MixShareInfo, *sharecode.MixFileIndex, []byte, error) {
	info, err := sharecode.Parse(code)
	if err != nil {
		return nil, nil, nil, err
	}
	keyBytes, ok := crypto.DecodeBase62(info.Key)
	if !ok || len(keyBytes) == 0 {
		return nil, nil, nil, errors.New("分享码密钥无效")
	}
	aead, err := crypto.NewGCM(keyBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	settings := m.store.GetSettings()
	rawIdx, err := endpoint.FetchAndDecryptChunk(ctx, info.URL, info.Referer, info.HeadSize, aead, 20*1024*1024, settings.ProxyURL, false)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("获取索引文件失败: %w", err)
	}
	idx, err := sharecode.UnmarshalIndex(rawIdx)
	if err != nil {
		return nil, nil, nil, err
	}
	return info, idx, keyBytes, nil
}

// DownloadToDisk downloads and decrypts a share code into the configured DownloadDir (fixes Issue #46).
func (m *Manager) DownloadToDisk(ctx context.Context, code, customDir string) (string, *Task, error) {
	info, idx, keyBytes, err := m.ResolveIndex(ctx, code)
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	task := m.addTask("download", info.FileName, info.FileSize, cancel)

	dir := strings.TrimSpace(customDir)
	if dir == "" {
		dir = m.store.GetSettings().DownloadDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return "", task, err
	}
	safeName := filepath.Base(info.FileName)
	outPath := filepath.Join(dir, safeName)
	tmpPath := outPath + ".mixpart"
	outFile, err := os.Create(tmpPath)
	if err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return "", task, err
	}

	err = m.streamChunks(ctx, info, idx, keyBytes, 0, idx.FileSize-1, outFile, func(n int64) {
		task.doneAtomic.Add(n)
	})
	_ = outFile.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		st := TaskFailed
		if errors.Is(err, context.Canceled) {
			st = TaskCanceled
		}
		m.finishTask(task, st, "", "", err)
		return "", task, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		m.finishTask(task, TaskFailed, "", "", err)
		return "", task, err
	}
	m.finishTask(task, TaskCompleted, code, outPath, nil)
	return outPath, task, nil
}

// ServeHTTPStream streams a MixFile share code over HTTP with full RFC 7233 Range support
// and bounded prefetch concurrency for instant video/audio scrubbing.
func (m *Manager) ServeHTTPStream(w http.ResponseWriter, r *http.Request, code string, inline bool) {
	info, idx, keyBytes, err := m.ResolveIndex(r.Context(), code)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	total := idx.FileSize
	if total <= 0 {
		total = info.FileSize
	}

	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(info.FileName)))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	if !inline {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, info.FileName))
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename=%q`, info.FileName))
	}

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusOK)
		return
	}

	var start, end int64 = 0, total - 1
	status := http.StatusOK
	if rng := r.Header.Get("Range"); rng != "" && total > 0 {
		s, e, ok := parseRange(rng, total)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start, end = s, e
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}

	if total == 0 {
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.WriteHeader(status)
	_ = m.streamChunks(r.Context(), info, idx, keyBytes, start, end, w, nil)
}

// streamChunks uses a bounded prefetch pipeline (prefetch=3) so chunk i+1..i+3 download & decrypt
// concurrently while chunk i is written to dst, saturating bandwidth with flat memory.
func (m *Manager) streamChunks(
	ctx context.Context,
	info *sharecode.MixShareInfo,
	idx *sharecode.MixFileIndex,
	keyBytes []byte,
	start, end int64,
	dst io.Writer,
	onProgress func(int64),
) error {
	if end < start {
		return nil
	}
	aead, err := crypto.NewGCM(keyBytes)
	if err != nil {
		return err
	}
	settings := m.store.GetSettings()
	chunks := idx.ChunksFromOffset(start)
	if len(chunks) == 0 {
		return nil
	}

	// Trim chunks past end offset
	remainingTotal := end - start + 1
	needChunks := make([]sharecode.ChunkRange, 0, len(chunks))
	rem := remainingTotal
	for _, ch := range chunks {
		needChunks = append(needChunks, ch)
		avail := int64(idx.ChunkSize - ch.Offset)
		if rem <= avail {
			break
		}
		rem -= avail
	}

	const prefetch = 3
	type fetched struct {
		data []byte
		err  error
	}
	chans := make([]chan fetched, len(needChunks))
	for i := range chans {
		chans[i] = make(chan fetched, 1)
	}

	sem := make(chan struct{}, prefetch)
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go func() {
		for i, ch := range needChunks {
			select {
			case sem <- struct{}{}:
			case <-streamCtx.Done():
				return
			}
			go func(pos int, cr sharecode.ChunkRange) {
				defer func() { <-sem }()
				data, ferr := endpoint.FetchAndDecryptChunk(
					streamCtx, cr.URL, info.Referer, info.HeadSize, aead, idx.ChunkSize+1024, settings.ProxyURL, false,
				)
				chans[pos] <- fetched{data: data, err: ferr}
			}(i, ch)
		}
	}()

	left := remainingTotal
	for i, ch := range needChunks {
		var res fetched
		select {
		case res = <-chans[i]:
		case <-ctx.Done():
			return ctx.Err()
		}
		if res.err != nil {
			cancel()
			return res.err
		}
		data := res.data
		if ch.Offset > 0 {
			if ch.Offset >= len(data) {
				continue
			}
			data = data[ch.Offset:]
		}
		if int64(len(data)) > left {
			data = data[:left]
		}
		n, werr := dst.Write(data)
		if onProgress != nil && n > 0 {
			onProgress(int64(n))
		}
		if werr != nil {
			cancel()
			return werr
		}
		left -= int64(n)
		if left <= 0 {
			break
		}
	}
	return nil
}

func parseRange(hdr string, total int64) (int64, int64, bool) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.Split(strings.TrimPrefix(hdr, "bytes="), ",")[0]
	parts := strings.SplitN(strings.TrimSpace(spec), "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		// Suffix range: bytes=-500
		suf, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suf <= 0 {
			return 0, 0, false
		}
		if suf > total {
			suf = total
		}
		return total - suf, total - 1, true
	}
	s, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || s < 0 || s >= total {
		return 0, 0, false
	}
	if parts[1] == "" {
		return s, total - 1, true
	}
	e, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= total {
		e = total - 1
	}
	return s, e, true
}

func (m *Manager) finishTask(t *Task, status TaskStatus, code, savedPath string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.Status = status
	t.FinishedAt = time.Now().UnixMilli()
	if code != "" {
		t.ShareCode = code
	}
	if savedPath != "" {
		t.SavedPath = savedPath
	}
	if err != nil {
		t.Error = err.Error()
	}
}
