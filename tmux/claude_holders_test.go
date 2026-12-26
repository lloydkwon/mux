package tmux

import (
	"os"
	"runtime"
	"testing"
)

// /proc/<pid>/stat 의 둘째 칸(comm)은 괄호에 싸여 있고 공백·괄호를 품을 수 있다 — tmux 서버의 comm 이 곧
// «tmux: server» 다(2026-11-29 실측). 마지막 «)» 뒤가 셋째 칸(상태), 넷째 칸이 ppid, 22번째가 시작 시각이다.
func TestParseProcStatReadsCommParentAndStart(t *testing.T) {
	const tail = " 0 -1 4194624 0 0 0 0 0 0 0 0 20 0 1 0 98765 0 0"
	for _, tc := range []struct {
		stat   string
		comm   string
		ppid   int
		start  string
		zombie bool
		ok     bool
	}{
		{stat: "1747499 (tmux: server) S 1989 1747499 1747499" + tail, comm: "tmux: server", ppid: 1989, start: "98765", ok: true},
		{stat: "314038 (herdr) S 1989 314038 314038" + tail, comm: "herdr", ppid: 1989, start: "98765", ok: true},
		{stat: "42 (a) (b)) Z 7 42 42" + tail, comm: "a) (b)", ppid: 7, start: "98765", zombie: true, ok: true},
		{stat: "42 no-parens S 7" + tail, ok: false},
		{stat: "42 (x) S 7 42 42 0", ok: false},
		{stat: "", ok: false},
	} {
		st, ok := parseProcStat([]byte(tc.stat))
		if st.comm != tc.comm || st.ppid != tc.ppid || st.start != tc.start || st.zombie != tc.zombie || ok != tc.ok {
			t.Errorf("parseProcStat(%q) = %+v %v, want %q %d %q %v %v", tc.stat, st, ok, tc.comm, tc.ppid, tc.start, tc.zombie, tc.ok)
		}
	}
}

// 부모 사슬에서 가장 가까운 쥔 쪽을 고른다. 쓰는 tmux 서버는 쥔 쪽이 아니고, 그 위는 보지 않는다. 사슬을 모르면
// (Linux 가 아님, 프로세스가 사라짐) 아무도 쥐지 않은 것이다 — 지금까지의 동작이다.
func TestChainHolderNamesTheNearestHolder(t *testing.T) {
	const own = 2082
	label := func(server int) string {
		if server == 1747499 {
			return "another tmux server (/tmp/tmux-1000/default)"
		}
		return "another tmux server (pid ?)"
	}
	link := func(pid int, comm string) procLink { return procLink{pid: pid, comm: comm} }
	for _, tc := range []struct {
		name  string
		chain []procLink
		own   int
		want  string
	}{
		{name: "맨 터미널", chain: []procLink{link(10, "zsh"), link(9, "sshd"), link(1989, "systemd")}, own: own},
		{name: "쓰는 tmux 서버", chain: []procLink{link(10, "zsh"), link(own, tmuxServerComm), link(1989, "systemd")}, own: own},
		{name: "다른 tmux 서버", chain: []procLink{link(1749086, "zsh"), link(1747499, tmuxServerComm), link(1989, "systemd")}, own: own,
			want: "another tmux server (/tmp/tmux-1000/default)"},
		{name: "쓰는 서버를 모르면 어느 tmux 서버든 다른 서버다", chain: []procLink{link(10, "zsh"), link(own, tmuxServerComm)}, own: 0,
			want: "another tmux server (pid ?)"},
		{name: "herdr", chain: []procLink{link(416132, "zsh"), link(314038, herdrComm), link(1989, "systemd")}, own: own, want: "herdr"},
		{name: "가까운 쪽이 이긴다", chain: []procLink{link(10, "zsh"), link(1747499, tmuxServerComm), link(314038, herdrComm)}, own: own,
			want: "another tmux server (/tmp/tmux-1000/default)"},
		{name: "쓰는 서버 위의 herdr 는 보지 않는다", chain: []procLink{link(10, "zsh"), link(own, tmuxServerComm), link(314038, herdrComm)}, own: own},
		{name: "사슬을 모른다", chain: nil, own: own},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			ownServer := func() int { asked++; return tc.own }
			if got := chainHolder(tc.chain, ownServer, label); got != tc.want {
				t.Errorf("chainHolder = %q, want %q", got, tc.want)
			}
			if asked > 1 {
				t.Errorf("asked for the own server %d times, want at most once", asked)
			}
		})
	}
}

// 다른 서버의 이름은 그 pane 에서 도는 프로세스의 TMUX(«소켓,서버 pid,세션»)에서 읽는다. pid 칸이 사슬에서 찾은
// 서버와 같을 때만 그 소켓을 믿는다 — 아니면 물려받은 낡은 값일 수 있다.
func TestForeignServerLabelTrustsTMUXOnlyForThatServer(t *testing.T) {
	old := tmuxEnvOf
	defer func() { tmuxEnvOf = old }()
	for _, tc := range []struct{ env, want string }{
		{env: "/tmp/tmux-1000/default,1747499,3", want: "another tmux server (/tmp/tmux-1000/default)"},
		{env: "/tmp/tmux-1000/default,999,3", want: "another tmux server (pid 1747499)"},
		{env: "", want: "another tmux server (pid 1747499)"},
		{env: "garbage", want: "another tmux server (pid 1747499)"},
	} {
		tmuxEnvOf = func(int) string { return tc.env }
		if got := foreignServerLabel(1756628, 1747499); got != tc.want {
			t.Errorf("TMUX=%q: label = %q, want %q", tc.env, got, tc.want)
		}
	}
}

