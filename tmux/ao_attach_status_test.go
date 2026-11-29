package tmux

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ao attach 세션(OpenAOAttach 가 연 ao-<id>)에 그 AO 세션의 Claude 상태를 거는 매핑의 시험이다. 설계 이유는
// docs/design/ai-state.md «AO 화면을 보는 세션» 과 docs/design/claude-mode.md «AO 대화는 ao attach 로 본다».

// aoOrchPID 는 시험의 AO 오케스트레이터 Claude 다. tmux 밖(AO 의 pty-host)에서 돌아 상태 파일의 tmux 칸이 없다.
const (
	aoOrchPID = 300
	aoOrchID  = "orch-1"
	// aoViewerPane 은 ao-orch-1 세션의 pane — 그 pid 는 ao attach 를 감싼 sh 다.
	aoViewerPanes = "%5 555 ao-orch-1\n%1 111 work\n"
)

var aoStatusAt = time.Date(2026, 11, 30, 0, 10, 0, 0, time.UTC)

// withAOClaude 는 AO 오케스트레이터 Claude 하나(pid 300, AO 세션 id orch-1, cwd 는 AO 데이터 폴더 아래)와
// tmux 안의 보통 Claude 하나(pid 100, work 세션의 %1)를 놓고, pane 목록(paneSessions)과 ao attach 표식 목록
// (viewers — liveAOViewer 와 같은 «pane_dead 표식 세션이름» 줄)을 목으로 답하게 한 뒤 fn 을 부른다.
func withAOClaude(t *testing.T, status, viewers string, fn func(m *mockRunner, cwd string)) {
	t.Helper()
	t.Setenv("AO_DATA_DIR", "")
	withClaudeSessions(t, nil, nil, func() {
		home, err := homeDir()
		if err != nil {
			t.Fatal(err)
		}
		cwd := filepath.Join(home, ".ao", "data", "worktrees", "p", "orchestrator", "o1")
		files := map[string]string{
			"300.json": runFile(aoOrchPID, "sid-orch", cwd, status, "orch", "", 1000, aoStatusAt.UnixMilli()),
			"100.json": runFile(100, "sid-work", "/w/work", "busy", "work", "work:@0.%1", 1000, aoStatusAt.UnixMilli()),
		}
		dir := filepath.Join(home, claudeDir, sessionsDir)
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		aoSessionIDOf = func(pid int) string {
			if pid == aoOrchPID {
				return aoOrchID
			}
			return ""
		}
		m := newMockRunner()
		m.OnOutput([]byte(aoViewerPanes), nil, "tmux", "list-panes", "-a", "-F", "#{pane_id} #{pane_pid} #{session_name}")
		m.OnOutput([]byte(viewers), nil, "tmux", listViewersKey...)
		SetRunner(m)
		resetClaudeStatusCache()
		resetClaudeRunCache()
		fn(m, cwd)
	})
}

// viewerLookups 는 목이 받은 ao attach 표식 목록 호출 수다.
func viewerLookups(m *mockRunner) int {
	key := m.key("tmux", listViewersKey...)
	n := 0
	for _, g := range m.gets {
		if g == key {
			n++
		}
	}
	return n
}

// 그 AO 세션을 보는 세션은 그 AO Claude 의 상태를 보통 Claude 세션처럼 갖는다 — 상태·pid·시각·대화·폴더.
// pane 에서 도는 것은 ao 지만 사람이 보는 것은 오케스트레이터 Claude 다.
func TestAOViewerCarriesTheAOClaudeState(t *testing.T) {
	withAOClaude(t, "busy", "0  work\n0 orch-1 ao-orch-1\n", func(m *mockRunner, cwd string) {
		got := ClaudeStatuses()
		st, ok := got["ao-orch-1"]
		if !ok {
			t.Fatalf("the ao attach session has no state: %v", got)
		}
		if st.State != AIStateWorking || st.RawStatus != "busy" {
			t.Errorf("state = %v (%q), want working (busy)", st.State, st.RawStatus)
		}
		if st.PID != aoOrchPID || st.SessionID != "sid-orch" || st.CWD != cwd {
			t.Errorf("status = pid %d sid %q cwd %q, want the AO Claude's", st.PID, st.SessionID, st.CWD)
		}
		if !st.Since.Equal(aoStatusAt) {
			t.Errorf("since = %v, want %v", st.Since, aoStatusAt)
		}
		if st.AOSessionID != aoOrchID {
			t.Errorf("AOSessionID = %q, want %q", st.AOSessionID, aoOrchID)
		}
		if w, ok := got["work"]; !ok || w.PID != 100 || w.AOSessionID != "" {
			t.Errorf("the tmux Claude's row changed: %+v (ok=%v)", w, ok)
		}
		if len(got) != 2 {
			t.Errorf("%d rows, want 2: %v", len(got), got)
		}
	})
}

