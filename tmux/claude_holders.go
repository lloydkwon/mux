package tmux

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// tmux 밖 대화의 Claude 프로세스를 무엇이 쥐고 있는지 부모 사슬로 가린다. 설계 이유는 docs/design/claude-mode.md
// «다른 tmux 서버·herdr 안의 대화는 부모 사슬로 가린다».
//
// 2026-11-29 사용자 서버에서 `mux --claude` 가 대화 다섯을 입양했는데, 다섯 모두 원래 프로세스가 다른 곳에서 살아
// 있었다. 셋은 다른 tmux 서버(/tmp/tmux-1000/default — 쓰는 서버는 TMUX_TMPDIR 아래) 안에 있었다. 상태 파일의
// tmux 칸은 있었지만 그 pane id 가 쓰는 서버에 없어 «tmux 밖» 으로 읽혔다. 둘은 herdr pane 안에 있었는데 herdr 의
// agent list 가 그 둘을 알리지 않았다(ExternalHolds). 그래서 대화 하나를 프로세스 둘이 쥐었다.

const (
	// tmux 서버의 comm 은 revive.go 의 tmuxServerComm(«tmux: server»)을 같이 쓴다. 2026-11-29 3.8 에서 사용자 서버
	// (pid 2082)와 다른 서버(pid 1747499)의 /proc/<pid>/comm 이 둘 다 그 값이었다(tmux-assumptions 23절).

	// herdrComm 은 herdr 서버의 comm 이다(`herdr server`, 0.9.5 실측 — pane 의 셸은 그 자식이다).
	herdrComm = "herdr"
	// herdrHolder 는 herdr 가 쥔 대화의 HeldBy 다 — herdr/holds.go 의 이름과 같다.
	herdrHolder = "herdr"
	// maxAncestry 는 부모 사슬을 따라 올라가는 최대 고리 수다. pidUnder 와 같은 이유로 상한을 둔다 — 망가진
	// /proc 에서 끝없이 돌면 스캔이 멈춘다.
	maxAncestry = 32
)

// procLink 는 부모 사슬의 한 고리다.
type procLink struct {
	pid  int
	comm string
}

// procAncestors 는 pid 의 조상을 가까운 쪽부터 돌려준다(자기 자신은 빼고). nil 은 «모른다» 다 — /proc 이 없거나
// (Linux 가 아님) 프로세스가 이미 없다. 시험은 이것을 바꾼다: 진짜 /proc 을 읽으면 픽스처의 낮은 pid 가 이 기계에
// 실제로 있고, 시험이 사용자의 tmux 안에서 돌면 모든 사슬에 «다른» tmux 서버가 낀다.
var procAncestors = readProcAncestors

// tmuxEnvOf 는 pid 의 TMUX 환경 변수(«소켓,서버 pid,세션»)를 읽는다. 다른 서버의 이름을 보이는 데만 쓴다.
var tmuxEnvOf = func(pid int) string { return procEnvValue(pid, "TMUX") }

// readProcAncestors 는 /proc/<pid>/stat 의 ppid 를 따라 올라가며 조상마다 comm 을 읽는다. comm 은 같은 stat 줄의
// 둘째 칸에서 읽는다 — /proc/<pid>/comm 과 같은 값(커널의 task comm, 15바이트까지)이라 고리마다 파일 하나로 끝난다.
// 첫 읽기부터 실패하면 nil(모른다), 중간에 실패하면(조상이 그 사이 끝남) 읽은 데까지다. pid 1 은 읽지 않는다.
func readProcAncestors(pid int) []procLink {
	if pid <= 0 {
		return nil
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	_, ppid, ok := parseStatLink(data)
	if !ok {
		return nil
	}
	chain := []procLink{}
	for i := 0; i < maxAncestry && ppid > 1; i++ {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(ppid) + "/stat")
		if err != nil {
			break
		}
		comm, next, ok := parseStatLink(data)
		if !ok {
			break
		}
		chain = append(chain, procLink{pid: ppid, comm: comm})
		ppid = next
	}
	return chain
}

