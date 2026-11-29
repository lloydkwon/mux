package tmux

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// A Claude conversation is not a tmux session, and this file is what lets mux
// list one anyway.
//
// ClaudeStatuses (claude_status.go) reads the same directory and throws away
// every file with no `tmux` field, because its job is to put a badge on a tmux
// row and a session outside tmux has no row to sit on (AO 가 몰고 있는 대화만은 그 AO
// 세션을 ao attach 로 보는 세션의 배지가 된다 — 이 스캔은 그 매핑을 쓰지 않고, AO 행은
// 여기서 여전히 tmux 밖이다). Measured on this machine:
// twelve live Claude processes, three of them under tmux — so that filter drops
// three quarters of what is running the moment the user works anywhere else.
//
// What follows keeps all of them. The unit is the *conversation*, addressed by
// Claude's session id, and the terminal it is sitting in is a property of the
// row rather than the thing being listed.

// claudeRunTTL bounds one scan, on the same reasoning as claudeStatusTTL: this
// runs on the refresh tick and re-reads every file in the directory.
const claudeRunTTL = 1 * time.Second

// ClaudeRun is one live Claude conversation and where it is running.
type ClaudeRun struct {
	// Session is the row: name, directory, branch, badge, age.
	Session Session
	// SessionID is Claude's own id for the conversation — the argument
	// `claude --resume` takes.
	SessionID string
	// CWD is where the conversation was opened, which is where resuming it has
	// to happen for the transcript to be found again.
	CWD string
	// TmuxRef is Claude's verbatim "<session>:@<win>.%<pane>" when it runs under
	// tmux, empty otherwise. Empty is the interesting case: it means the
	// conversation is somewhere mux cannot attach to — a herdr pane, a bare
	// terminal, an editor — and continuing it here means resuming rather than
	// switching.
	TmuxRef string
	// TmuxSession is TmuxRef resolved to a live tmux session name, empty when
	// there is none. It is checked against the running server rather than taken
	// from the file, because a stale ref outlives the pane it names.
	TmuxSession string
	// Elsewhere reports that the process holding this conversation is alive and
	// is not reachable through tmux. Resuming it makes a second process on one
	// transcript, so it is the row that has to say so.
	Elsewhere bool
	// AOManaged 는 Agent Orchestrator(AO)가 이 대화를 몰고 있다는 뜻이다 — CWD 가
	// AO 데이터 폴더 아래다. AO 대화는 턴 사이에 idle 로 보여도 AO 가 원래
	// 프로세스에 다음 메시지를 계속 보내므로, 입양도 Enter 의 resume 도 같은 id 를
	// 두 프로세스가 잡게 만든다(이슈 #1). 판정은 scanClaudeRuns 가 한다.
	AOManaged bool
	// AOSessionID 는 AO 가 관리하는 대화에서, 그 대화를 몰고 있는 AO 세션의 id 다 — `ao attach` 가 받는 값.
	// Claude 프로세스의 환경(AO_SESSION_ID)에서 AO 대화에 대해서만 읽고(scanClaudeRuns), 모양을 검사한다
	// (validAOSessionID). 읽지 못하면(Linux 가 아님, 프로세스가 사라짐, 이상한 값) 빈 값이고 Enter 는 거절한다.
	AOSessionID string
	// HeldBy 는 tmux 밖의 무엇이 이 대화를 쥐고 몰고 있다는 뜻이고, 그 이름이다("herdr", "another tmux server
	// (/tmp/tmux-1000/default)"). 빈 값이면 아무도 쥐지 않았다. AO 와 같은 이유로 입양도 Enter 의 resume 도 하지
	// 않는다 — herdr-loop 는 idle 인 실행세션에 `herdr agent prompt` 로 다음 지시를 넣고, 다른 tmux 서버의 pane 에서는
	// 사람이 계속 친다. 판정은 scanClaudeRuns 가 한다: externalHolds(herdr 에 묻기)가 먼저, 그다음 그 프로세스의 부모
	// 사슬(claude_holders.go — 다른 tmux 서버나 herdr 안인가).
	HeldBy string
	// HeldUnsure 는 쥔 쪽에 물었지만 답을 읽지 못해, 쥐었다고 «본» 것이라는 뜻이다(ExternalHolds.Unknown).
	HeldUnsure bool
}

