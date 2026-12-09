package service

import (
	"path/filepath"
	"testing"
)

func TestAppDir(t *testing.T) {
	home := t.TempDir()
	// os.UserHomeDir reads HOME on Unix and USERPROFILE on Windows.
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	t.Setenv("LIMA_HOME", "")
	if got, err := limaHome(); err != nil || got != filepath.Join(home, ".lima") {
		t.Errorf("limaHome without LIMA_HOME = %q, %v; want %q", got, err, filepath.Join(home, ".lima"))
	}
	if got, err := appDir(); err != nil || got != filepath.Join(home, ".lima", "_desktop") {
		t.Errorf("appDir without LIMA_HOME = %q, %v; want %q", got, err, filepath.Join(home, ".lima", "_desktop"))
	}

	// The directory follows the Lima home, where the instances its files are about live.
	custom := filepath.Join(home, "elsewhere")
	t.Setenv("LIMA_HOME", custom)
	if got, err := limaHome(); err != nil || got != custom {
		t.Errorf("limaHome with LIMA_HOME = %q, %v; want %q", got, err, custom)
	}
	if got, err := appDir(); err != nil || got != filepath.Join(custom, "_desktop") {
		t.Errorf("appDir with LIMA_HOME = %q, %v; want %q", got, err, filepath.Join(custom, "_desktop"))
	}
}
