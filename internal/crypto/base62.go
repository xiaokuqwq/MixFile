package crypto

import (
	"math/bits"
)

const base62Alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

var base62DecodeTable = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(base62Alphabet); i++ {
		t[base62Alphabet[i]] = int8(i)
	}
	return t
}()

// Precomputed 62^10 = 839299365868340224 < 2^64.
// Batching 10 base62 digits per uint64 division cuts loop iterations ~10x.
const (
	base62Radix10 uint64 = 839299365868340224 // 62^10
	base62Chunk10        = 10
)

// EncodeBase62 encodes arbitrary bytes identically to mixfile-go's big.Int.Text(62)
// with leading 0x00 bytes mapped to leading '0' characters.
func EncodeBase62(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	zcount := 0
	for zcount < len(data) && data[zcount] == 0 {
		zcount++
	}
	if zcount == len(data) {
		buf := make([]byte, zcount+1)
		for i := range buf {
			buf[i] = '0'
		}
		return string(buf)
	}

	payload := data[zcount:]
	// Convert big-endian bytes into big-endian uint64 words on stack when small.
	nWords := (len(payload) + 7) / 8
	var stackWords [64]uint64
	var words []uint64
	if nWords <= len(stackWords) {
		words = stackWords[:nWords]
	} else {
		words = make([]uint64, nWords)
	}

	remBytes := len(payload) % 8
	idx := 0
	wIdx := 0
	if remBytes > 0 {
		var v uint64
		for i := 0; i < remBytes; i++ {
			v = (v << 8) | uint64(payload[idx])
			idx++
		}
		words[0] = v
		wIdx = 1
	}
	for idx < len(payload) {
		words[wIdx] = uint64(payload[idx])<<56 |
			uint64(payload[idx+1])<<48 |
			uint64(payload[idx+2])<<40 |
			uint64(payload[idx+3])<<32 |
			uint64(payload[idx+4])<<24 |
			uint64(payload[idx+5])<<16 |
			uint64(payload[idx+6])<<8 |
			uint64(payload[idx+7])
		idx += 8
		wIdx++
	}

	// Worst-case base62 length: ceil(len(payload) * 8 / log2(62)) <= len*11/8 + 16
	maxOut := zcount + len(payload)*11/8 + 20
	var stackOut [768]byte
	var out []byte
	if maxOut <= len(stackOut) {
		out = stackOut[:maxOut]
	} else {
		out = make([]byte, maxOut)
	}
	pos := len(out)

	start := 0
	for start < len(words) {
		var rem uint64
		for i := start; i < len(words); i++ {
			q, r := bits.Div64(rem, words[i], base62Radix10)
			words[i] = q
			rem = r
		}
		for start < len(words) && words[start] == 0 {
			start++
		}
		if start < len(words) {
			// Emit exact 10 digits (zero-padded) because more words remain.
			for k := 0; k < base62Chunk10; k++ {
				pos--
				out[pos] = base62Alphabet[rem%62]
				rem /= 62
			}
		} else {
			// Most significant chunk: emit without leading zeros.
			for rem > 0 {
				pos--
				out[pos] = base62Alphabet[rem%62]
				rem /= 62
			}
		}
	}
	for i := 0; i < zcount; i++ {
		pos--
		out[pos] = '0'
	}
	return string(out[pos:])
}

// DecodeBase62 decodes a base62 string identically to mixfile-go's basen.Decode.
func DecodeBase62(s string) ([]byte, bool) {
	if s == "" {
		return []byte{}, true
	}
	zcount := 0
	for zcount < len(s) && s[zcount] == '0' {
		zcount++
	}
	if zcount == len(s) {
		// big.Int.SetString("", 62) fails in upstream, but all-'0' represents leading zeros.
		return make([]byte, zcount), true
	}

	rest := s[zcount:]
	// Maximum uint64 words needed: ceil(len(rest) * log2(62) / 64) + 1
	maxWords := len(rest)/10 + 2
	var stackWords [64]uint64
	var words []uint64
	if maxWords <= len(stackWords) {
		words = stackWords[:0]
	} else {
		words = make([]uint64, 0, maxWords)
	}

	// Process up to 10 characters at a time into base62Radix10 (or smaller power for tail).
	for i := 0; i < len(rest); {
		chunkLen := base62Chunk10
		if i+chunkLen > len(rest) {
			chunkLen = len(rest) - i
		}
		var val uint64
		var mult uint64 = 1
		for k := 0; k < chunkLen; k++ {
			d := base62DecodeTable[rest[i+k]]
			if d < 0 {
				return nil, false
			}
			val = val*62 + uint64(d)
			mult *= 62
		}
		i += chunkLen

		// words = words * mult + val (little-endian word order)
		carry := val
		for j := 0; j < len(words); j++ {
			hi, lo := bits.Mul64(words[j], mult)
			lo, c := bits.Add64(lo, carry, 0)
			words[j] = lo
			carry = hi + c
		}
		if carry > 0 {
			words = append(words, carry)
		}
	}

	// Convert little-endian uint64 words to big-endian bytes without leading zeros.
	if len(words) == 0 {
		return make([]byte, zcount), true
	}
	top := words[len(words)-1]
	topBytes := 0
	for t := top; t > 0; t >>= 8 {
		topBytes++
	}
	totalLen := zcount + (len(words)-1)*8 + topBytes
	out := make([]byte, totalLen)
	pos := zcount
	for shift := (topBytes - 1) * 8; shift >= 0; shift -= 8 {
		out[pos] = byte(top >> shift)
		pos++
	}
	for j := len(words) - 2; j >= 0; j-- {
		w := words[j]
		out[pos] = byte(w >> 56)
		out[pos+1] = byte(w >> 48)
		out[pos+2] = byte(w >> 40)
		out[pos+3] = byte(w >> 32)
		out[pos+4] = byte(w >> 24)
		out[pos+5] = byte(w >> 16)
		out[pos+6] = byte(w >> 8)
		out[pos+7] = byte(w)
		pos += 8
	}
	return out, true
}