// 그 세션에 tmux 안의 Claude 가 이미 걸려 있으면 AO 상태로 덮지 않는다 — AO 쪽이 더 급해도 그렇다. 사람이 ao attach
// 세션에 pane 을 나눠 claude 를 띄운 경우다. 덮으면 목록의 pid·대화·AOSessionID 가 AO 쪽으로 바뀌어, 목록과
// mux agent ls 가 서로 다른 Claude 를 말하고 보관(p)도 로컬 Claude 를 두고 거절된다(2026-11-30 검토).
func TestAOViewerDoesNotOverrideATmuxClaudeInTheSameSession(t *testing.T) {
	withAOClaude(t, "waiting", "0 orch-1 work\n", func(m *mockRunner, cwd string) {
		got := ClaudeStatuses()
		w, ok := got["work"]
		if !ok {
			t.Fatalf("the work session has no state: %v", got)
		}
		if w.PID != 100 || w.AOSessionID != "" || w.RawStatus != "busy" {
			t.Errorf("work = pid %d AOSessionID %q status %q, want the tmux Claude (pid 100, \"\", busy)", w.PID, w.AOSessionID, w.RawStatus)
		}
	})
}

// 찾는 열쇠는 이름이 아니라 pane 표식이다. 이름을 바꾼 세션도 따라가고, 표식 없이 이름만 같은 세션(재부팅 뒤
// 맨 셸로 돌아온 ao-<id>)이나 끝난 pane, 다른 AO 세션의 표식은 상태를 받지 않는다.
func TestAOViewerIsFoundByItsMarker(t *testing.T) {
	cases := []struct {
		name    string
		viewers string
		want    string // 상태를 받을 세션, 없으면 빈 값
	}{
		{"이름을 바꾼 세션", "0  ao-orch-1\n0 orch-1 my-view\n", "my-view"},
		{"끝난 pane 의 표식", "1 orch-1 ao-orch-1\n", ""},
		{"다른 AO 세션의 표식", "0 orch-2 ao-orch-2\n", ""},
		{"표식 없음", "0  ao-orch-1\n0  work\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withAOClaude(t, "idle", tc.viewers, func(m *mockRunner, _ string) {
				got := ClaudeStatuses()
				for name, st := range got {
					if st.PID == aoOrchPID && name != tc.want {
						t.Errorf("the AO Claude's state went to %q, want %q", name, tc.want)
					}
				}
				if tc.want != "" {
					if st, ok := got[tc.want]; !ok || st.PID != aoOrchPID {
						t.Errorf("%q has no AO state: %v", tc.want, got)
					}
				}
			})
		})
	}
}

// idle 인 AO Claude 의 상태 나이도 보통 Claude 와 같은 규칙이다 — 대화 기록의 마지막 작업 시각(LastActive).
// AO 는 턴 사이에도 대화상자 같은 것으로 statusUpdatedAt 을 새로 쓸 수 있다(ai-state.md «상태의 나이»).
func TestAOViewerIdleAgeIsTheLastWork(t *testing.T) {
	withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, cwd string) {
		lastWork := aoStatusAt.Add(-3 * time.Hour)
		writeSessionTranscript(t, "sid-orch", cwd, []string{
			trUser(lastWork.Add(-time.Minute), "정리해 줘", false),
			trAssistant(lastWork, false),
		})
		resetClaudeStatusCache()
		st, ok := ClaudeStatuses()["ao-orch-1"]
		if !ok {
			t.Fatal("the ao attach session has no state")
		}
		if st.State != AIStateReady {
			t.Errorf("state = %v, want ready", st.State)
		}
		if !st.LastActive.Equal(lastWork) {
			t.Errorf("LastActive = %v, want the transcript's last work %v", st.LastActive, lastWork)
		}
	})
}

