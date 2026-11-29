package tmux

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// AO(Agent Orchestrator)가 관리하는 대화를 `mux --claude` 에서 Enter 로 볼 수 있게 하는 길이다. 대화를 여기서
// 다시 여는 것(claude --resume)이 아니라, 그 대화를 몰고 있는 AO 세션의 터미널 화면에 `ao attach <AO 세션 id>`
// 로 붙는 tmux 세션을 연다. 설계 이유는 docs/design/claude-mode.md «AO 대화는 ao attach 로 본다».

// aoSessionIDEnv 는 AO 가 자기 세션에서 띄운 프로세스에 주는 환경 변수다. 그 값이 `ao attach` 가 받는 id 다
// (2026-11-29 이 기계 실측: 오케스트레이터 Claude 의 /proc/<pid>/environ 에 AO_SESSION_ID=agent-orchestrator-fork-1).
const aoSessionIDEnv = "AO_SESSION_ID"

// aoSessionIDOf 는 pid 의 AO 세션 id 를 읽는다. /proc 이 없거나(Linux 가 아님) 프로세스가 사라졌으면 빈 값이다.
// 시험은 이것을 바꾼다 — 진짜 /proc 을 읽으면 픽스처의 낮은 pid 가 이 기계에 실제로 있어 답이 기계마다 달라진다.
var aoSessionIDOf = func(pid int) string { return procEnvValue(pid, aoSessionIDEnv) }

// aoSessionIDMax 는 받아들이는 AO 세션 id 의 최대 길이다. AO 의 id 는 «<프로젝트>-<번호>» 꼴이다.
const aoSessionIDMax = 128

// envValue 는 /proc/<pid>/environ 꼴(NUL 로 나뉜 «이름=값»)에서 name 의 값을 돌려준다. 이름은 통째로 같아야 한다.
func envValue(environ []byte, name string) string {
	prefix := name + "="
	for _, entry := range bytes.Split(environ, []byte{0}) {
		if s := string(entry); strings.HasPrefix(s, prefix) {
			return strings.TrimPrefix(s, prefix)
		}
	}
	return ""
}

// validAOSessionID 는 id 가 평범한 모양일 때만 그대로, 아니면 빈 값을 돌려준다.
//
// 이 값은 tmux 명령줄과 `ao attach` 의 인자로 간다. 첫 글자는 영문자·숫자(«-» 로 시작하면 옵션으로 읽힌다),
// 나머지는 영문자·숫자·«-»·«_»·«.» 뿐이다. 공백·«;»(tmux 는 «;» 로 끝나는 인자를 명령 구분으로 읽는다)·«#»(포맷)·
// 따옴표·«$» 는 들어오지 못한다. 빈 값이면 Enter 는 지금처럼 거절한다 — 놓쳐도 붙지 못할 뿐이다.
func validAOSessionID(id string) string {
	if id == "" || len(id) > aoSessionIDMax {
		return ""
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || c != '-' && c != '_' && c != '.') {
			return ""
		}
	}
	return id
}

// aoAttachProbeLimit 는 `ao attach --help` 를 기다리는 시간이다. 이 기계의 ao 는 6ms 에 답했다.
const aoAttachProbeLimit = 3 * time.Second

// AOAttachAvailable 은 PATH 의 ao 에 attach 명령이 있는지 답한다 — `ao attach --help` 가 0 으로 끝나면 있다.
//
// 없는 명령이면 ao 는 «unknown command "attach"» 와 함께 1 로 끝나고(2026-11-29 실측), ao 가 아예 없으면 실행이
// 실패한다. 둘 다 «없음» 이다. 묻는 것은 cmd/mux 가 `--claude` 를 켤 때 한 번뿐이다 — 틱 경로에서 부르지 않는다.
// 세션 pane 도 같은 PATH 로 ao 를 찾는다: new-session 은 부른 쪽의 PATH 를 넘긴다(tmux-assumptions 20·21절).
func AOAttachAvailable() bool {
	_, err := outputWithin(aoAttachProbeLimit, "ao", "attach", "--help")
	return err == nil
}