// ExternalHolds 는 tmux 밖의 무엇(지금은 herdr)이 쥐고 몰고 있는 Claude 대화다.
//
// tmux 패키지는 그것이 무엇인지 모른다. herdr 를 읽는 것은 herdr/ 패키지뿐이고, 둘을 잇는 것은 cmd/mux 다
// (SetExternalHolds). 설계 이유는 docs/design/claude-mode.md «herdr 가 쥔 대화».
type ExternalHolds struct {
	// By 는 쥔 쪽의 이름이다. 미리보기와 상태 줄에 그대로 보인다.
	By string
	// IDs 는 쥔 대화의 id 다.
	IDs map[string]bool
	// Dirs 는 대화 id 를 알리지 않은 에이전트의 폴더다. 그 폴더의 tmux 밖 대화는 모두 쥔 것으로 본다.
	// 놓치면 같은 id 를 두 프로세스가 잡고, 잘못 막으면 Enter 한 번이 거절될 뿐이다 — 막는 쪽이 싸다.
	Dirs map[string]bool
	// Unknown 은 물었지만 답을 읽지 못했다는 뜻이다. 같은 이유로 tmux 밖 대화를 모두 쥔 것으로 본다.
	Unknown bool
}

// heldBy 는 r 을 이 쪽이 쥐었는지 답한다. tmux 안의 대화는 묻지 않는다 — Enter 가 그 세션으로 갈 뿐 아무것도
// 시작하지 않고, 입양 대상도 아니다.
func (h ExternalHolds) heldBy(r ClaudeRun) (held, unsure bool) {
	if r.TmuxSession != "" || h.By == "" {
		return false, false
	}
	if h.Unknown {
		return true, true
	}
	return h.IDs[r.SessionID] || (r.CWD != "" && h.Dirs[r.CWD]), false
}

// externalHolds 는 스캔마다 한 번 부른다(스캔은 claudeRunTTL 동안 재사용된다). 제로값 — 아무것도 쥐지 않음 —
// 이 «꺼짐» 이라, SetExternalHolds 를 부르지 않는 경로(시험, `mux` 의 다른 명령)는 지금까지와 같다.
var externalHolds = func() ExternalHolds { return ExternalHolds{} }

// SetExternalHolds 는 tmux 밖에서 대화를 쥔 쪽에 물을 함수를 준다. nil 이면 꺼짐으로 돌아간다.
func SetExternalHolds(fn func() ExternalHolds) {
	if fn == nil {
		fn = func() ExternalHolds { return ExternalHolds{} }
	}
	claudeRunCacheMu.Lock()
	externalHolds = fn
	claudeRunCache = cachedClaudeRuns{}
	claudeRunCacheMu.Unlock()
}

// aoDataDirEnv 는 AO 가 데이터 폴더를 기본값(~/.ao/data) 대신 쓰게 하는 환경 변수다.
const aoDataDirEnv = "AO_DATA_DIR"

// aoDataRoots 는 AO 데이터 폴더의 뿌리를 모두 돌려준다.
//
// 기본값(~/.ao/data)과 절대 경로인 AO_DATA_DIR 의 **합집합**이다. AO_DATA_DIR 가
// 기본값을 대체하지 않는 것은 놓치는 쪽이 비싸서다 — 같은 대화 id 를 두 프로세스가
// 잡는다. mux 와 AO 가 같은 환경을 본다는 보장도 없다.
//
// 뿌리마다 심링크를 푼 경로도 넣는다. Claude 가 적는 cwd 는 물리 경로라서, home 이나
// 데이터 폴더가 심링크인 기계에서는 논리 경로만으로 놓친다. 빈 값·상대 경로·"/" 는
// 버린다 — "/" 를 받으면 모든 대화가 막힌다.
func aoDataRoots() []string {
	var candidates []string
	if home, err := homeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".ao", "data"))
	}
	if env := os.Getenv(aoDataDirEnv); env != "" {
		candidates = append(candidates, env)
	}

	var roots []string
	seen := make(map[string]bool)
	add := func(p string) {
		if !filepath.IsAbs(p) {
			return
		}
		p = filepath.Clean(p)
		if p == string(filepath.Separator) || seen[p] {
			return
		}
		seen[p] = true
		roots = append(roots, p)
	}
	for _, c := range candidates {
		if !filepath.IsAbs(c) {
			continue // 상대 경로는 어느 폴더 기준인지 모른다
		}
		add(c)
		// 폴더가 없으면 실패한다 — 그때는 정리한 경로만 쓴다.
		if real, err := filepath.EvalSymlinks(c); err == nil {
			add(real)
		}
	}
	return roots
}

