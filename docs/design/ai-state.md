# AI 배지와 Claude 상태·비용

> 관련 코드: tmux/aitools.go, tmux/claude_status.go, tmux/claude_activity.go, tmux/claude.go, tmux/proc.go, tmux/ao_attach.go (addAOViewerStatuses), ui/status.go, ui/list.go
>
> 원래 루트 `CLAUDE.md` 의 절이었다(2026-10-14 분리, 본문은 그대로). 본문의 «이 파일»·«위/아래 절»은 `docs/design/` 의 다른 문서일 수 있다 — 색인은 `docs/design/README.md`.

## One AI badge, two facts

AI CLI detection is a single feature, not a generic layer with a Claude feature bolted beside it. `tmux/aitools.go` owns all of it: `aiToolMap` (which tools exist, their icon and color) *and* `AIState` (`None`/`Working`/`Approval`/`Ready`) with `AIState.Icon()` (`⏳`/`❗`/`✅`).

**The rule: a live state glyph replaces the tool icon, it never sits beside it.** `ui/status.go`'s `aiGlyph` is the one place that decides, and `ui/list.go`, `ui/preview.go`, and `mux status` all go through it. A separate state column would repeat what the tool icon already says, since only a detected AI CLI can have a state. Keep it that way when adding anything state-related.

The badge cell is padded to `badgeWidth` (2) even when empty, because state glyphs measure 2 and tool icons measure 1 — that padding is what keeps the git branch in one column across every row.

**The list is a table, and its columns are decided once per render.** `renderListView` computes `sessionNameWidth` and `anyOrdered` over the *whole* list rather than the visible slice, then hands both to every row: a column sized per row, or per screenful, would move the names as you scrolled. The name leads because it is what the eye looks for; the age, badge and branch follow it in fixed columns so the list is scanned down rather than read across, and the branch is flush right and is the first thing to yield when the row runs out of room.

Two markers became colours instead of columns, which is what freed the gutter from twelve cells to two. The attached session is its name in `colorAccent` (`nameColor`), the active window or pane likewise (`activeColor`) — a marker column costs every row a cell to say something about one of them. The `#3` order label is drawn only when some session in view carries an order.

The list's elapsed column shows the *state's* age for a session with live state (`sessionAge`) and the session's creation age otherwise, and **the recent sort keys off that same value** — `sortedSessions`' default branch, matching the panel's `sortByDisplayedAge`. It used tmux's `session_activity` and that is a different clock: measured on a live server, activity ran 40s → 53s → 1m → 52m in order while the column beside it read 39s, 1m, 28h, 5m, so a correctly sorted list looked unsorted. The column takes the state color — with the glyph folded into the badge, that color is what still marks a blocked row at a glance.

(이 절은 한때 `session_activity` 가 «pane 이 무언가 그렸다는 뜻» 이라고 적었는데 틀렸다. 2026-11-03 격리 서버에서 3.8·3.4 모두 pane 출력과 `send-keys` 로는 움직이지 않았고, 붙기·`switch-client`·클라이언트의 키 입력으로만 움직였다 — «사람이 마지막으로 그 세션에 있던 때» 다. `scripts/tmux-assumptions.sh` 16절이 출력 쪽을 단언한다. 그래도 recent 가 이것을 쓰지 않는 이유는 위의 두 시계 문제 그대로다.)

**«상태의 나이» 는 화면 넷이 한 함수로 센다 — `stateSince` (`ui/status.go`).** 목록 행, 미리보기 머리줄(`aiStatusText`), 패널 행(`panelStateText`), pane 테두리(`BorderLine`)가 모두 이것을 쓰고, `sessionAge` 도 이것 위에 있다. idle 인 Claude 는 상태 파일의 `statusUpdatedAt`(`AISince`)이 아니라 대화 기록의 마지막 작업 시각(`AILastActive`)이다. 프롬프트에서 대화상자를 여는 로컬 명령은 `idle → waiting(dialog open) → idle` 을 실제로 거쳐 `statusUpdatedAt` 을 새로 쓴다. 2026-11-03 에 다른 세션의 Claude 가 테마를 바꾸려고 쉬던 세션마다 `/theme` 을 `send-keys` 로 보냈고, 전날 끝난 다섯 세션이 전부 «9분 전에 끝남» 이 되어 recent 가 보낸 순서대로 섰다. 기록에서 그 세션들의 마지막 작업은 18시간~4일 전이었다.

