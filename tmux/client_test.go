package tmux

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// live and ghost are the two clients of the incident this feature came from:
// a 237x53 terminal in use, and a 269x69 one left attached overnight.
func live(t time.Time) Client {
	return Client{TTY: "/dev/pts/24", Width: 237, Height: 53, Session: "my-mux", Activity: t}
}
func ghost(t time.Time) Client {
	return Client{TTY: "/dev/pts/22", Width: 269, Height: 69, Session: "ebbt", Activity: t}
}

func TestStaleClientsFindsTheForgottenOne(t *testing.T) {
	now := time.Now()
	got := StaleClients([]Client{live(now), ghost(now.Add(-17 * time.Hour))}, 30*time.Minute, now)
	if len(got) != 1 || got[0].TTY != "/dev/pts/22" {
		t.Fatalf("expected the 17h-idle 269x69 client, got %+v", got)
	}
}

// The newest client is the user, by definition of the only signal there is.
// Detaching it is the one mistake this code must never make.
func TestStaleClientsNeverTakesTheNewest(t *testing.T) {
	now := time.Now()
	// Both idle far past the threshold, so only the newest-rule can save one.
	for _, got := range StaleClients(
		[]Client{live(now.Add(-2 * time.Hour)), ghost(now.Add(-17 * time.Hour))},
		30*time.Minute, now) {
		if got.TTY == "/dev/pts/24" {
			t.Fatal("detached the most recently active client")
		}
	}
}

// The harm is the size difference — that is what makes tmux re-lay out a window
// on every visit. A same-size client costs nothing, so disconnecting one would
// be tidying at the user's expense.
func TestStaleClientsLeavesASameSizedIdlerAlone(t *testing.T) {
	now := time.Now()
	twin := live(now.Add(-17 * time.Hour))
	twin.TTY = "/dev/pts/99"
	if got := StaleClients([]Client{live(now), twin}, 30*time.Minute, now); got != nil {
		t.Fatalf("same size is not a ghost, got %+v", got)
	}
}

func TestStaleClientsLeavesARecentClientAlone(t *testing.T) {
	now := time.Now()
	if got := StaleClients([]Client{live(now), ghost(now.Add(-5 * time.Minute))}, 30*time.Minute, now); got != nil {
		t.Fatalf("5m idle is not forgotten, got %+v", got)
	}
}

// A lone client is the user, however long they have been away from the keyboard.
func TestStaleClientsNeverTouchesTheOnlyClient(t *testing.T) {
	now := time.Now()
	if got := StaleClients([]Client{ghost(now.Add(-99 * time.Hour))}, 30*time.Minute, now); got != nil {
		t.Fatalf("the only client is never a ghost, got %+v", got)
	}
}

// Zero is the off switch and has to reach all the way through: a threshold of
// zero would otherwise make every other client instantly "idle longer than 0".
func TestStaleClientsZeroIdleDisablesIt(t *testing.T) {
	now := time.Now()
	if got := StaleClients([]Client{live(now), ghost(now.Add(-17 * time.Hour))}, 0, now); got != nil {
		t.Fatalf("zero disables, got %+v", got)
	}
}

func TestListClientsParsesTheFormat(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("100|/dev/pts/24|237|53|my-mux|1788490351\n100|/dev/pts/22|269|69|ebbt|1788429498\n"),
			nil, "tmux", "list-clients", "-F", clientListFormat)
		cs, err := ListClients()
		if err != nil {
			t.Fatal(err)
		}
		if len(cs) != 2 {
			t.Fatalf("want 2 clients, got %d", len(cs))
		}
		if cs[0].Size() != "237x53" || cs[0].Session != "my-mux" {
			t.Errorf("first client wrong: %+v", cs[0])
		}
		if !cs[1].Activity.Equal(time.Unix(1788429498, 0)) {
			t.Errorf("activity not parsed: %v", cs[1].Activity)
		}
	})
}