// underAnyRoot 는 cwd 가 roots 중 하나이거나 그 아래인지 본다.
//
// 경계가 있는 비교다: ~/.ao/data-backup 이나 ~/.ao/database 는 ~/.ao/data 에 걸리지
// 않는다. cwd 쪽은 심링크를 풀지 않는다 — 폴더가 이미 없을 수 있고, 대화마다 stat 이
// 든다.
func underAnyRoot(cwd string, roots []string) bool {
	if cwd == "" {
		return false
	}
	cwd = filepath.Clean(cwd)
	for _, root := range roots {
		if cwd == root || strings.HasPrefix(cwd, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

type cachedClaudeRuns struct {
	runs      []ClaudeRun
	expiresAt time.Time
}

var (
	claudeRunCache   cachedClaudeRuns
	claudeRunCacheMu sync.Mutex
)

// ClaudeRuns returns every live Claude conversation, wherever it is running,
// newest activity first.
func ClaudeRuns() []ClaudeRun {
	claudeRunCacheMu.Lock()
	defer claudeRunCacheMu.Unlock()
	if c := claudeRunCache; c.runs != nil && time.Now().Before(c.expiresAt) {
		return c.runs
	}
	runs := scanClaudeRuns()
	claudeRunCache = cachedClaudeRuns{runs: runs, expiresAt: time.Now().Add(claudeRunTTL)}
	return runs
}

// ResetClaudeRunCache drops the scan.
//
// The TTL is a second, and adoption creates sessions inside one: without this
// the TUI's first load would answer from the scan taken *before* the sessions
// existed, see the same conversations as homeless, and be one enter away from
// making a second session for each of them.
func ResetClaudeRunCache() { resetClaudeRunCache() }

// resetClaudeRunCache drops the scan. Tests use it.
func resetClaudeRunCache() {
	claudeRunCacheMu.Lock()
	claudeRunCache = cachedClaudeRuns{}
	claudeRunCacheMu.Unlock()
}

func scanClaudeRuns() []ClaudeRun {
	dir, err := claudeSessionsDir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // no Claude install, or nothing has run yet
	}

	// One list-panes for the whole scan, the same hoist ClaudeStatuses does.
	panes := paneSessions()
	// AO 뿌리도 스캔당 한 번 구한다. 대화마다 더 읽는 파일은 없다.
	aoRoots := aoDataRoots()
	// tmux 밖에서 쥔 쪽(herdr)에도 스캔당 한 번 묻는다.
	holds := externalHolds()
	// 부모 사슬로 가리는 판정기도 스캔당 하나다 — 쓰는 tmux 서버의 pid 를 많아야 한 번 묻는다(claude_holders.go).
	holderOf := outsideHolders()

	// Keyed by session id: one conversation is one row however many processes
	// hold it. Measured, two did — the same id alive in a herdr pane and in a
	// tmux pane at once, because the user had already resumed it by hand.
	best := make(map[string]ClaudeRun)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // raced with the session exiting
		}
		run, ok := parseClaudeRun(data, panes)
		if !ok {
			continue
		}
		run.AOManaged = underAnyRoot(run.CWD, aoRoots)
		if run.AOManaged {
			// AO 대화에 대해서만 환경을 읽는다 — 그 수만큼 작은 파일 하나씩이다. 판정(AOManaged)은 여전히 cwd 다.
			run.AOSessionID = validAOSessionID(aoSessionIDOf(run.Session.AIPID))
		}
		if held, unsure := holds.heldBy(run); held {
			run.HeldBy, run.HeldUnsure = holds.By, unsure
		}
		// 아무도 분명히 답하지 않은 tmux 밖 대화는 그 프로세스의 부모 사슬을 본다 — 다른 tmux 서버나 herdr 안이면
		// 거기서 살아 있는 것이다. AO 대화는 이미 막혀 있어 읽지 않는다. 사슬을 모르면(Linux 가 아님) 빈 값이다.
		if run.TmuxSession == "" && !run.AOManaged && (run.HeldBy == "" || run.HeldUnsure) {
			if by := holderOf(run.Session.AIPID); by != "" {
				run.HeldBy, run.HeldUnsure = by, false
			}
		}
		if prev, dup := best[run.SessionID]; dup {
			keep, drop := prev, run
			if preferRun(run, prev) {
				keep, drop = run, prev
			}
			// 행은 하나지만 쥔 것은 대화다: tmux 밖 사본 가운데 하나라도 다른 곳(herdr, 다른 tmux 서버)이 쥐었으면
			// 남은 행도 쥔 것이다 — 맨 터미널 쪽 행을 입양하면 셋째 프로세스가 된다. 쓰는 서버 안의 행은 그대로다.
			if keep.TmuxSession == "" && keep.HeldBy == "" && drop.HeldBy != "" {
				keep.HeldBy, keep.HeldUnsure = drop.HeldBy, drop.HeldUnsure
			}
			best[run.SessionID] = keep
			continue
		}
		best[run.SessionID] = run
	}

	runs := make([]ClaudeRun, 0, len(best))
	for _, r := range best {
		runs = append(runs, r)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i].Session, runs[j].Session
		if !a.AISince.Equal(b.AISince) {
			return a.AISince.After(b.AISince)
		}
		return a.Name < b.Name
	})
	return runs
}

