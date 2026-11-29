//go:build e2e

// ao attach 세션(tmux.OpenAOAttach)의 창을 사용자 서버와 같은 크기 설정 아래에서 본다. 그 세션에는 패널이 붙지
// 않아야 하고(붙으면 ao attach 가 끝나도 세션이 닫히지 않고 AO 의 PTY 도 패널 폭만큼 좁아진다), 창은 붙은
// 클라이언트의 크기를 따라야 한다(80x24 에 머물면 ao attach 가 AO 화면을 80x24 로 붙잡는다).
//
// 2026-11-29 22:44 사용자 서버에서 본 것: 만든 지 1초 뒤 그 세션에 패널이 붙었고, pane 표식(@mux_ao_attach)은
// 남았는데 창의 패널 끄기 표식(@mux_panel_off)은 없었다. 같은 훅·크기 설정을 단 격리 서버에서는 그 모양이 다시
// 나지 않았다(docs/design/claude-mode.md «AO 대화는 ao attach 로 본다»). 그래서 창 표식이 없어진 경우도 여기서
// 따로 본다 — auto 경로는 pane 표식만으로도 물러나야 한다.
package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lloydkwon/mux/tmux"
)

// withGlobalOptions 는 전용 서버의 전역 옵션을 바꾸고, 시험이 끝나면 tmux 의 기본값으로 되돌린다(set -gu).
// 이 서버의 설정 파일은 이 옵션들을 건드리지 않으므로 기본값이 곧 원래 값이다.
func withGlobalOptions(t *testing.T, kv ...string) {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		name := kv[i]
		tm(t, "set-option", "-g", name, kv[i+1])
		t.Cleanup(func() { tmq("set-option", "-gu", name) })
	}
}

// fakeAOOnPath 는 `ao attach <id>` 가 한 줄을 찍고 Enter 를 기다리는 가짜 ao 를 PATH 앞에 둔다. OpenAOAttach 가
// 만드는 pane 은 부른 쪽(이 시험 프로세스)의 PATH 로 ao 를 찾는다(tmux-assumptions 20·21절).
func fakeAOOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = attach ] && [ "$2" = --help ]; then exit 0; fi
[ "$1" = attach ] || exit 2
echo "fake ao attached to $2"
read -r code
exit "${code:-0}"
`
	if err := os.WriteFile(filepath.Join(bin, "ao"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// 사용자 서버와 같은 크기 설정(window-size latest, aggressive-resize on, default-size 80x24)과 같은 훅(setup-panel)
// 아래에서 ao attach 세션을 만들고 236x51 클라이언트를 붙인다. 창은 클라이언트 크기(상태 줄 한 줄을 뺀 236x50)로
// 커지고, pane 은 ao attach 하나뿐이어야 한다.
//
// 셋째 경우는 사용자가 window-size 를 manual 로 둔 서버다. 그대로면 창이 default-size(80x24)에 머물러 AO 의 PTY
// 를 80x24 로 붙잡으므로, ao attach 창은 자기 window-size 를 latest 로 둔다.
func TestAOAttachSessionFollowsTheClientWithoutAPanel(t *testing.T) {
	fakeAOOnPath(t)
	cases := []struct {
		name       string
		windowSize string
		// dropPanelOff 는 클라이언트를 붙이기 전에 창의 패널 끄기 표식을 지운다 — 사용자 서버에서 본 모양이다.
		dropPanelOff bool
	}{
		{name: "사용자 서버의 설정", windowSize: "latest"},
		{name: "창의 패널 끄기 표식이 없어져도", windowSize: "latest", dropPanelOff: true},
		{name: "전역 window-size 가 manual", windowSize: "manual"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withGlobalOptions(t, "window-size", tc.windowSize, "aggressive-resize", "on", "default-size", "80x24")
			id := fmt.Sprintf("e2e-size-%d", i)
			name, err := tmux.OpenAOAttach(id, os.TempDir())
			if err != nil {
				t.Fatalf("OpenAOAttach: %v", err)
			}
			t.Cleanup(func() { tmq("kill-session", "-t", "="+name) })
			target := "=" + name + ":"
			eventually(t, "pane 이 ao attach 를 돌린다", 5*time.Second, func() bool {
				return strings.Contains(screen(t, target), "fake ao attached to "+id)
			})
			// 만들 때의 훅(after-new-session)은 표식이 달리기 전에 돈다 — 창 폭 80 이 패널을 막는다.
			waitHooksIdle(t)
			if got := tm(t, "display-message", "-p", "-t", target, "#{window_panes} #{window_width}x#{window_height}"); got != "1 80x24" {
				t.Fatalf("만든 직후의 창 = %q, want \"1 80x24\"", got)
			}
			if tc.dropPanelOff {
				tm(t, "set-option", "-wu", "-t", target, "@mux_panel_off")
			}

			attach(t, name, 236, 51, false)
			eventuallyWindow(t, name, "창이 클라이언트 크기로 커진다", 10*time.Second, func(w window) bool {
				return w.width == 236 && w.height == 50
			})
			// 클라이언트가 들어올 때의 훅(client-attached·client-active·…)이 다 돌고 난 뒤에 센다.
			waitHooksIdle(t)
			if got := tm(t, "display-message", "-p", "-t", target, "#{window_panes}"); got != "1" {
				t.Errorf("pane 수 = %s, want 1 — 패널이 붙으면 ao attach 가 끝나도 세션이 닫히지 않는다\n%s",
					got, tmq("list-panes", "-t", target, "-F", "#{pane_id} #{pane_width} #{pane_start_command}"))
			}
		})
	}
}
