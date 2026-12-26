# 개발 안내 — 원격·명령·tmux 가정 시험·커밋 전 검토

루트 `CLAUDE.md` 에서 옮겼다(2026-12-05, 본문은 그대로). 루트에는 자주 쓰는 명령과 요약만 남았다 — 세션마다
실리는 루트를 8천 자 아래로 두려고. 고칠 때는 이 문서와 루트의 요약을 같이 고친다.

## 원격과 설치

원격은 둘이다. `origin` 은 이 포크(`lloydkwon/mux`, SSH)이고, `upstream` 은 이 포크가 갈라져 나온 `xguru/mux` 다. `upstream` 은 원래 저장소의 새 변경을 받아 보는 용도라 HTTPS 로 fetch 만 하고, push 주소는 `DISABLED` 로 막아 두었다(`git remote set-url --push upstream DISABLED`) — 남의 저장소로 가는 push 가 실수로라도 나가지 않게. 새 변경은 `git fetch upstream && git log --oneline HEAD..upstream/main` 으로 본다. 원본 `lunemis/mux` 는 원격으로 두지 않는다. 2026-10-14 에 확인했을 때 두 저장소 모두 이 포크에 없는 커밋이 0개였다(`xguru` 는 07-18, `lunemis` 는 07-07 이후 변경 없음). 이 클론에는 한때 `upstream` 이 빠져 있었으므로, 없으면 `git remote add upstream https://github.com/xguru/mux.git` 로 다시 단다.

Push over SSH — the `gh` OAuth token lacks the `workflow` scope, so HTTPS pushes are rejected for touching `.github/workflows/`. Use `go install ./cmd/mux` to install the working tree; `@latest` installs the published branch instead.

## 명령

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

## tmux 가정 시험 — `scripts/tmux-assumptions.sh`

**`scripts/tmux-assumptions.sh` is the only thing that tests tmux itself.** Every unit test mocks the runner, which is what makes them fast and hermetic — and also means tmux can change underneath mux without a single test failing. The script starts a private server (`-L`, `-f /dev/null`, so the developer's own sessions and hooks are never touched) and asserts the behaviours the code depends on: the `tmux -V` string `getTmuxVersion` parses, `listFormat`'s field count, that `#{@user_option}` resolves a session option through a pane target, that `-l N` on `split-window` gives exactly N columns, that `list-panes` remembers `pane_start_command` (the panel's only marker), that a batched `capture-pane ; display-message ; capture-pane` emits one separator, and that `run-shell` and `after-new-session` expand `#{pane_id}`. **Add a line here whenever a comment says "measured" or "verified"** — otherwise that one assumption is the one that breaks silently on the next upgrade. `make tmux-check` runs it; `TMUX_BIN=/path/to/tmux` points it at a candidate binary instead of PATH.

**Check the candidate before switching, not after.** Putting a new tmux on PATH makes the *client* new while the running *server* stays old, and the protocol mismatch rejects every tmux call — mux, its panels and any command you type — until the server restarts, which ends every session on it. `TMUX_BIN` is how the answer arrives before that price is paid. Verified this way: 22/22 on 3.4 and on 3.7c; 62/62 on 3.4 and 3.8 (2026-11-02, 3.8 은 Docker `ubuntu:24.04` 에서 `--enable-systemd --enable-utempter` 로 빌드). 3.8 은 `mouse` 의 기본값이 on 이 되어, 기본값에 기대던 13절이 `mouse off` 를 명시하게 됐다. CI 러너(ubuntu-26.04, apt 의 tmux 3.6)와 같은 컨테이너에서도 63/63 과 e2e 통과 — 러너에는 `TERM` 이 없어 스크립트가 `xterm-256color` 를 정해 준다. 2026-11-03 에 16절(`session_activity`)을 더해 3.4·3.8 모두 64/64, 같은 날 17절(보관함의 `=name` 지목, `-c` 의 `#` 이스케이프)과 18절(창 밖 칸의 fill-character, 마우스 움직임과 client_activity, 맞춤 표식)을 더해 77/77. 2026-11-17 에 19절(`mux serve` 의 `capture-pane -t =name:` 지목)을 더해 3.8 에서 80/80. 2026-11-23 에 러너의 3.6 에서 17절이 한 번 깨졌는데, `##` 이스케이프가 아니라 pane 을 만들자마자 폴더를 읽는 경쟁이었다(fork 된 자식이 chdir 하기 전이면 빈 값이나 서버의 폴더) — 그런 단언은 `settled_cwd` 로 읽는다. 고친 뒤 `ubuntu:26.04` 컨테이너의 3.6 과 3.8 에서 82/82. 2026-11-25 에 21절(작업 세션의 모양, 셸마다)을 더해 3.8 에서 110/110(셸 수에 따라 준다). 2026-12-26 에 macOS(Homebrew)의 3.8a 에서 120/120 과 e2e 통과 — 스크립트가 macOS 에서 돌게 고친 뒤의 첫 결과다([macos.md](design/macos.md)). 컨테이너에는 `LANG=C.UTF-8` 을 준다 — 없으면 한글 메모 단언 2개가 로캘 때문에 깨진다.

Note the private server has no user config, so `base-index` is tmux's default 0 — target windows by `#{window_id}`, never `sess:1`. Releases are tag-driven via goreleaser. Commits follow Conventional Commits.

## 커밋 전 검토 · push 전 검증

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
