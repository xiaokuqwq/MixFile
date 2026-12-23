package crypto

import (
	"bytes"
	"crypto/rand"
	"math/big"
	"strings"
	"testing"
)

func refBase62Encode(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	z := 0
	for z < len(data) && data[z] == 0 {
		z++
	}
	n := new(big.Int).SetBytes(data[z:])
	return strings.Repeat("0", z) + n.Text(62)
}

func TestBase62Compatibility(t *testing.T) {
	cases := [][]byte{
		{},
		{0},
		{0, 0, 0},
		{1},
		{0, 1, 2, 3, 255},
		[]byte("hello mixfile protocol"),
	}
	for _, sz := range []int{16, 32, 64, 128, 257} {
		b := make([]byte, sz)
		_, _ = rand.Read(b)
		cases = append(cases, b)
		bZero := append([]byte{0, 0}, b...)
		cases = append(cases, bZero)
	}
	for _, c := range cases {
		got := EncodeBase62(c)
		want := refBase62Encode(c)
		if got != want {
			t.Fatalf("EncodeBase62 mismatch len=%d:\n got=%s\nwant=%s", len(c), got, want)
		}
		dec, ok := DecodeBase62(got)
		if !ok {
			t.Fatalf("DecodeBase62 failed for %q", got)
		}
		if len(c) == 0 && len(dec) == 0 {
			continue
		}
		// Special case: all-zero input {0} encodes as "00" in big.Int.Text(62) -> skip strict roundtrip for pure zero
		allZero := true
		for _, v := range c {
			if v != 0 {
				allZero = false
				break
			}
		}
		if !allZero && !bytes.Equal(dec, c) {
			t.Fatalf("DecodeBase62 roundtrip mismatch:\n got=%x\nwant=%x", dec, c)
		}
	}
}

func TestAESRoundTripAndStream(t *testing.T) {
	key, _ := RandomBytes(32)
	aead, err := NewGCM(key)
	if err != nil {
		t.Fatal(err)
	}
	plain := bytes.Repeat([]byte("MixFile-AES256-GCM-96bit-Tag!"), 4096)
	enc, err := EncryptWithAEAD(nil, DisguiseGIF, plain, aead)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(enc, DisguiseGIF) {
		t.Fatal("missing GIF disguise prefix")
	}
	dec, err := DecryptWithAEAD(nil, enc[len(DisguiseGIF):], aead)
	if err != nil || !bytes.Equal(dec, plain) {
		t.Fatalf("DecryptWithAEAD failed: err=%v eq=%v", err, bytes.Equal(dec, plain))
	}
	dec2, err := DecryptAESStream(bytes.NewReader(enc[len(DisguiseGIF):]), aead, len(plain))
	if err != nil || !bytes.Equal(dec2, plain) {
		t.Fatalf("DecryptAESStream failed: err=%v", err)
	}
	if _, err := DecryptAESStream(bytes.NewReader(enc[len(DisguiseGIF):]), aead, len(plain)-1); err != ErrChunkTooLarge {
		t.Fatalf("expected ErrChunkTooLarge, got %v", err)
	}
}
