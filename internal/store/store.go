package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
	"github.com/xiaokuqwq/MixFile/internal/endpoint"
	"github.com/xiaokuqwq/MixFile/internal/sharecode"
)

type FileRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Folder     string `json:"folder"` // "/" for root, "/docs" etc.
	ShareCode  string `json:"share_code"`
	ShortCode  string `json:"short_code,omitempty"`
	EndpointID string `json:"endpoint_id,omitempty"`
	MD5        string `json:"md5,omitempty"`
	Favorite   bool   `json:"favorite"`
	CreatedAt  int64  `json:"created_at"`
}

type Settings struct {
	DownloadDir        string `json:"download_dir"`
	DefaultChunkKB     int    `json:"default_chunk_kb"`
	DefaultConcurrency int    `json:"default_concurrency"`
	EnableMD5Dedup     bool   `json:"enable_md5_dedup"`
	ShortCodeDefault   bool   `json:"short_code_default"`
	ProxyURL           string `json:"proxy_url,omitempty"`
	HTTPPort           int    `json:"http_port"`
	WebDAVEnabled      bool   `json:"webdav_enabled"`
	WebDAVUser         string `json:"webdav_user,omitempty"`
	WebDAVPass         string `json:"webdav_pass,omitempty"`
	BackupWebDAVURL    string `json:"backup_webdav_url,omitempty"`
	BackupWebDAVUser   string `json:"backup_webdav_user,omitempty"`
	BackupWebDAVPass   string `json:"backup_webdav_pass,omitempty"`
}

