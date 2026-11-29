// Package ui implements the Bubble Tea TUI for browsing and managing tmux sessions.
package ui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/lloydkwon/mux/tmux"
)

const (
	// Layout
	listWidthPercent = 2 // numerator of 5 (40%)
	listWidthDenom   = 5 // denominator
	minPanelHeight   = 5

	// Timing
	refreshInterval = 500 * time.Millisecond

	// doubleClickWindow is how long a second press on the same row still counts
	// as one gesture. A single press only moves the cursor, so this is the gap in
	// which the user can commit without reaching for the keyboard.
	doubleClickWindow = 400 * time.Millisecond

	// Display limits
	maxSessionNameDisplay = 18
	maxPathDisplay        = 35
	filterCharLimit       = 50
	filterInputWidth      = 30
)

type mode int

const (
	modeList mode = iota
	modeCreate
	modeRename
	modeFilter
	modeConfirmKill
	modeOrder
	modeNote
	modeHelp
	modeSetupOffer
	modeConfirmPark
	modeParked
	modeWorktree
)

// clickMark remembers the last left press, so the next one can be told apart
// from a double click.
type clickMark struct {
	item int
	at   time.Time
}

// Model is the top-level Bubble Tea model for the session manager TUI.
type Model struct {
	sessions       []tmux.Session
	filtered       []tmux.Session
	items          []listItem // flattened tree of (sessions, windows, panes)
	tree           treeState
	cursor         int
	mode           mode
	width          int
	height         int
	err            error
	createModel    createModel
	renameModel    renameModel
	filterMod      filterModel
	confirmKillMod confirmKillModel
	orderModel     orderModel
	noteModel      noteModel
	filterText     string
	// projectDir는 시작할 때 한 번 읽는 @project_dir. filterText의 초기값이자,
	// "이건 사용자가 친 필터가 아니다"를 구분하는 표식 — 액션 행을 계속 보여주는
	// 판단에 쓴다.
	projectDir   string
	prefs        preferences
	attachTarget previewKey // set when we want to attach after quitting (zero value = no attach)
	// resumeTarget is the other way a row can be committed: nothing in tmux
	// holds it, so cmd/mux has to make somewhere for it to go before attaching.
	// nil is the ordinary case.
	resumeTarget *resumeRequest
	// aoAttachTarget 은 AO 가 관리하는 대화를 고른 셋째 길이다: 대화를 여기서 열지 않고, 그 대화를 몰고 있는 AO
	// 세션의 화면에 `ao attach` 로 붙는 세션을 cmd/mux 가 찾거나 만든다. nil 이 보통이다.
	aoAttachTarget  *aoAttachRequest
	detachRequested bool             // set when New shell is selected from inside tmux
	landed          bool             // the first session list has arrived and the cursor was placed
	lastClick       clickMark        // for telling a double click from two clicks
	focusSession    string           // session name to focus cursor on after next load
	previewContent  string           // cached capture-pane output
	previewKey      previewKey       // (session, window, pane) the cache belongs to
	tokenUsage      *tmux.TokenUsage // cached token usage for current AI session
	tokenSession    string           // session name the token cache belongs to
	// src is where the list comes from; nil means tmux. See ui/source.go —
	// the zero value being the old behaviour is what lets every existing test
	// build a Model{...} without naming a source.
	src sessionSource
	// readOnly blocks everything that would change what it is looking at.
	// A source that only reads (herdr) has no answer for attach, create, kill,
	// rename or a note, and a key that silently does nothing reads as a broken
	// program — so extraBar says so, permanently, while this is set.
	readOnly bool
	// selectMode suspends mouse reporting *and* the refresh tick so the
	// terminal can select and copy what is on screen. Both halves are needed:
	// with the tick still running the redraw two ticks later wipes the
	// selection the user is halfway through making.
	selectMode bool

	// parked 는 보관함이다(ui/park.go). NewModel 에서 한 번 읽고, 보관·지우기·팝업 열기 때만 다시
	// 읽는다 — 틱마다 읽지 않는다. 비어 있으면 Parked 행도 없다.
	parked         []tmux.ParkedSession
	confirmParkMod confirmParkModel
	parkedMod      parkedModel
	// unparkTarget 은 TUI 가 끝난 뒤 되살릴 보관 항목이다. resumeTarget 과 같은 이유로 실행은 cmd/mux 가 한다.
	unparkTarget *tmux.ParkedSession
	// parking 은 보관이 진행 중인 세션이다. 끝나기 전 p 를 다시 받지 않는다.
	parking string
	// worktreeMod 는 New worktree 행의 입력 화면이다(ui/worktree.go). worktreeOpened 는 그 화면을 연 횟수 —
	// 늦게 온 git 결과가 어느 화면의 것인지 가른다.
	worktreeMod    worktreeModel
	worktreeOpened int
	// newSessionTarget 은 TUI 가 끝난 뒤 cmd/mux 가 만들고 붙을 셸 세션이다. resumeTarget 과 같은 이유로
	// 세션 생성은 루프 밖이다.
	newSessionTarget *newSessionRequest
	// notice 는 다음 키를 누를 때까지 extraBar 에 남는 한 줄이다. m.err 는 다음 틱의 sessionsLoadedMsg 가
	// 덮어써 500ms 만에 사라지므로 «보관 못 함» 같은 답을 실을 수 없다.
	notice string
}

type tickMsg time.Time

