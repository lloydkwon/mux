// Package tmux provides functions for managing tmux sessions,
// capturing pane output, and detecting running processes.
package tmux

import "time"

// Session represents a tmux session with its metadata and state.
type Session struct {
	Name        string
	WindowCount int      // total window count reported by list-sessions
	Windows     []Window // nil until enumerated via ListWindows
	Created     time.Time
	Activity    time.Time
	Attached    bool
	// AttachedClients is how many clients are in the session — the number
	// Attached is derived from. The panel needs the count, not the level: a
	// second client arriving in an already-attached session is an arrival too,
	// and a bool cannot show it.
	AttachedClients int
	Directory       string
	ActiveCommand   string
	PanePID         int
	GitBranch       string // current git branch, empty if not a git repo
	IsWorktree      bool   // true if Directory is a linked git worktree

	// ProjectDir is the session's @project_dir tmux option — the directory the
	// session was opened for, set by the tmux-project VS Code profile. Empty
	// for sessions nobody tagged. Unlike Directory (which follows the active
	// pane, and is overwritten by the AI's own cwd) it never moves, which is
	// what makes it usable as project identity.
	ProjectDir string

	// Note is the one-line note the user attached to this session, from the
	// @mux_note tmux option. Everything else on this struct is something mux
	// worked out; this is the only field a person wrote. Empty is the normal
	// case and never an error — most sessions do not need one.
	Note string

	// Live AI CLI state. Two providers reach this: the tool's own state file
	// (today only Claude, via ~/.claude/sessions) and screen detection
	// (tmux/detect, twenty agents). The state file wins where both answer,
	// because a tool reporting on itself beats reading its screen.
	AIState AIState // AIStateNone when no live AI state
	// AITool names the tool the state belongs to, as an aiToolMap key. Empty
	// when no provider answered, in which case the tool is inferred from
	// ActiveCommand instead.
	AITool       string
	AIWaitingFor string // why the tool is blocked; only for AIStateApproval
	// AITask is the tool's own name for the work in hand, when it publishes one
	// (today only Claude, via the "name" field of its state file). Empty
	// otherwise — a session with no task name is not an error, it is a session
	// whose tool does not say.
	AITask  string
	AISince time.Time // when the current state began; zero if unknown
	// AILastActive 는 idle 인 Claude 가 실제로 마지막 일을 한 시각이다(ClaudeStatus.LastActive). 0 이면
	// 모른다. 화면의 경과 시간과 recent 정렬은 이것을 먼저 쓰고, 이벤트 기록은 AISince 를 쓴다.
	AILastActive time.Time
	// AIWork 는 그 도구가 지금 하는 일의 한 줄이다. AITask 가 상태 파일의 대화 이름이라면 이것은 대화 기록의
	// 마지막 요약이나 프롬프트를 다듬은 제목이고, 제목이 없으면 그 글 그대로다. ListSessions 는 채우지 않는다 —
	// 패널만 WithClaudeWork 로 읽어 쓴다.
	AIWork string
	// AIWorkUntitled 는 AIWork 가 아직 제목을 지어 보지 않은 원문이라는 뜻이다(TitleNextClaudeWork 의 대상).
	AIWorkUntitled bool
	AIPID          int // pid of the process publishing the state; 0 if none
	// AISessionID is the tool's own identifier for the conversation — Claude's
	// session UUID. Empty on the tmux path, where the badge never needed it.
	//
	// It is what makes a session addressable outside the terminal it happens to
	// be sitting in: with it and Directory, LoadTokenUsage finds the transcript
	// without the pgrep chain, and `claude --resume` can pick the conversation
	// up somewhere else.
	AISessionID string
	// AOSessionID 는 이 세션이 `ao attach` 로 보는 AO 세션의 id 다(ClaudeStatus.AOSessionID). 그때 위의 AI 상태는 이
	// 세션의 pane 이 아니라 그 AO 세션의 Claude(AO 의 pty-host, tmux 밖) 것이다 — pane 에서 도는 것은 ao 다. 빈 값이면
	// 보통 세션이다. 보관(p)과 토큰 읽기만 이것을 본다. 남의 pane 에 글을 치는 길은 Session 이 아니라 Agents() 를 쓴다.
	AOSessionID string

	// WindowIndex and PaneIndex locate a pane inside the session. They are
	// strings because nothing does arithmetic on them and tmux may render either
	// as empty when it has nothing to report.
	WindowIndex string
	PaneIndex   string
}

// Window represents a single tmux window inside a session.
type Window struct {
	Index  int
	Name   string
	Active bool
	Panes  []Pane // nil until enumerated via ListPanes

	// Live AI state for the tool running in this window, mirroring the same
	// four fields on Session. Every one is the zero value on the tmux path —
	// ListWindows does not fill them, and formatWindowRow draws exactly what it
	// always drew when they are all zero.
	//
	// They exist because a provider that reports per-pane state has nowhere
	// else to put it: Session carries one state for the whole session, which is
	// the right answer for a row that stands for a session and the wrong one
	// for a row that stands for a single agent. Claude's state file already
	// carries "<session>:@<win>.%<pane>", so the tmux path could fill these
	// later; it does not today.
	AIState AIState
	AITool  string
	AITask  string
	AISince time.Time
}

// Pane represents a single tmux pane inside a window.
type Pane struct {
	Index   int
	Command string
	Active  bool
	Width   int
	Height  int
}
