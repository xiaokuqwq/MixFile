package endpoint

import "time"

// EndpointConfig defines a custom or preset upload/download endpoint.
// Every custom endpoint gets full MixFile parity: AES-256-GCM encryption,
// SHA-256 per-chunk tamper check, image header disguise, retries, proxy, and failover.
type EndpointConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // "http" | "js"
	Enabled     bool   `json:"enabled"`
	Priority    int    `json:"priority"`
	Description string `json:"description,omitempty"`

	// First-class MixFile security & transfer settings (shared by all custom endpoints)
	Encrypt     bool   `json:"encrypt"`       // Always default true (AES-256-GCM + SHA-256)
	Disguise    string `json:"disguise"`      // "gif" | "png" | "jpeg" | "webp" | "none"
	ChunkSizeKB int    `json:"chunk_size_kb"` // Default 1024 KB
	Concurrency int    `json:"concurrency"`   // Default 6
	Retries     int    `json:"retries"`       // Default 3
	TimeoutSec  int    `json:"timeout_sec"`   // Default 30
	ProxyURL    string `json:"proxy_url,omitempty"`
	InsecureTLS bool   `json:"insecure_tls,omitempty"`
	Referer     string `json:"referer,omitempty"`

	// Declarative HTTP custom endpoint fields
	UploadURL        string            `json:"upload_url,omitempty"`
	Method           string            `json:"method,omitempty"`            // "POST" | "PUT"
	BodyMode         string            `json:"body_mode,omitempty"`         // "multipart" | "raw"
	FileField        string            `json:"file_field,omitempty"`        // default "file"
	FileName         string            `json:"file_name,omitempty"`         // default disguise filename e.g. "1.gif"
	ContentType      string            `json:"content_type,omitempty"`      // default disguise mime
	Headers          map[string]string `json:"headers,omitempty"`
	QueryParams      map[string]string `json:"query_params,omitempty"`
	ExtraFormFields  map[string]string `json:"extra_form_fields,omitempty"`
	AcceptStatus     []int             `json:"accept_status,omitempty"`     // default 200..299
	ResponseJSONPath string            `json:"response_json_path,omitempty"`
	ResponseRegex    string            `json:"response_regex,omitempty"`
	URLTemplate      string            `json:"url_template,omitempty"`      // e.g. "https://cdn.example.com/{{url}}"
	StripQuery       bool              `json:"strip_query,omitempty"`
	AutoExtractURL   bool              `json:"auto_extract_url"`            // fallback URL scanner

	// JavaScript custom endpoint fields (goja VM, mixfile-scripts compatible)
	Script string `json:"script,omitempty"`
}

// Normalize fills sensible defaults without altering explicit user choices.
func (c *EndpointConfig) Normalize() {
	if c.Type == "" {
		c.Type = "http"
	}
	if c.Disguise == "" {
		c.Disguise = "gif"
	}
	if c.ChunkSizeKB <= 0 {
		c.ChunkSizeKB = 1024
	}
	if c.ChunkSizeKB > 20480 {
		c.ChunkSizeKB = 20480
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 6
	}
	if c.Concurrency > 32 {
		c.Concurrency = 32
	}
	if c.Retries <= 0 {
		c.Retries = 3
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 30
	}
	if c.Method == "" {
		if c.BodyMode == "raw" {
			c.Method = "PUT"
		} else {
			c.Method = "POST"
		}
	}
	if c.BodyMode == "" {
		c.BodyMode = "multipart"
	}
	if c.FileField == "" {
		c.FileField = "file"
	}
}

func (c *EndpointConfig) Timeout() time.Duration {
	if c.TimeoutSec <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.TimeoutSec) * time.Second
}

// TestResult reports one-click round-trip verification (encrypt -> upload -> download -> decrypt -> SHA-256).
type TestResult struct {
	OK           bool     `json:"ok"`
	UploadMS     int64    `json:"upload_ms"`
	DownloadMS   int64    `json:"download_ms"`
	TotalMS      int64    `json:"total_ms"`
	UploadedURL  string   `json:"uploaded_url,omitempty"`
	RefererUsed  string   `json:"referer_used,omitempty"`
	Disguise     string   `json:"disguise"`
	Encrypted    bool     `json:"encrypted"`
	SHA256Match  bool     `json:"sha256_match"`
	Logs         []string `json:"logs,omitempty"`
	Error        string   `json:"error,omitempty"`
}

// BuiltinTemplates returns ready-to-use templates for popular custom endpoints.
func BuiltinTemplates() []EndpointConfig {
	return []EndpointConfig{
		{
			ID:               "tpl-image-host",
			Name:             "通用图床 (Multipart / Lsky / Chevereto)",
			Type:             "http",
			Enabled:          true,
			Priority:         1,
			Description:      "适配绝大多数支持 multipart/form-data 的图床接口，内置 GIF 伪装与 AES-256-GCM 加密，自动提取返回链接。",
			Encrypt:          true,
			Disguise:         "gif",
			ChunkSizeKB:      1024,
			Concurrency:      6,
			Retries:          3,
			TimeoutSec:       30,
			UploadURL:        "https://your-image-host.example/api/v1/upload",
			Method:           "POST",
			BodyMode:         "multipart",
			FileField:        "file",
			FileName:         "1.gif",
			ContentType:      "image/gif",
			Headers:          map[string]string{"Authorization": "Bearer YOUR_TOKEN"},
			ResponseJSONPath: "data.links.url",
			AutoExtractURL:   true,
		},
		{
			ID:          "tpl-alist",
			Name:        "AList 自定义线路 (PUT 直传)",
			Type:        "http",
			Enabled:     true,
			Priority:    2,
			Description: "适配 AList /api/fs/put 或兼容 MixFile HTTP 上传端点（对应 Issue #37），支持 AES-256 加密分片。",
			Encrypt:     true,
			Disguise:    "gif",
			ChunkSizeKB: 2048,
			Concurrency: 6,
			Retries:     3,
			TimeoutSec:  45,
			UploadURL:   "https://your-alist.example/api/fs/put",
			Method:      "PUT",
			BodyMode:    "raw",
			Headers: map[string]string{
				"Authorization": "YOUR_ALIST_TOKEN",
				"File-Path":     "/mixfile/{{rand}}.gif",
			},
			AutoExtractURL: true,
		},
		{
			ID:          "tpl-js-script",
			Name:        "自定义 JS 线路 (兼容 mixfile-scripts)",
			Type:        "js",
			Enabled:     true,
			Priority:    3,
			Description: "完整兼容 InvertGeek/mixfile-scripts 脚本规范（request/setReferer/IMAGE_DATA/print），自动享受加密与 SHA-256 校验。",
			Encrypt:     true,
			Disguise:    "gif",
			ChunkSizeKB: 1024,
			Concurrency: 6,
			Retries:     3,
			TimeoutSec:  30,
			Script: `// 兼容 InvertGeek/mixfile-scripts 规范
// 可用变量: IMAGE_DATA (Base64加密分片), HEAD_SIZE, FILE_NAME
// 可用函数: request(method, url, formDataOrBody, headers), setReferer(url), print(msg), hash(algo, str)
const referer = "https://example.com/";
setReferer(referer);
const formData = { file: [IMAGE_DATA, FILE_NAME || "1.gif", "image/gif"] };
const res = request("POST", "https://your-host.example/upload", formData, { referer });
const data = JSON.parse(res.text);
// 支持直接返回 URL 字符串、对象 {url} 或任意含链接文本
data.url || data.data.url;
`,
		},
	}
}
