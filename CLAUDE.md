# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`mux` is a TUI tmux session manager (Go + Bubble Tea) that shows a live preview of every session, detects AI CLIs (`claude`, `codex`, `aider`, `gemini`), and displays git branch / worktree status and Claude token cost.

This repo is a **personal fork**, third in a chain: `lunemis/mux` → `xguru/mux` → this repo. The module path is `github.com/lloydkwon/mux`. Fork-specific features: the "New shell" / "New tmux session" / "New worktree" action rows at the top of the list, persistent per-session ordering (`0`–`9`, `o` to rotate sort), and the Claude progress state badges.

원격은 둘이다. `origin` 은 이 포크(`lloydkwon/mux`, SSH)이고, `upstream` 은 이 포크가 갈라져 나온 `xguru/mux` 다. `upstream` 은 원래 저장소의 새 변경을 받아 보는 용도라 HTTPS 로 fetch 만 하고, push 주소는 `DISABLED` 로 막아 두었다(`git remote set-url --push upstream DISABLED`) — 남의 저장소로 가는 push 가 실수로라도 나가지 않게. 새 변경은 `git fetch upstream && git log --oneline HEAD..upstream/main` 으로 본다. 원본 `lunemis/mux` 는 원격으로 두지 않는다. 2026-10-14 에 확인했을 때 두 저장소 모두 이 포크에 없는 커밋이 0개였다(`xguru` 는 07-18, `lunemis` 는 07-07 이후 변경 없음). 이 클론에는 한때 `upstream` 이 빠져 있었으므로, 없으면 `git remote add upstream https://github.com/xguru/mux.git` 로 다시 단다.

Push over SSH — the `gh` OAuth token lacks the `workflow` scope, so HTTPS pushes are rejected for touching `.github/workflows/`. Use `go install ./cmd/mux` to install the working tree; `@latest` installs the published branch instead.

## Commands

```bash
make build                       # → ./mux, injects version via -ldflags
make test                        # go test ./...
make e2e                         # 격리된 진짜 tmux 위의 사용자 가시 동작 (~2분). 패널 폭·창 맞춤·클라이언트 판별·훅을 건드렸으면 커밋 전에 반드시
make install PREFIX=~/.local     # installs to $PREFIX/bin
make verify                      # push 전에: HEAD 커밋을 임시 worktree 에서 CI 단계 + gofmt·vet·커밋 메시지로 검증, 통과하면 .git/mux-verify/<sha>.ok (~3분)
make hooks                       # pre-push 훅을 건다 — main·태그로 가는 push 중 통과 기록 없는 것을 막는다 (끄기: rm .git/hooks/pre-push)

go test ./ui -run TestFlattenMenu -v    # single test
go test ./herdr                        # herdr 매핑 — 캡처한 픽스처로 hermetic
go test ./ui -run TestGolden -update  # 화면 골든(ui/testdata/golden)을 다시 쓴다 — 커밋 diff 로 바뀐 화면을 본다
go vet ./... && golangci-lint run       # expected before submitting (no repo config; defaults)
GOARCH=arm64 go build ./cmd/mux         # CI also cross-compiles this

scripts/tui-snapshot.sh --keys 'j Tab'   # 격리 서버에서 작업 트리 빌드를 띄워 화면을 글자로 찍는다 (에이전트용)
scripts/test-fixture.sh up      # real tmux sessions (multi-window/pane/empty) for manual TUI checks
scripts/test-fixture.sh down    # tear them down

make herdr-check                # herdr 의 응답 모양이 그대로인지 (herdr 안에서, 읽기만)
./mux --herdr                   # herdr 를 데이터 출처로 목록을 연다 (읽기 전용)
./mux --claude                  # 돌고 있는 클로드 «대화» 목록; enter 로 가거나 여기서 이어간다
./mux agent ls                  # 이 서버의 Claude pane 목록 — prompt/wait/read 의 대상 (docs/design/agent-api.md)
./mux task start m123 --prompt "…"    # 작업 하나 = worktree 하나 = t-m123 세션 하나; ls · done (docs/design/task.md)
./mux serve --allow you@example.com   # 폰 브라우저 화면(Muxtap), 127.0.0.1:7690 — 폰에서는 `tailscale serve --bg --https=8443 127.0.0.1:7690` 뒤에서 (docs/design/serve.md)
./mux serve enroll                    # 폰 하나를 패스키(Face ID·보안 키)로 등록할 일회용 코드 — 10분, 한 번
go test -tags e2e -run TestAgent ./e2e/   # agent API 만 가짜 Claude 로 (~20초)
```

