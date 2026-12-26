# macOS — /proc 없이 프로세스를 묻기, 설정 폴더 하나

> 관련 코드: tmux/procinfo.go, tmux/procinfo_linux.go, tmux/procinfo_darwin.go, tmux/procinfo_other.go, tmux/proc.go,
> tmux/configdir.go, tmux/panel.go (lockPanelCreation), cmd/mux (MigrateLegacyConfigDir), scripts/tmux-assumptions.sh,
> e2e/

2026-12-26 에 macOS(27.3, arm64, tmux 3.8a)에서 mux 를 쓰고 개발할 수 있게 고쳤다. 그 전에는 macOS 를 «`/proc` 이 없으니
모른다» 로 두는 설계였다(빌드 태그 없이) — 깨지지는 않았지만, 아래 기능이 macOS 에서 조용히 꺼져 있었다:

- 상태 파일의 PID 재사용 검사(`processAlive` 의 시작 시각 대조) — 죽은 Claude 의 파일이 남은 pid 를 새 프로세스가
  물려받으면 행이 살아 있는 것으로 보였다.
- 클라이언트 판별(`isEditorClient`·`hasTerminalEnv`·`hasWTEnv`) — 환경을 못 읽어 VS Code·IntelliJ 터미널을 모르고,
  로컬 터미널 클라이언트를 ssh 클라이언트처럼 유령 후보로 봤다(panel-width.md «유령 클라이언트»).
- 다른 tmux 서버·herdr 안의 대화 가리기(claude-mode.md), AO 세션 id(`AO_SESSION_ID`), Claude 의 지금 폴더.
- 유령 패널 정리(`procHasChildren` 이 «모름» 이라 아무것도 닫지 않았다), opencode 보관(park.md), 서버 되살리기(revive.md).

## 프로세스 정보는 OS 별 파일 하나가 묻는다

`tmux/procinfo.go` 가 기본 함수 여덟 개의 계약을 적고(`procStatus`·`procChildren`·`procArgv`·`procEnviron`·`procCwd`·
`procExe`·`procStartUnixMs`·`allPIDs`), OS 마다 파일 하나가 그것을 채운다. `proc.go`·`claude_holders.go`·`revive.go`·
`park_opencode.go` 는 그 함수만 부르고 `/proc` 을 직접 읽지 않는다. 답하지 못하면 `ok=false` 이고 부르는 쪽의 «모름» 규칙은
그대로다 — 이 변경은 macOS 에 답을 줄 뿐 규칙을 바꾸지 않았다.

- **Linux** — 예전과 같은 `/proc` 읽기다. `pidUnder`·`procLineage` 가 `/proc/<pid>/status` 의 `PPid` 대신 `stat` 의
  넷째 칸을 읽게 된 것만 다르다(같은 값, 파일 하나).
- **macOS** — cgo 없이(릴리스는 `CGO_ENABLED=0`): `kern.proc.pid`(부모·좀비·시작 시각·comm), `kern.procargs2`
  (실행 파일·argv·환경), `proc_info` 시스템 호출(`proc_listpids(PROC_PPID_ONLY)` 로 자식, `PROC_PIDVNODEPATHINFO` 로 cwd),
  `kern.proc.all`(모든 pid). `golang.org/x/sys/unix` 가 직접 의존성이 됐다.
- **그 밖** — 모든 답이 «모름» 이다(예전의 macOS 와 같다).

### 시작 시각은 Claude Code 가 적는 꼴 그대로다

