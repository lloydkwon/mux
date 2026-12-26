package tmux

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	// defaultPanelWidth is the panel pane's column count when nothing has ever
	// been dragged — the very first panel on a machine, and nothing else.
	//
	// The panel is a sidebar, so the number to beat is how little it can take
	// and still answer its questions. At 36 a session row keeps its badge, its
	// full name and its age, and still leaves ten cells for the branch (the
	// renderer drops the branch below six); the event log keeps its timestamp,
	// a name and a state label. Below about 32 the branch goes and event text
	// starts being cut, so this is the floor worth defaulting to rather than the
	// floor the panel survives — that one is MinPanelWidth, and it is much
	// lower because a user dragging deliberately gets to choose.
	defaultPanelWidth = 36

	// panelCommand identifies the panel among a window's panes. tmux records
	// what each pane was started with, so no marker has to be maintained.
	//
	// ponytail: substring match on the start command. A pane the user launched
	// by hand with `mux watch` also matches — which is correct, that *is* the
	// panel.
	panelCommand = "mux watch"

	// panelTitle names the panel's pane, so a pane that *was* the panel can
	// still be recognised after tmux-resurrect hands it back as a bare shell.
	//
	// A pane title is the only thing that survives a restore. Measured against
	// the plugin: it saves and restores the title verbatim with no option to
	// turn that off, it saves no user options at all — a restored pane is a new
	// tmux object with nothing on it — and it re-creates the pane running
	// `cat <contents>; exec $SHELL`, so pane_start_command no longer says
	// `mux watch` either.
	//
	// resurrect cannot bring the panel itself back, and that is not fixable from
	// here: its save strategy records a pane's *child* process, and the panel is
	// the pane process with no child, so the command it saves is empty. Hence
	// this: mark the pane, and close what comes back dead.
	panelTitle = "mux panel"
)

