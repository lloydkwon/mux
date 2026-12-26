#!/usr/bin/env bash
# mux 가 tmux 에 대해 "이렇게 동작한다"고 가정하고 있는 것들을 실제로 확인한다.
#
# tmux 는 apt/brew 로 조용히 올라가고, 여기 적힌 것들이 바뀌면 mux 는 에러 없이
# 이상해진다 — 패널이 안 열리거나, 파싱이 어긋나거나, 훅이 헛돈다. 그래서 버전이
# 바뀔 때마다 사람이 기억해 내는 대신 이 스크립트를 돌린다.
#
#   scripts/tmux-assumptions.sh                  # PATH 의 tmux 로
#   scripts/tmux-assumptions.sh -v               # 실패 항목을 더 자세히
#   TMUX_BIN=/path/to/tmux scripts/...           # 특정 바이너리로
#
# TMUX_BIN 이 있는 이유: 올리기 *전에* 확인하려는 것이다. 새 tmux 를 PATH 에
# 올리는 순간 클라이언트만 새 버전이 되고 돌고 있는 서버는 옛 버전이라
# 프로토콜이 어긋나 모든 tmux 호출이 거부된다 — 서버를 재시작해야 풀리고,
# 그건 열려 있는 작업을 전부 끊는 일이다. 후보 바이너리를 PATH 밖에 두고
# 여기에만 물려 보면 그 대가를 치르기 전에 답을 얻는다.
#
# 검사 대상은 mux 소스가 실제로 실행하는 명령과 파싱하는 포맷이다. 새 가정을
# 코드에 넣으면 여기에도 한 줄 넣는다 — 안 그러면 다음 업그레이드 때 그 하나만
# 조용히 깨진다.
#
# 전용 소켓(-L)과 -f /dev/null 로 돈다. 사용자의 서버에 붙으면 훅이 패널을 만들고
# 세션을 건드리므로, 격리는 편의가 아니라 요구사항이다.

set -uo pipefail

SOCKET="mux-assume-$$"
VERBOSE=${1:-}
TMUX_BIN=${TMUX_BIN:-tmux}
FAILED=0
CHECKED=0

t() { "$TMUX_BIN" -L "$SOCKET" -f /dev/null "$@"; }

# pty_run CMD LOG — CMD 를 가짜 터미널 안에서 sh 로 돌리고 화면을 LOG 에 바로바로 적는다. script(1) 의 문법이 다르다:
# util-linux 는 «-qfc CMD LOG», BSD(macOS)는 «-qF LOG 명령…». macOS 의 script 는 stdin 이 FIFO 면 바로 끝나서
# (2026-12-26 실측, 파이프는 받는다) 그때는 cat 이 FIFO 를 파이프로 잇는다. 모두 exec 이라 «pty_run … &» 의 $! 가
# script 자신이다 — 절 끝의 kill 이 클라이언트를 끝낸다.
pty_run() {
	if [ "$(uname -s)" = Darwin ]; then
		if [ -p /dev/stdin ]; then
			exec script -qF "$2" /bin/sh -c "$1" < <(cat)
		fi
		exec script -qF "$2" /bin/sh -c "$1"
	fi
	exec script -qfc "$1" "$2"
}

# now_ns 는 지금 시각(나노초)이다. BSD date 는 %N 을 모른다.
now_ns() {
	if [ "$(uname -s)" = Darwin ]; then
		perl -MTime::HiRes=time -e 'printf "%d\n", time() * 1e9'
	else
		date +%s%N
	fi
}

# real_path 는 심링크를 푼 폴더다 — tmux·셸은 그 길을 적는다(macOS 의 /var·/tmp 는 /private 아래로 가는 심링크).
real_path() { (cd "$1" && pwd -P); }

# GitHub Actions 에는 TERM 이 없다. 그러면 script(1) 로 붙이는 tmux 클라이언트가 «맞지 않는 터미널»
# 이라며 붙지 못해 11·13절이 실패했고, 14절은 읽는 쪽 없는 FIFO 에 쓰다가 6시간 뒤 강제로 끝났다
# (2026-11-02, ubuntu-26.04 러너의 tmux 3.6). e2e 의 attach 처럼 정해 준다.
case "${TERM:-}" in "" | dumb | unknown) export TERM=xterm-256color ;; esac

# kill-server 는 서버만 죽이고 소켓 파일은 남긴다 — 돌릴 때마다 /tmp 에 하나씩
# 쌓이므로 파일까지 지운다.
cleanup() {
	"$TMUX_BIN" -L "$SOCKET" kill-server 2>/dev/null || true
	rm -f "${TMUX_TMPDIR:-/tmp}/tmux-$(id -u)/$SOCKET"
}
trap cleanup EXIT

# ok <설명> <기대> <실제>
ok() {
	CHECKED=$((CHECKED + 1))
	if [ "$2" = "$3" ]; then
		printf '  ok    %s\n' "$1"
	else
		FAILED=$((FAILED + 1))
		printf '  FAIL  %s\n        기대: %s\n        실제: %s\n' "$1" "$2" "$3"
	fi
}

# okc <설명> <실제가 포함해야 할 것> <실제>
okc() {
	CHECKED=$((CHECKED + 1))
	case "$3" in
	*"$2"*) printf '  ok    %s\n' "$1" ;;
	*)
		FAILED=$((FAILED + 1))
		printf '  FAIL  %s\n        포함해야: %s\n        실제: %s\n' "$1" "$2" "$3"
		;;
	esac
}

# settled_cwd <pane 대상> — 방금 만든 pane 의 #{pane_current_path} 를, 자식이 chdir 을 마친 뒤의 값으로 읽는다.
# tmux 는 fdforkpty 로 자식을 만들고 그 자식 안에서 chdir 한 뒤 exec 한다(spawn.c, 3.6a 기준 370·403행). 그 사이에
# 읽으면 빈 값(자식이 아직 pty 의 앞쪽 프로세스가 아니다)이나 서버 프로세스의 폴더가 나온다. 2026-11-23 ubuntu-26.04
# 러너(3.6)에서 17절이 서버 폴더를 읽어 한 번 깨졌다. 3.6 컨테이너(CPU 1개, 빈 반복 8개)에서 바로 읽으면 1,200번 중
# 12번 빈 값이었고, 이 규칙으로 읽으면 0번이었다. # 가 없는 폴더에서도 같다. 빈 값이나 서버 폴더면 0.1초씩
# 최대 2초 기다린다. 판정은 바꾸지 않는다 — 2초 뒤에도 그 값이면 그대로 내고, 단언이 실패로 보인다.
SERVER_CWD=""
settled_cwd() {
	if [ -z "$SERVER_CWD" ]; then
		SERVER_CWD=$(readlink "/proc/$(t display-message -p '#{pid}')/cwd" 2>/dev/null || pwd -P)
	fi
	local v _
	for _ in $(seq 20); do
		v=$(t display-message -p -t "$1" '#{pane_current_path}')
		[ -n "$v" ] && [ "$v" != "$SERVER_CWD" ] && break
		sleep 0.1
	done
	printf '%s' "$v"
}

if ! command -v "$TMUX_BIN" >/dev/null 2>&1 && [ ! -x "$TMUX_BIN" ]; then
	echo "tmux 를 찾을 수 없습니다: $TMUX_BIN" >&2
	exit 2
fi
VERSION=$("$TMUX_BIN" -V)
echo "$VERSION 로 검사합니다 (소켓 $SOCKET)"
echo

# ── 1. 버전 파싱 ─────────────────────────────────────────────────────────────
# tmux/popup.go 의 getTmuxVersion 이 "tmux 3.4" / "tmux 3.2a" 를 파싱해 3.2 미만이면
# 팝업 모드를 거절한다. 이 문자열 모양이 바뀌면 팝업이 통째로 막힌다.
echo "버전"
okc "$TMUX_BIN -V 가 'tmux <숫자>' 로 시작한다" "tmux " "$VERSION"
NUM=$(printf '%s' "$VERSION" | sed 's/^tmux //; s/[a-z-].*$//')
ok "3.2 이상 (display-popup 요구사항)" "yes" \
	"$(awk -v v="$NUM" 'BEGIN{print (v+0 >= 3.2) ? "yes" : "no"}')"

t new-session -d -s a -c /tmp -x 200 -y 40
t new-session -d -s b -c /tmp -x 200 -y 40
PANE=$(t list-panes -t a -F '#{pane_id}' | head -1)
# 창은 ID 로 잡는다. 이 서버는 -f /dev/null 로 뜨므로 base-index 가 사용자 설정이
# 아니라 tmux 기본값이고, a:1 같은 인덱스 표기는 여기서 존재하지 않는다.
WIN=$(t display-message -p -t "$PANE" '#{window_id}')