- **마지막 작업 줄** (`isWorkRow`, `tmux/claude_activity.go`): 메인 대화의 `assistant` 줄, 그리고 meta 가 아니고 `<command-name>`·`<local-command-…>`·`<bash-…>` 로 *시작하지* 않는 `user` 줄(프롬프트, `tool_result`, 중단 표시). `system` 줄(`away_summary`, `turn_duration`)은 세지 않는다. 태그는 머리만 본다 — 프롬프트 본문에 태그를 인용하는 일은 있다.
- **`AISince` 를 덮어쓰지 않는다.** 공유 이벤트 기록(`duplicateAt`, `tmux/eventlog.go`)은 «모든 프로세스가 같은 값을 읽는다» 는 전제로 (세션, 상태, since) 를 이벤트의 열쇠로 쓴다. 기록을 읽은 순간에 따라 달라질 수 있는 값을 거기 넣으면 패널끼리 이벤트가 겹친다. 턴 길이(`turnLength`)와 같은 상태의 새 프롬프트(`newPrompt`)도 `AISince` 다.
- **`statusUpdatedAt` 보다 늦지 않다.** 기록이 더 늦은 줄을 말하면 상태 파일이 아직 따라오지 못한 새 턴이다. 기록이 없거나 못 읽으면 0 이고 화면은 `AISince` 를 쓴다. raw `idle` 일 때만 채운다 — shell 에서 강등된 Ready 의 `statusUpdatedAt` 은 shell 이 시작된 때라 견줄 것이 다르다.
- **한계**: 작업 줄이 하나도 없는 대화(띄우고 아직 아무것도 안 시킨 세션, `/clear` 직후)는 견줄 것이 없어 여전히 `AISince` 다 — 거기에 `/theme` 이 들어가면 그 세션은 «방금» 이 된다. 응답이 한 줄도 붙지 않은 슬래시 명령(`<command-name>` 줄만 남은 스킬 호출)도 작업으로 세지 않는다. 읽기 실패는 캐시하지 않는다 — «작업 줄 없음» 으로 굳으면 쉬는 세션은 기록이 다시 바뀌지 않아 끝내 풀리지 않는다(`TestLastWorkAtDoesNotCacheAReadFailure`).
- **비용**: 기록은 수십 MB 까지 크다(관측 최대 39MB). 끝에서 64KB 부터 읽고 못 찾으면 네 배씩 넓혀 16MB 에서 멈춘다(실제 기록 8개에서 마지막 작업 줄은 끝에서 2~50KB). 파일의 크기·수정 시각이 그대로면 앞의 답을 다시 써서, 1초 TTL 의 상태 스캔마다 드는 것은 stat 하나다.
- `--claude` 목록(`parseClaudeRun`)도 같은 규칙이다. `mux status --json` 의 `since` 는 위젯이 읽는 공개 표면이라 상태 파일 값 그대로다.

## Claude live-state chain

Claude is the only tool that publishes live state, so `tmux/claude_status.go` is the sole producer of a non-zero `AIState`. It reads `~/.claude/sessions/*.json` — Claude Code's own state file, one per running session — and indexes them by tmux session name via each file's `tmux` field (`"<session>:@<win>.%<pane>"`) — `tmux` 칸이 없는 파일 가운데 AO 가 몰고 있는 Claude 만은 그 AO 세션을 `ao attach` 로 보는 세션에 건다(아래 «AO 화면을 보는 세션»). `ClaudeStatuses()` does one `os.ReadDir` per refresh behind a 1s TTL cache, and `ListSessions` hoists that single call out of its parse loop, so state arrives atomically with the session slice and needs no tick fan-out or `Model` cache.