// TogglePanel opens or closes the AI session panel in target's window. Pass ""
// for the current pane.
//
// auto marks the hook path, and changes the verb from toggle to ensure: it
// opens a missing panel but never closes one. That is what lets the resize
// hooks call the same command — they fire constantly, and a toggle there would
// flap. On after-new-window it behaves as before, since a fresh window cannot
// already hold a panel.
//
// Every call first fixes the window's size when a single VS Code terminal is
// watching the session (see viewport.go): the window is grown to that client's
// size plus the panel, so the panel sits off its screen while a bigger Windows
// Terminal on the same session still sees it. Where that succeeds the panel
// costs the VS Code window nothing and the stand-downs below do not apply.
//
// Otherwise the hook path stands down in five cases, none of them an error: the
// session carries a @project_dir tag (tmux-project opened it for a VS Code
// window), the window is too narrow to spare the width, its session is only
// being viewed from VS Code, the user closed the panel here by hand, or a pane
// in it runs `ao attach` (OpenAOAttach marks it). The last two are read even
// where the window was fitted for VS Code.
// Pressing the key passes auto=false and overrides all five — that is a
// decision, not a default, and refusing it would leave no way to see the
// panel at all.
func TogglePanel(target string, auto bool) error {
	ctx, err := panelWindow(target)
	if err != nil {
		return err
	}
	window, session, dir := ctx.window, ctx.session, ctx.dir

	// Before anything else: if a single VS Code terminal is watching this
	// session, fix the window wider than that client so the panel sits off its
	// screen. fitted then means "the panel costs this VS Code window nothing",
	// which is what lets the stand-downs below be skipped.
	fitted, fitWidth := syncVSCodeViewport(ctx, DesiredPanelWidth())

	pane, err := findPanelPane(window)
	if err != nil {
		return err
	}

	// Something that used to be a panel may be sitting in the window as a
	// bare shell: tmux-resurrect restores the pane with its last screen
	// painted in. Closing it comes first, before the live-panel check as well
	// as the stand-downs — a window that already has a real panel is exactly
	// where the ghost was seen last: WSL rebooted, continuum restored the old
	// panel as zsh, and the hook opened a fresh panel beside it two minutes
	// later. Three columns, one of them a frozen copy of another.
	if ghost, alone, err := findGhostPane(window); err == nil && ghost != "" {
		if alone {
			// The ghost is the window's only pane, which means someone adopted
			// it as their shell — killing it kills the session. Clearing the
			// title is enough: nothing mistakes the pane for a ghost again, and
			// the split below puts a real panel beside it.
			_ = runner.Run("tmux", "select-pane", "-t", ghost, "-T", "")
		} else {
			_ = runner.Run("tmux", "kill-pane", "-t", ghost)
		}
	}

	if pane == "" && auto {
		// The hooks fire in bursts — attaching a client runs client-attached, client-resized and after-resize-window
		// together, each as its own `mux panel --auto` — and every one of them that lists the panes before the first
		// split lands opens a panel of its own. Measured on macOS (2026-12-26, e2e TestVSCodeOnlyFitsExactly): two
		// panels in one window within 100ms of the attach. Only the creation path takes the lock, and the check is
		// repeated under it, so the common case — a window that already has its panel — stays two list-panes.
		unlock := lockPanelCreation()
		defer unlock()
		if pane, err = findPanelPane(window); err != nil {
			return err
		}
	}

	if pane != "" {
		if auto {
			return nil // ensure: already there, nothing to do
		}
		// Closing by hand is a decision the resize hooks must not undo.
		_ = SetPanelDisabled(window, true)
		return runner.Run("tmux", "kill-pane", "-t", pane)
	}

	// Everything below only runs when a panel has to be created, so the common
	// hook case — a window that already has one — costs two list-panes.

	// An `ao attach` viewer (tmux/ao_attach.go) is the other window the hooks
	// leave alone: a panel there keeps the session alive after ao attach ends
	// and narrows AO's PTY. The pane's own mark is read as well as the window's
	// @mux_panel_off, because the window mark alone was seen gone on a live
	// server with the panel in (2026-11-29, docs/design/claude-mode.md).
	if auto && (PanelDisabled(window) || windowHoldsAOAttach(window)) {
		return nil
	}

	// The width came with the window, read once above.
	windowWidth := func() (int, bool) { return ctx.width, ctx.width > 0 }

	if auto && fitted {
		// The window was grown to make room, so none of the stand-downs apply:
		// nothing is taken from the work pane and the VS Code client cannot see
		// the panel anyway.
		return openPanel(window, dir, fitWidth)
	}

	if auto {
		// A session the tmux-project profile opened belongs to one VS Code
		// window, and its integrated terminal is not where 48 columns are
		// spare. The tag answers this where SessionOnlyInVSCode cannot: that
		// one has to inspect an attached client, but after-new-session fires
		// before any client attaches, so it read "not VS Code" and the panel
		// went in — and ensure semantics mean it never came back out.
		if SessionProjectDir(session) != "" {
			return nil
		}
		if SessionOnlyInVSCode(session) {
			return nil
		}
		if w, ok := windowWidth(); ok && w < MinWindowWidth() {
			return nil
		}
	} else {
		// Opening by hand clears the manual-off mark, so the hooks resume.
		_ = SetPanelDisabled(window, false)
	}

	// Open at the width the user last dragged to. Doing it here rather than
	// resizing after the fact means the pane never appears at the wrong size
	// first, and `mux watch` has no startup race with its own resize.
	//
	// One width for every panel: whatever was last dragged to, anywhere. It used
	// to be per session as well (@mux_panel_width), and that option won — so
	// dragging in one session left the others where they were, which is not what
	// "the panel is this wide" means to anyone holding one mouse.
	width := DesiredPanelWidth()
	// Never open past half the window. The saved width is one number shared by
	// every panel on the machine, so a window narrower than the one it was
	// dragged in would otherwise open a panel wider than the work pane — and
	// `mux watch` would shrink it on its first frame, which is a flash of the
	// wrong size on every window the panel appears in. Clamping here is the
	// same rule the panel holds itself to, applied before anyone can see it.
	if w, ok := windowWidth(); ok && width > MaxPanelWidth(w) {
		width = MaxPanelWidth(w)
	}
	if width < MinPanelWidth {
		// A window too small for the floor is one the gate above should already
		// have refused; if it got here anyway, the floor wins over the ceiling.
		width = MinPanelWidth
	}

	return openPanel(window, dir, width)
}