// preferRun picks between two processes holding the same conversation.
//
// The one reachable through tmux wins, because that is the one the user can be
// put in front of without starting anything. Otherwise the most recently active
// wins — with two copies open, the one being typed into is the live one.
func preferRun(a, b ClaudeRun) bool {
	if (a.TmuxSession != "") != (b.TmuxSession != "") {
		return a.TmuxSession != ""
	}
	return a.Session.AISince.After(b.Session.AISince)
}

func parseClaudeRun(data []byte, panes map[string]paneInfo) (ClaudeRun, bool) {
	var sf claudeSessionFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return ClaudeRun{}, false // torn write — skip the file, not the scan
	}
	if sf.SessionID == "" {
		return ClaudeRun{}, false
	}
	if !isAlive(sf.PID, sf.ProcStart) {
		return ClaudeRun{}, false // stale file from a crashed session
	}

	// Unlike parseClaudeStatus, a state we do not model is not a reason to drop
	// the row. There it would mean a badge with nothing to say; here it would
	// mean losing a running conversation from the only list that shows it.
	state := mapClaudeState(sf.Status)
	if state == AIStateShell {
		state = demoteServerShell(sf.PID)
	}

	run := ClaudeRun{
		SessionID: sf.SessionID,
		CWD:       sf.CWD,
		TmuxRef:   sf.Tmux,
	}
	if sf.Tmux != "" {
		run.TmuxSession = claudeSessionName(sf.Tmux, panes, sf.PID)
	}
	// A live process mux cannot reach through tmux is the case the row has to
	// warn about, because continuing it means starting a second one.
	run.Elsewhere = run.TmuxSession == ""

	s := Session{
		Name: sf.SessionID, // replaced by uniqueRunNames
		// Attached here means "reachable in tmux", which is what the list's
		// accent colour on a name has always meant — the row you can be put in
		// front of without starting anything. It is the cheapest place to say
		// which rows enter will *go* to and which it will resume, and it costs
		// no column.
		Attached:      run.TmuxSession != "",
		Directory:     sf.CWD,
		ProjectDir:    sf.CWD,
		ActiveCommand: "claude",
		AIState:       state,
		AITool:        "claude",
		// The panel drops a name the user set (claudeTaskName) because a fixed
		// label repeated on every logged transition says nothing. Here the name
		// *is* the row's identity — it is how the user knows which conversation
		// this is — so it is taken whoever chose it. Measured: nine of twelve
		// live sessions carried a user-set name.
		AITask:      sf.Name,
		AIPID:       sf.PID,
		AISessionID: sf.SessionID,
	}
	if state == AIStateApproval {
		s.AIWaitingFor = sf.WaitingFor
	}
	if sf.StatusUpdatedAt > 0 {
		s.AISince = time.UnixMilli(sf.StatusUpdatedAt)
	}
	// parseClaudeStatus 와 같은 규칙이다. 이 목록도 UI 의 recent 정렬을 거친다.
	if sf.Status == "idle" {
		s.AILastActive = claudeLastActive(sf.SessionID, sf.CWD, s.AISince)
	}
	if sf.StartedAt > 0 {
		s.Created = time.UnixMilli(sf.StartedAt)
	}
	if sf.CWD != "" {
		g := LookupGitInfo(sf.CWD)
		s.GitBranch = g.Branch
		s.IsWorktree = g.IsWorktree
	}
	run.Session = s
	return run, true
}

