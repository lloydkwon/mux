package tmux

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestReadProcStartSelf(t *testing.T) {
	start, ok := readProcStart(os.Getpid())
	if !ok {
		t.Skip("no /proc on this platform")
	}
	if start == "" {
		t.Fatal("expected non-empty starttime")
	}
	// Linux 는 /proc 의 틱(숫자만), macOS 는 UTC lstart 꼴 — Claude Code 가 procStart 에 적는 꼴 그대로다.
	if _, err := time.Parse(darwinStartLayout, start); err == nil {
		return
	}
	for _, r := range start {
		if r < '0' || r > '9' {
			t.Fatalf("expected all-digit starttime or an lstart, got %q", start)
		}
	}
}

// otherStart 는 start 와 꼴은 같고 다른 프로세스를 가리키는 시작 시각이다.
func otherStart(start string) string {
	if ts, err := time.ParseInLocation(darwinStartLayout, start, time.UTC); err == nil {
		return ts.Add(-time.Hour * 49).Format(darwinStartLayout)
	}
	return "999999999"
}

// macOS 의 procStart 는 사람이 읽는 글이다. 같은 순간이면 빈칸 수나 시간대가 달라도 같은 프로세스이고, 다른 순간이면
// 다른 프로세스다. 읽을 수 없는 꼴(다른 로캘)은 대조하지 않는다 — 살아 있는 Claude 를 죽었다고 하지 않는다.
func TestSameProcStart(t *testing.T) {
	live := "Sun Dec  6 12:32:02 2026"
	local := time.Date(2026, 12, 6, 12, 32, 2, 0, time.UTC).In(time.Local).Format(darwinStartLayout)
	for _, tc := range []struct {
		recorded, live string
		want           bool
	}{
		{"12345", "12345", true},
		{"12345", "12346", false},
		{live, live, true},
		{"Sun Dec 6 12:32:02 2026", live, true},
		{local, live, true},
		{"Sun Dec  6 12:32:03 2026", live, false},
		{"Sat Dec  5 12:32:02 2026", live, false},
		{"일 12 6 12:32:02 2026", live, true},
	} {
		if got := sameProcStart(tc.recorded, tc.live); got != tc.want {
			t.Errorf("sameProcStart(%q, %q) = %v, want %v", tc.recorded, tc.live, got, tc.want)
		}
	}
}

func TestReadProcStartMissingPID(t *testing.T) {
	if _, ok := readProcStart(0x7FFFFFFF); ok {
		t.Error("expected ok=false for a pid that cannot exist")
	}
}

func TestProcessAliveSelf(t *testing.T) {
	pid := os.Getpid()

	if !processAlive(pid, "") {
		t.Error("expected own process to be alive with no procStart")
	}

	start, ok := readProcStart(pid)
	if !ok {
		t.Skip("no /proc — start-time comparison not exercised")
	}
	if !processAlive(pid, start) {
		t.Error("expected own process to be alive with matching procStart")
	}
	if processAlive(pid, otherStart(start)) {
		t.Error("expected mismatched procStart to be treated as a reused pid")
	}
}

func TestProcessAliveRejectsDeadPIDs(t *testing.T) {
	for _, pid := range []int{0, -1, 0x7FFFFFFF} {
		if processAlive(pid, "") {
			t.Errorf("expected pid %d to be reported dead", pid)
		}
	}
}

// 끝났는데 부모가 아직 거두지 않은 프로세스(좀비)는 signal 0 을 받고 프로세스 표에도 시작 시각째 남아 있다. PID 1 이 고아를 거두지
// 않는 컨테이너에서는 영영 남는다.
func TestProcessAliveRejectsZombies(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	pid := cmd.Process.Pid
	start, ok := readProcStart(pid)
	if !ok {
		t.Skip("no /proc on this platform")
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		st, ok := procStatus(pid)
		if !ok {
			t.Fatal("좀비의 상태를 읽지 못했다")
		}
		if st.zombie {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("좀비가 되지 않았다: %+v", st)
		}
	}
	if processAlive(pid, "") || processAlive(pid, start) {
		t.Error("좀비를 살아 있다고 봤다")
	}
}
