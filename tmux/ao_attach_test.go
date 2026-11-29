package tmux

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// AO 대화의 AO 세션 id 는 그 Claude 프로세스의 환경(AO_SESSION_ID)에 있다. /proc/<pid>/environ 은 NUL 로 나뉜
// «이름=값» 이고, 이름은 통째로 같아야 한다 — 앞머리만 같은 변수(XAO_SESSION_ID)나 이름만 포함한 값은 아니다.
func TestEnvValueReadsOneVariableFromEnviron(t *testing.T) {
	environ := []byte("HOME=/home/u\x00XAO_SESSION_ID=wrong\x00NOTE=AO_SESSION_ID=also-wrong\x00" +
		"AO_SESSION_ID=agent-orchestrator-fork-1\x00PATH=/bin\x00")
	if got := envValue(environ, "AO_SESSION_ID"); got != "agent-orchestrator-fork-1" {
		t.Errorf("AO_SESSION_ID = %q, want agent-orchestrator-fork-1", got)
	}
	if got := envValue(environ, "NOTE"); got != "AO_SESSION_ID=also-wrong" {
		t.Errorf("NOTE = %q, want the value with its own = kept", got)
	}
	for _, tc := range []struct {
		name    string
		environ []byte
	}{
		{"missing", []byte("HOME=/home/u\x00PATH=/bin\x00")},
		{"empty file", nil},
		{"name without =", []byte("AO_SESSION_ID\x00")},
	} {
		if got := envValue(tc.environ, "AO_SESSION_ID"); got != "" {
			t.Errorf("%s: AO_SESSION_ID = %q, want empty", tc.name, got)
		}
	}
}

// id 는 tmux 명령줄과 `ao attach` 의 인자로 간다. 모양을 좁혀 둔다 — 옵션으로 읽히는 «-» 머리, 셸·tmux 가
// 뜻을 주는 글자(공백 ; # $ ' "), 너무 긴 값은 버린다. 버리면 Enter 는 지금처럼 거절한다.
func TestValidAOSessionIDKeepsOnlyPlainIDs(t *testing.T) {
	for _, ok := range []string{"agent-orchestrator-fork-1", "water_ai-4", "mux-17", "a.b", "A1"} {
		if got := validAOSessionID(ok); got != ok {
			t.Errorf("validAOSessionID(%q) = %q, want it kept", ok, got)
		}
	}
	for _, bad := range []string{"", "-x", ".hidden", "a b", "a;b", "a;", "a#b", "$(x)", "a'b", `a"b`, "a/b",
		"세션", strings.Repeat("a", 129)} {
		if got := validAOSessionID(bad); got != "" {
			t.Errorf("validAOSessionID(%q) = %q, want it dropped", bad, got)
		}
	}
}

// 스캔은 AO 대화에 대해서만 환경을 읽는다 — 평범한 대화의 pid 는 묻지도 않는다. 읽은 값이 모양에 맞지 않으면
// 빈 값이다.
func TestScanReadsAOSessionIDOnlyForAOConversations(t *testing.T) {
	t.Setenv("AO_DATA_DIR", "")
	withClaudeSessions(t, nil, nil, func() {
		home, err := homeDir()
		if err != nil {
			t.Fatal(err)
		}
		aoCWD := filepath.Join(home, ".ao", "data", "worktrees", "mux", "orchestrator", "o1")
		badCWD := filepath.Join(home, ".ao", "data", "worktrees", "mux", "feat-x")
		files := map[string]string{
			"1.json": runFile(1, "sid-plain", "/w/plain", "idle", "plain", "", 1000, 2000),
			"2.json": runFile(2, "sid-ao", aoCWD, "idle", "orch", "", 1000, 3000),
			"3.json": runFile(3, "sid-bad", badCWD, "idle", "worker", "", 1000, 4000),
		}
		dir := filepath.Join(home, claudeDir, sessionsDir)
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var asked []int
		aoSessionIDOf = func(pid int) string {
			asked = append(asked, pid)
			if pid == 3 {
				return "bad id; rm -rf"
			}
			return "mux-7"
		}
		resetClaudeRunCache()

		runs := ClaudeSessions()
		byName := func(name string) ClaudeRun {
			r, ok := runNamed(runs, name)
			if !ok {
				t.Fatalf("no row %q in %d runs", name, len(runs))
			}
			return r
		}
		if got := byName("orch").AOSessionID; got != "mux-7" {
			t.Errorf("AO conversation's AOSessionID = %q, want mux-7", got)
		}
		if got := byName("worker").AOSessionID; got != "" {
			t.Errorf("a malformed AO_SESSION_ID was kept: %q", got)
		}
		if got := byName("plain").AOSessionID; got != "" {
			t.Errorf("an ordinary conversation got AOSessionID %q", got)
		}
		for _, pid := range asked {
			if pid == 1 {
				t.Error("the scan read the environment of a conversation AO does not manage")
			}
		}
	})
}