`procStat.start` 는 상태 파일의 `procStart` 와 대조하는 값이라 Claude Code 가 그 OS 에서 적는 꼴을 따른다. Linux 는
`/proc/<pid>/stat` 의 22번째 칸(틱), macOS 는 **`TZ=UTC ps -o lstart=` 꼴**(«Sat Dec 26 12:32:02 2026») — 이 기계의 Claude
2.1.358 상태 파일 셋이 모두 그 프로세스의 UTC lstart 와 글자까지 같았다(`pidDomain: "darwin"`). `sameProcStart` 는
macOS 꼴을 시각으로 읽어 비교하고, 빈칸 수나 «UTC 가 아니라 지역 시각» 으로 적은 것도 같은 순간이면 같다고 본다. 그
꼴로 읽히지 않는 글(다른 로캘의 ps)은 대조하지 않는다 — 이 대조의 몫은 재사용된 pid 를 가리는 것이고, 모르는 꼴 때문에
살아 있는 Claude 를 죽었다고 하면 행이 통째로 사라진다. `server.json` 의 `procStart` 는 mux 가 같은 함수로 적으므로 늘
같은 꼴이다.

### macOS 의 tmux 서버는 «부모가 launchd 인 tmux» 다

리눅스의 tmux 서버는 comm 을 스스로 `tmux: server` 로 바꾸고, 그것이 revive 의 둘째 확인이자 부모 사슬의 서버 표지다.
macOS 에서는 서버도 클라이언트도 comm 이 `tmux` 다. 서버는 데몬이 되며 launchd(pid 1)의 자식이 되고 클라이언트는 그것을
띄운 셸의 자식이라, `procinfo_darwin.go` 가 **부모가 1 인 `tmux`** 를 `tmux: server` 로 바꿔 적는다 — 위쪽 코드와 시험은
OS 와 상관없이 이름 하나만 본다. `scripts/tmux-assumptions.sh` 10절이 macOS 에서 이것을 단언한다(`ucomm`·`ppid`).
revive 에서는 여전히 `procStart` 대조가 하중을 지고, comm 은 그 위의 둘째 확인이다.

### macOS 가 보여 주지 않는 것

**Apple 서명 바이너리(`/bin/sleep`, `/bin/sh` 같은 플랫폼 바이너리)의 환경은 `kern.procargs2` 에도 `ps eww` 에도 없다**
(2026-12-26 실측). 사용자가 깐 프로그램 — tmux 클라이언트(Homebrew), Claude(node) — 의 환경은 보인다. 그래서 mux 의 판별은
macOS 에서도 맞지만, 시험이 프로세스 흉내로 `sleep` 에 환경을 실어 보내던 곳은 맞지 않는다: 단위 시험은 시험 바이너리
자신을 잠재우고(`envSleeper`), e2e 의 AO 흉내 둘은 Linux 에서만 돌고, 다른 서버 시험은 macOS 에서 pid 로 된 이름을
받는다. 남의 사용자(root 포함)의 프로세스는 명령줄·환경·폴더를 알려 주지 않는다 — Linux 에서 `/proc` 을 못 읽을 때와 같다.

## 설정 폴더는 OS 와 상관없이 `~/.config/mux` 다

`os.UserConfigDir` 는 macOS 에서 XDG 를 보지 않고 `~/Library/Application Support` 를 준다. 문서·도움말·e2e 는 모두
`~/.config/mux` 를 말하므로 사용자가 리눅스와 같은 자리를 골랐다(2026-12-26). `tmux.ConfigDir` 가 그 한 곳이고(Linux 에서는
`os.UserConfigDir` 와 글자까지 같다), 설정 파일을 쓰는 모든 곳(`preferences.json`·`panel.json`·`server.json`·`events.json`·
`parked.json`·`task-repos.txt`·`tui.sock`·`mux serve` 의 파일)이 그것을 거친다. 캐시(`os.UserCacheDir`)는 그대로다.

**옛 자리는 `cmd/mux` 의 진입점에서 한 번 옮긴다** (`MigrateLegacyConfigDir`): macOS 이고, `$XDG_CONFIG_HOME` 이 없고,
옛 폴더가 있고, 새 폴더가 없을 때만 폴더째 `rename` 한다. XDG 가 있으면 움직이지 않는 것은 시험이 그 변수로 임시 폴더를
가리키기 때문이다 — 그때 옮기면 개발자의 실제 설정이 임시 폴더로 사라진다. 같은 이유로 경로 함수 안이 아니라 진입점에서만
부른다. 새 폴더가 이미 있으면 합치지 않는다(어느 쪽이 맞는지 모른다). 옮기기 전부터 떠 있던 패널(`mux watch`)은 옛 바이너리라
옛 자리에 계속 쓰므로, 설치한 뒤 패널을 다시 띄운다(패널은 새 바이너리를 보면 스스로 exec 한다, panel.md).