# ── 2. 세션 목록 포맷 ────────────────────────────────────────────────────────
# tmux/session.go 의 listFormat. parseLine 은 최소 11칸을 요구하고 12칸까지 읽으며,
# 마지막이 @mux_note 라 비어 있어도 칸은 있어야 한다. 메모가 맨 뒤인 것은 그 값만
# 사용자가 직접 치는 것이라, SplitN 의 잔여값 자리여야 '|' 가 들어가도 안전하기
# 때문이다.
echo
echo "세션 목록 (tmux/session.go listFormat)"
LF='#{session_name}|#{session_windows}|#{session_created}|#{session_attached}|#{pane_current_path}|#{session_activity}|#{pane_current_command}|#{pane_pid}|#{window_index}|#{pane_index}|#{@project_dir}|#{@mux_note}'
LINE=$(t list-sessions -F "$LF" | head -1)
ok "필드 12칸" "12" "$(printf '%s' "$LINE" | awk -F'|' '{print NF}')"
ok "첫 칸이 세션 이름" "a" "$(printf '%s' "$LINE" | cut -d'|' -f1)"

# ── 3. 사용자 옵션 ───────────────────────────────────────────────────────────
# @project_dir / @mux_panel_off / @mux_panel_min_width 이 전부 이 규칙에 얹혀 있다.
echo
echo "사용자 옵션 (@...)"
ok "없는 옵션은 빈 문자열, 에러 아님" "0:" "$(t show-options -qv -t a @nope >/dev/null 2>&1; printf '%s:%s' "$?" "$(t show-options -qv -t a @nope 2>/dev/null)")"
t set-option -t a @project_dir /tmp/proj
ok "세션 옵션 읽기" "/tmp/proj" "$(t show-options -qv -t a @project_dir)"
ok "세션 옵션이 pane 대상 포맷에서 해석된다" "/tmp/proj" \
	"$(t display-message -p -t "$PANE" '#{@project_dir}')"
ok "list-sessions 포맷에서도 해석된다" "/tmp/proj" \
	"$(t list-sessions -F '#{@project_dir}' -f '#{==:#{session_name},a}')"
ok "다른 세션에는 새지 않는다" "" "$(t show-options -qv -t b @project_dir)"
# @mux_note. 세션 메모는 이 왕복 하나에 전부 얹혀 있다 — 쓰고, listFormat 으로
# 돌아오고, 지우면 사라진다. 파이프가 든 메모까지 확인하는 이유는 그게 마지막
# 필드여서 안전하다는 것이 parseLine 의 전제이기 때문이다.
t set-option -t a @mux_note '라벨링 후 진행 | 2차'
ok "세션 메모 쓰기/읽기" "라벨링 후 진행 | 2차" "$(t show-options -qv -t a @mux_note)"
ok "메모가 list-sessions 포맷 마지막 칸으로 온다" "라벨링 후 진행 | 2차" \
	"$(t list-sessions -F "$LF" -f '#{==:#{session_name},a}' | cut -d'|' -f12-)"
t set-option -ut a @mux_note
ok "세션 옵션 -ut 로 해제" "" "$(t show-options -qv -t a @mux_note)"
t set-option -w -t "$WIN" @mux_panel_off 1
ok "창 옵션 -w 쓰기/읽기" "1" "$(t show-options -wqv -t "$WIN" @mux_panel_off)"
t set-option -wu -t "$WIN" @mux_panel_off
ok "창 옵션 -wu 로 해제" "" "$(t show-options -wqv -t "$WIN" @mux_panel_off)"

# ── 4. pane 조회 포맷 ────────────────────────────────────────────────────────
# panelWindow / findPanelPane / WindowShape 이 이 세 포맷의 모양에 의존한다.
echo
echo "pane 조회 포맷 (tmux/panel.go)"
WD=$(t display-message -p -t "$PANE" '#{window_id} #{pane_current_path}')
ok "'<window_id> <path>' 이고 @ 로 시작" "yes" \
	"$(case "$WD" in (@*' '/*) echo yes ;; (*) echo no ;; esac)"
WS=$(t display-message -p -t "$PANE" '#{window_width} #{window_panes}')
ok "'<width> <panes>' 가 숫자 둘" "200 1" "$WS"

# ── 5. split-window 로 정확한 폭 ─────────────────────────────────────────────
# 패널은 열릴 때 폭을 -l 로 지정한다. 나중에 리사이즈하면 잘못된 크기로 한 번
# 깜빡이기 때문이다. -d 는 포커스를 원래 pane 에 남긴다.
echo
echo "패널 열기 (split-window)"
BEFORE=$(t display-message -p -t a '#{pane_id}')
t split-window -d -f -h -l 48 -c /tmp -t "$WIN"
NEW=$(t list-panes -t "$WIN" -F '#{pane_id} #{pane_width}'  | tail -1)
ok "-l 48 이 정확히 48칸" "48" "$(printf '%s' "$NEW" | awk '{print $2}')"
ok "-d 라서 활성 pane 이 그대로" "$BEFORE" "$(t display-message -p -t a '#{pane_id}')"

# ── 6. pane 시작 명령 ────────────────────────────────────────────────────────
# 패널을 알아보는 유일한 표식이다 (tmux/panel.go panelCommand). 마커를 따로 두지
# 않는 이유가 tmux 가 이걸 기억해 주기 때문이라, 사라지면 패널을 못 찾는다.
echo
echo "pane 시작 명령 (패널 식별)"
t split-window -d -t "$WIN" 'sleep 300' 
okc "list-panes 가 시작 명령을 돌려준다" "sleep 300" \
	"$(t list-panes -t "$WIN" -F '#{pane_id} #{pane_start_command}'  | tr '\n' ' ')"
okc "list-panes -a 로 서버 전체 조회" "sleep 300" \
	"$(t list-panes -a -F '#{pane_start_command}' | tr '\n' ' ')"

# ── 7. 배치 캡처 ─────────────────────────────────────────────────────────────
# tmux/screen.go 는 여러 pane 의 화면을 한 번의 fork 로 가져온다 (세 번 호출 대비
# 4ms 대 12ms). 명령 목록과 구분자 출력이 이 구조의 전제다.
echo
echo "배치 캡처 (tmux/screen.go)"
SEP='@@@mux-capture-sep@@@'
BATCH=$(t capture-pane -p -t "$PANE" ';' display-message -p "$SEP" ';' capture-pane -p -t "$PANE")
ok "한 번의 호출에 구분자가 정확히 1개" "1" "$(printf '%s\n' "$BATCH" | grep -c "^$SEP$")"
# -J 는 접힌 줄을 이어 붙인다. 없으면 좁은 pane 에서 긴 경로가 두 줄로 쪼개진다.
t capture-pane -p -J -S -5 -t "$PANE" >/dev/null 2>&1
ok "capture-pane -J (접힌 줄 잇기) 를 받는다" "0" "$?"

# ── 8. 훅과 run-shell 의 포맷 확장 ───────────────────────────────────────────
# `bind a run-shell "... -t #{pane_id}"` 와 패널 훅 전체가 여기 달려 있다.
# run-shell 이 포맷을 확장하지 않으면 mux 는 리터럴 "#{pane_id}" 를 받는다.
echo
echo "훅 / run-shell 포맷 확장"
OUT=$(mktemp); t run-shell "echo '#{pane_id}' > $OUT"
for _ in $(seq 1 20); do [ -s "$OUT" ] && break; sleep 0.1; done
okc "run-shell 이 #{pane_id} 를 확장한다" "%" "$(cat "$OUT")"

t set-hook -g after-new-session "run-shell \"echo hook:'#{pane_id}' > $OUT\""
: >"$OUT"; t new-session -d -s hooked -c /tmp
for _ in $(seq 1 20); do [ -s "$OUT" ] && break; sleep 0.1; done
okc "after-new-session 훅이 실제로 뜬다" "hook:%" "$(cat "$OUT")"
rm -f "$OUT"

# ── 9. 클라이언트 조회 ───────────────────────────────────────────────────────
# SessionOnlyInVSCode 가 client_pid 로 /proc 을 읽는다. 붙은 클라이언트가 없으면
# 빈 출력이어야 하고, 그걸 mux 는 "판단 불가"로 읽는다.
echo
echo "클라이언트 조회 (VS Code 판별)"
ok "붙은 클라이언트가 없으면 빈 출력" "" "$(t list-clients -t a -F '#{client_pid}')"

# ── 10. 서버 특정과 소켓 되살리기 ────────────────────────────────────────────
# tmux/revive.go 전체가 여기 달려 있다. 2026-09-01 /tmp 이 비워지며 소켓이
# unlink 됐고, 서버는 살아 있는데 아무도 닿을 수 없어 세션 7개가 통째로 사라진
# 것처럼 보였다. man 이 문서화한 SIGUSR1 복구가 그 답인데, 이 세 가지가 전부
# 실제로 그렇게 동작해야 성립한다.
echo
echo "서버 특정과 소켓 되살리기"
# 폴더는 심링크를 푼 길이다 — tmux 가 그렇게 적는다(macOS 의 /tmp 는 /private/tmp 로 가는 심링크).
SOCK="$(cd "${TMUX_TMPDIR:-/tmp}" && pwd -P)/tmux-$(id -u)/$SOCKET"
SPID=$(t display-message -p '#{pid}')
ok "#{pid} 가 살아 있는 프로세스" "yes" \
	"$(kill -0 "$SPID" 2>/dev/null && echo yes || echo no)"
