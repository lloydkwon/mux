package tmux

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 설정 폴더는 OS 와 상관없이 $XDG_CONFIG_HOME, 없으면 ~/.config 다 — macOS 에서도 ~/Library/Application Support 가 아니다.
func TestConfigDirIsXDGOnEveryOS(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, err := ConfigDir(); err != nil || got != filepath.Join(home, ".config") {
		t.Errorf("ConfigDir() = %q, %v; want %q", got, err, filepath.Join(home, ".config"))
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if got, err := ConfigDir(); err != nil || got != xdg {
		t.Errorf("ConfigDir() with XDG = %q, %v; want %q", got, err, xdg)
	}
	t.Setenv("XDG_CONFIG_HOME", "rel/dir")
	if _, err := ConfigDir(); err == nil {
		t.Error("상대 경로 XDG_CONFIG_HOME 을 받아들였다")
	}
}

// macOS 의 옛 자리는 새 자리가 없을 때만 통째로 옮긴다. XDG 가 있으면(시험이 임시 폴더를 가리키는 모양) 움직이지 않는다.
func TestMigrateLegacyConfigDir(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if from, to, err := MigrateLegacyConfigDir(); from != "" || to != "" || err != nil {
			t.Errorf("darwin 밖에서 옮겼다: %q → %q, %v", from, to, err)
		}
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, "Library", "Application Support", "mux")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "preferences.json"), []byte(`{"sort":"name"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if from, _, _ := MigrateLegacyConfigDir(); from != "" {
		t.Fatal("XDG_CONFIG_HOME 이 있는데 옮겼다")
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	from, to, err := MigrateLegacyConfigDir()
	want := filepath.Join(home, ".config", "mux")
	if err != nil || from != legacy || to != want {
		t.Fatalf("Migrate = %q → %q, %v; want %q → %q", from, to, err, legacy, want)
	}
	if b, err := os.ReadFile(filepath.Join(want, "preferences.json")); err != nil || string(b) != `{"sort":"name"}` {
		t.Errorf("옮긴 파일 = %q, %v", b, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("옛 자리가 남았다: %v", err)
	}

	// 새 자리가 이미 있으면 합치지 않는다.
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if from, _, _ := MigrateLegacyConfigDir(); from != "" {
		t.Error("새 자리가 있는데 또 옮겼다")
	}
}
