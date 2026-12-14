package service

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteTunnelTokenFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path, err := writeTunnelTokenFile(dir, "synthetic-only")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "synthetic-only" {
		t.Fatalf("reading token file: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("invalid file protection: %v, %v", info, err)
	}
	if _, err := writeTunnelTokenFile(dir, "invalid\nformat"); err == nil {
		t.Fatal("accepted malformed token")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := writeTunnelTokenFile(dir, "fixture"); err == nil {
			t.Fatal("accepted shared token directory")
		}
	}
}