// uniqueRunNames settles what each row is called.
//
// Claude's own name for the conversation is what the user recognises, but it is
// not unique — two sessions named "mbl-plan" is the ordinary case for a
// plan/exec pair reused across projects. Session.Name is the key expansion
// state, the order map and the cursor all use, so a collision would make two
// rows behave as one. The short session id is appended only to the ones that
// actually collide, so the common row keeps the plain name.
func uniqueRunNames(runs []ClaudeRun) []ClaudeRun {
	count := make(map[string]int, len(runs))
	for _, r := range runs {
		count[runLabel(r)]++
	}
	taken := make(map[string]bool, len(runs))
	out := make([]ClaudeRun, 0, len(runs))
	for _, r := range runs {
		name := runLabel(r)
		if count[name] > 1 || taken[name] {
			name += " " + shortID(r.SessionID)
		}
		for taken[name] {
			name += "'"
		}
		taken[name] = true
		r.Session.Name = name
		out = append(out, r)
	}
	return out
}

func runLabel(r ClaudeRun) string {
	if r.Session.AITask != "" {
		return r.Session.AITask
	}
	if base := filepath.Base(r.CWD); base != "" && base != "." && base != string(filepath.Separator) {
		return base
	}
	return shortID(r.SessionID)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ClaudeSessions returns the live Claude conversations as rows, named.
func ClaudeSessions() []ClaudeRun {
	return uniqueRunNames(ClaudeRuns())
}

// ClaudeResumeArgs builds the command that continues a conversation in a new
// terminal.
//
// **A plain --resume keeps the conversation's id, and that is load-bearing.**
// The new process writes its own state file under the same sessionId, so the
// next scan folds the two into one row and preferRun picks the tmux one — which
// is what stops mux offering to bring the same conversation over again, every
// time it starts, for ever. Nothing has to be remembered on disk for that to
// hold; it falls out of the id.
//
// --fork-session is the exception, for a conversation something is actively
// working in. There the two copies would genuinely append to one transcript, so
// the new one takes its own id and every message that came before. It costs the
// self-limiting property above, which is exactly why it is not the default:
// a forked child is a *different* conversation, and nothing links it back to
// the one it came from (measured — the state file records no fork parent).
func ClaudeResumeArgs(sessionID string, fork bool) []string {
	args := []string{"--resume", sessionID}
	if fork {
		args = append(args, "--fork-session")
	}
	return args
}

// ClaudeBusyElsewhere reports that something outside tmux is *working* in this
// conversation right now — the one case where continuing it here has to fork.
//
// Being merely alive is not enough. Measured on this machine: two conversations
// were held by a herdr pane and a tmux pane at once for hours, and their
// transcripts came back with zero parse errors, because the abandoned copy sat
// idle and wrote nothing.
func ClaudeBusyElsewhere(r ClaudeRun) bool {
	return r.Elsewhere && r.Session.AIState == AIStateWorking
}

// SafeSessionName turns a conversation's label into something tmux will accept
// as a session name.
//
// tmux gives "." and ":" meaning inside a target, so a name carrying either
// cannot be addressed once created — which would strand the session mux just
// made. Everything else, Korean included, tmux takes verbatim.
//
// It lives here rather than beside the TUI because both paths that create a
// session from a conversation need it — enter, and the adoption that runs at
// startup — and a name that differed between them would be a difference nobody
// asked for.
func SafeSessionName(label string) string {
	rep := strings.NewReplacer(".", "-", ":", "-")
	name := strings.TrimSpace(rep.Replace(label))
	name = strings.Join(strings.Fields(name), "-")
	if len(name) > 40 {
		name = strings.TrimRight(name[:40], "-")
	}
	return name
}

// claudePaneTarget renders a run's tmux location as a capture-pane target, or
// "" when it is not in tmux.
func claudePaneTarget(r ClaudeRun) string {
	if r.TmuxSession == "" || r.TmuxRef == "" {
		return ""
	}
	_, rest, found := strings.Cut(r.TmuxRef, ":")
	if !found {
		return r.TmuxSession
	}
	return r.TmuxSession + ":" + rest
}

// ClaudePaneTarget is claudePaneTarget for callers outside the package.
func ClaudePaneTarget(r ClaudeRun) string { return claudePaneTarget(r) }

// AdoptedRun is one conversation adoption attempted at startup.
type AdoptedRun struct {
	Run ClaudeRun
	// SessionName is the tmux session actually created, which may carry a
	// suffix the asked-for name did not. Empty when Err is set.
	SessionName string
	Err         error
}

// AdoptableRuns picks the conversations that should be given a tmux session.
//
// Three rules, and all of them are safety rather than taste.
//
// **Already in tmux → nothing to do.** That is also what makes adoption
// self-limiting: a conversation resumed under its own id shows up here with a
// tmux session on the next scan and is never a candidate again.
//
// **Only a finished turn.** AIStateReady is Claude's "idle" — the turn ended
// and it is waiting for input. Working is a turn in progress somewhere else and
// taking it over mid-sentence is not ours to do; Approval means that process
// asked the user something and is holding the answer; Shell means a background
// command it started is still alive. The whole reason a plain --resume is safe
// is that the copy left behind writes nothing, and only a finished turn
// guarantees that — so this is the premise the rest of the design rests on, not
// a preference.
//
// **AO 가 관리하는 대화는 빼낸다.** 위 전제가 깨지는 곳이다: AO 대화는 턴 사이에
// idle 로 보이지만 AO 가 원래 프로세스에 다음 메시지를 계속 보내므로, 남겨진 쪽이
// 아무것도 쓰지 않는다는 보장이 없다. 이슈 #1 에서 본 것(2026-11-23): 워커와
// 오케스트레이터 대화가 둘 다 tmux 밖·idle 이라 이 조건에 맞았다.
//
// **herdr 가 쥔 대화도 빼낸다**(HeldBy). 같은 꼴이다 — herdr-loop 는 idle 인 실행세션에
// `herdr agent prompt` 로 다음 지시를 넣고, 사람도 그 herdr pane 에 계속 친다. 다른 tmux 서버 안에서 사는
// 대화(부모 사슬로 가린다)도 HeldBy 다 — 2026-11-29 에 그런 대화 셋을 입양해 한 대화를 두 프로세스가 쥐었다.
func AdoptableRuns(runs []ClaudeRun) []ClaudeRun {
	var out []ClaudeRun
	for _, r := range runs {
		if r.TmuxSession != "" {
			continue
		}
		if r.AOManaged || r.HeldBy != "" {
			continue
		}
		if r.Session.AIState != AIStateReady {
			continue
		}
		if r.CWD == "" || r.SessionID == "" || SafeSessionName(r.Session.Name) == "" {
			continue // nothing to address it by
		}
		out = append(out, r)
	}
	return out
}

// waitForNextSecond blocks until the wall clock reads a different second.
//
// It is a var so tests do not spend real seconds; nothing else replaces it.
var waitForNextSecond = func() {
	start := time.Now().Unix()
	for time.Now().Unix() == start {
		time.Sleep(20 * time.Millisecond)
	}
}

// AdoptClaudeSessions gives a tmux session to every conversation that has none,
// and reports what it made. progress may be nil.
//
// **Sequential, and spaced a second apart.** Both are forced.
//
// Sequential because freeSessionName re-reads list-sessions on every call and
// holds no reservation: two creations racing would read the same snapshot,
// choose the same name, and the second would come back "duplicate session".
//
// A second apart because of what runs *after* a session is created. tmux fires
// `session-created`, and on this machine that hook saves a tmux-resurrect
// snapshot whose filename has one-second resolution and whose write is not
// atomic — a truncate followed by two appends. Several saves landing in one
// second interleave into a single file, which the user's own tmux.conf records
// having measured: half the pane lines doubled, and restoring from it doubles
// the panes. Waiting out the second gives each save its own filename, and needs
// mux to know nothing about the plugin.
//
// The cost is one second per conversation, once — the next run adopts nothing.
//
// A failure does not stop the batch. Six conversations are being moved and one
// bad name is no reason to abandon the other five; the caller reports them.
func AdoptClaudeSessions(progress func(done, total int, name string)) []AdoptedRun {
	todo := AdoptableRuns(ClaudeSessions())
	if len(todo) == 0 {
		return nil
	}

	adopted := make([]AdoptedRun, 0, len(todo))
	for i, r := range todo {
		if i > 0 {
			waitForNextSecond()
		}
		// Never forked: AdoptableRuns admits only finished turns, so the copy
		// left behind writes nothing and the shared id is what makes this
		// conversation stop being a candidate.
		name, err := CreateSessionWithCommand(
			SafeSessionName(r.Session.Name), r.CWD,
			append([]string{"claude"}, ClaudeResumeArgs(r.SessionID, false)...))
		adopted = append(adopted, AdoptedRun{Run: r, SessionName: name, Err: err})
		if progress != nil {
			progress(i+1, len(todo), name)
		}
	}

	// The sessions were made inside the scan's one-second TTL, so without this
	// the next read would still describe them as homeless.
	ResetClaudeRunCache()
	return adopted
}
