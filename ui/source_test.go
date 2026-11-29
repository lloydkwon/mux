package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/lloydkwon/mux/tmux"
)

// fakeSource hands back what it was given. It is the first mock the ui package
// has had, and it is safe to add because it calls nothing — a test using it
// reaches neither tmux nor herdr.
type fakeSource struct {
	sessions []tmux.Session
	err      error
	captured string
	// asked records the preview keys, so a test can check the tree resolves to
	// the pane it means.
	asked []previewKey
}

func (f *fakeSource) Sessions() ([]tmux.Session, error) { return f.sessions, f.err }

func (f *fakeSource) Windows(session string) ([]tmux.Window, error) {
	for _, s := range f.sessions {
		if s.Name == session {
			return s.Windows, nil
		}
	}
	return nil, nil
}

func (f *fakeSource) Panes(string, int) ([]tmux.Pane, error) { return nil, nil }

// fakeSource carries chrome so the title/bar mechanism can be tested without
// standing up a real source.
func (f *fakeSource) Title(rows int) string { return "FAKE TITLE" }
func (f *fakeSource) Bar() string           { return "FAKE BAR" }

func (f *fakeSource) Capture(key previewKey) (string, error) {
	f.asked = append(f.asked, key)
	return f.captured, nil
}

// The whole compatibility story in one test: a Model nobody told about a source
// is the tmux Model it always was, and it can still change things.
func TestZeroModelIsTmuxAndWritable(t *testing.T) {
	var m Model
	if m.readOnly {
		t.Error("a zero Model came out read-only")
	}
	if _, ok := m.source().(tmuxSource); !ok {
		t.Errorf("a nil source resolved to %T, want tmuxSource", m.source())
	}
	if got := m.extraBar(); got != "" {
		t.Errorf("extraBar = %q, want empty for a plain tmux Model", got)
	}
}

func TestSourceLoadsSessionsFromTheSourceItWasGiven(t *testing.T) {
	fake := &fakeSource{sessions: []tmux.Session{
		{Name: "alpha"}, {Name: "beta"},
	}}
	m := Model{tree: newTreeState(), src: fake}

	msg := m.loadSessionsCmd()()
	loaded, ok := msg.(sessionsLoadedMsg)
	if !ok {
		t.Fatalf("msg = %T, want sessionsLoadedMsg", msg)
	}
	if len(loaded.sessions) != 2 || loaded.sessions[0].Name != "alpha" {
		t.Errorf("sessions = %v, want the source's own", names(loaded.sessions))
	}
}

// A source that cannot answer must reach m.err, where extraBar draws it — the
// same path a missing tmux binary already takes. Nothing new is needed for
// herdr being down; this pins that.
func TestSourceErrorReachesTheErrorBar(t *testing.T) {
	fake := &fakeSource{err: errors.New("herdr workspace: no server")}
	m := Model{tree: newTreeState(), src: fake}

	msg := m.loadSessionsCmd()()
	updated, _ := m.Update(msg)
	m = updated.(Model)

	if m.err == nil {
		t.Fatal("the source error was dropped")
	}
	if got := m.extraBar(); got == "" {
		t.Error("the error bar drew nothing for a source that is down")
	}
}

func TestSourcePreviewGoesThroughTheSource(t *testing.T) {
	fake := &fakeSource{captured: "hello from herdr"}
	m := Model{tree: newTreeState(), src: fake}

	msg := m.refreshPreviewCmd(previewKey{session: "alpha", window: 2, pane: -1})()
	loaded, ok := msg.(previewLoadedMsg)
	if !ok {
		t.Fatalf("msg = %T, want previewLoadedMsg", msg)
	}
	if loaded.content != "hello from herdr" {
		t.Errorf("content = %q, want the source's", loaded.content)
	}
	if len(fake.asked) != 1 || fake.asked[0].window != 2 {
		t.Errorf("asked = %v, want the key it was handed", fake.asked)
	}
}

