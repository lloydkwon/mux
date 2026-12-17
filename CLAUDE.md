# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`mux` is a TUI tmux session manager (Go + Bubble Tea) that shows a live preview of every session, detects AI CLIs (`claude`, `codex`, `aider`, `gemini`), and displays git branch / worktree status and Claude token cost.

This repo is a **personal fork**, third in a chain: `lunemis/mux` → `xguru/mux` → this repo. The module path is `github.com/lloydkwon/mux`. Fork-specific features: the "New shell" / "New tmux session" / "New worktree" action rows at the top of the list, persistent per-session ordering (`0`–`9`, `o` to rotate sort), and the Claude progress state badges.

원격: `origin` 은 이 포크(push 는 SSH — `gh` 토큰에 `workflow` 범위가 없어 HTTPS push 는 `.github/workflows/` 때문에
거절된다), `upstream` 은 `xguru/mux`(fetch 만, push 주소는 `DISABLED`). 설치는 `go install ./cmd/mux`(작업 트리를 넣는다,
`@latest` 는 올린 브랜치). 원격 내력과 `upstream` 다시 달기는 [docs/development.md](docs/development.md).

## Commands

```bash
make build                       # → ./mux, injects version via -ldflags
make test                        # go test ./...
make e2e                         # 격리된 진짜 tmux 위의 사용자 가시 동작 (~2분). 패널 폭·창 맞춤·클라이언트 판별·훅을 건드렸으면 커밋 전에 반드시
make verify                      # push 전에: HEAD 커밋을 임시 worktree 에서 CI 단계 + gofmt·vet·커밋 메시지로 검증, 통과하면 .git/mux-verify/<sha>.ok (~3분)

go test ./ui -run TestFlattenMenu -v    # single test
go test ./ui -run TestGolden -update  # 화면 골든(ui/testdata/golden)을 다시 쓴다 — 커밋 diff 로 바뀐 화면을 본다
go vet ./... && golangci-lint run       # expected before submitting (no repo config; defaults)
scripts/tui-snapshot.sh --keys 'j Tab'   # 격리 서버에서 작업 트리 빌드를 띄워 화면을 글자로 찍는다 (에이전트용)
```

나머지 명령(install·hooks·arm64·fixture·herdr·`--claude`·agent·task·serve)은 [docs/development.md](docs/development.md).
CI (`.github/workflows/ci.yml`) runs test + build + arm64 cross-build + `scripts/tmux-assumptions.sh` + `make e2e`.

**tmux 자체를 시험하는 것은 `scripts/tmux-assumptions.sh` 뿐이다**(`make tmux-check`) — 단위 테스트는 모두 러너를 목으로
바꾸므로 tmux 가 바뀌어도 하나도 깨지지 않는다. 새 tmux 는 PATH 에 넣기 **전에** `TMUX_BIN=/path/to/tmux` 로 돌린다 — 새
클라이언트와 옛 서버는 프로토콜이 어긋나, 서버를 다시 띄울 때까지(그 서버의 세션이 모두 끝난다) 모든 tmux 호출이 거절된다.
단언 목록과 버전별 결과는 [docs/development.md](docs/development.md).

Note the private server has no user config, so `base-index` is tmux's default 0 — target windows by `#{window_id}`, never `sess:1`. Releases are tag-driven via goreleaser. Commits follow Conventional Commits.

### 커밋 전 검토 · push 전 검증

전문(이유·워크플로 args·verify 의 세부)은 [docs/development.md](docs/development.md).

- **커밋 전에 `mux-reviewer` 에이전트**(`.claude/agents/mux-reviewer.md`)에 목적과 검토 범위(경로·커밋 범위 — 작업 트리에
  다른 작업이 섞여 있을 수 있다)를 준다. «정확성·요구사항 빈틈» 만 반영하고 다시 보는 것은 두 번까지(세 번째에도 남으면
  사용자에게 그대로 보인다), «선택 사항» 은 반영하지 않고 보고에 옮긴다.