Four things about this data are easy to get wrong:

- **The file is written only on status change, so mtime is not a heartbeat.** A crashed session leaves its file behind and would display as permanently busy. Liveness is `processAlive` (`tmux/proc.go`): signal-0 for existence, plus a best-effort start-time comparison against the file's `procStart` to catch PID reuse — `/proc/<pid>/stat` field 22 on Linux, a UTC `lstart` read through sysctl on macOS, the form Claude Code writes on each ([macos.md](macos.md)). A zombie (state `Z`) counts as dead — it answers signal 0 and keeps its start time, and an orphan whose PID 1 reaps nothing stays one for good ([task.md](task.md) «done»). Where the start time cannot be asked for (an OS that is neither) that half no-ops.
- **`status: "waiting"` means blocked on the user**, whatever `waitingFor` says; a finished turn sitting at the prompt reports `idle` instead. That mapping lives in `mapClaudeState`.
- **`status: "shell"` outranks both `idle` and `busy`, and it is sticky.** Claude reports it for as long as *any* background shell is alive, so a session that left a dev server running never reaches `idle` — its turns end invisibly and anything watching for a turn to finish waits forever. Measured: a session actively generating output reported `shell` for 13 minutes because one server was up. `demoteServerShell` (`tmux/claude_status.go`) recovers the common case by reading the Claude-owned children under `/proc/<pid>/task/<pid>/children` (identified by `shell-snapshots/` in their cmdline, which excludes MCP servers) and promoting to `AIStateReady` when *every* one of them matches `serverCmdPattern`. Anything else — a build, a test run, a download — is real work and the shell state stands, as does "no jobs found", since no `/proc` must not read as "the turn ended". Ported from my-mux's `demoteServerShells`; keep the two pattern lists in step.
- The format is private and unversioned. Every field decodes as optional; a renamed field must degrade to "no badge", never an error.

Because `Session.ActiveCommand` only reflects the *active pane of the active window*, this state file also covers Claude running in a background window. `tmux.SessionAITool` prefers it over `ActiveCommand` so the badge, token loading, and `mux status` all catch that case — and it hardcodes `"claude"` for the stateful path, since a second state provider would first have to carry its own tool name onto `Session`.

### AO 화면을 보는 세션(`ao attach`)에는 그 AO Claude 의 상태를 건다

`mux --claude` 의 AO 행에서 Enter 를 누르면 `tmux.OpenAOAttach` 가 `ao-<AO 세션 id>` 세션을 열고, 그 pane 은
`ao attach` 를 돌린다(claude-mode.md «AO 대화는 `ao attach` 로 본다»). 그 화면은 AO 의 pty-host(tmux 밖)에서 도는
오케스트레이터 Claude 의 것이라 상태 파일의 `tmux` 칸이 `null` 이고, 위의 사슬로는 아무 세션에도 걸리지 않아 그
세션이 AI 없는 보통 세션으로 보였다(2026-11-30 이 기계: `mux status --json` 의 그 항목에 tool·state·since·pid 가
없었다). pane 에서 도는 것은 `ao` 지만 사람이 보는 것은 그 Claude 라, **그 세션에 그 Claude 의 상태를 건다**
(`addAOViewerStatuses`, `tmux/ao_attach.go`). 그러면 목록 행·미리보기 머리줄·패널 행과 지금 하는 일·pane 테두리·
`mux status`(`--json` 의 tool·state·since·pid)가 보통 Claude 세션처럼 나온다. 상태의 나이도 같은 규칙이다 — idle 이면
대화 기록의 마지막 작업(`liveClaudeStatus` 가 `parseClaudeStatus` 와 같은 몸통이다: 살아 있는지, shell 강등, `LastActive`).

