//go:build !linux && !darwin

package tmux

// 리눅스도 macOS 도 아닌 OS 에서는 프로세스 정보를 묻지 않는다 — 모든 답이 «모른다» 다. 공통 규칙은 procinfo.go.

func procStatus(int) (procStat, bool)   { return procStat{}, false }
func procChildren(int) ([]int, bool)    { return nil, false }
func procArgv(int) ([]string, bool)     { return nil, false }
func procEnviron(int) ([]byte, bool)    { return nil, false }
func procCwd(int) (string, bool)        { return "", false }
func procExe(int) (string, bool)        { return "", false }
func procStartUnixMs(int) (int64, bool) { return 0, false }
func allPIDs() ([]int, bool)            { return nil, false }
