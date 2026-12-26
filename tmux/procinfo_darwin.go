//go:build darwin

package tmux

import (
	"bytes"
	"encoding/binary"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS 에는 /proc 이 없어 sysctl 과 proc_info 시스템 호출로 묻는다. cgo 없이 된다(릴리스는 CGO_ENABLED=0). 공통
// 규칙은 procinfo.go.
//
// 남의 사용자(root 포함)의 프로세스는 명령줄·환경·폴더를 알려 주지 않는다 — 그때는 리눅스에서 /proc 을 읽지 못한
// 때와 같이 «모른다» 다. 2026-12-26 이 기계(macOS 27, arm64)에서 아래를 모두 확인했다: kern.proc.pid 의 시작 시각을
// UTC lstart 꼴로 쓴 값이 Claude 상태 파일의 procStart 와 글자까지 같았고, kern.procargs2 와 proc_info 의 cwd 는
// 자기 프로세스에 답하고 pid 1(launchd)에는 EINVAL·EPERM 이었다.

const (
	// sZomb 는 kinfo_proc 의 p_stat 에서 좀비다(<sys/proc.h> SZOMB).
	sZomb = 5

	// proc_info 시스템 호출(<sys/proc_info.h>, libproc 의 proc_pidinfo·proc_listpids 가 부르는 것)의 값들.
	procInfoCallListPIDs   = 1
	procInfoCallPIDInfo    = 2
	procPPIDOnly           = 6
	procPIDVnodePathInfo   = 9
	vnodeInfoSize          = 152  // struct vnode_info
	maxPathLen             = 1024 // MAXPATHLEN
	vnodePathInfoSize      = 2 * (vnodeInfoSize + maxPathLen)
	maxChildrenPerListCall = 4096
)

func kinfo(pid int) (*unix.KinfoProc, bool) {
	if pid <= 0 {
		return nil, false
	}
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return nil, false
	}
	return k, true
}

func procStatus(pid int) (procStat, bool) {
	k, ok := kinfo(pid)
	if !ok {
		return procStat{}, false
	}
	comm := k.Proc.P_comm[:]
	if i := bytes.IndexByte(comm, 0); i >= 0 {
		comm = comm[:i]
	}
	st := procStat{
		ppid:   int(k.Eproc.Ppid),
		zombie: k.Proc.P_stat == sZomb,
		start:  time.Unix(k.Proc.P_starttime.Sec, 0).UTC().Format(darwinStartLayout),
		comm:   string(comm),
	}
	// macOS 의 tmux 는 서버도 클라이언트도 comm 이 «tmux» 다(이 기계 실측: 서버 pid 1576 과 attach 한 클라이언트
	// pid 1471 이 둘 다). 서버는 데몬이 되며 launchd(pid 1)의 자식이 되고, 클라이언트는 그것을 띄운 셸의 자식이다.
	// 그래서 부모가 1 인 «tmux» 만 서버로 적는다 — 위쪽 코드는 리눅스와 같은 이름 하나만 본다.
	if st.comm == "tmux" && st.ppid == 1 {
		st.comm = tmuxServerComm
	}
	return st, true
}

// procChildren 은 proc_listpids(PROC_PPID_ONLY) 다.
func procChildren(pid int) ([]int, bool) {
	if pid <= 0 {
		return nil, false
	}
	if _, ok := kinfo(pid); !ok {
		return nil, false
	}
	buf := make([]int32, maxChildrenPerListCall)
	n, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, procInfoCallListPIDs, procPPIDOnly, uintptr(pid), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*4))
	if errno != 0 || int(n) > len(buf)*4 {
		return nil, false
	}
	var kids []int
	for _, c := range buf[:int(n)/4] {
		if c > 0 {
			kids = append(kids, int(c))
		}
	}
	return kids, true
}

// procArgs 는 kern.procargs2 를 읽는다. 꼴은 «argc(int32) · 실행 파일 경로 · NUL 채움 · argv[argc] · 환경 · 빈 줄 · …» 다.
func procArgs(pid int) (exe string, argv []string, env []string, ok bool) {
	if pid <= 0 {
		return "", nil, nil, false
	}
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil, nil, false
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return "", nil, nil, false
	}
	exe = string(rest[:i])
	rest = rest[i:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	next := func() (string, bool) {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			return "", false
		}
		s := string(rest[:j])
		rest = rest[j+1:]
		return s, true
	}
	for len(argv) < argc {
		s, ok := next()
		if !ok {
			return "", nil, nil, false
		}
		argv = append(argv, s)
	}
	for {
		s, ok := next()
		if !ok || s == "" {
			break
		}
		env = append(env, s)
	}
	return exe, argv, env, true
}

func procArgv(pid int) ([]string, bool) {
	_, argv, _, ok := procArgs(pid)
	return argv, ok
}

func procEnviron(pid int) ([]byte, bool) {
	_, _, env, ok := procArgs(pid)
	if !ok {
		return nil, false
	}
	var b bytes.Buffer
	for _, e := range env {
		b.WriteString(e)
		b.WriteByte(0)
	}
	return b.Bytes(), true
}

// procCwd 는 proc_pidinfo(PROC_PIDVNODEPATHINFO) 의 pvi_cdir.vip_path 다.
func procCwd(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	var buf [vnodePathInfoSize]byte
	n, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, procInfoCallPIDInfo, uintptr(pid), procPIDVnodePathInfo, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 || int(n) != len(buf) {
		return "", false
	}
	path := buf[vnodeInfoSize : vnodeInfoSize+maxPathLen]
	if i := bytes.IndexByte(path, 0); i >= 0 {
		path = path[:i]
	}
	if len(path) == 0 {
		return "", false
	}
	return string(path), true
}

func procExe(pid int) (string, bool) {
	exe, _, _, ok := procArgs(pid)
	return exe, ok && exe != ""
}

func procStartUnixMs(pid int) (int64, bool) {
	k, ok := kinfo(pid)
	if !ok {
		return 0, false
	}
	t := k.Proc.P_starttime
	return t.Sec*1000 + int64(t.Usec)/1000, true
}

func allPIDs() ([]int, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	pids := make([]int, 0, len(procs))
	for _, p := range procs {
		if p.Proc.P_pid > 0 {
			pids = append(pids, int(p.Proc.P_pid))
		}
	}
	return pids, true
}