if [ "$(uname -s)" = Darwin ]; then
	# macOS 의 tmux 는 서버도 클라이언트도 comm 이 «tmux» 다 — tmux/procinfo_darwin.go 는 부모가 launchd(1)인 «tmux» 를
	# 서버로 읽는다(2026-12-26, 3.8a 실측). 서버가 데몬이 되며 launchd 의 자식이 된다는 것이 그 가정이다.
	ok "#{pid} 가 tmux 서버다 (comm «tmux», 부모 launchd)" "tmux 1" \
		"$(ps -o ucomm= -o ppid= -p "$SPID" 2>/dev/null | awk '{print $1, $2}')"
else
	ok "#{pid} 가 tmux 서버다 (comm 으로 확인)" "tmux: server" \
		"$(cat /proc/"$SPID"/comm 2>/dev/null)"
fi
ok "#{socket_path} 가 실제 소켓 경로" "$SOCK" "$(t display-message -p '#{socket_path}')"

# 소켓을 지우면 서버는 살아 있어도 아무도 닿지 못한다 — 사고의 핵심.
rm -f "$SOCK"
t list-sessions >/dev/null 2>&1
ok "소켓이 없으면 호출이 실패한다" "no" \
	"$(t has-session -t a 2>/dev/null && echo yes || echo no)"
ok "그래도 서버는 살아 있다" "yes" \
	"$(kill -0 "$SPID" 2>/dev/null && echo yes || echo no)"

# man: "the SIGUSR1 signal may be sent to the tmux server process to recreate it".
kill -USR1 "$SPID" 2>/dev/null
for _ in $(seq 1 20); do [ -S "$SOCK" ] && break; sleep 0.1; done
ok "SIGUSR1 이 소켓을 다시 만든다" "yes" "$([ -S "$SOCK" ] && echo yes || echo no)"
ok "그리고 세션이 그대로 돌아온다" "yes" \
	"$(t has-session -t a 2>/dev/null && echo yes || echo no)"

# ── 11. 클라이언트 목록과 유령 분리 ──────────────────────────────────────────
# tmux/client.go 의 clientListFormat 과 StaleClients. 패널이 이 목록만 보고
# detach-client 를 부르므로, 여기서 어긋나면 «붙어 있는 터미널이 끊긴다» —
# 이 저장소에서 잘못됐을 때 가장 비싼 축에 드는 동작이다.
#
# #{client_activity} 를 유닉스 초로 읽는 것이 핵심 가정이다. #{t:client_activity}
# 는 "Thu Sep  3 18:58:18 2026" 처럼 서버 로케일에 따라 나와 파싱할 수 없다.
echo
echo "클라이언트 목록 (tmux/client.go)"

# 클라이언트가 있어야 답이 나오는 절이라 pty 를 하나 붙인다. script(1) 이 없으면
# 이 절만 건너뛴다 — 나머지 검사를 통째로 못 돌리게 만들 이유가 없다.
if command -v script >/dev/null 2>&1; then
	pty_run "$TMUX_BIN -L $SOCKET -f /dev/null attach-session -t a" /dev/null \
		>/dev/null 2>&1 &
	SCRIPT_PID=$!
	for _ in $(seq 1 30); do
		[ -n "$(t list-clients -F '#{client_tty}' 2>/dev/null)" ] && break
		sleep 0.1
	done

	CF='#{client_tty}|#{client_width}|#{client_height}|#{client_session}|#{client_activity}'
	CLINE=$(t list-clients -F "$CF" | head -1)
	ok "필드 5칸" "5" "$(printf '%s' "$CLINE" | awk -F'|' '{print NF}')"
	okc "첫 칸이 tty 경로" "/dev/" "$(printf '%s' "$CLINE" | cut -d'|' -f1)"
	ok "폭이 숫자" "yes" \
		"$(printf '%s' "$CLINE" | awk -F'|' '{print ($2 ~ /^[0-9]+$/) ? "yes" : "no"}')"
	ok "붙은 세션 이름이 실린다" "a" "$(printf '%s' "$CLINE" | cut -d'|' -f4)"
	# 로케일 문자열이 아니라 유닉스 초여야 한다. 파싱에 실패하면 parseClientLine 이
	# 그 줄을 버리므로 조용히 «유령이 하나도 없다» 가 된다.
	# 반복 {9,} 은 쓰지 않는다 — mawk 1.3.4 는 그것을 몰라 값과 상관없이 «no» 였다
	# (2026-10-20 이 기계의 awk 가 gawk 에서 mawk 로 바뀐 뒤 드러났다).
	ok "client_activity 가 유닉스 초" "yes" \
		"$(printf '%s' "$CLINE" | awk -F'|' '{print ($5 ~ /^[0-9]+$/ && length($5) >= 9) ? "yes" : "no"}')"
	ok "그리고 최근이다 (10분 안)" "yes" \
		"$(printf '%s' "$CLINE" | awk -F'|' -v n="$(date +%s)" \
			'{print (n - $5 < 600) ? "yes" : "no"}')"

	# detach-client -t <tty> 가 그 클라이언트만 끊고 세션은 남긴다.
	TTY=$(printf '%s' "$CLINE" | cut -d'|' -f1)
	t detach-client -t "$TTY" 2>/dev/null
	for _ in $(seq 1 30); do
		[ -z "$(t list-clients -F '#{client_tty}' 2>/dev/null)" ] && break
		sleep 0.1
	done
	ok "detach-client -t <tty> 가 그 클라이언트를 끊는다" "" \
		"$(t list-clients -F '#{client_tty}' 2>/dev/null)"
	ok "세션은 살아 있다" "yes" \
		"$(t has-session -t a 2>/dev/null && echo yes || echo no)"
	kill "$SCRIPT_PID" 2>/dev/null || true
	wait "$SCRIPT_PID" 2>/dev/null || true
else
	echo "  SKIP  script(1) 이 없어 pty 를 못 붙였습니다"
fi

# ── 12. 복원 직후 활성 pane 바로잡기 ─────────────────────────────────────────
# tmux/resurrect.go 의 ResurrectPostRestore. resurrect 는 활성 pane 을
# `switch-client -t 세션:창` 뒤 `select-pane -t <번호>` 로 고르는데, continuum 이
# 서버 시작 때 돌리면 붙은 클라이언트가 없어 switch-client 가 실패하고 번호만 준
# select-pane 은 엉뚱한 창을 가리킨다 — 그래서 창마다 마지막에 만든 pane(옛 패널
# 자리)이 활성으로 남았다. mux 는 `=세션:창.pane` 전체 주소로 다시 고르는데, 그게
# 세션의 현재 창을 건드리지 않아야 복원된 «현재 창» 이 그대로다.
echo
echo "복원 직후 활성 pane (tmux/resurrect.go)"
t new-session -d -s r -x 100 -y 20
FIRST=$(t display-message -p -t r '#{window_index}')
t new-window -t r
SECOND=$(t display-message -p -t r '#{window_index}')
t split-window -t "=r:$SECOND"
t split-window -t "=r:$SECOND"
t select-window -t "=r:$FIRST"
t select-pane -t "=r:$SECOND.0"
ok "다른 창에 select-pane -t =세션:창.pane 해도 현재 창은 그대로" "$FIRST" \
	"$(t display-message -p -t r '#{window_index}')"
ok "그 창의 활성 pane 은 바뀐다" "0" "$(t display-message -p -t "=r:$SECOND" '#{pane_index}')"
ok "#{window_panes} 가 창의 pane 수" "3" "$(t display-message -p -t "=r:$SECOND.2" '#{window_panes}')"