// 목록·mux status·패널이 읽는 Session 에도 그대로 실린다 — 도구는 claude, pid 는 그 AO Claude 다. 폴더는 그
// Claude 의 cwd 를 따르는 기존 규칙(processCwd) 그대로다.
func TestParseLineCarriesTheAOViewerState(t *testing.T) {
	withAOClaude(t, "waiting", "0 orch-1 ao-orch-1\n", func(m *mockRunner, cwd string) {
		line := "ao-orch-1|1|1711900000|0|" + cwd + "|1711900100|sh|555|0|0||"
		s, err := parseLine(line, ClaudeStatuses(), nil)
		if err != nil {
			t.Fatal(err)
		}
		tool, ok := SessionAITool(s)
		if !ok || tool.Name != "claude" {
			t.Errorf("tool = %+v (ok=%v), want claude", tool, ok)
		}
		if s.AIState != AIStateApproval || s.AIPID != aoOrchPID || !s.AISince.Equal(aoStatusAt) {
			t.Errorf("session = state %v pid %d since %v, want approval %d %v", s.AIState, s.AIPID, s.AISince, aoOrchPID, aoStatusAt)
		}
		if s.AOSessionID != aoOrchID {
			t.Errorf("AOSessionID = %q, want %q", s.AOSessionID, aoOrchID)
		}
	})
}

// 비용: 표식 목록은 살아 있는 AO Claude 의 상태 파일이 있을 때만, 상태 스캔(1초 TTL) 한 번에 한 번 묻는다.
// AO 를 쓰지 않는 기계(tmux 밖 Claude 는 herdr·맨 터미널뿐)와 죽은 AO Claude 의 파일만 남은 기계는 tmux 를 더
// 부르지 않는다. 표식이 하나도 없으면 환경(/proc/<pid>/environ)도 읽지 않는다.
func TestAOViewerLookupAsksTmuxOnlyForALiveAOClaude(t *testing.T) {
	t.Run("살아 있는 AO Claude", func(t *testing.T) {
		withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, _ string) {
			ClaudeStatuses()
			ClaudeStatuses() // TTL 안 — 다시 스캔하지 않는다
			if n := viewerLookups(m); n != 1 {
				t.Errorf("viewer lookups = %d, want 1 for one scan", n)
			}
			resetClaudeStatusCache()
			ClaudeStatuses()
			if n := viewerLookups(m); n != 2 {
				t.Errorf("viewer lookups = %d after a second scan, want 2", n)
			}
		})
	})
	t.Run("죽은 AO Claude 의 파일", func(t *testing.T) {
		withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, _ string) {
			isAlive = func(pid int, _ string) bool { return pid != aoOrchPID }
			if _, ok := ClaudeStatuses()["ao-orch-1"]; ok {
				t.Error("a dead AO Claude's state reached the viewer")
			}
			if n := viewerLookups(m); n != 0 {
				t.Errorf("viewer lookups = %d, want 0 — no live AO Claude", n)
			}
		})
	})
	t.Run("AO 가 아닌 tmux 밖 Claude", func(t *testing.T) {
		withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, _ string) {
			home, _ := homeDir()
			if err := os.Remove(filepath.Join(home, claudeDir, sessionsDir, "300.json")); err != nil {
				t.Fatal(err)
			}
			plain := runFile(400, "sid-plain", "/w/plain", "idle", "plain", "", 1000, 2000)
			if err := os.WriteFile(filepath.Join(home, claudeDir, sessionsDir, "400.json"), []byte(plain), 0o600); err != nil {
				t.Fatal(err)
			}
			ClaudeStatuses()
			if n := viewerLookups(m); n != 0 {
				t.Errorf("viewer lookups = %d, want 0 — the only outside Claude is not AO's", n)
			}
		})
	})
	t.Run("표식이 하나도 없으면 환경을 읽지 않는다", func(t *testing.T) {
		withAOClaude(t, "idle", "0  work\n0  ao-orch-1\n", func(m *mockRunner, _ string) {
			var asked []int
			aoSessionIDOf = func(pid int) string { asked = append(asked, pid); return aoOrchID }
			ClaudeStatuses()
			if len(asked) != 0 {
				t.Errorf("environ read for %v with no ao attach pane on the server", asked)
			}
		})
	})
}

