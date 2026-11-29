package tmux

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// claudeStatusTTL bounds how stale a displayed state may be. Elapsed time is
// recomputed from ClaudeStatus.Since at render time, so this caps only how
// long a *transition* takes to appear, not the smoothness of the clock.
const claudeStatusTTL = 1 * time.Second

// ClaudeStatus is the live state of one Claude Code session bound to a tmux
// session. Claude is the one AI CLI that publishes its own state, so this file
// is the only producer of a non-zero AIState.
type ClaudeStatus struct {
	State      AIState
	RawStatus  string // verbatim "status", for diagnostics
	WaitingFor string // verbatim "waitingFor"; set only for AIStateApproval
	// Name is the tool's own name for the work in hand — but only when the tool
	// chose it. It is what turns "작업 중" into a sentence about something.
	//
	// A name the user set by hand is dropped, because it does not move: measured,
	// two hand-renamed sessions carried the same label for a day while Claude
	// renamed one of its own three times in an afternoon (formerNames records
	// them). Repeating a fixed label on every transition is what this field
	// exists to stop.
	//
	// A missing nameSource — older Claude builds, 12 of 67 files here — counts as
	// the tool's. That is what mux did before it read the field, and there is no
	// evidence either way to act on.
	Name string
	// UserName 은 사람이 정한 대화 이름이다. 작업 세션(t-<id>)의 패널 제목에만 쓴다(taskPanelTitle) — 그 밖에서는
	// Name 이 사람 이름을 버리는 이유가 그대로다.
	UserName string
	Since    time.Time // when the current state began; zero when unknown
	// LastActive 는 idle 세션이 실제로 마지막 일을 한 시각이다(대화 기록, claude_activity.go). Since 보다
	// 늦지 않고, idle 이 아니거나 기록을 못 읽으면 0 이다. 화면의 경과 시간과 recent 정렬은 이것을,
	// 이벤트 기록은 Since 를 쓴다.
	LastActive time.Time
	SessionID  string
	CWD        string // 대화 기록을 찾는 열쇠. processCwd 와 달리 Claude 가 시작한 폴더다
	PID        int
	// AOSessionID 는 이 상태를 tmux 세션에 건 열쇠가 Claude 의 tmux 칸이 아니라 ao attach 표식이라는 뜻이고, 그 AO
	// 세션의 id 다(ao_attach.go 의 addAOViewerStatuses). 보통 Claude 는 빈 값이다.
	AOSessionID string
}

// Elapsed reports how long the session has been in its current state. It
// returns zero when the start time is unknown, and clamps negative values so
// clock skew can never render as a time in the future.
func (s ClaudeStatus) Elapsed(now time.Time) time.Duration {
	if s.Since.IsZero() {
		return 0
	}
	if d := now.Sub(s.Since); d > 0 {
		return d
	}
	return 0
}

type cachedClaudeStatuses struct {
	byTmuxSession map[string]ClaudeStatus
	expiresAt     time.Time
}

var (
	claudeStatusCache   cachedClaudeStatuses
	claudeStatusCacheMu sync.Mutex
)

// ClaudeStatuses returns the live state of every Claude Code session, keyed by
// the tmux session name it runs in. Sessions not running under tmux, and
// sessions whose process is gone, are omitted — 예외는 AO 가 tmux 밖에서 몰고 있는
// Claude 다. 그 AO 세션을 ao attach 로 보는 세션이 있으면 그 이름으로 싣는다
// (addAOViewerStatuses, ClaudeStatus.AOSessionID). The returned map is shared and
// must not be mutated. It is never nil.
func ClaudeStatuses() map[string]ClaudeStatus {
	claudeStatusCacheMu.Lock()
	if c := claudeStatusCache; c.byTmuxSession != nil && time.Now().Before(c.expiresAt) {
		claudeStatusCacheMu.Unlock()
		return c.byTmuxSession
	}
	claudeStatusCacheMu.Unlock()

	statuses := scanClaudeStatuses()

	claudeStatusCacheMu.Lock()
	claudeStatusCache = cachedClaudeStatuses{
		byTmuxSession: statuses,
		expiresAt:     time.Now().Add(claudeStatusTTL),
	}
	claudeStatusCacheMu.Unlock()

	return statuses
}