# ── 13. mouse off 에서 패널 클릭이 닿는 조건 ─────────────────────────────────
# ui/watch.go 의 패널 클릭과 mouseOff 안내. `mouse off` 에서 tmux 는 바깥 터미널의
# 마우스 보고를 «활성 pane» 의 마우스 모드에 맞춰 켜고 끈다. 그래서 claude 처럼
# 마우스를 켜는 프로그램이 활성인 창에서만 패널 클릭이 도착하고, 셸이 활성인 창에서는
# 터미널이 클릭을 보내지 않아 패널이 아무것도 받지 못한다. 바깥으로 나가는 바이트를
# script(1) 의 기록으로 받아 `ESC[?1000h` 가 나가는지 본다.
echo
echo "mouse off 와 바깥 마우스 보고 (ui/watch.go 패널 클릭)"
if command -v script >/dev/null 2>&1; then
	# 3.8 부터 mouse 의 기본값이 on 이다(CHANGES 3.7c→3.8). -f /dev/null 로 도는 이 서버가 3.4 처럼
	# off 로 시작한다고 기대하면, 3.8 에서는 바깥 마우스 보고가 처음부터 켜져 있어 아래 단언이 헛돈다.
	t set -g mouse off
	t new-session -d -s m -x 100 -y 20 "sleep 300"
	t split-window -h -t m "printf '\033[?1000h\033[?1006h'; sleep 300"
	MOUSE_PANE=$(t display-message -p -t m '#{pane_id}')
	SHELL_PANE=$(t list-panes -t m -F '#{pane_id}' | grep -vx "$MOUSE_PANE")
	MLOG=$(mktemp)
	pty_run "$TMUX_BIN -L $SOCKET -f /dev/null attach-session -t m" "$MLOG" \
		>/dev/null 2>&1 &
	MPID=$!
	for _ in $(seq 1 30); do
		[ -n "$(t list-clients -t m -F '#{client_tty}' 2>/dev/null)" ] && break
		sleep 0.1
	done
	sleep 0.5
	ON=$(printf '\033[?1000h')
	# mouse_on_after <명령…>: 명령 뒤에 바깥으로 «마우스 보고 켜기» 가 나갔는지.
	mouse_on_after() {
		local mark
		mark=$(wc -c <"$MLOG")
		"$@"
		sleep 0.5
		tail -c +$((mark + 1)) "$MLOG" | grep -qF -- "$ON" && echo yes || echo no
	}
	ok "mouse off, 셸 pane 이 활성이면 마우스 보고를 켜지 않는다" "no" \
		"$(mouse_on_after t select-pane -t "$SHELL_PANE")"
	ok "mouse off, 마우스를 켠 pane 이 활성이면 켠다" "yes" \
		"$(mouse_on_after t select-pane -t "$MOUSE_PANE")"
	t select-pane -t "$SHELL_PANE"
	sleep 0.3
	ok "mouse on 이면 셸 pane 이 활성이어도 켠다" "yes" \
		"$(mouse_on_after t set -g mouse on)"
	t set -g mouse off
	kill "$MPID" 2>/dev/null || true
	wait "$MPID" 2>/dev/null || true
	rm -f "$MLOG"
else
	echo "  SKIP  script(1) 이 없어 pty 를 못 붙였습니다"
fi

# ── 14. 쓰는 터미널이 바뀔 때 ────────────────────────────────────────────────
# tmux/viewport.go 는 창을 «가장 최근에 쓴 터미널» 크기로 고정하고, tmux.conf 는
# 그 밖의 창에 window-size latest 를 쓴다. 다시 맞추는 계기는 tmux/setuppanel.go 의
# client-active·client-detached 훅이다. 하나라도 안 돌면 밖에서 ssh 로 쓰다 집에
# 돌아와 kitty 에 입력해도 창이 ssh 크기에 머문다.
#
# 클라이언트 둘을 script(1) 로 붙이고, 각자의 표준입력(FIFO)에 글자를 써서 «그
# 클라이언트에서 입력했다»를 만든다.
echo
echo "쓰는 터미널 따라가기 (tmux/viewport.go, tmux/setuppanel.go)"

if command -v script >/dev/null 2>&1 && command -v mkfifo >/dev/null 2>&1; then
	AT=$(real_path "$(mktemp -d)")
	mkfifo "$AT/in1" "$AT/in2"
	sleep 60 >"$AT/in1" &
	HOLD1=$!
	sleep 60 >"$AT/in2" &
	HOLD2=$!
	t set -g window-size latest
	t set-hook -g client-active "run-shell 'echo active #{client_tty} >> $AT/log'"
	t set-hook -g client-detached "run-shell 'echo detached #{pane_id} >> $AT/log'"

	SHELL=/bin/sh pty_run "stty rows 40 cols 200; exec $TMUX_BIN -L $SOCKET -f /dev/null attach-session -t a" \
		/dev/null <"$AT/in1" >/dev/null 2>&1 &
	BIG=$!
	sleep 0.5
	SHELL=/bin/sh pty_run "stty rows 25 cols 120; exec $TMUX_BIN -L $SOCKET -f /dev/null attach-session -t a" \
		/dev/null <"$AT/in2" >/dev/null 2>&1 &
	SMALL=$!
	for _ in $(seq 1 30); do
		[ "$(t list-clients -F x 2>/dev/null | wc -l)" -ge 2 ] && break
		sleep 0.1
	done
	# 붙지 못한 클라이언트가 있으면 아래의 FIFO 쓰기는 읽는 쪽이 없어 영원히 기다린다 — 실패로
	# 적고 이 절을 건너뛴다. 쓰기에도 상한을 둔다(fifo_put).
	fifo_put() { timeout 5 sh -c 'printf %s "$1" >"$2"' _ "$1" "$2" || echo "  (FIFO $2 에 쓰지 못했다 — 읽는 클라이언트가 없다)"; }
	CLIENTS=$(t list-clients -F x 2>/dev/null | wc -l | tr -d " ")
	ok "클라이언트 둘이 script(1) 로 붙는다" "2" "$CLIENTS"
fi
if [ "${CLIENTS:-0}" -ge 2 ]; then
	TTY_BIG=$(t list-clients -F '#{client_height} #{client_tty}' | awk '$1==40{print $2}')
	TTY_SMALL=$(t list-clients -F '#{client_height} #{client_tty}' | awk '$1==25{print $2}')
	: >"$AT/log"

	fifo_put 'x' "$AT/in1"
	sleep 0.5
	ok "latest: 창이 방금 입력한 큰 클라이언트 크기 (200x39)" "200x39" \
		"$(t display -p -t a '#{window_width}x#{window_height}')"
	fifo_put 'y' "$AT/in2"
	sleep 0.5
	ok "latest: 작은 쪽에서 입력하면 그 크기 (120x24)" "120x24" \
		"$(t display -p -t a '#{window_width}x#{window_height}')"
	fifo_put 'z' "$AT/in2"
	sleep 0.5
	# 바뀔 때만 돈다 — 같은 클라이언트가 계속 입력해도 한 줄씩 쌓이지 않는다.
	ok "client-active 는 최근 클라이언트가 바뀔 때마다 돈다" \
		"active $TTY_BIG|active $TTY_SMALL" "$(paste -sd'|' "$AT/log")"

	# 끊긴 터미널: 클라이언트 프로세스를 죽인다(ssh 연결이 끊긴 것과 같은 모양).
	kill "$(t list-clients -F '#{client_tty} #{client_pid}' | awk -v t="$TTY_SMALL" '$1==t{print $2}')" 2>/dev/null
	sleep 0.7
	okc "client-detached 는 프로세스가 죽어도 돈다, #{pane_id} 도 펼쳐진다" "detached %" \
		"$(command grep detached "$AT/log")"
	ok "남은 클라이언트가 최근이 되며 client-active 가 한 번 더 돈다" "active $TTY_BIG" \
		"$(command grep active "$AT/log" | tail -1)"

	kill "$BIG" "$SMALL" "$HOLD1" "$HOLD2" 2>/dev/null || true
	wait "$BIG" "$SMALL" "$HOLD1" "$HOLD2" 2>/dev/null || true
	rm -rf "$AT"
elif [ -n "${AT:-}" ]; then
	# 클라이언트가 붙지 않았다 — 위에서 실패로 적었다. 띄운 것들만 치운다.
	kill "$BIG" "$SMALL" "$HOLD1" "$HOLD2" 2>/dev/null || true
	wait "$BIG" "$SMALL" "$HOLD1" "$HOLD2" 2>/dev/null || true
	rm -rf "$AT"
	echo "  SKIP  클라이언트가 붙지 않아 이 절의 나머지를 건너뜁니다"
else
	echo "  SKIP  script(1) 이나 mkfifo 가 없어 클라이언트를 붙이지 못했습니다"
fi

# ── 15. 에이전트 프롬프트 ───────────────────────────────────────────────────
# tmux/agent_prompt.go 는 다른 Claude 의 입력창에 글을 친다(`mux agent prompt`). 글은
# send-keys -l -- 로 한 번 치고, Enter 는 따로 보내고, 어긋나면 친 글자 수만큼 BSpace 로
# 되돌린다. 아래가 그 전제다 — cat 이 도는 pane 에서 tty 에코로 확인한다.
echo
echo "에이전트 프롬프트 (tmux/agent_prompt.go)"
AP=$(t new-session -d -P -F '#{pane_id}' -s agentapi -x 120 -y 30 cat)
sleep 0.3
apcount() { sleep 0.4; t capture-pane -p -t "$AP" | grep -c -F -- "$1"; }

t send-keys -t "$AP" -l -- '-n Up Space C-u lit1'
t send-keys -t "$AP" Enter
ok "send-keys -l -- 는 키 이름·플래그 모양 글도 글자 그대로 보낸다, Enter 는 따로 보내도 제출된다" "2" \
	"$(apcount '-n Up Space C-u lit1')"
