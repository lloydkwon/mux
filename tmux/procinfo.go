package tmux

import (
	"bytes"
	"strconv"
	"strings"
	"time"
)

// 프로세스 정보를 OS 에 묻는 기본 함수들의 공통 부분이다. 묻는 일은 OS 마다 다른 파일이 한다:
//
//   - procinfo_linux.go  — /proc
//   - procinfo_darwin.go — sysctl(kern.proc.pid·kern.procargs2)와 proc_info 시스템 호출, cgo 없이
//   - procinfo_other.go  — 그 밖의 OS. 모든 답이 «모른다» 다
//
// 각 파일은 같은 이름의 함수를 둔다. 답하지 못하면(프로세스가 없거나, 남의 프로세스거나, OS 가 알려 주지 않으면) ok 가
// false 이고, 부르는 쪽은 그것을 «아니다» 가 아니라 «모른다» 로 읽는다 — 그 규칙은 proc.go 의 각 함수 주석에 있다.
//
//	procStatus(pid int) (procStat, bool)       부모·좀비 여부·시작 시각·comm
//	procChildren(pid int) ([]int, bool)        자식 pid
//	procArgv(pid int) ([]string, bool)         명령줄
//	procEnviron(pid int) ([]byte, bool)        환경(NUL 로 나뉜 «이름=값», /proc/<pid>/environ 꼴)
//	procCwd(pid int) (string, bool)            지금 폴더
//	procExe(pid int) (string, bool)            실행 파일
//	procStartUnixMs(pid int) (int64, bool)     시작 시각(Unix ms)
//	allPIDs() ([]int, bool)                    살아 있는 모든 pid

// procStat 은 프로세스 하나의 상태다.
type procStat struct {
	ppid   int
	zombie bool
	// start 는 Claude Code 가 상태 파일의 procStart 에 적는 꼴 그대로다 — 리눅스는 /proc/<pid>/stat 의 22번째 칸(부팅
	// 뒤의 틱), macOS 는 `TZ=UTC ps -o lstart=` 꼴(«Sat Dec 26 12:32:02 2026», 2026-12-26 이 기계 실측: Claude
	// 2.1.358 의 상태 파일 셋이 모두 그 프로세스의 UTC lstart 와 같았다). 같은 프로세스면 같은 값이라 PID 재사용을 가린다.
	start string
	// comm 은 커널이 아는 프로세스 이름이다. tmux 서버는 OS 와 상관없이 tmuxServerComm 으로 맞춘다 — 리눅스는 tmux 가
	// 스스로 «tmux: server» 로 바꾸고, macOS 는 서버도 클라이언트도 «tmux» 라 procinfo_darwin.go 가 가려서 바꿔 적는다.
	comm string
}

// darwinStartLayout 은 macOS 의 procStart 꼴이다(ps 의 lstart, C 로캘). %e 처럼 한 자리 날은 빈칸으로 채운다.
const darwinStartLayout = "Mon Jan _2 15:04:05 2006"

// sameProcStart 는 상태 파일에 적힌 procStart(recorded)가 지금 그 pid 의 시작 시각(live)과 같은 프로세스를 가리키는지다.
//
// 리눅스의 틱은 글자 그대로 같아야 한다. macOS 의 lstart 는 사람이 읽는 글이라 꼴이 조금 달라도 같은 순간이면 같다고
// 본다 — 빈칸 수가 다르거나, 적은 쪽이 UTC 가 아니라 지역 시각으로 적었어도. 그 꼴로 읽히지 않는 글(다른 로캘의 ps 가
// 적은 것)은 대조할 수 없으니 같다고 본다: 이 대조의 몫은 재사용된 pid 를 가리는 것이고, 모르는 꼴 때문에 살아 있는
// Claude 를 죽었다고 하면 행이 통째로 사라진다.
func sameProcStart(recorded, live string) bool {
	if recorded == live {
		return true
	}
	if strings.Join(strings.Fields(recorded), " ") == strings.Join(strings.Fields(live), " ") {
		return true
	}
	liveT, err := time.ParseInLocation(darwinStartLayout, live, time.UTC)
	if err != nil {
		return false // 리눅스의 틱이 다르다
	}
	norm := strings.Join(strings.Fields(recorded), " ")
	recUTC, err := time.ParseInLocation(darwinStartLayout, norm, time.UTC)
	if err != nil {
		return true // 읽을 수 없는 꼴 — 대조하지 않는다
	}
	if recUTC.Equal(liveT) {
		return true
	}
	recLocal, err := time.ParseInLocation(darwinStartLayout, norm, time.Local)
	return err == nil && recLocal.Equal(liveT)
}

// splitNUL 은 NUL 로 나뉜 글(/proc 의 cmdline·environ 꼴)을 조각으로 나눈다. 끝의 NUL 은 빈 조각을 만들지 않는다.
func splitNUL(data []byte) []string {
	data = bytes.TrimRight(data, "\x00")
	if len(data) == 0 {
		return nil
	}
	return strings.Split(string(data), "\x00")
}

// parseProcStat 은 리눅스 /proc/<pid>/stat 한 줄을 읽는다. comm(둘째 칸)은 공백·괄호를 품을 수 있으므로(«tmux: server»)
// 첫 «(» 와 마지막 «)» 사이이고, 칸은 마지막 «)» 뒤부터 센다 — 셋째 칸(상태)이 0번, 넷째(ppid)가 1번, 22번째
// (starttime)가 19번이다. 어느 OS 에서나 컴파일되는 것은 시험이 macOS 에서도 이 규칙을 보게 하려는 것이다.
func parseProcStat(data []byte) (procStat, bool) {
	open := bytes.IndexByte(data, '(')
	end := bytes.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return procStat{}, false
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return procStat{}, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return procStat{}, false
	}
	return procStat{
		ppid:   ppid,
		zombie: fields[0] == "Z",
		start:  fields[19],
		comm:   string(data[open+1 : end]),
	}, true
}