// A read-only list opens showing its agents: those rows are the reason to look
// at it, and six collapsed chevrons ask the user to press tab six times for
// what they came for.
func TestReadOnlyListOpensExpanded(t *testing.T) {
	fake := &fakeSource{sessions: []tmux.Session{
		{Name: "alpha", Windows: []tmux.Window{{Index: 1, Name: "exec"}}},
	}}
	m := NewHerdrModel()
	m.src = fake

	updated, _ := m.Update(m.loadSessionsCmd()())
	m = updated.(Model)

	if !m.tree.isSessionExpanded("alpha") {
		t.Fatal("the list opened collapsed")
	}
	// The windows arrived with the session list, so the subtree has content on
	// the very first frame rather than a tick later.
	var windows int
	for _, it := range m.items {
		if it.kind == itemWindow {
			windows++
		}
	}
	if windows != 1 {
		t.Errorf("window rows = %d, want the seeded one on the first frame", windows)
	}
}

// Seen-once, not always: a subtree the user collapsed must stay collapsed.
func TestAutoExpandDoesNotUndoACollapse(t *testing.T) {
	fake := &fakeSource{sessions: []tmux.Session{{Name: "alpha"}}}
	m := NewHerdrModel()
	m.src = fake

	updated, _ := m.Update(m.loadSessionsCmd()())
	m = updated.(Model)
	m.tree.setSessionExpanded("alpha", false)

	updated, _ = m.Update(m.loadSessionsCmd()())
	m = updated.(Model)

	if m.tree.isSessionExpanded("alpha") {
		t.Error("the next tick re-opened a subtree the user had collapsed")
	}
}

// A tmux Model must not start expanding things on its own.
func TestTmuxListStillOpensCollapsed(t *testing.T) {
	fake := &fakeSource{sessions: []tmux.Session{{Name: "alpha"}}}
	m := Model{tree: newTreeState(), src: fake} // no readOnly

	updated, _ := m.Update(m.loadSessionsCmd()())
	m = updated.(Model)

	if m.tree.isSessionExpanded("alpha") {
		t.Error("a writable list expanded itself")
	}
}

// readOnlyModel is a herdr-shaped Model with one session under the cursor.
func readOnlyModel(t *testing.T) Model {
	t.Helper()
	fake := &fakeSource{sessions: []tmux.Session{
		{Name: "alpha", Windows: []tmux.Window{{Index: 1, Name: "exec"}}},
	}}
	m := NewHerdrModel()
	m.src = fake
	m.width, m.height = 100, 24
	updated, _ := m.Update(m.loadSessionsCmd()())
	return updated.(Model)
}

// The guard lives in activateCurrent alone, which enter and the double click
// share. A second guard in cmd/mux is exactly the drift that sharing prevents.
func TestReadOnlyEnterDoesNotAttach(t *testing.T) {
	m := readOnlyModel(t)
	updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)

	if got.AttachName() != "" {
		t.Errorf("attach target = %q, want none", got.AttachName())
	}
	if cmd != nil {
		t.Error("enter returned a command; read-only enter must do nothing")
	}
}

// Each of these opens a mode that would change tmux. The mode must not open at
// all — refusing later, inside the sub-model, would let the user type a name
// first and be told no afterwards.
func TestReadOnlyRefusesTheWriteKeys(t *testing.T) {
	for _, key := range []rune{'n', 'x', 'r', 'm'} {
		m := readOnlyModel(t)
		updated, _ := m.updateList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		if got := updated.(Model); got.mode != modeList {
			t.Errorf("%q opened mode %v, want the list to stay put", key, got.mode)
		}
	}
}

// "New shell" detaches and "New tmux session" creates. Both are writes, and in
// herdr mode neither has anything to act on.
func TestReadOnlyDropsTheActionRows(t *testing.T) {
	m := readOnlyModel(t)
	for _, it := range m.items {
		if it.kind == itemNewShell || it.kind == itemNewSession {
			t.Fatalf("an action row survived into the read-only list: %v", it.kind)
		}
	}
}