OUT=$(t send-keys -t "$AP" -l '-n lit2' 2>&1)
okc "-- 가 없으면 '-n' 을 플래그로 읽는다 (그래서 늘 -- 를 넣는다)" "-n" "$OUT"
OUT=$(t send-keys -t "$AP" -l -- 'semi;' bogus-cmd 2>&1)
okc "«;» 로 끝나는 인자는 명령을 끊는다 (뒤 인자가 새 명령이 된다)" "unknown command" "$OUT"
t send-keys -t "$AP" -N 3 BSpace # 위에서 친 'semi' 의 일부가 남았을 수 있다 — 줄을 비운다
t send-keys -t "$AP" C-u
t send-keys -t "$AP" -l -- 'lit3\;'
t send-keys -t "$AP" Enter
ok "«\;» 로 끝나면 «;» 가 글자로 간다" "2" "$(apcount 'lit3;')"
t send-keys -t "$AP" -l -- 'lit4abcdef'
t send-keys -t "$AP" -N 3 BSpace
t send-keys -t "$AP" Enter
# 지운 줄의 에코와 cat 의 출력, 두 줄 모두 'lit4abc' 이고 'def' 는 어디에도 없어야 한다.
ok "send-keys -N 3 BSpace 는 세 글자를 지운다" "2 0" "$(apcount 'lit4abc') $(apcount 'lit4abcd')"
OUT=$(LANG=C LC_ALL=C "$TMUX_BIN" -L "$SOCKET" send-keys -t "$AP" -l -- '한글 ❯ lit5' 2>&1)
t send-keys -t "$AP" Enter
ok "LANG=C 클라이언트가 보낸 한글·❯ 도 그대로 간다" "2" "$(apcount '한글 ❯ lit5')"
t send-keys -t "$AP" -l -- "$(printf '\xe2\x9d\xaf\xc2\xa0lit6')"
sleep 0.4
ok "LANG=C 클라이언트의 capture-pane -p 도 ❯+U+00A0 를 UTF-8 바이트로 낸다" "1" \
	"$(LANG=C LC_ALL=C "$TMUX_BIN" -L "$SOCKET" capture-pane -p -t "$AP" | grep -c "$(printf '\xe2\x9d\xaf\xc2\xa0lit6')")"
t send-keys -t "$AP" C-u
t copy-mode -t "$AP"
ok "#{pane_in_mode} 는 복사 모드에서 1" "1" "$(t display-message -p -t "$AP" '#{pane_in_mode}')"
t send-keys -t "$AP" -X cancel
ok "send-keys -X cancel 로 복사 모드를 빠져나온다" "0" "$(t display-message -p -t "$AP" '#{pane_in_mode}')"
t set-window-option -t "$AP" synchronize-panes on
ok "#{pane_synchronized} 는 synchronize-panes 가 켜진 창에서 1" "1" "$(t display-message -p -t "$AP" '#{pane_synchronized}')"
t set-window-option -t "$AP" synchronize-panes off
ok "#{pane_synchronized} 는 꺼진 창에서 0" "0" "$(t display-message -p -t "$AP" '#{pane_synchronized}')"

# ── 16. session_activity 가 움직이는 때 ──────────────────────────────────────
# docs/design/ai-state.md. pane 출력이나 send-keys 로는 움직이지 않고, 사람이 붙거나 옮겨 오거나 키를 칠
# 때만 움직인다(그쪽은 붙은 클라이언트가 있어야 해서 여기서는 재지 않는다). 문서가 한때 «pane 이 무언가
# 그렸다는 뜻» 이라고 적었다가 2026-11-03 3.8 에서 재고 고쳤다. «내가 마지막으로 있던 세션» 순서를 다시
# 생각할 때의 전제다 — 지금 mux 는 이 값으로 정렬하지 않는다.
echo
echo "session_activity (docs/design/ai-state.md)"
t new-session -d -s act -x 80 -y 10 'while :; do echo tick; sleep 0.2; done'
ACT0=$(t display-message -p -t act '#{session_activity}')
sleep 2.2
t send-keys -t act x
ok "pane 출력과 send-keys 로는 session_activity 가 그대로다" "$ACT0" "$(t display-message -p -t act '#{session_activity}')"
t kill-session -t act

# ── 17. 보관함의 정확한 지목 ──────────────────────────────────────────────────
# docs/design/park.md, tmux/park.go. 보관은 세션을 «=name» 으로 닫고, 복원은 둘째 대화부터 «=name:» 으로
# 창을 더한다. 복원은 이름이 겹치면 «name-2» 를 만드는 기능이라, 같은 이름으로 시작하는 세션이 늘 옆에
# 있을 수 있다. = 없는 kill-session 은 그 이름이 이미 없을 때 접두사로 «name-2» 를 죽인다(2026-11-03 3.8 실측).
echo
echo "보관함의 정확한 지목 (docs/design/park.md)"
PKDIR=$(real_path "$(mktemp -d)")
t new-session -d -s pk -x 80 -y 10
t new-session -d -s pk-2 -x 80 -y 10
PKPANE=$(t new-window -d -P -F '#{pane_id}' -t "=pk:" -c "$PKDIR" sleep 300 1)
ok "new-window -t =name: 은 그 세션에만 창을 더한다" "2 1" \
	"$(t list-windows -t "=pk" | wc -l | tr -d ' ') $(t list-windows -t "=pk-2" | wc -l | tr -d ' ')"
ok "new-window 의 -c 와 인자가 pane 에 남는다" "$PKDIR|sleep 300 1" \
	"$(settled_cwd "$PKPANE")|$(t display-message -p -t "$PKPANE" '#{pane_start_command}')"
# set-option 의 -t 는 pane 대상이라 «=name» 만으로는 «no such session» 이고 «=name:» 이어야 한다. 콜론 없는
# 맨 이름은 그 세션이 없을 때 접두사로 «name-2» 에 쓴다 — 복원이 메모·@project_dir 를 «=name:» 으로 쓰는 이유.
t set-option -t "=pk:" @mux_park_probe on
ok "set-option -t =name: 은 그 세션에만 쓴다" "on|" \
	"$(t show-options -qv -t "=pk:" @mux_park_probe)|$(t show-options -qv -t "=pk-2:" @mux_park_probe)"
t kill-session -t "=pk"
ok "kill-session -t =name 은 그 세션을 닫는다" "no" "$(t has-session -t "=pk" 2>/dev/null && echo yes || echo no)"
ok "그 이름이 없으면 kill-session -t =name 은 실패한다" "fail" "$(t kill-session -t "=pk" 2>/dev/null && echo ok || echo fail)"
ok "그리고 name-2 는 건드리지 않는다" "yes" "$(t has-session -t "=pk-2" 2>/dev/null && echo yes || echo no)"
ok "그 이름이 없으면 set-option -t =name: 도 실패한다" "fail" \
	"$(t set-option -t "=pk:" @mux_park_probe on 2>/dev/null && echo ok || echo fail)"
# TUI 의 x·이름 바꾸기·메모(tmux/session.go, note.go)도 같은 모양으로 지목한다. 확인 창이 떠 있는 사이 그 세션이 사라질
# 수 있고(task done), 그때 맨 이름은 이웃에게 간다.
ok "그 이름이 없으면 rename-session -t =name 도 실패한다" "fail" \
	"$(t rename-session -t "=pk" gone 2>/dev/null && echo ok || echo fail)"
ok "맨 이름 rename-session 은 그때 name-2 의 이름을 바꾼다 (그래서 = 를 붙인다)" "gone" \
	"$(t rename-session -t pk gone 2>/dev/null; t has-session -t "=gone" 2>/dev/null && echo gone || echo kept)"
t rename-session -t "=gone" pk-2
t set-option -t "=pk-2:" @mux_park_probe on
t set-option -ut "=pk-2:" @mux_park_probe
ok "set-option -ut =name: 은 그 세션의 옵션을 지운다" "" "$(t show-options -qv -t "=pk-2:" @mux_park_probe)"
t kill-session -t "=pk-2"
rmdir "$PKDIR"

# -c 는 포맷으로 펼쳐진다. #{…} 는 바뀌고 #(…) 는 셸 명령으로 돈다(2026-11-03 실측, 여기서는 #{…} 만 쓴다).
# tmux/session.go 의 tmuxDirArg 가 # 를 ## 로 넘기는 이유이고, ## 는 글자 그대로의 # 로 돌아와야 한다.
HASHDIR=$(real_path "$(mktemp -d)")/'a#{session_name}b'
mkdir -p "$HASHDIR"
t new-session -d -s hash -x 80 -y 10 -c "${HASHDIR//#/##}"
ok "-c 의 ## 는 글자 그대로의 # 다" "$HASHDIR" "$(settled_cwd "=hash:")"
t kill-session -t "=hash"
t new-session -d -s hash -x 80 -y 10 -c "$HASHDIR"
ok "-c 의 # 는 포맷으로 펼쳐진다 (그래서 막는다)" "different" \
	"$([ "$(settled_cwd "=hash:")" = "$HASHDIR" ] && echo same || echo different)"
