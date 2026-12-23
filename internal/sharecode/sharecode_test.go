package sharecode

import (
	"testing"
)

func TestShareCodeLongAndShort(t *testing.T) {
	orig := &MixShareInfo{
		FileName: "示例视频_4K.mp4",
		FileSize: 1024 * 1024 * 512,
		HeadSize: 43,
		URL:      "https://cdn.example.com/abc/index.gif",
		Key:      "9aBcDeFgHiJkLmNoPqRsTuVwXyZ012345",
		Referer:  "https://docs.qq.com/",
	}
	longCode, err := orig.ShareCode(false)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := Parse(longCode)
	if err != nil {
		t.Fatalf("Parse long failed: %v", err)
	}
	if p1.FileName != orig.FileName || p1.FileSize != orig.FileSize || p1.URL != orig.URL || p1.Key != orig.Key || p1.Referer != orig.Referer {
		t.Fatalf("long roundtrip mismatch: %+v", p1)
	}

	shortCode, err := orig.ShareCode(true)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := Parse("  " + shortCode + " \n")
	if err != nil {
		t.Fatalf("Parse short failed: %v", err)
	}
	if p2.FileName != orig.FileName || p2.URL != orig.URL {
		t.Fatalf("short roundtrip mismatch: %+v", p2)
	}
}

func TestIndexMarshalUnmarshal(t *testing.T) {
	idx := &MixFileIndex{
		ChunkSize: 1024 * 1024,
		FileSize:  3*1024*1024 + 512,
		Version:   1,
		FileList:  []string{"https://a/1#h1", "https://a/2#h2", "https://a/3#h3", "https://a/4#h4"},
	}
	raw, err := idx.MarshalIndex()
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.ChunkSize != idx.ChunkSize || got.FileSize != idx.FileSize || len(got.FileList) != 4 {
		t.Fatalf("index mismatch: %+v", got)
	}
	ranges := got.ChunksFromOffset(1024*1024 + 123)
	if len(ranges) != 3 || ranges[0].Index != 1 || ranges[0].Offset != 123 {
		t.Fatalf("unexpected ranges: %+v", ranges)
	}
}
