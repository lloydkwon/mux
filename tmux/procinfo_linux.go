//go:build linux

package tmux

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// 리눅스의 프로세스 정보는 /proc 에서 읽는다. 공통 규칙은 procinfo.go.

// userHZ 는 /proc/<pid>/stat 의 시각 단위다. 리눅스는 사용자 공간에 늘 100 으로 보인다(USER_HZ).
const userHZ = 100

// procStatus 는 /proc/<pid>/stat 을 읽는다(parseProcStat).
func procStatus(pid int) (procStat, bool) {
	if pid <= 0 {
		return procStat{}, false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return procStat{}, false
	}
	return parseProcStat(data)
}

// procChildren 는 /proc/<pid>/task/<pid>/children 이다.
func procChildren(pid int) ([]int, bool) {
	if pid <= 0 {
		return nil, false
	}
	p := strconv.Itoa(pid)
	data, err := os.ReadFile("/proc/" + p + "/task/" + p + "/children")
	if err != nil {
		return nil, false
	}
	var kids []int
	for _, f := range strings.Fields(string(data)) {
		if n, err := strconv.Atoi(f); err == nil {
			kids = append(kids, n)
		}
	}
	return kids, true
}

func procArgv(pid int) ([]string, bool) {
	if pid <= 0 {
		return nil, false
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil, false
	}
	return splitNUL(raw), true
}

func procEnviron(pid int) ([]byte, bool) {
	if pid <= 0 {
		return nil, false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, false
	}
	return data, true
}

func procCwd(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	cwd, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	return cwd, err == nil
}

// procExe 는 /proc 의 exe 이고, 업그레이드로 지워진 파일이면 « (deleted)» 를 뗀다.
func procExe(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(exe, " (deleted)"), true
}

// procStartUnixMs 는 부팅 시각(초 단위)에 틱을 더한 값이라 1초까지 어긋난다.
func procStartUnixMs(pid int) (int64, bool) {
	st, ok := procStatus(pid)
	if !ok {
		return 0, false
	}
	boot, ok := bootTimeMs()
	if !ok {
		return 0, false
	}
	ticks, err := strconv.ParseInt(st.start, 10, 64)
	if err != nil {
		return 0, false
	}
	return boot + ticks*1000/userHZ, true
}

// bootTimeMs 는 부팅 시각(Unix ms)이다 — /proc/stat 의 btime.
func bootTimeMs() (int64, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(line, []byte("btime ")); ok {
			s, err := strconv.ParseInt(strings.TrimSpace(string(rest)), 10, 64)
			return s * 1000, err == nil
		}
	}
	return 0, false
}

func allPIDs() ([]int, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	var pids []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids, true
}
