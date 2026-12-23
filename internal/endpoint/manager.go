package endpoint

import (
	"bytes"
	"context"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
)

// UploadEncryptedChunk encrypts (when cfg.Encrypt is true), wraps with disguise header,
// uploads with exponential-backoff retries, and appends #<sha256_base62> tamper-proof fragment.
func UploadEncryptedChunk(
	ctx context.Context,
	cfg *EndpointConfig,
	plain []byte,
	aead cipher.AEAD,
	logs *[]string,
) (chunkURL string, referer string, headSize int, err error) {
	cfg.Normalize()
	head, _, _ := crypto.DisguiseHeader(cfg.Disguise)
	headSize = len(head)

	var payload []byte
	var bufPtr *[]byte
	if cfg.Encrypt && aead != nil {
		bufPtr = crypto.GetBuffer(headSize + len(plain) + crypto.Overhead)
		defer crypto.PutBuffer(bufPtr)
		payload, err = crypto.EncryptWithAEAD((*bufPtr)[:0], head, plain, aead)
		if err != nil {
			return "", "", 0, err
		}
	} else {
		payload = make([]byte, headSize+len(plain))
		copy(payload, head)
		copy(payload[headSize:], plain)
	}

	var lastErr error
	for attempt := 0; attempt < cfg.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", "", 0, ctx.Err()
			case <-time.After(time.Duration(150*(1<<(attempt-1))) * time.Millisecond):
			}
		}

		var u, ref string
		if strings.EqualFold(cfg.Type, "js") {
			u, ref, lastErr = UploadChunkJS(ctx, cfg, payload, headSize, logs)
		} else {
			u, ref, lastErr = UploadChunkHTTP(ctx, cfg, payload)
		}
		if lastErr == nil {
			// Append SHA-256 fragment of plaintext for tamper detection (MixFile standard).
			hashFrag := crypto.HashSHA256Base62(plain)
			parsed, perr := url.Parse(u)
			if perr == nil {
				parsed.Fragment = hashFrag
				u = parsed.String()
			}
			return u, ref, headSize, nil
		}
	}
	return "", "", 0, lastErr
}

// UploadWithFailover tries endpoints in priority order until one succeeds (addresses Issue #45).
func UploadWithFailover(
	ctx context.Context,
	endpoints []*EndpointConfig,
	plain []byte,
	aead cipher.AEAD,
) (chunkURL string, referer string, headSize int, usedID string, err error) {
	if len(endpoints) == 0 {
		return "", "", 0, "", errors.New("没有可用的上传线路，请先在「自定义线路」中配置或启用至少一条线路")
	}
	var errs []string
	for _, ep := range endpoints {
		if ep == nil || !ep.Enabled {
			continue
		}
		u, ref, hs, uerr := UploadEncryptedChunk(ctx, ep, plain, aead, nil)
		if uerr == nil {
			return u, ref, hs, ep.ID, nil
		}
		errs = append(errs, fmt.Sprintf("[%s] %v", ep.Name, uerr))
	}
	if len(errs) == 0 {
		return "", "", 0, "", errors.New("所有线路均已禁用")
	}
	return "", "", 0, "", fmt.Errorf("所有线路上传失败: %s", strings.Join(errs, "; "))
}

// FetchAndDecryptChunk downloads a MixFile chunk, strips headSize, decrypts AES-GCM, and verifies SHA-256 fragment.
func FetchAndDecryptChunk(
	ctx context.Context,
	targetURL string,
	referer string,
	headSize int,
	aead cipher.AEAD,
	limit int,
	proxyURL string,
	insecureTLS bool,
) ([]byte, error) {
	if limit <= 0 {
		limit = 20 * 1024 * 1024
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	client := SharedHTTPClient(proxyURL, insecureTLS)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载分片失败: HTTP %d", resp.StatusCode)
	}

	maxSize := int64(limit + headSize + crypto.Overhead)
	if resp.ContentLength > maxSize {
		return nil, crypto.ErrChunkTooLarge
	}

	if headSize > 0 {
		if _, err := io.CopyN(io.Discard, resp.Body, int64(headSize)); err != nil {
			return nil, fmt.Errorf("跳过伪装头部失败: %w", err)
		}
	}

	var plain []byte
	if aead != nil {
		plain, err = crypto.DecryptAESStream(resp.Body, aead, limit)
		if err != nil {
			return nil, err
		}
	} else {
		plain, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		if err != nil {
			return nil, err
		}
		if len(plain) > limit {
			return nil, crypto.ErrChunkTooLarge
		}
	}

	// Verify MixFile SHA-256 fragment if present
	if u, perr := url.Parse(targetURL); perr == nil && u.Fragment != "" {
		expected := strings.TrimSpace(u.Fragment)
		actual := crypto.HashSHA256Base62(plain)
		if !strings.EqualFold(actual, expected) {
			return nil, fmt.Errorf("分片校验失败，文件可能遭到篡改: %s != %s", actual, expected)
		}
	}

	return plain, nil
}

// TestEndpoint performs a complete one-click round-trip verification:
// random payload -> AES-256 encrypt + header disguise -> upload -> download -> decrypt -> SHA-256 verify.
func TestEndpoint(ctx context.Context, cfg *EndpointConfig) TestResult {
	cfg.Normalize()
	res := TestResult{
		Disguise:  cfg.Disguise,
		Encrypted: cfg.Encrypt,
	}
	t0 := time.Now()

	plain, err := crypto.RandomBytes(16 * 1024) // 16 KB test chunk
	if err != nil {
		res.Error = err.Error()
		return res
	}
	var aead cipher.AEAD
	if cfg.Encrypt {
		key, _ := crypto.RandomBytes(32)
		aead, err = crypto.NewGCM(key)
		if err != nil {
			res.Error = err.Error()
			return res
		}
	}

	var logs []string
	tUp := time.Now()
	chunkURL, ref, headSize, err := UploadEncryptedChunk(ctx, cfg, plain, aead, &logs)
	res.UploadMS = time.Since(tUp).Milliseconds()
	res.Logs = logs
	if err != nil {
		res.TotalMS = time.Since(t0).Milliseconds()
		res.Error = err.Error()
		return res
	}
	res.UploadedURL = chunkURL
	res.RefererUsed = ref

	tDown := time.Now()
	got, err := FetchAndDecryptChunk(ctx, chunkURL, ref, headSize, aead, 2*1024*1024, cfg.ProxyURL, cfg.InsecureTLS)
	res.DownloadMS = time.Since(tDown).Milliseconds()
	res.TotalMS = time.Since(t0).Milliseconds()
	if err != nil {
		res.Error = fmt.Sprintf("上传成功但回读验证失败: %v", err)
		return res
	}
	if !bytes.Equal(plain, got) {
		res.Error = "回读内容与原始内容不一致"
		return res
	}
	res.SHA256Match = true
	res.OK = true
	return res
}
