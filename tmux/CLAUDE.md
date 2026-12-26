# tmux/ — 고치기 전에 읽을 설계 문서

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들»과 이 파일 끝의 같은 절이 먼저다. 모든 `tmux`/`ps`/`pgrep` 호출은
`runner` 를 거친다(예외는 아래 «러너»). 목은 정확한 `"name arg1 arg2"` 로 키잉되므로 플래그를
더하면 그 테스트의 목 키도 고친다. 주석에 «measured» 를 쓰면 `scripts/tmux-assumptions.sh` 에 단언을 더한다.

| 파일 | 문서 (`docs/design/`) |
|---|---|
| `runner.go`, `process.go`, `git.go` | 아래 «러너»·«TTL 캐시» (루트 `CLAUDE.md` 에서 옮김) |
| `aitools.go`, `claude_status.go`, `claude_activity.go`, `claude.go` | ai-state.md |
| `claude_work.go`, `claude_work_title.go` | panel.md (세션 아래 줄), `transcript.go` 의 줄 모양은 agent-api.md |
| `proc.go` | ai-state.md, revive.md, macos.md |
| `procinfo.go`, `procinfo_linux.go`, `procinfo_darwin.go`, `procinfo_other.go` (프로세스 표를 묻는 OS 별 기본 함수 — `/proc` 은 여기서만 읽는다, 편집기 창을 찾는 `intellijprojects.go`·`vscodewindows.go` 의 훑기는 아직 Linux 만) | macos.md |
| `configdir.go` (`ConfigDir` — 설정 폴더는 OS 와 상관없이 `~/.config/mux`, macOS 옛 자리 옮기기) | macos.md |
| `claude_sessions.go` (`ExternalHolds` 는 «herdr 가 쥔 대화» 절) | claude-mode.md |
| `claude_holders.go` (부모 사슬로 다른 tmux 서버·herdr 안의 대화를 가린다) | claude-mode.md «다른 tmux 서버·herdr 안의 대화는 부모 사슬로 가린다» |
| `ao_attach.go` (AO 대화를 `ao attach` 로 보는 세션, 그 세션에 AO Claude 의 상태를 거는 `addAOViewerStatuses`) | claude-mode.md «AO 대화는 `ao attach` 로 본다», ai-state.md «AO 화면을 보는 세션», agent-api.md (그 세션은 대상이 아니다) |
| `pair.go` | pair.md |
| `park.go`, `park_opencode.go` | park.md |
| `worktree.go` (`session.go` 의 `CurrentSessionName` 도) | worktree.md |
| `task.go`, `task_start.go`, `task_conversation.go`, `task_done.go` (`mux task`) | task.md |
| `panel.go` | panel.md, tmux-config.md (폭·VS Code 게이트) |
| `panelwidth.go`, `client.go` | panel-width.md |
| `eventlog.go`, `eventarchive.go` | panel-events.md |
| `revive.go` | revive.md |
| `popup.go` | bootstrap.md, tmux-config.md |
| `setuppanel.go` | tmux-config.md, border.md |
| `repair.go`, `setup.go` | tmux-config.md |
| `resurrect.go` | resurrect.md, panel.md (유령 패널) |
| `note.go` | note.md |
| `session.go`, `types.go`, `window.go` | tui.md (`session.go` 는 tmux-config.md 의 `SessionProjectDir` 도) |
| `language.go` | border.md (패널의 PyCharm 규칙은 panel.md) |
| `agent.go`, `agent_prompt.go`, `agent_wait.go`, `transcript.go` | agent-api.md (상태 단어는 ai-state.md 와 대조). `ErrAgentBusy`·`ReadLastTurn` 은 serve.md 도 |
| `agent_dialog.go` (Claude 의 질문·권한 확인 대화상자 읽고 답하기, 실측 화면은 `testdata/dialog`) | serve.md «대화상자에 답하기» |
| `viewport.go`, `vscodewindows.go` | 설계 문서 없음 — 파일 머리 주석이 정본 |

## 러너 — All shell exec goes through the injectable runner