// DesiredPanelWidth is the width every panel opens at: whatever the user last
// dragged one to, anywhere on this machine.
//
// One number rather than one per session. It used to be both, and the per
// session option won — so dragging in one session left the others where they
// were, which is not what "the panel is this wide" means to anyone holding one
// mouse.
func DesiredPanelWidth() int {
	if w := SavedPanelWidth(); w > 0 {
		return w
	}
	return defaultPanelWidth
}

// openPanel splits width columns off the right edge of window and runs the
// panel in them.
func openPanel(window, dir string, width int) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate mux binary: %w", err)
	}

	// -d keeps the focus in the pane you were working in. No -b, so the panel
	// lands *after* the current pane — the right edge.
	//
	// It opened on the left for two releases, on the reasoning that a glance goes
	// left before it goes right. That holds on a monitor and not on a phone: a
	// client narrower than the window shows the leading columns, so a panel on
	// the left is the half you can see and the session you came to read is the
	// half you cannot. The pane the user types in has the better claim.
	//
	// -f is what makes that the *window's* right edge, and it is load-bearing.
	// Without it tmux splits the window's active pane — `-t <window>` resolves to
	// that pane, not to the window as a whole — so the panel is carved out of
	// whichever pane the user happened to be in. Measured in a 236-column window
	// already split three ways: the panel opened between two existing panes, and
	// because the active one was 46 columns wide tmux could not spare the 48 it
	// asked for and gave it 1. A sidebar that lands mid-window at one column is
	// indistinguishable from a broken feature, and the hooks reopen it that way
	// on every window.
	//
	// With -f the pane spans the full window height and takes its width from the
	// window, so the only thing that has to be wide enough is the window — which
	// MinWindowWidth already gates the auto path on.
	args := []string{"split-window", "-d", "-f", "-h", "-l", strconv.Itoa(width)}
	if dir != "" {
		// Start the panel in the window's own directory. Without -c the new pane
		// inherits the cwd of whatever invoked `mux panel` — a shell, or tmux
		// itself from a hook — and that leaks: clicking the panel makes it the
		// active pane, and ListSessions reads the session's directory from
		// #{pane_current_path} of the active pane. Every session then reports the
		// panel's directory, so every branch reads the same.
		args = append(args, "-c", tmuxDirArg(dir))
	}
	args = append(args, "-t", window, self+" watch")
	return runner.Run("tmux", args...)
}

// navKeys maps the directions `mux nav` accepts onto the keys the panel reads.
//
// The verbs are the vocabulary rather than raw key names so a binding says what
// it means, and so the panel's key handling can change without every user's
// tmux.conf having to.
var navKeys = map[string]string{
	"up":     "Up",
	"down":   "Down",
	"top":    "Home",
	"bottom": "End",
	"enter":  "Enter",
}

// NavPanel steers the panel's selection from a tmux binding.
//
// send-keys writes into the target pane's terminal without making it active,
// which is the entire point: focusing the panel would take the keyboard away
// from the pane you are typing in, and a sidebar that costs you your cursor is
// worse than one you have to reach for with the mouse.
//
// A window with no panel is not an error — the binding is global and most
// windows will not have one, and a failing run-shell puts a message on the
// user's status line every time they press the key.
func NavPanel(target, direction string) error {
	key, ok := navKeys[direction]
	if !ok {
		return fmt.Errorf("unknown direction %q (want up, down, top, bottom or enter)", direction)
	}

	ctx, err := panelWindow(target)
	if err != nil {
		return err
	}
	window := ctx.window
	pane, err := findPanelPane(window)
	if err != nil {
		return err
	}
	if pane == "" {
		return nil
	}
	return runner.Run("tmux", "send-keys", "-t", pane, key)
}