- **잇는 열쇠는 셋이고, 이름은 쓰지 않는다.** 상태 파일의 cwd 가 AO 데이터 폴더 아래(`AOManaged` 와 같은 판정,
  `underAnyRoot`), 그 프로세스의 `/proc/<pid>/environ` 의 `AO_SESSION_ID`(`validAOSessionID` 로 검사), 그 id 를 값으로 단
  살아 있는(`pane_dead` 0) pane 의 표식 `@mux_ao_attach`. 이름(`ao-<id>`)으로 찾지 않는 것은 `OpenAOAttach` 가 표식으로
  찾는 것과 같은 이유다 — 재부팅 뒤 같은 이름의 맨 셸(resurrect 는 사용자 옵션을 저장하지 않는다), 사람이 바꾼 이름
  (tmux-assumptions 22절이 이름을 바꿔도 표식이 남는 것을 단언한다).
- **비용.** 살아 있는 AO Claude 의 파일이 없으면 아무것도 더 하지 않는다(AO 를 안 쓰는 기계, 죽은 AO Claude 의 파일만
  남은 기계). 있으면 상태 스캔(1초 TTL) 한 번에 `tmux -u list-panes -a -F '#{pane_dead} #{@mux_ao_attach} #{session_name}'`
  한 번(`liveAOViewer` 와 같은 목록, `aoViewers`)이고, 표식이 하나라도 있을 때만 그 Claude 들의 environ 을 읽는다. 캐시는
  프로세스마다라, TUI·패널(`mux watch`)마다 1초에 많아야 한 번, `mux border` 는 실행마다 한 번이다(그 길은 원래 스캔마다
  `list-panes -a` 를 한 번 부른다 — 둘이 된다). `listFormat` 이나 스캔의 기존 pane 목록(`paneSessions`, `Agents` 와
  `--claude` 도 쓴다)에 칸을 더하는 길은 택하지 않았다 — 앞은 `tmux/CLAUDE.md` 의 «되돌리기 쉬운 것들»(`listFormat` 줄), 뒤는 남의 pane 에
  글을 치는 길의 명령과 시험 목 키를 같이 바꾼다.
- **남의 pane 에 글을 치는 길은 이 매핑을 쓰지 않는다.** `mux agent ls/prompt`, `PromptAgent`·`AnswerDialog`·`AnswerMulti`,
  `mux serve` 의 보내기, `mux task` 는 모두 `Agents()` 가 고른 `Agent` 만 받고, `Agents()` 는 `tmux` 칸이 있는 상태 파일만
  본다(agent-api.md). 그 pane 에 친 글은 `ao attach` 를 거쳐 AO 오케스트레이터의 입력이 된다. 폰 화면의 그 카드에도
  보내기 단추가 없다(카드의 Agent 가 `Agents()` 에서 온다).
- **`--claude` 목록(`scanClaudeRuns`)도 쓰지 않는다.** AO 행은 여전히 tmux 밖이라 Enter 는 `OpenAOAttach`(살아 있는
  viewer 로 가기)를 거치고, 입양은 AO 행을 건너뛰며, 보관(`claudeConversations` 는 `TmuxSession` 으로 고른다)은 그 대화를
  그 세션의 것으로 보지 않는다. 쓰면 보관이 ao attach 세션을 닫고 나중에 `claude --resume` 으로 같은 대화 id 의 둘째
  프로세스를 띄운다.
- **`Session.AOSessionID`** 가 그 세션을 표시한다(`ClaudeStatus.AOSessionID` 에서 `parseLine` 이 옮긴다). 읽는 곳은 둘이다:
  TUI 의 `p` 는 확인 줄 없이 거절하고(«AO runs this conversation»), 토큰 읽기(`SessionConversation`)는 pgrep 사슬 대신
  `AIPID` 의 상태 파일을 읽는다(아래 «Claude cost tracking chain»).
- **한계.** environ 은 Linux 에만 있어 다른 OS 에서는 지금처럼 보통 세션이다. 같은 AO 세션 id 를 물려받은 살아 있는
  Claude 가 AO 데이터 폴더 아래에 둘이면(오케스트레이터가 Bash 로 띄운 `claude` 같은 것) 둘 다 그 세션을 가리키고
  `moreUrgent` 가 고른다. 한 id 를 보는 세션이 둘이면(만드는 쪽은 그러지 않는다) 목록에서 먼저 나온 쪽만 상태를 받는다.