- **위험한 변경은 다른 계열 모델로 한 번 더 본다** — `mux serve` 의 인증, 세션·pane 을 죽이는 길(보관·유령 패널·resurrect·
  revive), 남의 pane 에 글을 치는 길(`PromptAgent`·`AnswerDialog`), tmux 설정 쓰기, `listFormat`. `ocx-gpt-6-*` 에이전트에
  «`.claude/agents/mux-reviewer.md` 를 읽고 그 검토자로서 검토하라, 파일은 고치지 마라» 고 목적·범위와 함께 준다.
- 둘을 한 번에: «mux-review 워크플로 돌려줘»(args `purpose`·`scope`·`docs`). 결과가 `incomplete` 면 «빈틈 없음» 이 아니다.
- **push 전에 `make verify`**(HEAD 커밋만 본다, 통과하면 `.git/mux-verify/<sha>.ok`). `make hooks` 의 pre-push 훅이 main·태그로
  가는 push 에 그 기록을 요구한다. 한 번 우회는 `git push --no-verify`.

## Architecture

Three layers, strictly one-directional:

- `cmd/mux` — cobra CLI: root (TUI), `popup`, `setup-keybind`, `setup-panel`, `status`, `watch`, `panel`, `nav`, `agent`, `task`, `serve`.
- `tmux/` — everything that shells out or reads the filesystem. No UI dependencies.
- `herdr/` — the same job for herdr, and the only package that reads it. Imports `tmux` for the session types and nothing else; `tmux` does not know it exists.
- `ui/` — Bubble Tea model, rendering, preferences. Depends on `tmux` and `herdr`.
- `serve/` — `mux serve` 의 HTTP 서버와 폰 화면(embed). `ui` 의 순수 함수(`PhoneRows`)와 `tmux` 를 쓰고, 아무 패키지도 `serve` 를 쓰지 않는다.

### All shell exec goes through the injectable runner

`tmux/` 의 모든 `tmux`/`ps`/`pgrep` 호출은 `tmux/runner.go` 의 `runner` 를 거친다. 목 키 규칙과 일부러 거치지 않는 예외
(`getTmuxVersion`, `ui/app.go` 의 `AttachToSession`/`DetachClient`, `runWorkTitleModel`, `runTaskSeed`)는 [tmux/CLAUDE.md](tmux/CLAUDE.md).

### The 500ms tick drives everything — so everything expensive is TTL-cached

`ui/app.go` ticks every `refreshInterval` (500ms) and on each tick re-issues: `loadSessions`, a preview capture for the cursor row, token usage if the row is an AI session, plus `loadWindows`/`loadPanes` for *every* expanded subtree. Because of that fan-out, all cost sits behind mutex-guarded TTL caches:
그 표는 [tmux/CLAUDE.md](tmux/CLAUDE.md) 에 있다. Anything new that runs per-tick needs the same treatment.

Every tick is *stateless*: `sessionsLoadedMsg` replaces `m.sessions` wholesale and the previous slice is dropped, and nothing in the TUI compares one tick against the last. The only cross-tick history in the codebase lives in `mux watch`, not here — see [docs/design/panel.md](docs/design/panel.md).


## 설계 문서는 `docs/design/` 에 있다

이 파일에는 모든 세션이 늘 알아야 할 것만 둔다. 기능별 설계 이유(무엇을 실측했고, 무엇을
왜 버렸는지)는 `docs/design/` 에 주제별로 있고, 색인은 [docs/design/README.md](docs/design/README.md) 다.
`tmux/`·`ui/`·`herdr/`·`cmd/mux/`·`serve/` 의 `CLAUDE.md` 가 «이 파일을 고치기 전에 읽을 문서»를 파일별로 가리키고,
끝에 그 패키지의 «되돌리기 쉬운 것들» 을 둔다.