// FocusPanel moves the focus into the window's panel, or back out of it when the
// panel already holds it. One key both ways, because the panel is somewhere you
// visit rather than somewhere you work.
//
// Going back is `select-pane -l` rather than "the pane to the right": that is
// the same mechanism restoreFocus uses after a click, and it returns to the pane
// you actually came from however many panes sit beside the panel.
//
// A window with no panel does nothing and reports no error, exactly as NavPanel
// does — the binding is global, most windows will not have one, and a failing
// run-shell writes to the status line on every press. Opening one is a different
// key's job.
func FocusPanel(target string) error {
	ctx, err := panelWindow(target)
	if err != nil {
		return err
	}
	window := ctx.window
	pane, err := findPanelPane(window)
	if err != nil {
		return err
	}
	if pane == "" {
		return nil
	}
	if PaneActive(pane) {
		return RestoreLastPane(pane)
	}
	return runner.Run("tmux", "select-pane", "-t", pane)
}

// RestoreLastPane moves focus back to the pane that was active before, in
// target's window.
//
// Clicking the panel makes it the active pane — tmux's own MouseDown1Pane
// binding runs select-pane before forwarding the event, and that cannot be
// avoided without rebinding it globally. Left alone, the window we just
// switched away from keeps reporting the panel's command as its own.
// Pass "" for the current pane's window.
func RestoreLastPane(target string) error {
	args := []string{"select-pane", "-l"}
	if target != "" {
		args = append(args, "-t", target)
	}
	return runner.Run("tmux", args...)
}

// PaneActive reports whether target is the active pane of its window. Pass ""
// for the current pane.
//
// This is the guard on RestoreLastPane. `select-pane -l` is only ever correct
// when this pane is the one holding focus; called when it is not, it selects
// whatever the window visited before the pane the user is actually in.
func PaneActive(target string) bool {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "#{pane_active}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "1"
}

// SessionForPane reports the tmux session holding target. Pass "" for the
// current pane. Only valid from inside tmux.
func SessionForPane(target string) (string, error) {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "#{session_name}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return "", fmt.Errorf("resolve session: %w", err)
	}
	name := strings.TrimSpace(string(out))
	if name == "" {
		return "", fmt.Errorf("no tmux session for target %q", target)
	}
	return name, nil
}

// vscodeEnvMarker is what VS Code's integrated terminal exports into every
// shell it starts, and so into a tmux client started from one.
const vscodeEnvMarker = "TERM_PROGRAM=vscode"

// jetbrainsEnvMarker 는 JetBrains IDE(IntelliJ 등)의 통합 터미널이 남기는 표식이다.
// TERM_PROGRAM 은 남기지 않는다. 이 패키지에서 «VS Code 클라이언트»라고 부르는 것 —
// 한 프로젝트를 연 편집기 창의 통합 터미널 — 에 2026-10-21 부터 이것도 든다. 패널의
// 오른쪽 클릭을 IntelliJ 로 열게 되면서, 그 터미널을 VS Code 의 것과 똑같이 대해야 했다:
// 패널을 그 화면에서 빼고, 왼쪽 클릭이 끌고 가지 않고, 유령으로 끊지 않는다.
const jetbrainsEnvMarker = "TERMINAL_EMULATOR=JetBrains-JediTerm"

// clientIsEditor 는 클라이언트 프로세스가 편집기(VS Code·JetBrains)의 통합 터미널인지
// 본다. clientEnvHas 를 거치므로 테스트가 바꿔 칠 수 있다.
func clientIsEditor(pid int) bool {
	return clientEnvHas(pid, vscodeEnvMarker) || clientEnvHas(pid, jetbrainsEnvMarker)
}