// A key that silently does nothing is indistinguishable from a broken program,
// so the bar says why — permanently, because a bar that comes and goes moves
// chromeTop and shifts every click target by a row.
func TestReadOnlySaysSoOnScreen(t *testing.T) {
	m := readOnlyModel(t)
	if got := ansi.Strip(m.extraBar()); !strings.Contains(got, "FAKE BAR") {
		t.Fatalf("extraBar = %q; nothing on screen explains why the write keys do nothing", got)
	}
	if got := ansi.Strip(m.titleBar()); !strings.Contains(got, "FAKE TITLE") {
		t.Errorf("title = %q, want the source's own", got)
	}
	// The help bar must not advertise keys the guards refuse.
	help := ansi.Strip(renderHelp(true, false))
	for _, gone := range []string{"attach", "new", "kill", "rename", "memo"} {
		if strings.Contains(help, gone) {
			t.Errorf("help still offers %q with writes blocked", gone)
		}
	}
	if !strings.Contains(help, "filter") {
		t.Error("help dropped a key that still works")
	}
	// A source that can commit a row keeps enter, and that is the one thing
	// separating a list you can read from a list you can act on.
	if got := ansi.Strip(renderHelp(true, true)); !strings.Contains(got, "resume") {
		t.Errorf("help = %q, want enter offered when the source can commit", got)
	}
}

// The herdr strings themselves, checked where they are written.
func TestHerdrChromeNamesItself(t *testing.T) {
	if got := (herdrSource{}).Title(6); !strings.Contains(got, "herdr") {
		t.Errorf("title = %q, want it to say herdr rather than tmux sessions", got)
	}
	if got := (herdrSource{}).Bar(); !strings.Contains(got, "read-only") {
		t.Errorf("bar = %q, want it to say the list is read-only", got)
	}
}

// --- Claude source -------------------------------------------------------

func claudeModelWith(runs []tmux.ClaudeRun) (Model, *claudeSource) {
	return claudeModelWithSource(&claudeSource{runs: runs})
}

// claudeModelWithSource 는 소스를 직접 받는다 — ao attach 스위치를 켠 소스가 필요한 시험이 쓴다.
func claudeModelWithSource(src *claudeSource) (Model, *claudeSource) {
	m := Model{tree: newTreeState(), src: src}
	sessions := make([]tmux.Session, 0, len(src.runs))
	for _, r := range src.runs {
		sessions = append(sessions, r.Session)
	}
	updated, _ := m.Update(sessionsLoadedMsg{sessions: sessions})
	return updated.(Model), src
}

// Held in tmux → go there, starting nothing.
func TestClaudeEnterGoesToTheSessionHoldingIt(t *testing.T) {
	m, _ := claudeModelWith([]tmux.ClaudeRun{{
		Session:     tmux.Session{Name: "alpha", Attached: true},
		SessionID:   "sid-1",
		CWD:         "/w/alpha",
		TmuxSession: "work",
	}})
	updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)

	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	if got.AttachName() != "work" {
		t.Errorf("attach = %q, want the tmux session holding the conversation", got.AttachName())
	}
	if got.ResumeRequest() != nil {
		t.Error("a conversation already in tmux asked to be started again")
	}
}

// Held elsewhere and idle → start it here under the *same* id. That is what
// lets the two copies fold back into one row afterwards, so mux stops offering
// to bring the same conversation over on every launch.
func TestClaudeEnterResumesAnIdleConversationUnderTheSameID(t *testing.T) {
	m, _ := claudeModelWith([]tmux.ClaudeRun{{
		Session:   tmux.Session{Name: "govgen-plan", AIState: tmux.AIStateReady},
		SessionID: "sid-2",
		CWD:       "/w/govgen",
		Elsewhere: true,
	}})
	updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)

	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	if got.AttachName() != "" {
		t.Errorf("attach = %q, want none — there is nothing to attach to yet", got.AttachName())
	}
	r := got.ResumeRequest()
	if r == nil {
		t.Fatal("no resume was requested")
	}
	if r.Dir != "/w/govgen" {
		t.Errorf("dir = %q, want the conversation's own directory", r.Dir)
	}
	if r.Forked {
		t.Error("an idle conversation was forked; the shared id is what makes this self-limiting")
	}
	if joined := strings.Join(r.Args, " "); joined != "claude --resume sid-2" {
		t.Errorf("args = %q, want a plain resume", joined)
	}
}

// The exception: something is working in it right now, so the two would append
// to one transcript. That one forks.
func TestClaudeEnterForksAConversationBeingWorkedInElsewhere(t *testing.T) {
	m, _ := claudeModelWith([]tmux.ClaudeRun{{
		Session:   tmux.Session{Name: "busy-one", AIState: tmux.AIStateWorking},
		SessionID: "sid-3",
		CWD:       "/w/busy",
		Elsewhere: true,
	}})
	updated, _ := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	r := updated.(Model).ResumeRequest()
	if r == nil {
		t.Fatal("no resume was requested")
	}
	if !r.Forked || !strings.Contains(strings.Join(r.Args, " "), "--fork-session") {
		t.Errorf("args = %v, want a forked resume", r.Args)
	}
}