func tick() tea.Cmd {
	return tea.Tick(refreshInterval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

type sessionsLoadedMsg struct {
	sessions []tmux.Session
	err      error
}

// loadSessions is the tmux read, kept as a package-level tea.Cmd because
// ui/watch.go passes it by value. The TUI reaches it through
// Model.loadSessionsCmd, which is where the source seam lives.
func loadSessions() tea.Msg {
	sessions, err := tmux.ListSessions()
	return sessionsLoadedMsg{sessions: sessions, err: err}
}

type previewLoadedMsg struct {
	key     previewKey
	content string
}

type tokenUsageLoadedMsg struct {
	sessionName string
	usage       *tmux.TokenUsage
}

type windowsLoadedMsg struct {
	sessionName string
	windows     []tmux.Window
}

type panesLoadedMsg struct {
	sessionName string
	windowIndex int
	panes       []tmux.Pane
}

// The four loaders below route through m.source(). The package-level functions
// they wrap are deliberately left in place: ui/watch.go passes loadSessions by
// value, and the panel is a tmux pane with no herdr mode to have.

func (m Model) loadSessionsCmd() tea.Cmd {
	if m.src == nil {
		return loadSessions
	}
	src := m.src
	return func() tea.Msg {
		sessions, err := src.Sessions()
		return sessionsLoadedMsg{sessions: sessions, err: err}
	}
}

func (m Model) loadWindowsCmd(sessionName string) tea.Cmd {
	src := m.source()
	return func() tea.Msg {
		windows, _ := src.Windows(sessionName)
		return windowsLoadedMsg{sessionName: sessionName, windows: windows}
	}
}

func (m Model) loadPanesCmd(sessionName string, windowIndex int) tea.Cmd {
	src := m.source()
	return func() tea.Msg {
		panes, _ := src.Panes(sessionName, windowIndex)
		return panesLoadedMsg{sessionName: sessionName, windowIndex: windowIndex, panes: panes}
	}
}

func (m Model) refreshPreviewCmd(key previewKey) tea.Cmd {
	src := m.source()
	return func() tea.Msg {
		content, err := src.Capture(key)
		if err != nil {
			content = "Error: " + err.Error()
		}
		return previewLoadedMsg{key: key, content: content}
	}
}

func loadTokenUsage(s tmux.Session) tea.Cmd {
	return func() tea.Msg {
		// ao attach 세션은 pane 의 자식이 ao 라 pgrep 사슬이 아니라 상태를 건 Claude 의 상태 파일로 찾는다.
		sessionID, cwd, err := tmux.SessionConversation(s)
		if err != nil {
			return tokenUsageLoadedMsg{sessionName: s.Name}
		}
		usage, _ := tmux.LoadTokenUsage(sessionID, cwd)
		return tokenUsageLoadedMsg{sessionName: s.Name, usage: usage}
	}
}

// NewModel returns a new Model with default settings.
func NewModel() Model {
	prefs, err := loadPreferences()
	m := Model{tree: newTreeState(), prefs: prefs, err: err}

	// VS Code 창마다 자기 프로젝트 세션만 보이게 한다. tmux 세션은 서버 단위로
	// 존재하고 서버는 사용자당 하나이므로, 어느 창에서 열든 목록은 전부 같다 —
	// 좁히는 건 mux의 몫이다.
	//
	// 별도의 스코프 모드를 만들지 않고 기존 필터를 미리 채우는 이유: 필터는 이미
	// 이름·경로·프로젝트를 대조하고, esc 한 번이면 전체로 돌아가는 탈출구까지
	// 갖고 있다. 태그(@project_dir)가 없는 세션에서 열면 시딩할 값이 없어
	// 지금까지와 똑같이 전부 보인다.
	// 좁힐지는 세션이 아니라 **보고 있는 쪽**이 정한다. 처음에는 세션의 태그만
	// 보고 좁혔는데, 그러면 Windows Terminal 에서 연 목록까지 같이 좁혀졌다 —
	// 거기서 세션 매니저를 여는 것은 전체를 보려는 것이니 정반대다. 좁혀서
	// 이득인 쪽은 통합 터미널 하나뿐이다.
	//
	// 훅과 달리 여기서는 클라이언트를 물어봐도 된다. 사람이 방금 키를 눌러서
	// 뜬 화면이라 현재 클라이언트가 반드시 있다.
	if dir, vscode := tmux.ProjectScope(); vscode {
		m.projectDir = dir
		m.filterText = dir
	}
	// 보관함은 여기서 읽는다. 첫 세션 목록보다 늦게 오는 Cmd 로 읽으면 Parked 행이 그 사이에 끼어들어,
	// firstSessionIndex 로 놓인 커서가 Parked 행을 가리킨다 — 그러면 첫 enter 가 attach 가 아니라 팝업이다.
	if parked, err := loadParked(); err != nil {
		m.notice = "parked sessions: " + err.Error()
	} else {
		m.parked = parked
	}
	return m
}

// NewSessionModel returns a Model that opens straight on the create prompt and
// attaches to what it makes.
//
// The same screen `n` opens from the list, reached without going through the
// list first — which is what lets the panel offer "새 세션" without building a
// second create flow of its own. `esc` still drops to the list, exactly as
// cancelling `n` does.
func NewSessionModel() Model {
	m := NewModel()
	m.mode = modeCreate
	m.createModel = newCreateModel(true)
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadSessionsCmd(), tick())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		// Select mode drops the tick entirely rather than skipping the work: a
		// rescheduled tick still redraws, and a redraw is what clears the
		// terminal's selection. toggleSelectMode starts it again.
		if m.selectMode {
			return m, nil
		}
		cmds := []tea.Cmd{m.loadSessionsCmd(), tick()}
		if it := m.currentItem(); it != nil && it.session != nil {
			cmds = append(cmds, m.refreshPreviewCmd(previewKeyForItem(*it)))
			// Cost tracking reads Claude's own JSONL logs, so it only pays off
			// for Claude — any other tool would scan for a file that is not there.
			if tool, ok := tmux.SessionAITool(*it.session); ok && tool.Name == "claude" {
				cmds = append(cmds, loadTokenUsage(*it.session))
			}
		}
		// Refresh windows/panes for expanded subtrees
		for name := range m.tree.expandedSession {
			cmds = append(cmds, m.loadWindowsCmd(name))
		}
		for sessionName, windows := range m.tree.expandedWindow {
			for windowIdx := range windows {
				cmds = append(cmds, m.loadPanesCmd(sessionName, windowIdx))
			}
		}
		return m, tea.Batch(cmds...)

	case sessionsLoadedMsg:
		m.err = msg.err
		if msg.err == nil {
			m.sessions = msg.sessions
			m.tree.pruneCaches(m.sessions)
			m.tree.seedWindows(m.sessions)
			if m.readOnly {
				// A read-only list is one to read, and its agent rows are the
				// reason to open it. Nothing here can be attached to, so there
				// is no cost to showing everything at once.
				m.tree.expandNew(m.sessions)
			}
			m.applyFilter()
			if m.focusSession != "" {
				for i, it := range m.items {
					if it.kind == itemSession && it.session.Name == m.focusSession {
						m.cursor = i
						break
					}
				}
				m.focusSession = ""
			} else if !m.landed {
				// First list, nothing asked for: land on the first session, not
				// on "New shell". Row 0 is an action, and in the popup the
				// bootstrap opens that action is *detach* — so enter on a list
				// that had just appeared threw the user out of tmux entirely
				// (measured: the WT client detached the second the popup
				// closed, and the terminal fell back to the login shell).
				m.cursor = firstSessionIndex(m.items)
			}
			m.landed = true
		}
		return m, nil

	case windowsLoadedMsg:
		m.tree.windowsCache[msg.sessionName] = msg.windows
		m.rebuildItems()
		return m, nil

	case panesLoadedMsg:
		m.tree.panesCache[paneCacheKey{session: msg.sessionName, window: msg.windowIndex}] = msg.panes
		m.rebuildItems()
		return m, nil

	case previewLoadedMsg:
		m.previewKey = msg.key
		m.previewContent = msg.content
		return m, nil

	case tokenUsageLoadedMsg:
		m.tokenSession = msg.sessionName
		m.tokenUsage = msg.usage
		return m, nil

	case RemoteAttachMsg:
		// 외부(mux switch 폴백)에서 온 attach 요청 — 생성 직후 attach와 동일 경로
		m.attachTarget = previewKey{session: msg.Name, window: -1, pane: -1}
		return m, tea.Quit

	case worktreeOriginMsg:
		return m.fillWorktreeRepo(msg), nil

	case worktreeReadyMsg:
		return m.finishWorktree(msg)

	case sessionCreatedMsg:
		m.mode = modeList
		if msg.attach {
			m.attachTarget = previewKey{session: msg.name, window: -1, pane: -1}
			return m, tea.Quit
		}
		m.focusSession = msg.name
		return m, m.loadSessionsCmd()

	case sessionRenamedMsg:
		m.mode = modeList
		if order, ok := m.prefs.Orders[msg.oldName]; ok {
			delete(m.prefs.Orders, msg.oldName)
			m.prefs.Orders[msg.newName] = order
			if err := savePreferences(m.prefs); err != nil {
				m.err = err
			}
		}
		m.focusSession = msg.newName
		return m, m.loadSessionsCmd()

	case filterAppliedMsg:
		m.mode = modeList
		m.filterText = msg.text
		m.applyFilter()
		return m, nil

	case sessionKilledMsg:
		if msg.err != nil {
			m.err = msg.err
		}
		m.mode = modeList
		if msg.name != "" {
			if _, ok := m.prefs.Orders[msg.name]; ok {
				delete(m.prefs.Orders, msg.name)
				if err := savePreferences(m.prefs); err != nil {
					m.err = err
				}
			}
			return m, m.loadSessionsCmd()
		}
		return m, nil

	case sessionOrderMsg:
		m.mode = modeList
		if msg.order == 0 {
			delete(m.prefs.Orders, msg.sessionName)
		} else {
			m.prefs.Orders[msg.sessionName] = msg.order
		}
		if err := savePreferences(m.prefs); err != nil {
			m.err = err
		}
		m.applyFilter()
		m.focusItemSession(msg.sessionName)
		return m, nil

	case sessionNoteMsg:
		// No preference write and no rename/kill fix-up: the note lives on the
		// tmux session itself, so it is already stored and the next tick's
		// loadSessions is what brings it back.
		m.mode = modeList
		m.focusSession = msg.sessionName
		return m, m.loadSessionsCmd()

	case setupInstalledMsg:
		// Success needs no announcement — the keys simply work from here. What
		// must not be silent is a failure, or the user believes they are set up.
		switch {
		case errors.Is(msg.err, tmux.ErrResurrectUnavailable):
			// The keys and the panel went in; only the plugins did not. Saying
			// "setup failed" would send someone to redo the part that worked.
			m.err = fmt.Errorf("tmux keys set up, but %w (try `mux setup-resurrect`)", msg.err)
		case msg.err != nil:
			m.err = fmt.Errorf("tmux setup failed: %w (try `mux setup`)", msg.err)
		}
		return m, nil
	}

	if next, cmd, ok := m.handleParkMsg(msg); ok {
		return next, cmd
	}

	switch m.mode {
	case modeCreate:
		return m.updateCreate(msg)
	case modeRename:
		return m.updateRename(msg)
	case modeFilter:
		return m.updateFilter(msg)
	case modeConfirmKill:
		return m.updateConfirmKill(msg)
	case modeOrder:
		return m.updateOrder(msg)
	case modeNote:
		return m.updateNote(msg)
	case modeHelp:
		// Any key closes, like confirmKillModel's default cancel. Guarding on
		// KeyMsg keeps the 500ms tick from dismissing the page on its own.
		if _, ok := msg.(tea.KeyMsg); ok {
			m.mode = modeList
		}
		return m, nil
	case modeSetupOffer:
		return m.updateSetupOffer(msg)
	case modeConfirmPark:
		return m.updateConfirmPark(msg)
	case modeParked:
		return m.updateParked(msg)
	case modeWorktree:
		return m.updateWorktree(msg)
	default:
		return m.updateList(msg)
	}
}