`tmux/runner.go` defines a package-level `runner CommandRunner` var. Every `tmux`/`ps`/`pgrep` call in the package must use `runner.Output` / `runner.Run` — that is what makes the package testable. Tests call `SetRunner(mockRunner)` via the `withMock` helper in `tmux/runner_test.go`; the mock is keyed by the exact `"name arg1 arg2"` string, so adding a flag to a command breaks its test until the mock key is updated.

Two deliberate exceptions bypass the runner because they must hit the real process: `getTmuxVersion` in `tmux/popup.go`, and `AttachToSession`/`DetachClient` in `ui/app.go`. `runWorkTitleModel` in `tmux/claude_work_title.go` 도 러너를 거치지 않는다 — stdin·환경·폴더·타임아웃이 필요하고, 테스트는 `askWorkTitle` 을 바꾼다. `runTaskSeed`(`tmux/task_start.go`)도 같은 이유이고 테스트는 `seedTaskConversation` 을 바꾼다.

## TTL 캐시

루트 `CLAUDE.md` 의 500ms 틱이 매 틱 다시 부르는 일은 모두 mutex 로 지킨 TTL 캐시 뒤에 있다:

| Cache | Location | TTL |
|---|---|---|
| resolved pane command (`pgrep`/`ps` scan) | `tmux/process.go` | 5s |
| git branch / worktree | `tmux/git.go` | 5s |
| Claude token usage (JSONL scan) | `tmux/claude.go` | 10s |
| idle Claude 의 마지막 작업 시각 (JSONL 꼬리) | `tmux/claude_activity.go` | 파일 크기·mtime 이 같으면 재사용 |
| 패널의 «지금 하는 일» (JSONL 새 줄) | `tmux/claude_work.go` | 읽은 곳까지 기억, 자란 만큼만 읽음 |
| 그 일의 제목 (Haiku 호출 결과) | `tmux/claude_work_title.go` | 글이 같으면 재사용, 디스크로 패널끼리 공유 |

Anything new that runs per-tick needs the same treatment.

## 되돌리기 쉬운 것들

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들» 에서 옮겼다(2026-12-05, 본문은 그대로). 패키지를 넘나드는 줄은 루트에
한 줄 요약이 있고 전문은 여기 있다. 전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다.

- **`listFormat` 에 필드를 더하면** `parseLine` 의 `SplitN`(12)·테스트 픽스처·
  `scripts/tmux-assumptions.sh` 의 필드 수를 같이 고친다. `@mux_note` 는 마지막 필드, 하한은 11. (tui.md, note.md)
- **패널의 세션 아래 줄은 대화 기록에서 읽은 지금 하는 일을 Haiku 가 다듬은 제목이다** — 글은 마지막 요약이나 프롬프트이고,
  모델은 그 글이 바뀔 때만 틱 밖에서 부른다(`TitleNextClaudeWork`, 틱은 저장된 답만 읽는다). `claude -p` 에서 `--tools ""` 와
  `--setting-sources ""` 를 빼지 않고 `--bare` 를 쓰지 않는다(OAuth 를 못 읽는다). 저장소에는 해시와 제목만 둔다. 상태 파일의 대화 이름으로
  물러서지 않는다(`/clear` 뒤에도 옛 이름이다). 사람이 친 줄은 `origin.kind` 가 human 인 줄뿐이고(`isHumanTurn` 을 쓰면
  `[Request interrupted by user]` 가 작업이 된다), 20칸 아래 응답과 `[mantis-progress]` 문의는 일이 아니다. `ListSessions` 에
  넣지 않는다 — `mux border` 가 캐시 없이 매번 읽는다(`TestStatusScanDoesNotReadTheWork`). 이벤트 기록에 넣지 않는다 —
  프롬프트는 붙여 넣은 무엇이든 담는다. (panel.md)
