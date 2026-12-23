package endpoint

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/xiaokuqwq/MixFile/internal/crypto"
)

type cacheEntry struct {
	val     string
	expires time.Time
}

var (
	jsCacheMu sync.RWMutex
	jsCache   = map[string]cacheEntry{}
	jsLockMu  sync.Mutex
)

// UploadChunkJS runs a MixFile-compatible JavaScript uploader script in a sandboxed goja VM.
// High tolerance: supports string, {url}, array, or raw text containing a URL as return value.
func UploadChunkJS(ctx context.Context, cfg *EndpointConfig, payload []byte, headSize int, logs *[]string) (uploadedURL string, referer string, err error) {
	cfg.Normalize()
	if strings.TrimSpace(cfg.Script) == "" {
		return "", "", errors.New("自定义 JS 端点脚本为空")
	}

	vm := goja.New()
	referer = cfg.Referer
	client := SharedHTTPClient(cfg.ProxyURL, cfg.InsecureTLS)
	_, defName, _ := crypto.DisguiseHeader(cfg.Disguise)
	fileName := cfg.FileName
	if fileName == "" {
		fileName = defName
	}

	// Enforce sandbox timeout via vm.Interrupt so broken scripts never hang the app.
	done := make(chan struct{})
	defer close(done)
	go func() {
		timer := time.NewTimer(cfg.Timeout())
		defer timer.Stop()
		select {
		case <-done:
		case <-ctx.Done():
			vm.Interrupt("context canceled")
		case <-timer.C:
			vm.Interrupt("JS 脚本执行超时")
		}
	}()

	_ = vm.Set("IMAGE_DATA", base64.StdEncoding.EncodeToString(payload))
	_ = vm.Set("HEAD_SIZE", headSize)
	_ = vm.Set("FILE_NAME", fileName)

	_ = vm.Set("setReferer", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) > 0 {
			referer = strings.TrimSpace(call.Argument(0).String())
		}
		return goja.Undefined()
	})

	_ = vm.Set("print", func(call goja.FunctionCall) goja.Value {
		if logs != nil {
			parts := make([]string, len(call.Arguments))
			for i, a := range call.Arguments {
				parts[i] = a.String()
			}
			*logs = append(*logs, strings.Join(parts, " "))
		}
		return goja.Undefined()
	})

	_ = vm.Set("btoa", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(base64.StdEncoding.EncodeToString([]byte(call.Argument(0).String())))
	})
	_ = vm.Set("atob", func(call goja.FunctionCall) goja.Value {
		b, e := base64.StdEncoding.DecodeString(call.Argument(0).String())
		if e != nil {
			panic(vm.NewGoError(e))
		}
		return vm.ToValue(string(b))
	})
	_ = vm.Set("encodeUrl", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(url.QueryEscape(call.Argument(0).String()))
	})
	_ = vm.Set("decodeUrl", func(call goja.FunctionCall) goja.Value {
		s, _ := url.QueryUnescape(call.Argument(0).String())
		return vm.ToValue(s)
	})
	_ = vm.Set("hash", func(call goja.FunctionCall) goja.Value {
		algo := strings.ToLower(strings.TrimSpace(call.Argument(0).String()))
		data := []byte(call.Argument(1).String())
		switch algo {
		case "md5":
			s := md5.Sum(data)
			return vm.ToValue(hex.EncodeToString(s[:]))
		case "sha1", "sha-1":
			s := sha1.Sum(data)
			return vm.ToValue(hex.EncodeToString(s[:]))
		default:
			s := sha256.Sum256(data)
			return vm.ToValue(hex.EncodeToString(s[:]))
		}
	})
	_ = vm.Set("putCache", func(call goja.FunctionCall) goja.Value {
		k := call.Argument(0).String()
		v := call.Argument(1).String()
		ttlSec := int64(3600)
		if len(call.Arguments) > 2 && !goja.IsUndefined(call.Argument(2)) {
			ttlSec = call.Argument(2).ToInteger()
		}
		jsCacheMu.Lock()
		jsCache[k] = cacheEntry{val: v, expires: time.Now().Add(time.Duration(ttlSec) * time.Second)}
		jsCacheMu.Unlock()
		return goja.Undefined()
	})
	_ = vm.Set("getCache", func(call goja.FunctionCall) goja.Value {
		k := call.Argument(0).String()
		jsCacheMu.RLock()
		ent, ok := jsCache[k]
		jsCacheMu.RUnlock()
		if !ok || time.Now().After(ent.expires) {
			return goja.Null()
		}
		return vm.ToValue(ent.val)
	})
	_ = vm.Set("lock", func(call goja.FunctionCall) goja.Value {
		fn, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			return goja.Undefined()
		}
		jsLockMu.Lock()
		defer jsLockMu.Unlock()
		res, e := fn(goja.Undefined())
		if e != nil {
			panic(e)
		}
		return res
	})

	doReq := func(method, reqURL string, bodyArg goja.Value, headersArg goja.Value, forceMultipart bool) goja.Value {
		var bodyReader io.Reader
		var ct string

		if bodyArg != nil && !goja.IsUndefined(bodyArg) && !goja.IsNull(bodyArg) {
			exp := bodyArg.Export()
			switch v := exp.(type) {
			case string:
				bodyReader = strings.NewReader(v)
			case map[string]any:
				// MixFile convention: map value [base64, filename, mime] => multipart file part!
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				for fk, fv := range v {
					if arr, ok := fv.([]any); ok && len(arr) >= 1 {
						b64, _ := arr[0].(string)
						raw, _ := base64.StdEncoding.DecodeString(b64)
						fn := "1.gif"
						if len(arr) >= 2 {
							if s, ok := arr[1].(string); ok && s != "" {
								fn = s
							}
						}
						mime := "application/octet-stream"
						if len(arr) >= 3 {
							if s, ok := arr[2].(string); ok && s != "" {
								mime = s
							}
						}
						h := make(textproto.MIMEHeader)
						h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fk, fn))
						h.Set("Content-Type", mime)
						part, _ := mw.CreatePart(h)
						_, _ = part.Write(raw)
					} else {
						_ = mw.WriteField(fk, fmt.Sprint(fv))
					}
				}
				_ = mw.Close()
				bodyReader = &buf
				ct = mw.FormDataContentType()
			default:
				_ = forceMultipart
				bodyReader = strings.NewReader(fmt.Sprint(v))
			}
		}

		reqCtx, cancel := context.WithTimeout(ctx, cfg.Timeout())
		defer cancel()
		req, rerr := http.NewRequestWithContext(reqCtx, strings.ToUpper(method), reqURL, bodyReader)
		if rerr != nil {
			panic(vm.NewGoError(rerr))
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		if headersArg != nil && !goja.IsUndefined(headersArg) && !goja.IsNull(headersArg) {
			if hm, ok := headersArg.Export().(map[string]any); ok {
				for hk, hv := range hm {
					req.Header.Set(hk, fmt.Sprint(hv))
				}
			}
		}
		resp, derr := client.Do(req)
		if derr != nil {
			panic(vm.NewGoError(derr))
		}
		defer resp.Body.Close()
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		respHeaders := map[string]string{}
		for k, vals := range resp.Header {
			if len(vals) > 0 {
				respHeaders[strings.ToLower(k)] = vals[0]
			}
		}
		return vm.ToValue(map[string]any{
			"statusCode": resp.StatusCode,
			"headers":    respHeaders,
			"text":       string(rb),
			"rawData":    base64.StdEncoding.EncodeToString(rb),
		})
	}

	_ = vm.Set("request", func(call goja.FunctionCall) goja.Value {
		method := call.Argument(0).String()
		reqURL := call.Argument(1).String()
		return doReq(method, reqURL, call.Argument(2), call.Argument(3), false)
	})
	_ = vm.Set("http", func(call goja.FunctionCall) goja.Value {
		method := call.Argument(0).String()
		reqURL := call.Argument(1).String()
		return doReq(method, reqURL, call.Argument(2), call.Argument(3), false)
	})
	_ = vm.Set("submitForm", func(call goja.FunctionCall) goja.Value {
		reqURL := call.Argument(0).String()
		return doReq("POST", reqURL, call.Argument(1), call.Argument(2), true)
	})

	val, rerr := vm.RunString(cfg.Script)
	if rerr != nil {
		return "", "", fmt.Errorf("JS 脚本运行错误: %w", rerr)
	}
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return "", "", errors.New("JS 脚本未返回上传后的链接")
	}

	// Generous return-value tolerance: string, object {url/data.url}, array [url], or fallback scan.
	rawStr := ""
	switch v := val.Export().(type) {
	case string:
		rawStr = strings.TrimSpace(v)
	case map[string]any:
		if u, ok := v["url"].(string); ok {
			rawStr = strings.TrimSpace(u)
		} else if d, ok := v["data"].(map[string]any); ok {
			if u, ok := d["url"].(string); ok {
				rawStr = strings.TrimSpace(u)
			}
		}
	case []any:
		if len(v) > 0 {
			rawStr = strings.TrimSpace(fmt.Sprint(v[0]))
		}
	default:
		rawStr = strings.TrimSpace(val.String())
	}

	// Pass through tolerant URL extractor so messy script outputs still work cleanly.
	tmpCfg := *cfg
	tmpCfg.AutoExtractURL = true
	extracted, err := ExtractURLTolerant([]byte(rawStr), nil, &tmpCfg)
	if err != nil {
		return "", "", err
	}
	return extracted, referer, nil
}
