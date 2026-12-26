//go:build e2e

// `mux --claude` 가 herdr 가 쥔 대화를 입양하지 않는지 끝까지 본다. tmux 는 herdr 를 모르고, 둘을 잇는 것은
// cmd/mux 의 한 줄(tmux.SetExternalHolds(herdr.ClaudeHolds))이라 단위 시험으로는 잡히지 않는다.
//
// AO 가 관리하는 대화의 Enter 가 `ao attach` 로 붙는 길도 여기서 본다(TestClaudeModeAttachesToAnAOSession) — `ao attach`
// 가 있는지 묻는 것과 그 세션을 찾거나 만드는 것이 cmd/mux 에서 일어난다.
//
// 다른 tmux 서버의 pane 에서 살아 있는 대화도 입양하지 않는지 진짜 둘째 서버로 본다
// (TestClaudeModeLeavesConversationsInAnotherTmuxServerAlone) — 판정이 진짜 /proc 의 부모 사슬에 달려 있다.
//
// «tmux 밖에서 도는 idle 대화» 는 살아 있는 아무 프로세스(sleep)의 pid 로 상태 파일을 직접 써서 만든다 — 가짜
// Claude 는 tmux pane 과 tty 가 있어야 뜬다. procStart 를 비우면 스캔은 프로세스가 살아 있는지만 본다(tmux/proc.go).
// herdr 는 가짜 실행 파일(MUX_HERDR_BIN)이 agent list 를 답한다.
//
// 그 sleep 은 고아로 만든다(맨 터미널 흉내). 스캔은 tmux 밖 대화의 부모 사슬에 다른 tmux 서버나 herdr 가 있으면
// 쥔 것으로 보는데(tmux/claude_holders.go), 시험을 사용자의 tmux 안에서 돌리면 이 시험 프로세스의 자식은 모두
// 사용자 서버 아래다 — 격리 서버에서 보면 «다른 tmux 서버» 다.
package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// outsideTmuxConversation 은 tmux 밖(맨 터미널)에서 도는 idle 대화 하나를 만든다.
// env 는 그 프로세스의 환경에 더할 «이름=값» 이다(AO 가 띄운 대화의 AO_SESSION_ID).
func outsideTmuxConversation(t *testing.T, sid, name, dir string, env ...string) {
	t.Helper()
	pid := orphanSleep(t, env...)
	conversationFile(t, pid, sid, name, dir, "")
}

// orphanSleep 은 부모가 이 시험 프로세스가 아닌 sleep 을 띄우고 pid 를 돌려준다. sh 가 sleep 을 뒤에 두고 먼저
// 끝나므로 sleep 은 가장 가까운 subreaper(systemd --user 나 init)의 자식이 된다 — 부모 사슬에 tmux 서버가 없다.
func orphanSleep(t *testing.T, env ...string) int {
	t.Helper()
	sh := exec.Command("sh", "-c", "sleep 300 </dev/null >/dev/null 2>&1 & echo $!")
	sh.Env = append(os.Environ(), env...)
	out, err := sh.Output()
	if err != nil {
		t.Fatalf("orphan sleep: %v", err)
	}
	pid := atoi(string(out))
	if pid <= 0 {
		t.Fatalf("orphan sleep: pid %q", out)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// conversationFile 은 pid 가 쥔 idle 대화의 상태 파일을 쓴다. tmuxRef 는 Claude 가 tmux 안에서 적는
// «세션:@창.%pane» 이다(없으면 빈 값).
func conversationFile(t *testing.T, pid int, sid, name, dir, tmuxRef string) {
	t.Helper()
	now := time.Now().UnixMilli()
	fields := map[string]any{
		"pid": pid, "sessionId": sid, "cwd": dir, "startedAt": now - 60000,
		"kind": "interactive", "name": name, "nameSource": "user",
		"status": "idle", "updatedAt": now, "statusUpdatedAt": now,
	}
	if tmuxRef != "" {
		fields["tmux"] = tmuxRef
	}
	state, _ := json.Marshal(fields)
	file := filepath.Join(home, ".claude", "sessions", fmt.Sprintf("%d.json", pid))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, state, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(file) })
}

