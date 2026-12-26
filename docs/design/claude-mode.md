# `mux --claude` — 대화를 행으로

> 관련 코드: tmux/claude_sessions.go, tmux/claude_holders.go, tmux/ao_attach.go, ui/source_claude.go, cmd/mux (adoptClaudeSessions, runTUI 의 AOAttachRequest 분기)
>
> 원래 루트 `CLAUDE.md` 의 절이었다(2026-10-14 분리, 본문은 그대로). 본문의 «이 파일»·«위/아래 절»은 `docs/design/` 의 다른 문서일 수 있다 — 색인은 `docs/design/README.md`.

## `mux --claude` 는 대화를 세운다

`--herdr` 와 `--claude` 는 같은 이음매를 쓰지만 세는 단위가 다르다. herdr 모드의 행은
워크스페이스 — 터미널이다. **claude 모드의 행은 대화다**: transcript 하나와, 때로는
그것을 들고 있는 프로세스 하나. 그래서 행이 터미널보다 오래 살고, 그게 이 모드가
있는 이유다 — 작업을 다른 데서 이어받을 수 있다.

`tmux/claude_sessions.go` 가 `~/.claude/sessions/*.json` 을 읽는다. `claude_status.go`
가 같은 디렉터리를 읽으면서 **`tmux` 필드 없는 파일을 전부 버리는** 것과 대비된다 —
거기서는 맞다, 배지를 얹을 tmux 행이 없으니까(예외 하나: AO 가 몰고 있는 Claude 는 그 AO 세션을
`ao attach` 로 보는 세션의 배지가 된다 — 아래 «AO 대화는 `ao attach` 로 본다», ai-state.md «AO 화면을 보는 세션»). 실측: 살아 있는 클로드 12개 중 3개만
tmux 안이었고, 그 필터가 돌고 있는 것의 4분의 3 을 떨어뜨리고 있었다.

**한 대화는 한 행이다.** 같은 `sessionId` 가 herdr pane 과 tmux pane 에서 «동시에» 살아
있는 것을 실제로 두 건 관측했다(사용자가 손으로 resume 한 결과). `preferRun` 은 tmux
쪽을 남긴다 — enter 가 아무것도 시작하지 않고 갈 수 있는 쪽이기 때문이다. 동률이면 더
최근에 움직인 쪽.

**행 이름은 사용자가 붙인 이름이라도 그대로 쓴다.** 패널의 `claudeTaskName` 은 사용자
이름을 버리는데(고정된 라벨이 모든 전이 로그에 반복되면 아무 말도 안 하므로), 여기서는
그 이름이 곧 **행의 정체**다 — 어느 대화인지 사람이 알아보는 유일한 단서다. 실측 12개
중 9개가 사용자 이름이었다. 대신 `Session.Name` 은 확장 상태·순서 맵·커서가 모두 키로
쓰므로 충돌하는 것에만 짧은 sessionId 를 붙인다(`uniqueRunNames`).

**`Attached` 는 여기서 «tmux 로 갈 수 있다»는 뜻이다.** 목록에서 이름이 accent 색으로
뜨는 것이 늘 «아무것도 시작하지 않고 갈 수 있는 행»을 뜻해 왔으므로, 컬럼을 하나도 안
쓰고 enter 가 «가기»인지 «시작하기»인지 말해 준다.

### 켜질 때 집 없는 대화를 전부 입양한다

`--claude` 는 시작할 때 **tmux 세션이 없는 대화에 전부 세션을 만든다**
(`AdoptClaudeSessions`, `tmux/claude_sessions.go`). 행마다 `enter` 를 눌러야 했던 것을
뒤집은 것이고, 목적은 herdr 등에 흩어진 작업을 mux 안으로 들여와 **평범한 `mux` 목록도
같이 완성되게** 하는 것이다.

**`--fork-session` 을 쓰지 않는 것이 이 기능이 폭주하지 않는 유일한 이유다.** 포크한
자식은 새 `sessionId` 를 받고 **상태 파일 어디에도 부모를 가리키는 필드가 없다**(전체 키를
확인했다). 그래서 포크로 입양하면 원본은 다음 실행에도 여전히 «tmux 밖»이라 또 만들고,
`wai-plan-2`, `wai-plan-3` … 이 끝없이 늘어난다. 실제로 그 형상을 현장에서 봤다 — 손으로
enter 를 눌러 만든 포크 세션 옆에 원본이 그대로 남아 있었다. 같은 id 로 `--resume` 하면
새 프로세스가 같은 `sessionId` 로 상태 파일을 쓰므로 다음 스캔에서 `preferRun` 이 둘을 한
행으로 접고 tmux 쪽을 고른다. **디스크에 아무것도 기억하지 않아도 두 번 입양되지 않는다.**

**그 대신 `AdoptableRuns` 는 «끝난 턴»만 고른다.** 같은 transcript 을 두 프로세스가
들고 있어도 괜찮은 근거는 하나뿐이다 — 버려진 쪽이 아무것도 쓰지 않는다는 것. 실측:
두 대화가 herdr pane 과 tmux pane 에서 몇 시간 동안 동시에 살아 있었고 transcript 은
파싱 실패 0 이었다. `AIStateWorking` 은 남의 턴 한가운데고, `Approval` 은 그쪽이 물어
놓고 기다리는 중이며, `Shell` 은 배경 명령이 살아 있다는 뜻이다. 셋 다 건드리지 않는다 —
**취향이 아니라 위 근거의 전제다.** 수동 `enter` 는 그 셋도 커밋할 수 있고, 거기서만
`ClaudeBusyElsewhere` 가 참이 되어 포크한다.

