package ui

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/lloydkwon/mux/tmux"
)

// claudeSource lists Claude conversations rather than terminals.
//
// It is the only source whose rows are not places: a conversation is a
// transcript plus, sometimes, a process holding it. That is the whole reason
// this source exists — the row survives the terminal, so the work can be picked
// up somewhere else — and it is why Activate has two answers instead of one.
type claudeSource struct {
	// mu guards runs, which Sessions fills and Activate reads. They run on
	// different goroutines: the loaders are tea.Cmds and Activate is called
	// from Update.
	mu   sync.Mutex
	runs []tmux.ClaudeRun
	// aoAttach 는 PATH 의 ao 에 `ao attach` 가 있다는 뜻이다. cmd/mux 가 켤 때 한 번 묻고(tmux.AOAttachAvailable)
	// 만든 뒤로 바뀌지 않는다. 제로값 false 가 예전 동작(AO 대화는 거절)이라 go test ./ui 는 진짜 ao 를 부르지 않는다.
	aoAttach bool
}

func (c *claudeSource) Sessions() ([]tmux.Session, error) {
	runs := tmux.ClaudeSessions()
	c.mu.Lock()
	c.runs = runs
	c.mu.Unlock()

	sessions := make([]tmux.Session, 0, len(runs))
	for _, r := range runs {
		sessions = append(sessions, r.Session)
	}
	return sessions, nil
}

// Windows and Panes are empty: a conversation has no subtree. Expanding a row
// draws nothing, which is what the tree already does for a session with no
// windows cached.
func (c *claudeSource) Windows(string) ([]tmux.Window, error)  { return nil, nil }
func (c *claudeSource) Panes(string, int) ([]tmux.Pane, error) { return nil, nil }

func (c *claudeSource) find(session string) (tmux.ClaudeRun, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.runs {
		if r.Session.Name == session {
			return r, true
		}
	}
	return tmux.ClaudeRun{}, false
}

// Capture previews the pane a conversation is running in — and, when it is not
// running in one mux can read, says so instead.
//
// A blank right-hand column was the first version and it was the wrong answer.
// Seven of ten rows here are held by panes that are not tmux's, so the pane the
// list is *about* would have been empty most of the time, and empty reads as
// broken rather than as "elsewhere". This column is the thing the user reads
// before committing, so it is where the consequence of enter belongs.
func (c *claudeSource) Capture(key previewKey) (string, error) {
	r, ok := c.find(key.session)
	if !ok {
		return "", nil
	}
	if target := tmux.ClaudePaneTarget(r); target != "" {
		return tmux.CapturePaneTarget(target)
	}
	return elsewhereNotice(r, c.aoAttach), nil
}

// elsewhereNotice explains a conversation mux cannot show, and what enter will
// do about it.
//
// It spells out the exact command, because the two cases differ in a way a row
// cannot carry: an idle conversation is resumed under its own id, which is what
// lets the two copies collapse back into one row afterwards, while one that is
// actively working is forked so the two never interleave.
//
// aoAttach 는 claudeSource.aoAttach 다 — AO 대화에서 Enter 가 붙을 수 있는지가 그것에 달렸다.
func elsewhereNotice(r tmux.ClaudeRun, aoAttach bool) string {
	if r.AOManaged {
		return aoManagedNotice(r, aoAttach)
	}
	if r.HeldBy != "" {
		return heldNotice(r)
	}
	fork := tmux.ClaudeBusyElsewhere(r)

	var b strings.Builder
	b.WriteString("This conversation is not running in tmux.\n\n")
	writeRunFacts(&b, r)
	b.WriteString("\nEnter starts it here with:\n\n")
	b.WriteString("  claude " + strings.Join(tmux.ClaudeResumeArgs(r.SessionID, fork), " ") + "\n")
	if fork {
		b.WriteString("\nSomething is working in this conversation right now, so the resume\n")
		b.WriteString("is forked: the new one gets its own id and every message so far,\n")
		b.WriteString("and the two never append to one transcript. The copy you leave\n")
		b.WriteString("behind is untouched.\n")
	} else {
		b.WriteString("\nSame id, not a fork — so once this is running the two copies show\n")
		b.WriteString("as one row again, and mux stops offering to bring it over.\n")
	}
	return b.String()
}

