package app

import (
	"os"
	"path/filepath"
	"strings"
)

// systemDataDir is the read-only fallback: %AppData%\MixFile, ~/Library/Application Support/MixFile or ~/.config/MixFile.
func systemDataDir() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	return filepath.Join(cfgDir, "MixFile")
}

func systemDownloadDir() string {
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
// <portable>/downloads, or the system config/downloads locations when the portable folder is read-only.
func defaultDirs() (dataDir, downloadDir string) {
	return dirsFor(portableDir())
}

func dirsFor(portable string, writable bool) (dataDir, downloadDir string) {
	if writable {
		return filepath.Join(portable, "data"), filepath.Join(portable, "downloads")
	}
	return systemDataDir(), systemDownloadDir()
}
