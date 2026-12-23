package endpoint

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
)

var urlScanRe = regexp.MustCompile(`https?://[^\s"'<>\)\]\}\\]+`)

// UploadChunkHTTP uploads an already-encrypted (and disguised) chunk using a declarative HTTP endpoint.
func UploadChunkHTTP(ctx context.Context, cfg *EndpointConfig, payload []byte) (uploadedURL string, referer string, err error) {
	cfg.Normalize()
	if strings.TrimSpace(cfg.UploadURL) == "" {
		return "", "", errors.New("自定义 HTTP 端点缺少上传地址 (upload_url)")
	}

	_, defName, defMime := crypto.DisguiseHeader(cfg.Disguise)
	fileName := cfg.FileName
	if fileName == "" {
		fileName = defName
	}
	contentType := cfg.ContentType
	if contentType == "" {
		contentType = defMime
	}

	// Support {{rand}} placeholder in upload URL, headers, and filename for endpoints like AList/S3.
	randHex := randomHex8()
	expand := func(s string) string {
		s = strings.ReplaceAll(s, "{{rand}}", randHex)
		s = strings.ReplaceAll(s, "{{filename}}", fileName)
		return s
	}

	targetURL := expand(cfg.UploadURL)
	if len(cfg.QueryParams) > 0 {
		u, uerr := url.Parse(targetURL)
		if uerr != nil {
			return "", "", fmt.Errorf("无效的上传地址: %w", uerr)
		}
		q := u.Query()
		for k, v := range cfg.QueryParams {
			q.Set(k, expand(v))
		}
		u.RawQuery = q.Encode()
		targetURL = u.String()
	}

	var body io.Reader
	var reqCT string

	if strings.EqualFold(cfg.BodyMode, "raw") {
		body = bytes.NewReader(payload)
		reqCT = contentType
	} else {
		var buf bytes.Buffer
		buf.Grow(len(payload) + 512)
		mw := multipart.NewWriter(&buf)
		for k, v := range cfg.ExtraFormFields {
			_ = mw.WriteField(k, expand(v))
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, cfg.FileField, expand(fileName)))
		h.Set("Content-Type", contentType)
		part, perr := mw.CreatePart(h)
		if perr != nil {
			return "", "", perr
		}
		if _, werr := part.Write(payload); werr != nil {
			return "", "", werr
		}
		if cerr := mw.Close(); cerr != nil {
			return "", "", cerr
		}
		body = &buf
		reqCT = mw.FormDataContentType()
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, cfg.Timeout())
	defer cancel()

	req, err := http.NewRequestWithContext(ctxTimeout, strings.ToUpper(cfg.Method), targetURL, body)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	if reqCT != "" {
		req.Header.Set("Content-Type", reqCT)
	}
	if cfg.Referer != "" {
		req.Header.Set("Referer", cfg.Referer)
	}
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, expand(v))
		}
	}

	client := SharedHTTPClient(cfg.ProxyURL, cfg.InsecureTLS)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("HTTP 上传请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return "", "", fmt.Errorf("读取上传响应失败: %w", err)
	}

	if !statusAccepted(resp.StatusCode, cfg.AcceptStatus) {
		snippet := string(respBytes)
		if len(snippet) > 280 {
			snippet = snippet[:280] + "..."
		}
		return "", "", fmt.Errorf("上传被拒绝 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(snippet))
	}

	extracted, err := ExtractURLTolerant(respBytes, resp.Header, cfg)
	if err != nil {
		return "", "", err
	}
	ref := cfg.Referer
	if respRef := strings.TrimSpace(resp.Header.Get("X-MixFile-Referer")); respRef != "" {
		ref = respRef
	}
	return extracted, ref, nil
}

func statusAccepted(code int, accept []int) bool {
	if len(accept) == 0 {
		return code >= 200 && code < 300
	}
	for _, a := range accept {
		if code == a {
			return true
		}
	}
	return false
}

// ExtractURLTolerant extracts a usable URL from messy real-world image hosts / storage APIs:
// 1. Explicit JSON path (dot/bracket syntax, e.g. data.links.url or files.0.url)
// 2. Explicit Regex (first capture group or full match)
// 3. HTTP Location header (for 201/302 responses)
// 4. Plain-text response that is already a URL
// 5. Fallback auto-scanner across JSON/HTML/text (handles escaped slashes https://...)
// Finally applies optional URLTemplate and StripQuery.
func ExtractURLTolerant(body []byte, headers http.Header, cfg *EndpointConfig) (string, error) {
	text := strings.TrimSpace(string(body))
	var rawURL string

	// 1. JSON Path
	if cfg.ResponseJSONPath != "" {
		if v, ok := extractJSONPath(body, cfg.ResponseJSONPath); ok && v != "" {
			rawURL = v
		}
	}

	// 2. Regex
	if rawURL == "" && cfg.ResponseRegex != "" {
		if re, err := regexp.Compile(cfg.ResponseRegex); err == nil {
			if m := re.FindStringSubmatch(text); len(m) > 0 {
				if len(m) > 1 && m[1] != "" {
					rawURL = m[1]
				} else {
					rawURL = m[0]
				}
			}
		}
	}

	// 3. Location header
	if rawURL == "" && headers != nil {
		if loc := strings.TrimSpace(headers.Get("Location")); loc != "" {
			rawURL = loc
		}
	}

	// 4. Direct plain-text URL
	if rawURL == "" && (strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://")) && !strings.ContainsAny(text, " \t\r\n") {
		rawURL = text
	}

	// 5. High-tolerance fallback scanner (unescapes / from JSON)
	if rawURL == "" && cfg.AutoExtractURL {
		unescaped := strings.ReplaceAll(text, `\/`, "/")
		if m := urlScanRe.FindString(unescaped); m != "" {
			rawURL = strings.TrimRight(m, ",.;\"'")
		}
	}

	if rawURL == "" {
		snippet := text
		if len(snippet) > 220 {
			snippet = snippet[:220] + "..."
		}
		return "", fmt.Errorf("无法从响应中提取文件链接 (请检查 JSON路径/正则): %s", snippet)
	}

	rawURL = strings.TrimSpace(strings.ReplaceAll(rawURL, `\/`, "/"))
	if cfg.URLTemplate != "" {
		rawURL = strings.ReplaceAll(cfg.URLTemplate, "{{url}}", rawURL)
	} else if strings.HasPrefix(rawURL, "//") {
		rawURL = "https:" + rawURL
	}
	if cfg.StripQuery {
		if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
			rawURL = rawURL[:idx]
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("提取到的链接格式无效: %q", rawURL)
	}
	return rawURL, nil
}

func extractJSONPath(body []byte, path string) (string, bool) {
	var cur any
	if err := json.Unmarshal(body, &cur); err != nil {
		return "", false
	}
	path = strings.TrimPrefix(strings.TrimSpace(path), "$.")
	path = strings.TrimPrefix(path, "$")
	path = strings.ReplaceAll(path, "[", ".")
	path = strings.ReplaceAll(path, "]", "")
	parts := strings.Split(path, ".")
	for _, p := range parts {
		if p == "" {
			continue
		}
		switch node := cur.(type) {
		case map[string]any:
			val, ok := node[p]
			if !ok {
				return "", false
			}
			cur = val
		case []any:
			idx, err := strconv.Atoi(p)
			if err != nil || idx < 0 || idx >= len(node) {
				return "", false
			}
			cur = node[idx]
		default:
			return "", false
		}
	}
	switch v := cur.(type) {
	case string:
		return strings.TrimSpace(v), true
	default:
		return "", false
	}
}

func randomHex8() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