// `ao attach` 를 쓸 수 있는지는 `ao attach --help` 의 종료 코드로만 본다. 없는 명령이면 ao 는 1 로 끝난다(2026-11-29
// 이 기계의 ao 실측: «unknown command "attach"»). ao 가 아예 없어도 실패다.
func TestAOAttachAvailableAsksAOAttachHelp(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("Usage: ao attach <session-id>\n"), nil, "ao", "attach", "--help")
		if !AOAttachAvailable() {
			t.Error("ao attach --help exited 0, but AOAttachAvailable said no")
		}
	})
	withMock(t, func(m *mockRunner) {
		m.OnOutput(nil, errors.New(`exit status 1: unknown command "attach" for "ao"`), "ao", "attach", "--help")
		if AOAttachAvailable() {
			t.Error("ao without attach was taken as having it")
		}
	})
	withMock(t, func(m *mockRunner) {
		// 목에 없는 명령은 실패한다 — ao 가 PATH 에 없을 때와 같다.
		if AOAttachAvailable() {
			t.Error("a missing ao was taken as having attach")
		}
	})
}

// listViewersKey 는 OpenAOAttach 가 이미 떠 있는 ao attach pane 을 찾는 명령이다.
var listViewersKey = []string{"-u", "list-panes", "-a", "-F", "#{pane_dead} #{@mux_ao_attach} #{session_name}"}

func newSessionRuns(m *mockRunner) []string {
	var out []string
	for _, r := range m.runs {
		if strings.Contains(r, "new-session") {
			out = append(out, r)
		}
	}
	return out
}

// 처음에는 ao-<id> 세션을 만든다. pane 은 ao attach 를 감싼 sh 이고, 그 pane 에 이 id 의 표식을 달고, 창에는
// 패널을 끄는 표식과 window-size latest 를 단다 — 넷이 한 명령 목록이다. 폭 80 은 만들 때 붙는 패널
// (after-new-session, 140 이상)을 피하려는 것이다 — 그 훅은 같은 목록의 표식보다 먼저 돈다(tmux-assumptions 22절).
// 패널이 남으면 ao attach 가 끝나도 세션이 닫히지 않는다. window-size latest 는 전역이 manual 인 서버에서도 창이
// 붙은 클라이언트 크기를 따르게 한다 — 80x24 에 머물면 ao attach 가 AO 의 PTY 를 80x24 로 붙잡는다.
func TestOpenAOAttachCreatesTheViewerSession(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("0  main\n0  main\n"), nil, "tmux", listViewersKey...)
		m.OnOutput([]byte("main\n"), nil, "tmux", "list-sessions", "-F", "#{session_name}")

		name, err := OpenAOAttach("agent-orchestrator-fork-1", "/w/ao#1")
		if err != nil {
			t.Fatalf("OpenAOAttach: %v", err)
		}
		if name != "ao-agent-orchestrator-fork-1" {
			t.Errorf("session = %q, want ao-agent-orchestrator-fork-1", name)
		}
		want := "tmux new-session -d -s ao-agent-orchestrator-fork-1 -c /w/ao##1 -x 80 -y 24 " +
			"sh -c " + aoAttachScript + " sh agent-orchestrator-fork-1 " +
			"; set-option -p -t =ao-agent-orchestrator-fork-1: @mux_ao_attach agent-orchestrator-fork-1 " +
			"; set-option -w -t =ao-agent-orchestrator-fork-1: @mux_panel_off 1 " +
			"; set-option -w -t =ao-agent-orchestrator-fork-1: window-size latest"
		if got := newSessionRuns(m); len(got) != 1 || got[0] != want {
			t.Errorf("new-session calls = %q\nwant [%q]", got, want)
		}
	})
}