// DefaultMinWindowWidth is the narrowest window worth putting a panel in.
//
// This is how "small screen" is decided, and it covers what environment cannot.
// A phone over SSH has no marker to match on — every client app differs — and
// the device was never the point: measured, a phone lands near 54 columns,
// where `aggressive-resize` shrank the window and the panel held the 48 it
// defaulted to then, leaving the work pane 5.
//
// The value is the panel's own columns plus enough left over to work in. It is
// not derived from defaultPanelWidth, because the panel's actual width is
// whatever the user dragged it to; TestDefaultMinWindowWidthLeavesRoomToWork
// only pins that the default cannot grow past what this bar can seat.
//
// It was 200, chosen to also exclude VS Code's integrated terminal (149-150
// columns) on width alone. That cost more than it bought: a Windows Terminal
// running at 188 — an ordinary window anyone would work in — was silently
// refused a panel, and a stand-down is indistinguishable from a broken feature.
// VS Code is SessionOnlyInVSCode's job anyway. The width rule now only stands
// alone for a window with nobody attached to inspect, and there it may open a
// panel in a 149-column window it used to skip. That is the trade.
const DefaultMinWindowWidth = 140

// minWindowWidthOption moves the bar for a screen the default was not measured
// on. Global rather than per-session: it describes the terminal you attach with,
// not any one session.
const minWindowWidthOption = "@mux_panel_min_width"

// MinWindowWidth is the bar in force. A missing, unparseable or non-positive
// option falls back to the default — a typo in a tmux.conf must not disable the
// panel everywhere, since nothing would say why.
func MinWindowWidth() int {
	out, err := runner.Output("tmux", "show-options", "-gqv", minWindowWidthOption)
	if err != nil {
		return DefaultMinWindowWidth
	}
	w, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || w <= 0 {
		return DefaultMinWindowWidth
	}
	return w
}

// panelHeaderOption turns the panel's session header on. Off unless set.
//
// Global and read-only, like @mux_panel_min_width and unlike @mux_panel_off:
// this is a preference someone writes in their tmux.conf, not state mux keeps.
const panelHeaderOption = "@mux_panel_header"

// PanelHeaderEnabled reports whether the panel should draw its session header.
//
// Default off, because `mux border` now puts the same facts on the top border of
// the pane you are in. What the header still answers is the case the border
// cannot reach — the details of a session you have *selected* but are not in —
// so it stays available rather than being deleted.
//
// Anything unrecognised reads as off. A typo should leave the panel exactly as
// it was, not put chrome back that the user turned off.
func PanelHeaderEnabled() bool {
	out, err := runner.Output("tmux", "show-options", "-gqv", panelHeaderOption)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(string(out))) {
	case "on", "1", "true", "yes":
		return true
	default:
		return false
	}
}

// editorOption 은 패널의 오른쪽 클릭이 세션을 어느 편집기로 열지 고른다. 없으면 VS Code.
// 클릭이 편집기를 «여느냐»를 정하는 스위치가 아니다 — 그건(`@mux_panel_editor`) 오른쪽
// 버튼 자체가 opt-in 이라 지웠다. 이건 «무엇으로» 여느냐만 말한다. docs/design/panel.md.
const editorOption = "@mux_editor"