func (m Model) updateList(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		// notice 는 다음 키까지만 — 읽었으면 다음 행동으로 넘어간 것이다.
		m.notice = ""
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit

		case "up", "k":
			return m.moveCursor(-1)
		case "down", "j":
			return m.moveCursor(1)
		case "g":
			m.cursor = 0
			return m, m.refreshCurrentPreview()
		case "G":
			if len(m.items) > 0 {
				m.cursor = len(m.items) - 1
				return m, m.refreshCurrentPreview()
			}

		case "tab", "right", "l":
			return m.expandCurrent()

		case "shift+tab", "left", "h":
			return m.collapseCurrent()

		case "enter":
			return m.activateCurrent()

		case "n":
			if m.writesBlocked() {
				break
			}
			m.mode = modeCreate
			m.createModel = newCreateModel(false)
			return m, m.createModel.nameInput.Focus()

		case "o":
			selected := m.currentSessionName()
			m.prefs = m.prefs.nextSort()
			if err := savePreferences(m.prefs); err != nil {
				m.err = err
			}
			m.applyFilter()
			m.focusItemSession(selected)
			return m, m.refreshCurrentPreview()

		case "x":
			if m.writesBlocked() {
				break
			}
			if it := m.currentItem(); it != nil && it.kind == itemSession {
				m.mode = modeConfirmKill
				m.confirmKillMod = newConfirmKillModel(it.session.Name)
			}

		case "p":
			if m.writesBlocked() {
				break
			}
			it := m.currentItem()
			if it == nil || it.kind != itemSession {
				break
			}
			if it.session != nil && it.session.AOSessionID != "" {
				// 보이는 Claude 는 AO 의 것이다. 보관하면 이 세션을 닫고 나중에 claude --resume 으로 둘째 프로세스를 띄운다.
				m.notice = "AO runs this conversation (ao attach view) — nothing to park here"
				break
			}
			if !parkableSessionRow(it) {
				m.notice = "only Claude and opencode sessions can be parked — other tools have no conversation id to resume"
				break
			}
			if m.parking != "" {
				m.notice = fmt.Sprintf("still parking %q…", m.parking)
				break
			}
			m.mode = modeConfirmPark
			m.confirmParkMod = newConfirmParkModel(*it.session)

		case "P":
			return m.openParked()

		case "r":
			if m.writesBlocked() {
				break
			}
			if it := m.currentItem(); it != nil && it.kind == itemSession {
				m.mode = modeRename
				m.renameModel = newRenameModel(it.session.Name)
				return m, m.renameModel.input.Focus()
			}

		case "m":
			if m.writesBlocked() {
				break
			}
			if it := m.currentItem(); it != nil && it.kind == itemSession {
				m.mode = modeNote
				m.noteModel = newNoteModel(it.session.Name, it.session.Note)
				return m, m.noteModel.input.Focus()
			}

		case "v":
			return m.toggleSelectMode()

		case "/":
			m.mode = modeFilter
			m.filterMod = newFilterModel(m.filterText)
			return m, nil

		case "?":
			m.mode = modeHelp
			return m, nil

		case "esc":
			if m.selectMode {
				return m.toggleSelectMode()
			}
			if m.filterText != "" {
				m.filterText = ""
				m.applyFilter()
			}

		default:
			if len(msg.String()) == 1 && msg.String()[0] >= '0' && msg.String()[0] <= '9' {
				if it := m.currentItem(); it != nil && it.kind == itemSession {
					m.mode = modeOrder
					m.orderModel = newOrderModel(it.session.Name, msg.String())
					return m, m.orderModel.input.Focus()
				}
			}
		}
	}
	return m, nil
}