// The write keys are gated on a source being set rather than on read-only:
// create, kill, rename and a note are operations on a tmux session, and a row
// here is a conversation.
func TestClaudeListStillRefusesTheTmuxWriteKeys(t *testing.T) {
	for _, key := range []rune{'n', 'x', 'r', 'm'} {
		m, _ := claudeModelWith([]tmux.ClaudeRun{{
			Session: tmux.Session{Name: "alpha"}, SessionID: "s", CWD: "/w",
		}})
		updated, _ := m.updateList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		if got := updated.(Model); got.mode != modeList {
			t.Errorf("%q opened mode %v on a conversation list", key, got.mode)
		}
	}
	m, _ := claudeModelWith([]tmux.ClaudeRun{{Session: tmux.Session{Name: "alpha"}}})
	for _, it := range m.items {
		if it.kind == itemNewShell || it.kind == itemNewSession {
			t.Fatal("an action row survived into the conversation list")
		}
	}
}

// AO 가 관리하는 tmux 밖 대화는 Enter 로 여기서 이어가지 않는다 — AO 가 원래
// 프로세스에 계속 메시지를 보내므로 resume 하면 같은 id 를 두 프로세스가 잡는다
// (이슈 #1). 작업 중이어도 포크하지 않는다. 대신 상태 줄이 이유를 말한다.
func TestClaudeEnterRefusesAnAOManagedConversation(t *testing.T) {
	for _, state := range []tmux.AIState{tmux.AIStateReady, tmux.AIStateWorking} {
		m, _ := claudeModelWith([]tmux.ClaudeRun{{
			Session:   tmux.Session{Name: "ao-worker", AIState: state},
			SessionID: "sid-ao",
			CWD:       "/home/u/.ao/data/worktrees/mux/feat-x",
			Elsewhere: true,
			AOManaged: true,
		}})
		updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
		got := updated.(Model)

		if r := got.ResumeRequest(); r != nil {
			t.Errorf("state %v: resume = %v, want none for an AO-managed conversation", state, r.Args)
		}
		if got.AttachName() != "" {
			t.Errorf("state %v: attach = %q, want none", state, got.AttachName())
		}
		if cmd != nil {
			t.Errorf("state %v: enter returned a command; refusing must not quit mux", state)
		}
		if !strings.Contains(got.notice, "Agent Orchestrator") {
			t.Errorf("state %v: notice = %q, want it to name Agent Orchestrator", state, got.notice)
		}
		if bar := ansi.Strip(got.extraBar()); !strings.Contains(bar, "Agent Orchestrator") {
			t.Errorf("state %v: extra bar = %q, want the refusal on screen", state, bar)
		}
	}
}

// 미리보기 칸은 Enter 가 하는 일을 적는 자리다. AO 대화에서는 Enter 가 아무것도
// 시작하지 않으므로 resume 명령을 싣지 않는다 — 보이면 손으로 치라는 권유가 된다.
func TestClaudePreviewSaysAOManagedAndOffersNoResume(t *testing.T) {
	for _, state := range []tmux.AIState{tmux.AIStateReady, tmux.AIStateWorking} {
		notice := elsewhereNotice(tmux.ClaudeRun{
			Session:   tmux.Session{Name: "ao-worker", AIState: state, AIPID: 42},
			SessionID: "sid-ao",
			CWD:       "/home/u/.ao/data/worktrees/mux/feat-x",
			Elsewhere: true,
			AOManaged: true,
		}, false)
		if !strings.Contains(notice, "Agent Orchestrator") {
			t.Errorf("state %v: preview does not say who manages it:\n%s", state, notice)
		}
		for _, banned := range []string{"--resume", "--fork-session", "Enter starts it here"} {
			if strings.Contains(notice, banned) {
				t.Errorf("state %v: preview offers %q for an AO-managed conversation:\n%s", state, banned, notice)
			}
		}
	}
}

