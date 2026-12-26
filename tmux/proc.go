package tmux

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"syscall"
)

// isAlive is the liveness check used when scanning session state files.
// Replaceable in tests.
var isAlive = processAlive

// processAlive reports whether pid is a live process.
//
// A zombie is not one. It answers signal 0 and keeps its process entry, start time included, until its parent reaps
// it — and where PID 1 reaps nothing (a container started without an init) an orphan stays that way for good.
//
// When procStart is non-empty it is compared against the process's start time (procStat.start, the same form Claude
// Code records: /proc ticks on Linux, a UTC lstart on macOS) to guard against PID reuse. Where the start time cannot be
// read the existence check stands on its own.
func processAlive(pid int, procStart string) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if err := p.Signal(syscall.Signal(0)); err != nil {
		// EPERM means the process exists but is owned by another user.
		return errors.Is(err, os.ErrPermission)
	}
	st, ok := procStatus(pid)
	if !ok {
		return true // cannot be asked — the existence check stands on its own
	}
	if st.zombie {
		return false
	}
	return procStart == "" || sameProcStart(procStart, st.start)
}

// shellJobCmdlines returns the command lines of Claude's own shell jobs under
// pid: the children whose cmdline names a shell snapshot, which is how Claude
// Code's Bash tool launches them. Other children — MCP servers, helpers — are
// deliberately excluded, since they say nothing about whether a turn is over.
//
// Returns nil where the children cannot be listed or nothing matches, which the
// caller must read as "no information" rather than "no jobs".
func shellJobCmdlines(pid int) []string {
	kids, ok := procChildren(pid)
	if !ok {
		return nil
	}
	var cmds []string
	for _, child := range kids {
		argv, ok := procArgv(child)
		if !ok {
			continue // the child exited between listing and reading
		}
		cmd := strings.Join(argv, " ")
		if strings.Contains(cmd, "shell-snapshots/") {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

// procEnvHas reports whether pid's environment contains marker as a whole
// entry.
//
// The comparison is exact, not a substring: "TERM_PROGRAM=vscode" must not also
// match "TERM_PROGRAM=vscode-insiders".
//
// False where the environment cannot be read (another user's process, an OS
// that does not say) or the process is gone — callers must read that as
// "unknown", never as "no".
func procEnvHas(pid int, marker string) bool {
	data, ok := procEnviron(pid)
	if !ok {
		return false
	}
	for _, entry := range bytes.Split(data, []byte{0}) {
		if string(entry) == marker {
			return true
		}
	}
	return false
}

// procEnvHasPrefix reports whether any environment entry of pid starts with
// prefix — for variables whose value is irrelevant, e.g. "WT_SESSION=" which
// Windows Terminal sets to a fresh GUID per tab.
//
// False where the environment cannot be read or the process is gone — "unknown", not "no".
func procEnvHasPrefix(pid int, prefix string) bool {
	data, ok := procEnviron(pid)
	if !ok {
		return false
	}
	for _, entry := range bytes.Split(data, []byte{0}) {
		if strings.HasPrefix(string(entry), prefix) {
			return true
		}
	}
	return false
}

// procEnvValue returns the value of the named environment variable of pid, or
// "" where the environment cannot be read, the process is gone, or the variable is unset.
func procEnvValue(pid int, name string) string {
	data, ok := procEnviron(pid)
	if !ok {
		return ""
	}
	return envValue(data, name)
}

// processCwd returns pid's current working directory, or "" where it cannot
// be read or the process is gone.
func processCwd(pid int) string {
	cwd, _ := procCwd(pid)
	return cwd
}

// readProcStart returns the start time of pid in the form Claude Code records
// as "procStart" (procStat.start). ok is false when it cannot be read or the
// process is gone.
func readProcStart(pid int) (string, bool) {
	st, ok := procStatus(pid)
	if !ok {
		return "", false
	}
	return st.start, true
}

// pidUnder reports whether pid is a descendant of ancestor, walking the
// parent chain.
//
// known is false where the answer cannot be had — the OS does not say, or the
// process is already gone. Callers must read that as "no opinion" and not as
// "no": refusing on an unknown would blank the badge on every platform that
// cannot be asked, which is the opposite of what this check is for.
//
// It exists because a pane id is not a stable identity across tmux servers. Ids
// restart at %0 when a server does, so a status file written by a previous
// server can name a pane that now belongs to somebody else — measured, a
// three-day-old session recorded `dimont-onboarding:@0.%0` and the current
// server's %0 was `my-mux`, so the ghost took the live session's row. The pane
// still matches; what does not match is the process living in it.
func pidUnder(pid, ancestor int) (under, known bool) {
	if pid <= 0 || ancestor <= 0 {
		return false, false
	}
	if pid == ancestor {
		return true, true
	}
	// Bounded: a pane's process tree is shallow, and an unbounded walk on a
	// corrupt process table would hang the 500ms refresh.
	for i := 0; i < 32; i++ {
		st, ok := procStatus(pid)
		if !ok {
			return false, false // cannot be asked, or the process went away mid-walk
		}
		ppid := st.ppid
		if ppid <= 1 {
			return false, true // reached init without meeting the ancestor
		}
		if ppid == ancestor {
			return true, true
		}
		pid = ppid
	}
	return false, false
}

// procHasChildren reports whether pid has any child process — for a shell,
// whether someone is running something in it.
//
// Unknown reads as true. The one caller kills panes it takes for abandoned,
// and "could not tell" must land on the side that keeps the user's work.
func procHasChildren(pid int) bool {
	kids, ok := procChildren(pid)
	if !ok {
		return true
	}
	return len(kids) > 0
}