const (
	// aoAttachOption 은 ao attach 를 돌리는 pane 에 다는 표식이고, 값은 그 AO 세션 id 다. pane 옵션이라 그 pane 이
	// 끝나면 표식도 사라진다 — 같은 세션에 사람이 연 다른 pane 은 이 표식을 갖지 않는다.
	aoAttachOption = "@mux_ao_attach"

	// aoAttachWidth·aoAttachHeight 는 세션을 만들 때의 창 크기다. 패널 자동 삽입의 폭 기준(MinWindowWidth, 기본
	// 140)보다 작아서 after-new-session 훅이 패널을 붙이지 않는다(task.md 의 120 과 같은 이유). 그 훅은 같은 명령
	// 목록의 표식보다 **먼저** 돌기 때문에(2026-11-29 3.8 실측, tmux-assumptions 22절) 만들 때 패널을 막는 것은 이
	// 폭뿐이다. 붙은 클라이언트가 곧 창을 자기 크기로 바꾼다(창의 window-size latest).
	aoAttachWidth  = "80"
	aoAttachHeight = "24"

	// aoAttachScript 는 pane 의 sh 가 돌리는 글이다. 인자는 "$1"(AO 세션 id) 하나뿐이고, 이 글에는 사람이 쓴 글이
	// 없다. ao attach 가 0 이 아닌 코드로 끝나면(채팅 모드·끝난·없는 세션 — 이유는 ao 가 이미 찍었다) pane 이 바로
	// 닫히지 않고 Enter 를 기다린다. 0(Ctrl-] 로 떨어짐, 세션 터미널이 끝남)이면 그냥 끝나 pane 이 닫힌다.
	// «#» 를 넣지 않는다(tmux 포맷), 끝 글자는 «;» 가 아니다(tmux 의 명령 구분).
	aoAttachScript = `ao attach "$1" || { code=$?; printf '\nao attach exited with status %s (the reason is above).\nPress Enter to close.\n' "$code"; read -r _; }`
)

// aoAttachSessionName 은 그 AO 세션에 붙는 tmux 세션의 기본 이름이다.
func aoAttachSessionName(aoID string) string { return "ao-" + SafeSessionName(aoID) }