**고치기 전에 해당 문서를 읽는다.** 이 저장소의 코드는 상당수가 «되돌리기 쉬운데 되돌리면
안 되는» 결정이고, 그 이유는 코드가 아니라 문서에 있다. 설계를 바꿨으면 같은 커밋에서 그
문서를 고친다. 새 주제는 새 문서로 만들고 색인과 디렉터리 `CLAUDE.md` 에 한 줄씩 더한다.

### 되돌리기 쉬운 것들 — 패키지를 넘나드는 것

전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다. 한 패키지 안에서만 걸리는 줄은 그 패키지 `CLAUDE.md` 끝에
있다. → 가 붙은 줄은 요약이고, 전문은 그 파일에 있다 — 그 줄에 닿는 변경이면 전문을 읽는다.

- **Bubble Tea 루프 안에서 attach·세션 생성을 하지 않는다.** `Update` 는 대상을 적고
  `tea.Quit`, 실행은 `cmd/mux` 가 한다. (tui.md, claude-mode.md)
- **herdr 행 렌더**: AI 상태 없는 창 행은 바이트 그대로(`TestWindowRowWithoutAIStateIsUnchanged`),
  `ListSessions` 의 «exit status 삼키기»는 복제하지 않는다. (herdr.md)
- **상태의 나이는 `stateSince` 한 곳에서 센다**, `AISince` 를 그 값으로 덮어쓰지 않는다 → `ui/CLAUDE.md` (ai-state.md)
- **편집기를 띄우는 것은 패널의 오른쪽 클릭뿐**, 나머지는 열린 창만 올린다(`raiseChosenEditor`, `isEditorClient`)
  → `ui/CLAUDE.md` (panel.md)
- **패널 폭은 맞춤 창에서도 하나다** — 고치는 손만 다르다(자기 창의 fit 을 다음 틱에 다시, `@mux_fit_seq`)
  → `ui/CLAUDE.md` (panel-width.md)
- **패널의 모든 tmux 호출은 `selfPane()` 을 지목한다**, 클램프한 폭은 저장하지 않고 `M-Enter` 는 바인딩하지 않는다
  → `ui/CLAUDE.md` (panel.md, panel-width.md)
- **New worktree 는 git 을 `tea.Cmd` 에서, 세션 생성·attach 를 `cmd/mux` 에서 한다** → `ui/CLAUDE.md` (worktree.md)
- **`--claude` 입양은 `--fork-session` 없이 순차로**, AO·herdr·다른 tmux 서버의 대화는 입양·resume 하지 않고, AO 화면
  세션의 매핑을 `Agents()`·`scanClaudeRuns` 에 들이지 않는다 → `tmux/CLAUDE.md` (claude-mode.md, ai-state.md)
- **`# mux resurrect { }` 의 `@resurrect-capture-pane-contents 'on'` 은 취향이 아니다**, 복원 직후 훅의 순서와 시드 세션
  이름 → `tmux/CLAUDE.md` (resurrect.md)
- **에이전트 상태 단어는 `AIState.String()` 이 아니다**, 종료 코드 6·7 을 합치지 않는다 → `tmux/CLAUDE.md` (agent-api.md)
- **보관(`p`)은 같은 id 로 `--resume` 한다(포크 금지)**, 적고 다시 읽어 확인한 뒤에 `kill-session -t =name`
  → `tmux/CLAUDE.md` (park.md)
- **작업 세션(`mux task`)의 명령줄은 `claude --resume <id>; exec "$SHELL"`**, `done` 은 `--force` 없이, 종료 코드 5·8 을
  합치지 않는다 → `tmux/CLAUDE.md` (task.md, panel-events.md)
- **`mux serve` 는 127.0.0.1 바인드 + `Tailscale-User-Login` 허용 목록 + 패스키**, 대화상자는 누르기 직전에 다시 읽는다
  (`AnswerDialog`) → `serve/CLAUDE.md` (serve.md)
- **주석에 «measured»·«verified» 를 쓰면** `scripts/tmux-assumptions.sh` 에 그 단언을 한 줄 더한다.
