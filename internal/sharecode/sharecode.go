package sharecode

import (
	"bytes"
	"compress/gzip"
	"crypto/cipher"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/xiaokuqwq/MixFile/internal/crypto"
)

const Scheme = "mf://"

// Fixed MixFile share-code key: md5("123"), initialized once with cached AEAD.
var (
	shareKeyOnce sync.Once
	shareAEAD    cipher.AEAD
)

func getShareAEAD() cipher.AEAD {
	shareKeyOnce.Do(func() {
		sum := md5.Sum([]byte("123"))
		aead, err := crypto.NewGCM(sum[:])
		if err != nil {
			panic(err)
		}
		shareAEAD = aead
	})
	return shareAEAD
}

// MixShareInfo matches InvertGeek/MixFile's exact JSON wire format.
type MixShareInfo struct {
	FileName   string `json:"f"`
	FileSize   int64  `json:"s"`
	HeadSize   int    `json:"h"`
	URL        string `json:"u"`
	Key        string `json:"k"`
	Referer    string `json:"r"`
	CachedCode string `json:"-"`
}

// Encode encodes MixShareInfo to its raw Base62 payload (without mf:// prefix).
func (m *MixShareInfo) Encode() (string, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	enc, err := crypto.EncryptWithAEAD(nil, nil, raw, getShareAEAD())
	if err != nil {
		return "", err
	}
	return crypto.EncodeBase62(enc), nil
}

// ShareCode returns either the standard long share code ("mf://<base62>")
// or the MixFile invisible-char short share code (U+FE00..U+FE0F + 8-char suffix).
func (m *MixShareInfo) ShareCode(short bool) (string, error) {
	payload, err := m.Encode()
	if err != nil {
		return "", err
	}
	if !short {
		return Scheme + payload, nil
	}
	var sb strings.Builder
	sb.Grow(len(Scheme) + len(payload)*6 + 8)
	sb.WriteString(Scheme)
	encodeInvisible(&sb, payload)
	if len(payload) > 8 {
		sb.WriteString(payload[:8])
	} else {
		sb.WriteString(payload)
	}
	return sb.String(), nil
}

// Parse decodes a long or short MixFile share code (tolerant of whitespace, quotes, or URL wrappers).
func Parse(input string) (*MixShareInfo, error) {
	s := strings.TrimSpace(input)
	s = strings.Trim(s, "\"'`")
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("分享码为空")
	}

	// Try invisible-char short code first if variation selectors are present.
	if decoded, ok := decodeInvisible(s); ok && decoded != "" {
		if info, err := decodePayload(decoded); err == nil {
			info.CachedCode = decoded
			return info, nil
		}
	}
	info, err := decodePayload(s)
	if err != nil {
		return nil, err
	}
	info.CachedCode = s
	return info, nil
}

func decodePayload(base62Str string) (*MixShareInfo, error) {
	raw, ok := crypto.DecodeBase62(base62Str)
	if !ok || len(raw) < crypto.Overhead {
		return nil, errors.New("无效的 MixFile 分享码")
	}
	plain, err := crypto.DecryptWithAEAD(nil, raw, getShareAEAD())
	if err != nil {
		return nil, errors.New("分享码解密失败或已损坏")
	}
	var info MixShareInfo
	if err := json.Unmarshal(plain, &info); err != nil {
		return nil, errors.New("分享码 JSON 格式无效")
	}
	if info.URL == "" || info.Key == "" {
		return nil, errors.New("分享码缺少必要字段")
	}
	return &info, nil
}

// encodeInvisible encodes ASCII bytes as hex nibbles mapped to U+FE00..U+FE0F (matches ShareCode.kt).
func encodeInvisible(sb *strings.Builder, data string) {
	var runeBuf [3]byte
	for i := 0; i < len(data); i++ {
		b := data[i]
		hi := rune(0xFE00) + rune(b>>4)
		lo := rune(0xFE00) + rune(b&0x0F)
		n := utf8.EncodeRune(runeBuf[:], hi)
		sb.Write(runeBuf[:n])
		n = utf8.EncodeRune(runeBuf[:], lo)
		sb.Write(runeBuf[:n])
	}
}