// OpenAOAttach 는 AO 세션 aoID 의 화면에 붙어 있는 tmux 세션을 찾거나 만들고, 그 이름을 돌려준다.
//
// **이미 그 id 를 보는 ao attach pane 이 살아 있으면 새로 만들지 않는다.** 둘째 ao attach 는 AO 의 PTY 크기를 두
// 터미널이 다투게 만든다. 찾는 열쇠는 이름이 아니라 pane 의 표식(aoAttachOption)이다. resurrect 는 사용자 옵션을
// 저장하지 않고 ao 를 되살리지 않으므로(@resurrect-processes), 재부팅 뒤 ao-<id> 는 옛 화면이 그려진 맨 셸로
// 돌아온다. 이름으로 찾으면 Enter 가 그 멈춘 화면으로 간다. 그때는 이름 뒤에 -2 를 붙여 새로 만든다
// (freeSessionName).
//
// **세션은 ao attach 가 끝나면 닫힌다.** 패널이 붙으면 ao attach pane 이 닫혀도 패널이 남아 세션이 살아 있고, AO 의
// PTY 도 패널 폭만큼 좁아진다. 만들 때의 패널은 폭으로 피하고(aoAttachWidth — 그 훅은 표식보다 먼저 돈다), 그 뒤의
// 훅(클라이언트가 들어올 때)은 표식이 막는다. 막는 표식은 둘이다: 창의 패널 끄기 표식(@mux_panel_off)과 pane 표식
// (aoAttachOption — TogglePanel 의 auto 경로가 windowHoldsAOAttach 로 본다). 2026-11-29 사용자 서버에서 창 표식만
// 사라지고 패널이 붙은 일이 있어(원인은 찾지 못했다, docs/design/claude-mode.md) 한쪽에만 기대지 않는다. 표식은
// new-session 과 한 명령 목록이라 클라이언트가 붙기 전에 달린다.
//
// **창은 붙은 클라이언트의 크기를 따른다.** 창의 window-size 를 latest 로 둔다. 전역이 manual 인 서버에서는 창이
// default-size(여기서는 -x/-y 의 80x24)에 머물러 ao attach 가 AO 의 PTY 를 80x24 로 붙잡는다(2026-11-29 3.8 격리
// 서버 실측, e2e TestAOAttachSessionFollowsTheClientWithoutAPanel 의 셋째 경우가 지킨다).
//
// 이 함수는 TUI 가 끝난 뒤 cmd/mux 가 부른다 — Bubble Tea 루프 안에서 세션을 만들지 않는다.
func OpenAOAttach(aoID, dir string) (string, error) {
	if validAOSessionID(aoID) == "" {
		return "", fmt.Errorf("ao attach: %q is not an AO session id", aoID)
	}
	if name := liveAOViewer(aoID); name != "" {
		return name, nil
	}
	name := freeSessionName(aoAttachSessionName(aoID))
	args := []string{"new-session", "-d", "-s", name}
	// tmux 는 «;» 로 끝나는 인자를 명령 구분으로 읽어 이 명령 목록이 거기서 끊긴다. 시작 폴더는 ao attach 와
	// 무관하므로 그런 폴더는 넘기지 않는다.
	if dir != "" && !strings.HasSuffix(dir, ";") {
		args = append(args, "-c", tmuxDirArg(dir))
	}
	args = append(args, "-x", aoAttachWidth, "-y", aoAttachHeight, "sh", "-c", aoAttachScript, "sh", aoID,
		";", "set-option", "-p", "-t", exactSessionOption(name), aoAttachOption, aoID,
		";", "set-option", "-w", "-t", exactSessionOption(name), panelDisabledOption, "1",
		";", "set-option", "-w", "-t", exactSessionOption(name), "window-size", "latest")
	if err := runner.Run("tmux", args...); err != nil {
		return "", fmt.Errorf("ao attach session %q: %w", name, err)
	}
	return name, nil
}

// liveAOViewer 는 aoID 의 표식을 단 살아 있는 pane 이 있는 세션의 이름을, 없으면 빈 값을 돌려준다. 읽지 못하면
// (서버 없음) 없는 것으로 본다 — 그때는 새로 만든다.
func liveAOViewer(aoID string) string { return aoViewers()[aoID] }

// aoViewers 는 ao attach 표식(aoAttachOption)을 단 살아 있는 pane 이 있는 세션의 이름을 AO 세션 id 로 찾게 묶는다.
// 한 id 에 그런 세션이 여럿이면 tmux 가 먼저 늘어놓은 쪽이다. 읽지 못하면 nil 이다.
//
// 한 줄이 «pane_dead 표식 세션이름» 이다. 표식은 검사한 id 라 공백이 없고, 표식이 없는 pane 은 빈 칸이라 공백이
// 둘이다. 세션 이름에는 공백이 있을 수 있어 셋째 칸은 나머지 전부다. -u 는 UTF-8 이 아닌 로캘에서 한글 이름이 «_» 로
// 바뀌지 않게 한다(task.go 와 같은 이유).
func aoViewers() map[string]string {
	out, err := runner.Output("tmux", "-u", "list-panes", "-a", "-F",
		"#{pane_dead} #{"+aoAttachOption+"} #{session_name}")
	if err != nil {
		return nil
	}
	viewers := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) != 3 || f[0] != "0" || f[1] == "" || f[2] == "" {
			continue
		}
		if _, seen := viewers[f[1]]; !seen {
			viewers[f[1]] = f[2]
		}
	}
	return viewers
}