CI (`.github/workflows/ci.yml`) runs test + build + arm64 cross-build + `scripts/tmux-assumptions.sh` + `make e2e`.

**`scripts/tmux-assumptions.sh` is the only thing that tests tmux itself.** Every unit test mocks the runner, which is what makes them fast and hermetic — and also means tmux can change underneath mux without a single test failing. The script starts a private server (`-L`, `-f /dev/null`, so the developer's own sessions and hooks are never touched) and asserts the behaviours the code depends on: the `tmux -V` string `getTmuxVersion` parses, `listFormat`'s field count, that `#{@user_option}` resolves a session option through a pane target, that `-l N` on `split-window` gives exactly N columns, that `list-panes` remembers `pane_start_command` (the panel's only marker), that a batched `capture-pane ; display-message ; capture-pane` emits one separator, and that `run-shell` and `after-new-session` expand `#{pane_id}`. **Add a line here whenever a comment says "measured" or "verified"** — otherwise that one assumption is the one that breaks silently on the next upgrade. `make tmux-check` runs it; `TMUX_BIN=/path/to/tmux` points it at a candidate binary instead of PATH.

**Check the candidate before switching, not after.** Putting a new tmux on PATH makes the *client* new while the running *server* stays old, and the protocol mismatch rejects every tmux call — mux, its panels and any command you type — until the server restarts, which ends every session on it. `TMUX_BIN` is how the answer arrives before that price is paid. Verified this way: 22/22 on 3.4 and on 3.7c; 62/62 on 3.4 and 3.8 (2026-11-02, 3.8 은 Docker `ubuntu:24.04` 에서 `--enable-systemd --enable-utempter` 로 빌드). 3.8 은 `mouse` 의 기본값이 on 이 되어, 기본값에 기대던 13절이 `mouse off` 를 명시하게 됐다. CI 러너(ubuntu-26.04, apt 의 tmux 3.6)와 같은 컨테이너에서도 63/63 과 e2e 통과 — 러너에는 `TERM` 이 없어 스크립트가 `xterm-256color` 를 정해 준다. 2026-11-03 에 16절(`session_activity`)을 더해 3.4·3.8 모두 64/64, 같은 날 17절(보관함의 `=name` 지목, `-c` 의 `#` 이스케이프)과 18절(창 밖 칸의 fill-character, 마우스 움직임과 client_activity, 맞춤 표식)을 더해 77/77. 2026-11-17 에 19절(`mux serve` 의 `capture-pane -t =name:` 지목)을 더해 3.8 에서 80/80. 2026-11-23 에 러너의 3.6 에서 17절이 한 번 깨졌는데, `##` 이스케이프가 아니라 pane 을 만들자마자 폴더를 읽는 경쟁이었다(fork 된 자식이 chdir 하기 전이면 빈 값이나 서버의 폴더) — 그런 단언은 `settled_cwd` 로 읽는다. 고친 뒤 `ubuntu:26.04` 컨테이너의 3.6 과 3.8 에서 82/82. 2026-11-25 에 21절(작업 세션의 모양, 셸마다)을 더해 3.8 에서 110/110(셸 수에 따라 준다). 컨테이너에는 `LANG=C.UTF-8` 을 준다 — 없으면 한글 메모 단언 2개가 로캘 때문에 깨진다.

Note the private server has no user config, so `base-index` is tmux's default 0 — target windows by `#{window_id}`, never `sess:1`. Releases are tag-driven via goreleaser. Commits follow Conventional Commits.

### 커밋 전 검토 · push 전 검증

- **커밋 전에 `mux-reviewer` 에이전트**(`.claude/agents/mux-reviewer.md`)에 이번 변경의 목적과 검토할 경로(또는 커밋 범위)를
  준다. 작업 트리에 다른 작업이 섞여 있을 수 있으니 범위를 꼭 준다. «정확성·요구사항 빈틈» 만 반영하고, 반영 뒤 다시 보는 것은
  두 번까지다 — 세 번째에도 남으면 사용자에게 그대로 보인다. «선택 사항» 은 반영하지 않고 보고에 옮긴다.
- **위험한 변경은 다른 계열 모델로 한 번 더 본다** — 같은 모델의 재검토는 독립 검증이 아니다. 위험한 변경: `mux serve` 의 인증,
  세션·pane 을 죽이는 길(보관·유령 패널·resurrect·revive), 남의 pane 에 글을 치는 길(`PromptAgent`·`AnswerDialog`), tmux 설정
  쓰기, `listFormat`. `ocx-gpt-6-*` 에이전트에 «`.claude/agents/mux-reviewer.md` 를 읽고 그 검토자로서 검토하라, 파일은 고치지
  마라» 고 목적·범위와 함께 준다. 반영 기준은 같다.
- **위 둘을 한 번에 돌리려면 `mux-review` 워크플로**(`.claude/workflows/mux-review.js`) — «mux-review 워크플로 돌려줘» 로
  부르고 args 에 `purpose`(목적·수용 기준)·`scope`(범위)·`docs`(꼭 읽을 문서 — 디렉터리 `CLAUDE.md` 표에서 고른다)를 준다.
  두 검토자가 동시에 보고, 빈틈 지적마다 코드 관점·규칙 관점의 반박자가 확인해 둘 다 «진짜» 인 것만 남긴다. 결과가
  `incomplete`(검토자가 빠졌거나 꼭 읽을 문서를 안 읽음)면 «빈틈 없음» 으로 읽지 않는다. 반영은 부른 세션이 한다.
- **push 전에 `make verify`**. HEAD 커밋을 임시 worktree 에 풀어 CI 와 같은 단계(+ gofmt·`go vet`·커밋 메시지 형식)를 첫 실패까지
  돌리고, 통과하면 그 sha 의 기록 `.git/mux-verify/<sha>.ok` 를 남긴다. 커밋 안 된 변경은 들어가지 않는다. 테스트 단계는 돈
  테스트 수를 세고 0개면 실패다(e2e 는 tmux·`script` 가 없으면 아무것도 안 돌리고 exit 0 한다). `make hooks` 로 건 pre-push 훅은
  원격 main·태그로 가는 push 의 끝 커밋에 그 기록이 없으면 막는다. 다른 브랜치는 보지 않는다 — 훅은 linked worktree 끼리 같이
  써서, LADO 워커(`~/.ao/data/worktrees/mux/`)의 `ao/…` 브랜치 push 까지 막게 된다. 한 번 우회는 `git push --no-verify`. golangci-lint 는 이 기계에 없어
  «건너뜀» 으로 기록에 남는다.

## Architecture

Three layers, strictly one-directional:

- `cmd/mux` — cobra CLI: root (TUI), `popup`, `setup-keybind`, `setup-panel`, `status`, `watch`, `panel`, `nav`, `agent`, `task`, `serve`.
- `tmux/` — everything that shells out or reads the filesystem. No UI dependencies.
- `herdr/` — the same job for herdr, and the only package that reads it. Imports `tmux` for the session types and nothing else; `tmux` does not know it exists.
- `ui/` — Bubble Tea model, rendering, preferences. Depends on `tmux` and `herdr`.
- `serve/` — `mux serve` 의 HTTP 서버와 폰 화면(embed). `ui` 의 순수 함수(`PhoneRows`)와 `tmux` 를 쓰고, 아무 패키지도 `serve` 를 쓰지 않는다.

### All shell exec goes through the injectable runner

`tmux/runner.go` defines a package-level `runner CommandRunner` var. Every `tmux`/`ps`/`pgrep` call in the package must use `runner.Output` / `runner.Run` — that is what makes the package testable. Tests call `SetRunner(mockRunner)` via the `withMock` helper in `tmux/runner_test.go`; the mock is keyed by the exact `"name arg1 arg2"` string, so adding a flag to a command breaks its test until the mock key is updated.

Two deliberate exceptions bypass the runner because they must hit the real process: `getTmuxVersion` in `tmux/popup.go`, and `AttachToSession`/`DetachClient` in `ui/app.go`. `runWorkTitleModel` in `tmux/claude_work_title.go` 도 러너를 거치지 않는다 — stdin·환경·폴더·타임아웃이 필요하고, 테스트는 `askWorkTitle` 을 바꾼다. `runTaskSeed`(`tmux/task_start.go`)도 같은 이유이고 테스트는 `seedTaskConversation` 을 바꾼다.

### The 500ms tick drives everything — so everything expensive is TTL-cached

`ui/app.go` ticks every `refreshInterval` (500ms) and on each tick re-issues: `loadSessions`, a preview capture for the cursor row, token usage if the row is an AI session, plus `loadWindows`/`loadPanes` for *every* expanded subtree. Because of that fan-out, all cost sits behind mutex-guarded TTL caches:

| Cache | Location | TTL |
|---|---|---|
| resolved pane command (`pgrep`/`ps` scan) | `tmux/process.go` | 5s |
| git branch / worktree | `tmux/git.go` | 5s |
| Claude token usage (JSONL scan) | `tmux/claude.go` | 10s |
| idle Claude 의 마지막 작업 시각 (JSONL 꼬리) | `tmux/claude_activity.go` | 파일 크기·mtime 이 같으면 재사용 |
| 패널의 «지금 하는 일» (JSONL 새 줄) | `tmux/claude_work.go` | 읽은 곳까지 기억, 자란 만큼만 읽음 |
| 그 일의 제목 (Haiku 호출 결과) | `tmux/claude_work_title.go` | 글이 같으면 재사용, 디스크로 패널끼리 공유 |

Anything new that runs per-tick needs the same treatment.

Every tick is *stateless*: `sessionsLoadedMsg` replaces `m.sessions` wholesale and the previous slice is dropped, and nothing in the TUI compares one tick against the last. The only cross-tick history in the codebase lives in `mux watch`, not here — see [docs/design/panel.md](docs/design/panel.md).


## 설계 문서는 `docs/design/` 에 있다

이 파일에는 모든 세션이 늘 알아야 할 것만 둔다. 기능별 설계 이유(무엇을 실측했고, 무엇을
왜 버렸는지)는 `docs/design/` 에 주제별로 있고, 색인은 [docs/design/README.md](docs/design/README.md) 다.
`tmux/`·`ui/`·`herdr/`·`cmd/mux/` 의 `CLAUDE.md` 가 «이 파일을 고치기 전에 읽을 문서»를 파일별로 가리킨다.

**고치기 전에 해당 문서를 읽는다.** 이 저장소의 코드는 상당수가 «되돌리기 쉬운데 되돌리면
안 되는» 결정이고, 그 이유는 코드가 아니라 문서에 있다. 설계를 바꿨으면 같은 커밋에서 그
문서를 고친다. 새 주제는 새 문서로 만들고 색인과 디렉터리 `CLAUDE.md` 에 한 줄씩 더한다.

### 되돌리기 쉬운 것들 — 한 줄 요약

전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다.

- **`ui` 에는 목 러너가 없다.** tmux·파일·프로세스를 건드리는 일은 `Update` 안이 아니라
  `tea.Cmd` 로 하고, 기능 스위치의 제로값(`src` nil, `exePath` "", `editorBin` "",
  `ghostIdle` 0, `resolveOwn` nil)이 «꺼짐»이어야 한다 — 그래야 `go test ./ui` 가 개발자의
  실제 서버·설정·데스크톱에 닿지 않는다. (panel.md, panel-events.md, panel-width.md, herdr.md)
- **Bubble Tea 루프 안에서 attach·세션 생성을 하지 않는다.** `Update` 는 대상을 적고
  `tea.Quit`, 실행은 `cmd/mux` 가 한다. (tui.md, claude-mode.md)
- **`listFormat` 에 필드를 더하면** `parseLine` 의 `SplitN`(12)·테스트 픽스처·
  `scripts/tmux-assumptions.sh` 의 필드 수를 같이 고친다. `@mux_note` 는 마지막 필드, 하한은 11. (tui.md, note.md)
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
- **패널의 세션 아래 줄은 대화 기록에서 읽은 지금 하는 일을 Haiku 가 다듬은 제목이다** — 글은 마지막 요약이나 프롬프트이고,
  모델은 그 글이 바뀔 때만 틱 밖에서 부른다(`TitleNextClaudeWork`, 틱은 저장된 답만 읽는다). `claude -p` 에서 `--tools ""` 와
  `--setting-sources ""` 를 빼지 않고 `--bare` 를 쓰지 않는다(OAuth 를 못 읽는다). 저장소에는 해시와 제목만 둔다. 상태 파일의 대화 이름으로
  물러서지 않는다(`/clear` 뒤에도 옛 이름이다). 사람이 친 줄은 `origin.kind` 가 human 인 줄뿐이고(`isHumanTurn` 을 쓰면
  `[Request interrupted by user]` 가 작업이 된다), 20칸 아래 응답과 `[mantis-progress]` 문의는 일이 아니다. `ListSessions` 에
  넣지 않는다 — `mux border` 가 캐시 없이 매번 읽는다(`TestStatusScanDoesNotReadTheWork`). 이벤트 기록에 넣지 않는다 —
  프롬프트는 붙여 넣은 무엇이든 담는다. (panel.md)
- **상태의 나이는 `stateSince` 한 곳에서 센다** — idle Claude 는 대화 기록의 마지막 작업(`AILastActive`).
  `AISince` 를 그 값으로 덮어쓰지 않는다 — 이벤트 기록의 중복 판정 열쇠다. `/theme` 같은 대화상자도
  `statusUpdatedAt` 을 새로 쓴다(`TestEveryElapsedShowsTheLastWork`). (ai-state.md)
- **herdr 행 렌더**: AI 상태 없는 창 행은 바이트 그대로(`TestWindowRowWithoutAIStateIsUnchanged`),
  `ListSessions` 의 «exit status 삼키기»는 복제하지 않는다. (herdr.md)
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
- **패널 폭은 맞춤 창에서도 하나다.** VS Code·IntelliJ 터미널이 붙은 맞춤 창의 패널도 드래그를
  기억하고 저장 폭을 따른다. 고치는 손만 다르다 — resize-pane 이 아니라 자기 창의 fit 을 다시
  돌리고(`refitOwnWindow`, `applyFittedResize`), 드래그 직후가 아니라 다음 틱에 한다(이벤트마다
  맞추면 끄는 테두리를 당긴다, e2e `TestStepwiseDragInVSCodeOnlyWindow`). «창 폭은 그대로» 는 맞춤 표식
  `@mux_fit_seq` 로도 확인한다 — fit 이 표식과 resize-window 를 한 명령 목록으로 보내고, 패널은 `PaneShape` 로
  함께 읽는다. 창 폭만 비교하면 낡은 기준 때문에 크기 변화가 드래그로 읽혀 저장 폭이 59→50 으로 줄었다(e2e
  `TestFittedSwitchingKeepsPanelWidth`). 저장을 다음 틱으로 미루지 않는다(훅이 끼면 진짜 드래그가 버려진다). 사용자 결정으로 원칙을 바꾸면 e2e 시나리오도 같은 커밋에서
  고친다(aee4d94 가 `TestWindowNeverOutgrowsWT` 를 깨뜨린 채 들어갔다). (panel-width.md,
  e2e `TestDragInFittedWindowReachesEveryPanel`)
- **맞춤 창은 높이도 쓰는 터미널 그대로다** — 편집기가 더 높으면 그쪽에 빈 줄이 남는다(패널 영역의 `fill-character " "`
  가 점 대신 빈칸으로 그린다). 높이를 «마지막 입력»(마우스가 스치기만 해도 바뀐다, 18절)이나 «포커스»(kitty 가 잘린다,
  사용자 결정)로 편집기에 맞추지 않는다, 축마다 max 도 아니다(ssh 화면을 자른다). (`tmux/viewport.go` 머리 주석)
- **패널의 모든 tmux 호출은 `selfPane()` 을 지목한다.** `restoreFocus` 의 `PaneActive` 가드,
  클램프한 폭은 저장하지 않는다(`TestFirstSizeClampDoesNotWriteBack`), `M-Enter` 는 바인딩하지
  않는다(`TestPanelBlockLeavesAltEnterAlone`). (panel.md, panel-width.md)
- **이벤트 로그**: backfill 은 `trimLog` 앞, 아카이브는 trim 전 슬라이스와 합친다
  (`TestArchiveKeepsWhatTrimLogDropped`), 세션당 한 건만 복원. (panel-events.md)
- **서버 되살리기**: 소켓이 있으면 신호하지 않는다, `/proc` 스캔으로 서버를 찾지 않는다,
  `procStart` 를 못 적었으면 물러선다. (revive.md)
- **`# mux resurrect { }` 의 `@resurrect-capture-pane-contents 'on'` 은 취향이 아니다** — 유령 패널 판정이
  복원된 pane 의 시작 명령과 그려진 머리글에 기대고, 둘 다 이 옵션이 있어야 생긴다. 플러그인이 디스크에
  없으면 영역을 쓰지 않는다. 복원 직후 훅은 활성 pane 을 **먼저** 고르고 죽은 패널을 나중에 닫으며,
  floor 없이는 아무것도 닫지 않는다. 시작 시 복원의 시드 세션 이름은 저장된 세션 이름으로 시작하면 안 된다
  (resurrect 가 `=` 없이 찾는다). (resurrect.md)
- **창의 유일한 pane 인 유령 패널은 죽이지 않고 제목만 지운다** — `kill-pane` 이 곧 `kill-session`. (panel.md)
- **유령 클라이언트**: `StaleClients` 의 네 규칙 전부, `DetachTTY` 의 빈 tty 거부. (panel-width.md)
- **훅 경로는 실패를 말하지 않는다** — `mux panel --auto` 는 삼키고, `mux border` 는 빈 줄에 exit 0.
  사람이 누른 키(`prefix + a`)는 보고한다. (tmux-config.md, border.md)
- **tmux 설정 편집**: 패널 펜스를 팝업의 줄 단위 마커로 만들지 않는다, 생성 줄은 tmux(큰따옴표)와
  `/bin/sh`(작은따옴표) 두 겹으로 인용, 쓰기는 `os.WriteFile`(심링크를 따른다). (tmux-config.md)
- **`modeHelp` 에 서브모델을 만들지 않는다**, 도움말 본문은 `TestHelpBodyFitsPopup` 안에 맞춘다. (tui.md)
- **프로젝트 필터 시딩은 버그가 아니다** — `esc` 가 탈출구다. (tui.md)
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
- **New worktree 는 git 을 `tea.Cmd`(시임 `prepareWorktree`)에서, 세션 생성·attach 를 `cmd/mux` 에서 한다.** 거절을 입력 화면에
  보이려면 git 은 TUI 안이어야 하고, 세션은 루프 밖이어야 한다. 그 세션에 `@project_dir` 를 달지 않는다 — 달면 패널 자동 삽입이
  물러난다. 원본 작업 트리의 브랜치·이미 있는 폴더는 거절하고, 그 브랜치의 linked worktree 가 있으면 다시 쓴다. Repo 칸은
  커서가 아니라 mux 를 띄운 세션(`CurrentSessionName`, client_pid 확인)에서 온다. (worktree.md)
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
- **`mux serve` 는 127.0.0.1 에만 바인드하고, `Tailscale-User-Login` 이 `--allow` 목록일 때만 응답한다.** Host(`.ts.net`
  — DNS 리바인딩)·POST 의 Origin·JSON·CSP 확인을 빼지 않는다. 보내기는 `PromptAgent` 를 그대로 부르고 pane id + pid 로
  지목한다(pid 가 다르면 보내지 않는다). [대기열에 넣기] 는 `ErrAgentBusy` 에만 띄운다. 폰을 연 것만으로 제목 모델(Haiku)을
  부르지 않고, 보낸 글은 로그에 남기지 않는다. 목록 값은 패널의 판정 함수(`PhoneRows`)로, 모양은 폰의 카드로.
  Claude 의 질문·권한 확인에 답할 때는 **누르기 직전에 화면을 다시 읽어 폰이 본 대화상자(`Key`)·번호·글일 때만** 누른다
  (`AnswerDialog`, 낡은 화면의 숫자가 Submit 탭의 Cancel 을 누른 일이 있다; 권한 확인은 어느 것이나 «1. Yes» 라 열쇠 없이는
  다음 권한 확인을 승인한다 — Esc 도 열쇠를 본다). 직접 쓰기 칸은 라벨이 아니라 자리로 알고, 커서가 그 칸이면 숫자 전에
  빼낸다(그 칸에서는 숫자가 글자다). 여러 개 고르기는 숫자키가 체크만 바꾸므로 `AnswerMulti`
  (체크 맞추기 → 직접 쓰기는 화살표로 → Submit 줄에서 Enter)로만 답한다. 대화 탭은 내용이 바뀔 때만 다시 그린다.
  받아쓰기는 계속 듣기로 듣고 저절로 끝나면 이어 들으며, 들은 글을 줄이지 않는다 — iPhone Safari 는 한 번 말하기가 멈추면
  끊기고, 멈춘 뒤 앞 글을 지우거나 빈 결과를 보내 들은 말을 잃었다(사용자 보고, 2026-11-17).
  그 검사들 뒤에 **패스키 로그인**(폰 이름 Muxtap)이 둘째 겹으로 선다: 사람 확인(UV) required, 등록은 `mux serve enroll` 코드로만
  (첫 기기도, 코드 하나에 패스키 하나 — 끝낼 때 시작 때 맞힌 그 코드가 살아 있어야 지우고 더한다), 깨진 패스키 파일을 빈 것으로
  보지 않는다, 쿠키는 메모리에만·30분 쉬면 끝·그 Tailscale 로그인에만, 로그인 없이 열리는 경로는 이름이 꼭 같은 것만(앞머리 금지).
  검증은 go-webauthn 에 맡긴다(직접 짜지 않는다, 사용자 결정). `--passkeys=` 가 꺼짐이고 e2e 의 `startServe` 가 그렇게 끈다. (serve.md)
- **주석에 «measured»·«verified» 를 쓰면** `scripts/tmux-assumptions.sh` 에 그 단언을 한 줄 더한다.
