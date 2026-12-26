package app

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/sharecode"
	"github.com/xiaokuqwq/MixFile/internal/store"
	"github.com/xiaokuqwq/MixFile/internal/transfer"
	"github.com/xiaokuqwq/MixFile/internal/webdav"
)

// AppService is bound to MyGo (mygo.Bind) AND backs the embedded HTTP/WebDAV server.
type AppService struct {
	Store    *store.Store
	Transfer *transfer.Manager

	mu       sync.RWMutex
	httpAddr string
	server   *http.Server
}

func NewService(dataDir string) (*AppService, error) {
	defaultData, defaultDownload := defaultDirs()
	store.SetDefaultDownloadDir(defaultDownload)
	if dataDir == "" {
		dataDir = os.Getenv("MIXFILE_DATA_DIR")
	}
	if dataDir == "" {
		dataDir = defaultData
		adoptLegacyData(dataDir)
	}
	_ = os.MkdirAll(defaultDownload, 0o755)
	st, err := store.Open(filepath.Join(dataDir, "mixfile_store.json"))
	if err != nil {
		return nil, err
	}
	return &AppService{
		Store:    st,
		Transfer: transfer.NewManager(st),
	}, nil
}

// StartHTTP starts the embedded local HTTP + WebDAV + MixFile API server.
func (a *AppService) StartHTTP(frontendFS fs.FS, listenAddr string) (string, error) {
	if listenAddr == "" {
		port := a.Store.GetSettings().HTTPPort
		if port <= 0 {
			port = 4719
		}
		listenAddr = fmt.Sprintf("127.0.0.1:%d", port)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		// Fallback to random available local port if configured port is busy.
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
	}
	addr := ln.Addr().String()
	a.mu.Lock()
	a.httpAddr = addr
	a.mu.Unlock()

	mux := a.buildMux(frontendFS)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
	}
	a.mu.Lock()
	a.server = srv
	a.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return addr, nil
}

func (a *AppService) StopHTTP(ctx context.Context) error {
	a.mu.RLock()
	srv := a.server
	a.mu.RUnlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (a *AppService) HTTPBaseURL() string {
	a.mu.RLock()
	addr := a.httpAddr
	a.mu.RUnlock()
	if addr == "" {
		return ""
	}
	return "http://" + addr
}

// --- Typed methods exposed to MyGo IPC (mygo.Bind) ---

type SystemInfo struct {
	Version    string `json:"version"`
	HTTPBase   string `json:"http_base"`
	WebDAVURL  string `json:"webdav_url"`
	FileCount  int    `json:"file_count"`
	FolderCnt  int    `json:"folder_count"`
	EndpointCt int    `json:"endpoint_count"`
}

func (a *AppService) GetSystemInfo() SystemInfo {
	base := a.HTTPBaseURL()
	return SystemInfo{
		Version:    "2.0.1",
		HTTPBase:   base,
		WebDAVURL:  base + "/webdav/",
		FileCount:  len(a.Store.ListFiles("*", "")),
		FolderCnt:  len(a.Store.ListFolders()),
		EndpointCt: len(a.Store.ListEndpoints()),
	}
}

func (a *AppService) ListFiles(folder, query string) []store.FileRecord {
	return a.Store.ListFiles(folder, query)
}

func (a *AppService) ListFolders() []string {
	return a.Store.ListFolders()
}

func (a *AppService) CreateFolder(folder string) error {
	return a.Store.CreateFolder(folder)
}

func (a *AppService) BatchMove(fileIDs []string, folders []string, target string) error {
	return a.Store.BatchMove(fileIDs, folders, target)
}

func (a *AppService) DeleteFiles(ids []string) error {
	return a.Store.DeleteFiles(ids)
}

func (a *AppService) ToggleFavorite(id string) (bool, error) {
	return a.Store.ToggleFavorite(id)
}

func (a *AppService) ListEndpoints() []endpoint.EndpointConfig {
	return a.Store.ListEndpoints()
}

func (a *AppService) EndpointTemplates() []endpoint.EndpointConfig {
	return endpoint.BuiltinTemplates()
}

func (a *AppService) SaveEndpoint(cfg endpoint.EndpointConfig) (endpoint.EndpointConfig, error) {
	return a.Store.SaveEndpoint(cfg)
}

func (a *AppService) DeleteEndpoint(id string) error {
	return a.Store.DeleteEndpoint(id)
}

func (a *AppService) TestEndpoint(ctx context.Context, cfg endpoint.EndpointConfig) endpoint.TestResult {
	return endpoint.TestEndpoint(ctx, &cfg)
}

func (a *AppService) ParseShareCode(code string) (*sharecode.MixShareInfo, error) {
	return sharecode.Parse(code)
}

func (a *AppService) SaveShareCode(code, folder string) (store.FileRecord, error) {
	info, err := sharecode.Parse(code)
	if err != nil {
		return store.FileRecord{}, err
	}
	longCode, _ := info.ShareCode(false)
	shortCode, _ := info.ShareCode(true)
	return a.Store.AddFile(store.FileRecord{
		Name:      info.FileName,
		Size:      info.FileSize,
		Folder:    folder,
		ShareCode: longCode,
		ShortCode: shortCode,
	})
}

func (a *AppService) DownloadToDisk(ctx context.Context, code, customDir string) (string, error) {
	p, _, err := a.Transfer.DownloadToDisk(ctx, code, customDir)
	return p, err
}

func (a *AppService) ListTasks() []transfer.Task {
	return a.Transfer.ListTasks()
}

func (a *AppService) CancelTask(id string) {
	a.Transfer.CancelTask(id)
}

func (a *AppService) ClearCompletedTasks() {
	a.Transfer.ClearCompleted()
}

func (a *AppService) GetSettings() store.Settings {
	return a.Store.GetSettings()
}

func (a *AppService) SaveSettings(st store.Settings) error {
	return a.Store.SaveSettings(st)
}

func (a *AppService) buildMux(frontendFS fs.FS) http.Handler {
	mux := http.NewServeMux()

	// 1. WebDAV server (RFC 4918)
	dav := &webdav.Handler{
		Prefix:   "/webdav",
		Store:    a.Store,
		Transfer: a.Transfer,
	}
	mux.Handle("/webdav", dav)
	mux.Handle("/webdav/", dav)

	// 2. MixFile-compatible HTTP API (/api/upload, /api/download, /api/info)
	a.registerCompatAPI(mux)

	// 3. Frontend REST API (/api/v1/...)
	a.registerV1API(mux)

	// 4. Embedded static frontend (for browser / LAN / headless inspection)
	if frontendFS != nil {
		fileServer := http.FileServer(http.FS(frontendFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/webdav") {
				http.NotFound(w, r)
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	return withCORS(mux)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS, PROPFIND, MKCOL, MOVE")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Range, Depth, Destination")
		if r.Method == http.MethodOptions && !strings.HasPrefix(r.URL.Path, "/webdav") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
