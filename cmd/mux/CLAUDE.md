# cmd/mux/ — 고치기 전에 읽을 설계 문서

`main.go` 는 TUI 밖에서 일어나야 하는 것들의 자리다(attach, 세션 생성, 입양, 되살리기, 훅 경로).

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