// 진짜 프로세스 표로 이 시험 프로세스의 사슬을 읽는다 — 첫 고리는 부모이고, 자기 자신은 들지 않는다.
func TestReadProcAncestorsWalksTheRealParentChain(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("부모 사슬은 Linux(/proc)와 macOS(sysctl)에서만 읽는다")
	}
	chain := readProcAncestors(os.Getpid())
	if len(chain) == 0 {
		t.Fatal("no ancestors read for this process")
	}
	if chain[0].pid != os.Getppid() || chain[0].comm == "" {
		t.Errorf("first link = %+v, want the parent pid %d with its comm", chain[0], os.Getppid())
	}
	for _, l := range chain {
		if l.pid == os.Getpid() {
			t.Errorf("the chain holds the process itself: %+v", chain)
		}
	}
	if got := readProcAncestors(0); got != nil {
		t.Errorf("pid 0 chain = %+v, want nil (unknown)", got)
	}
}

// 2026-11-29 사용자 서버에서 본 것: `mux --claude` 가 대화 다섯을 입양했는데, 셋은 다른 tmux 서버
// (/tmp/tmux-1000/default) 안에, 둘은 herdr pane 안에 살아 있었다 — 대화 하나를 프로세스 둘이 쥐었다. 부모 사슬에
// 그 둘이 있으면 입양하지 않고, 목록에는 남기고, 무엇이 쥐었는지 HeldBy 가 말한다. 맨 터미널과 쓰는 서버 안의 것은
// 지금 그대로다.
func TestAdoptableRunsSkipsConversationsInAnotherTmuxServerOrHerdr(t *testing.T) {
	t.Setenv("AO_DATA_DIR", "")
	files := map[string]string{
		"other.json": runFile(11, "sid-other", "/w/mux", "idle", "in-other-server", "mux:@0.%3", 1000, 2000),
		"herdr.json": runFile(12, "sid-herdr", "/w/loop", "idle", "in-herdr", "", 1000, 3000),
		"bare.json":  runFile(13, "sid-bare", "/w/bare", "idle", "bare-terminal", "", 1000, 4000),
		"own.json":   runFile(14, "sid-own", "/w/own", "idle", "own-unlisted", "", 1000, 5000),
	}
	chains := map[int][]procLink{
		11: {{pid: 1749086, comm: "zsh"}, {pid: 1747499, comm: tmuxServerComm}, {pid: 1989, comm: "systemd"}},
		12: {{pid: 416132, comm: "zsh"}, {pid: 314038, comm: herdrComm}, {pid: 1989, comm: "systemd"}},
		13: {{pid: 50, comm: "zsh"}, {pid: 49, comm: "sshd"}},
		14: {{pid: 60, comm: "zsh"}, {pid: 2082, comm: tmuxServerComm}},
	}
	// 쓰는 서버의 pane 목록은 읽힌다 — 다른 서버의 대화가 적은 pane id(%3)는 거기 없다. 목록을 못 읽으면 스캔은
	// 기록된 세션 이름으로 물러서므로(claudeSessionName) 그 대화가 tmux 안으로 읽힌다.
	withClaudePanes(t, files, "%0 999 main\n", func() {
		m := runner.(*mockRunner)
		m.OnOutput([]byte("2082\n"), nil, "tmux", "display-message", "-p", "#{pid}")
		procAncestors = func(pid int) []procLink { return chains[pid] }
		tmuxEnvOf = func(pid int) string {
			if pid == 11 {
				return "/tmp/tmux-1000/default,1747499,3"
			}
			return ""
		}
		resetClaudeRunCache()

		runs := ClaudeSessions()
		if len(runs) != 4 {
			t.Fatalf("runs = %d, want all four listed", len(runs))
		}
		want := map[string]string{
			"in-other-server": "another tmux server (/tmp/tmux-1000/default)",
			"in-herdr":        "herdr",
			"bare-terminal":   "",
			"own-unlisted":    "",
		}
		for name, by := range want {
			r, ok := runNamed(runs, name)
			if !ok {
				t.Fatalf("no row %q in %+v", name, runs)
			}
			if r.HeldBy != by || r.HeldUnsure {
				t.Errorf("%s: HeldBy=%q HeldUnsure=%v, want %q", name, r.HeldBy, r.HeldUnsure, by)
			}
		}
		var adopted []string
		for _, r := range AdoptableRuns(runs) {
			adopted = append(adopted, r.Session.Name)
		}
		if len(adopted) != 2 {
			t.Errorf("adoptable = %v, want only bare-terminal and own-unlisted", adopted)
		}
		// 쓰는 서버의 pid 는 스캔에 한 번만 묻는다.
		asked := 0
		for _, g := range m.gets {
			if g == "tmux display-message -p #{pid}" {
				asked++
			}
		}
		if asked != 1 {
			t.Errorf("asked tmux for its pid %d times in one scan, want 1", asked)
		}
	})
}

