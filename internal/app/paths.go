package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// legacyDataDir is the pre-2.0.1 default: %AppData%\MixFile, ~/Library/Application Support/MixFile or ~/.config/MixFile.
func legacyDataDir() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	return filepath.Join(cfgDir, "MixFile")
}

func legacyDownloadDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads", "MixFile")
	}
	return "downloads"
}

// portableDir returns the folder holding the executable, or the folder holding the
// .app bundle on macOS. ok is false when that folder is not writable.
func portableDir() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := portableDirFromExe(exe)
	return dir, dirWritable(dir)
}

func portableDirFromExe(exe string) string {
	dir := filepath.Dir(exe)
	contents := filepath.Dir(dir)
	bundle := filepath.Dir(contents)
	if filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app") {
		return filepath.Dir(bundle)
	}
	return dir
}

func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".mixfile-write-*")
	if err != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}

// defaultDirs returns the default data and download directories: <portable>/data and
// <portable>/downloads, or the pre-2.0.1 locations when the portable folder is read-only.
func defaultDirs() (dataDir, downloadDir string) {
	return dirsFor(portableDir())
}

func dirsFor(portable string, writable bool) (dataDir, downloadDir string) {
	if writable {
		return filepath.Join(portable, "data"), filepath.Join(portable, "downloads")
	}
	return legacyDataDir(), legacyDownloadDir()
}

// adoptLegacyData copies the pre-2.0.1 data files into dataDir when dataDir has no store yet.
// The old files are left in place.
func adoptLegacyData(dataDir string) {
	if _, err := os.Stat(filepath.Join(dataDir, "mixfile_store.json")); err == nil {
		return
	}
	legacy := legacyDataDir()
	if legacy == dataDir {
		return
	}
	entries, err := os.ReadDir(legacy)
	if err != nil {
		return
	}
	if os.MkdirAll(dataDir, 0o755) != nil {
		return
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			_ = copyFile(filepath.Join(legacy, e.Name()), filepath.Join(dataDir, e.Name()))
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
