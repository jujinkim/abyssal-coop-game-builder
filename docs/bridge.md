# 외부 봇 HTTP API v1 · External bot API

[설치](install.md) · [운영](operations.md) · [English](#english) · [Node.js 예제](../examples/bridge.mjs)

Slack, 카카오톡 등에서 이미 운영하는 봇을 심연빌더에 연결할 수 있습니다. 봇이 플랫폼 로그인과 실제 채팅 송수신을 맡습니다. 심연빌더는 봇이 넘긴 이벤트에서 참여 동의를 확인하고 게임 소재를 모읍니다. 반대 방향으로는 참여 안내, 투표, 장애 알림, 게임 변경과 플레이 링크를 보냅니다. v1은 텍스트와 버튼을 지원합니다.

## 첫 방 만들기

현재 소스에서 [빌드](../README.md#소스에서-빌드)한 실행 파일 기준입니다. 아래 명령은 저장소 루트에서 실행합니다. 운영체제에서 본인만 읽을 수 있는 폴더에 연결 파일을 보관하세요.

```sh
./bin/acogb bridge init "심해 탐험대" kakao-lounge "$HOME/acogb-bridge-lounge.json"
./bin/acogb bridge list
```

- 첫 명령은 빈 설치에서 방만 열고 수집을 시작합니다. 마지막 인수로 `"우주농장"`처럼 게임 이름을 덧붙이면 첫 프로젝트도 만듭니다. 기존 방이 있으면 아래 `link`를 사용하세요.
- Discord·Telegram 등록이나 Cloudflare 대시보드 없이 시작할 수 있습니다. `./bin/acogb open`으로 로컬 관리 화면을 열어 AI와 호스팅을 설정하세요. 방만 만들었다면 **지금까지**, **최근 N시간**, **최근 N일** 등을 골라 첫 게임을 시작합니다. 실제 개발에는 Docker 실행 환경이 필요합니다.
- `list`의 `enabled`는 서버 활성화, `listening`은 전용 API 포트가 열린 상태입니다. `rooms[].id`는 방 ID입니다. `channels`의 별칭별 `configured`는 키 발급 여부, `connected`는 최근 공지 조회 여부를 뜻합니다.
- 데이터 폴더를 따로 쓰면 모든 명령에서 `bridge` 앞에 `--data 경로`를 붙입니다.

### 로컬 화면에서 시작하기

1. **서버 설정 → 3. 봇 연결 → 외부 봇 API**에서 포트를 확인합니다. 기본값은 `41771`입니다.
2. **6. 방과 첫 게임**에서 방 이름을 입력하고 **플랫폼 → 외부 봇 API**를 선택합니다. 별칭을 입력한 뒤 **외부 채널 추가**를 누릅니다. **방만 초기화** 또는 **지금 게임 만들기**를 선택해 저장합니다.
3. **7. 연결 확인과 시작 → 연결 파일 발급**을 누르고 **서버 시작**을 선택합니다. 기존 방은 **방 설정**에서 채널을 추가하고 저장한 뒤 **방 설정**을 다시 열어 발급합니다.
4. 연결 파일을 외부 봇에 넣고 공지 조회를 시작합니다. **방 설정 → 연결 확인**에서 **공지 수신 연결됨**을 확인합니다. **참여 안내 보내기**는 같은 방의 연결 채널 전체에 공지를 보냅니다.

<img src="bridge-room.png" width="360" alt="외부 채널 별칭을 추가하고 방만 초기화를 선택한 로컬 설정 화면">

### 기존 방에 추가하거나 키 교체하기

```sh
./bin/acogb bridge list
./bin/acogb bridge link ROOM_ID slack-dev "$HOME/acogb-bridge-dev.json"
```

`ROOM_ID`를 목록의 실제 값으로 바꾸세요. 실제 채팅방마다 다른 별칭과 키를 씁니다. 별칭은 전체 설치에서 고유한 영문 소문자·숫자·하이픈 1~40자로, 하이픈으로 시작할 수 없습니다. 계정명이나 실제 방 ID를 별칭으로 쓰지 마세요.

| 명령 | 효과 |
| --- | --- |
| `bridge rotate ROOM_ID slack-dev NEW_FILE.json` | 이전 키를 즉시 폐기합니다. 기존 참여 동의와 미전송 공지는 유지됩니다. |
| `bridge unlink ROOM_ID slack-dev` | 키, 해당 채널의 참여 동의, 미처리 대화와 미전송 공지를 삭제합니다. 이미 공개된 변경은 남습니다. |

연결 파일은 `url`과 `token`만 담긴 JSON입니다. 서버에서 기존 키를 다시 읽을 수 없습니다. CLI는 새 파일만 만들며 Unix 권한은 `0600`입니다. 브라우저로 받았다면 다운로드 폴더에서 보호된 위치로 옮기세요. 유출·분실 시 즉시 교체하세요. 공용 저장소, 봇 로그, 게임 소스, 명령 인자, 대화에 키를 넣지 마세요.

## 통신 규격

봇이 심연빌더에 요청합니다. 심연빌더가 봇의 웹훅을 호출하지 않으므로 외부에서 접속할 포트나 공개 도메인이 필요 없습니다. 기본 주소는 `http://127.0.0.1:41771/v1`입니다. 서버가 활성화되고 키가 하나 이상 발급되면 로컬 전용 포트가 열립니다. 다른 기기의 봇은 봇 쪽에서 서버 PC로 인증된 SSH 로컬 포워딩을 구성해 같은 포트로 연결할 수 있습니다. 관리자 화면 주소나 `control.json`은 봇에 넘기지 마세요.

두 요청 모두 `POST`이며 아래 헤더를 보냅니다. `<token>` 자리에 파일에서 읽은 값을 넣습니다. 요청 본문은 UTF-8 JSON 객체 한 개, 최대 32 KiB입니다. 브라우저의 `Origin`, 쿼리 문자열, 미정의 필드는 거부합니다.

```http
Authorization: Bearer <token>
Content-Type: application/json
```

### POST /v1/events

채팅 이벤트 한 건씩 원래 순서대로 전달합니다. 아래 시각은 예시이며 실제 호출 시 원래 이벤트의 Unix 밀리초를 사용합니다. 채널은 키로 결정됩니다.

```json
{"id":"evt-892","author":"u-17","at":1790000000000,"text":"잠수함에 정원을 만들자"}
```

| 필드 | 형식과 의미 |
| --- | --- |
| `id` | 채널 안에서 고유한 이벤트 ID입니다. 재시도에는 같은 값을 쓰고 버튼을 새로 누를 때마다 새 ID를 씁니다. |
| `author` | 한 채널 안에서 계정을 일관되게 구별하는 불투명 ID입니다. 표시 이름을 쓰지 마세요. `id`와 `author`는 각각 `[A-Za-z0-9_.:@+-]` 1~128자입니다. |
| `at` | 원래 시각의 정수 밀리초입니다. 일반 대화는 48시간, 명령과 버튼은 5분까지 허용합니다. 서버보다 1분 초과 미래인 입력은 거절합니다. |
| `text` | 공백만으로 구성되지 않은 대화 또는 명령, UTF-8 최대 16,000바이트입니다. |
| `action` | 버튼이 보낸 `join`, `leave` 또는 `vote:<poll-id>:<index>`입니다. `index`는 0부터 시작합니다. `text`와 `action` 중 하나만 보냅니다. |
| `bot` | 선택 사항입니다. `true`는 처리하지 않습니다. 발송한 공지를 다시 전달하지 마세요. |
| `names` | 선택 사항입니다. 본문에서 제거할 표시 이름 문자열 목록으로 최대 16개, 각각 최대 256바이트입니다. |

- `!join`은 안내만 요청합니다. 안내를 읽은 본인이 `!agree` 또는 참여 버튼을 선택해야 그 뒤 보낸 새 대화가 수집됩니다. `!leave` 또는 철회 버튼은 그 채널의 미처리 소재를 지웁니다.
- `!status`는 현황과 장애 해결법, `!help`는 사용 가능한 명령을 안내합니다. `!vote 투표ID 2`는 두 번째 보기입니다. 텍스트 명령은 `/`로도 시작할 수 있습니다. 같은 채널의 같은 작성자는 마지막 표만 반영됩니다.
- 일반 응답은 `{"ok":true,"duplicate":false}`입니다. `ok`는 요청 처리 결과이며 동의 여부나 수집 성공을 공개하지 않습니다. 봇 에코는 `{"ok":true}`로 무시합니다. 처리한 ID의 중복 방지 기간은 48시간입니다.
- 참여·철회·투표에는 `reply`가 올 수 있습니다. 가능하면 해당 사용자에게만 보여 주세요. 공용 답변은 아래 `poll`로 받습니다.

### POST /v1/poll

처음에는 `{}`를 보냅니다. 이후 약 3초마다 조회하며 **전송에 성공한** 공지 ID만 다음 요청의 `ack` 배열에 넣으세요.

```json
{"ack":["d526a8163abf45f321"]}
```

```json
{"ok":true,"notices":[{"id":"34a8bc65109f0ba312","text":"1. 바다\n2. 하늘\n!vote 54ebac9ad132ef508c 보기번호","actions":[{"label":"1","action":"vote:54ebac9ad132ef508c:0"},{"label":"2","action":"vote:54ebac9ad132ef508c:1"}],"until":1790000180000}]}
```

- 응답은 오래된 공지부터 최대 20개이며 없으면 빈 배열입니다. `ack`도 한 번에 최대 20개입니다. 확인하지 않은 공지는 다시 옵니다. 방마다 수신 루프 하나를 두고 공지 `id`로 중복 발송을 방지하세요.
- `text`를 일반 텍스트로 전달하고 멘션이나 명령을 실행하지 마세요. 버튼이 가능하면 `actions`의 `label`을 표시하고 클릭한 사람의 새 이벤트에 `action`을 그대로 넣습니다. 버튼이 없으면 본문의 명령을 사용합니다.
- `until`은 투표 마감 시각의 Unix 밀리초입니다. 마감된 투표는 보내지 마세요. 최근 약 90초간 공지를 조회하지 않은 채널은 투표 발송이 실패한 것으로 처리됩니다.
- 채널별 미확인 공지는 암호화해 최근 200개, 최대 24시간 보관합니다. 투표는 더 일찍 종료될 수 있습니다. 데몬이 중지된 동안에는 외부 봇 API도 중지됩니다.

| 결과 | 대응 |
| --- | --- |
| `400` | 본문 크기, 필드, 시각, 보기 번호와 투표 마감을 확인합니다. |
| `401` | 전용 키와 교체 여부를 확인합니다. |
| `403` | 권한, Host, Origin과 쿼리 문자열을 확인합니다. |
| `404` / `405` / `415` | 경로, POST, JSON 헤더를 확인합니다. |
| `503` 또는 연결 실패 | 서버 상태와 포트를 확인하고 잠시 후 원래 ID·시각으로 재시도합니다. |

## 연결 예제

[examples/bridge.mjs](../examples/bridge.mjs)는 별도 패키지 없이 Node.js 22 이상에서 실행합니다. 아래 함수는 외부 봇의 메시지 수신부와 발송부에 연결하는 예입니다. `chat`은 실제 봇이 제공하는 객체로 바꾸세요. 승인한 한 채팅방에만 연결하고 발신자가 메시지 본문으로 ID나 권한을 지정하지 못하게 하세요.

```js
import { openBridge } from './examples/bridge.mjs';

const bot = await openBridge(process.env.ACOGB_BRIDGE_FILE);

async function onMessage(message) {
  if (message.room !== approvedChat || message.bot || !message.text) return;
  const result = await bot.event({
    id: message.eventId,
    author: message.senderId,
    at: message.timestampMs,
    text: message.text
  });
  if (result.reply) await chat.replyPrivately(message.senderId, result.reply);
}

chat.onMessage(onMessage);
await bot.relay(({ id, text }) => chat.sendPlainText(approvedChat, text, { idempotencyKey: id }));
```

`ACOGB_BRIDGE_FILE`에는 연결 파일의 경로를 넣습니다. `approvedChat`은 봇에서 직접 지정한 대상 채팅방입니다. 발송 함수는 실제 전송이 끝난 뒤 성공해야 합니다. 실패하면 `relay`가 종료되므로 원인을 해결하고 다시 시작하세요. 재시작 후 중복 방지에는 플랫폼의 멱등 키 또는 봇에서 보관한 발송 완료 ID가 필요합니다.

### 신뢰 범위

외부 봇은 자기 채널의 작성자와 참여 의사를 전달합니다. 키를 가진 프로그램은 그 채널에서 작성자나 동의를 허위로 전달할 수 있으므로 신뢰할 수 있는 봇에만 발급하세요. 사용 권한과 참여자의 동의를 확인하고 [개인정보 처리 안내](privacy.md)를 공유하세요. 외부 봇은 방장·관리자 권한이나 원격 대시보드 로그인을 얻지 않습니다. 같은 논리 방에 연결한 다른 채팅과 투표·개발 결과가 공유됩니다.

<a id="english"></a>

## English quick start

Run `acogb bridge init "My room" lounge NEW_FILE.json` on a fresh host. Append a game name to create the first game immediately. Otherwise collect opted-in text until the operator chooses a time range in the local dashboard. Use `acogb bridge list` and `acogb bridge link ROOM_ID ALIAS NEW_FILE.json` for an existing room. Alternatively, choose **Chat bots → Bot API**, add a unique chat alias in step 6 and select **Get connection file** in step 7. Start the host. Set up the AI provider, Docker and hosting before development.

Use the [Node.js client](../examples/bridge.mjs) or any backend HTTP client. Each file contains a loopback `url` ending in `/v1` and a private `token`. POST a JSON object of at most 32 KiB to `url + '/events'` or `url + '/poll'` with the headers above. No origin, query, room ID or administrator credentials are required. A separate, trusted bot handles platform access, authenticates the sender and relays events only for its assigned chat.

- Events require `id` and `author` (1–128 characters matching `[A-Za-z0-9_.:@+-]`), original `at` in Unix milliseconds and exactly one of `text` (up to 16,000 bytes) or `action`. Keep the same ID and timestamp on retry. Send commands and actions within five minutes, other messages within 48 hours. Do not echo bot output. `names` optionally lists up to 16 names for redaction.
- `!join` requests the disclosure. Only `!agree` or a confirmed `join` action opts a person in. `!leave` withdraws and deletes pending contributions. `!status` and `!help` return notices. Use `!vote POLL_ID 1` for the first option, or pass the button action unchanged. Relay an optional `reply` privately. `ok` does not indicate collection.
- Poll with `{}` every three seconds. Send each notice as plain text, deduplicate by notice ID and acknowledge only successful deliveries with `{"ack":["id"]}` on the next poll. Both batches are limited to 20. Skip expired polls using `until` in Unix milliseconds. Pending notices are encrypted and capped at 200 per channel for up to 24 hours.
- Protect the file. Its holder can act as any participant in that chat, including sending consent events. Keep one key per chat. `bridge rotate ROOM_ID ALIAS NEW_FILE.json` revokes the old key immediately. `bridge unlink ROOM_ID ALIAS` also clears consent, pending contributions and queued notices. External bots cannot sign in to the remote dashboard or issue management commands. Only rooms linked to a native provider can appear in the remote dashboard.
