package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sync"
)

// MixFile uses AES-GCM with 12-byte IV and 12-byte (96-bit) authentication tag.
// Wire format: [12B IV][ciphertext][12B Tag].
const (
	IVSize  = 12
	TagSize = 12
	Overhead = IVSize + TagSize
)

// ErrChunkTooLarge signals a chunk exceeded the configured size limit (non-retryable).
var ErrChunkTooLarge = errors.New("分片文件过大")

// ErrShortData signals ciphertext is shorter than IV + Tag.
var ErrShortData = errors.New("加密数据长度不足")

// Built-in minimal valid image headers for disguising encrypted chunks.
var (
	// Minimal 1x1 transparent GIF89a (43 bytes)
	DisguiseGIF = []byte{
		0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00,
		0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21,
		0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00,
		0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
		0x01, 0x00, 0x3b,
	}
	// Minimal 1x1 transparent PNG (67 bytes)
	DisguisePNG = []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
		0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
		0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	// Minimal 1x1 JPEG (107 bytes)
	DisguiseJPEG = []byte{
		0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46, 0x00, 0x01,
		0x01, 0x01, 0x00, 0x48, 0x00, 0x48, 0x00, 0x00, 0xff, 0xdb, 0x00, 0x43,
		0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc0, 0x00, 0x0b, 0x08, 0x00,
		0x01, 0x00, 0x01, 0x01, 0x01, 0x11, 0x00, 0xff, 0xd9,
	}
	// Minimal 1x1 lossless WebP (44 bytes)
	DisguiseWebP = []byte{
		0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50,
		0x56, 0x50, 0x38, 0x4c, 0x17, 0x00, 0x00, 0x00, 0x2f, 0x00, 0x00, 0x00,
		0x10, 0x07, 0x10, 0x11, 0x11, 0x88, 0x88, 0xfe, 0x07, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
)

// DisguiseHeader returns the header bytes, default filename, and MIME type for a disguise mode.
func DisguiseHeader(mode string) (header []byte, filename string, mime string) {
	switch mode {
	case "none", "raw", "":
		return nil, "data.bin", "application/octet-stream"
	case "png":
		return DisguisePNG, "image.png", "image/png"
	case "jpeg", "jpg":
		return DisguiseJPEG, "image.jpg", "image/jpeg"
	case "webp":
		return DisguiseWebP, "image.webp", "image/webp"
	default: // "gif"
		return DisguiseGIF, "1.gif", "image/gif"
	}
}

// RandomBytes returns n cryptographically random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

// NewGCM creates a MixFile-compatible AES-GCM AEAD (12-byte tag).
// Supports 16-byte (AES-128) and 32-byte (AES-256) keys.
func NewGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithTagSize(block, TagSize)
}

// EncryptWithAEAD encrypts plaintext into dst with optional disguise header prefix:
// [header][12B IV][ciphertext][12B Tag]. Reuses dst capacity when large enough.
func EncryptWithAEAD(dst, header, plaintext []byte, aead cipher.AEAD) ([]byte, error) {
	need := len(header) + IVSize + len(plaintext) + TagSize
	if cap(dst) < need {
		dst = make([]byte, 0, need)
	} else {
		dst = dst[:0]
	}
	dst = append(dst, header...)
	ivStart := len(dst)
	dst = dst[:ivStart+IVSize]
	if _, err := io.ReadFull(rand.Reader, dst[ivStart:ivStart+IVSize]); err != nil {
		return nil, err
	}
	iv := dst[ivStart : ivStart+IVSize]
	return aead.Seal(dst, iv, plaintext, nil), nil
}

// EncryptAES encrypts plaintext with key -> [12B IV][ciphertext][12B Tag].
func EncryptAES(plaintext, key []byte) ([]byte, error) {
	aead, err := NewGCM(key)
	if err != nil {
		return nil, err
	}
	return EncryptWithAEAD(nil, nil, plaintext, aead)
}

// DecryptWithAEAD decrypts [12B IV][ciphertext][12B Tag] into dst (can alias data[IVSize:0] for in-place zero-alloc).
func DecryptWithAEAD(dst, data []byte, aead cipher.AEAD) ([]byte, error) {
	if len(data) < Overhead {
		return nil, ErrShortData
	}
	iv := data[:IVSize]
	ct := data[IVSize:]
	return aead.Open(dst, iv, ct, nil)
}

// DecryptAES decrypts [12B IV][ciphertext][12B Tag] with key.
func DecryptAES(data, key []byte) ([]byte, error) {
	aead, err := NewGCM(key)
	if err != nil {
		return nil, err
	}
	return DecryptWithAEAD(nil, data, aead)
}

// DecryptAESStream reads a bounded encrypted chunk from r and decrypts it using a pooled buffer.
func DecryptAESStream(r io.Reader, aead cipher.AEAD, limit int) ([]byte, error) {
	maxRead := limit + Overhead
	bufPtr := GetBuffer(maxRead + 1)
	defer PutBuffer(bufPtr)

	buf := (*bufPtr)[:0]
	// Read up to maxRead+1 bytes without extra io.ReadAll growth allocations.
	tmp := (*bufPtr)[:cap(*bufPtr)]
	total := 0
	for total < maxRead+1 {
		n, err := r.Read(tmp[total : maxRead+1])
		total += n
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read encrypted stream: %w", err)
		}
	}
	if total > maxRead {
		return nil, ErrChunkTooLarge
	}
	if total < Overhead {
		return nil, ErrShortData
	}
	buf = tmp[:total]
	// Decrypt into a fresh tightly sized slice owned by caller.
	plain := make([]byte, 0, total-Overhead)
	return aead.Open(plain, buf[:IVSize], buf[IVSize:], nil)
}

// HashSHA256Base62 returns the MixFile-compatible Base62-encoded SHA-256 digest.
func HashSHA256Base62(data []byte) string {
	sum := sha256.Sum256(data)
	return EncodeBase62(sum[:])
}

// Size-classed buffer pool to keep RSS flat under heavy concurrent transfers.
const (
	poolClassSmall = 64 * 1024       // 64 KB
	poolClassMed   = 1024 * 1024     // 1 MB
	poolClassLarge = 4*1024*1024 + 4096 // ~4 MB
)

var (
	smallPool = sync.Pool{New: func() any { b := make([]byte, poolClassSmall); return &b }}
	medPool   = sync.Pool{New: func() any { b := make([]byte, poolClassMed); return &b }}
	largePool = sync.Pool{New: func() any { b := make([]byte, poolClassLarge); return &b }}
)

// GetBuffer retrieves a pooled byte slice with capacity >= size.
func GetBuffer(size int) *[]byte {
	switch {
	case size <= poolClassSmall:
		return smallPool.Get().(*[]byte)
	case size <= poolClassMed:
		return medPool.Get().(*[]byte)
	case size <= poolClassLarge:
		return largePool.Get().(*[]byte)
	default:
		b := make([]byte, size)
		return &b
	}
}

// PutBuffer returns a buffer to its matching pool (oversized buffers are left to GC).
func PutBuffer(p *[]byte) {
	if p == nil {
		return
	}
	c := cap(*p)
	switch c {
	case poolClassSmall:
		smallPool.Put(p)
	case poolClassMed:
		medPool.Put(p)
	case poolClassLarge:
		largePool.Put(p)
	}
}