// activateCurrent commits the row under the cursor: attach for a session,
// window or pane, and the action rows do what they say.
//
// Shared by `enter` and the double click so the two cannot drift — a click that
// attached to a different target than the key would be a bug nobody would think
// to look for.
func (m Model) activateCurrent() (tea.Model, tea.Cmd) {
	// A read-only source has nothing to attach to and no session to create.
	// Guarding here rather than in cmd/mux is the dividend of enter and the
	// double click sharing this function: one guard covers both, and a second
	// one downstream is exactly the drift this function exists to prevent.
	if m.readOnly {
		return m, nil
	}
	it := m.currentItem()
	if it == nil {
		return m, nil
	}
	// A source that knows what committing a row means answers for its own rows.
	// The action rows are not its rows — they belong to the tmux list and
	// are not drawn when a source is set — so this sits above the switch rather
	// than inside its default branch.
	if a, ok := m.src.(sourceActivator); ok {
		if it.session == nil {
			return m, nil
		}
		act, ok := a.Activate(it.session.Name)
		if !ok {
			// 이유가 있는 거절은 상태 줄에 남긴다. 아무 말 없이 돌아오면 Enter 가
			// 고장 난 것으로 읽힌다. mux 는 닫지 않는다.
			if act.refusal != "" {
				m.notice = act.refusal
			}
			return m, nil
		}
		m.attachTarget, m.resumeTarget, m.aoAttachTarget = act.attach, act.resume, act.aoAttach
		return m, tea.Quit
	}
	switch it.kind {
	case itemNewShell:
		m.detachRequested = os.Getenv("TMUX") != ""
		return m, tea.Quit
	case itemNewSession:
		m.mode = modeCreate
		m.createModel = newCreateModel(true)
		return m, m.createModel.nameInput.Focus()
	case itemNewWorktree:
		// 이것도 빠지면 아래 default 의 빈 attach 로 빠진다.
		return m.openWorktree()
	case itemParked:
		// 이것이 빠지면 더블클릭이 아래 default 의 빈 attach 로 빠져 mux 가 그냥 닫힌다.
		return m.openParked()
	default:
		m.attachTarget = previewKeyForItem(*it)
		return m, tea.Quit
	}
}