## 패널 만들기는 잠근다 (모든 OS)

클라이언트가 붙는 순간 훅 여럿(`client-attached`·`client-resized`·`after-resize-window`)이 각자 `mux panel --auto` 를 부르고,
패널이 없는 것을 본 훅마다 패널을 연다 — macOS e2e 에서 붙은 지 100ms 안에 한 창에 패널 둘이 섰다
(`TestVSCodeOnlyFitsExactly`, 앞 시험 뒤에 돌 때마다). 확인과 생성 사이의 경쟁이라 Linux 에도 있는 틈이고, macOS 는 새
프로세스가 늦게 떠서 그 틈이 넓을 뿐이다. `TogglePanel` 은 **패널이 없어 만들어야 할 때만** `flock`(임시 폴더의
`mux-panel-<uid>.lock`)을 잡고 다시 확인한다 — 이미 패널이 있는 흔한 훅은 예전처럼 `list-panes` 두 번이다. tmux 의
`wait-for -L` 이 아닌 것은 잠근 훅이 죽으면 풀리지 않아 그 뒤의 모든 훅이 멈추기 때문이다(flock 은 서술자와 함께 풀린다).
잠금을 못 잡으면 잠그지 않고 간다 — 잠금이 없던 때의 동작이다.

## 시험 장치

- `scripts/verify.sh` — 커밋 메시지 판정의 `grep -P` 는 macOS(BSD grep)에 없어 같은 정규식을 perl 이 본다. bash 3.2 는 `$n개` 처럼 변수 뒤에 붙은 한글을 이름으로 읽어 `${n}` 으로 쓴다.
- `scripts/tmux-assumptions.sh` — `pty_run`(util-linux `script -qfc CMD LOG` / BSD `script -qF LOG sh -c CMD`; macOS 의
  script 는 stdin 이 FIFO 면 바로 끝나서 `cat` 으로 파이프를 잇는다), `now_ns`(BSD date 에 `%N` 이 없다), `real_path`
  (`mktemp -d` 는 `/var/folders/…` 이고 tmux·셸은 `/private/var/…` 를 적는다), `wc -l` 의 앞 빈칸, `ps --ppid` 대신
  `pgrep -P`, bash 3.2 가 `$( )` 안의 `case` 를 못 읽어 패턴 앞에 `(`. 죽은 서버의 흔적은 macOS 에서 진짜 소켓으로 만든다
  (일반 파일이면 ENOTSOCK 이라 문구가 다르다 — 진짜 남은 소켓에는 macOS 도 `no server running on` 이다). 2026-12-26 120/120.
- e2e — 임시 폴더를 심링크 푼 길로 쓰고, `script` 문법을 OS 별로 고르고(`scriptCommand`), 가짜 Claude 의 `procStart` 를
  macOS 꼴로 적고, 좀비 판정을 `ps -o stat=` 로 한다. tmux 소켓을 두는 시험 폴더는 짧은 `/tmp` 아래다(소켓 경로는 macOS
  104바이트까지). 맥의 `/bin/sh`(bash)는 명령 하나뿐인 `-c` 를 포크 없이 exec 하므로 «일하는 셸» 흉내는 `sleep 30; true` 다.

## 아직 Linux 만인 것

- 편집기 창 올리기(`ui/windowfocus.go` 의 GNOME 확장, `vscodeRunning`·`processRunning` 의 `/proc` 훑기, `~/.config/Code` 의
  창 목록). macOS 에서는 «열린 창이 없다» 로 읽혀 왼쪽 클릭이 아무 창도 올리지 않는다. 오른쪽 클릭으로 `code` 를 띄우는 것은
  macOS 앱 번들 경로도 찾는다(panel.md).
