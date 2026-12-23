package webdav

import (
	"encoding/xml"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/xiaokuqwq/MixFile/internal/store"
	"github.com/xiaokuqwq/MixFile/internal/transfer"
)

// Handler implements an RFC 4918 WebDAV server over MixFile's virtual library,
// compatible with Windows Explorer, RaiDrive, Alist, and Cyberduck.
type Handler struct {
	Prefix   string
	Store    *store.Store
	Transfer *transfer.Manager
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	settings := h.Store.GetSettings()
	if !settings.WebDAVEnabled {
		http.Error(w, "WebDAV 服务未开启", http.StatusServiceUnavailable)
		return
	}
	if settings.WebDAVUser != "" || settings.WebDAVPass != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != settings.WebDAVUser || p != settings.WebDAVPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="MixFile WebDAV"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	}

	rel := strings.TrimPrefix(r.URL.Path, h.Prefix)
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	rel = path.Clean(rel)

	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Allow", "OPTIONS, PROPFIND, GET, HEAD, PUT, MKCOL, DELETE, MOVE")
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("MS-Author-Via", "DAV")
		w.WriteHeader(http.StatusOK)

	case "PROPFIND":
		h.handlePropfind(w, r, rel)

	case http.MethodGet, http.MethodHead:
		rec, ok := h.findFile(rel)
		if !ok {
			http.NotFound(w, r)
			return
		}
		h.Transfer.ServeHTTPStream(w, r, rec.ShareCode, true)

	case http.MethodPut:
		folder := store.CleanFolder(path.Dir(rel))
		name := path.Base(rel)
		if name == "/" || name == "." || name == "" {
			http.Error(w, "invalid filename", http.StatusBadRequest)
			return
		}
		_, _, err := h.Transfer.UploadStream(r.Context(), r.Body, name, r.ContentLength, folder, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)

	case "MKCOL":
		if err := h.Store.CreateFolder(rel); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)

	case http.MethodDelete:
		if rec, ok := h.findFile(rel); ok {
			_ = h.Store.DeleteFiles([]string{rec.ID})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := h.Store.DeleteFolder(rel); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	case "MOVE":
		destHdr := r.Header.Get("Destination")
		if destHdr == "" {
			http.Error(w, "missing Destination", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(destHdr)
		if err != nil {
			http.Error(w, "invalid Destination", http.StatusBadRequest)
			return
		}
		destRel := path.Clean("/" + strings.TrimPrefix(u.Path, h.Prefix))
		destDir := store.CleanFolder(path.Dir(destRel))
		if rec, ok := h.findFile(rel); ok {
			_ = h.Store.BatchMove([]string{rec.ID}, nil, destDir)
			w.WriteHeader(http.StatusCreated)
			return
		}
		_ = h.Store.BatchMove(nil, []string{rel}, destDir)
		w.WriteHeader(http.StatusCreated)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (h *Handler) findFile(rel string) (store.FileRecord, bool) {
	dir := store.CleanFolder(path.Dir(rel))
	name := path.Base(rel)
	for _, f := range h.Store.ListFiles(dir, "") {
		if f.Name == name {
			return f, true
		}
	}
	return store.FileRecord{}, false
}

type multistatus struct {
	XMLName   xml.Name      `xml:"D:multistatus"`
	Xmlns     string        `xml:"xmlns:D,attr"`
	Responses []davResponse `xml:"D:response"`
}

type davResponse struct {
	Href     string   `xml:"D:href"`
	Propstat propstat `xml:"D:propstat"`
}

type propstat struct {
	Prop   davProp `xml:"D:prop"`
	Status string  `xml:"D:status"`
}

type davProp struct {
	DisplayName  string        `xml:"D:displayname"`
	ResourceType *resourceType `xml:"D:resourcetype"`
	ContentLen   int64         `xml:"D:getcontentlength,omitempty"`
	LastModified string        `xml:"D:getlastmodified,omitempty"`
}

type resourceType struct {
	Collection *struct{} `xml:"D:collection,omitempty"`
}

func (h *Handler) handlePropfind(w http.ResponseWriter, r *http.Request, rel string) {
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "1"
	}

	var resps []davResponse
	// Check if rel is a single file
	if rec, ok := h.findFile(rel); ok {
		resps = append(resps, fileToDav(h.Prefix, rel, rec))
	} else {
		// Directory
		dir := store.CleanFolder(rel)
		resps = append(resps, dirToDav(h.Prefix, dir))
		if depth != "0" {
			// Direct child folders
			for _, f := range h.Store.ListFolders() {
				if f == "/" || f == dir {
					continue
				}
				if store.CleanFolder(path.Dir(f)) == dir {
					resps = append(resps, dirToDav(h.Prefix, f))
				}
			}
			// Direct child files
			for _, rec := range h.Store.ListFiles(dir, "") {
				childPath := path.Join(dir, rec.Name)
				resps = append(resps, fileToDav(h.Prefix, childPath, rec))
			}
		}
	}

	ms := multistatus{Xmlns: "DAV:", Responses: resps}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(ms)
}

func encodeHref(prefix, rel string, isDir bool) string {
	parts := strings.Split(strings.TrimPrefix(rel, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	href := strings.TrimRight(prefix, "/") + "/" + strings.Join(parts, "/")
	href = strings.ReplaceAll(href, "//", "/")
	if isDir && !strings.HasSuffix(href, "/") {
		href += "/"
	}
	return href
}

func dirToDav(prefix, dir string) davResponse {
	name := path.Base(dir)
	if dir == "/" {
		name = "MixFile"
	}
	return davResponse{
		Href: encodeHref(prefix, dir, true),
		Propstat: propstat{
			Prop: davProp{
				DisplayName:  name,
				ResourceType: &resourceType{Collection: &struct{}{}},
				LastModified: time.Now().UTC().Format(http.TimeFormat),
			},
			Status: "HTTP/1.1 200 OK",
		},
	}
}

func fileToDav(prefix, rel string, rec store.FileRecord) davResponse {
	return davResponse{
		Href: encodeHref(prefix, rel, false),
		Propstat: propstat{
			Prop: davProp{
				DisplayName:  rec.Name,
				ResourceType: &resourceType{},
				ContentLen:   rec.Size,
				LastModified: time.UnixMilli(rec.CreatedAt).UTC().Format(http.TimeFormat),
			},
			Status: "HTTP/1.1 200 OK",
		},
	}
}