// handleMouse turns a press into a cursor move, or into an activation when it is
// the second press on the same row.
//
// A single click only moves the cursor, unlike the watch panel where a click
// switches outright: that panel shows nothing to read first, while here the
// right column is exactly that. Clicking to read and clicking to leave must not
// be the same gesture.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return m.moveCursor(-1)
	case tea.MouseButtonWheelDown:
		return m.moveCursor(1)
	case tea.MouseButtonLeft:
		// Press only. A release carries the same button under SGR, and a drag
		// arrives as motion — neither is a click.
		if msg.Action != tea.MouseActionPress {
			return m, nil
		}
	default:
		return m, nil
	}

	// Correct for the chrome above the columns and the column's own border, then
	// for however far the list has scrolled.
	row := msg.Y - m.chromeTop() - 1
	idx := row + listOffset(m.cursor, m.panelHeight()-2)
	// x==0 is the frame and x==listInnerWidth+1 the divider; neither is a row.
	if msg.X < 1 || msg.X > m.listInnerWidth() || row < 0 || idx < 0 || idx >= len(m.items) {
		return m, nil
	}

	if m.lastClick.item == idx && time.Since(m.lastClick.at) <= doubleClickWindow {
		m.cursor = idx
		return m.activateCurrent()
	}
	m.lastClick = clickMark{item: idx, at: time.Now()}
	if idx == m.cursor {
		return m, nil
	}
	m.cursor = idx
	return m, m.refreshCurrentPreview()
}

// moveCursor steps the cursor delta rows, stopping at either end.
func (m Model) moveCursor(delta int) (tea.Model, tea.Cmd) {
	if len(m.items) == 0 {
		return m, nil
	}
	next := clampInt(m.cursor+delta, 0, len(m.items)-1)
	if next == m.cursor {
		return m, nil
	}
	m.cursor = next
	return m, m.refreshCurrentPreview()
}

// expandCurrent expands the row under the cursor and dispatches the loader.
// On a pane (leaf) it does nothing.
func (m Model) expandCurrent() (tea.Model, tea.Cmd) {
	it := m.currentItem()
	if it == nil || !it.canExpand() {
		return m, nil
	}
	switch it.kind {
	case itemSession:
		if m.tree.isSessionExpanded(it.session.Name) {
			return m, nil
		}
		m.tree.setSessionExpanded(it.session.Name, true)
		m.rebuildItems()
		return m, m.loadWindowsCmd(it.session.Name)
	case itemWindow:
		if m.tree.isWindowExpanded(it.session.Name, it.window.Index) {
			return m, nil
		}
		m.tree.setWindowExpanded(it.session.Name, it.window.Index, true)
		m.rebuildItems()
		return m, m.loadPanesCmd(it.session.Name, it.window.Index)
	}
	return m, nil
}

// collapseCurrent collapses the row under the cursor. On a child row whose own
// kind cannot collapse further, it walks up to the parent and collapses that.
func (m Model) collapseCurrent() (tea.Model, tea.Cmd) {
	it := m.currentItem()
	if it == nil {
		return m, nil
	}
	switch it.kind {
	case itemSession:
		if !m.tree.isSessionExpanded(it.session.Name) {
			return m, nil
		}
		m.tree.setSessionExpanded(it.session.Name, false)
	case itemWindow:
		if m.tree.isWindowExpanded(it.session.Name, it.window.Index) {
			m.tree.setWindowExpanded(it.session.Name, it.window.Index, false)
		} else {
			// Already-collapsed window: jump up to the parent session
			m.cursor = m.findItemIndex(itemSession, it.session.Name, 0, 0)
			m.tree.setSessionExpanded(it.session.Name, false)
		}
	case itemPane:
		// Collapse the parent window and move cursor up to it
		m.cursor = m.findItemIndex(itemWindow, it.session.Name, it.window.Index, 0)
		m.tree.setWindowExpanded(it.session.Name, it.window.Index, false)
	}
	m.rebuildItems()
	if m.cursor >= len(m.items) {
		m.cursor = max(0, len(m.items)-1)
	}
	return m, m.refreshCurrentPreview()
}

// refreshCurrentPreview returns a tea.Cmd to capture the pane targeted by the
// current cursor position. Returns nil when there is no current item.
func (m *Model) refreshCurrentPreview() tea.Cmd {
	if it := m.currentItem(); it != nil && it.session != nil {
		return m.refreshPreviewCmd(previewKeyForItem(*it))
	}
	return nil
}

// findItemIndex returns the index of the matching listItem, or -1 if not found.
func (m *Model) findItemIndex(kind itemKind, sessionName string, windowIdx, paneIdx int) int {
	for i, it := range m.items {
		if it.kind != kind || it.session == nil || it.session.Name != sessionName {
			continue
		}
		switch kind {
		case itemSession:
			return i
		case itemWindow:
			if it.window.Index == windowIdx {
				return i
			}
		case itemPane:
			if it.window.Index == windowIdx && it.pane.Index == paneIdx {
				return i
			}
		}
	}
	return -1
}