// parseStatLink 는 /proc/<pid>/stat 한 줄에서 comm(둘째 칸)과 ppid(넷째 칸)를 읽는다. comm 은 괄호에 싸여 있고
// 공백·괄호를 품을 수 있으므로(«tmux: server») 첫 «(» 와 마지막 «)» 사이가 comm 이다(readProcStat 과 같은 규칙).
func parseStatLink(data []byte) (comm string, ppid int, ok bool) {
	open := bytes.IndexByte(data, '(')
	end := bytes.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return "", 0, false
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, false
	}
	return string(data[open+1 : end]), ppid, true
}

// chainHolder 는 부모 사슬에서 가장 가까운 «쥔 쪽» 을 이름으로 돌려준다. 빈 값이면 아무도 쥐지 않았다.
//
//   - tmux 서버인데 쓰는 서버가 아니면 → 다른 tmux 서버(serverLabel). 쓰는 서버면 거기서 멈춘다 — mux 가 닿는
//     서버이고, 그 위(그 서버를 띄운 herdr pane 따위)는 이 대화를 쥐지 않는다.
//   - herdr → herdr.
//
// ownServer 는 쓰는 서버의 pid 이고, 사슬에 tmux 서버가 있을 때만 부른다(시험이 한 번 이하를 단언한다). 0 은
// 모른다는 뜻이라 어느 tmux 서버든 다른 서버다 — 놓치면 같은 id 를 두 프로세스가 잡고, 잘못 막으면 Enter 한 번이
// 거절될 뿐이다.
func chainHolder(chain []procLink, ownServer func() int, serverLabel func(server int) string) string {
	for _, l := range chain {
		switch l.comm {
		case tmuxServerComm:
			if own := ownServer(); own > 0 && l.pid == own {
				return ""
			}
			return serverLabel(l.pid)
		case herdrComm:
			return herdrHolder
		}
	}
	return ""
}

// foreignServerLabel 은 다른 tmux 서버의 HeldBy 다 — 미리보기와 상태 줄에 그대로 보인다. 소켓 경로는 그 대화의
// 프로세스가 물려받은 TMUX 에서 읽는데, pid 칸이 사슬에서 찾은 서버와 같을 때만 믿는다(아니면 낡은 값일 수 있다).
// 못 읽으면 서버의 pid 로 말한다.
func foreignServerLabel(pid, server int) string {
	if socket, serverPID, ok := parseTmuxEnv(tmuxEnvOf(pid)); ok && serverPID == server {
		return "another tmux server (" + socket + ")"
	}
	return fmt.Sprintf("another tmux server (pid %d)", server)
}

// parseTmuxEnv 는 TMUX 환경 변수(«소켓,서버 pid,세션 번호»)를 나눈다. 소켓 경로에 쉼표가 있을 수 있어 뒤에서부터
// 자른다.
func parseTmuxEnv(v string) (socket string, serverPID int, ok bool) {
	rest, _, found := cutLast(v, ",")
	if !found {
		return "", 0, false
	}
	socket, pidStr, found := cutLast(rest, ",")
	if !found || socket == "" {
		return "", 0, false
	}
	serverPID, err := strconv.Atoi(pidStr)
	if err != nil || serverPID <= 0 {
		return "", 0, false
	}
	return socket, serverPID, true
}

func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// ownTmuxServerPID 는 쓰는 tmux 서버의 pid 다(`display-message -p '#{pid}'`). 못 읽으면 0 — 서버가 없거나 답하지
// 않는다. 그때 사슬의 tmux 서버는 모두 «다른 서버» 로 읽힌다(chainHolder).
func ownTmuxServerPID() int {
	out, err := runner.Output("tmux", "display-message", "-p", "#{pid}")
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// outsideHolders 는 스캔 한 번 동안 쓰는 판정기를 만든다. 쓰는 서버의 pid 는 사슬에 tmux 서버가 처음 보일 때 한 번만
// 묻는다 — 스캔은 claudeRunTTL(1초) 뒤에 있고, tmux 밖 대화가 없거나 그 사슬에 tmux 서버가 없으면 묻지 않는다.
func outsideHolders() func(pid int) string {
	own, asked := 0, false
	ownServer := func() int {
		if !asked {
			own, asked = ownTmuxServerPID(), true
		}
		return own
	}
	return func(pid int) string {
		return chainHolder(procAncestors(pid), ownServer, func(server int) string {
			return foreignServerLabel(pid, server)
		})
	}
}