// addAOViewerStatuses 는 tmux 밖에서 도는 AO Claude 의 상태를, 그 AO 세션을 ao attach 로 보는 세션에 건다.
// outside 는 이번 상태 스캔에서 tmux 칸이 없던 상태 파일이다. result 를 고친다.
//
// 그 세션의 pane 에서 도는 것은 ao 지만 사람이 보는 것은 AO 오케스트레이터 Claude 다. 그래서 목록·미리보기·패널·
// 테두리·mux status 는 그 세션을 보통 Claude 세션처럼 그린다(상태 글리프, 상태 나이 — idle 이면 대화 기록의 마지막
// 작업). 이음새는 셋이다: cwd 가 AO 데이터 폴더 아래(AOManaged 와 같은 판정), 그 프로세스의 환경의 AO_SESSION_ID,
// pane 표식 @mux_ao_attach=<그 id>. 이름(ao-<id>)으로 찾지 않는다 — liveAOViewer 와 같은 이유다(재부팅 뒤 같은
// 이름의 맨 셸, 사람이 바꾼 이름).
//
// **비용.** 살아 있는 AO Claude 의 파일이 하나도 없으면 아무것도 하지 않는다. 있으면 스캔(1초 TTL) 한 번에 tmux
// 한 번(표식 목록)이고, 표식이 하나라도 있을 때만 그 Claude 들의 /proc/<pid>/environ 을 읽는다.
//
// **남의 pane 에 글을 치는 길은 이 매핑을 쓰지 않는다.** mux agent·PromptAgent·AnswerDialog·mux serve 의 보내기는
// Agents() 가 고른 Agent 만 받고, Agents() 는 tmux 칸이 있는 상태 파일만 본다. 그 pane 에 친 글은 ao attach 를 거쳐
// AO 오케스트레이터로 간다. --claude 목록(scanClaudeRuns)도 이것을 쓰지 않는다 — AO 행은 여전히 tmux 밖이라
// Enter 는 OpenAOAttach 를 거치고, 입양·보관은 그 대화를 이 세션의 것으로 보지 않는다.
func addAOViewerStatuses(result map[string]ClaudeStatus, outside []claudeSessionFile) {
	if len(outside) == 0 {
		return
	}
	roots := aoDataRoots()
	var live []claudeSessionFile
	for _, sf := range outside {
		if underAnyRoot(sf.CWD, roots) && isAlive(sf.PID, sf.ProcStart) {
			live = append(live, sf)
		}
	}
	if len(live) == 0 {
		return
	}
	viewers := aoViewers()
	if len(viewers) == 0 {
		return
	}
	for _, sf := range live {
		id := validAOSessionID(aoSessionIDOf(sf.PID))
		session := viewers[id]
		if id == "" || session == "" {
			continue
		}
		status, ok := liveClaudeStatus(sf)
		if !ok {
			continue
		}
		status.AOSessionID = id
		if prev, dup := result[session]; dup {
			// 그 세션에 tmux 안의 Claude 가 이미 걸려 있으면(사람이 pane 을 나눠 claude 를 띄웠다) 그 행을 둔다 — AO 쪽이
			// 더 급해도 덮지 않는다. 덮으면 목록과 Agents() 가 서로 다른 Claude 를 말하고, 보관(p)이 로컬 Claude 를 두고
			// 거절된다. AO Claude 끼리는(같은 id 든, 한 세션에 다른 id 의 viewer 를 나눠 띄운 것이든) 더 급한 쪽이 이긴다 —
			// 한 세션의 여러 tmux Claude pane 과 같은 규칙(moreUrgent)이다.
			if prev.AOSessionID == "" || !moreUrgent(status, prev) {
				continue
			}
		}
		result[session] = status
	}
}

// windowHoldsAOAttach 는 window 에 ao attach 표식(aoAttachOption)을 단 pane 이 있는지 답한다. TogglePanel 의 auto
// 경로가 패널을 새로 열려고 할 때만 묻는다 — 이미 패널이 있는 흔한 경우에는 비용이 없다.
//
// 표식이 없는 pane 의 줄은 비어 있다. 읽지 못하면 없는 것으로 본다(PanelDisabled 와 같다) — 그때는 창의 패널 끄기
// 표식과 폭이 판단한다.
func windowHoldsAOAttach(window string) bool {
	out, err := runner.Output("tmux", "list-panes", "-t", window, "-F", "#{"+aoAttachOption+"}")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			return true
		}
	}
	return false
}