func (m Model) updateCreate(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" {
			m.mode = modeList
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.createModel, cmd = m.createModel.Update(msg)
	return m, cmd
}

func (m Model) updateRename(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" {
			m.mode = modeList
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.renameModel, cmd = m.renameModel.Update(msg)
	return m, cmd
}

func (m Model) updateFilter(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.filterMod, cmd = m.filterMod.Update(msg)
	// Live filter as you type
	m.filterText = m.filterMod.LiveText()
	m.applyFilter()
	return m, cmd
}

func (m Model) updateConfirmKill(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.confirmKillMod, cmd = m.confirmKillMod.Update(msg)
	return m, cmd
}

func (m Model) updateOrder(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "esc" {
		m.mode = modeList
		return m, nil
	}
	var cmd tea.Cmd
	m.orderModel, cmd = m.orderModel.Update(msg)
	return m, cmd
}

// toggleSelectMode hands the mouse back to the terminal, and takes it again.
//
// Mux keeps mouse reporting on so rows can be clicked, and the price — spelled
// out in cmd/mux/main.go — is the terminal's own drag-select. This gives it back
// for as long as the user wants to copy something, then restores both the
// reporting and the tick that draws over it.
func (m Model) toggleSelectMode() (tea.Model, tea.Cmd) {
	m.selectMode = !m.selectMode
	if m.selectMode {
		return m, tea.DisableMouse
	}
	// The tick is restarted here and nowhere else: nothing else is scheduling
	// one while select mode holds, so a missed restart freezes the list for good.
	return m, tea.Batch(tea.EnableMouseCellMotion, tick(), m.loadSessionsCmd())
}

func (m Model) updateNote(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "esc" {
		m.mode = modeList
		return m, nil
	}
	var cmd tea.Cmd
	m.noteModel, cmd = m.noteModel.Update(msg)
	return m, cmd
}

func (m *Model) currentItem() *listItem {
	if m.cursor >= 0 && m.cursor < len(m.items) {
		return &m.items[m.cursor]
	}
	return nil
}

// currentSession returns the parent session of the current row (the row itself
// for session rows). Returns nil if no row is selected.
func (m *Model) currentSession() *tmux.Session {
	if it := m.currentItem(); it != nil && it.session != nil {
		return it.session
	}
	return nil
}

func (m *Model) currentSessionName() string {
	if s := m.currentSession(); s != nil {
		return s.Name
	}
	return ""
}

// rebuildItems recomputes the flattened tree view from the filtered session
// list and current expansion state. Call after sessions, filter, or expansion
// state changes.
func (m *Model) rebuildItems() {
	// Action rows are "New shell" (detach) and "New tmux session" (create) —
	// both writes, and both meaningless for a source that only reads.
	actions := !m.writesBlocked() && (m.filterText == "" || m.filterText == m.projectDir)
	m.items = flattenMenu(m.filtered, &m.tree, m.prefs.Orders, actions, len(m.parked))
	if m.cursor >= len(m.items) {
		m.cursor = max(0, len(m.items)-1)
	}
}

func (m *Model) applyFilter() {
	sorted := sortedSessions(m.sessions, m.prefs)
	if m.filterText == "" {
		m.filtered = sorted
	} else {
		lower := strings.ToLower(m.filterText)
		m.filtered = nil
		for _, s := range sorted {
			if strings.Contains(strings.ToLower(s.Name), lower) ||
				strings.Contains(strings.ToLower(s.Directory), lower) ||
				strings.Contains(strings.ToLower(s.ProjectDir), lower) {
				m.filtered = append(m.filtered, s)
			}
		}
	}
	m.rebuildItems()
}

func (m *Model) focusItemSession(name string) {
	if name == "" {
		return
	}
	for i, it := range m.items {
		if it.kind == itemSession && it.session != nil && it.session.Name == name {
			m.cursor = i
			return
		}
	}
}

func (m Model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	switch m.mode {
	case modeCreate:
		return m.viewWithOverlay(m.createModel.View())
	case modeRename:
		return m.viewWithOverlay(m.renameModel.View())
	case modeOrder:
		return m.viewWithOverlay(m.orderModel.View())
	case modeNote:
		return m.viewWithOverlay(m.noteModel.View())
	case modeHelp:
		return m.viewHelp()
	case modeSetupOffer:
		return m.viewSetupOffer()
	case modeParked:
		return m.viewParked()
	case modeWorktree:
		return m.viewWithOverlay(m.worktreeMod.View())
	default:
		return m.viewMain()
	}
}

// extraBar is the line between the title and the columns: the filter prompt, the
// kill confirmation, the active filter, or an error. Empty when there is none.
func (m Model) extraBar() string {
	switch {
	case m.mode == modeFilter:
		return m.filterMod.View()
	case m.mode == modeConfirmKill:
		return m.confirmKillMod.View()
	case m.mode == modeConfirmPark:
		return m.confirmParkMod.View()
	case m.notice != "":
		// 필터보다 위. VS Code 에서 연 목록은 시딩 필터가 늘 서 있어서, 아래에 두면 영영 안 보인다.
		return helpKeyStyle.Render(m.notice)
	case m.selectMode:
		// Says the screen has stopped moving as well as how to leave: a frozen
		// list with no explanation reads as mux having hung.
		return helpStyle.Render("select mode: drag to copy, refresh paused (v/esc resume)")
	case m.filterText != "":
		return helpStyle.Render(fmt.Sprintf("filter: %s (esc clear)", m.filterText))
	case m.err != nil:
		return errorStyle.Render(m.err.Error())
	}
	// Below every case above on purpose: a source that is down has something the
	// user can act on, and a filter they typed is something they are in the
	// middle of. This line never changes, so it yields to both.
	if c, ok := m.chrome(); ok {
		return helpStyle.Render(c.Bar())
	}
	return ""
}