**생성은 순차이고, 한 건마다 벽시계 초가 바뀌기를 기다린다.** 둘 다 강제다.
순차인 이유는 `freeSessionName` 이 호출마다 `list-sessions` 를 다시 읽고 예약을 갖지
않아서다 — 병렬이면 같은 스냅샷을 보고 같은 이름을 골라 뒤엣것이 `duplicate session` 으로
죽는다. **초를 기다리는 이유는 세션 생성 «뒤에» 도는 것 때문이다**: tmux 가
`session-created` 를 쏘고, 이 사용자의 설정에서는 그것이 tmux-resurrect 저장을 부른다.
그 저장본은 파일명이 초 단위이고 쓰기가 원자적이지 않다(truncate 한 번 + append 두 번).
한 초에 여러 개가 겹치면 한 파일에 섞여 들어가고, 사용자의 `.tmux.conf` 주석이 그 사고를
이미 실측해 뒀다 — pane 줄의 절반이 중복되고, 그 파일로 복원하면 pane 이 두 배가 된다.
초를 넘겨 주면 저장본마다 이름이 달라지고, **mux 는 그 플러그인에 대해 아무것도 몰라도
된다**(`save.sh` 를 직접 부르는 대안을 버린 이유다).
실측 확인: 7건이 6초에 끝났고 저장본 7개가 초마다 하나씩, pane 줄 중복 0.

대가는 대화 하나당 1초이고 **한 번뿐이다** — 자기 제한적이라 다음 실행은 아무것도 만들지
않는다. 그래서 `cmd/mux` 의 `adoptClaudeSessions` 는 만들 게 없으면 **한 마디도 하지
않고**, 있을 때만 건별로 한 줄을 찍는다. 설명 없는 6초는 멈춘 것으로 읽힌다.

**`ui` 가 아니라 `cmd/mux` 에서, `runTUI` 앞에 돈다.** 이유가 셋이고 하나만으로도
충분하다: 순차 실행이 평범한 루프로는 공짜지만 `tea.Batch` 로는 불가능하고, `ui` 에는
mock runner 가 없어 Update 에서 tmux 를 만지면 `go test ./ui` 가 개발자의 서버에 세션을
만들며, `Model` 의 resume 슬롯은 하나뿐이라 배치를 실을 수 없다.

**끝나고 `ResetClaudeRunCache()` 를 부른다.** 스캔 캐시가 1초인데 세션은 그 안에 생기므로,
안 비우면 TUI 첫 로드가 «생기기 전»의 스냅샷을 보고 같은 대화를 또 집 없는 것으로 그린다.

**갓 만든 세션에도 패널이 붙는다.** 처음에는 안 붙는다고 적었는데 틀렸다 — 격리 서버(클라이언트
없음)에서 잰 80x24 를 보고 폭 게이트에 걸린다고 판단했지만, 클라이언트가 붙어 있는 실제
서버에서는 새 창이 그 클라이언트 크기(269)를 물려받아 게이트를 통과한다. 세션마다 패널이
하나씩 생기는 것은 mux 의 평소 동작이므로 결함은 아니지만, **7개를 입양하면 `mux watch`
프로세스도 7개 늘어난다**는 것은 알고 있어야 한다.

### AO 가 관리하는 대화는 입양도 Enter resume 도 하지 않는다

**위 절의 전제가 깨지는 곳이다.** 같은 id 로 `--resume` 해도 괜찮은 근거는 «버려진 쪽이
아무것도 쓰지 않는다» 하나뿐인데, Agent Orchestrator(AO, LADO 포크 포함)가 띄운 워커·
오케스트레이터 대화는 턴 사이에 `idle` 로 보여도 AO 가 원래 프로세스에 다음 메시지를
계속 보낸다. 입양하거나 Enter 로 resume 하면 같은 대화 id 를 두 프로세스가 잡는다.
이슈 #1 에서 본 것(2026-11-23): 워커는 cwd `~/.ao/data/worktrees/<프로젝트>/<브랜치>`,
오케스트레이터는 `~/.ao/data/worktrees/<프로젝트>/orchestrator/<이름>` 이었고 둘 다 tmux
밖·`idle` 이라 `AdoptableRuns` 의 조건에 맞았다.

**판정은 cwd 다** — AO 데이터 폴더 아래인가(`ClaudeRun.AOManaged`). 상태 파일의
`entrypoint` 로는 못 가른다: 워커가 `cli` 였다(오케스트레이터는 `sdk-ts`). `/proc/<pid>/environ`
의 AO 변수나 부모 프로세스 이름으로 가르는 안은 버렸다 — Linux 전용이고, 대화마다 파일을
하나 더 읽으며, 권한에 따라 못 읽는다. (부모 사슬은 «다른 tmux 서버·herdr 안인가» 라는 다른 물음에는
쓴다 — 그 물음에는 cwd 같은 다른 단서가 없다. 아래 «다른 tmux 서버·herdr 안의 대화는 부모 사슬로 가린다».) (붙을 AO 세션 id 는 이 판정이 끝난 AO 대화에 대해서만
environ 에서 읽는다 — 아래 «AO 대화는 `ao attach` 로 본다». 거기서는 못 읽으면 붙지 못할 뿐이다.)

**뿌리는 합집합이다.** 기본값 `~/.ao/data`(`homeDir()` 로 구해 테스트의 임시 home 을
따른다)와 절대 경로일 때의 `AO_DATA_DIR`. `AO_DATA_DIR` 가 기본값을 대체하지 않는 것은
놓치는 쪽이 비싸서다 — 같은 id 를 두 프로세스가 잡는다. 잘못 막는 쪽의 값은 `~/.ao/data`
아래에서 사람이 직접 연 대화를 mux 가 열어 주지 않는 정도이고, 그 대화는 손으로
`claude --resume` 하면 된다. mux 와 AO 가 같은 환경을 본다는 보장도 없다. 뿌리마다
`filepath.EvalSymlinks` 로 푼 경로도 넣는다 — Claude 가 적는 cwd 는 물리 경로라 home 이나
데이터 폴더가 심링크인 기계에서는 논리 경로만으로 놓친다. cwd 쪽은 풀지 않는다(폴더가
이미 없을 수 있고 대화마다 stat 이 든다). 비교는 경계가 있다(`cwd == root` 이거나
`root + 구분자` 로 시작) — `~/.ao/data-backup` 은 걸리지 않는다. 빈 값·상대 경로·`/` 인
`AO_DATA_DIR` 는 버린다(`/` 를 받으면 모든 대화가 막힌다).