t kill-session -t "=hash"
rm -rf "$(dirname "$HASHDIR")"

# ── 18. 창 밖 칸과 마우스 움직임 ──────────────────────────────────────────────
# tmux/setuppanel.go 의 fillLines: 맞춤 창보다 큰 클라이언트에게 남는 칸은 fill-character 로 채워지고, 기본값은
# 점이다(3.8 은 ACS «~» = ·). 공백으로 두면 점이 사라진다 — 3.4 의 한 글자 옵션과 3.8 의 포맷 둘 다.
# tmux/viewport.go 머리 주석: 높이를 «마지막으로 입력한» 화면에 맞추는 규칙을 버린 이유. 모든 움직임을 요청한
# pane(Claude Code)이 있으면 버튼 없는 움직임 하나가 client_activity 를 갱신한다 — 마우스가 스치기만 해도
# 최근이 바뀐다. 2026-11-03 3.4·3.8 실측. 클라이언트가 받은 바이트는 script(1) 의 기록으로 센다.
echo
echo "창 밖 칸과 마우스 움직임 (tmux/setuppanel.go, tmux/viewport.go)"
if command -v script >/dev/null 2>&1 && command -v mkfifo >/dev/null 2>&1; then
	FD=$(real_path "$(mktemp -d)")
	mkfifo "$FD/in"
	sleep 60 >"$FD/in" &
	FHOLD=$!
	t set -g mouse on
	t new-session -d -s fill -x 100 -y 30 "printf '\033[?1003h\033[?1006h'; sleep 300"
	SHELL=/bin/sh pty_run "stty rows 30 cols 100; exec $TMUX_BIN -L $SOCKET -f /dev/null attach-session -t fill" \
		"$FD/out" <"$FD/in" >/dev/null 2>&1 &
	FPID=$!
	for _ in $(seq 1 30); do
		[ -n "$(t list-clients -t fill -F x 2>/dev/null)" ] && break
		sleep 0.1
	done
	sleep 0.5
	FTTY=$(t list-clients -t fill -F '#{client_tty}')
	# 창을 클라이언트보다 9줄 낮게 — 맞춤 창이 편집기 화면에 만드는 바로 그 모양이다.
	t resize-window -t fill -x 100 -y 20
	# fill_after: 다시 그리게 한 뒤 새로 받은 바이트 중 점(«~» 와 «·») 바이트 수.
	fill_after() {
		local mark
		mark=$(wc -c <"$FD/out")
		t refresh-client -t "$FTTY"
		sleep 0.6
		tail -c +$((mark + 1)) "$FD/out" | LC_ALL=C tr -cd '~\302\267' | wc -c | tr -d ' '
	}
	ok "기본 fill-character 는 창 밖 칸을 점으로 채운다" "yes" "$([ "$(fill_after)" -gt 0 ] && echo yes || echo no)"
	t set -gw fill-character " "
	ok "fill-character 가 공백이면 점이 없다" "0" "$(fill_after)"
	t set -gwu fill-character

	ACT0=$(t list-clients -t fill -F '#{client_activity}')
	sleep 1.1
	timeout 5 sh -c 'printf "\033[<35;10;5M" >"$1"' _ "$FD/in"
	sleep 0.6
	ok "버튼 없는 마우스 움직임도 client_activity 를 갱신한다" "moved" \
		"$([ "$(t list-clients -t fill -F '#{client_activity}')" != "$ACT0" ] && echo moved || echo same)"

	# 맞춤 표식(tmux/viewport.go fitSeqOption): fit 은 표식과 resize-window 를 한 명령 목록으로 보내고, 패널은
	# pane 을 지목한 display-message 한 번으로 창 폭·패널 폭·표식을 읽는다(PaneShape). 창 옵션이 pane 지목으로
	# 읽혀야 하고, 목록 뒤에는 새 크기와 새 표식이 함께 보여야 한다.
	FPANE=$(t display-message -p -t fill '#{pane_id}')
	t set-option -w -t fill @mux_fit_seq s1 \; resize-window -t fill -x 90 -y 20
	ok "표식과 resize 를 한 목록으로: pane 지목 읽기가 새 크기와 새 표식을 함께 본다" "90 s1" \
		"$(t display-message -p -t "$FPANE" '#{window_width} #{@mux_fit_seq}')"

	t kill-session -t fill
	kill "$FPID" "$FHOLD" 2>/dev/null || true
	wait "$FPID" "$FHOLD" 2>/dev/null || true
	rm -rf "$FD"
else
	echo "  SKIP  script(1) 이나 mkfifo 가 없어 클라이언트를 붙이지 못했습니다"
fi

# ── 19. mux serve 의 화면 지목 ──────────────────────────────────────────────
# docs/design/serve.md, serve/api.go 의 handleScreen. Claude 가 없는 세션의 화면은 그 세션의 활성 pane 을
# «=name:» 으로 캡처한다. 맨 이름은 그 세션이 없을 때 접두사로 «name-2» 를 잡는다 — 17절의 kill-session·
# set-option 과 같은 지목 규칙이 capture-pane 에서도 그런지 잰다.
echo
echo "mux serve 의 화면 지목 (docs/design/serve.md)"
t new-session -d -s scr -x 80 -y 10 'printf "in-scr\n"; sleep 300'
t new-session -d -s scr-2 -x 80 -y 10 'printf "in-scr-2\n"; sleep 300'
sleep 0.3
ok "capture-pane -e -t =name: 은 그 세션의 화면이다" "in-scr" \
	"$(t capture-pane -p -e -t "=scr:" | grep -o 'in-scr[-0-9]*' | head -1)"
t kill-session -t "=scr"
ok "그 이름이 없으면 capture-pane -t =name: 은 실패한다" "fail" \
	"$(t capture-pane -p -t "=scr:" >/dev/null 2>&1 && echo ok || echo fail)"
ok "맨 이름은 그때 접두사로 name-2 를 잡는다 (그래서 = 와 : 를 붙인다)" "in-scr-2" \
	"$(t capture-pane -p -t "scr" 2>/dev/null | grep -o 'in-scr[-0-9]*' | head -1)"
t kill-session -t "=scr-2"

# ── 20. 보관함 복원의 명령은 부른 쪽의 PATH 로 찾는다 ─────────────────────────────
# docs/design/serve.md «보관함 되살리기», tmux/park.go 의 launchUnpark. 복원은 `claude --resume <id>` 를
# new-session·new-window 의 여러 낱말 명령으로 넘긴다. 붙지 않은 명령 클라이언트가 만든 pane 은 서버가 아니라 그
# 클라이언트의 PATH 로 실행 파일을 찾는다 — 그래서 폰의 되살리기는 mux serve(systemd 서비스)의 PATH 에 claude 가
# 있으면 되고, 사용자 tmux 서버의 PATH(~/.local/bin 이 없다)에는 없어도 된다(2026-11-18, 3.8 실측).
echo
echo "보관함 복원의 명령은 부른 쪽의 PATH 로 찾는다 (docs/design/serve.md «보관함 되살리기»)"
PD=$(real_path "$(mktemp -d)")
printf '#!/bin/sh\necho "$1" > "%s/out-$1"\n' "$PD" >"$PD/muxpathprobe"
chmod +x "$PD/muxpathprobe"
t new-session -d -s pathbase "sleep 300"
env PATH="$PD:$PATH" "$TMUX_BIN" -L "$SOCKET" -f /dev/null new-session -d -s pathnew muxpathprobe session
env PATH="$PD:$PATH" "$TMUX_BIN" -L "$SOCKET" -f /dev/null new-window -d -t "=pathbase:" muxpathprobe window
sleep 0.5
ok "new-session 의 여러 낱말 명령은 클라이언트 PATH 에만 있는 실행 파일을 찾는다" "session" "$(cat "$PD/out-session" 2>/dev/null)"
ok "new-window 도 그렇다" "window" "$(cat "$PD/out-window" 2>/dev/null)"
t kill-session -t "=pathbase" 2>/dev/null
rm -rf "$PD"

