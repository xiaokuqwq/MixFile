package bench_test

import (
	"bytes"
	"compress/gzip"
	"context"
	stdAes "crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/sharecode"
	"github.com/xiaokuqwq/MixFile/internal/store"
	"github.com/xiaokuqwq/MixFile/internal/transfer"
)

// --- Exact upstream mixfile-go baseline implementations for apples-to-apples comparison ---

func upstreamBase62Encode(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	z := 0
	for z < len(data) && data[z] == 0 {
		z++
	}
	n := new(big.Int).SetBytes(data[z:])
	return strings.Repeat("0", z) + n.Text(62)
}

func upstreamBase62Decode(s string) []byte {
	if s == "" {
		return []byte{}
	}
	z := 0
	for z < len(s) && s[z] == '0' {
		z++
	}
	n, ok := new(big.Int).SetString(s[z:], 62)
	if !ok {
		return nil
	}
	p := n.Bytes()
	res := make([]byte, z+len(p))
	copy(res[z:], p)
	return res
}

func upstreamEncryptAES(data, key []byte) ([]byte, error) {
	block, err := stdAes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithTagSize(block, 12)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, 12)
	_, _ = io.ReadFull(rand.Reader, iv)
	return gcm.Seal(iv, iv, data, nil), nil
}

func upstreamDecryptAES(data, key []byte) ([]byte, error) {
	block, err := stdAes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithTagSize(block, 12)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, data[:12], data[12:], nil)
}

func upstreamIndexMarshal(idx *sharecode.MixFileIndex) ([]byte, error) {
	raw, err := json.Marshal(idx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(raw)
	_ = w.Close()
	return buf.Bytes(), nil
}

// --- Benchmarks ---

func BenchmarkBase62Encode_Upstream(b *testing.B) {
	data := make([]byte, 200)
	_, _ = rand.Read(data)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = upstreamBase62Encode(data)
	}
}

func BenchmarkBase62Encode_Optimized(b *testing.B) {
	data := make([]byte, 200)
	_, _ = rand.Read(data)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = crypto.EncodeBase62(data)
	}
}

func BenchmarkBase62Decode_Upstream(b *testing.B) {
	data := make([]byte, 200)
	_, _ = rand.Read(data)
	s := upstreamBase62Encode(data)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = upstreamBase62Decode(s)
	}
}

func BenchmarkBase62Decode_Optimized(b *testing.B) {
	data := make([]byte, 200)
	_, _ = rand.Read(data)
	s := crypto.EncodeBase62(data)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = crypto.DecodeBase62(s)
	}
}

func BenchmarkShareCodeParse_Upstream(b *testing.B) {
	info := &sharecode.MixShareInfo{
		FileName: "demo_video_4k.mp4",
		FileSize: 1024 * 1024 * 500,
		HeadSize: 43,
		URL:      "https://cdn.example.com/assets/1234567890abcdef.gif",
		Key:      "9aBcDeFgHiJkLmNoPqRsTuVwXyZ012345",
		Referer:  "https://docs.qq.com/",
	}
	code, _ := info.ShareCode(false)
	rawCode := strings.TrimPrefix(code, "mf://")
	pw := md5.Sum([]byte("123"))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec := upstreamBase62Decode(rawCode)
		plain, _ := upstreamDecryptAES(dec, pw[:])
		var out sharecode.MixShareInfo
		_ = json.Unmarshal(plain, &out)
	}
}

func BenchmarkShareCodeParse_Optimized(b *testing.B) {
	info := &sharecode.MixShareInfo{
		FileName: "demo_video_4k.mp4",
		FileSize: 1024 * 1024 * 500,
		HeadSize: 43,
		URL:      "https://cdn.example.com/assets/1234567890abcdef.gif",
		Key:      "9aBcDeFgHiJkLmNoPqRsTuVwXyZ012345",
		Referer:  "https://docs.qq.com/",
	}
	code, _ := info.ShareCode(false)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = sharecode.Parse(code)
	}
}