// tmux 는 «;» 로 끝나는 인자를 명령 구분으로 읽는다(명령 목록의 «;» 와 같은 규칙). 폴더가 그렇게 끝나면 -c 를 빼고
// 연다 — 시작 폴더는 ao attach 와 무관하다. 빼지 않으면 명령 목록이 그 자리에서 끊겨 엉뚱한 명령이 된다.
func TestOpenAOAttachDropsADirectoryEndingInSemicolon(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput(nil, nil, "tmux", listViewersKey...)
		m.OnOutput(nil, nil, "tmux", "list-sessions", "-F", "#{session_name}")
		if _, err := OpenAOAttach("mux-7", "/w/odd;"); err != nil {
			t.Fatalf("OpenAOAttach: %v", err)
		}
		got := newSessionRuns(m)
		if len(got) != 1 || strings.Contains(got[0], "/w/odd") || !strings.HasPrefix(got[0], "tmux new-session -d -s ao-mux-7 -x 80 ") {
			t.Errorf("new-session calls = %q, want one without -c", got)
		}
	})
}

// 이 id 를 보는 ao attach pane 이 살아 있으면 새로 만들지 않고 그 세션으로 간다 — 이름이 -2 로 밀렸어도.
func TestOpenAOAttachGoesToTheLiveViewer(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("0  main\n0 mux-3 ao-mux-3\n0 mux-7 ao-mux-7-2\n"), nil, "tmux", listViewersKey...)

		name, err := OpenAOAttach("mux-7", "/w")
		if err != nil {
			t.Fatalf("OpenAOAttach: %v", err)
		}
		if name != "ao-mux-7-2" {
			t.Errorf("session = %q, want the live viewer ao-mux-7-2", name)
		}
		if got := newSessionRuns(m); len(got) != 0 {
			t.Errorf("a second viewer was made beside the live one: %q", got)
		}
	})
}

// 이름만 같은 세션은 이 id 의 ao attach 가 아니다. resurrect 는 사용자 옵션을 저장하지 않고 ao 를 되살리지
// 않으므로(@resurrect-processes), 재부팅 뒤 ao-<id> 는 옛 화면이 그려진 맨 셸로 돌아온다. 거기로 가면 멈춘 AO
// 화면을 보게 된다. 끝난(dead) pane 의 표식도 같다. 그때는 다음 이름으로 새로 만든다.
func TestOpenAOAttachSkipsASessionThatIsNotItsViewer(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("0  ao-mux-7\n1 mux-7 ao-old\n"), nil, "tmux", listViewersKey...)
		m.OnOutput([]byte("ao-mux-7\nao-old\n"), nil, "tmux", "list-sessions", "-F", "#{session_name}")

		name, err := OpenAOAttach("mux-7", "/w")
		if err != nil {
			t.Fatalf("OpenAOAttach: %v", err)
		}
		if name != "ao-mux-7-2" {
			t.Errorf("session = %q, want a fresh ao-mux-7-2 beside the restored shell", name)
		}
		if got := newSessionRuns(m); len(got) != 1 || !strings.Contains(got[0], "-s ao-mux-7-2 ") {
			t.Errorf("new-session calls = %q, want one for ao-mux-7-2", got)
		}
	})
}

// 모양이 맞지 않는 id 로는 tmux 에 아무것도 묻지 않는다.
func TestOpenAOAttachRefusesABadID(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		if _, err := OpenAOAttach("-x; kill", "/w"); err == nil {
			t.Error("a malformed id was accepted")
		}
		if len(m.runs)+len(m.gets) != 0 {
			t.Errorf("tmux was asked something for a bad id: runs=%q gets=%q", m.runs, m.gets)
		}
	})
}