# ── 21. 작업 세션의 모양 ────────────────────────────────────────────────────
# docs/design/task.md «실행 모양», tmux/task_start.go 의 taskSessionCommand. 작업 세션은 한 줄짜리 셸 명령
# `claude --resume <id>; exec "$SHELL"` 로 연다. resurrect 는 pane 프로세스의 **자식** 명령줄을 저장하므로(ps.sh)
# claude 는 pane 의 자식이어야 하고, 끝난 뒤에는 그 폴더의 셸이 남아야 한다. `A; exec B` 에서 셸이 A 를 fork 하는지는
# 셸의 일이라 기본 셸이 될 수 있는 것마다 잰다. 폴더와 PATH 는 부른 쪽의 것이다(20절의 낱말 명령과 달리 셸을 거친다).
echo
echo "작업 세션의 모양 (docs/design/task.md)"
TD=$(real_path "$(mktemp -d)")
mkdir "$TD/bin" "$TD/work"
printf '#!/bin/sh\nexec sleep 300\n' >"$TD/bin/muxtaskprobe"
chmod +x "$TD/bin/muxtaskprobe"
t new-session -d -s taskbase "sleep 300"
for SH in /bin/sh /bin/bash /bin/zsh /usr/bin/zsh; do
	[ -x "$SH" ] || continue
	t set -g default-shell "$SH"
	env PATH="$TD/bin:$PATH" SHELL="$SH" "$TMUX_BIN" -L "$SOCKET" -f /dev/null new-session -d -s t-probe -c "$TD/work" -x 120 -y 50 \
		'muxtaskprobe --resume id; exec "$SHELL"'
	PP=$(t display-message -p -t "=t-probe:" '#{pane_pid}')
	# 셸이 fork 하고 exec 할 때까지 최대 2초 기다린다(settled_cwd 와 같은 이유). 판정은 바꾸지 않는다.
	for _ in $(seq 20); do
		ARGS=$(ps -o args= -p "$(pgrep -P "$PP" | head -1)" 2>/dev/null | head -1)
		[ "$ARGS" = "sleep 300" ] && break
		sleep 0.1
	done
	ok "$SH: 명령이 pane 프로세스의 자식이다" "sleep 300" "$ARGS"
	ok "$SH: 폴더는 -c 로 준 곳이다" "$TD/work" "$(t display-message -p -t "=t-probe:" '#{session_path}')"
	CHILD=$(ps -o pid= --ppid "$PP" 2>/dev/null | head -1 | tr -d ' ')
	[ -n "$CHILD" ] && kill "$CHILD" 2>/dev/null
	for _ in $(seq 20); do
		ps -o args= --ppid "$PP" 2>/dev/null | grep -q '^sleep 300$' || break
		sleep 0.1
	done
	ok "$SH: 명령이 끝나도 같은 pane 에 셸이 남는다" "$PP 0" "$(t display-message -p -t "=t-probe:" '#{pane_pid} #{pane_dead}')"
	ok "$SH: 남은 셸의 폴더도 그대로다" "$TD/work" "$(settled_cwd "=t-probe:")"
	t kill-session -t "=t-probe"
done
t set -gu default-shell

# 작업 목록은 UTF-8 로캘이 아닌 곳에서도 정확해야 한다 — done 이 «세션 없음» 을 믿고 worktree 를 지운다
# (tmux/task.go taskSessions). -u 없이는 탭과 한글이 «_» 가 되고, q: 는 이름의 공백을 «\ » 로 바꾼다.
mkdir "$TD/한글"
t new-session -d -s "t-ko" -c "$TD/한글" "sleep 300"
t new-session -d -s "t-sp x" -c "$TD" "sleep 300"
# $TMUX 가 있으면 tmux 가 UTF-8 로 간주해 차이가 가려진다 — 빼고 잰다.
CLIST=$(env -u TMUX -u TMUX_PANE -u LC_ALL -u LC_CTYPE LANG=C "$TMUX_BIN" -u -L "$SOCKET" -f /dev/null list-sessions -F '#{q:session_name} #{session_path}')
ok "LANG=C 에서도 -u 면 이름과 한글 경로가 그대로다" "t-ko $TD/한글" "$(printf '%s\n' "$CLIST" | grep '^t-ko ')"
ok "q: 는 이름의 공백을 막아 첫 공백이 경계다" 't-sp\ x '"$TD" "$(printf '%s\n' "$CLIST" | grep '^t-sp')"
ok "그래서 -u 를 뺄 수 없다: LANG=C 의 탭은 «_» 가 된다" "t-ko_" \
	"$(env -u TMUX -u TMUX_PANE -u LC_ALL -u LC_CTYPE LANG=C "$TMUX_BIN" -L "$SOCKET" -f /dev/null list-sessions -F "#{session_name}$(printf '\t')#{session_path}" | grep -o '^t-ko.')"
t new-session -d -s t-nodir -c "$TD/사라진폴더" "sleep 300"
ok "폴더가 없어도 session_path 는 준 그대로다(되살아난 작업을 알아보는 길)" "$TD/사라진폴더" \
	"$(t -u display-message -p -t "=t-nodir:" '#{session_path}')"
ok "start_time 은 서버가 뜬 시각(초)이다" "yes" "$(N=$(t display-message -p '#{start_time}'); D=$(($(date +%s) - N)); [ "$D" -ge 0 ] && [ "$D" -lt 3600 ] && echo yes || echo "$N")"
# 저장(saveSessionsNow)은 run-shell 이 끝을 기다려 종료 코드를 돌려준다고 믿고, 인자의 # 를 ## 로 막는다.
RS0=$(now_ns)
t run-shell "sleep 1; exit 3" >/dev/null 2>&1
RSC=$?
ok "클라이언트 없이 부른 run-shell 은 끝을 기다려 종료 코드를 준다" "3 yes" "$RSC $([ $(($(now_ns) - RS0)) -ge 900000000 ] && echo yes || echo no)"
t run-shell "printf 'a##b' > '$TD/hash'"
ok "run-shell 의 ## 는 # 다" "a#b" "$(cat "$TD/hash")"
# 서버가 없다는 오류의 문구(noTmuxServer). 다른 오류를 «없음» 으로 읽으면 안 된다.
NOSRV="${TMUX_TMPDIR:-/tmp}/mux-assume-none-$$"
okc "소켓이 없을 때의 오류 문구" "(No such file or directory)" "$(LANG=ko_KR.UTF-8 "$TMUX_BIN" -S "$NOSRV" list-sessions 2>&1)"
# 죽은 서버가 남기는 것은 소켓 파일이다. 리눅스는 빈 일반 파일에도 같은 문구를 주지만(ECONNREFUSED), macOS 는
# 일반 파일이면 ENOTSOCK 이라 진짜 소켓을 묶었다 놓아 남긴다.
if [ "$(uname -s)" = Darwin ]; then
	perl -MIO::Socket::UNIX -e 'IO::Socket::UNIX->new(Type => SOCK_STREAM(), Local => $ARGV[0]) or die' "$NOSRV"
else
	: >"$NOSRV"
fi
okc "서버가 죽고 파일만 남았을 때의 오류 문구" "no server running on" "$("$TMUX_BIN" -S "$NOSRV" list-sessions 2>&1)"
rm -f "$NOSRV"

for S in t-ko "t-sp x" t-nodir taskbase; do t kill-session -t "=$S" 2>/dev/null; done
rm -rf "$TD"

# ── 22. AO 세션 화면에 붙는 세션의 모양 ─────────────────────────────────────────
# docs/design/claude-mode.md «AO 대화는 ao attach 로 본다», tmux/ao_attach.go 의 OpenAOAttach. 세션은 여러 낱말 명령
# `sh -c <글> sh <id>` 로 열고, 같은 명령 목록(«;»)에서 그 pane 에 표식(@mux_ao_attach, pane 옵션)을, 창에 패널 끄기
# 표식과 window-size latest 를 단다. 다시 Enter 를 누르면 list-panes -a 로 그 표식을 찾는다 — 표식은 그 pane 에만
# 있어야 한다(다른 세션, 같은 창에 나중에 연 pane 에는 없다). 패널 훅(auto)은 창의 pane 마다 표식을 읽는다
# (windowHoldsAOAttach — 표식 없는 pane 은 빈 줄). pane 이 하나뿐인 세션은 그 pane 이 끝나면 닫혀야 한다(2026-11-29,
# 3.8 실측). after-new-session 훅은 같은 목록의 다음 명령보다 **먼저** 돈다 — 만들 때의 훅은 표식을 못 보고 창 폭
# 80 만 본다(2026-11-29, 3.8 실측; 그래서 OpenAOAttach 는 -x 80 으로 연다).
echo
echo "AO 세션 화면에 붙는 세션의 모양 (docs/design/claude-mode.md)"
t new-session -d -s aobase "sleep 300"
HOOKOUT="${TMPDIR:-/tmp}/mux-assume-hook-$$"
: >"$HOOKOUT"
t set-hook -g after-new-session "run-shell \"'$TMUX_BIN' -L '$SOCKET' display-message -p -t '#{pane_id}' 'ao=[##{@mux_ao_attach}] off=[##{@mux_panel_off}] w=##{window_width}' >> '$HOOKOUT'\""
t new-session -d -s ao-x-1 -x 80 -y 24 sh -c 'read -r _' sh x-1 ';' \
	set-option -p -t "=ao-x-1:" @mux_ao_attach x-1 ';' set-option -w -t "=ao-x-1:" @mux_panel_off 1 ';' \
	set-option -w -t "=ao-x-1:" window-size latest