func decodeInvisible(s string) (string, bool) {
	// Fast scan for any U+FE00..U+FE0F variation selector runes.
	var hexBuf []byte
	for _, r := range s {
		if r >= 0xFE00 && r <= 0xFE0F {
			nibble := byte(r - 0xFE00)
			if nibble < 10 {
				hexBuf = append(hexBuf, '0'+nibble)
			} else {
				hexBuf = append(hexBuf, 'a'+(nibble-10))
			}
		}
	}
	if len(hexBuf) == 0 || len(hexBuf)%2 != 0 {
		return "", false
	}
	out := make([]byte, hex.DecodedLen(len(hexBuf)))
	if _, err := hex.Decode(out, hexBuf); err != nil {
		return "", false
	}
	return string(out), true
}

// MixFileIndex is the gzipped JSON chunk manifest stored at MixShareInfo.URL.
type MixFileIndex struct {
	ChunkSize int      `json:"chunk_size"`
	FileSize  int64    `json:"file_size"`
	Version   int64    `json:"version"`
	FileList  []string `json:"file_list"`
}

// ChunkRange represents a chunk URL and byte offset within that chunk for Range requests.
type ChunkRange struct {
	Index  int
	URL    string
	Offset int
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

var gzipReaderPool = sync.Pool{}

// MarshalIndex serializes MixFileIndex to Gzipped JSON using pooled gzip writers.
func (m *MixFileIndex) MarshalIndex() ([]byte, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(len(raw)/2 + 64)
	w := gzipWriterPool.Get().(*gzip.Writer)
	w.Reset(&buf)
	if _, err := w.Write(raw); err != nil {
		gzipWriterPool.Put(w)
		return nil, err
	}
	if err := w.Close(); err != nil {
		gzipWriterPool.Put(w)
		return nil, err
	}
	gzipWriterPool.Put(w)
	return buf.Bytes(), nil
}

// UnmarshalIndex parses a Gzipped JSON MixFileIndex using pooled gzip readers.
func UnmarshalIndex(data []byte) (*MixFileIndex, error) {
	br := bytes.NewReader(data)
	var r *gzip.Reader
	if pooled := gzipReaderPool.Get(); pooled != nil {
		r = pooled.(*gzip.Reader)
		if err := r.Reset(br); err != nil {
			gzipReaderPool.Put(r)
			return nil, err
		}
	} else {
		var err error
		r, err = gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		_ = r.Close()
		gzipReaderPool.Put(r)
	}()

	raw, err := io.ReadAll(io.LimitReader(r, 64*1024*1024))
	if err != nil {
		return nil, err
	}
	var idx MixFileIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, err
	}
	if idx.ChunkSize <= 0 {
		return nil, errors.New("索引分片大小无效")
	}
	return &idx, nil
}

// ChunksFromOffset returns the chunk list starting at byte offset startRange.
func (m *MixFileIndex) ChunksFromOffset(startRange int64) []ChunkRange {
	if m.ChunkSize <= 0 || startRange < 0 {
		return nil
	}
	startIdx := int(startRange / int64(m.ChunkSize))
	startOff := int(startRange % int64(m.ChunkSize))
	if startIdx >= len(m.FileList) {
		return nil
	}
	sub := m.FileList[startIdx:]
	res := make([]ChunkRange, len(sub))
	for i, u := range sub {
		off := 0
		if i == 0 {
			off = startOff
		}
		res[i] = ChunkRange{Index: startIdx + i, URL: u, Offset: off}
	}
	return res
}

// MixListItem represents one entry in a MixFile .mix_list batch archive.
type MixListItem struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	ShareCode string `json:"share_code"`
	Category  string `json:"category,omitempty"`
	MD5       string `json:"md5,omitempty"`
}