// A half-parsed line would carry a zero Activity, which reads as epoch-old —
// precisely the shape that gets a client disconnected. Dropping it is the only
// safe failure.
func TestListClientsDropsAnUnparseableLine(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("100|/dev/pts/24|237|53|my-mux|1788490351\n100|/dev/pts/9|wide|69|x|nope\n"),
			nil, "tmux", "list-clients", "-F", clientListFormat)
		cs, _ := ListClients()
		if len(cs) != 1 {
			t.Fatalf("want the malformed line dropped, got %+v", cs)
		}
	})
}

// No server is not an error worth a line in anyone's log.
func TestListClientsIsEmptyWithNoServer(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput(nil, errors.New("exit status 1"), "tmux", "list-clients", "-F", clientListFormat)
		cs, err := ListClients()
		if err != nil || cs != nil {
			t.Fatalf("want (nil, nil), got (%+v, %v)", cs, err)
		}
	})
}

func TestDetachTTYNamesItsTarget(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput(nil, nil, "tmux", "detach-client", "-t", "/dev/pts/22")
		if err := DetachTTY("/dev/pts/22"); err != nil {
			t.Fatal(err)
		}
		if len(m.gets) != 1 || !strings.Contains(m.gets[0], "-t /dev/pts/22") {
			t.Fatalf("target not named: %v", m.gets)
		}
	})
}

// Without a target, detach-client disconnects whoever runs it — which from a
// panel is the user. An empty tty must never reach tmux.
func TestDetachTTYRefusesAnEmptyTarget(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		if err := DetachTTY("  "); err == nil {
			t.Fatal("want an error for an empty tty")
		}
		if len(m.gets) != 0 || len(m.runs) != 0 {
			t.Fatalf("nothing should have reached tmux: %v %v", m.gets, m.runs)
		}
	})
}

// Zero is honoured here, unlike MinWindowWidth's, because this switch turns off
// something that disconnects a terminal: "off" has to be reachable.
func TestGhostClientIdleHonoursZero(t *testing.T) {
	withMock(t, func(m *mockRunner) {
		m.OnOutput([]byte("0\n"), nil, "tmux", "show-options", "-gqv", ghostClientIdleOption)
		if got := GhostClientIdle(); got != 0 {
			t.Fatalf("want 0, got %v", got)
		}
	})
}

func TestGhostClientIdleFallsBackOnGarbage(t *testing.T) {
	for _, out := range []string{"", "soon", "-5"} {
		withMock(t, func(m *mockRunner) {
			m.OnOutput([]byte(out+"\n"), nil, "tmux", "show-options", "-gqv", ghostClientIdleOption)
			if got := GhostClientIdle(); got != DefaultGhostClientIdle {
				t.Fatalf("%q: want the default, got %v", out, got)
			}
		})
	}
}

// 자기 단말(VS Code·Windows Terminal)은 크기가 다르고 오래 조용해도 유령이 아니다.
// WT 와 VS Code 가 한 세션에 일부러 다른 크기로 붙어 있는 배치에서, 이 예외가 없으면
// 30분마다 VS Code 터미널이 끊겨 탭이 사라진다(실측).
func TestStaleClientsSpareOwnTerminals(t *testing.T) {
	now := time.Unix(10_000, 0)
	newest := Client{TTY: "/dev/pts/1", Width: 269, Height: 69, Activity: now}
	quietVSCode := Client{TTY: "/dev/pts/2", Width: 174, Height: 50, Activity: now.Add(-2 * time.Hour), Own: true}
	quietPhone := Client{TTY: "/dev/pts/3", Width: 80, Height: 24, Activity: now.Add(-2 * time.Hour)}

	got := StaleClients([]Client{newest, quietVSCode, quietPhone}, 30*time.Minute, now)
	if len(got) != 1 || got[0].TTY != "/dev/pts/3" {
		t.Fatalf("stale = %+v, want only the phone", got)
	}
}

// parseClientLine 이 pid 로 Own 을 채운다 — 판별은 교체 가능한 isOwnClient 로.
func TestParseClientLineMarksOwn(t *testing.T) {
	orig := isOwnClient
	t.Cleanup(func() { isOwnClient = orig })
	isOwnClient = func(pid int) bool { return pid == 200 }

	own, ok := parseClientLine("200|/dev/pts/2|174|50|work|1000")
	other, ok2 := parseClientLine("300|/dev/pts/3|80|24|work|1000")
	if !ok || !ok2 || !own.Own || other.Own {
		t.Fatalf("own=%+v(%v) other=%+v(%v)", own, ok, other, ok2)
	}
}