// EditorChoice 는 @mux_editor 의 값을 앞뒤 공백만 깎아 돌려준다. 없거나 tmux 가 답하지
// 않으면 "". 여기서 해석하지 않는다: 어떤 이름이 편집기인지, 모르는 값을 사람에게
// 알리는 것은 ui 의 몫이다.
//
// 패널의 다른 설정과 달리 시작할 때 한 번이 아니라 오른쪽 클릭마다 읽는다.
// `tmux set -g @mux_editor idea` 가 이미 떠 있는 패널에도 바로 닿아야 하고, 클릭 한
// 번에 show-options 한 번은 비용이랄 것이 없다.
func EditorChoice() string {
	out, err := runner.Output("tmux", "show-options", "-gqv", editorOption)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// clientEnvHas is the /proc lookup, replaceable in tests.
var clientEnvHas = procEnvHas

// SessionOnlyInVSCode reports whether every client attached to session is a
// VS Code integrated terminal — 또는 JetBrains IDE 의 것(clientIsEditor). 이름은
// IntelliJ 를 쓰기 전에 지은 그대로다.
//
// False when no client is attached: a session created detached has nobody to
// judge by, and defaulting to "skip" there would silently deny a panel to every
// session a script makes. No evidence is not evidence.
//
// This is the closest tmux allows to "hide it in VS Code". A pane belongs to a
// window, not a client, so a window seen from both terminals shows the panel to
// both — the only lever is whether it gets created at all.
func SessionOnlyInVSCode(session string) bool {
	out, err := runner.Output("tmux", "list-clients", "-t", session, "-F", "#{client_pid}")
	if err != nil {
		return false
	}

	seen := false
	for _, line := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(line)
		if err != nil {
			continue
		}
		seen = true
		if !clientIsEditor(pid) {
			return false
		}
	}
	return seen
}

// WindowShape reports the width of target's window and how many panes it holds.
//
// Both in one call because the panel needs both on every resize and they must
// describe the same instant: a width read now against a pane count read a tick
// ago would misread a split as a drag, which is the whole thing the count is
// there to prevent.
func WindowShape(target string) (width, panes int, err error) {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "#{window_width} #{window_panes}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return 0, 0, fmt.Errorf("resolve window shape: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("parse window shape: %q", strings.TrimSpace(string(out)))
	}
	width, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parse window width: %w", err)
	}
	panes, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse window panes: %w", err)
	}
	return width, panes, nil
}

// PaneShape is WindowShape plus target's own pane width, all from one call.
//
// The panel's resize decision needs its pane width from the same instant as the
// window's. Taking it from the WindowSizeMsg instead paired a stale message with
// a live window: a panel that had just opened got its pre-growth width (45)
// alongside the grown window (239), recorded that as its first size, and then
// read the re-laid-out width (84) of the next message as "same window, different
// pane" — a drag — and saved it for every panel (measured 2026-10-14).
//
// fitSeq 는 같은 순간의 맞춤 표식(fitSeqOption)이다. 한 번도 맞추지 않은 창은 비어 있다. 패널은 이것이
// 지난 읽기와 다르면 그 사이 맞춤이 창 크기를 바꾼 것으로 본다(ui/watch.go applyFittedResize).
func PaneShape(target string) (winWidth, panes, paneWidth int, fitSeq string, err error) {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "#{window_width} #{window_panes} #{pane_width} #{"+fitSeqOption+"}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("resolve pane shape: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) != 3 && len(fields) != 4 {
		return 0, 0, 0, "", fmt.Errorf("parse pane shape: %q", strings.TrimSpace(string(out)))
	}
	var n [3]int
	for i, f := range fields[:3] {
		if n[i], err = strconv.Atoi(f); err != nil {
			return 0, 0, 0, "", fmt.Errorf("parse pane shape %q: %w", f, err)
		}
	}
	if len(fields) == 4 {
		fitSeq = fields[3]
	}
	return n[0], n[1], n[2], fitSeq, nil
}

// WindowWidth reports the width of target's window. Pass "" for the current
// pane's window.
//
// A resize event only tells a program its own pane's new size. Knowing whether
// the *window* changed too is what separates a border drag from tmux
// redistributing panes after a re-layout.
func WindowWidth(target string) (int, error) {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "#{window_width}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return 0, fmt.Errorf("resolve window width: %w", err)
	}
	w, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("parse window width: %w", err)
	}
	return w, nil
}

