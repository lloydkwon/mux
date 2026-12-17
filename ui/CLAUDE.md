# ui/ — 고치기 전에 읽을 설계 문서

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들»과 이 파일 끝의 같은 절이 먼저다. 이 패키지에는 **목 러너가 없다** —
tmux·파일·프로세스를 만지는 일은 `tea.Cmd` 로, 기능 스위치는 제로값이 «꺼짐»이게.

| 파일 | 문서 (`docs/design/`) |
|---|---|
| `app.go` | tui.md, select-mode.md (틱은 루트 `CLAUDE.md`, 토큰 읽기·ao attach 세션의 `p` 거절은 ai-state.md·park.md) |
| `tree.go`, `filter.go`, `preview.go`, `target.go`, `help.go`, `preferences.go`, `create.go`, `rename.go`, `confirm.go`, `order.go` | tui.md |
| `list.go` | rendering.md, ai-state.md, note.md, tui.md |
| `layout.go`, `styles.go` | rendering.md |
| `status.go` | ai-state.md, panel.md (패널 넓은 글의 색 — `aiTextColor`·`aiLogColor`) |
| `note.go` | note.md |
| `source.go`, `source_herdr.go` | herdr.md |
| `source_claude.go` | claude-mode.md |
| `park.go` | park.md |
| `worktree.go` | worktree.md |
| `watch.go` | panel.md, panel-width.md |
| `watchown.go`, `notify.go`, `editor.go`, `windowfocus.go`, `restart.go` | panel.md (`notify.go` 는 note.md 도, 작업 세션 표시 `taskMarker` 는 task.md) |
| `watchevents.go` | panel-events.md |
| `watchghost.go` | panel-width.md |
| `watchmouse.go` | panel.md, tmux-config.md |
| `border.go` | border.md |
| `remote.go` | revive.md |
| `setupoffer.go` | tmux-config.md |
| `serve.go` (`PhoneRows` — mux serve 의 카드, 순수 함수) | serve.md |

## 되돌리기 쉬운 것들

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들» 에서 옮겼다(2026-12-05, 본문은 그대로). 패키지를 넘나드는 줄은 루트에
한 줄 요약이 있고 전문은 여기 있다. 전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다.

- **`ui` 에는 목 러너가 없다.** tmux·파일·프로세스를 건드리는 일은 `Update` 안이 아니라
  `tea.Cmd` 로 하고, 기능 스위치의 제로값(`src` nil, `exePath` "", `editorBin` "",
  `ghostIdle` 0, `resolveOwn` nil)이 «꺼짐»이어야 한다 — 그래야 `go test ./ui` 가 개발자의
  실제 서버·설정·데스크톱에 닿지 않는다. (panel.md, panel-events.md, panel-width.md, herdr.md)
- **글리프는 `ansi.StringWidth` 와 실제 그려지는 폭이 같아야 한다** — 폭 보정은 불가능하다.
  `TestGlyphWidthsAreStable`. 색은 ANSI 인덱스만(hex·`AdaptiveColor` 금지), 선택 행은 reverse
  video 에 세그먼트 색을 버린다(`TestSelectedRowDropsSegmentColors`). (rendering.md)
- **상태 글리프는 도구 아이콘을 대체한다, 옆에 붙지 않는다** — 판단은 `aiGlyph` 한 곳. (ai-state.md)
- **패널의 넓은 글에 `aiStateColor` 를 쓰지 않는다** — 가장 흔한 완료가 초록 덩어리가 된다. 세션 아래 줄은
  `aiTextColor`(승인 빨강·작업 중과 셸 청록·완료 흐리게), 최근 이벤트는 `aiLogColor`(승인만 빨강). 사용자 요청 «눈의 피로는
  덜하게», «작업 중·셸은 약간 눈에 띄게»(2026-11-09). (panel.md, `TestWorkLineIsToldApartByBrightness`)
- **패널의 세션 블록 사이에는 빈 줄도 선도 없다** — 세션이 늘어 사용자가 정했다(2026-11-09). 밑줄·이미지는 행을
  밀지 못해 간격을 만들지 못하고, 바탕색 선은 긋지 않은 것과 같다. 다음 후보는 «여유 있을 때만 빈 줄».
  (panel.md, `TestSessionBlocksSitFlush`)
- **상태의 나이는 `stateSince` 한 곳에서 센다** — idle Claude 는 대화 기록의 마지막 작업(`AILastActive`).
  `AISince` 를 그 값으로 덮어쓰지 않는다 — 이벤트 기록의 중복 판정 열쇠다. `/theme` 같은 대화상자도
  `statusUpdatedAt` 을 새로 쓴다(`TestEveryElapsedShowsTheLastWork`). (ai-state.md)