// writeRunFacts 는 미리보기의 폴더·세션 id·프로세스 줄을 쓴다.
func writeRunFacts(b *strings.Builder, r tmux.ClaudeRun) {
	if r.CWD != "" {
		b.WriteString("  directory  " + r.CWD + "\n")
	}
	b.WriteString("  session    " + r.SessionID + "\n")
	if r.Session.AIPID > 0 {
		b.WriteString("  process    pid " + strconv.Itoa(r.Session.AIPID) + ", still running\n")
	}
}

// canAOAttach 는 AO 대화에서 Enter 가 그 AO 세션 화면에 붙을 수 있는지 답한다 — ao attach 가 있고, AO 세션 id 를
// 읽었을 때다. 미리보기·거절·Activate 가 같은 답을 쓴다.
func canAOAttach(r tmux.ClaudeRun, aoAttach bool) bool { return aoAttach && r.AOSessionID != "" }

// aoManagedRefusal 은 AO 가 관리하는 대화에서 붙을 수 없을 때 Enter 를 누르면 상태 줄에 뜬다.
// 무엇이 없어서 못 붙는지 말한다 — ao attach 가 없는지, 그 대화의 AO 세션 id 를 못 읽었는지. 이유를 앞에 둔다:
// 좁은 팝업(68칸)에서는 줄 끝이 잘린다.
func aoManagedRefusal(aoAttach bool) string {
	if !aoAttach {
		return "managed by Agent Orchestrator — viewing it needs ao attach, not opened here"
	}
	return "managed by Agent Orchestrator — no AO session id to attach to, not opened here"
}

// aoManagedNotice 는 Agent Orchestrator(AO)가 관리하는 tmux 밖 대화의 미리보기다.
//
// claude --resume 명령은 어느 경우에도 싣지 않는다 — 여기서 Enter 는 대화를 시작하지 않고, 명령을 보이면 손으로
// 치라는 권유가 된다. 붙을 수 있으면 Enter 가 실제로 하는 일(ao attach <id>)을 적는다. 그것은 대화의 둘째 사본이
// 아니라 AO 가 몰고 있는 바로 그 터미널을 보는 것이다.
func aoManagedNotice(r tmux.ClaudeRun, aoAttach bool) string {
	var b strings.Builder
	b.WriteString("This conversation is managed by Agent Orchestrator (AO).\n\n")
	writeRunFacts(&b, r)
	if r.AOSessionID != "" {
		b.WriteString("  AO session " + r.AOSessionID + "\n")
	}
	if canAOAttach(r, aoAttach) {
		b.WriteString("\nEnter opens AO's own screen for it in tmux with:\n\n")
		b.WriteString("  ao attach " + r.AOSessionID + "\n")
		b.WriteString("\nAO keeps driving the conversation — this is a view of the terminal\n")
		b.WriteString("AO runs it in, not a second copy. While you are attached, that\n")
		b.WriteString("terminal takes your terminal's size. Ctrl-] detaches and closes it.\n")
		return b.String()
	}
	b.WriteString("\nEnter does not open it here. AO keeps sending its next message\n")
	b.WriteString("to the process already holding it, so a copy started here would\n")
	b.WriteString("hold the same conversation id as the one AO is driving.\n")
	if !aoAttach {
		b.WriteString("\nViewing AO's screen for it from here needs an ao with `ao attach`.\n")
	} else {
		b.WriteString("\nao attach is there, but this process carries no AO session id\n")
		b.WriteString("(AO_SESSION_ID could not be read), so there is nothing to attach to.\n")
	}
	return b.String()
}

// heldRefusal 은 tmux 밖에서 쥔 대화(herdr, 다른 tmux 서버)에서 Enter 를 눌렀을 때 상태 줄에 뜬다. 쥔 쪽의 이름은
// 한 번만 쓴다 — 다른 서버의 이름에는 소켓 경로가 들어 길고, 68칸 팝업에서는 줄 끝이 잘린다.
func heldRefusal(r tmux.ClaudeRun) string {
	if r.HeldUnsure {
		return r.HeldBy + " could not be read — not opened here, it may still hold this conversation"
	}
	return "held by " + r.HeldBy + " — not opened here, go to it there"
}