- **`--claude` 입양은 `--fork-session` 을 쓰지 않고, 순차로, 초 경계를 기다리며** 돈다. 끝나면
  `ResetClaudeRunCache()`. cwd 가 AO 데이터 폴더(`~/.ao/data` ∪ 절대 경로 `AO_DATA_DIR`, 경계 있는 비교) 아래인 대화는
  `AOManaged` 라 입양하지도 Enter 로 resume·포크하지도 않는다(tmux 안이면 그 세션으로는 간다). 판정은 `tmux` 스캔 한 곳이고
  `ui` 는 필드만 읽는다(`TestAdoptableRunsSkipsAOManagedConversations`, `TestClaudeEnterRefusesAnAOManagedConversation`).
  herdr 가 쥔 대화(`HeldBy`)도 같다 — `tmux` 는 herdr 를 모르므로 이름 없는 훅 `SetExternalHolds` 만 두고, `cmd/mux` 의
  `--claude` 갈래가 `herdr.ClaudeHolds` 를 잇는다. herdr 서버가 없으면 쥔 것이 없고(stderr 의 `server_not_running`), 읽지
  못하면 tmux 밖 대화를 모두 막는다. 그 밖에 tmux 밖 대화는 프로세스의 부모 사슬(`/proc` 의 ppid·comm)에 **쓰는 서버가 아닌
  `tmux: server`**(쓰는 서버는 `#{pid}`)나 `herdr` 가 있으면 `HeldBy` 다(`tmux/claude_holders.go`, 사슬을 모르면 지금 동작). e2e 의
  tmux 밖 대화 흉내는 고아 sleep 이다 — 사용자 tmux 안에서 돌면 시험의 자식은 «다른 서버» 아래다. AO 대화만은 `ao attach` 가 있으면(켤 때 한 번 `ao attach --help`) Enter 가 그 AO 세션
  화면에 붙는 `ao-<id>` 세션을 연다 — id 는 AO 행만 `/proc/<pid>/environ` 의 `AO_SESSION_ID`, 다시 찾는 열쇠는 이름이 아니라
  pane 표식 `@mux_ao_attach`, 창에는 `@mux_panel_off`(패널이 남으면 ao attach 가 끝나도 세션이 안 닫힌다)와 `window-size latest`.
  패널 훅은 두 표식을 **다** 본다(창 표식만 사라진 채 패널이 붙은 일이 있다), 만들 때의 훅은 표식보다 먼저 돌아 폭 80 만 막는다. 입양은 여전히 AO
  행을 건너뛴다(뒤에서 도는 attach 가 PTY 크기를 붙잡는다). (`TestOpenAOAttachSkipsASessionThatIsNotItsViewer`, e2e
  `TestClaudeModeAttachesToAnAOSession`, claude-mode.md) 그 세션에는 상태 스캔이 그 AO Claude 의 상태를 건다(열쇠는 environ 과
  pane 표식, 살아 있는 AO Claude 가 있을 때만 스캔당 `list-panes -a` 한 번). 그 매핑을 `Agents()`(남의 pane 에 치는 길)와
  `scanClaudeRuns`(입양·보관)에 들이지 않는다 — 친 글은 AO 로 가고, 보관은 둘째 프로세스를 띄운다(`TestAgentsNeverPickAnAOViewer`,
  `TestClaudeRunsKeepTheAORowOutsideTmuxBesideAViewer`, ai-state.md «AO 화면을 보는 세션»).
- **짝 합치기**: `break-pane` 금지, pane 하나뿐인 검토 세션은 거부, `join-pane -d`. (pair.md)
- **맞춤 창은 높이도 쓰는 터미널 그대로다** — 편집기가 더 높으면 그쪽에 빈 줄이 남는다(패널 영역의 `fill-character " "`
  가 점 대신 빈칸으로 그린다). 높이를 «마지막 입력»(마우스가 스치기만 해도 바뀐다, 18절)이나 «포커스»(kitty 가 잘린다,
  사용자 결정)로 편집기에 맞추지 않는다, 축마다 max 도 아니다(ssh 화면을 자른다). (`tmux/viewport.go` 머리 주석)
- **이벤트 로그**: backfill 은 `trimLog` 앞, 아카이브는 trim 전 슬라이스와 합친다
  (`TestArchiveKeepsWhatTrimLogDropped`), 세션당 한 건만 복원. (panel-events.md)