// ResizePaneWidth sets target's pane to width columns. Pass "" for the current
// pane.
func ResizePaneWidth(target string, width int) error {
	args := []string{"resize-pane"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "-x", strconv.Itoa(width))
	return runner.Run("tmux", args...)
}

// panelDisabledOption marks a window where the user closed the panel by hand.
// Without it the resize hooks would reopen it on the next stray resize and the
// key would stop meaning anything. Per window, because the panel is per window.
const panelDisabledOption = "@mux_panel_off"

// PanelDisabled reports whether the panel was closed by hand in this window.
func PanelDisabled(window string) bool {
	out, err := runner.Output("tmux", "show-options", "-wqv", "-t", window, panelDisabledOption)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "1"
}

// SetPanelDisabled records, or clears, the manual-off mark for a window.
func SetPanelDisabled(window string, off bool) error {
	if !off {
		return runner.Run("tmux", "set-option", "-wu", "-t", window, panelDisabledOption)
	}
	return runner.Run("tmux", "set-option", "-w", "-t", window, panelDisabledOption, "1")
}

// panelWindow resolves the window holding target and that window's current
// directory, in one round trip.
//
// A window id never contains a space and a path may, so the split is on the
// first one only — cutting anywhere else would silently open the panel in a
// truncated directory.
// panelCtx is everything about a window the panel path needs, read in one
// display-message. The size rides along because the viewport fix must compare
// against it on every hook firing — and because asking for it separately would
// mean a second round trip on a path tmux runs after every resize.
type panelCtx struct {
	window  string
	session string
	dir     string
	width   int
	height  int
	// fitted is true only where the caller already knows mux fixed this
	// window — the SyncFittedWindows sweep. false means "not known", not
	// "not fitted".
	fitted bool
}

func panelWindow(target string) (panelCtx, error) {
	args := []string{"display-message", "-p"}
	if target != "" {
		args = append(args, "-t", target)
	}
	// The path may contain spaces, so it stays last and takes the remainder.
	args = append(args, "#{window_id} #{session_name} #{window_width} #{window_height} #{pane_current_path}")

	out, err := runner.Output("tmux", args...)
	if err != nil {
		return panelCtx{}, fmt.Errorf("resolve window: %w", err)
	}
	ctx, ok := parsePanelCtx(strings.TrimSpace(string(out)))
	if !ok {
		return panelCtx{}, fmt.Errorf("no tmux window for target %q", target)
	}
	return ctx, nil
}

// parsePanelCtx splits one display-message line. Pure for testing.
//
// An unreadable size or path is not fatal: opening the panel in the wrong
// directory beats not opening it, and a zero size only means the viewport fix
// declines to compare.
func parsePanelCtx(line string) (panelCtx, bool) {
	var c panelCtx
	rest := line
	c.window, rest, _ = strings.Cut(rest, " ")
	if c.window == "" {
		return panelCtx{}, false
	}
	c.session, rest, _ = strings.Cut(rest, " ")
	w, rest, _ := strings.Cut(rest, " ")
	h, dir, _ := strings.Cut(rest, " ")
	c.width, _ = strconv.Atoi(w)
	c.height, _ = strconv.Atoi(h)
	c.dir = dir
	return c, true
}

// panelLockPath is the lock file lockPanelCreation holds: one per user, in the temp folder — the lock lives only as
// long as the descriptor, so nothing in it has to survive a reboot.
func panelLockPath() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("mux-panel-%d.lock", os.Getuid()))
}