// scanClaudeStatuses reads every session file once and indexes the live ones
// by tmux session name.
func scanClaudeStatuses() map[string]ClaudeStatus {
	result := make(map[string]ClaudeStatus)

	dir, err := claudeSessionsDir()
	if err != nil {
		return result
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return result // no Claude install, or no sessions yet — feature stays off
	}

	// One list-panes for the whole scan, hoisted here for the same reason
	// ListSessions hoists this function: it is per-refresh work, and the 1s TTL
	// above is what bounds it.
	panes := paneSessions()

	// tmux 칸이 없는 파일은 여기서는 걸 세션이 없다. 그중 AO 가 몰고 있는 Claude 만 그 AO 세션을 ao attach 로 보는
	// 세션에 건다(addAOViewerStatuses) — 그 일은 이 목록이 빈 스캔에는 아무것도 하지 않는다.
	var outside []claudeSessionFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // raced with the session exiting
		}
		var sf claudeSessionFile
		if err := json.Unmarshal(data, &sf); err != nil {
			continue // torn write — skip this file, not the scan
		}
		if sf.Tmux == "" {
			outside = append(outside, sf)
			continue
		}
		status, ok := parseClaudeStatus(sf)
		if !ok {
			continue
		}
		session := claudeSessionName(sf.Tmux, panes, status.PID)
		if session == "" {
			continue
		}
		if prev, dup := result[session]; dup && !moreUrgent(status, prev) {
			continue
		}
		result[session] = status
	}
	addAOViewerStatuses(result, outside)

	return result
}

// parseClaudeStatus turns one decoded session file into the state we display.
// Resolving Claude's tmux reference to a session name is the caller's job — it
// needs the live pane list, which is one call for the whole scan rather than one
// per file. ok is false for anything we cannot or should not display: a session
// outside tmux, a dead process, or a status we don't model.
func parseClaudeStatus(sf claudeSessionFile) (ClaudeStatus, bool) {
	if tmuxSessionName(sf.Tmux) == "" {
		return ClaudeStatus{}, false
	}
	return liveClaudeStatus(sf)
}

// liveClaudeStatus 는 parseClaudeStatus 에서 tmux 칸 검사만 뺀 것이다. tmux 밖 Claude 를 ao attach 세션에 걸 때
// (addAOViewerStatuses)도 같은 규칙 — 살아 있는지, 모르는 상태, shell 강등, idle 의 마지막 작업 시각 — 을 쓴다.
func liveClaudeStatus(sf claudeSessionFile) (status ClaudeStatus, ok bool) {
	if !isAlive(sf.PID, sf.ProcStart) {
		return ClaudeStatus{}, false // stale file from a crashed session
	}

	state := mapClaudeState(sf.Status)
	if state == AIStateNone {
		return ClaudeStatus{}, false
	}
	if state == AIStateShell {
		state = demoteServerShell(sf.PID)
	}

	status = ClaudeStatus{
		State:     state,
		RawStatus: sf.Status,
		SessionID: sf.SessionID,
		CWD:       sf.CWD,
		PID:       sf.PID,
		Name:      claudeTaskName(sf),
	}
	if sf.NameSource == "user" {
		status.UserName = strings.TrimSpace(sf.Name)
	}
	if state == AIStateApproval {
		status.WaitingFor = sf.WaitingFor
	}
	if sf.StatusUpdatedAt > 0 {
		status.Since = time.UnixMilli(sf.StatusUpdatedAt)
	}
	// shell 에서 강등된 Ready 는 뺀다 — 그 statusUpdatedAt 은 shell 이 시작된 때라 기록과 견줄 것이 다르다.
	if sf.Status == "idle" {
		status.LastActive = claudeLastActive(sf.SessionID, sf.CWD, status.Since)
	}
	return status, true
}

