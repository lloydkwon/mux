//go:build e2e

// ao attach 세션(tmux.OpenAOAttach)의 창을 사용자 서버와 같은 크기 설정 아래에서 본다. 그 세션에는 패널이 붙지
// 않아야 하고(붙으면 ao attach 가 끝나도 세션이 닫히지 않고 AO 의 PTY 도 패널 폭만큼 좁아진다), 창은 붙은
// 클라이언트의 크기를 따라야 한다(80x24 에 머물면 ao attach 가 AO 화면을 80x24 로 붙잡는다).
//
// 2026-11-29 22:44 사용자 서버에서 본 것: 만든 지 1초 뒤 그 세션에 패널이 붙었고, pane 표식(@mux_ao_attach)은
// 남았는데 창의 패널 끄기 표식(@mux_panel_off)은 없었다. 같은 훅·크기 설정을 단 격리 서버에서는 그 모양이 다시
// 나지 않았다(docs/design/claude-mode.md «AO 대화는 ao attach 로 본다»). 그래서 창 표식이 없어진 경우도 여기서
// 따로 본다 — auto 경로는 pane 표식만으로도 물러나야 한다.
//
// 그 세션이 목록·`mux status` 에서 그 AO 세션의 Claude 로 보이는지와, 그래도 `mux agent` 가 그 pane 을 Claude 로 집지
// 않는지도 여기서 본다(TestAOAttachSessionShowsTheAOClaude) — 잇는 열쇠가 진짜 /proc 의 환경과 진짜 tmux 의 pane 옵션이다.
package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// statusRow 는 `mux status --json` 의 한 줄에서 이 시험이 보는 칸이다(cmd/mux 의 sessionJSON).
type statusRow struct {
	Name  string `json:"name"`
	Tool  string `json:"tool"`
	State string `json:"state"`
	Since int64  `json:"since"`
	PID   int    `json:"pid"`
}

func statusRowOf(t *testing.T, session string) (statusRow, bool) {
	t.Helper()
	out, err := exec.Command(muxBin, "status", "--json").Output()
	if err != nil {
		t.Fatalf("mux status --json: %v", err)
	}
	var rows []statusRow
	if err := json.Unmarshal(out, &rows); err != nil {
		t.Fatalf("mux status --json: %v\n%s", err, out)
	}
	for _, r := range rows {
		if r.Name == session {
			return r, true
		}
	}
	return statusRow{}, false
}

// AO 세션을 ao attach 로 보는 세션(OpenAOAttach 의 ao-<id>)은 mux status 에서 그 AO 세션의 Claude 로 보인다 — 도구
// claude, 상태(idle 은 "waiting" — sessionJSON 의 오래된 약속), 상태 파일의 시각, 그 Claude 의 pid. pane 에서 도는 것은
// (가짜) ao 지만, 상태 파일·환경·pane 표식은 진짜 /proc 과 진짜 tmux 에서 읽는다.
//
// 그래도 mux agent 는 그 세션을 Claude pane 으로 집지 않는다. 그 pane 에 친 글은 ao attach 를 거쳐 AO 로 간다 —
// 가짜 ao 는 한 줄을 읽으면 끝나므로, 글이 닿았다면 화면에 남고 세션이 닫힌다.
//
// AO Claude 흉내는 TestClaudeModeAttachesToAnAOSession 과 같다: 고아 sleep(AO_SESSION_ID 를 가진 환경)과 tmux 칸이
// 없는 idle 상태 파일, cwd 는 임시 HOME 의 ~/.ao/data 아래.
func TestAOAttachSessionShowsTheAOClaude(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AO Claude 흉내(고아 sleep)의 환경은 Linux 에서만 보인다 — macOS 는 Apple 서명 바이너리의 환경을 가린다")
	}
	fakeAOOnPath(t)
	const aoID = "e2e-ao-state"
	dir := filepath.Join(home, ".ao", "data", "worktrees", "e2e", "orchestrator", "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pid := orphanSleep(t, "AO_SESSION_ID="+aoID)
	conversationFile(t, pid, "sid-ao-state", "ao-state", dir, "")
	var file struct {
		StatusUpdatedAt int64 `json:"statusUpdatedAt"`
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil || json.Unmarshal(data, &file) != nil || file.StatusUpdatedAt == 0 {
		t.Fatalf("state file: %v %s", err, data)
	}

	if row, ok := statusRowOf(t, "ao-"+aoID); ok {
		t.Fatalf("an ao attach session exists before OpenAOAttach: %+v", row)
	}
	name, err := tmux.OpenAOAttach(aoID, dir)
	if err != nil {
		t.Fatalf("OpenAOAttach: %v", err)
	}
	t.Cleanup(func() { tmq("kill-session", "-t", "="+name) })
	target := "=" + name + ":"
	eventually(t, "pane 이 ao attach 를 돌린다", 5*time.Second, func() bool {
		return strings.Contains(screen(t, target), "fake ao attached to "+aoID)
	})

	row, ok := statusRowOf(t, name)
	if !ok {
		t.Fatalf("mux status --json has no %s", name)
	}
	want := statusRow{Name: name, Tool: "claude", State: "waiting", Since: file.StatusUpdatedAt, PID: pid}
	if row != want {
		t.Errorf("mux status --json %s = %+v\nwant %+v", name, row, want)
	}

	for _, r := range agentRows(t) {
		if r.Session == name || r.PID == pid {
			t.Errorf("mux agent ls picked the ao attach session as a Claude pane: %+v", r)
		}
	}
	const typed = "e2e-must-not-reach-ao"
	if _, stderr, code := muxAgent(t, "prompt", name, typed); code == 0 {
		t.Errorf("mux agent prompt %s succeeded — it typed into the ao attach pane\n%s", name, stderr)
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(screen(t, target), typed) {
		t.Errorf("the prompt text reached the ao attach pane:\n%s", screen(t, target))
	}
	if _, err, _ := runTmux("has-session", "-t", "="+name); err != nil {
		t.Error("the ao attach session closed — something was typed into it")
	}
}
