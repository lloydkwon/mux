# 설계 문서 색인

mux 의 기능별 설계 이유다 — 무엇을 실측했고, 무엇을 시도했다 버렸고, 어떤 줄이 왜
load-bearing 인지. 2026-10-14 까지는 전부 루트 `CLAUDE.md` 한 파일(113KB)에 있었고, 매 세션이
그걸 통째로 읽었다. 지금은 루트에 늘 필요한 것만 두고 여기서 필요한 것만 읽는다.

| 문서 | 다루는 것 |
|---|---|
| [tui.md](tui.md) | 평탄화된 트리, 클릭/더블클릭, 프로젝트 필터 시딩, 프리뷰 대상, TUI 종료 뒤 attach, 모달 서브모델, `modeHelp`, preferences |
| [rendering.md](rendering.md) | 팔레트는 터미널의 것, 한 프레임 두 칸, 손으로 하는 고정 폭 렌더링 |
| [ai-state.md](ai-state.md) | AI 배지 하나에 두 사실, Claude 상태 파일 체인, 비용 추정 체인 |
| [note.md](note.md) | 세션 메모 `@mux_note` |
| [select-mode.md](select-mode.md) | 선택 모드(`v`)가 틱도 멈추는 이유 |
| [herdr.md](herdr.md) | `mux --herdr` — 소스 이음매, 2계층 트리, 매핑의 조용한 셋, 읽기 전용 |
| [claude-mode.md](claude-mode.md) | `mux --claude` — 대화 단위 행, 입양, `sourceActivator` |
| [pair.md](pair.md) | `-exec`/`-plan` 짝을 한 창에 합치기 |
| [park.md](park.md) | 보관(`p`)·보관함(`P`) — Claude 세션을 닫았다가 같은 id 로 되살리기, 저장 순서, `=name` 지목 |
| [worktree.md](worktree.md) | New worktree 행 — 원본 저장소 옆 자리, 브랜치를 고르는 순서, 다시 쓰기·거절, mux 를 띄운 세션으로 Repo 채우기, git 은 Cmd·세션은 cmd/mux, 태그를 달지 않는 이유 |
| [task.md](task.md) | `mux task start/ls/done` — 작업마다 짧은 워커 세션: worktree 를 만드는 주체, 재부팅 복구가 그대로 되살리는 실행 모양(씨앗 대화), 멱등한 start, 잃지 않는 done, 종료 코드, 짧은 세션이 기존 기능에 주는 영향 |
| [bootstrap.md](bootstrap.md) | tmux 밖에서 친 `mux` 가 attach 후 팝업을 띄우는 것 |
| [panel.md](panel.md) | 패널(`mux watch`) — 위치, 커서·`ownSession`, 두 버튼(전환/에디터), 두 키보드, 세 부분, 자가 재시작, 유령 pane |
| [panel-events.md](panel-events.md) | 공유 이벤트 로그 `@mux_events`, `trimLog`, `events.json` 아카이브 |
| [panel-width.md](panel-width.md) | 패널 폭 하나, 천장·바닥, 드래그 판별, 유령 클라이언트 정리 |
| [border.md](border.md) | 작업 pane 위 테두리 줄 `mux border` |
| [revive.md](revive.md) | 소켓만 잃은 tmux 서버를 SIGUSR1 로 되살리기 |
| [resurrect.md](resurrect.md) | 세션 저장·복원 영역 `# mux resurrect { }` — 왜 pane 내용 저장이 필수인가, 복원 직후 훅(활성 pane·죽은 패널), mux 시작 시 복원, 플러그인 고정, 이미 쓰는 사용자 |
| [serve.md](serve.md) | `mux serve` — 폰 브라우저 화면: 세션 카드, 첫 화면 음성 입력줄, 서버 Whisper 받아쓰기(--whisper, 용어 파일), 보관함 되살리기, 세션 페이지(보낸 말·회신·화면), 신원 헤더·Host·Origin 보안, tailscale serve 8443, 폰 이름 Muxtap 과 패스키 로그인(Face ID·보안 키, `mux serve enroll`) |
| [agent-api.md](agent-api.md) | `mux agent ls/prompt/wait/read` — 대상 지목, 입력창으로 하는 제출 확인, 토큰, 턴 끝 판정, 회신 추출, 종료 코드, herdr 대응표 |
| [macos.md](macos.md) | macOS — `/proc` 없이 sysctl 로 묻는 프로세스 정보(OS 별 파일 하나), Claude 의 macOS `procStart` 꼴, «부모가 launchd 인 tmux», 가려진 환경, 설정 폴더 `~/.config/mux` 와 옛 자리 옮기기, 패널 만들기 잠금, 시험 장치 |
| [tmux-config.md](tmux-config.md) | `setup-keybind`/`setup-panel` 영역, 자가 복구, 폭·VS Code 게이트, 훅, 첫 실행 제안 |

새 주제는 새 문서로 만들고, 이 표와 해당 디렉터리의 `CLAUDE.md` 에 한 줄씩 더한다.
