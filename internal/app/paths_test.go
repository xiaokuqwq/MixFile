package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xiaokuqwq/MixFile/internal/store"
)

func TestPortableDirFromExe(t *testing.T) {
	cases := map[string]string{
		filepath.Join("/opt", "MixFile", "MixFile"):                                     filepath.Join("/opt", "MixFile"),
		filepath.Join("/opt", "MixFile", "MixFile.app", "Contents", "MacOS", "MixFile"): filepath.Join("/opt", "MixFile"),
		filepath.Join("/opt", "MacOS", "MixFile"):                                       filepath.Join("/opt", "MacOS"),
	}
	for exe, want := range cases {
		if got := portableDirFromExe(exe); got != want {
			t.Errorf("portableDirFromExe(%q) = %q, want %q", exe, got, want)
		}
	}
}

func TestDirWritable(t *testing.T) {
	dir := t.TempDir()
	if !dirWritable(dir) {
		t.Fatal("temp dir should be writable")
	}
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	if dirWritable(ro) {
		t.Fatal("0555 dir should not be writable")
	}
	if dirWritable(filepath.Join(dir, "missing")) {
		t.Fatal("missing dir should not be writable")
	}
}

func TestDirsForPortableAndFallback(t *testing.T) {
	cfg, _ := os.UserConfigDir()
	home, _ := os.UserHomeDir()
	for _, base := range []string{
		portableDirFromExe(filepath.Join("D:", "Apps", "MixFile", "MixFile.exe")),
		portableDirFromExe(filepath.Join("/home/u", "MixFile", "MixFile")),
		portableDirFromExe(filepath.Join("/Users/u", "Apps", "MixFile.app", "Contents", "MacOS", "MixFile")),
	} {
		data, dl := dirsFor(base, true)
		if data != filepath.Join(base, "data") || dl != filepath.Join(base, "downloads") {
			t.Errorf("dirsFor(%q) = %q, %q", base, data, dl)
		}
	}
	if got := portableDirFromExe(filepath.Join("/Users/u", "Apps", "MixFile.app", "Contents", "MacOS", "MixFile")); got != filepath.Join("/Users/u", "Apps") {
		t.Errorf("macOS bundle base = %q", got)
	}
	data, dl := dirsFor("/Applications", false)
	if data != filepath.Join(cfg, "MixFile") || dl != filepath.Join(home, "Downloads", "MixFile") {
		t.Errorf("read-only fallback = %q, %q", data, dl)
	}
}

func TestNewServicePortableDefaultsAndLegacyAdoption(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIXFILE_DATA_DIR", "")
	legacy := filepath.Join(cfg, "MixFile")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	old := `{"version":1,"folders":["/"],"settings":{"download_dir":"` + home + `/Downloads/MixFile"}}`
	if err := os.WriteFile(filepath.Join(legacy, "mixfile_store.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	svc, err := NewService("")
	if err != nil {
		t.Fatal(err)
	}
	base, _ := portableDir()
	t.Cleanup(func() {
		os.RemoveAll(filepath.Join(base, "data"))
		os.RemoveAll(filepath.Join(base, "downloads"))
		store.SetDefaultDownloadDir("downloads")
	})
	if _, err := os.Stat(filepath.Join(base, "data", "mixfile_store.json")); err != nil {
		t.Fatalf("legacy data not adopted: %v", err)
	}
	if got := svc.Store.GetSettings().DownloadDir; got != filepath.Join(base, "downloads") {
		t.Fatalf("download dir = %q, want %q", got, filepath.Join(base, "downloads"))
	}
	if _, err := os.Stat(filepath.Join(base, "downloads")); err != nil {
		t.Fatalf("downloads dir not created: %v", err)
	}

	custom := t.TempDir()
	if _, err := NewService(custom); err != nil {
		t.Fatal(err)
	}
}