// chromeTop is how many rows sit above the columns — the offset a mouse row has
// to be corrected by.
func (m Model) chromeTop() int {
	if m.extraBar() != "" {
		return 2
	}
	return 1
}

// panelHeight is how many rows each column gets, borders included.
func (m Model) panelHeight() int {
	// title(1+margin1) + help(1), plus the filter/error bar when there is one.
	chrome := 3
	if m.extraBar() != "" {
		chrome++
	}
	if h := m.height - chrome; h > minPanelHeight {
		return h
	}
	return minPanelHeight
}

// listWidth is the left column including the frame characters on either side of
// it — what a mouse column has to be compared against.
func (m Model) listWidth() int {
	return m.width * listWidthPercent / listWidthDenom
}

// listInnerWidth is the drawable width of the left column, inside the frame.
func (m Model) listInnerWidth() int {
	return m.listWidth() - 2
}

// titleBar is the heading: what you are looking at on the left, how it is
// ordered on the right.
//
// The sort was in brackets beside the count, where it competed with the title
// for the same glance. Flush right and dim, it is there when looked for and out
// of the way when not.
func (m Model) titleBar() string {
	// Sessions only — windows and panes are not what the number is about.
	// The glyph stays whatever the mode: it is pinned by
	// TestGlyphWidthsAreStable, and ui/layout.go cannot compensate for a glyph
	// that measures differently from what it draws.
	left := fmt.Sprintf("⚡ tmux sessions %d", len(m.filtered))
	if c, ok := m.chrome(); ok {
		left = c.Title(len(m.filtered))
	}
	right := fmt.Sprintf("sort: %s", m.prefs.Sort)

	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right) - 1
	if gap < 1 {
		return titleStyle.Render(fitCells(left, m.width))
	}
	return titleStyle.Render(left) + strings.Repeat(" ", gap) + helpStyle.Render(right)
}

func (m Model) viewMain() string {
	title := m.titleBar()

	// Help bar
	_, canCommit := m.src.(sourceActivator)
	help := renderHelp(m.writesBlocked(), canCommit)

	extraBar := m.extraBar()

	// One frame around both columns: three vertical characters in total, so the
	// two inner widths and those three are the whole terminal.
	innerHeight := m.panelHeight() - 2
	leftWidth := m.listInnerWidth()
	rightWidth := m.width - leftWidth - 3

	list := renderListView(m.items, m.cursor, m.filterText, &m.tree, leftWidth, innerHeight)

	currentItem := m.currentItem()
	currentSession := m.currentSession()
	cachedContent := ""
	if currentItem != nil && m.previewKey == previewKeyForItem(*currentItem) {
		cachedContent = m.previewContent
	}
	var tokenUsage *tmux.TokenUsage
	if currentSession != nil && m.tokenSession == currentSession.Name {
		tokenUsage = m.tokenUsage
	}
	preview := renderPreview(currentItem, cachedContent, rightWidth, innerHeight, tokenUsage)
	if currentItem != nil && currentItem.kind == itemParked {
		preview = renderParkedPreview(m.parked, rightWidth, innerHeight)
	}

	content := drawFrame(list, preview, leftWidth, rightWidth, innerHeight)

	// Assemble
	var b strings.Builder
	b.WriteString(title)
	b.WriteByte('\n')
	if extraBar != "" {
		b.WriteString(extraBar)
		b.WriteByte('\n')
	}
	b.WriteString(content)
	b.WriteByte('\n')
	b.WriteString(help)

	return b.String()
}

func (m Model) viewWithOverlay(overlay string) string {
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorPrimary).
		Padding(1, 2).
		Render(overlay)

	return lipgloss.Place(m.width, m.height,
		lipgloss.Center, lipgloss.Center,
		box)
}

// helpKey is one entry of the bar along the bottom.
type helpKey struct{ key, desc string }

func renderHelp(writesBlocked, canCommit bool) string {
	keys := []helpKey{
		{"↑↓/jk", "navigate"},
		{"tab", "expand"},
		{"⇧tab", "collapse"},
		{"enter/2click", "attach"},
		{"n", "new"},
		{"x", "kill"},
		{"p", "park"},
		{"r", "rename"},
		{"m", "memo"},
		{"v", "copy"},
		{"0-9", "order"},
		{"o", "sort"},
		{"/", "filter"},
		{"?", "help"},
		{"q", "quit"},
	}
	if writesBlocked {
		// Listing keys that are guarded would be worse than listing none: the
		// bar is the only place a user looks to learn what the program does.
		// What is left is everything that still works — enter among it when the
		// source can commit a row, which is the one thing that separates a list
		// you can only read from a list you can act on.
		keys = []helpKey{{"↑↓/jk", "navigate"}, {"tab", "expand"}, {"⇧tab", "collapse"}}
		if canCommit {
			keys = append(keys, helpKey{"enter/2click", "go / resume"})
		}
		keys = append(keys,
			helpKey{"v", "copy"}, helpKey{"0-9", "order"}, helpKey{"o", "sort"},
			helpKey{"/", "filter"}, helpKey{"?", "help"}, helpKey{"q", "quit"})
	}

	var parts []string
	for _, k := range keys {
		parts = append(parts,
			helpKeyStyle.Render(k.key)+" "+helpStyle.Render(k.desc))
	}
	// A tight separator, not the roomier "  •  ": the bar is clipped at the
	// terminal's width, and at 12 entries the wider one pushed `q quit` off a
	// 150-column screen.
	return strings.Join(parts, helpStyle.Render(" • "))
}

// AttachName returns the session name to attach to (if any) after the TUI
// exits. Returns empty when no attach was requested.
func (m Model) AttachName() string {
	return m.attachTarget.session
}

