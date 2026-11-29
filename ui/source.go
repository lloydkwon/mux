package ui

import "github.com/lloydkwon/mux/tmux"

// sessionSource is where the list, the tree and the preview come from.
//
// It is declared here rather than in tmux or herdr because this is where it is
// used, and because Capture takes a previewKey — a ui concept. The two
// implementations sit beside it: tmuxSource does what the loaders always did,
// herdrSource wraps the herdr package.
//
// **A nil source means tmux.** That is the whole compatibility story: every
// existing caller, and every test that builds a Model{...} by hand, keeps the
// behaviour it had without naming a source. It is the same rule exePath uses to
// disable the panel's self-restart and editorBin uses to disable its right
// click — a zero value that means "as before" is what keeps `go test ./ui` off
// the developer's own machine.
//
// One interface rather than four function fields: with four, the nil check
// lives in four places, and forgetting one would send herdr mode to tmux, which
// on a machine with no tmux server is a silently empty list — the failure that
// is hardest to trace back to its cause.
type sessionSource interface {
	Sessions() ([]tmux.Session, error)
	Windows(session string) ([]tmux.Window, error)
	Panes(session string, window int) ([]tmux.Pane, error)
	Capture(key previewKey) (string, error)
}

// tmuxSource is the default, and every method is the call the package-level
// loader made before the seam existed.
type tmuxSource struct{}

func (tmuxSource) Sessions() ([]tmux.Session, error) { return tmux.ListSessions() }

func (tmuxSource) Windows(session string) ([]tmux.Window, error) {
	return tmux.ListWindows(session)
}

func (tmuxSource) Panes(session string, window int) ([]tmux.Pane, error) {
	return tmux.ListPanes(session, window)
}

func (tmuxSource) Capture(key previewKey) (string, error) {
	return tmux.CapturePaneTarget(key.target())
}

// resumeRequest is a row that cannot be attached to because nothing in tmux is
// holding it — the conversation has to be started somewhere before there is
// anywhere to go. cmd/mux acts on it after the TUI exits, the same way it acts
// on attachTarget, and for the same reason: creating a session and attaching to
// it are both things that must not happen inside the Bubble Tea loop.
type resumeRequest struct {
	// Name is the tmux session to create, already sanitised.
	Name string
	Dir  string
	// Args is the command to run in it, argv style.
	Args []string
	// Forked records that something else still holds the conversation, so the
	// resume was given its own id rather than sharing a transcript.
	Forked bool
}

// aoAttachRequest 는 AO(Agent Orchestrator)가 관리하는 대화를 고른 답이다 — 그 대화를 여기서 열지 않고, 그것을
// 몰고 있는 AO 세션의 터미널 화면에 `ao attach` 로 붙는다. cmd/mux 가 TUI 가 끝난 뒤 tmux.OpenAOAttach 로 그 세션을
// 찾거나 만들고 붙는다.
//
// resumeRequest 와 따로 둔 것은 소비하는 쪽의 뜻이 달라서다. resume 은 늘 새 세션을 만들고 이름이 겹치면 -2 를
// 붙인다(겹치는 것은 다른 대화다). 여기서는 같은 AO 세션을 보는 세션이 이미 있으면 그리로 가야 한다(둘째 ao attach 는
// AO 의 PTY 크기를 다툰다). 명령도 ui 가 아니라 tmux 가 짓는다 — Args·Forked 는 여기서 뜻이 없다.
type aoAttachRequest struct {
	// AOSession 은 `ao attach` 가 받는 AO 세션 id 다. tmux 스캔이 모양을 검사한 값이다.
	AOSession string
	// Dir 은 대화의 폴더다. 세션의 시작 폴더일 뿐 ao attach 의 동작과는 무관하다.
	Dir string
}

// activation 은 소스가 답한 «이 행을 고르면 할 일» 이다. 많아야 하나가 채워진다: 이미 있는 tmux 대상에 붙기
// (attach), 대화를 여기서 시작하기(resume), AO 세션 화면에 붙기(aoAttach). refusal 은 고를 수 없을 때 상태 줄에
// 띄울 이유다.
type activation struct {
	attach   previewKey
	resume   *resumeRequest
	aoAttach *aoAttachRequest
	refusal  string
}

// sourceActivator is the optional half of a source: what committing a row
// means.
//
// It is separate from sessionSource because the two answers are unrelated. A
// source that only lists implements neither and its rows do nothing when
// committed (herdr); a source whose rows live somewhere mux can reach says
// where (tmux); a source whose rows may live nowhere yet says how to start one
// (Claude). Folding this into sessionSource would make every source answer a
// question most of them have no business answering.
type sourceActivator interface {
	// Activate reports what to do with the named row: attach to a tmux target,
	// or start one. ok is false when the row cannot be committed at all.
	//
	// ok 가 거짓일 때 activation 의 refusal 이 상태 줄에 띄울 이유다. 빈 값이면 말할 것이 없다는
	// 뜻이고, 그때는 지금처럼 아무 말 없이 돌아온다.
	Activate(session string) (activation, bool)
}

// sourceChrome lets a source name itself on screen.
//
// The title and the standing bar say what the rows *are* and what is off, and
// only the source knows both. Keeping the strings beside the source that means
// them is what stops the list claiming to be listing tmux sessions while it
// draws something else — which it did, until it said "herdr" in one place and
// "tmux sessions" in the title right above it.
//
// tmuxSource implements neither: its title is the default and it has nothing to
// warn about.
type sourceChrome interface {
	Title(rows int) string
	Bar() string
}

// chrome returns the source's own title and bar, and whether it has any.
func (m Model) chrome() (sourceChrome, bool) {
	c, ok := m.src.(sourceChrome)
	return c, ok
}

// source returns the source to read from, resolving nil to tmux.
func (m Model) source() sessionSource {
	if m.src == nil {
		return tmuxSource{}
	}
	return m.src
}
