package tmux

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// ConfigDir 은 mux 설정 폴더(«mux» 하위 폴더)의 부모다 — $XDG_CONFIG_HOME, 없으면 ~/.config. OS 와 상관없이 같다.
//
// os.UserConfigDir 를 그대로 쓰지 않는 것은 macOS 때문이다. 그쪽은 XDG 를 보지 않고 ~/Library/Application Support 를
// 돌려주는데, mux 의 문서·도움말·e2e 는 모두 ~/.config/mux 를 말하고, 사용자는 리눅스와 같은 자리를 골랐다
// (2026-12-26). 리눅스에서는 os.UserConfigDir 와 글자까지 같은 답이다(상대 경로 XDG 는 오류).
func ConfigDir() (string, error) {
	if runtime.GOOS != "darwin" {
		return os.UserConfigDir()
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("path in $XDG_CONFIG_HOME is relative")
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

// MigrateLegacyConfigDir 는 macOS 에서 옛 자리(~/Library/Application Support/mux, os.UserConfigDir)의 설정 폴더를
// 새 자리(~/.config/mux)로 한 번 옮긴다. 옮겼으면 그 두 경로를 돌려준다.
//
// 움직이는 조건은 좁다. $XDG_CONFIG_HOME 이 있으면 하지 않는다 — 시험은 그 변수로 임시 폴더를 가리키고, 그때 옮기면
// 개발자의 실제 설정이 임시 폴더로 사라진다. 새 자리가 이미 있으면 하지 않는다(합치지 않는다 — 어느 쪽이 맞는지 모른다).
// 폴더째 rename 한 번이라 반쯤 옮겨진 상태가 없다. 떠 있는 TUI 의 tui.sock 도 같이 옮겨지고 그 자리에서 계속 받는다.
//
// cmd/mux 의 진입점만 부른다. 패키지 안의 경로 함수가 부르면 go test 가 개발자의 설정을 옮긴다.
func MigrateLegacyConfigDir() (from, to string, err error) {
	if runtime.GOOS != "darwin" || os.Getenv("XDG_CONFIG_HOME") != "" {
		return "", "", nil
	}
	legacyBase, err := os.UserConfigDir()
	if err != nil {
		return "", "", nil
	}
	base, err := ConfigDir()
	if err != nil || base == legacyBase {
		return "", "", nil
	}
	from, to = filepath.Join(legacyBase, "mux"), filepath.Join(base, "mux")
	if fi, err := os.Lstat(from); err != nil || !fi.IsDir() {
		return "", "", nil
	}
	if _, err := os.Lstat(to); err == nil || !errors.Is(err, os.ErrNotExist) {
		return "", "", nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", "", fmt.Errorf("create %s: %w", base, err)
	}
	if err := os.Rename(from, to); err != nil {
		return "", "", fmt.Errorf("move %s to %s: %w", from, to, err)
	}
	return from, to, nil
}