// tmux 안에 이미 있는 AO 대화는 그 세션으로 간다 — 이미 열린 것을 보러 가는 일은
// 아무것도 시작하지 않는다. AO 거절이 tmux attach 보다 앞으로 오면 이것이 깨진다.
// ao attach 가 있어도 같다: tmux 안에 있는 그 pane 이 곧 AO 가 모는 화면이다.
func TestClaudeEnterStillGoesToAnAOManagedConversationInTmux(t *testing.T) {
	for _, aoAttach := range []bool{false, true} {
		m, _ := claudeModelWithSource(&claudeSource{aoAttach: aoAttach, runs: []tmux.ClaudeRun{{
			Session:     tmux.Session{Name: "ao-worker", Attached: true},
			SessionID:   "sid-ao",
			CWD:         "/home/u/.ao/data/worktrees/mux/feat-x",
			TmuxSession: "ao-worker",
			AOManaged:   true,
			AOSessionID: "mux-7",
		}}})
		updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
		got := updated.(Model)

		if cmd == nil {
			t.Fatalf("aoAttach=%v: enter did nothing", aoAttach)
		}
		if got.AttachName() != "ao-worker" {
			t.Errorf("aoAttach=%v: attach = %q, want the tmux session already holding it", aoAttach, got.AttachName())
		}
		if got.ResumeRequest() != nil || got.AOAttachRequest() != nil {
			t.Errorf("aoAttach=%v: a conversation already in tmux asked to be opened again", aoAttach)
		}
	}
}

// aoRun 은 AO 가 관리하는 tmux 밖 대화 하나다.
func aoRun(state tmux.AIState, aoID string) tmux.ClaudeRun {
	return tmux.ClaudeRun{
		Session:     tmux.Session{Name: "ao-orch", AIState: state, AIPID: 42},
		SessionID:   "sid-ao",
		CWD:         "/home/u/.ao/data/worktrees/mux/orchestrator/o1",
		Elsewhere:   true,
		AOManaged:   true,
		AOSessionID: aoID,
	}
}

// ao attach 를 쓸 수 있고 AO 세션 id 를 읽었으면, Enter 는 그 대화를 몰고 있는 AO 세션의 화면에 붙는다. resume 도
// 포크도 아니어서 같은 대화 id 를 둘째 프로세스가 잡지 않는다 — 작업 중이어도 같다. 무엇을 만들고 어디로 갈지는
// TUI 가 끝난 뒤 cmd/mux 가 정한다(tmux.OpenAOAttach). Update 는 대상만 적는다.
func TestClaudeEnterAttachesToTheAOSessionWhenAOAttachIsThere(t *testing.T) {
	for _, state := range []tmux.AIState{tmux.AIStateReady, tmux.AIStateWorking} {
		m, _ := claudeModelWithSource(&claudeSource{aoAttach: true,
			runs: []tmux.ClaudeRun{aoRun(state, "agent-orchestrator-fork-1")}})
		updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
		got := updated.(Model)

		if cmd == nil {
			t.Errorf("state %v: enter did not leave the TUI", state)
		}
		r := got.AOAttachRequest()
		if r == nil {
			t.Fatalf("state %v: no ao attach was requested (notice %q)", state, got.notice)
		}
		if r.AOSession != "agent-orchestrator-fork-1" {
			t.Errorf("state %v: AO session = %q, want agent-orchestrator-fork-1", state, r.AOSession)
		}
		if r.Dir != "/home/u/.ao/data/worktrees/mux/orchestrator/o1" {
			t.Errorf("state %v: dir = %q, want the conversation's directory", state, r.Dir)
		}
		if got.ResumeRequest() != nil {
			t.Errorf("state %v: an AO conversation was resumed here", state)
		}
		if got.AttachName() != "" {
			t.Errorf("state %v: attach = %q, want none — the viewer session does not exist yet", state, got.AttachName())
		}
	}
}