- **서버 되살리기**: 소켓이 있으면 신호하지 않는다, `/proc` 스캔으로 서버를 찾지 않는다,
  `procStart` 를 못 적었으면 물러선다. (revive.md)
- **프로세스 표는 `procinfo_*.go` 의 기본 함수로만 묻는다** — 새 코드가 `/proc` 을 직접 읽으면 macOS 에서 조용히 꺼진다.
  `procStat.start` 는 Claude Code 가 그 OS 에서 적는 `procStart` 꼴이다(macOS 는 UTC lstart, `sameProcStart`), macOS 의
  서버 comm 은 «부모가 1 인 tmux» 를 `tmux: server` 로 맞춘 것이다. 설정 경로는 `os.UserConfigDir` 가 아니라 `ConfigDir`,
  옛 자리 옮기기는 `cmd/mux` 진입점에서만(XDG 가 있으면 하지 않는다). 패널 만들기는 `lockPanelCreation` 아래서 다시
  확인한다(훅 여럿이 패널을 둘 연다). (macos.md)
- **`# mux resurrect { }` 의 `@resurrect-capture-pane-contents 'on'` 은 취향이 아니다** — 유령 패널 판정이
  복원된 pane 의 시작 명령과 그려진 머리글에 기대고, 둘 다 이 옵션이 있어야 생긴다. 플러그인이 디스크에
  없으면 영역을 쓰지 않는다. 복원 직후 훅은 활성 pane 을 **먼저** 고르고 죽은 패널을 나중에 닫으며,
  floor 없이는 아무것도 닫지 않는다. 시작 시 복원의 시드 세션 이름은 저장된 세션 이름으로 시작하면 안 된다
  (resurrect 가 `=` 없이 찾는다). (resurrect.md)
- **창의 유일한 pane 인 유령 패널은 죽이지 않고 제목만 지운다** — `kill-pane` 이 곧 `kill-session`. (panel.md)
- **유령 클라이언트**: `StaleClients` 의 네 규칙 전부, `DetachTTY` 의 빈 tty 거부. (panel-width.md)
- **tmux 설정 편집**: 패널 펜스를 팝업의 줄 단위 마커로 만들지 않는다, 생성 줄은 tmux(큰따옴표)와
  `/bin/sh`(작은따옴표) 두 겹으로 인용, 쓰기는 `os.WriteFile`(심링크를 따른다). (tmux-config.md)
- **에이전트 프롬프트는 우리 글이 입력창에 그대로 보일 때만 Enter 를 누르고, 글은 한 번만 친다.**
  `send-keys -l --` 한 번, Enter 는 0.6초 뒤 따로, 재시도는 Enter 한 번뿐. 어긋나면 친 만큼 BSpace 로
  되돌리되, 지우기 직전에 다시 읽어 «원래 글 + 우리 글» 일 때만 지운다(사람의 초안·그 사이 친 글을
  지우지 않는다). blocked 는 `--force` 로도 보내지 않고, `--force` 도
  입력창을 비우지 않는다(`C-u` 는 줄바꿈된 글을 다 못 지운다). 끝 `;` 은 `\;`, 700자 상한(801자부터
  접힌다). 모든 `PromptAgent` 테스트가 «`-l` 은 많아야 한 번» 을 단언한다. (agent-api.md)
- **에이전트 상태 단어는 `AIState.String()` 이 아니다**(`status --json` 의 "waiting"=완료와 섞지 않는다).
  `wait --after` 의 완료 기준은 보낸 시각이 아니라 기록에 프롬프트 턴이 시작된 시각이고, `read` 는
  마지막 응답 그룹에 글이 없으면 앞 그룹으로 물러서지 않는다(exit 2). 대상이 모호하면 고르지 않는다.
  종료 코드 6(되돌렸으니 다시 보내도 됨)과 7(기록에 안 보임 — 다시 보내지 마라)을 합치지 않는다. (agent-api.md)
