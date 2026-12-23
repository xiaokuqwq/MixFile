package transfer_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/store"
	"github.com/xiaokuqwq/MixFile/internal/transfer"
	"github.com/xiaokuqwq/MixFile/internal/webdav"
)

func TestFullPipelineRangeDedupWebDAVAndBatchMove(t *testing.T) {
	// Mock image host
	var mu sync.Mutex
	blobs := map[string][]byte{}
	seq := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/up" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			seq++
			id := fmt.Sprintf("c%d.gif", seq)
			blobs[id] = b
			mu.Unlock()
			fmt.Fprintf(w, "%s/get/%s", srv.URL, id)
			return
		}
		if r.Method == http.MethodGet && len(r.URL.Path) > 5 && r.URL.Path[:5] == "/get/" {
			id := r.URL.Path[5:]
			mu.Lock()
			b, ok := blobs[id]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	tmpDir := t.TempDir()
	st, err := store.Open(filepath.Join(tmpDir, "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.SaveEndpoint(endpoint.EndpointConfig{
		ID:             "mock-ep",
		Name:           "Mock",
		Type:           "http",
		Enabled:        true,
		Priority:       1,
		Encrypt:        true,
		Disguise:       "gif",
		ChunkSizeKB:    64, // 64KB chunks for multi-chunk Range test
		Concurrency:    4,
		UploadURL:      srv.URL + "/up",
		Method:         "PUT",
		BodyMode:       "raw",
		AutoExtractURL: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := transfer.NewManager(st)

	// 1. Upload 210KB file (4 encrypted chunks)
	srcData := bytes.Repeat([]byte("MixFile-Range-Stream-Test-0123456789!"), 6000)
	localPath := filepath.Join(tmpDir, "sample.mp4")
	_ = os.WriteFile(localPath, srcData, 0o644)

	rec, _, err := mgr.UploadLocalFile(context.Background(), localPath, "/media", "mock-ep")
	if err != nil {
		t.Fatalf("UploadLocalFile failed: %v", err)
	}

	// 2. Test MD5 Deduplication (Issue #61)
	rec2, task2, err := mgr.UploadLocalFile(context.Background(), localPath, "/backup", "mock-ep")
	if err != nil || !task2.DedupHit || rec2.ShareCode != rec.ShareCode {
		t.Fatalf("MD5 dedup failed: err=%v dedup=%v", err, task2.DedupHit)
	}

	// 3. Test DownloadToDisk custom path (Issue #46)
	dlDir := filepath.Join(tmpDir, "custom-dl")
	saved, _, err := mgr.DownloadToDisk(context.Background(), rec.ShareCode, dlDir)
	if err != nil {
		t.Fatalf("DownloadToDisk failed: %v", err)
	}
	gotDisk, _ := os.ReadFile(saved)
	if !bytes.Equal(gotDisk, srcData) {
		t.Fatalf("downloaded file mismatch: got %d want %d", len(gotDisk), len(srcData))
	}

	// 4. Test HTTP Range scrubbing across chunk boundaries
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/download", nil)
	req.Header.Set("Range", "bytes=65000-140000")
	mgr.ServeHTTPStream(rr, req, rec.ShareCode, true)
	if rr.Code != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", rr.Code)
	}
	if !bytes.Equal(rr.Body.Bytes(), srcData[65000:140001]) {
		t.Fatalf("Range bytes mismatch: got len=%d", rr.Body.Len())
	}

	// 5. Test WebDAV PROPFIND + GET
	dav := &webdav.Handler{Prefix: "/webdav", Store: st, Transfer: mgr}
	davRec := httptest.NewRecorder()
	davReq := httptest.NewRequest("PROPFIND", "/webdav/media/", nil)
	davReq.Header.Set("Depth", "1")
	dav.ServeHTTP(davRec, davReq)
	if davRec.Code != http.StatusMultiStatus || !bytes.Contains(davRec.Body.Bytes(), []byte("sample.mp4")) {
		t.Fatalf("WebDAV PROPFIND failed: code=%d body=%s", davRec.Code, davRec.Body.String())
	}

	// 6. Test Multi-folder BatchMove (Issue #58)
	_ = st.CreateFolder("/a")
	_ = st.CreateFolder("/b")
	_ = st.CreateFolder("/dest")
	if err := st.BatchMove(nil, []string{"/a", "/b"}, "/dest"); err != nil {
		t.Fatal(err)
	}
	folders := st.ListFolders()
	foundA, foundB := false, false
	for _, f := range folders {
		if f == "/dest/a" {
			foundA = true
		}
		if f == "/dest/b" {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("BatchMove failed to move both folders: %v", folders)
	}

	// 7. Test Encrypted Backup & Restore (Issues #13, #47)
	encBak, err := st.ExportEncryptedBackup("secret-pass")
	if err != nil {
		t.Fatal(err)
	}
	st2, _ := store.Open(filepath.Join(tmpDir, "store2.json"))
	added, err := st2.ImportEncryptedBackup(encBak, "secret-pass")
	if err != nil || added == 0 {
		t.Fatalf("ImportEncryptedBackup failed: added=%d err=%v", added, err)
	}
}
