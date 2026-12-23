package endpoint

import "time"

// EndpointConfig defines a built-in or custom upload/download endpoint.
type EndpointConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // "http" | "js"
	Builtin     bool   `json:"builtin,omitempty"`
	Enabled     bool   `json:"enabled"`
	Priority    int    `json:"priority"`
	Description string `json:"description,omitempty"`

	Encrypt     bool   `json:"encrypt"`
	Disguise    string `json:"disguise"`      // "gif" | "png" | "jpeg" | "webp" | "none"
	ChunkSizeKB int    `json:"chunk_size_kb"` // Default 1024 KB
	Concurrency int    `json:"concurrency"`   // Default 6
	Retries     int    `json:"retries"`       // Default 3
	TimeoutSec  int    `json:"timeout_sec"`   // Default 30
	ProxyURL    string `json:"proxy_url,omitempty"`
	InsecureTLS bool   `json:"insecure_tls,omitempty"`
	Referer     string `json:"referer,omitempty"`

	UploadURL        string            `json:"upload_url,omitempty"`
	Method           string            `json:"method,omitempty"`
	BodyMode         string            `json:"body_mode,omitempty"`
	FileField        string            `json:"file_field,omitempty"`
	FileName         string            `json:"file_name,omitempty"`
	ContentType      string            `json:"content_type,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	QueryParams      map[string]string `json:"query_params,omitempty"`
	ExtraFormFields  map[string]string `json:"extra_form_fields,omitempty"`
	AcceptStatus     []int             `json:"accept_status,omitempty"`
	ResponseJSONPath string            `json:"response_json_path,omitempty"`
	ResponseRegex    string            `json:"response_regex,omitempty"`
	URLTemplate      string            `json:"url_template,omitempty"`
	StripQuery       bool              `json:"strip_query,omitempty"`
	AutoExtractURL   bool              `json:"auto_extract_url"`

	Script string `json:"script,omitempty"`
}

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

type TestResult struct {
	OK          bool     `json:"ok"`
	UploadMS    int64    `json:"upload_ms"`
	DownloadMS  int64    `json:"download_ms"`
	TotalMS     int64    `json:"total_ms"`
	UploadedURL string   `json:"uploaded_url,omitempty"`
	RefererUsed string   `json:"referer_used,omitempty"`
	Disguise    string   `json:"disguise"`
	Encrypted   bool     `json:"encrypted"`
	SHA256Match bool     `json:"sha256_match"`
	Logs        []string `json:"logs,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// BuiltinEndpoints returns ready-to-use, live-verified public endpoints seeded on first launch.
func BuiltinEndpoints() []EndpointConfig {
	return []EndpointConfig{
		{
			ID:               "builtin-a1",
			Name:             "线路 A1",
			Type:             "http",
			Builtin:          true,
			Enabled:          true,
			Priority:         1,
			Encrypt:          true,
			Disguise:         "gif",
			ChunkSizeKB:      1024,
			Concurrency:      6,
			Retries:          3,
			TimeoutSec:       30,
			Referer:          "https://kf.flash.cn/",
			UploadURL:        "https://kf.flash.cn/service/upload",
			Method:           "POST",
			BodyMode:         "multipart",
			FileField:        "FileUploadForm[file]",
			FileName:         "1.gif",
			ContentType:      "image/gif",
			ExtraFormFields:  map[string]string{"flag": ""},
			ResponseJSONPath: "0.url",
			URLTemplate:      "https:{{url}}",
			AutoExtractURL:   true,
		},
		{
			ID:              "builtin-catbox",
			Name:            "Catbox",
			Type:            "http",
			Builtin:         true,
			Enabled:         true,
			Priority:        2,
			Encrypt:         true,
			Disguise:        "gif",
			ChunkSizeKB:     2048,
			Concurrency:     6,
			Retries:         3,
			TimeoutSec:      30,
			UploadURL:       "https://catbox.moe/user/api.php",
			Method:          "POST",
			BodyMode:        "multipart",
			FileField:       "fileToUpload",
			FileName:        "1.gif",
			ContentType:     "image/gif",
			ExtraFormFields: map[string]string{"reqtype": "fileupload"},
			AutoExtractURL:  true,
		},
		{
			ID:              "builtin-litterbox",
			Name:            "Litterbox (72h)",
			Type:            "http",
			Builtin:         true,
			Enabled:         false,
			Priority:        3,
			Encrypt:         true,
			Disguise:        "gif",
			ChunkSizeKB:     2048,
			Concurrency:     6,
			Retries:         3,
			TimeoutSec:      30,
			UploadURL:       "https://litterbox.catbox.moe/resources/internals/api.php",
			Method:          "POST",
			BodyMode:        "multipart",
			FileField:       "fileToUpload",
			FileName:        "1.gif",
			ContentType:     "image/gif",
			ExtraFormFields: map[string]string{"reqtype": "fileupload", "time": "72h"},
			AutoExtractURL:  true,
		},
	}
}

// BuiltinTemplates returns starter templates for creating custom endpoints.
func BuiltinTemplates() []EndpointConfig {
	return []EndpointConfig{
		{
			ID:               "tpl-image-host",
			Name:             "通用图床",
			Type:             "http",
			Enabled:          true,
			Priority:         10,
			Encrypt:          true,
			Disguise:         "gif",
			ChunkSizeKB:      1024,
			Concurrency:      6,
			Retries:          3,
			TimeoutSec:       30,
			UploadURL:        "https://your-host.example/api/v1/upload",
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
			Name:        "AList",
			Type:        "http",
			Enabled:     true,
			Priority:    11,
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
			Name:        "腾讯文档 (JS)",
			Type:        "js",
			Enabled:     true,
			Priority:    12,
			Encrypt:     true,
			Disguise:    "gif",
			ChunkSizeKB: 1024,
			Concurrency: 6,
			Retries:     3,
			TimeoutSec:  30,
			Script: `const cookie = "填写 docs.qq.com Cookie";
const referer = "https://docs.qq.com/";
setReferer(referer);
const formData = { file: [IMAGE_DATA, "1.gif", "image/gif"] };
const { text } = request("POST", "https://docs.qq.com/api/docsdata/image/upload", formData, { referer, cookie });
const data = JSON.parse(text);
data.url.split("?")[0];
`,
		},
	}
}