// 붙을 수 없으면 지금처럼 거절하고 mux 를 닫지 않는다. ao attach 가 없거나(제로값 — 그래서 go test 는 진짜 ao 를
// 부르지 않는다), AO 세션 id 를 읽지 못했거나(Linux 가 아님, 프로세스가 사라짐). 상태 줄이 어느 쪽인지 말한다.
func TestClaudeEnterRefusesAnAOConversationItCannotAttachTo(t *testing.T) {
	for _, tc := range []struct {
		name     string
		aoAttach bool
		id       string
		want     string
	}{
		{"no ao attach", false, "mux-7", "ao attach"},
		{"no AO session id", true, "", "AO session id"},
	} {
		m, _ := claudeModelWithSource(&claudeSource{aoAttach: tc.aoAttach,
			runs: []tmux.ClaudeRun{aoRun(tmux.AIStateReady, tc.id)}})
		updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
		got := updated.(Model)

		if got.AOAttachRequest() != nil || got.ResumeRequest() != nil || got.AttachName() != "" {
			t.Errorf("%s: enter opened something", tc.name)
		}
		if cmd != nil {
			t.Errorf("%s: refusing must not quit mux", tc.name)
		}
		bar := ansi.Strip(got.extraBar())
		if !strings.Contains(bar, "Agent Orchestrator") || !strings.Contains(bar, tc.want) {
			t.Errorf("%s: extra bar = %q, want it to name Agent Orchestrator and %q", tc.name, bar, tc.want)
		}
	}
}

// 미리보기는 Enter 가 할 일을 적는 자리다. 붙을 수 있으면 그 명령, AO 가 계속 몬다는 것, Ctrl-] 로 떨어진다는 것을
// 적는다. resume 명령은 여전히 싣지 않는다.
func TestClaudePreviewSaysEnterAttachesWithAOAttach(t *testing.T) {
	notice := elsewhereNotice(aoRun(tmux.AIStateReady, "mux-7"), true)
	for _, want := range []string{"Agent Orchestrator", "ao attach mux-7", "AO keeps driving", "Ctrl-]"} {
		if !strings.Contains(notice, want) {
			t.Errorf("preview lacks %q:\n%s", want, notice)
		}
	}
	for _, banned := range []string{"--resume", "--fork-session", "Enter does not open"} {
		if strings.Contains(notice, banned) {
			t.Errorf("preview says %q although enter attaches:\n%s", banned, notice)
		}
	}
}

// 붙을 수 없으면 지금의 설명에, 붙으려면 무엇이 있어야 하는지 한 줄이 더해진다. 그 줄은 Enter 가 하는 일이 아니므로
// 명령처럼 보이지 않게 쓴다.
func TestClaudePreviewSaysWhatAttachingNeeds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		aoAttach bool
		id       string
		want     string
	}{
		{"no ao attach", false, "mux-7", "`ao attach`"},
		{"no AO session id", true, "", "AO_SESSION_ID"},
	} {
		notice := elsewhereNotice(aoRun(tmux.AIStateReady, tc.id), tc.aoAttach)
		for _, want := range []string{"Enter does not open it here", tc.want} {
			if !strings.Contains(notice, want) {
				t.Errorf("%s: preview lacks %q:\n%s", tc.name, want, notice)
			}
		}
		for _, banned := range []string{"--resume", "Ctrl-]", "ao attach mux-7"} {
			if strings.Contains(notice, banned) {
				t.Errorf("%s: preview offers %q though enter cannot attach:\n%s", tc.name, banned, notice)
			}
		}
	}
}

// herdr 가 쥔 대화도 AO 처럼 tmux 밖에서는 열지 않는다 — resume 도 포크도 하지 않고, 거절을 상태 줄에 남긴다.
// herdr 를 읽지 못한 때(HeldUnsure)도 같고, 상태 줄이 그렇다고 말한다.
func TestClaudeEnterRefusesAHerdrHeldConversation(t *testing.T) {
	for _, tc := range []struct {
		unsure bool
		want   string
	}{{false, "held by herdr"}, {true, "herdr could not be read"}} {
		m, _ := claudeModelWith([]tmux.ClaudeRun{{
			Session:    tmux.Session{Name: "loop-exec", AIState: tmux.AIStateReady},
			SessionID:  "sid-h",
			CWD:        "/w/loop",
			Elsewhere:  true,
			HeldBy:     "herdr",
			HeldUnsure: tc.unsure,
		}})
		updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
		got := updated.(Model)
		if r := got.ResumeRequest(); r != nil {
			t.Errorf("unsure=%v: resume = %v, want none for a conversation herdr holds", tc.unsure, r.Args)
		}
		if got.AttachName() != "" || cmd != nil {
			t.Errorf("unsure=%v: attach=%q cmd=%v, want mux to stay open", tc.unsure, got.AttachName(), cmd != nil)
		}
		if bar := ansi.Strip(got.extraBar()); !strings.Contains(bar, tc.want) {
			t.Errorf("unsure=%v: extra bar = %q, want %q", tc.unsure, bar, tc.want)
		}
	}
}