// AttachWindowIndex returns the window index selected for attachment, or -1
// if the user selected a session row.
func (m Model) AttachWindowIndex() int {
	return m.attachTarget.window
}

// AttachPaneIndex returns the pane index selected for attachment, or -1 if
// the user did not drill down to a pane row.
func (m Model) AttachPaneIndex() int {
	return m.attachTarget.pane
}

// DetachRequested reports whether New shell was selected while mux was
// running inside tmux. The caller should detach the current tmux client after
// the TUI restores the terminal; outside tmux, quitting mux already reveals
// the login shell and this remains false.
// ReadOnly reports whether this Model may only look. cmd/mux uses it to skip
// the tmux housekeeping that has no meaning for another source.
func (m Model) ReadOnly() bool { return m.readOnly }

// writesBlocked reports whether the tmux-changing keys apply.
//
// The gate is "a source is set", not "read-only": create, kill, rename and a
// note are all operations on a *tmux session*, and once the rows stand for
// something else — a herdr workspace, a Claude conversation — there is nothing
// for them to act on. Which is a different question from whether enter works,
// and that is why it is a different check.
func (m Model) writesBlocked() bool { return m.src != nil }

// ResumeRequest reports the conversation to start after the TUI exits, or nil.
func (m Model) ResumeRequest() *resumeRequest { return m.resumeTarget }

// AOAttachRequest 는 TUI 가 끝난 뒤 cmd/mux 가 붙을 AO 세션 화면이다. 없으면 nil 이다.
func (m Model) AOAttachRequest() *aoAttachRequest { return m.aoAttachTarget }

func (m Model) DetachRequested() bool {
	return m.detachRequested
}

// DetachClient detaches the current tmux client without killing its session.
func DetachClient() error {
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("tmux not found: %w", err)
	}
	return runTmux(tmuxPath, "detach-client")
}

// runTmux runs a tmux command and carries what it said into any error.
//
// These calls bypass the tmux package's runner on purpose — they must reach the
// real process — so they need their own copy of what runner.go does with
// stderr. Without it an attach that tmux refused for a reason it was happy to
// state arrives as "failed to attach: exit status 1".
func runTmux(tmuxPath string, args ...string) error {
	cmd := exec.Command(tmuxPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// AttachToSession switches to the target session, optionally focusing a
// specific window and pane first. Pass windowIdx == -1 to keep the active
// window; pass paneIdx == -1 to keep the active pane within that window.
//
// If already inside tmux, uses switch-client. Otherwise, uses attach-session.
func AttachToSession(name string, windowIdx, paneIdx int) error {
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("tmux not found: %w", err)
	}

	// Focus the requested window/pane *before* attaching, since attach-session
	// replaces our process and we can't run anything afterwards.
	if windowIdx >= 0 {
		windowTarget := fmt.Sprintf("%s:%d", name, windowIdx)
		if err := runTmux(tmuxPath, "select-window", "-t", windowTarget); err != nil {
			return fmt.Errorf("select-window %s: %w", windowTarget, err)
		}
		if paneIdx >= 0 {
			paneTarget := fmt.Sprintf("%s.%d", windowTarget, paneIdx)
			if err := runTmux(tmuxPath, "select-pane", "-t", paneTarget); err != nil {
				return fmt.Errorf("select-pane %s: %w", paneTarget, err)
			}
		}
	}

	// "=" forces an exact match. Plain tmux target matching falls back to
	// prefix and then glob, so "mux" would be ambiguous next to "mux-old".
	if os.Getenv("TMUX") != "" {
		err := switchOwnClient(tmuxPath, name)
		// The editor comes forward with the terminal, by the same rule as the
		// panel's left click: only a window already open on the session.
		raiseEditorFor(name)
		return err
	}
	return syscall.Exec(tmuxPath, []string{"tmux", "attach-session", "-t", "=" + name}, os.Environ())
}

// switchOwnClient moves the terminal the user is typing in to name.
//
// Which client that is cannot be left to tmux. `switch-client` with no -c
// picks the most recently active client of the session this process sits in,
// and with a VS Code terminal parked on the same session that is often the
// editor's — measured: choosing a session in the bootstrap popup moved the VS
// Code window and left Windows Terminal where it was, looking like nothing
// had happened. When VS Code is on this session, Windows Terminal is named
// explicitly; VS Code terminals watch one project each and never move.
func switchOwnClient(tmuxPath, name string) error {
	own, _ := tmux.SessionForPane("")
	if own != "" && tmux.SessionHasVSCodeClient(own) {
		return tmux.SwitchWTClient(name)
	}
	return runTmux(tmuxPath, "switch-client", "-t", "="+name)
}

// raiseEditorFor brings the target session's editor window forward when one is
// already open on it — never launches one (raiseChosenEditor). Before that rule
// reached here, picking a session in `mux` started VS Code whenever it was not
// running. Which editor is @mux_editor's, the same as the panel's click.
func raiseEditorFor(name string) {
	ed := editorSetup{
		code: findEditor(), idea: findIntelliJ(), choose: tmux.EditorChoice,
		focus: focusShellWindow, focusIdea: focusShellIntelliJ,
	}
	dir := tmux.SessionProjectDir(name)
	if dir == "" {
		if s, err := tmux.SessionForTarget("=" + name); err == nil {
			dir = s.Directory
		}
	}
	if dir == "" {
		return
	}
	raiseChosenEditor(name, dir, ed)
}

// firstSessionIndex is where the cursor lands on a fresh list: the first
// session row, past the action rows at the top. 0 when there is none.
func firstSessionIndex(items []listItem) int {
	for i, it := range items {
		if it.kind == itemSession {
			return i
		}
	}
	return 0
}
