package app

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/sharecode"
	"github.com/xiaokuqwq/MixFile/internal/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

// MixFile-compatible HTTP API:
// PUT /api/upload?name=foo.mp4&folder=/&endpoint=id -> returns share code string
// GET /api/download?s=mf://...&inline=1 -> streams decrypted file with Range support
// GET /api/info?s=mf://... -> returns MixShareInfo JSON
func (a *AppService) registerCompatAPI(mux *http.ServeMux) {
	mux.HandleFunc("/api/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut && r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			name = "unnamed.bin"
		}
		folder := r.URL.Query().Get("folder")
		epID := r.URL.Query().Get("endpoint")
		rec, _, err := a.Transfer.UploadStream(r.Context(), r.Body, name, r.ContentLength, folder, epID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(rec.ShareCode))
	})

	mux.HandleFunc("/api/download", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("s")
		if code == "" {
			http.Error(w, "missing share code ?s=", http.StatusBadRequest)
			return
		}
		inline := r.URL.Query().Get("inline") == "1" || r.URL.Query().Get("inline") == "true"
		a.Transfer.ServeHTTPStream(w, r, code, inline)
	})

	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("s")
		info, err := sharecode.Parse(code)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
}

func (a *AppService) registerV1API(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/system", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.GetSystemInfo())
	})

	// Files & folders
	mux.HandleFunc("/api/v1/files", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			folder := r.URL.Query().Get("folder")
			query := r.URL.Query().Get("q")
			writeJSON(w, http.StatusOK, map[string]any{
				"files":   a.Store.ListFiles(folder, query),
				"folders": a.Store.ListFolders(),
			})
		case http.MethodDelete:
			var req struct {
				IDs []string `json:"ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := a.Store.DeleteFiles(req.IDs); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/v1/files/favorite", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		fav, err := a.Store.ToggleFavorite(req.ID)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"favorite": fav})
	})

	mux.HandleFunc("/api/v1/folders", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				Folder string `json:"folder"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := a.Store.CreateFolder(req.Folder); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"folders": a.Store.ListFolders()})
		case http.MethodDelete:
			var req struct {
				Folder string `json:"folder"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := a.Store.DeleteFolder(req.Folder); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"folders": a.Store.ListFolders()})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	// Multi-file & multi-folder batch move (Issue #58)
	mux.HandleFunc("/api/v1/batch-move", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			FileIDs []string `json:"file_ids"`
			Folders []string `json:"folders"`
			Target  string   `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.BatchMove(req.FileIDs, req.Folders, req.Target); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Multipart upload from browser/WebView2 dropzone
	mux.HandleFunc("/api/v1/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		folder := r.URL.Query().Get("folder")
		epID := r.URL.Query().Get("endpoint")
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if part.FormName() == "file" {
				name := part.FileName()
				if name == "" {
					name = "upload.bin"
				}
				rec, task, uerr := a.Transfer.UploadStream(r.Context(), part, name, -1, folder, epID)
				if uerr != nil {
					writeErr(w, http.StatusBadGateway, uerr)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"file": rec, "task": task})
				return
			}
		}
		writeErr(w, http.StatusBadRequest, http.ErrMissingFile)
	})

	// Share code parse, save & download to disk
	mux.HandleFunc("/api/v1/share/parse", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		info, err := sharecode.Parse(req.Code)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		longCode, _ := info.ShareCode(false)
		shortCode, _ := info.ShareCode(true)
		writeJSON(w, http.StatusOK, map[string]any{
			"info":       info,
			"long_code":  longCode,
			"short_code": shortCode,
		})
	})

	mux.HandleFunc("/api/v1/share/save", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code   string `json:"code"`
			Folder string `json:"folder"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		rec, err := a.SaveShareCode(req.Code, req.Folder)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, rec)
	})

	mux.HandleFunc("/api/v1/download/disk", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code string `json:"code"`
			Dir  string `json:"dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		saved, task, err := a.Transfer.DownloadToDisk(r.Context(), req.Code, req.Dir)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": saved, "task": task})
	})

	// Endpoints CRUD & one-click tester
	mux.HandleFunc("/api/v1/endpoints", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{
				"endpoints": a.Store.ListEndpoints(),
				"templates": endpoint.BuiltinTemplates(),
			})
		case http.MethodPost:
			var cfg endpoint.EndpointConfig
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			saved, err := a.Store.SaveEndpoint(cfg)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, saved)
		case http.MethodDelete:
			id := r.URL.Query().Get("id")
			if err := a.Store.DeleteEndpoint(id); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/v1/endpoints/test", func(w http.ResponseWriter, r *http.Request) {
		var cfg endpoint.EndpointConfig
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		res := endpoint.TestEndpoint(r.Context(), &cfg)
		writeJSON(w, http.StatusOK, res)
	})

	// Tasks
	mux.HandleFunc("/api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"tasks": a.Transfer.ListTasks()})
		case http.MethodDelete:
			id := r.URL.Query().Get("id")
			if id != "" {
				a.Transfer.CancelTask(id)
			} else {
				a.Transfer.ClearCompleted()
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	// MixList import/export
	mux.HandleFunc("/api/v1/mixlist/export", func(w http.ResponseWriter, r *http.Request) {
		idsParam := strings.TrimSpace(r.URL.Query().Get("ids"))
		var ids []string
		if idsParam != "" {
			ids = strings.Split(idsParam, ",")
		}
		raw, err := a.Store.ExportMixList(ids)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="export.mix_list"`)
		_, _ = w.Write(raw)
	})

	mux.HandleFunc("/api/v1/mixlist/import", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 16*1024*1024))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		n, err := a.Store.ImportMixList(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"imported": n})
	})

	// Encrypted Backup & Restore (Issues #13, #47)
	mux.HandleFunc("/api/v1/backup/export", func(w http.ResponseWriter, r *http.Request) {
		pass := r.URL.Query().Get("pass")
		raw, err := a.Store.ExportEncryptedBackup(pass)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="mixfile.mix_backup"`)
		_, _ = w.Write(raw)
	})

	mux.HandleFunc("/api/v1/backup/import", func(w http.ResponseWriter, r *http.Request) {
		pass := r.URL.Query().Get("pass")
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		n, err := a.Store.ImportEncryptedBackup(raw, pass)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"imported": n})
	})

	// Settings
	mux.HandleFunc("/api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, a.Store.GetSettings())
		case http.MethodPost:
			var st store.Settings
			if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := a.Store.SaveSettings(st); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, a.Store.GetSettings())
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