// 부모 사슬은 아무도 답하지 않은 곳에서만 답한다. herdr 가 분명히 쥐었다고 답한 대화는 그대로 두고, tmux 안의
// 대화는 사슬을 읽지 않는다. herdr 를 읽지 못해 «쥐었다고 본» 대화(HeldUnsure)는 사슬이 herdr 를 찾으면 분명한
// 답이 된다.
func TestChainAnswersOnlyWhereNothingElseHas(t *testing.T) {
	t.Setenv("AO_DATA_DIR", "")
	files := map[string]string{
		"free.json":  runFile(21, "sid-free", "/w/a", "idle", "free", "", 1000, 2000),
		"herdr.json": runFile(22, "sid-said", "/w/b", "idle", "herdr-said", "", 1000, 3000),
		"tmux.json":  runFile(23, "sid-tmux", "/w/c", "idle", "in-own-tmux", "sess:@0.%0", 1000, 4000),
	}
	inOther := []procLink{{pid: 70, comm: "zsh"}, {pid: 1747499, comm: tmuxServerComm}}
	withClaudePanes(t, files, "%0 23 sess\n", func() {
		var walked []int
		procAncestors = func(pid int) []procLink { walked = append(walked, pid); return inOther }
		SetExternalHolds(func() ExternalHolds {
			return ExternalHolds{By: "herdr", IDs: map[string]bool{"sid-said": true}, Unknown: false}
		})
		defer SetExternalHolds(nil)

		runs := ClaudeSessions()
		said, _ := runNamed(runs, "herdr-said")
		if said.HeldBy != "herdr" {
			t.Errorf("herdr-said: HeldBy = %q, want herdr's own answer kept", said.HeldBy)
		}
		free, _ := runNamed(runs, "free")
		if free.HeldBy != "another tmux server (pid 1747499)" {
			t.Errorf("free: HeldBy = %q, want the chain's answer", free.HeldBy)
		}
		for _, pid := range walked {
			if pid == 23 || pid == 22 {
				t.Errorf("walked the chain of pid %d, which is in tmux or already held", pid)
			}
		}
	})

	withClaudeSessions(t, map[string]string{"u.json": runFile(31, "sid-u", "/w/u", "idle", "u", "", 1000, 2000)}, nil, func() {
		procAncestors = func(int) []procLink { return []procLink{{pid: 314038, comm: herdrComm}} }
		SetExternalHolds(func() ExternalHolds { return ExternalHolds{By: "herdr", Unknown: true} })
		defer SetExternalHolds(nil)
		r := ClaudeSessions()[0]
		if r.HeldBy != "herdr" || r.HeldUnsure {
			t.Errorf("HeldBy=%q HeldUnsure=%v, want a sure herdr from the chain", r.HeldBy, r.HeldUnsure)
		}
	})
}

// 한 대화(같은 id)를 tmux 밖 프로세스 둘이 쥐면 행은 하나다(preferRun). 그 가운데 하나라도 다른 서버·herdr 안에
// 살아 있으면 그 행은 쥔 것이다 — 남은 쪽이 맨 터미널이어도 입양하면 셋째 프로세스가 된다. 쓰는 서버 안의 사본이
// 있으면 그 행은 tmux 행이고 Enter 는 그리로 갈 뿐이다.
func TestAHeldCopyHoldsTheWholeConversation(t *testing.T) {
	t.Setenv("AO_DATA_DIR", "")
	for _, newerHeld := range []bool{false, true} {
		heldAt, bareAt := int64(2000), int64(3000)
		if newerHeld {
			heldAt, bareAt = 3000, 2000
		}
		files := map[string]string{
			"held.json": runFile(41, "sid-twice", "/w/x", "idle", "twice", "", 1000, heldAt),
			"bare.json": runFile(42, "sid-twice", "/w/x", "idle", "twice", "", 1000, bareAt),
		}
		withClaudePanes(t, files, "%0 999 main\n", func() {
			procAncestors = func(pid int) []procLink {
				if pid == 41 {
					return []procLink{{pid: 314038, comm: herdrComm}}
				}
				return []procLink{{pid: 50, comm: "zsh"}}
			}
			runs := ClaudeSessions()
			if len(runs) != 1 {
				t.Fatalf("newerHeld=%v: runs = %d, want one row for one conversation", newerHeld, len(runs))
			}
			if runs[0].HeldBy != "herdr" {
				t.Errorf("newerHeld=%v: HeldBy = %q, want herdr (one copy lives in herdr)", newerHeld, runs[0].HeldBy)
			}
			if got := AdoptableRuns(runs); len(got) != 0 {
				t.Errorf("newerHeld=%v: adoptable = %d, want none", newerHeld, len(got))
			}
		})
	}
}