type stateData struct {
	Version   int                       `json:"version"`
	Files     []FileRecord              `json:"files"`
	Folders   []string                  `json:"folders"`
	Endpoints []endpoint.EndpointConfig `json:"endpoints"`
	Settings  Settings                  `json:"settings"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	data stateData
}

// defaultDownloadDir is <portable>/downloads unless the app overrides it via SetDefaultDownloadDir.
var defaultDownloadDir = "downloads"

func SetDefaultDownloadDir(dir string) {
	if dir != "" {
		defaultDownloadDir = dir
	}
}

// legacyDownloadDir is the pre-2.0.1 default (~/Downloads/MixFile), treated as "not customized".
func legacyDownloadDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads", "MixFile")
	}
	return ""
}

func normalizeDownloadDir(dir string) string {
	if dir == "" || dir == legacyDownloadDir() {
		return defaultDownloadDir
	}
	return dir
}

func Open(dataPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dataPath), 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		path: dataPath,
		data: stateData{
			Version: 1,
			Files:   []FileRecord{},
			Folders: []string{"/"},
			Settings: Settings{
				DownloadDir:        defaultDownloadDir,
				DefaultChunkKB:     1024,
				DefaultConcurrency: 6,
				EnableMD5Dedup:     true,
				HTTPPort:           4719,
				WebDAVEnabled:      true,
			},
		},
	}
	raw, err := os.ReadFile(dataPath)
	migrated := false
	if err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &s.data)
	}
	if !slices.Contains(s.data.Folders, "/") {
		s.data.Folders = append([]string{"/"}, s.data.Folders...)
	}
	if s.data.Settings.HTTPPort <= 0 {
		s.data.Settings.HTTPPort = 4719
	}
	if s.data.Settings.DefaultChunkKB <= 0 {
		s.data.Settings.DefaultChunkKB = 1024
	}
	if s.data.Settings.DefaultConcurrency <= 0 {
		s.data.Settings.DefaultConcurrency = 6
	}
	if s.data.Settings.DownloadDir != normalizeDownloadDir(s.data.Settings.DownloadDir) {
		s.data.Settings.DownloadDir = normalizeDownloadDir(s.data.Settings.DownloadDir)
		migrated = true
	}
	if len(s.data.Endpoints) == 0 {
		s.data.Endpoints = endpoint.BuiltinEndpoints()
	}
	if migrated {
		_ = s.saveLocked()
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func CleanFolder(f string) string {
	f = strings.TrimSpace(strings.ReplaceAll(f, "\\", "/"))
	if f == "" || f == "/" {
		return "/"
	}
	if !strings.HasPrefix(f, "/") {
		f = "/" + f
	}
	f = strings.TrimRight(f, "/")
	if f == "" {
		return "/"
	}
	return f
}

func (s *Store) ListFiles(folder, query string) []FileRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	f := ""
	if folder != "" && folder != "*" {
		f = CleanFolder(folder)
	}
	out := make([]FileRecord, 0, len(s.data.Files))
	for _, rec := range s.data.Files {
		if f != "" && CleanFolder(rec.Folder) != f {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(rec.Name), q) {
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (s *Store) GetFile(id string) (FileRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.data.Files {
		if rec.ID == id {
			return rec, true
		}
	}
	return FileRecord{}, false
}

// FindByMD5 enables instant deduplication on re-upload (Issue #61).
func (s *Store) FindByMD5(md5Hex string) (FileRecord, bool) {
	if md5Hex == "" {
		return FileRecord{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.data.Files {
		if strings.EqualFold(rec.MD5, md5Hex) && rec.ShareCode != "" {
			return rec, true
		}
	}
	return FileRecord{}, false
}

func (s *Store) AddFile(rec FileRecord) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.ID == "" {
		b, _ := crypto.RandomBytes(8)
		rec.ID = fmt.Sprintf("f_%x", b)
	}
	rec.Folder = CleanFolder(rec.Folder)
	if rec.CreatedAt == 0 {
		rec.CreatedAt = time.Now().UnixMilli()
	}
	if !slices.Contains(s.data.Folders, rec.Folder) {
		s.data.Folders = append(s.data.Folders, rec.Folder)
	}
	// Replace same folder + name if exists (WebDAV PUT semantics)
	replaced := false
	for i := range s.data.Files {
		if CleanFolder(s.data.Files[i].Folder) == rec.Folder && s.data.Files[i].Name == rec.Name {
			s.data.Files[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		s.data.Files = append(s.data.Files, rec)
	}
	return rec, s.saveLocked()
}

func (s *Store) DeleteFiles(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	kept := s.data.Files[:0]
	for _, rec := range s.data.Files {
		if _, rm := set[rec.ID]; !rm {
			kept = append(kept, rec)
		}
	}
	s.data.Files = kept
	return s.saveLocked()
}

func (s *Store) ToggleFavorite(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Files {
		if s.data.Files[i].ID == id {
			s.data.Files[i].Favorite = !s.data.Files[i].Favorite
			return s.data.Files[i].Favorite, s.saveLocked()
		}
	}
	return false, errors.New("文件不存在")
}

func (s *Store) ListFolders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := slices.Clone(s.data.Folders)
	sort.Strings(out)
	return out
}

func (s *Store) CreateFolder(folder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := CleanFolder(folder)
	if !slices.Contains(s.data.Folders, f) {
		s.data.Folders = append(s.data.Folders, f)
	}
	return s.saveLocked()
}

// BatchMove moves multiple files AND multiple folders atomically to targetFolder (fixes Issue #58!).
func (s *Store) BatchMove(fileIDs []string, folders []string, targetFolder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dst := CleanFolder(targetFolder)
	if !slices.Contains(s.data.Folders, dst) {
		s.data.Folders = append(s.data.Folders, dst)
	}

	fileSet := make(map[string]struct{}, len(fileIDs))
	for _, id := range fileIDs {
		fileSet[id] = struct{}{}
	}
	for i := range s.data.Files {
		if _, ok := fileSet[s.data.Files[i].ID]; ok {
			s.data.Files[i].Folder = dst
		}
	}

	for _, rawSrc := range folders {
		src := CleanFolder(rawSrc)
		if src == "/" || src == dst || strings.HasPrefix(dst, src+"/") {
			continue
		}
		base := src[strings.LastIndex(src, "/")+1:]
		newPrefix := dst + "/" + base
		if dst == "/" {
			newPrefix = "/" + base
		}
		// Update folder list
		for i, f := range s.data.Folders {
			if f == src {
				s.data.Folders[i] = newPrefix
			} else if strings.HasPrefix(f, src+"/") {
				s.data.Folders[i] = newPrefix + strings.TrimPrefix(f, src)
			}
		}
		// Update all files under src
		for i := range s.data.Files {
			cf := CleanFolder(s.data.Files[i].Folder)
			if cf == src {
				s.data.Files[i].Folder = newPrefix
			} else if strings.HasPrefix(cf, src+"/") {
				s.data.Files[i].Folder = newPrefix + strings.TrimPrefix(cf, src)
			}
		}
	}
	// Deduplicate folders
	seen := map[string]struct{}{}
	dedup := make([]string, 0, len(s.data.Folders))
	for _, f := range s.data.Folders {
		cf := CleanFolder(f)
		if _, ok := seen[cf]; !ok {
			seen[cf] = struct{}{}
			dedup = append(dedup, cf)
		}
	}
	s.data.Folders = dedup
	return s.saveLocked()
}

func (s *Store) DeleteFolder(folder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := CleanFolder(folder)
	if src == "/" {
		return errors.New("不能删除根目录")
	}
	keptFolders := s.data.Folders[:0]
	for _, f := range s.data.Folders {
		if f != src && !strings.HasPrefix(f, src+"/") {
			keptFolders = append(keptFolders, f)
		}
	}
	s.data.Folders = keptFolders

	keptFiles := s.data.Files[:0]
	for _, rec := range s.data.Files {
		cf := CleanFolder(rec.Folder)
		if cf != src && !strings.HasPrefix(cf, src+"/") {
			keptFiles = append(keptFiles, rec)
		}
	}
	s.data.Files = keptFiles
	return s.saveLocked()
}

// Endpoints CRUD
func (s *Store) ListEndpoints() []endpoint.EndpointConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := slices.Clone(s.data.Endpoints)
	sort.Slice(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func (s *Store) ActiveEndpoints(preferredID string) []*endpoint.EndpointConfig {
	all := s.ListEndpoints()
	var out []*endpoint.EndpointConfig
	if preferredID != "" {
		for i := range all {
			if all[i].ID == preferredID && all[i].Enabled {
				cp := all[i]
				out = append(out, &cp)
			}
		}
	}
	for i := range all {
		if all[i].Enabled && all[i].ID != preferredID {
			cp := all[i]
			out = append(out, &cp)
		}
	}
	return out
}

func (s *Store) SaveEndpoint(cfg endpoint.EndpointConfig) (endpoint.EndpointConfig, error) {
	cfg.Normalize()
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.ID == "" {
		b, _ := crypto.RandomBytes(6)
		cfg.ID = fmt.Sprintf("ep_%x", b)
	}
	found := false
	for i := range s.data.Endpoints {
		if s.data.Endpoints[i].ID == cfg.ID {
			s.data.Endpoints[i] = cfg
			found = true
			break
		}
	}
	if !found {
		if cfg.Priority <= 0 {
			cfg.Priority = len(s.data.Endpoints) + 1
		}
		s.data.Endpoints = append(s.data.Endpoints, cfg)
	}
	return cfg, s.saveLocked()
}

func (s *Store) DeleteEndpoint(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.data.Endpoints[:0]
	for _, ep := range s.data.Endpoints {
		if ep.ID != id {
			kept = append(kept, ep)
		}
	}
	s.data.Endpoints = kept
	return s.saveLocked()
}

// Settings
func (s *Store) GetSettings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Settings
}

func (s *Store) SaveSettings(st Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.HTTPPort <= 0 {
		st.HTTPPort = 4719
	}
	if st.DefaultChunkKB <= 0 {
		st.DefaultChunkKB = 1024
	}
	if st.DefaultConcurrency <= 0 {
		st.DefaultConcurrency = 6
	}
	if st.DownloadDir == "" {
		st.DownloadDir = defaultDownloadDir
	}
	s.data.Settings = st
	return s.saveLocked()
}

// ExportMixList exports files as MixFile-compatible .mix_list JSON.
func (s *Store) ExportMixList(ids []string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	var items []sharecode.MixListItem
	for _, f := range s.data.Files {
		if len(set) > 0 {
			if _, ok := set[f.ID]; !ok {
				continue
			}
		}
		items = append(items, sharecode.MixListItem{
			Name:      f.Name,
			Size:      f.Size,
			ShareCode: f.ShareCode,
			Category:  f.Folder,
			MD5:       f.MD5,
		})
	}
	return json.MarshalIndent(items, "", "  ")
}

// ImportMixList imports a .mix_list JSON array into the store.
func (s *Store) ImportMixList(raw []byte) (int, error) {
	var items []sharecode.MixListItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return 0, fmt.Errorf("解析 mix_list 失败: %w", err)
	}
	count := 0
	for _, it := range items {
		if strings.TrimSpace(it.ShareCode) == "" {
			continue
		}
		info, err := sharecode.Parse(it.ShareCode)
		if err != nil {
			continue
		}
		name := it.Name
		if name == "" {
			name = info.FileName
		}
		size := it.Size
		if size <= 0 {
			size = info.FileSize
		}
		shortCode, _ := info.ShareCode(true)
		_, _ = s.AddFile(FileRecord{
			Name:      name,
			Size:      size,
			Folder:    it.Category,
			ShareCode: it.ShareCode,
			ShortCode: shortCode,
			MD5:       it.MD5,
		})
		count++
	}
	return count, nil
}

// ExportEncryptedBackup exports all files, folders, endpoints, and settings encrypted with passphrase (Issues #13, #47).
func (s *Store) ExportEncryptedBackup(passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("备份密码不能为空")
	}
	s.mu.RLock()
	raw, err := json.Marshal(s.data)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(passphrase))
	return crypto.EncryptAES(raw, key[:])
}

// ImportEncryptedBackup decrypts and merges a backup archive into the store.
func (s *Store) ImportEncryptedBackup(encrypted []byte, passphrase string) (int, error) {
	if strings.TrimSpace(passphrase) == "" {
		return 0, errors.New("备份密码不能为空")
	}
	key := sha256.Sum256([]byte(passphrase))
	plain, err := crypto.DecryptAES(encrypted, key[:])
	if err != nil {
		return 0, errors.New("解密失败：密码错误或备份文件已损坏")
	}
	var incoming stateData
	if err := json.Unmarshal(plain, &incoming); err != nil {
		return 0, fmt.Errorf("备份文件格式无效: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range incoming.Folders {
		cf := CleanFolder(f)
		if !slices.Contains(s.data.Folders, cf) {
			s.data.Folders = append(s.data.Folders, cf)
		}
	}
	existing := map[string]struct{}{}
	for _, f := range s.data.Files {
		existing[f.ShareCode] = struct{}{}
	}
	added := 0
	for _, f := range incoming.Files {
		if _, ok := existing[f.ShareCode]; !ok {
			s.data.Files = append(s.data.Files, f)
			existing[f.ShareCode] = struct{}{}
			added++
		}
	}
	epSeen := map[string]struct{}{}
	for _, ep := range s.data.Endpoints {
		epSeen[ep.ID] = struct{}{}
	}
	for _, ep := range incoming.Endpoints {
		if _, ok := epSeen[ep.ID]; !ok {
			s.data.Endpoints = append(s.data.Endpoints, ep)
		}
	}
	return added, s.saveLocked()
}
