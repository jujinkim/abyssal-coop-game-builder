# 개인정보 처리 안내 · Privacy notice

[한국어](#ko) · [English](#en)

<a id="ko"></a>

## 참여 전에 읽어 주세요

심연빌더는 방 운영자가 직접 설치하는 프로그램입니다. 각 설치의 운영자가 데이터 처리와 공개를 관리합니다. **어떤 채널이 연결됐는지, 어느 AI 제공자에게 전달하는지, 운영자에게 어떻게 문의하는지** 방 공지에서 확인하세요. 안내가 없거나 동의하지 않으면 참여 버튼을 누르지 마세요. 운영자는 이 문서와 함께 실제 서비스의 연락처, 처리 업체, 지역, 보관 기간과 권리 행사 방법을 공개해야 합니다.

### 무엇에 동의하나요?

**참여**를 누르면 이후 이 방에서 쓰는 메시지를 가공해 게임 개발에 사용하는 데 동의합니다. 잡담도 소재가 될 수 있습니다. Discord에서는 같은 논리 방에 연결된 채널들이 동의를 공유합니다. Telegram은 AI 이용이 허용된 그룹에서 그룹마다 개별 동의를 받습니다. 운영자 확인과 개인의 참여 동의가 모두 있어야 처리합니다.

게임은 기본적으로 인터넷에 공개됩니다. 연결된 채널들은 투표, 개발 결과, 반영하거나 제외한 소재의 요약을 공유합니다. 참여하지 않아도 공개 게임을 플레이할 수 있습니다. 투표와 대시보드 로그인은 대화 제공 동의를 대신하지 않습니다.

### 처리하는 정보

**외부 봇을 쓰는 방**에서는 해당 봇이 플랫폼에서 메시지와 발신자를 먼저 확인합니다. 안내를 읽고 **참여** 또는 `!agree`로 채널마다 따로 동의하세요. `!leave`로 해당 채널의 동의를 철회할 수 있습니다. 심연빌더는 외부 봇이 전달한 작성자와 동의 정보를 신뢰하며 플랫폼 계정을 직접 확인하지 않습니다. 봇 자체의 보관·삭제 정책은 운영자에게 확인하세요.

외부 작성자 ID는 채널별로 구분한 키 기반 해시로 처리합니다. 서버 DB에는 채널 전용 키의 해시만 저장합니다. 발급한 연결 파일에는 키 원문이 들어 있으므로 운영자는 파일 접근을 제한해야 합니다. 이벤트 ID의 중복 확인용 해시는 48시간 뒤 정리합니다. 채널별 미확인 발송 공지는 암호화해 최대 24시간, 최근 200개까지 보관합니다. 전송 확인 또는 연결 해제 시 지웁니다. 외부 봇의 별칭과 키는 원격 대시보드로 보내지 않습니다. Discord·Telegram과 함께 연결된 방에서는 같은 방의 집계와 게임 상태가 공유됩니다.

- **수신과 권한**. 플랫폼이 봇으로 보내는 이벤트에는 계정, 표시 이름, 본문 등이 포함될 수 있습니다. 서버는 채널 연결, 역할, 동의, 중복과 개인별 한도를 확인합니다. 동의 전의 일반 대화와 봇 메시지는 개발 대기열에 넣지 않습니다. 관리 명령과 투표는 별도로 처리합니다. 관리자가 정한 방 이름, 게임 이름과 규칙은 공개될 수 있습니다.
- **대화**. 플랫폼 프로필과 메시지 링크를 AI 입력에 붙이지 않습니다. 본문에서 알려진 닉네임, 멘션, URL, 이메일, 전화번호와 키 형식 등을 필터링합니다. 자연어 속 개인정보나 간접 단서를 모두 알아낼 수 없습니다. 본인이나 다른 사람의 신상, 회사 기밀, 비밀번호와 토큰을 보내지 마세요.
- **이미지**. 기본은 꺼짐입니다. 허용한 게임에서만 지원하는 사진이나 스티커를 일시적으로 읽어 화면 비율, 대표 색상과 밝기를 추출합니다. 원본 픽셀, 파일 이름과 메타데이터를 모델이나 게임에 보내지 않습니다. 얼굴 인식, 글자 인식, 인물 식별을 하지 않습니다.
- **모델과 결과**. 필터링된 대화, 이미지 특성, 규칙과 기존 게임 소스를 설정한 에이전트가 처리합니다. 선택한 OpenAI, Anthropic 또는 외부 에이전트의 서비스 조건이 적용됩니다. 이 프로그램은 모델 학습용 데이터셋을 만들지 않습니다. AI가 입력 내용을 간접적으로 재현할 수 있습니다.
- **로그인**. Discord OAuth2 또는 Telegram Login으로 계정과 방 멤버 여부를 확인합니다. 로그인 흐름 쿠키는 5분, 암호화된 로그인 세션은 최대 4시간입니다. 대시보드 조회 때마다 연결 채널의 접근 권한을 확인합니다. 멤버 페이지로 계정 목록, 원문, 권한 판별용 해시를 보내지 않습니다.
- **게임**. 게임 호스팅 서비스는 요청에 필요한 IP 주소와 브라우저 정보 등을 처리할 수 있습니다. 실시간 게임은 연결마다 임의의 플레이어 키와 방별 게임 상태를 사용합니다. 채팅 계정과 게임 플레이어를 연결하지 않습니다.

### 저장 위치와 삭제

**방만 초기화**한 경우 참여 후 수신한 텍스트를 첫 게임을 시작하거나 참여를 철회할 때까지 서버에 암호화해 보관합니다. 20분마다 1인 최근 10개, 메시지당 500자까지 남기고 이미지는 제외합니다. 방장이나 관리자가 시작 범위를 선택하면 해당 대화만 개발 대기열로 옮기고 나머지는 삭제합니다. 원격 설정 시 Cloudflare D1에 수집 시작 시각과 시간별 개수를 동기화합니다. 멤버 화면에는 총개수만, 방장과 관리자 화면에는 범위별 개수도 표시합니다.

| 위치 | 보관 범위 |
| --- | --- |
| 운영자의 PC | 설정, 연결 정보와 미처리 소재는 로컬 키로 암호화합니다. 동의·권한에는 키가 있는 해시, 개인별 제한에는 게임·수집 주기별 값을 씁니다. 동의와 역할은 철회·해제 시까지 유지합니다. |
| 대기열 | 처리 완료 또는 최종 실패 때 해당 입력을 삭제합니다. 종료·일시 중지·Docker 장애 중에는 재개 또는 참여 철회 때까지 남을 수 있습니다. 중복 방지 해시는 48시간 만료 후 다음 정리 때 삭제합니다. 투표별 해시와 개별 표는 투표 종료 시 지웁니다. |
| Docker 알림 | 대시보드와 채팅에 정해진 진단과 조치 방법을 표시합니다. 서버 PC에 알림을 받은 채널의 키 기반 해시와 장애 상태를 암호화해 저장하고 복구 알림 전송 또는 채널 해제 후 다음 검사 때 정리합니다. |
| 로컬 이력 | 익명화한 변경과 사유, 작업 상태, 게임 소스 및 게임 상태는 운영자가 지울 때까지 남습니다. 개인 서버의 멀티플레이 방 상태는 `main`을 제외하고 30일 동안 접속이 없으면 삭제합니다. 순환 로그에 작업 번호와 오류 코드 등을 기록합니다. 로그 백업은 최대 3개, 7일입니다. |
| Cloudflare | 구성한 경우 D1에 최근 상태, 채널 경로, 관리자·방장 판별용 해시와 알림 이력을 저장합니다. 관리 요청은 반영 확인 또는 5분 만료 후 동기화 시 정리합니다. Discord·Telegram 봇과 로그인 자격 증명은 Worker Secrets에 전달됩니다. 공개 게임 파일과 멀티플레이 상태는 배포 환경에서 관리합니다. |
| 외부 서비스 | 채팅 원본, AI API 처리 기록, 선택한 비공개 GitHub 백업과 제공자 백업은 각 서비스와 운영자의 정책에 따라 별도로 남을 수 있습니다. |

**철회**를 누르거나 Discord에서 `!leave`, Telegram에서 `/leave`를 보내면 해당 범위의 동의를 취소하고 미처리 소재를 삭제합니다. 처리 중인 작업은 남은 입력으로 다시 시작할 수 있습니다. 이미 배포를 시작한 버전은 그대로 공개될 수 있습니다. 이미 외부에 보낸 요청을 회수하거나 배포한 게임, 공지, 백업을 자동으로 되돌리지는 않습니다. 이미 공개된 내용이나 계정이 없는 상태에서의 삭제 요청은 해당 방 운영자에게 문의하세요. 문제가 생기면 채널과 대략적인 시간만 먼저 알려 주세요. 비밀값을 이슈나 공개 채팅에 올리지 마세요.

운영자는 [Discord 개발자 정책](https://support-dev.discord.com/hc/en-us/articles/8563934450327-Discord-Developer-Policy), [Telegram 콘텐츠 이용 조건](https://telegram.org/tos/content-licensing)과 [봇 개발자 약관](https://telegram.org/tos/bot-developers)을 확인하고 허용된 범위에서만 서비스를 사용하세요. 참여 버튼이 플랫폼의 추가 허가 요건을 충족한다고 단정할 수 없습니다.

<a id="en"></a>

## Before you join

**External bots** handle the platform's messages and sender identity first. Read the invitation, then use **Join** or `!agree` to opt in separately for each external chat. Use `!leave` to withdraw. ACOGB trusts the external bot to identify senders and report consent. Check the bot's own retention and deletion policy with its operator.

The host uses keyed, per-chat sender digests. The host database stores a digest of each external bot key. The issued file contains the key itself and must be kept private. Event deduplication digests expire after 48 hours. Up to 200 unacknowledged outbound notices per chat are stored encrypted for up to 24 hours and deleted on acknowledgment or unlinking. External aliases and keys stay off the remote dashboard. Rooms shared with Discord or Telegram can share aggregate counts and game status with their authorized members.

ACOGB is self-hosted. The operator of your installation decides which chats, AI providers and hosts it uses. Check the room notice for those details and a contact for privacy requests. Operators should publish their specific providers, locations, retention terms and contact details alongside this notice. Leave participation off if anything is unclear.

**Join** authorizes use of future messages, including casual conversation, as input for a public web game. Linked Discord channels in the same logical room share consent. Telegram requires separate consent in each group, plus operator confirmation that this use is permitted. Linked chats share votes, change summaries and reasons for discarded ideas. Playing a public game, voting and signing in do not opt you into conversation collection.

**Room-only setup** saves encrypted text on the operator's host until the first game starts or you withdraw. Up to 10 recent messages per person per 20 minutes are kept, 500 characters each, without images. The owner or administrator selects a time range for the first game. Selected messages move to the development queue and the rest are deleted. A configured dashboard syncs the collection start time and hourly counts to Cloudflare D1. Members see the total. Owners and administrators can preview counts by range.

- The bot receives platform events and checks routing, membership, roles, consent, duplicate events and per-person limits. It excludes bot messages, commands, votes and ordinary messages from people who have not opted in from the creative queue.
- It filters known names, mentions, links, contact details and common credential patterns. Free text can still identify people. Keep sensitive information out of chat, room names and rules. Optional image input extracts aspect, colors and brightness locally. Original pixels, metadata and file names stay out of the model prompt and game.
- The configured OpenAI, Anthropic or custom agent may process filtered material, rules and existing source. ACOGB does not build a training dataset. A generated game may inadvertently reproduce details. Game hosts can see network requests. Multiplayer sessions use random player keys and stored game state.
- The operator’s machine encrypts settings and pending material with a local key. Keyed account digests support consent and roles until withdrawn or removed. Collection identifiers rotate by project and interval. Pending material is deleted at completion or final failure. It can remain while paused, offline or waiting for Docker until work resumes or you withdraw. Deduplication hashes expire after 48 hours and are removed on cleanup. Individual votes disappear when the poll closes.
- The dashboard and linked chats show predefined Docker diagnostics and suggested fixes. The host encrypts keyed digests of notified channels and the reported fault. Entries are cleared when the recovery notice is delivered or a check finds the channel unlinked.
- Local game revisions, anonymous decision history and game state remain until removed. On a private server, multiplayer rooms other than `main` are deleted after 30 days without a visit. Rotating log backups are limited to three files and seven days. Optional Cloudflare D1 stores the latest state, chat routing, access digests, alert state and pending owner actions. Actions expire after five minutes and are cleaned on sync. Worker Secrets hold Discord and Telegram bot and login credentials. Encrypted login sessions last up to four hours. Each dashboard request rechecks membership. Different retention terms can apply to the chat platform, inference provider, host and private GitHub backup.
- **Withdraw**, `!leave` or `/leave` revokes consent and removes pending material in scope. Work can restart with remaining input. A version that has already started deploying may still be published. Already transmitted requests, published games, notices and backups cannot be retracted automatically. Contact the room operator to request removal or report an issue. Never post private information in public issue trackers.

Operators must check [Discord policy](https://support-dev.discord.com/hc/en-us/articles/8563934450327-Discord-Developer-Policy), [Telegram content terms](https://telegram.org/tos/content-licensing) and [bot terms](https://telegram.org/tos/bot-developers) separately. A button click does not confer additional platform permissions.