- **tmux 안의 Claude 가 먼저다.** 사람이 ao attach 세션에 pane 을 나눠 `claude` 를 띄우면, 그 세션 행은 그 tmux Claude 의
  것으로 남고 AO 상태로 덮지 않는다 — AO 쪽이 더 급해도 그렇다. 덮으면 목록의 pid·대화가 AO 쪽으로 바뀌어 `mux agent ls`
  (`Agents()`)와 서로 다른 Claude 를 말하고, `p` 가 보관할 수 있는 로컬 Claude 를 두고 거절된다. 그 대가로 이 경우에는 AO
  쪽의 입력 대기가 그 행에 보이지 않는다. `moreUrgent` 는 AO Claude 끼리만 고른다 — 같은 id 든, 한 세션에 다른 id 의 viewer
  를 나눠 띄운 것이든 더 급한 쪽이 이긴다. 한 세션의 여러 tmux Claude pane 과 같은 규칙이다(2026-11-30 검토,
  `TestAOViewerDoesNotOverrideATmuxClaudeInTheSameSession`).
- **패널의 «지금 하는 일» 제목도 이 세션에 붙는다 — 그래서 AO 대화에도 제목 모델(Haiku)을 부른다.** `WithClaudeWork`·
  `TitleNextClaudeWork`(panel.md «고른 글을 제목으로 다듬어 그린다»)는 `ClaudeStatuses()` 를 세션 이름으로 읽으므로, 상태가
  걸린 ao attach 세션도 보통 Claude 세션처럼 그 AO 대화의 고른 글이 바뀔 때마다 `claude -p` 를 한 번 부른다. 이 매핑 전에는
  AO 대화에 이 호출이 없었다. 호출 수는 그 대화에 사람 글·요약이 새로 쌓이는 만큼이고, AO·LADO 가 PTY 로 넣는 알림이
  사람 글로 기록되면 알림마다 하나씩 는다. ao attach 세션이 없으면(붙지 않았으면) 부르지 않는다.

지키는 테스트: `TestAOViewerCarriesTheAOClaudeState`, `TestAOViewerDoesNotOverrideATmuxClaudeInTheSameSession`, `TestAOViewerIsFoundByItsMarker`(이름을 바꾼 세션, 끝난 pane,
다른 id, 표식 없음), `TestAOViewerIdleAgeIsTheLastWork`, `TestParseLineCarriesTheAOViewerState`,
`TestAOViewerLookupAsksTmuxOnlyForALiveAOClaude`, `TestAgentsNeverPickAnAOViewer`,
`TestClaudeRunsKeepTheAORowOutsideTmuxBesideAViewer`, `TestSessionConversationReadsTheAOClaudeByPID`,
`TestParkKeyRefusesAnAOAttachSession`, e2e `TestAOAttachSessionShowsTheAOClaude`(진짜 /proc·진짜 tmux 에서 `mux status --json`
의 tool·state·since·pid, `mux agent ls` 에 없음, `mux agent prompt` 가 그 pane 에 치지 않음), `scripts/tmux-assumptions.sh` 22절.

## Claude cost tracking chain

`tmux/claude.go`: pane PID → `pgrep -P` children → `~/.claude/sessions/<childPID>.json` → `{sessionId, cwd}` → `~/.claude/projects/<cwd with "/" replaced by "-">/<sessionId>.jsonl` → sum `usage` fields on `type: "assistant"` lines. ao attach 세션(`Session.AOSessionID`)만 첫 두 고리를 건너뛰고 `~/.claude/sessions/<AIPID>.json` 에서 시작한다(`SessionConversation`) — pane 의 자식은 `ao` 라 사슬이 끊기고, 틱(500ms)마다 실패할 pgrep 을 띄우게 된다. Per-1M pricing constants are hardcoded in `estimateCost` (currently Opus-tier rates) and are an estimate only. `ui/app.go` gates the per-tick load on `tool.Name == "claude"` — any other AI CLI would scan for a file that is not there.