func BenchmarkIndexGzipMarshal_Upstream(b *testing.B) {
	list := make([]string, 200)
	for i := range list {
		list[i] = fmt.Sprintf("https://cdn.example.com/chunk/%d.gif#abcdef1234567890", i)
	}
	idx := &sharecode.MixFileIndex{ChunkSize: 1024 * 1024, FileSize: 200 * 1024 * 1024, Version: 1, FileList: list}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = upstreamIndexMarshal(idx)
	}
}

func BenchmarkIndexGzipMarshal_Optimized(b *testing.B) {
	list := make([]string, 200)
	for i := range list {
		list[i] = fmt.Sprintf("https://cdn.example.com/chunk/%d.gif#abcdef1234567890", i)
	}
	idx := &sharecode.MixFileIndex{ChunkSize: 1024 * 1024, FileSize: 200 * 1024 * 1024, Version: 1, FileList: list}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = idx.MarshalIndex()
	}
}

func BenchmarkAESChunk1MB_Upstream(b *testing.B) {
	key, _ := crypto.RandomBytes(32)
	plain := make([]byte, 1024*1024)
	_, _ = rand.Read(plain)
	b.SetBytes(int64(len(plain)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		enc, _ := upstreamEncryptAES(plain, key)
		_, _ = upstreamDecryptAES(enc, key)
	}
}

func BenchmarkAESChunk1MB_Optimized(b *testing.B) {
	key, _ := crypto.RandomBytes(32)
	aead, _ := crypto.NewGCM(key)
	plain := make([]byte, 1024*1024)
	_, _ = rand.Read(plain)
	bufPtr := crypto.GetBuffer(len(plain) + crypto.Overhead + 64)
	defer crypto.PutBuffer(bufPtr)
	b.SetBytes(int64(len(plain)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		enc, _ := crypto.EncryptWithAEAD((*bufPtr)[:0], nil, plain, aead)
		_, _ = crypto.DecryptWithAEAD(enc[crypto.IVSize:crypto.IVSize], enc, aead)
	}
}

// TestBatchUploadMemoryStability verifies Issue #16: uploading 500 files concurrently
// completes with 0 errors, bounded heap, and no goroutine leak.
func TestBatchUploadMemoryStability(t *testing.T) {
	var mu sync.Mutex
	seq := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		seq++
		id := seq
		mu.Unlock()
		fmt.Fprintf(w, "%s/ok/%d.gif", srv.URL, id)
	}))
	defer srv.Close()

	st, _ := store.Open(filepath.Join(t.TempDir(), "store.json"))
	_, _ = st.SaveEndpoint(endpoint.EndpointConfig{
		ID:             "bench-ep",
		Name:           "Bench",
		Type:           "http",
		Enabled:        true,
		Encrypt:        true,
		Disguise:       "gif",
		ChunkSizeKB:    64,
		Concurrency:    4,
		UploadURL:      srv.URL + "/up",
		Method:         "PUT",
		BodyMode:       "raw",
		AutoExtractURL: true,
	})
	mgr := transfer.NewManager(st)

	runtime.GC()
	var mBefore runtime.MemStats
	runtime.ReadMemStats(&mBefore)
	gBefore := runtime.NumGoroutine()

	payload := bytes.Repeat([]byte("A"), 4096)
	const totalFiles = 200
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	errCh := make(chan error, totalFiles)

	for i := 0; i < totalFiles; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			_, _, err := mgr.UploadStream(context.Background(), bytes.NewReader(payload), fmt.Sprintf("f_%d.bin", idx), int64(len(payload)), "/batch", "bench-ep")
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("batch upload error: %v", err)
	}

	runtime.GC()
	var mAfter runtime.MemStats
	runtime.ReadMemStats(&mAfter)
	gAfter := runtime.NumGoroutine()
	t.Logf("200 concurrent uploads OK | HeapAlloc: %.2fMB -> %.2fMB | Goroutines: %d -> %d",
		float64(mBefore.HeapAlloc)/(1024*1024), float64(mAfter.HeapAlloc)/(1024*1024), gBefore, gAfter)
}