// 남의 pane 에 글을 치는 길(mux agent prompt·PromptAgent·AnswerDialog·AnswerMulti·mux serve 의 보내기·mux agent ls)은
// 모두 Agents() 가 고른 Agent 만 받는다. 그 목록은 ao attach 세션을 Claude pane 으로 집지 않는다 — 그 pane 에 친 글은
// ao attach 를 거쳐 AO 오케스트레이터로 간다. 같은 픽스처에서 상태 스캔은 그 세션에 상태를 거는 것을 함께 본다
// (매핑이 실제로 일어나는 자리에서 확인한다). Agents() 는 표식 목록을 묻지도 않는다.
func TestAgentsNeverPickAnAOViewer(t *testing.T) {
	withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, _ string) {
		agents, err := Agents()
		if err != nil {
			t.Fatalf("Agents: %v", err)
		}
		if len(agents) != 1 || agents[0].Session != "work" || agents[0].PaneID != "%1" {
			t.Fatalf("agents = %+v, want only the tmux Claude in work", agents)
		}
		if n := viewerLookups(m); n != 0 {
			t.Errorf("Agents asked for the ao attach markers %d times", n)
		}
		for _, target := range []string{"ao-orch-1", "%5", "orch"} {
			if a, err := ResolveAgent(agents, target); !errors.Is(err, ErrNoAgent) {
				t.Errorf("ResolveAgent(%q) = %+v, %v — want ErrNoAgent", target, a, err)
			}
		}

		if _, ok := ClaudeStatuses()["ao-orch-1"]; !ok {
			t.Fatal("control: the status scan should map the AO Claude onto its viewer in this fixture")
		}
		// 상태 스캔이 캐시를 채운 뒤에도 같다.
		again, _ := Agents()
		if slices.ContainsFunc(again, func(a Agent) bool { return a.Session == "ao-orch-1" || a.PID == aoOrchPID }) {
			t.Errorf("agents after the status scan = %+v, picked the ao attach session", again)
		}
	})
}

// --claude 목록의 AO 행은 여전히 «tmux 밖» 이다 — Enter 는 OpenAOAttach(살아 있는 viewer 로 가기)를 거치고, 입양과
// 보관(claudeConversations 는 TmuxSession 으로 고른다)은 그 대화를 그 세션의 것으로 보지 않는다. 보관이 집으면
// ao attach 세션을 닫고 나중에 claude --resume 으로 둘째 프로세스를 띄운다.
func TestClaudeRunsKeepTheAORowOutsideTmuxBesideAViewer(t *testing.T) {
	withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, _ string) {
		runs := ClaudeRuns()
		var ao ClaudeRun
		for _, r := range runs {
			if r.SessionID == "sid-orch" {
				ao = r
			}
		}
		if !ao.AOManaged || ao.AOSessionID != aoOrchID {
			t.Fatalf("AO row = %+v, want AO-managed with id %s", ao, aoOrchID)
		}
		if ao.TmuxSession != "" || ao.Session.Attached {
			t.Errorf("AO row TmuxSession = %q attached=%v — the viewer made it a conversation in tmux", ao.TmuxSession, ao.Session.Attached)
		}
		if got := AdoptableRuns(runs); slices.ContainsFunc(got, func(r ClaudeRun) bool { return r.SessionID == "sid-orch" }) {
			t.Error("the AO conversation became adoptable")
		}
		if got := claudeConversations(runs, "ao-orch-1"); len(got) != 0 {
			t.Errorf("park would take %+v from the ao attach session", got)
		}
		if n := viewerLookups(m); n != 0 {
			t.Errorf("the conversation scan asked for the ao attach markers %d times", n)
		}
	})
}

// 토큰·비용: ao attach 세션의 pane 자식은 ao 라 pgrep 사슬(FindClaudeSession)로는 대화를 못 찾는다. 상태를 건
// Claude(AIPID)의 상태 파일을 바로 읽는다 — 틱마다 프로세스를 띄우지 않는다. 보통 세션은 지금 사슬 그대로다.
func TestSessionConversationReadsTheAOClaudeByPID(t *testing.T) {
	withAOClaude(t, "idle", "0 orch-1 ao-orch-1\n", func(m *mockRunner, cwd string) {
		sid, dir, err := SessionConversation(Session{Name: "ao-orch-1", PanePID: 555, AIPID: aoOrchPID, AOSessionID: aoOrchID})
		if err != nil || sid != "sid-orch" || dir != cwd {
			t.Errorf("SessionConversation(viewer) = %q %q %v, want sid-orch %q", sid, dir, err, cwd)
		}
		if slices.ContainsFunc(m.gets, func(g string) bool { return strings.HasPrefix(g, "pgrep ") }) {
			t.Errorf("the viewer's lookup spawned pgrep: %q", m.gets)
		}

		m.OnOutput([]byte("100\n"), nil, "pgrep", "-P", "111")
		sid, dir, err = SessionConversation(Session{Name: "work", PanePID: 111, AIPID: 100})
		if err != nil || sid != "sid-work" || dir != "/w/work" {
			t.Errorf("SessionConversation(work) = %q %q %v, want sid-work /w/work", sid, dir, err)
		}
		if !slices.Contains(m.gets, "pgrep -P 111") {
			t.Errorf("an ordinary session left the pgrep chain: %q", m.gets)
		}
	})
}
