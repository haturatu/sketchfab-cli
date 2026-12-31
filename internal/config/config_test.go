package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	cfg, err := Load()
	if err != nil || !cfg.Upload.Draft || cfg.DownloadFormat != "glb" {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	for k, v := range map[string]string{"output": "json", "upload.draft": "false", "download_format": "gltf"} {
		if err := cfg.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	cfg.AddUser("alice")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(home, "sf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	got, err := Load()
	if err != nil || got.Output != "json" || got.Upload.Draft || got.DownloadFormat != "gltf" || got.ActiveUser != "alice" || !got.Prompt {
		t.Errorf("loaded %+v, %v", got, err)
	}
}

func TestSetRejectsBadValues(t *testing.T) {
	cfg := Default()
	for k, v := range map[string]string{"output": "xml", "prompt": "maybe", "download_format": "fbx", "nope": "1"} {
		if err := cfg.Set(k, v); err == nil {
			t.Errorf("Set(%q, %q) succeeded", k, v)
		}
	}
}

func TestRelativeXDGPathIsIgnored(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "relative")
	if dir, err := CacheDir(); err != nil || !filepath.IsAbs(dir) {
		t.Errorf("CacheDir = %q, %v", dir, err)
	}
}

func TestRemoveUserActivatesAnother(t *testing.T) {
	cfg := Default()
	cfg.AddUser("alice")
	cfg.AddUser("bob")
	cfg.RemoveUser("bob")
	if cfg.ActiveUser != "alice" || len(cfg.Users) != 1 {
		t.Errorf("cfg = %+v", cfg)
	}
}
