# serve/ — 고치기 전에 읽을 설계 문서

`mux serve` — 폰 브라우저 화면. 루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들» 과 이 파일 끝의 `mux serve` 줄이 먼저다.
이 패키지는 tmux 를 직접 부르지 않는다 — `backend` 인터페이스 뒤에서 tmux 함수를 그대로 부르고, 테스트는
가짜 backend 를 넣는다. 진짜 배선은 e2e(`e2e/serve_e2e_test.go`)가 본다.

| 파일 | 문서 (`docs/design/`) |
|---|---|
| `server.go` (설정·루프백 검사·서버 수명), `auth.go` (신원 헤더·Host·Origin·CSP) | serve.md «보안» |
| `api.go` (목록·보내기·대화·화면, 결과 갈래), `backend.go` | serve.md, agent-api.md (`PromptAgent`·종료 코드) |
| `dialog.go` (대화상자 읽기·답하기·여러 개 고르기·Esc) | serve.md «대화상자에 답하기» |
| `passkey.go` (패스키 파일·등록 코드), `session.go` (로그인 쿠키·의식), `login.go` (등록·로그인 핸들러·공개 경로), `static/login.*`·`manifest.webmanifest`·`icon-*.png`, `../cmd/mux/serve.go` 의 `enroll` | serve.md «패스키 로그인 — Muxtap», «보안» 8 |
| `unpark.go` (보관함 보기·되살리기 — `tmux.RestoreParked` 를 그대로 부른다, 보관·지우기는 없다) | serve.md «보관함 되살리기», park.md «복원» |
| `static/` (카드, 입력줄, 받아쓰기, 세션 페이지, 화면 탭의 ANSI→HTML) | serve.md |
| `transcribe.go` (녹음 받기·받아쓰기 명령·프로세스 묶음 죽이기), `dictation.go` (용어 파일·프롬프트·바꿔 쓰기), `dictlog.go` (받아쓰기 기록 — 받아쓴 글은 여기에만, journald 에는 없다), `static/record.js` (MediaRecorder), `../scripts/whisper/` | serve.md «받아쓰기 — 서버 Whisper» |

받아쓰기에서 되돌리기 쉬운데 되돌리면 안 되는 것 — 근거(측정)는 serve.md 에 있다: `transcribe.py` 의 묶음 처리
(`BatchedInferencePipeline` — 순차 `model.transcribe` 는 30초 창 뒤에 프롬프트를 버린다, 타임스탬프는 끈 채로),
`vad_filter=True`(끄면 무음에서 말을 지어낸다), `condition_on_previous_text=False`, `hotwords` 안 씀(뒤가 잘린다), 프롬프트는
머리말 없는 목록(`dictationPrompt` — 머리말은 짧은 말에 새고, 문장은 용어를 망친다)이고 `--prompt=` 한 덩어리로 넘긴다
(`-` 로 시작해도). 명령은 프로세스 묶음째 죽인다. 녹음 본문의 Content-Type 은 `audio/webm`·`audio/mp4` 뿐이다
(`acceptsBody` — 단순 요청 형식 금지).

화면 문구는 `static/app.js` 의 `RESULTS` 가 정한다 — 서버는 갈래(`result`)와 이유(`detail`)만 낸다. 글은 늘
`textContent` 로 넣고, `innerHTML` 은 고정된 아이콘 문자열에만 쓴다(CSP 와 함께 XSS 를 막는 두 겹).

## 되돌리기 쉬운 것들

루트 `CLAUDE.md` 의 «되돌리기 쉬운 것들» 에서 옮겼다(2026-12-05, 본문은 그대로). 패키지를 넘나드는 줄은 루트에
한 줄 요약이 있고 전문은 여기 있다. 전부 근거가 문서에 있다. 손대기 전에 괄호 안 문서를 읽는다.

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