// 미리보기는 누가 쥐었는지 말하고, resume 명령을 싣지 않는다(AO 와 같은 이유).
func TestClaudePreviewSaysHerdrHoldsItAndOffersNoResume(t *testing.T) {
	notice := elsewhereNotice(tmux.ClaudeRun{
		Session:   tmux.Session{Name: "loop-exec", AIState: tmux.AIStateReady, AIPID: 42},
		SessionID: "sid-h",
		CWD:       "/w/loop",
		Elsewhere: true,
		HeldBy:    "herdr",
	}, false)
	if !strings.Contains(notice, "held by herdr") {
		t.Errorf("preview does not say who holds it:\n%s", notice)
	}
	for _, banned := range []string{"--resume", "--fork-session", "Enter starts it here"} {
		if strings.Contains(notice, banned) {
			t.Errorf("preview offers %q for a conversation herdr holds:\n%s", banned, notice)
		}
	}
}

// 다른 tmux 서버 안에서 살아 있는 대화(부모 사슬로 가린 HeldBy)도 herdr 처럼 열지 않는다. 상태 줄은 이유를 앞에
// 두고 어느 서버인지 말한다 — 68칸 팝업에서는 줄 끝이 잘린다. 미리보기는 누가 쥐었는지 말하고 resume 명령을
// 싣지 않는다.
func TestClaudeEnterRefusesAConversationInAnotherTmuxServer(t *testing.T) {
	const by = "another tmux server (/tmp/tmux-1000/default)"
	run := tmux.ClaudeRun{
		Session:   tmux.Session{Name: "mux-plan", AIState: tmux.AIStateReady, AIPID: 1756628},
		SessionID: "2f25378c",
		CWD:       "/w/mux",
		Elsewhere: true,
		HeldBy:    by,
	}
	m, _ := claudeModelWith([]tmux.ClaudeRun{run})
	updated, cmd := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if r := got.ResumeRequest(); r != nil {
		t.Errorf("resume = %v, want none for a conversation another tmux server holds", r.Args)
	}
	if got.AttachName() != "" || cmd != nil {
		t.Errorf("attach=%q cmd=%v, want mux to stay open", got.AttachName(), cmd != nil)
	}
	bar := ansi.Strip(got.extraBar())
	if !strings.HasPrefix(strings.TrimSpace(bar), "held by "+by) {
		t.Errorf("extra bar = %q, want it to start with %q", bar, "held by "+by)
	}
	if strings.Count(bar, "another tmux server") != 1 {
		t.Errorf("extra bar = %q, want the holder named once", bar)
	}

	notice := elsewhereNotice(run, false)
	if !strings.Contains(notice, "held by "+by) {
		t.Errorf("preview does not say which server holds it:\n%s", notice)
	}
	for _, banned := range []string{"--resume", "--fork-session", "Enter starts it here"} {
		if strings.Contains(notice, banned) {
			t.Errorf("preview offers %q for a conversation another tmux server holds:\n%s", banned, notice)
		}
	}
}

// tmux 안에 이미 있으면 그 세션으로 간다 — herdr 거절이 tmux attach 보다 앞으로 오면 이것이 깨진다.
func TestClaudeEnterStillGoesToAHerdrHeldConversationInTmux(t *testing.T) {
	m, _ := claudeModelWith([]tmux.ClaudeRun{{
		Session:     tmux.Session{Name: "loop-exec", Attached: true},
		SessionID:   "sid-h",
		CWD:         "/w/loop",
		TmuxSession: "loop-exec",
		HeldBy:      "herdr",
	}})
	updated, _ := m.updateList(tea.KeyMsg{Type: tea.KeyEnter})
	if got := updated.(Model).AttachName(); got != "loop-exec" {
		t.Errorf("attach = %q, want the tmux session", got)
	}
}