- **편집기를 띄우는 것은 패널의 오른쪽 클릭뿐**, 왼쪽 클릭·`enter`·TUI 선택은 이미 열린 창만
  앞으로 낸다 — 셋 다 `raiseChosenEditor` 를 거친다(`TestRaiseOpenEditorNeverLaunches`,
  `TestLeftClickRaisesTheChosenEditor`). 네이티브
  Wayland 에서 창을 올리는 것은 `code` 가 아니라 GNOME 확장(`ui/windowfocus.go`)이다.
  오른쪽 클릭의 편집기는 `@mux_editor` 가 고르고, IntelliJ(`idea`)는 `startEditor` 가 아니라
  `startDetached` 로 띄운다 — 기다리면 신뢰 대화상자에 묶이고, 타임아웃이 IDE 를 죽인다
  (`TestStartDetachedLeavesALongLaunchRunning`). 왼쪽 클릭의 창 올리기도 `@mux_editor` 를 따른다
  (`raiseChosenEditor`, IntelliJ 창은 열린 것이 확인된 프로젝트만). `idea` 는 Python 프로젝트를
  `pycharmBin` 이 있을 때만 PyCharm 으로 열고(`jetbrainsLauncher`, 제로값이면 폴더도 안 읽는다), 창
  올리기는 IntelliJ·PyCharm 창을 한 무리로 고른다. IntelliJ 터미널(JediTerm)도 «VS Code 클라이언트»다
  — 판별은 `isEditorClient`, VS Code 창을 찾는 `VSCodeClientDirs` 만 좁은 `isVSCodeClient`. (panel.md)
- **패널 폭은 맞춤 창에서도 하나다.** VS Code·IntelliJ 터미널이 붙은 맞춤 창의 패널도 드래그를
  기억하고 저장 폭을 따른다. 고치는 손만 다르다 — resize-pane 이 아니라 자기 창의 fit 을 다시
  돌리고(`refitOwnWindow`, `applyFittedResize`), 드래그 직후가 아니라 다음 틱에 한다(이벤트마다
  맞추면 끄는 테두리를 당긴다, e2e `TestStepwiseDragInVSCodeOnlyWindow`). «창 폭은 그대로» 는 맞춤 표식
  `@mux_fit_seq` 로도 확인한다 — fit 이 표식과 resize-window 를 한 명령 목록으로 보내고, 패널은 `PaneShape` 로
  함께 읽는다. 창 폭만 비교하면 낡은 기준 때문에 크기 변화가 드래그로 읽혀 저장 폭이 59→50 으로 줄었다(e2e
  `TestFittedSwitchingKeepsPanelWidth`). 저장을 다음 틱으로 미루지 않는다(훅이 끼면 진짜 드래그가 버려진다). 사용자 결정으로 원칙을 바꾸면 e2e 시나리오도 같은 커밋에서
  고친다(aee4d94 가 `TestWindowNeverOutgrowsWT` 를 깨뜨린 채 들어갔다). (panel-width.md,
  e2e `TestDragInFittedWindowReachesEveryPanel`)
- **패널의 모든 tmux 호출은 `selfPane()` 을 지목한다.** `restoreFocus` 의 `PaneActive` 가드,
  클램프한 폭은 저장하지 않는다(`TestFirstSizeClampDoesNotWriteBack`), `M-Enter` 는 바인딩하지
  않는다(`TestPanelBlockLeavesAltEnterAlone`). (panel.md, panel-width.md)
- **`modeHelp` 에 서브모델을 만들지 않는다**, 도움말 본문은 `TestHelpBodyFitsPopup` 안에 맞춘다. (tui.md)
- **프로젝트 필터 시딩은 버그가 아니다** — `esc` 가 탈출구다. (tui.md)
- **New worktree 는 git 을 `tea.Cmd`(시임 `prepareWorktree`)에서, 세션 생성·attach 를 `cmd/mux` 에서 한다.** 거절을 입력 화면에
  보이려면 git 은 TUI 안이어야 하고, 세션은 루프 밖이어야 한다. 그 세션에 `@project_dir` 를 달지 않는다 — 달면 패널 자동 삽입이
  물러난다. 원본 작업 트리의 브랜치·이미 있는 폴더는 거절하고, 그 브랜치의 linked worktree 가 있으면 다시 쓴다. Repo 칸은
  커서가 아니라 mux 를 띄운 세션(`CurrentSessionName`, client_pid 확인)에서 온다. (worktree.md)