t set-hook -gu after-new-session
ok "after-new-session 훅은 같은 목록의 표식보다 먼저 돈다" "ao=[] off=[] w=80" "$(cat "$HOOKOUT")"
rm -f "$HOOKOUT"
LP=$(t -u list-panes -a -F '#{pane_dead} #{@mux_ao_attach} #{session_name}')
ok "명령 목록의 표식이 새 pane 에 붙는다" "0 x-1 ao-x-1" "$(printf '%s\n' "$LP" | grep ' ao-x-1$')"
ok "다른 세션의 pane 에는 표식이 없다(빈 칸)" "0  aobase" "$(printf '%s\n' "$LP" | grep ' aobase$')"
# 상태 스캔도 같은 목록으로 AO Claude 의 상태를 건다(tmux/ao_attach.go 의 addAOViewerStatuses, ai-state.md). 열쇠가
# 이름이 아니라 표식이라 사람이 이름을 바꾼 세션도 따라간다 — 이름을 바꿔도 pane 옵션은 그대로여야 한다.
t rename-session -t "=ao-x-1" "ao-x-1 renamed"
ok "이름을 바꾼 세션의 pane 도 표식을 지닌다" "0 x-1 ao-x-1 renamed" \
	"$(t -u list-panes -a -F '#{pane_dead} #{@mux_ao_attach} #{session_name}' | grep ' ao-x-1 renamed$')"
t rename-session -t "=ao-x-1 renamed" "ao-x-1"
ok "창에 패널 끄기 표식이 붙는다" "1" "$(t show-options -wqv -t "=ao-x-1:" @mux_panel_off)"
ok "창의 window-size 가 latest 다" "latest" "$(t show-options -wqv -t "=ao-x-1:" window-size)"
SP=$(t split-window -d -P -F '#{pane_id}' -t "=ao-x-1:" "sleep 300")
ok "같은 창에 나중에 연 pane 은 표식을 물려받지 않는다" "" "$(t display-message -p -t "$SP" '#{@mux_ao_attach}')"
AOW=$(t display-message -p -t "=ao-x-1:" '#{window_id}')
ok "창의 pane 마다 표식을 읽는다(없는 pane 은 빈 줄)" "x-1|" "$(t list-panes -t "$AOW" -F '#{@mux_ao_attach}' | paste -sd '|' -)"
t kill-pane -t "$SP"
t send-keys -t "=ao-x-1:" Enter
for _ in $(seq 20); do
	t has-session -t "=ao-x-1" 2>/dev/null || break
	sleep 0.1
done
ok "pane 하나뿐인 세션은 그 pane 이 끝나면 닫힌다" "no" "$(t has-session -t "=ao-x-1" 2>/dev/null && echo yes || echo no)"
t kill-session -t "=aobase" 2>/dev/null

# 창 옵션 window-size latest 는 전역 manual 을 이겨, 창을 붙은 클라이언트 크기로 키운다. 창 옵션이 없으면 80x24 에
# 머문다 — 그러면 ao attach 가 AO 의 PTY 를 80x24 로 붙잡는다. OpenAOAttach 가 창에 latest 를 다는 이유다
# (2026-11-29, 3.8 실측). 클라이언트는 14절처럼 script(1) 로 붙인다. 높이 39 는 상태 줄 한 줄을 뺀 값이다.
if command -v script >/dev/null 2>&1 && command -v mkfifo >/dev/null 2>&1; then
	WSD=$(real_path "$(mktemp -d)")
	mkfifo "$WSD/in1" "$WSD/in2"
	sleep 30 >"$WSD/in1" &
	WSH1=$!
	sleep 30 >"$WSD/in2" &
	WSH2=$!
	WSPREV=$(t show-options -gv window-size)
	t set -g window-size manual
	t new-session -d -s ws-latest -x 80 -y 24 "sleep 300" ';' set-option -w -t "=ws-latest:" window-size latest
	t new-session -d -s ws-plain -x 80 -y 24 "sleep 300"
	SHELL=/bin/sh pty_run "stty rows 40 cols 200; exec $TMUX_BIN -L $SOCKET -f /dev/null attach-session -t =ws-latest" \
		/dev/null <"$WSD/in1" >/dev/null 2>&1 &
	WSC1=$!
	SHELL=/bin/sh pty_run "stty rows 40 cols 200; exec $TMUX_BIN -L $SOCKET -f /dev/null attach-session -t =ws-plain" \
		/dev/null <"$WSD/in2" >/dev/null 2>&1 &
	WSC2=$!
	for _ in $(seq 1 30); do
		[ "$(t list-clients -F x 2>/dev/null | wc -l)" -ge 2 ] && break
		sleep 0.1
	done
	ok "클라이언트 둘이 script(1) 로 붙는다(창 크기 확인용)" "2" "$(t list-clients -F x 2>/dev/null | wc -l | tr -d " ")"
	WSGOT=""
	for _ in $(seq 20); do
		WSGOT=$(t display-message -p -t "=ws-latest:" '#{window_width}x#{window_height}')
		[ "$WSGOT" = "200x39" ] && break
		sleep 0.1
	done
	ok "전역 manual 에서도 창 옵션 latest 인 창은 클라이언트 크기를 따른다" "200x39" "$WSGOT"
	ok "창 옵션이 없으면 전역 manual 이라 80x24 에 머문다" "80x24" "$(t display-message -p -t "=ws-plain:" '#{window_width}x#{window_height}')"
	kill "$WSC1" "$WSC2" "$WSH1" "$WSH2" 2>/dev/null
	wait "$WSC1" "$WSC2" "$WSH1" "$WSH2" 2>/dev/null
	t kill-session -t "=ws-latest" 2>/dev/null
	t kill-session -t "=ws-plain" 2>/dev/null
	t set -g window-size "$WSPREV"
	rm -rf "$WSD"
fi

# ── 23. 대화를 쥔 tmux 서버를 부모 사슬로 가리기 ────────────────────────────────
# docs/design/claude-mode.md «다른 tmux 서버·herdr 안의 대화는 부모 사슬로 가린다», tmux/claude_holders.go. pane 의
# 프로세스는 서버의 자식이라 부모 사슬을 올라가면 comm 이 «tmux: server» 인 서버를 만나고(서버 comm 은 10절), 그
# pid 가 쓰는 서버의 #{pid} 인지로 «다른 서버» 를 가린다. 다른 서버의 이름은 그 pane 의 TMUX(«소켓,서버 pid,세션»)
# 에서 읽는다(2026-11-29, 3.8 실측).
echo
echo "대화를 쥔 tmux 서버 (docs/design/claude-mode.md)"
# macOS 는 Apple 서명 바이너리(sleep)의 환경을 가리므로 pane 의 프로세스를 직접 깐 tmux(끝나지 않는 wait-for)로 둔다.
if [ "$(uname -s)" = Darwin ]; then
	t new-session -d -s holder "exec '$TMUX_BIN' -S '$(t display-message -p '#{socket_path}')' wait-for mux-assume-never-$$"
else
	t new-session -d -s holder "sleep 300"
fi
HSRV=$(t display-message -p '#{pid}')
HPANE=$(t display-message -p -t "=holder:" '#{pane_pid}')
HPP=$(ps -o ppid= -p "$HPANE" 2>/dev/null | tr -d ' ')
ok "pane 프로세스의 부모가 서버다" "$HSRV" "$HPP"
HSOCK=$(t display-message -p '#{socket_path}')
# 방금 fork 한 자식은 exec 전까지 서버의 환경을 보인다(17절의 폴더와 같은 경쟁) — 2초까지 다시 읽고, 그래도 아니면
# 마지막 값으로 실패한다.
HENV=""
for _ in $(seq 20); do
	if [ "$(uname -s)" = Darwin ]; then
		HENV=$(ps eww -o command= -p "$HPANE" 2>/dev/null | tr ' ' '\n' | grep '^TMUX=')
	else
		HENV=$(tr '\0' '\n' <"/proc/$HPANE/environ" 2>/dev/null | grep '^TMUX=')
	fi
	case "$HENV" in "TMUX=$HSOCK,$HSRV,"*) break ;; esac
	sleep 0.1
done
okc "pane 의 TMUX 는 «소켓,서버 pid,…» 다" "TMUX=$HSOCK,$HSRV," "$HENV"
t kill-session -t "=holder" 2>/dev/null

echo
if [ "$FAILED" -eq 0 ]; then
	echo "$CHECKED 개 전부 통과 — $VERSION 에서 mux 의 가정이 유지됩니다."
	exit 0
fi
echo "$CHECKED 개 중 $FAILED 개 실패 — $VERSION 에서 동작이 바뀌었습니다."
echo "해당 항목이 걸린 코드를 확인하세요. 주석에 왜 그렇게 가정했는지 적혀 있습니다."
[ "$VERBOSE" = "-v" ] || echo "(-v 로 다시 돌리면 더 자세히 나옵니다)"
exit 1