// claudeTaskName is the session name when Claude chose it, and empty when the
// user did. See ClaudeStatus.Name for why the distinction matters.
func claudeTaskName(sf claudeSessionFile) string {
	if sf.NameSource == "user" {
		return ""
	}
	return strings.TrimSpace(sf.Name)
}

// mapClaudeState reduces Claude's status enum to the AIState we display.
//
// "waiting" always means Claude is blocked on the user — it is set only while
// some prompt or dialog is open, whatever the reason. A finished turn sitting
// at the prompt reports "idle" instead.
func mapClaudeState(status string) AIState {
	switch status {
	case "busy":
		return AIStateWorking
	case "waiting":
		return AIStateApproval
	case "idle":
		return AIStateReady
	case "shell":
		return AIStateShell
	default:
		// Anything a future version adds.
		return AIStateNone
	}
}

// serverCmdPattern matches commands whose whole job is to keep running — dev
// servers and watchers. Mirrors my-mux's SERVER_CMD list.
//
// ponytail: a plain pattern list; add new launchers here when they turn up.
var serverCmdPattern = regexp.MustCompile(
	`(yarn|npm|pnpm|bun)(\s+run)?\s+(dev|start|serve|watch)|bootRun|vite|next dev|nuxt dev|nodemon|runserver|uvicorn`)

// shellJobs is the /proc lookup, replaceable in tests.
var shellJobs = shellJobCmdlines

// demoteServerShell decides what to display for a session Claude reports as
// "shell".
//
// Claude sets "shell" whenever a background shell is alive, and in its own
// precedence that outranks both "idle" and "busy". So a session that left a dev
// server running never reaches "idle" — its turns end invisibly, and a panel
// watching for the turn to finish waits forever. Observed directly: a session
// actively generating output reported "shell" for 13 minutes because one
// background server was up.
//
// When every shell job it owns is a long-running server, the turn really is
// over and the session is waiting on the user. Anything else — a build, a
// download, a test run — means it is still busy, so the shell state stands.
//
// Nothing to inspect (no /proc, no identifiable jobs) also leaves it alone:
// absence of evidence is not evidence the turn ended.
func demoteServerShell(pid int) AIState {
	jobs := shellJobs(pid)
	if len(jobs) == 0 {
		return AIStateShell
	}
	for _, cmd := range jobs {
		if !serverCmdPattern.MatchString(cmd) {
			return AIStateShell
		}
	}
	return AIStateReady
}

// claudeSessionName resolves which tmux session a status file belongs to.
//
// Claude writes its reference once, when it starts, and the session half of it
// is a *name*. Rename the session — or let tmux-resurrect restore it under a
// different one — and the name goes stale while the pane id stays exactly as
// valid as it was. Matching on the stale name does not fail loudly: the badge
// simply stops updating. Measured on a live session Claude was reporting as
// busy, with the file rewritten seconds earlier, mux displayed a finished turn
// for over half an hour because the session had been renamed `mux` → `my-mux`.
//
// So the pane id wins, and the recorded name is the fallback for the case the
// pane list could not be read at all — «that case only».
//
// A pane the list does not contain is a pane that is gone, and the file naming
// it is a ghost: Claude leaves the file behind, and the process can outlive its
// pane (a window closed while the process kept running). Letting that file fall
// back to the session *name* lets a ghost claim a session that is very much
// alive. Measured: `my-mux` carried two files — this session at `@0.%0`, and a
// two-day-old `idle` one at `@27.%83`, a window that no longer existed. Whenever
// the live session was running a background shell its state ranked `shell`(1),
// below the ghost's `idle`(2), so moreUrgent handed the row to the ghost and the
// panel showed `✅ my-mux 1d` for a session that had just done something.
//
// nil means the pane list could not be read at all — there the recorded name is
// all there is, and it is better than nothing. An empty-but-non-nil map means
// tmux answered and knows of no panes, which is the ghost case again.
//
// A matching pane id is not enough on its own. Ids restart at %0 when a tmux
// server does, so a file from a previous server can name a pane that now belongs
// to somebody else — measured, `dimont-onboarding:@0.%0` written three days
// earlier matched the current server's %0, which was `my-mux`, and the panel
// showed a dead session's finished turn on a live one. So the process has to
// live in that pane too. Where that cannot be determined (no /proc) the pane
// match stands, which is what mux did before this check existed.
func claudeSessionName(ref string, panes map[string]paneInfo, pid int) string {
	if p, ok := panes[tmuxPaneID(ref)]; ok {
		if under, known := pidInPane(pid, p.pid); known && !under {
			return ""
		}
		return p.session
	}
	if panes == nil {
		return tmuxSessionName(ref)
	}
	return ""
}