// 로컬 GUI 터미널에서 붙은 클라이언트는 유령이 아니다. WSL 시절에는 VS Code 와
// Windows Terminal 만 있었지만, 네이티브 Linux 의 WezTerm 은 둘 다 아니라서
// VS Code 에서 30분 일하는 동안 끊겼다(2026-10-14, clients.log 14:38·15:29).
// 다른 기기에서 ssh 로 붙은 것은 sshd 가 터미널 표시를 넘기지 않으므로 여전히 후보다.
func TestHasTerminalEnvRecognisesLocalTerminals(t *testing.T) {
	if _, ok := procEnviron(os.Getpid()); !ok {
		t.Skip("이 OS 에서는 환경을 읽지 않는다 — 판별은 «모름»(false)이다")
	}
	cases := []struct {
		name string
		env  []string
		want bool
	}{
		{"WezTerm", []string{"TERM_PROGRAM=WezTerm", "WEZTERM_PANE=0"}, true},
		{"GNOME Terminal·Ptyxis", []string{"VTE_VERSION=7600"}, true},
		{"kitty", []string{"KITTY_WINDOW_ID=1"}, true},
		{"Alacritty", []string{"ALACRITTY_WINDOW_ID=94"}, true},
		{"Konsole", []string{"KONSOLE_VERSION=240802"}, true},
		{"다른 기기의 ssh", []string{"SSH_CONNECTION=10.0.0.2 5555 10.0.0.1 22", "LANG=ko_KR.UTF-8"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := envSleeper(c.env)
			if err := cmd.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
			waitForExec(t, cmd.Process.Pid, envSleeperComm())
			if got := hasTerminalEnv(cmd.Process.Pid); got != c.want {
				t.Errorf("hasTerminalEnv(%v) = %v, want %v", c.env, got, c.want)
			}
		})
	}
}

// envSleeper 는 환경이 env 뿐인(그리고 자신을 잠들게 하는 표식) 이 시험 바이너리를 잠재운다. /bin/sleep 을 쓰지 않는
// 것은 macOS 가 Apple 서명 바이너리의 환경을 sysctl 에도 ps eww 에도 보이지 않기 때문이다(2026-12-26 실측, macOS 27).
// tmux 클라이언트처럼 직접 깐 프로그램의 환경은 보인다.
func envSleeper(env []string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperEnvSleeper$")
	cmd.Env = append(append([]string{}, env...), envSleeperMarker)
	return cmd
}

const envSleeperMarker = "MUX_TEST_ENV_SLEEPER=1"

// envSleeperComm 은 envSleeper 가 exec 한 뒤의 comm 이다 — 커널이 15바이트(리눅스)·16바이트(macOS)에서 자른다.
func envSleeperComm() string {
	comm := filepath.Base(os.Args[0])
	if len(comm) > 15 {
		comm = comm[:15]
	}
	return comm
}

// TestHelperEnvSleeper 는 시험이 아니라 envSleeper 의 몸이다.
func TestHelperEnvSleeper(t *testing.T) {
	if os.Getenv("MUX_TEST_ENV_SLEEPER") != "1" {
		t.Skip("envSleeper 가 띄울 때만 돈다")
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

// waitForExec waits until pid has exec'd into the named program and its new
// environment is readable. Before exec its environ is still the parent's
// — the test process's own, which may well carry TERM_PROGRAM — and measured
// on Linux, for a moment after comm changes it reads back empty.
func waitForExec(t *testing.T, pid int, comm string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, ok := procStatus(pid)
		env, ok2 := procEnviron(pid)
		if ok && ok2 && strings.HasPrefix(comm, st.comm) && st.comm != "" && bytes.Contains(env, []byte(envSleeperMarker)) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("pid %d never became %q", pid, comm)
}