// lockPanelCreation serialises the "no panel yet — open one" step across processes and returns the unlock. It is an
// flock, so a hook that dies holding it releases it with its descriptor — a tmux `wait-for -L` would stay locked and
// hang every hook after it. A lock that cannot be had at all is not a reason to stop: the caller goes on unlocked,
// which is what it did before the lock existed.
func lockPanelCreation() func() {
	f, err := os.OpenFile(panelLockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return func() {}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}

// findPanelPane returns the id of the panel pane in window, or "" when the
// window has none.
func findPanelPane(window string) (string, error) {
	out, err := runner.Output("tmux", "list-panes", "-t", window,
		"-F", "#{pane_id} #{pane_start_command}")
	if err != nil {
		return "", fmt.Errorf("list panes: %w", err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		id, cmd, found := strings.Cut(strings.TrimSpace(line), " ")
		if !found {
			continue // a pane with no recorded start command
		}
		if strings.Contains(cmd, panelCommand) {
			return id, nil
		}
	}
	return "", nil
}

// ghostCandidate is one pane of a window, as findGhostPane reads it.
type ghostCandidate struct {
	id, title, start string
	pid              int
}

// resurrectRestoreMark is what tmux-resurrect puts in a restored pane's start
// command: it cats the saved screen contents, then execs the shell.
const resurrectRestoreMark = "resurrect/restore/pane_contents"

// isGhost decides whether a pane is a dead panel. Pure for testing; hasChildren
// and topLine are the two things it needs from the world.
//
// Two ways to be one. The title still reading as the panel's, which is what
// resurrect leaves when nothing overwrites it. Or — the case actually seen —
// the pane was restored by resurrect and the top of its scrollback is the
// panel's own header: the shell that took the pane over set its own title, but
// the frozen screen underneath it is still ours.
//
// A shell someone is using is never a ghost, whatever it looks like: the check
// asks whether the pane's process has children, and kills nothing that does.
func isGhost(c ghostCandidate, hasChildren func(pid int) bool, topLine func(id string) string) bool {
	// The live panel carries the title too. It is the one pane here that is
	// certainly not a ghost.
	if strings.Contains(c.start, panelCommand) {
		return false
	}
	if c.title == panelTitle {
		return !hasChildren(c.pid)
	}
	if !strings.Contains(c.start, resurrectRestoreMark) {
		return false
	}
	if !strings.Contains(topLine(c.id), panelHeader) {
		return false
	}
	return !hasChildren(c.pid)
}

// panelHeader is the text the panel's first row always carries (see
// notifySessionLines). Matched loosely: styles are stripped by capture-pane
// and padding varies with width.
const panelHeader = "AI 세션"

// hasChildren is procHasChildren, replaceable in tests — the mock runner has
// no /proc to answer from.
var hasChildren = procHasChildren

// paneTopLine is the first non-empty line of a pane's scrollback.
func paneTopLine(id string) string {
	out, err := runner.Output("tmux", "capture-pane", "-p", "-t", id, "-S", "-", "-E", "2")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// findGhostPane looks for a dead panel in window: a pane that was one before
// tmux-resurrect restored it as a bare shell.
//
// alone reports whether it is the window's only pane, in which case the
// caller must not kill it.
func findGhostPane(window string) (ghost string, alone bool, err error) {
	out, err := runner.Output("tmux", "list-panes", "-t", window,
		"-F", "#{pane_id}\t#{pane_pid}\t#{pane_title}\t#{pane_start_command}")
	if err != nil {
		return "", false, fmt.Errorf("list panes: %w", err)
	}

	panes := 0
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		panes++
		f := strings.SplitN(line, "\t", 4)
		if len(f) < 4 {
			continue
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(f[1]))
		c := ghostCandidate{id: f[0], pid: pid, title: f[2], start: f[3]}
		if ghost == "" && isGhost(c, hasChildren, paneTopLine) {
			ghost = c.id
		}
	}
	return ghost, ghost != "" && panes == 1, nil
}

// MarkPanelPane names target as the panel's pane. Pass "" for the current pane.
//
// `select-pane -T` sets the title and returns; it does not make the pane active,
// which matters because the panel is created detached and must stay that way.
func MarkPanelPane(target string) error {
	args := []string{"select-pane"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "-T", panelTitle)
	return runner.Run("tmux", args...)
}