// pidInPane is a seam: the scan is otherwise pure given its inputs, and tests
// cannot conjure a real process tree. The same shape as isAlive.
var pidInPane = pidUnder

// paneSessions maps every live pane id to the session holding it. Returns nil
// when tmux cannot be asked, which callers read as "no pane is known" and fall
// back to the name Claude recorded.
// paneInfo is what a live pane says about itself: which session it is in, and
// what process sits at the top of it. The pid is what tells a matching pane id
// apart from a *reused* one — see pidUnder.
type paneInfo struct {
	session string
	pid     int
}

func paneSessions() map[string]paneInfo {
	out, err := runner.Output("tmux", "list-panes", "-a", "-F", "#{pane_id} #{pane_pid} #{session_name}")
	if err != nil {
		return nil
	}

	result := make(map[string]paneInfo)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		// Pane id first, then pid, because a session name may contain spaces and
		// neither of the first two ever does — so the name takes the remainder.
		id, rest, found := strings.Cut(line, " ")
		if !found || id == "" {
			continue
		}
		pidStr, name, found := strings.Cut(rest, " ")
		if !found || name == "" {
			continue
		}
		pid, _ := strconv.Atoi(pidStr)
		result[id] = paneInfo{session: name, pid: pid}
	}
	return result
}

// tmuxPaneID extracts the pane id from Claude's tmux reference, formatted
// "<session>:@<window_id>.%<pane_id>". A session name can hold neither ':' nor
// '.', so the first '.' is an unambiguous boundary. Returns "" when the
// reference is absent or malformed.
func tmuxPaneID(ref string) string {
	_, pane, found := strings.Cut(ref, ".")
	if !found || !strings.HasPrefix(pane, "%") {
		return ""
	}
	return pane
}

// tmuxSessionName extracts the session name from Claude's tmux reference,
// formatted "<session>:@<window_id>.%<pane_id>". tmux forbids ':' and '.' in
// session names, so the first ':' is an unambiguous boundary. Returns "" when
// the reference is absent or malformed.
func tmuxSessionName(ref string) string {
	name, _, found := strings.Cut(ref, ":")
	if !found {
		return ""
	}
	return name
}

// moreUrgent reports whether a should displace b when two Claude sessions share
// one tmux session (for example, one per window). Ordering is deterministic so
// the result does not depend on directory iteration order.
func moreUrgent(a, b ClaudeStatus) bool {
	ra, rb := urgencyRank(a.State), urgencyRank(b.State)
	if ra != rb {
		return ra > rb
	}
	if !a.Since.Equal(b.Since) {
		return a.Since.After(b.Since)
	}
	return a.PID > b.PID
}

func urgencyRank(s AIState) int {
	switch s {
	case AIStateApproval:
		return 4
	case AIStateWorking:
		return 3
	case AIStateReady:
		return 2
	case AIStateShell:
		return 1
	default:
		return 0
	}
}