- **보관(`p`)은 같은 id 로 `--resume` 한다(포크 금지).** 적고 → 다시 읽어 확인하고 → `kill-session -t =name`
  (= 없으면 그 이름이 없을 때 `name-2` 를 죽인다) 순서다. 깨진 `parked.json` 이면 닫기 전에 멈춘다. 보관함은 Cmd 안에서
  읽고-고치고-쓰기이고 prefs 에 넣지 않는다. 목록은 `NewModel` 에서 읽는다(늦게 읽으면 첫 커서가 Parked 행에 앉는다).
  opencode 는 어느 대화를 열었는지 적지 않아 «TUI 가 뜬 뒤 그 폴더에서 갱신된 최상위 대화» 를 하나가 아니라 **전부** 적고
  (하나를 고르면 닫힌 다른 클라이언트의 대화와 바뀐다), 이미 보관함에 든 대화는 어느 단계에서도 고르지 않는다(남의 항목을
  지운다). 그 «갱신된 대화» 를 고를 때 같은 폴더에 opencode 가 또 살아 있으면 고르지 않고 닫지도 않는다 — `-s`·`-c` 로 연
  대화는 그 pane 의 명령줄이 정하므로 따지지 않는다(거부하면 되살린 뒤 아직 안 친 opencode 를 다시 못 보관한다). 되살리기는 적어 둔 실행 파일로 `-s <id>`, 띄우기 전에
  `session.get` 으로 있는지 묻는다(없는 id 의 `-s` 는 새 대화가 된다, 404 는 종료 코드 1 이라 본문으로 가린다). (park.md)
- **작업 세션(`mux task`)의 명령줄은 `claude --resume <id>; exec "$SHELL"` 이고 사람이 쓴 글이 없다.** resurrect 는 pane 의 **자식** 명령을
  저장했다가 인용 없이 다시 친다 — Claude 를 pane 명령으로 띄우면 복구되지 않고, 제목이 든 인자는 프롬프트나 셸 명령이 된다. 그래서
  씨앗 대화를 `claude -p … /rename` 으로 먼저 만든다(모델 호출 없음). worktree 는 mux 가 만든다 — `claude --worktree` 는 `/exit` 때
  브랜치까지 지우고 `origin/HEAD` 에서 시작한다. `done` 은 git 에 `--force` 를 주지 않고, `status.showUntrackedFiles` 를 명시하고(no 면
  `git worktree remove` 가 추적 안 된 파일째 지운다), detached 의 떠 있는 커밋을 막고, `=t-<id>` 로 닫고(`t-m1` 이 없으면 `t-m12` 가
  죽는다), 닫은 뒤 resurrect 저장을 한 번 부른다(없으면 지운 작업이 재부팅 뒤 홈 폴더에서 되살아난다). 종료 코드 5(`--force` 로도
  안 됨)와 8(`--force` 면 됨)을 합치지 않는다. 이름이 `r-<id>` 인 대화는 같은 worktree 에서 돈 리뷰어의 것이라 워커의 대화로 보지 않고,
  리뷰어는 `--resume` 이 아니라 `--session-id <새 UUID> --name=r-<id>` 로 띄운다(복구가 옛 대화로 돌아가지 않는 모양). 답하지 못하는 tmux 서버, 다른 소켓에 살아 있는 서버를 «세션 없음» 으로 읽지 않는다 — 목록은 `tmux -u` 와 `#{q:}` 로 읽는다(UTF-8 이 아닌 로캘에서 탭이 `_` 가 되어 모든 세션이 사라진 것으로 읽힌다). 보관본에서 `○ 종료` 를
  되돌리지 않는다. (task.md, panel-events.md)
- **`-c` 에 넘기는 디렉터리는 `tmuxDirArg` 를 거친다** — tmux 는 `-c` 를 포맷으로 펼쳐서 디렉터리 이름의 `#(…)` 가
  셸 명령으로 돈다(실측). `set-option -t` 는 pane 대상이라 정확히 지목하려면 `=name:`(콜론까지)이다. 이름으로 세션을 닫고
  바꾸고 쓰는 것은 `exactSession`·`exactSessionOption` 을 거친다(`TestSessionCommandsNeverReachANeighbour`). (park.md, 17절)
