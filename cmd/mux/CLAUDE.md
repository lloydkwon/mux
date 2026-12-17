# cmd/mux/ — 고치기 전에 읽을 설계 문서

`main.go` 는 TUI 밖에서 일어나야 하는 것들의 자리다(attach, 세션 생성, 입양, 되살리기, 훅 경로).
루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들»과 이 파일 끝의 같은 절이 먼저다.

| 함수 | 문서 (`docs/design/`) |
|---|---|
| `runRoot`, `runTUI` (attach·팝업 bootstrap·detach) | bootstrap.md, tui.md |
| `adoptClaudeSessions`, `--claude` 갈래의 `tmux.SetExternalHolds(herdr.ClaudeHolds)` | claude-mode.md |
| `--claude` 갈래의 `tmux.AOAttachAvailable`, `runTUI` 의 `AOAttachRequest` 분기 | claude-mode.md «AO 대화는 `ao attach` 로 본다» |
| `runTUI` 의 `UnparkRequest` 분기 (보관함 복원) | park.md |
| `runTUI` 의 `NewSessionRequest` 분기 (New worktree) | worktree.md |
| `reviveAndRemember` | revive.md |
| `runPanelAuto` | tmux-config.md |
| `runBorder` | border.md |
| 설정 복구 호출 | tmux-config.md |
| `setup-resurrect`, `setup`, `runResurrectHook`, `restoreSavedSessions` | resurrect.md |
| `newAgentCmd`, `exitCode` (`agent.go`) | agent-api.md |
| `newTaskCmd` (`task.go`) | task.md |
| `newServeCmd` (`serve.go`) | serve.md |

## 되돌리기 쉬운 것들

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들» 에서 옮겼다(2026-12-05, 본문은 그대로). 패키지를 넘나드는 줄은 루트에
한 줄 요약이 있고 전문은 여기 있다. 전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다.

- **훅 경로는 실패를 말하지 않는다** — `mux panel --auto` 는 삼키고, `mux border` 는 빈 줄에 exit 0.
  사람이 누른 키(`prefix + a`)는 보고한다. (tmux-config.md, border.md)