**판정은 `tmux` 스캔에, 표시는 `ui` 에.** `scanClaudeRuns` 가 스캔당 한 번 뿌리를 구하고
(1초 TTL 뒤라 대화마다 더 읽는 파일이 없다) 대화마다 `AOManaged` 를 싣는다. 환경과 파일을
읽는 일은 층 규칙상 `tmux` 의 몫이고, `ui` 에는 목 러너가 없어 `ui` 가 환경을 읽기 시작하면
`go test ./ui` 의 답이 기계마다 달라진다. 그래서 `ui` 는 필드만 읽고, 제로값 false 가
예전 동작이다. 필드를 읽는 곳은 `AdoptableRuns`·`claudeSource.Activate`·`elsewhereNotice`
셋뿐이다 — 보관함·폰 화면·`mux agent` 는 이 판정과 무관하다.

**목록에서 숨기지 않는다.** 돌고 있는 대화를 보여 주는 유일한 목록이다. 대신 미리보기가
«AO 가 관리하는 대화라서 여기서 열지 않는다» 고 말하고, `claude --resume …` 명령은 싣지 않는다
— 그 칸은 Enter 가 하는 일을 적는 자리라 명령을 보이면 손으로 치라는 권유가 된다. `ao attach` 로
붙을 수 없으면 Enter 는 상태 줄(`notice`)에 이유를 남기고 mux 를 닫지 않는다(붙을 수 있을 때는 아래
절). 작업 중인 AO 대화도 포크하지 않는다 —
포크는 id 가 달라 원래 프로세스와 충돌하지 않지만 AO 가 쓰는 worktree 에서 둘째 Claude 가 돈다.
`cmd/mux` 는 건너뛴 수를 찍지 않는다(«만들 게 없으면 한 마디도 하지 않는다»). 이미 잘못
입양되어 tmux 에 떠 있는 AO 대화는 그대로 그 세션으로 간다 — 닫는 일은 사용자 몫이다.

지키는 테스트: `TestAdoptableRunsSkipsAOManagedConversations`(하위 일곱 개 — 기본 폴더,
`AO_DATA_DIR`, 둘의 합집합, 형제 접두어, 평범한 폴더, 심링크 뿌리, 상대 경로·`/` 무시),
`TestAdoptClaudeSessionsLeavesAOManagedAlone`, `TestClaudeEnterRefusesAnAOManagedConversation`,
`TestClaudePreviewSaysAOManagedAndOffersNoResume`, `TestClaudeEnterStillGoesToAnAOManagedConversationInTmux`.

### AO 대화는 `ao attach` 로 본다