// heldNotice 는 tmux 밖에서 쥔 대화(herdr, 다른 tmux 서버)의 미리보기다. aoManagedNotice 와 같은 이유로 claude
// --resume 명령을 싣지 않는다 — 여기서 Enter 는 아무것도 시작하지 않는다.
func heldNotice(r tmux.ClaudeRun) string {
	var b strings.Builder
	if r.HeldUnsure {
		b.WriteString(r.HeldBy + " is running but could not be read, so mux cannot tell\n")
		b.WriteString("whether it holds this conversation.\n\n")
	} else {
		b.WriteString("This conversation is held by " + r.HeldBy + ".\n\n")
	}
	writeRunFacts(&b, r)
	b.WriteString("\nEnter does not open it here. Its next message can come from there at any\n")
	b.WriteString("time (a review loop, or you typing in that pane), so a copy started here\n")
	b.WriteString("would hold the same conversation id as the process already running it.\n")
	return b.String()
}

// Activate says what `enter` means for a conversation, and the split is the
// point of the whole feature.
//
// Held in tmux → go there. Nothing is started, and the conversation the user is
// looking at is the one they land in.
//
// Held anywhere else, or nowhere → start it here. That is a resume, and it
// keeps the conversation's own id — which is what makes the two processes
// collapse back into one row on the next scan, and what stops mux offering to
// bring the same conversation over again for ever.
//
// The exception is a conversation something else is *actively working in*.
// There the two would genuinely interleave, so that one forks instead.
//
// AO 가 관리하는 대화는 tmux 밖이면 resume 도 포크도 하지 않는다. 그래서 이 검사는 포크
// 판단보다 앞에 있다. `ao attach` 가 있고 AO 세션 id 를 읽었으면 그 AO 세션의 화면에 붙고
// (aoAttachRequest — 세션을 찾거나 만드는 것은 cmd/mux), 아니면 거절한다. tmux 안에 있으면 위의
// 첫 분기로 그 세션에 간다: 이미 열린 것을 보러 가는 일은 아무것도 시작하지 않는다. herdr 나 다른 tmux
// 서버가 쥔 대화(HeldBy)는 거절뿐이다.
func (c *claudeSource) Activate(session string) (activation, bool) {
	r, ok := c.find(session)
	if !ok {
		return activation{}, false
	}
	if r.TmuxSession != "" {
		// The session, not the pane. AttachToSession addresses windows and
		// panes by index while Claude records them by id (@2, %4), and the
		// pane holding the conversation is the active one in all but the
		// contrived case — landing in the session is the answer that needs no
		// translation.
		return activation{attach: previewKey{session: r.TmuxSession, window: -1, pane: -1}}, true
	}
	if r.AOManaged {
		if canAOAttach(r, c.aoAttach) {
			return activation{aoAttach: &aoAttachRequest{AOSession: r.AOSessionID, Dir: r.CWD}}, true
		}
		return activation{refusal: aoManagedRefusal(c.aoAttach)}, false
	}
	if r.HeldBy != "" {
		return activation{refusal: heldRefusal(r)}, false
	}
	name := tmux.SafeSessionName(r.Session.Name)
	if name == "" || r.CWD == "" || r.SessionID == "" {
		return activation{}, false
	}
	fork := tmux.ClaudeBusyElsewhere(r)
	return activation{resume: &resumeRequest{
		Name:   name,
		Dir:    r.CWD,
		Args:   append([]string{"claude"}, tmux.ClaudeResumeArgs(r.SessionID, fork)...),
		Forked: fork,
	}}, true
}

func (*claudeSource) Title(rows int) string {
	return fmt.Sprintf("⚡ claude sessions %d", rows)
}

// Bar names what enter does, because here it does two different things and the
// difference matters: one of them starts a process.
func (*claudeSource) Bar() string {
	return "claude — enter attaches where it runs, or resumes it here · new/kill/rename/memo are off"
}

// NewClaudeModel returns a Model that lists Claude conversations.
//
// Not read-only: enter is the reason to open it. What it does block is
// everything that would change *tmux* — creating, killing, renaming, a note —
// because none of those are operations on a conversation, and the rows here are
// conversations. That gate is m.src being set, not m.readOnly.
//
// It skips NewModel for the reason NewHerdrModel does: the @project_dir filter
// seed is a tmux answer that matches no row here.
//
// aoAttach 는 PATH 의 ao 에 `ao attach` 가 있는지다(cmd/mux 가 tmux.AOAttachAvailable 로 한 번 묻는다). 참이면
// AO 가 관리하는 대화의 Enter 가 그 AO 세션 화면에 붙고, 거짓이면 지금처럼 거절한다.
func NewClaudeModel(aoAttach bool) Model {
	prefs, err := loadPreferences()
	return Model{
		tree:  newTreeState(),
		prefs: prefs,
		err:   err,
		src:   &claudeSource{aoAttach: aoAttach},
	}
}