// pane 의 sh 는 ao attach 가 0 이 아닌 코드로 끝날 때만 이유를 보인 채 Enter 를 기다린다. 0(Ctrl-] 로 떨어짐,
// 세션 터미널이 끝남)이면 바로 끝나 pane 이 닫힌다. 진짜 sh 와 가짜 ao 로 본다.
func TestAOAttachScriptWaitsOnlyOnFailure(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh 없음")
	}
	bin := t.TempDir()
	fake := "#!/bin/sh\necho \"fake ao: $*\"\nexit \"$FAKE_AO_EXIT\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ao"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(code string) (*exec.Cmd, *bytes.Buffer, func(string), chan error) {
		cmd := exec.Command("sh", "-c", aoAttachScript, "sh", "mux-7")
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_AO_EXIT="+code)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill() })
		return cmd, &out, func(s string) { _, _ = stdin.Write([]byte(s)) }, done
	}

	t.Run("exit 0 closes at once", func(t *testing.T) {
		_, out, _, done := run("0")
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the wrapper waited after ao attach exited 0")
		}
		if !strings.Contains(out.String(), "fake ao: attach mux-7") {
			t.Errorf("ao was not run with the id: %q", out.String())
		}
		if strings.Contains(out.String(), "Press Enter") {
			t.Errorf("a clean detach printed the failure prompt: %q", out.String())
		}
	})

	t.Run("a failure waits for Enter", func(t *testing.T) {
		_, out, write, done := run("3")
		select {
		case <-done:
			t.Fatalf("the wrapper closed without waiting after ao attach exited 3: %q", out.String())
		case <-time.After(300 * time.Millisecond):
		}
		write("\n")
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Enter did not close the wrapper")
		}
		if got := out.String(); !strings.Contains(got, "status 3") || !strings.Contains(got, "Press Enter") {
			t.Errorf("the failure did not say what happened: %q", got)
		}
	})
}

// 패널 훅(auto)은 ao attach pane 이 있는 창에서 물러난다 — 창의 패널 끄기 표식이 없어도. 2026-11-29 사용자 서버의
// ao attach 세션에 패널이 붙었을 때, pane 표식은 남았는데 창 표식은 없었다. 창 표식 하나에만 기대면 그것이 어떤
// 길로든 사라지는 순간 다음 훅이 패널을 넣는다. 손으로 연 것(prefix + a, auto=false)은 결정이라 그대로 연다.
func TestTogglePanelAutoStandsDownInAnAOAttachWindow(t *testing.T) {
	setup := func(m *mockRunner, marks string) {
		mockPanelWindowWidth(m, "236")
		m.OnOutput([]byte("%3 sh -c ao attach\n"), nil, "tmux", "list-panes", "-t", "@7",
			"-F", "#{pane_id} #{pane_start_command}")
		m.OnOutput([]byte("\n"), nil, "tmux", "show-options", "-wqv", "-t", "@7", "@mux_panel_off")
		m.OnOutput([]byte(marks), nil, "tmux", "list-panes", "-t", "@7", "-F", "#{@mux_ao_attach}")
		m.OnOutput([]byte("27\n"), nil, "tmux", "list-clients", "-t", "work", "-F", "#{client_pid}")
	}
	notVSCode := func(int, string) bool { return false }
	for _, tc := range []struct {
		name  string
		marks string
		auto  bool
		split bool
	}{
		{name: "ao attach pane 이 있으면 훅은 물러난다", marks: "agent-orchestrator-fork-1\n", auto: true},
		{name: "사람이 연 pane 이 옆에 있어도 물러난다", marks: "\nagent-orchestrator-fork-1\n", auto: true},
		{name: "표식이 없는 창에는 그대로 연다", marks: "\n", auto: true, split: true},
		{name: "손으로 열면 연다", marks: "agent-orchestrator-fork-1\n", auto: false, split: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withMock(t, func(m *mockRunner) {
				setup(m, tc.marks)
				old := clientEnvHas
				clientEnvHas = notVSCode
				defer func() { clientEnvHas = old }()

				if err := TogglePanel("%3", tc.auto); err != nil {
					t.Fatalf("TogglePanel: %v", err)
				}
				if got := ran(m, "split-window"); got != tc.split {
					t.Errorf("split = %v, want %v (ran %v)", got, tc.split, m.runs)
				}
			})
		})
	}
}