**대화를 여는 것이 아니라 AO 의 터미널에 붙는다.** AO 의 터미널 모드 세션(오케스트레이터·워커)은 AO 의
pty-host 에서 도는 Claude Code TUI 다. 위 절대로 그 대화를 여기서 다시 열면(`claude --resume`) 같은 id 를 두
프로세스가 잡아 대화가 갈라진다. `ao attach <AO 세션 id>`(LADO 이슈 #24 로 잡힌 명령)는 그 pty 의 화면에 붙는
것이라 프로세스가 하나뿐이다. 그 명령이 약속하는 것(이슈 #24 의 수용 기준): `Ctrl-]` 로 떨어지면 0, 세션
터미널이 끝나도 0, 채팅 모드·끝난·없는 세션과 표준 입력이 터미널이 아닐 때는 이유를 말하고 0 이 아닌 코드.
LADO 모드 프로젝트의 워커는 저절로 보기 전용이다. **붙어 있는 동안 AO 의 PTY 크기는 그 터미널을 따른다**
(데스크톱 앱은 줄여 그린다). 2026-11-29 현재 이 기계의 ao 에는 attach 가 없다(`ao attach --help` 가
«unknown command "attach"» 와 함께 1) — 그래서 지금은 위 절의 거절이 그대로이고, ao 가 attach 를 갖추는 날
mux 를 고치지 않고 켜진다.

**쓸 수 있는지는 켤 때 한 번 묻는다.** `ao attach --help` 가 0 으로 끝나면 있다(`tmux.AOAttachAvailable`,
러너를 거치고 3초 제한, 이 기계에서 6ms). `cmd/mux` 의 `--claude` 갈래가 한 번 묻고 `ui.NewClaudeModel(aoAttach)`
에 넣는다 — 틱 경로에서 프로세스를 띄우지 않고, `ui` 에는 목 러너가 없다. 제로값 false 가 예전 동작이라
`go test ./ui` 는 진짜 ao 를 부르지 않는다. 목록을 연 뒤에 ao 를 바꿨으면 mux 를 다시 열어야 한다.

**AO 세션 id 는 그 Claude 프로세스의 환경에 있다.** `AO_SESSION_ID`(2026-11-29 실측: 오케스트레이터 pid 2183453 의
`/proc/<pid>/environ` 에 `agent-orchestrator-fork-1`, 다른 둘도 `water_ai-4`·`agent-orchestrator-fork-17`). 채팅 모드
AO 세션은 `~/.claude/sessions/` 에 나타나지 않아 행이 없다. 스캔(`scanClaudeRuns`, 1초 TTL)이 **AO 대화에
대해서만** 읽어 `ClaudeRun.AOSessionID` 에 싣는다. 판정에 environ 을 버린 이유(Linux 전용, 파일 하나, 권한)는
여기서는 비용이 작다 — AO 행만 읽고, 못 읽으면(다른 OS, 프로세스 없음) 빈 값이라 지금처럼 거절할 뿐이다.
값은 모양을 검사한다(`validAOSessionID`: 첫 글자 영문자·숫자, 나머지 영문자·숫자·`-`·`_`·`.`, 128자까지).
tmux 명령줄과 `ao attach` 의 인자로 가는 값이라 `-` 머리·공백·`;`·`#`·따옴표를 들이지 않는다. 시험의 이음새는
`aoSessionIDOf` 이고, `withClaudeSessions` 가 기본을 «못 읽음» 으로 바꿔 둔다.

**Enter 의 갈래.** tmux 안에 있으면 그 세션으로 간다(그대로). 밖이면 `ao attach` 가 있고 id 를 읽었을 때만
`aoAttachRequest{AOSession, Dir}` 를 세우고 `tea.Quit` 한다. 둘 중 하나가 없으면 거절하고 상태 줄이 어느 쪽인지
말한다(«viewing it needs ao attach» / «no AO session id to attach to», 이유를 앞에 둔다 — 68칸 팝업에서는 줄 끝이 잘린다). 미리보기도 같은 갈래로, 붙을 수 있으면
Enter 가 칠 명령(`ao attach <id>`)과 «AO 가 계속 몬다, 둘째 사본이 아니다, 붙어 있는 동안 크기를 따른다, `Ctrl-]`
로 떨어진다» 를 적고, 없으면 위 절의 설명에 무엇이 있어야 붙는지 한 줄을 더한다.

**`resumeRequest` 를 다시 쓰지 않는다.** 그것을 소비하는 `cmd/mux` 는 늘 새 세션을 만들고 이름이 겹치면 `-2` 를
붙인다(`CreateSessionWithCommand`) — 겹치는 것은 다른 대화라서 맞는 답이다. 여기서는 같은 AO 세션을 보는 세션이
이미 있으면 그리로 가야 하고, 명령도 `ui` 가 아니라 `tmux` 가 짓는다. `Forked`·`Args` 는 뜻이 없다. 그래서 요청이
따로이고(`Model.AOAttachRequest`), `Activate` 는 세 답을 담는 `activation` 을 돌려준다.

**세션은 `tmux.OpenAOAttach` 가 찾거나 만든다**(TUI 가 끝난 뒤 `cmd/mux` 에서).
- 이름은 `ao-<SafeSessionName(id)>` 이다. 명령은 `sh -c '<글>' sh <id>` 이고 글에 사람이 쓴 글이 없다. `ao attach "$1"` 이
  0 이 아닌 코드로 끝나면 이유(ao 가 찍은 것)를 보인 채 «Press Enter to close» 로 기다리고, 0 이면 그냥 끝나 pane 이
  닫힌다. ao 는 mux 의 PATH 로 찾는다 — new-session 은 부른 쪽의 PATH 를 넘긴다(tmux-assumptions 20·21절, e2e 의
  가짜 ao 는 TUI 의 PATH 에만 있다).
- **이미 그 id 를 보는 세션이 있으면 그리로 간다.** 둘째 ao attach 는 AO 의 PTY 크기를 두 터미널이 다투게 만든다.
  찾는 열쇠는 이름이 아니라 **pane 의 표식** `@mux_ao_attach=<id>`(pane 옵션)이고, 살아 있는(`pane_dead` 0) pane 만 친다.
  이름으로 찾으면 재부팅 뒤 틀린다: resurrect 는 사용자 옵션을 저장하지 않고(`tmux/panel.go` 의 `panelTitle` 주석),
  이 사용자의 `@resurrect-processes` 에 ao 가 없어서, 저장 때 살아 있던 `ao-<id>` 는 옛 화면이 그려진 맨 셸로
  돌아온다. 그리로 가면 멈춘 AO 화면을 보게 된다. 그때는 `-2` 로 새로 만들고, 남은 셸은 사용자 몫이다.
- **패널을 붙이지 않는다.** 패널이 붙으면 ao attach pane 이 닫혀도 패널이 남아 세션이 살아 있고(다음 Enter 가
  패널뿐인 창으로 간다), AO 의 PTY 도 패널 폭만큼 좁아진다. 막는 자리가 셋이다.
  - 만들 때의 `after-new-session` 훅은 **창 폭으로만** 피한다(80x24 — 패널 기준 140 아래, `mux task` 의 120 과 같은
    수). 그 훅은 같은 명령 목록의 다음 명령보다 먼저 돌아서 표식을 보지 못한다(2026-11-29 3.8 실측, tmux-assumptions
    22절 — 훅이 읽은 값이 `ao=[] off=[] w=80`).
  - 클라이언트가 들어올 때의 훅(client-attached·client-session-changed·client-resized…)은 표식이 막는다. 표식은
    new-session 과 **한 명령 목록**이라 클라이언트가 붙기 전에 달린다. 실측(2026-11-29): 패널 끄기 표식을 뺀 빌드로
    e2e 를 돌리자 그 세션의 pane 이 2 가 되고 ao attach 가 끝나도 세션이 닫히지 않았다.
  - 표식은 **둘 다** 본다 — 창의 `@mux_panel_off` 와 pane 의 `@mux_ao_attach`(`TogglePanel` 의 auto 경로가
    `windowHoldsAOAttach` 로, 패널을 새로 열려고 할 때만 list-panes 한 번). 2026-11-29 22:44 사용자 서버에서 만든 지
    1초 뒤 그 세션에 패널(`mux watch`, 22:44:03)이 붙었고, pane 표식은 남았는데 창 옵션은 하나도 없었다. 원인은 찾지
    못했다. 같은 훅·크기 설정(`window-size latest`, `aggressive-resize on`, `default-size 80x24`, `pane-border-format`
    의 `mux border`, `base-index 1`)을 단 격리 서버에서 맨 터미널의 attach-session(사용자의 흐름 — ssh 의 맨 셸에서
    `mux --claude`), tmux 안의 switch-client, 앞선 입양 다섯 건과 `session-created` 의 느린 저장 흉내까지 재현해 봤지만
    매번 pane 1, 표식 둘 다 그대로였다. 창 표식을 지우는 코드는 손으로 여는 길(`prefix + a` → `TogglePanel(auto=false)`
    → `SetPanelDisabled(false)` 의 `set-option -wu` 뒤 split)뿐이고, 본 모양(창 표식 없음·패널 있음)이 그 길이 남기는
    것과 같지만 그 키를 눌렀다는 근거는 없다. 그래서 창 표식 하나에만 기대지 않는다. 손으로 연 것은 그대로 결정이다 —
    그 세션은 ao attach 가 끝나도 남고, 다음 Enter 는 살아 있는 표식이 없어 `-2` 를 만든다.
- **창은 붙은 클라이언트의 크기를 따른다.** 창의 `window-size` 를 `latest` 로 단다(같은 명령 목록). 전역이 `manual` 인
  서버에서는 창이 default-size(`-x`·`-y` 가 세션에 단 80x24)에 머물러 ao attach 가 AO 의 PTY 를 80x24 로 붙잡았다
  (2026-11-29 격리 서버 실측 — 전역 latest·smallest·largest 는 236x51 클라이언트에 236x50 으로 커지고 manual 만 80x24.
  e2e 의 셋째 경우가 이것을 지킨다). 이 사용자의 설정은 `latest` 라 걸리지
  않지만, 붙잡히는 쪽이 AO 의 데스크톱 화면이라 값을 정해 둔다.
- `Ctrl-]` 로 떨어져 세션이 닫히면 클라이언트가 어디로 갈지는 tmux 의 `detach-on-destroy` 가 정한다(이 사용자는 off —
  다른 세션으로 간다. 기본값 on 이면 클라이언트가 떨어진다).
- attach 가 실패하면(`switch-client` 할 클라이언트가 없는 드문 경우) 만든 세션은 뒤에 남아 AO 의 PTY 를 80x24 로
  붙잡는다. 닫는 일은 하지 않는다 — 세션을 죽이는 길을 하나 더 만들 만한 경우가 아니다.

**입양은 계속 AO 행을 건너뛴다.** `ao attach` 가 있어도 `AdoptableRuns` 는 그대로다 — 뒤에서 도는 ao attach 는
아무도 보지 않는 80x24 로 AO 의 PTY 크기를 붙잡아 데스크톱 화면을 계속 줄여 놓는다. Enter 를 눌렀을 때만 연다.

**평범한 목록에서 그 세션은 그 AO Claude 로 보인다.** `ao-<id>` 의 pane 에서 도는 것은 ao 지만, 상태 스캔
(`ClaudeStatuses`)이 그 AO 세션의 Claude 상태를 그 세션에 건다 — 목록·미리보기·패널·테두리·`mux status` 의 도구 아이콘,
상태 글리프(⏳ ❗ ✅)와 상태 나이. 잇는 열쇠는 위의 둘(environ 의 `AO_SESSION_ID`, pane 표식 `@mux_ao_attach`)이고, 비용은
살아 있는 AO Claude 가 있을 때 스캔당 `list-panes -a` 한 번이다(ai-state.md «AO 화면을 보는 세션»). 그 매핑은 이 모드의
스캔(`scanClaudeRuns`)에 들이지 않았다. 들이면 AO 행이 «tmux 안의 대화» 가 되어 Enter 는 결과가 같지만(그 세션으로
간다) 보관이 그 대화를 그 세션의 것으로 집어, ao attach 세션을 닫고 나중에 `claude --resume` 으로 둘째 프로세스를 띄운다.
그래서 이 모드의 AO 행은 여전히 tmux 밖이고, Enter 는 그대로 `OpenAOAttach`(살아 있는 viewer 로 가기)를 거친다. 그
세션은 Claude 세션처럼 보여도 `mux agent` 의 대상이 아니고(agent-api.md), TUI 의 `p` 는 확인 줄 없이 거절한다.

지키는 테스트: `TestEnvValueReadsOneVariableFromEnviron`, `TestValidAOSessionIDKeepsOnlyPlainIDs`,
`TestTogglePanelAutoStandsDownInAnAOAttachWindow`(창 표식 없이 pane 표식만 있어도 훅은 물러나고, 손으로 열면 연다),
e2e `TestAOAttachSessionFollowsTheClientWithoutAPanel`(사용자 서버의 크기 설정 아래 236x51 클라이언트 — 창이 236x50 으로
커지고 pane 1. 창 표식을 지운 경우, 전역 manual 인 경우),
`TestScanReadsAOSessionIDOnlyForAOConversations`, `TestAOAttachAvailableAsksAOAttachHelp`,
`TestOpenAOAttachCreatesTheViewerSession`, `TestOpenAOAttachGoesToTheLiveViewer`,
`TestOpenAOAttachSkipsASessionThatIsNotItsViewer`, `TestOpenAOAttachRefusesABadID`,
`TestOpenAOAttachDropsADirectoryEndingInSemicolon`(tmux 는 «;» 로 끝나는 인자를 명령 구분으로 읽는다),
`TestAOAttachScriptWaitsOnlyOnFailure`(진짜 sh 와 가짜 ao), `TestClaudeEnterAttachesToTheAOSessionWhenAOAttachIsThere`,
`TestClaudeEnterRefusesAnAOConversationItCannotAttachTo`, `TestClaudePreviewSaysEnterAttachesWithAOAttach`,
`TestClaudePreviewSaysWhatAttachingNeeds`, `TestAdoptClaudeSessionsLeavesAOManagedAlone`(id 를 읽어도 입양하지 않는다),
e2e `TestClaudeModeAttachesToAnAOSession`(가짜 ao — 켤 때 묻는 한 줄과 OpenAOAttach 를 잇는 cmd/mux 는 단위 시험이
못 잡는다), `scripts/tmux-assumptions.sh` 22절. 목록에서 그 AO Claude 로 보이는 것: `TestClaudeRunsKeepTheAORowOutsideTmuxBesideAViewer`,
`TestParkKeyRefusesAnAOAttachSession`, e2e `TestAOAttachSessionShowsTheAOClaude`, 나머지는 ai-state.md 의 그 절.

### herdr 가 쥔 대화도 입양도 Enter resume 도 하지 않는다

**같은 꼴이다.** herdr-loop(`~/.claude/herdr-loop/`)는 idle 인 실행세션에 `herdr agent prompt` 로 다음 지시를 넣고,
사람도 그 herdr pane 에 계속 친다. 그래서 «버려진 쪽이 아무것도 쓰지 않는다» 가 성립하지 않는다. 이 절은
2026-11-24 에 사용자가 herdr 와 mux 를 함께 쓰기로 하면서 생겼다. 그 전까지 입양은 herdr 에 흩어진 일을 mux 로
들여오는 길이었는데, 함께 쓰면 herdr 에 둔 일은 거기 남아야 한다.

**판정은 herdr 에 먼저 묻는다.** (묻는 것으로 모자랐다 — 2026-11-29 에 herdr pane 안의 대화 둘을 agent list 가 알리지
않아 입양했다. 그래서 그 프로세스의 부모 사슬도 본다, 다음 절.) cwd 로는 못 가른다 — herdr pane 은 어느 프로젝트 폴더에서나 돈다. `/proc/<pid>/environ`
의 `HERDR_ENV` 는 AO 때 버린 이유(Linux 전용, 대화마다 파일 하나, 권한)가 그대로다. herdr 안에서 띄운 tmux 서버라면
그 pane 들도 그 변수를 물려받아 잘못 걸릴 수 있다(추론, 재지 않음). `herdr agent list` 의 `agent_session`(kind `"id"`)이 Claude 대화 id 를
그대로 준다(0.9.5 스키마도 같다).

**층 규칙 때문에 잇는 자리가 셋이다.** `tmux` 는 herdr 를 모른다. 그래서 `tmux.ExternalHolds` 라는 이름 없는
모양과 `SetExternalHolds` 훅만 두고, 스캔(`scanClaudeRuns`)이 스캔당 한 번 묻는다. 1초 TTL 이라 `--claude` 목록에서
초당 한 번이다. 답하는 것은 `herdr.ClaudeHolds` 이고, 둘을 잇는 것은 `cmd/mux` 의 `--claude` 갈래 한 줄이다.
- 제로값(아무것도 쥐지 않음)이 «꺼짐» 이다. 그래서 시험과 다른 명령은 지금까지와 같다.
- 잇는 한 줄은 단위 시험이 못 잡는다. e2e `TestClaudeModeLeavesHerdrHeldConversationsAlone` 가 가짜 herdr 로 본다.

**`ClaudeHolds` 가 답하는 네 경우**
| 상황 | 답 |
|---|---|
| herdr 가 없거나 서버가 꺼져 있다 | 쥔 것 없음 — 비용 0. 서버가 없으면 herdr 는 stdout 을 비우고 오류 봉투를 **stderr** 로 낸다(종료 코드 1, 0.9.5 실측, `scripts/herdr-assumptions.sh` 9절). 서버가 죽고 소켓 파일만 남은 경우도 같은 코드다. 러너가 stderr 를 오류에 붙이므로 거기서 `server_not_running` 을 찾는다 |
| 대화 id 를 알린 Claude 에이전트 | 그 id 를 쥔 것이다 |
| id 를 알리지 않은 Claude 에이전트 | 그 폴더(`cwd`·`foreground_cwd`)의 tmux 밖 대화를 모두 쥔 것으로 본다. kind `"path"` 도 여기다. herdr 의 Claude 통합(`herdr integration install claude`)이 빠졌거나 아직 보고하기 전이다 |
| 그 밖의 실패, 2초 안에 답이 없음 | «못 읽음»(`Unknown`) — tmux 밖 대화를 모두 쥔 것으로 본다(`HeldUnsure`) |

놓치는 쪽이 비싸다(같은 id 를 두 프로세스가 잡는다). 잘못 막는 쪽은 Enter 한 번이 거절될 뿐이고, 그 대화는 herdr
에서 열면 된다. tmux 안의 대화는 묻지 않는다 — Enter 가 그 세션으로 갈 뿐이다.

**표시는 AO 와 같다.** 목록에서 숨기지 않고, 미리보기는 «herdr 가 쥐었다(또는 읽지 못했다)» 고 말하며 resume 명령을
싣지 않는다. Enter 는 상태 줄에 이유를 남기고 mux 를 닫지 않는다.

지키는 테스트: `TestAdoptableRunsSkipsConversationsHeldElsewhere`(하위 여섯), `TestHoldsLeaveConversationsInTmuxAlone`,
`TestAdoptClaudeSessionsLeavesHerdrHeldAlone`, `herdr/holds_test.go` 의 일곱(픽스처, 폴더 대체, 폴더의 정리·심링크 꼴, 못 읽음, 서버 없음 —
가짜 실행 파일과 진짜 러너, 멎은 서버의 제한 시간, herdr 없음), `TestClaudeEnterRefusesAHerdrHeldConversation`,
`TestClaudePreviewSaysHerdrHoldsItAndOffersNoResume`, `TestClaudeEnterStillGoesToAHerdrHeldConversationInTmux`, e2e
`TestClaudeModeLeavesHerdrHeldConversationsAlone`.

### 다른 tmux 서버·herdr 안의 대화는 부모 사슬로 가린다

**본 것(2026-11-29 22:43).** `mux --claude` 를 켜자 대화 다섯을 입양했는데, 다섯 모두 원래 프로세스가 다른 곳에서
살아 있었다 — 대화 하나를 프로세스 둘이 쥐었다.
- 셋은 **다른 tmux 서버** 안이었다. 소켓 `/tmp/tmux-1000/default`, 서버 pid 1747499 — 이 사용자의 서버는
  `TMUX_TMPDIR=~/.local/state/tmux` 라 소켓이 `~/.local/state/tmux/tmux-1000/default` 다. 부모 사슬은 claude ← zsh ←
  `tmux: server`(1747499). 그 서버는 11-27 에 시험이 잘못 띄운 것이고 resurrect 가 사용자 세션을 거기 복원했다.
  사용자는 그 서버를 끄지 않기로 했다 — mux 는 그 서버에 아무것도 하지 않고, 거기 대화를 건드리지 않을 뿐이다.
- 둘은 **herdr** pane 안이었다(claude ← zsh ← `herdr`(314038, `herdr server`)). herdr 의 agent list 가 그 둘을 쥔
  것으로 알리지 않았다(`ClaudeHolds`).

**상태 파일로는 못 가른다.** 다른 서버 안의 Claude 도 `tmux` 칸(«세션:@창.%pane»)을 적는다. 스캔은 그 pane id 를 쓰는
서버의 pane 목록에서 찾는데(`claudeSessionName`), 다른 서버의 pane 은 거기 없으니 «tmux 밖» 이 된다. pane id 는 서버마다
%0 부터라 겹칠 수도 있지만, 그 경우는 pid 검사(`pidInPane`)가 이미 남의 pane 으로 가른다. 쓰는 서버는 다른 서버를 모른다.

**판정은 그 프로세스의 부모 사슬이다** (`tmux/claude_holders.go`). tmux 밖 대화의 Claude pid 에서 `/proc/<pid>/stat` 의
ppid 를 따라 올라가며 고리마다 comm 을 본다. comm 은 같은 stat 줄의 둘째 칸에서 읽는다 — `/proc/<pid>/comm` 과 같은
값(커널의 task comm)이라 고리마다 파일 하나로 끝난다. 가장 가까운 것이 이긴다:
- comm 이 `tmux: server` 이고 **쓰는 서버가 아니면** → `another tmux server (<소켓>)`. 쓰는 서버면 거기서 멈춘다 — mux 가
  닿는 서버이고, 그 서버를 띄운 것(herdr pane 따위)은 이 대화를 쥐지 않는다. 쓰는 서버의 pid 는
  `display-message -p '#{pid}'` 이고(러너를 거친다), 스캔에 많아야 한 번, 사슬에 tmux 서버가 보일 때만 묻는다. 못 읽으면 0
  이라 어느 tmux 서버든 다른 서버다 — 놓치면 같은 id 를 두 프로세스가 잡고, 잘못 막으면 Enter 한 번이 거절될 뿐이다.
- comm 이 `herdr` → `herdr`.
- 이름 속 소켓은 그 Claude 프로세스가 물려받은 `TMUX`(«소켓,서버 pid,세션», tmux-assumptions 23절)에서 읽고, pid 칸이 사슬의
  서버와 같을 때만 믿는다(물려받은 낡은 값일 수 있다). 아니면 `another tmux server (pid N)`.

**ExternalHolds 와의 순서.** herdr 가 분명히 «쥐었다» 고 답한 대화는 그대로 둔다. 아무도 답하지 않았거나 herdr 를 읽지
못해 «쥐었다고 본»(`HeldUnsure`) 대화에만 사슬이 답한다 — 사슬이 찾으면 분명한 답이다. tmux 안의 대화와 AO 대화는 사슬을
읽지 않는다(앞은 Enter 가 그리로 갈 뿐이고, 뒤는 이미 막혔다).

**쥔 것은 대화다.** 같은 id 를 tmux 밖 프로세스 둘이 쥐면 행은 하나(`preferRun` — 더 최근 쪽)인데, 그 가운데 하나라도
다른 곳이 쥐었으면 남은 행도 쥔 것으로 싣는다. 맨 터미널 쪽 행이 남았다고 입양하면 셋째 프로세스가 된다. herdr 의
id 답(`ExternalHolds.IDs`)이 원래 대화 단위였던 것과 맞춘다. 쓰는 서버 안의 사본이 있으면 그 행은 tmux 행이고 Enter 는
그리로 간다(그대로).

**모르면 지금 동작이다.** 프로세스 표를 못 읽거나(Linux·macOS 가 아님 — macOS 는 sysctl 로 읽고 서버의 comm 을 맞춰 적는다, [macos.md](macos.md)) 프로세스가 이미 없으면 사슬은 nil 이고 쥔 것이 없다. herdr 의
«못 읽음» 을 «쥐었음» 으로 보는 것과 반대인데, 여기서 «모름» 을 쥔 것으로 보면 프로세스 표를 못 읽는 곳에서 모든 tmux 밖 대화가
영영 막힌다. 맨 터미널(사슬에 tmux 서버도 herdr 도 없음)의 대화도 지금처럼 입양한다.

**비용은 스캔 안에 있다.** 스캔은 `claudeRunTTL`(1초) 뒤에 있고, 사슬은 tmux 밖·AO 아님·아직 아무도 답하지 않은 대화에만
읽는다 — 대화마다 사슬 깊이만큼(이 기계에서 3~5개, 상한 32) 작은 파일이다. `/proc` 전체를 훑지 않는다.

**표시는 herdr 와 같다** (`HeldBy`). 목록에 남기고, 미리보기는 «held by …» 와 이유를 말하며 resume 명령을 싣지 않고,
Enter 는 상태 줄에 «held by … — not opened here, go to it there» 를 남긴다. 쥔 쪽의 이름은 한 번만 쓴다 — 소켓 경로가
들어 길고, 68칸 팝업에서는 줄 끝이 잘린다.

**시험 하네스의 결과.** 시험을 사용자의 tmux 안에서 돌리면 시험 프로세스의 자식은 모두 사용자 서버 아래라, 격리 서버에서
보면 «다른 tmux 서버» 다. 그래서 e2e 의 «tmux 밖 대화» 흉내는 고아 sleep 이다(`orphanSleep` — sh 가 먼저 끝나 subreaper 의
자식이 된다). 단위 시험은 사슬을 이음새(`procAncestors`, `tmuxEnvOf`)로 주고, `withClaudeSessions` 의 기본은 «모른다» 다.

지키는 테스트: `TestParseStatLinkReadsCommAndParent`, `TestChainHolderNamesTheNearestHolder`,
`TestForeignServerLabelTrustsTMUXOnlyForThatServer`, `TestReadProcAncestorsWalksTheRealParentChain`(진짜 /proc),
`TestAdoptableRunsSkipsConversationsInAnotherTmuxServerOrHerdr`(쓰는 서버 pid 는 한 번만 묻는다),
`TestChainAnswersOnlyWhereNothingElseHas`, `TestAHeldCopyHoldsTheWholeConversation`,
`TestClaudeEnterRefusesAConversationInAnotherTmuxServer`, e2e
`TestClaudeModeLeavesConversationsInAnotherTmuxServerAlone`(둘째 격리 서버의 pane), `scripts/tmux-assumptions.sh` 23절,
`scripts/herdr-assumptions.sh` 10절(herdr 안에서만 돈다). 고친 빌드로 이 기계의 대화를 읽기만 한 스캔(2026-11-29)에서
위 다섯이 모두 `HeldBy`(셋은 `another tmux server (/tmp/tmux-1000/default)`, 둘은 `herdr`)였고 입양 후보가 아니었다.

### enter 의 뜻이 소스마다 다르다 — `sourceActivator`

`sessionSource` 에 얹지 않고 선택 구현 인터페이스로 뺐다. 세 소스의 답이 서로 무관하기
때문이다: 목록만 하는 소스는 커밋에 답이 없고(herdr), 행이 mux 가 닿는 곳에 있는
소스는 «어디»라고 답하고(tmux), 행이 아직 아무 데도 없을 수 있는 소스는 «어떻게
시작하는지»를 답한다(claude).

- tmux 가 들고 있으면 → **간다.** 아무것도 시작하지 않는다. 세션까지만 지목하는데,
  `AttachToSession` 은 창·pane 을 인덱스로 다루고 Claude 는 id(`@2`, `%4`)로 기록하기
  때문이다 — 대화를 든 pane 은 억지 상황이 아니면 이미 active 다.
- 아니면 → **여기서 시작한다.** 기본은 **같은 id 로 `--resume`** 이다(위 절 참조).
  예외는 `ClaudeBusyElsewhere` — 다른 데서 «지금 작업 중»인 대화뿐이고, 거기서만
  포크한다. 살아 있다는 것만으로는 부족하다: 위험한 것은 살아 있는 사본이 아니라
  «쓰고 있는» 사본이다.
- 단, AO 가 관리하는 대화(`AOManaged`)는 → **대화를 열지 않는다.** resume 도 포크도 하지 않는다.
  `ao attach` 가 있고 AO 세션 id 를 읽었으면 그 AO 세션의 화면에 붙고(`aoAttachRequest`), 아니면
  `Activate` 가 돌려준 거절 사유를 `activateCurrent` 가 상태 줄에 싣는다(위 두 절 참조).
  포크 판단보다 앞이고, tmux attach 보다 뒤다.

세션을 만드는 것과 붙는 것은 둘 다 **Bubble Tea 루프 밖**에서 일어난다. `Update` 는
`resumeTarget`(AO 대화면 `aoAttachTarget`)을 세우고 `tea.Quit` 할 뿐이고, `cmd/mux` 가 그것을 본다 — `attachTarget`
이 늘 그래 왔던 것과 같은 이유다.

**오른쪽 칸을 비워 두는 것이 첫 버전이었고 틀렸다.** 열 중 일곱이 tmux 밖이라 목록이
설명하는 칸이 대부분 비어 있었고, 빈 칸은 «다른 데 있음»이 아니라 고장으로 읽힌다.
커밋하기 전에 읽는 칸이므로 `elsewhereNotice` 가 거기에 enter 의 결과를 적는다 —
포크한다는 것과 왜 그러는지까지. 행만 보고 추론할 수 있는 내용이 아니다.

**쓰기 키를 막는 기준은 `readOnly` 가 아니라 `writesBlocked()`(= 소스가 설정됨)다.**
생성·종료·이름변경·메모는 전부 tmux 세션에 대한 동작인데, 행이 다른 것을 뜻하면 대상이
없다. enter 가 되느냐는 다른 질문이고, 그래서 검사도 따로다.

**제목과 안내 줄은 소스가 직접 말한다**(`sourceChrome`). 목록이 아래에서는 herdr 라고
하면서 바로 위 제목은 `tmux sessions` 라고 하던 것이 그 둘이 갈라져 있었기 때문이다.

**`CreateSessionWithCommand` 은 `list-sessions` 를 한 번 부른다.** 후보마다
`has-session` 을 치는 것이 처음이었고, 그건 최대 98번의 왕복인 것보다 «답할 수 없는
tmux»와 «비어 있는 이름»이 구분되지 않는 것이 문제다. 목록을 한 번 읽으면 «서버 없음»이
«세션 없음»이 되는데, 여기서는 그게 맞는 답이다. 이름이 겹치면 접미사를 붙이고 **실제로
만든 이름을 돌려준다** — tmux 는 중복을 거부만 하고 골라 주지 않으므로, 그대로 두면
enter 가 그냥 실패하는 것으로 보인다.