func TestClaudeModeLeavesHerdrHeldConversationsAlone(t *testing.T) {
	fakeClaude(t) // 입양은 `claude --resume` 을 띄운다 — PATH 의 claude 래퍼가 가리킬 가짜를 빌드해 둔다
	dir := filepath.Join(home, "proj-claudemode")
	os.MkdirAll(dir, 0o755)
	outsideTmuxConversation(t, "sid-free-e2e", "free-conv", dir)
	outsideTmuxConversation(t, "sid-held-e2e", "held-conv", dir)

	herdrBin := filepath.Join(t.TempDir(), "herdr")
	script := `#!/bin/sh
[ "$1 $2" = "agent list" ] || exit 2
echo '{"id":"cli:agent:list","result":{"type":"agent_list","agents":[{"pane_id":"w1:p1","agent":"claude","agent_session":{"agent":"claude","kind":"id","source":"herdr:claude","value":"sid-held-e2e"},"cwd":"` + dir + `"}]}}'
`
	if err := os.WriteFile(herdrBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	prefs := filepath.Join(home, ".config", "mux", "preferences.json")
	if err := os.WriteFile(prefs, []byte(`{"sort":"name","setup_offered":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(prefs) })
	tui := tm(t, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "tui-claude", "-x", "160", "-y", "40",
		"MUX_HERDR_BIN='"+herdrBin+"' MUX_NO_BOOTSTRAP=1 exec '"+muxBin+"' --claude")
	t.Cleanup(func() {
		for _, s := range []string{"tui-claude", "free-conv", "held-conv"} {
			tmq("kill-session", "-t", "="+s)
		}
	})

	eventually(t, "쥐지 않은 대화는 입양된다", 20*time.Second, func() bool {
		_, err, _ := runTmux("has-session", "-t", "=free-conv")
		return err == nil
	})
	eventually(t, "TUI 가 뜬다 (입양이 끝났다)", 10*time.Second, func() bool {
		return strings.Contains(screen(t, tui), "claude sessions")
	})
	if _, err, _ := runTmux("has-session", "-t", "=held-conv"); err == nil {
		t.Fatal("herdr 가 쥔 대화가 tmux 로 입양됐다 — 같은 대화 id 를 두 프로세스가 잡는다")
	}

	// 목록에는 보이고, Enter 는 거절한다.
	tm(t, "send-keys", "-t", tui, "/")
	tm(t, "send-keys", "-t", tui, "-l", "held-conv")
	tm(t, "send-keys", "-t", tui, "Enter")
	tm(t, "send-keys", "-t", tui, "g")
	tm(t, "send-keys", "-t", tui, "Enter")
	eventually(t, "Enter 를 거절하고 상태 줄에 이유를 남긴다", 5*time.Second, func() bool {
		return strings.Contains(screen(t, tui), "held by herdr")
	})
	if _, err, _ := runTmux("has-session", "-t", "=held-conv"); err == nil {
		t.Error("Enter 가 herdr 가 쥔 대화를 여기서 이어 열었다")
	}
}

// 다른 tmux 서버의 pane 에서 살아 있는 대화는 입양하지 않고 Enter 도 이어 열지 않는다. 2026-11-29 사용자 서버에서
// `mux --claude` 가 다른 서버(/tmp/tmux-1000/default) 안의 대화 셋을 입양해 한 대화를 두 프로세스가 쥐었다. 상태
// 파일에는 그 서버의 pane 이 적혀 있다(Claude 는 tmux 안에서 TMUX 를 보고 적는다) — 이 서버에는 없는 pane 이라
// «tmux 밖» 으로 읽혔다. 판정은 그 프로세스의 부모 사슬이 하고(tmux/claude_holders.go), 그 사슬은 둘째 서버다.
func TestClaudeModeLeavesConversationsInAnotherTmuxServerAlone(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("부모 사슬은 Linux(/proc)와 macOS(sysctl)에서만 읽는다")
	}
	fakeClaude(t)
	dir := filepath.Join(home, "proj-other-server")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideTmuxConversation(t, "sid-beside-e2e", "beside-conv", dir)

	// 둘째 서버. 이 시험의 TMUX(격리 서버)를 물려주지 않는다 — 소켓은 -L 이 정하지만, 그 서버의 pane 이 엉뚱한
	// TMUX 를 물려받지 않게.
	other := fmt.Sprintf("mux-e2e-other-%d", os.Getpid())
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			env = append(env, kv)
		}
	}
	otherTmux := func(args ...string) (string, error) {
		cmd := exec.Command("tmux", append([]string{"-L", other}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	info, err := otherTmux("-f", "/dev/null", "new-session", "-d", "-s", "elsewhere", "-P", "-F",
		"#{pane_pid} #{pane_id} #{socket_path}", "sleep 300")
	if err != nil {
		t.Fatalf("둘째 tmux 서버: %v", err)
	}
	f := strings.Fields(info)
	if len(f) != 3 {
		t.Fatalf("둘째 서버의 pane: %q", info)
	}
	t.Cleanup(func() {
		_, _ = otherTmux("kill-server")
		_ = os.Remove(f[2])
	})
	conversationFile(t, atoi(f[0]), "sid-other-server-e2e", "other-server-conv", dir, "elsewhere:@0."+f[1])

	bin := t.TempDir()
	fakeHerdr := `#!/bin/sh
echo '{"id":"cli:agent:list","error":{"code":"server_not_running","message":"no herdr server is running"}}' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "herdr"), []byte(fakeHerdr), 0o755); err != nil {
		t.Fatal(err)
	}
	prefs := filepath.Join(home, ".config", "mux", "preferences.json")
	if err := os.WriteFile(prefs, []byte(`{"sort":"name","setup_offered":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(prefs) })
	tui := tm(t, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "tui-claude-other", "-x", "160", "-y", "40",
		"MUX_HERDR_BIN='"+filepath.Join(bin, "herdr")+"' MUX_NO_BOOTSTRAP=1 exec '"+muxBin+"' --claude")
	t.Cleanup(func() {
		for _, s := range []string{"tui-claude-other", "beside-conv", "other-server-conv"} {
			tmq("kill-session", "-t", "="+s)
		}
	})

	eventually(t, "맨 터미널의 대화는 입양된다", 20*time.Second, func() bool {
		_, err, _ := runTmux("has-session", "-t", "=beside-conv")
		return err == nil
	})
	eventually(t, "TUI 가 뜬다 (입양이 끝났다)", 10*time.Second, func() bool {
		return strings.Contains(screen(t, tui), "claude sessions")
	})
	if _, err, _ := runTmux("has-session", "-t", "=other-server-conv"); err == nil {
		t.Fatal("다른 tmux 서버 안의 대화가 입양됐다 — 같은 대화 id 를 두 프로세스가 잡는다")
	}

	// 목록에는 보이고, Enter 는 거절하며 어느 서버가 쥐었는지 말한다.
	tm(t, "send-keys", "-t", tui, "/")
	tm(t, "send-keys", "-t", tui, "-l", "other-server-conv")
	tm(t, "send-keys", "-t", tui, "Enter")
	tm(t, "send-keys", "-t", tui, "g")
	tm(t, "send-keys", "-t", tui, "Enter")
	// macOS 는 Apple 서명 바이너리(여기서 대화 흉내인 /bin/sleep)의 환경을 가려 TMUX 의 소켓을 못 읽는다 — 그때 mux 는
	// 서버를 pid 로 말한다(foreignServerLabel). 진짜 Claude(node)의 환경은 보인다.
	held := "held by another tmux server (" + f[2] + ")"
	if runtime.GOOS == "darwin" {
		held = "held by another tmux server ("
	}
	eventually(t, "Enter 를 거절하고 상태 줄에 쥔 서버를 남긴다", 5*time.Second, func() bool {
		return strings.Contains(screen(t, tui), held)
	})
	if _, err, _ := runTmux("has-session", "-t", "=other-server-conv"); err == nil {
		t.Error("Enter 가 다른 tmux 서버의 대화를 여기서 이어 열었다")
	}
}

// AO 가 관리하는 대화에서 Enter 를 누르면, ao attach 가 있을 때 그 AO 세션의 화면에 붙는 세션(ao-<id>)으로 간다.
// 입양은 여전히 그 대화를 건너뛴다. 두 번째 Enter 는 같은 세션으로 간다(둘째 ao attach 를 띄우지 않는다). 그 세션에는
// 패널이 붙지 않아서 ao attach 가 끝나면 세션도 닫힌다 — 0 이 아닌 코드로 끝나면 이유를 보인 채 Enter 를 기다린다.
// ao 는 가짜다: `attach --help` 는 0, `attach <id>` 는 한 줄을 읽어 그 값으로 끝난다.
func TestClaudeModeAttachesToAnAOSession(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AO Claude 흉내(고아 sleep)의 환경은 Linux 에서만 보인다 — macOS 는 Apple 서명 바이너리의 환경을 가린다")
	}
	const aoID = "e2e-ao-1"
	const viewer = "ao-" + aoID
	dir := filepath.Join(home, ".ao", "data", "worktrees", "e2e", "orchestrator", "o1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideTmuxConversation(t, "sid-ao-e2e", "ao-orch", dir, "AO_SESSION_ID="+aoID)

	bin := t.TempDir()
	fakeAO := `#!/bin/sh
if [ "$1" = attach ] && [ "$2" = --help ]; then exit 0; fi
[ "$1" = attach ] || exit 2
echo "fake ao attached to $2"
read -r code
exit "${code:-0}"
`
	// herdr 는 «서버 없음» 으로 답하게 한다 — 이 기계의 진짜 herdr 에 묻지 않는다.
	fakeHerdr := `#!/bin/sh
echo '{"id":"cli:agent:list","error":{"code":"server_not_running","message":"no herdr server is running"}}' >&2
exit 1
`
	for name, script := range map[string]string{"ao": fakeAO, "herdr": fakeHerdr} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prefs := filepath.Join(home, ".config", "mux", "preferences.json")
	if err := os.WriteFile(prefs, []byte(`{"sort":"name","setup_offered":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(prefs) })
	t.Cleanup(func() { tmq("kill-session", "-t", "="+viewer); tmq("kill-session", "-t", "="+viewer+"-2") })

	panes := func(session string) string {
		return strings.TrimSpace(tmq("display-message", "-p", "-t", "="+session+":", "#{window_panes}"))
	}
	// enterOnAORow 는 --claude TUI 를 띄우고 클라이언트를 붙인 뒤 AO 대화 행에서 Enter 를 누른다.
	enterOnAORow := func(session string, cols int) *client {
		t.Helper()
		tui := tm(t, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", session, "-x", "160", "-y", "40",
			"PATH='"+bin+"':\"$PATH\" MUX_HERDR_BIN='"+filepath.Join(bin, "herdr")+"' MUX_NO_BOOTSTRAP=1 exec '"+muxBin+"' --claude")
		t.Cleanup(func() { tmq("kill-session", "-t", "="+session) })
		c := attach(t, session, cols, 40, false)
		eventually(t, "TUI 가 뜬다", 10*time.Second, func() bool {
			return strings.Contains(screen(t, tui), "claude sessions")
		})
		// 패널 훅은 살아 있다: 이 폭의 TUI 세션에는 패널이 붙는다. 아래의 «ao attach 세션에는 패널이 없다» 가
		// 무엇인가를 재려면 이것이 먼저 참이어야 한다.
		eventually(t, session+" 에 패널이 붙는다", 10*time.Second, func() bool { return panes(session) == "2" })
		tm(t, "send-keys", "-t", tui, "/")
		tm(t, "send-keys", "-t", tui, "-l", "ao-orch")
		tm(t, "send-keys", "-t", tui, "Enter")
		tm(t, "send-keys", "-t", tui, "g")
		tm(t, "send-keys", "-t", tui, "Enter")
		return c
	}
	c1 := enterOnAORow("tui-claude-ao", 160)
	eventually(t, "Enter 가 클라이언트를 "+viewer+" 로 옮긴다", 10*time.Second, func() bool {
		return c1.session() == viewer
	})
	eventually(t, "그 pane 은 이 AO 세션 id 로 ao attach 를 돌린다", 5*time.Second, func() bool {
		return strings.Contains(screen(t, "="+viewer+":"), "fake ao attached to "+aoID)
	})
	if _, err, _ := runTmux("has-session", "-t", "=ao-orch"); err == nil {
		t.Error("AO 가 관리하는 대화가 입양됐다 — 같은 대화 id 를 두 프로세스가 잡는다")
	}
	// TUI 세션에는 패널이 붙었다(enterOnAORow). 클라이언트가 들어온 뒤의 훅(client-session-changed)이 돌 틈을 주고 본다.
	time.Sleep(1500 * time.Millisecond)
	if got := panes(viewer); got != "1" {
		t.Errorf("%s 의 pane 수 = %q, want 1 — 패널이 붙으면 ao attach 가 끝나도 세션이 닫히지 않는다", viewer, got)
	}

	c2 := enterOnAORow("tui-claude-ao2", 150)
	eventually(t, "두 번째 Enter 도 같은 세션으로 간다", 10*time.Second, func() bool {
		return c2.session() == viewer
	})
	if _, err, _ := runTmux("has-session", "-t", "="+viewer+"-2"); err == nil {
		t.Error("두 번째 Enter 가 둘째 ao attach 세션을 만들었다")
	}

	// ao attach 가 0 이 아닌 코드로 끝나면 이유를 보인 채 기다리고, Enter 로 닫힌다 — 세션째.
	tm(t, "send-keys", "-t", "="+viewer+":", "-l", "3")
	tm(t, "send-keys", "-t", "="+viewer+":", "Enter")
	eventually(t, "실패 이유를 보이고 Enter 를 기다린다", 5*time.Second, func() bool {
		return strings.Contains(screen(t, "="+viewer+":"), "exited with status 3")
	})
	if _, err, _ := runTmux("has-session", "-t", "="+viewer); err != nil {
		t.Fatal("ao attach 가 실패하자 이유를 보이기 전에 세션이 닫혔다")
	}
	tm(t, "send-keys", "-t", "="+viewer+":", "Enter")
	eventually(t, "Enter 로 pane 과 세션이 닫힌다", 5*time.Second, func() bool {
		_, err, _ := runTmux("has-session", "-t", "="+viewer)
		return err != nil
	})
}
