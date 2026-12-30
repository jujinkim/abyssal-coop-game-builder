# 설치 안내

[처음으로](../README.md) · [English](en.md) · [운영 가이드](operations.md)

## 실행 파일 받기

[GitHub Releases](https://github.com/jujinkim/abyssal-coop-game-builder/releases)에서 태그를 확인하고 **Assets**를 펼치세요. 알파 버전은 *Pre-release*로 표시됩니다. 아래 파일과 `SHA256SUMS`를 받습니다.

| 컴퓨터 | 파일 이름 끝부분 |
| --- | --- |
| Windows Intel·AMD | `windows-amd64.zip` |
| Windows ARM | `windows-arm64.zip` |
| Mac Apple Silicon | `darwin-arm64.tar.gz` |
| Mac Intel | `darwin-amd64.tar.gz` |
| Linux Intel·AMD | `linux-amd64.tar.gz` |
| Linux ARM64 | `linux-arm64.tar.gz` |

같은 폴더에서 다음 명령으로 받은 파일의 SHA-256을 계산하세요. 해당 파일 이름 옆에 적힌 `SHA256SUMS`의 값과 일치할 때만 실행하세요. 이 알파는 배포용 코드 서명과 macOS 공증을 거치지 않았습니다. 운영체제의 신뢰 경고가 나오면 배포 출처를 다시 확인하세요.

| 환경 | 명령 |
| --- | --- |
| Windows PowerShell | `Get-FileHash .\acogb-*.zip -Algorithm SHA256` |
| macOS 터미널 | `shasum -a 256 acogb-*.tar.gz` |
| Linux 터미널 | `sha256sum --check --ignore-missing SHA256SUMS` |

빈 폴더에 압축을 풀고 Windows에서는 `acogb.exe`를 실행하세요. Mac과 Linux에서는 압축을 푼 폴더에서 `./acogb`를 실행하세요. 자동 시작을 사용할 경우 실행 파일을 계속 둘 위치를 먼저 정하세요. 웹 화면과 두 Worker가 포함돼 있어 소스를 내려받을 필요가 없습니다.

![PC의 설정 첫 화면](setup.png)

<a id="cli"></a>

## 터미널에서 초기 설정

`v0.1.0-alpha.1`에서는 브라우저 설정을 사용하세요. 이 소스를 [빌드](../README.md#소스에서-빌드)하면 `./bin/acogb init`으로 시작할 수 있습니다. 아래 예시는 실행 파일을 둔 폴더 기준입니다. Windows PowerShell에서는 `./acogb` 대신 `.\acogb.exe`를 사용하세요.

| 명령 | 결과 |
| --- | --- |
| `./acogb init` | 필수 인증과 채널 연결 후 원격 대시보드에서 선택 |
| `./acogb init --start room` | 방 이름만 입력하고 참여자의 새 대화 수집 시작 |
| `./acogb init --start game` | 방과 게임 이름을 입력하고 기본 설정으로 시작 |
| `./acogb init --local` | AI와 봇 인증 후 로컬 화면 4단계에서 계속 |
| `./acogb init --cancel` | 대기 중인 이관 취소. 저장된 키와 Cloudflare 자원은 유지 |
| `./acogb bridge init "탐험대" lounge acogb-bridge-lounge.json` | [외부 봇 전용 첫 방](bridge.md)을 열고 연결 파일 발급. 마지막에 게임 이름 추가 가능 |

`setup`은 `init`과 같습니다. 영어는 `--lang en`, 별도 데이터 폴더는 `./acogb --data 경로 init`을 사용합니다. 원격 대시보드 설정에는 아래 1단계의 Git과 Wrangler가 필요합니다.

Docker 설치 전에도 방 연결과 수집을 시작할 수 있습니다. 게임 개발에는 서버 PC의 Docker가 필요합니다. `init`은 Docker가 실행 중이고 기본 이미지가 없으면 이미지를 준비합니다. 준비에 실패해도 설정을 이어갈 수 있습니다. [장애 안내](operations.md#docker)에 따라 환경을 복구한 뒤 `./acogb status`로 확인하세요.

### Discord·Telegram으로 초기 설정

`bridge init`을 실행했다면 아래 인증·이관 단계를 건너뛰고 [연결 파일을 외부 봇에 적용](bridge.md)하세요. 이 파일에는 채널 전용 키가 들어 있으므로 본인만 읽을 수 있는 위치에 보관하세요.

1. AI와 채팅 플랫폼을 각각 하나 선택합니다. API 키와 봇 토큰은 터미널의 숨김 입력란에만 넣으세요. 저장한 비밀값은 Enter로 유지합니다. 입력 중 `:local`을 쓰면 저장한 단계부터 로컬 화면으로 넘어갑니다.
2. [Discord](#discord)는 봇 토큰을 확인하면 앱 ID를 자동으로 읽어 초대 링크를 출력합니다. 기존 서버에 초대하고 비공개 테스트 채널의 **채널 보기**와 **메시지 보내기** 권한을 확인하세요. **Default Install Settings**가 없어도 됩니다.
3. 기존 Wrangler 인증을 확인합니다. 필요한 경우 다른 터미널에서 `wrangler login`을 실행하거나 Cloudflare API 토큰을 입력하세요. 계정이 여러 개면 대상 번호를 고릅니다. [로그인 설정](#5-대시보드와-감시)에 필요한 Client Secret을 입력합니다. Telegram은 로그인용 Client ID도 필요합니다.
4. 배포 확인에 `y`를 입력하면 해당 계정에 Worker 2개와 D1을 만들거나 갱신합니다. 이용료가 발생할 수 있습니다. 출력된 실제 콜백 주소를 Discord **OAuth2 → Redirects** 또는 Telegram **Web Login → Allowed URLs**에 등록합니다.
5. 5분 안에 채널에서 직접 `!link 코드` 또는 `/link 코드`를 보내세요. 채널 ID를 확인하고 승인합니다. **명령을 보낸 계정이 전체 봇 관리자가 됩니다.**
6. 기본 경로에서는 출력된 대시보드 주소를 열고 같은 계정으로 로그인합니다. 방 이름을 입력하고 시작 방식을 고르세요. 서버에서 `init`을 다시 실행하면 대기 중인 이관 주소를 다시 표시합니다. 이관을 마칠 때까지 대화 수집·게임 개발·장애 알림은 대기합니다.
7. 방을 연 뒤 Discord `!join` 또는 Telegram `/join`으로 참여 안내를 보냅니다. 각자 참여 버튼을 눌러야 새 대화가 수집됩니다. 서버 PC는 계속 켜 두세요.

이미 실행 중인 방에 `init`을 다시 실행해도 설정은 유지됩니다. 계정 키나 호스팅 변경은 로컬 관리 화면에서 합니다. **로컬 관리 주소에 포함된 키는 공유하지 마세요.**

## 1. 시작하기

- 이 PC는 계속 켜 두세요. 절전 중에는 새 메시지를 받거나 게임을 개발할 수 없습니다. 같은 사용자 계정으로 실행하세요.
- [Git](https://git-scm.com/downloads), [Docker Desktop 또는 Engine](https://docs.docker.com/get-started/get-docker/), [Node.js](https://nodejs.org/en/download)를 설치합니다. 이 빌드는 Node.js 22.20으로 확인했습니다. Windows의 Docker Desktop은 Linux 컨테이너 모드를 사용합니다.
- Cloudflare 배포 도구를 설치합니다. 터미널에서 `npm install -g wrangler@4.177.0`을 실행합니다. 이미 설치했다면 `wrangler --version`으로 확인합니다.
- 터미널에서 `git --version`을 확인합니다. 게임 개발을 시작할 때는 `docker info`도 확인합니다. 설치 후 PATH를 변경했다면 `acogb stop`으로 데몬을 종료하고 다시 실행해야 새 경로가 반영됩니다.
- 브라우저가 뜨지 않으면 `acogb url`로 접속 주소를 확인합니다. **주소의 키로 이 PC를 관리할 수 있으므로 공유하지 마세요.** 원격 PC는 [SSH 접속 방법](operations.md)을 참고하세요.

## 2. AI 에이전트

Codex는 [OpenAI API 키](https://platform.openai.com/api-keys), Claude Code는 [Anthropic API 키](https://platform.claude.com/settings/keys)를 사용합니다. 해당 제공자를 선택하고 **저장 및 키 확인**을 누르세요. 키 확인은 모델 목록 API를 사용하므로 특정 모델의 사용 가능 여부까지 보장하지 않습니다. 모델과 추론 강도를 비우면 CLI의 기본값을 따릅니다. 대체 제공자를 선택했다면 그쪽 키도 준비하세요.

**실행 이미지 준비**를 누르세요. 로컬 Docker가 공식 CLI를 내려받아 실행 환경을 만듭니다. 첫 준비에는 인터넷이 필요합니다. 호스트 CLI와 개인 로그인 여부는 참고용으로 표시합니다. 자동 실행에는 별도 API 키를 사용합니다. [Codex 비대화형 실행](https://learn.chatgpt.com/docs/non-interactive-mode)과 [Claude Code 이용 조건](https://code.claude.com/docs/en/legal-and-compliance)을 확인하세요. API 사용료가 발생할 수 있으므로 사용량 한도와 알림을 설정하세요.

## 3. 봇 연결

**외부 봇 API**를 쓰면 Slack이나 카카오톡 등에서 운영하는 봇을 직접 연결할 수 있습니다. 플랫폼 인증과 메시지 송수신은 외부 봇이 담당합니다. 외부 봇만으로 방을 열려면 6단계에서 **플랫폼 → 외부 봇 API → 외부 채널 추가**를 선택하고 7단계에서 **연결 파일 발급 → 서버 시작**을 누르세요. 이때 로컬 대시보드를 사용하며 Discord·Telegram 토큰과 원격 대시보드 설정은 생략할 수 있습니다. [연동 규격과 예제](bridge.md)를 참고하세요.

한 플랫폼만 준비해도 됩니다. 설치 전 운영자가 사용할 AI 제공자, 게임 공개 범위와 [개인정보 처리 방법](privacy.md)을 참여자에게 알려 주세요.

<a id="discord"></a>

### Discord

**기존 서버를 쓰세요.** 서버에 앱을 추가할 권한이 있는 계정으로 진행합니다. 테스트용 비공개 텍스트 채널을 하나 만들고 참여자만 초대하세요.

1. [Discord Developer Portal](https://discord.com/developers/applications) → **New Application**에서 앱을 만듭니다. 이미 앱이 있으면 선택합니다.
2. **Bot → Privileged Gateway Intents → Message Content Intent**를 켜고 **Save Changes**를 누릅니다. **Bot → Token → Reset Token**은 새 토큰을 발급해야 할 때만 누르세요. 재발급하면 기존 토큰은 무효가 됩니다.
3. 심연빌더 3단계의 **Discord 봇 토큰** 칸에만 토큰을 입력하고 **저장 및 인증 확인 → 봇 초대**를 누릅니다. 기존 서버를 선택하고 승인합니다. 초대 링크는 채널 보기와 메시지 보내기만 요청합니다. Administrator는 필요 없습니다.
4. 비공개 채널의 **채널 편집 → 권한**에서 봇이나 봇 역할을 추가하고 **채널 보기**와 **메시지 보내기**를 허용합니다. 봇이 볼 필요가 없는 다른 채널은 카테고리나 채널 권한에서 해당 역할의 보기를 제한하세요. 초대 직후 모든 공개 채널 접근이 자동으로 차단되지는 않습니다.
5. 6단계에서 이 채널에만 연결 코드를 보내세요. 이 봇은 Gateway를 사용하므로 개발자 포털의 **Interactions Endpoint URL**은 비워 두세요.

#### Default Install Settings가 없을 때

[Discord 공식 설정 안내](https://docs.discord.com/developers/quick-start/getting-started#setting-up-an-install-link)에 따라 앱의 **Installation → Installation Contexts**에서 **Guild Install**을 켭니다. **Install Link**를 **Discord Provided Link**로 바꾸면 아래에 **Default Install Settings**가 나타납니다. **Guild Install → Scopes**에서 `bot`을 선택하고 **Permissions**에서 `View Channels`와 `Send Messages`를 선택한 뒤 저장합니다.

심연빌더에서도 바로 초대할 수 있습니다. **Default Install Settings가 안 보이나요?**를 열고 **General Information → Application ID** 숫자를 넣으세요. **기존 서버에 초대**를 누르면 됩니다. 이 칸에는 공개 ID만 입력합니다. 아래 화면의 ID는 예시입니다.

<img src="discord-invite.png" width="360" alt="Discord 앱 ID로 초대하는 설정 화면">

직접 링크를 만들려면 아래의 `APP_ID`만 숫자로 교체하세요. [서버 설치](https://docs.discord.com/developers/topics/oauth2)에 쓰는 `integration_type=0`과 [권한값](https://docs.discord.com/developers/topics/permissions) `3072`를 사용합니다.

```text
https://discord.com/oauth2/authorize?client_id=APP_ID&scope=bot&permissions=3072&integration_type=0
```

### Telegram

[BotFather](https://t.me/BotFather)에서 `/newbot`을 보내고 발급받은 토큰을 **Telegram 봇 토큰**에 입력합니다. **저장 및 인증 확인 → 봇 초대**로 전용 그룹에 추가합니다. 이 구현은 다른 멤버의 소속을 [getChatMember](https://core.telegram.org/bots/api#getchatmember)로 확인하므로 봇을 그룹 관리자로 설정하세요. 다른 웹훅이나 폴링 프로그램과 봇을 공유하지 마세요.

운영자가 [콘텐츠 이용 조건](https://telegram.org/tos/content-licensing)과 [봇 개발자 약관](https://telegram.org/tos/bot-developers)에 따른 AI 이용 허용 범위와 필요한 동의를 확인한 그룹에만 연결하세요. 허용 여부가 불확실하면 그룹의 AI 이용 확인란을 비워 두세요. 허용 조건이 충족된 경우에도 각 참여자가 해당 그룹에서 직접 참여해야 합니다. 운영자 연락처와 실제 처리 방침을 준비하고 BotFather에서 개인정보 처리방침을 등록하세요.

## 4. Cloudflare 계정

[Cloudflare](https://dash.cloudflare.com/)에서 사용할 계정의 **Workers & Pages**를 열고 `workers.dev` 하위 도메인을 등록합니다. 심연빌더에서 다음 중 하나를 선택하세요.

- **Wrangler 로그인**을 누르고 브라우저에서 승인합니다. 이미 `wrangler login`을 끝냈다면 **기존 로그인 확인**을 누릅니다.
- **API 토큰 사용**을 열고 해당 계정의 Workers Scripts 편집, D1 편집, 필요한 계정 조회 권한을 가진 토큰을 넣습니다. **저장 및 계정 확인**을 누릅니다. 저장된 토큰을 제거하면 Wrangler 로그인으로 돌아갈 수 있습니다.

대상 계정을 확인하고 다음 단계로 진행하세요. 다른 계정에 자원을 만들지 않도록 계정 ID를 대조합니다.

## 5. 대시보드와 감시

1. Discord는 **OAuth2 → Client Information**의 Client Secret과 Application ID를 준비하세요. Telegram은 **BotFather → My Bots → Bot Settings → Web Login**에서 [로그인 설정](https://core.telegram.org/bots/telegram-login)을 열고 Client ID와 Client Secret을 준비합니다. 봇 토큰과 로그인용 Client Secret은 각각 다른 값입니다.
2. **Cloudflare 구성**을 누르면 실제 계정에 `acogb-state-…` D1, `acogb-dash-…` 대시보드, `acogb-watch-…` 감시 Worker를 만들거나 갱신합니다. Discord·Telegram 봇 자격 증명은 Worker Secrets로 전달됩니다. 외부 봇 전용 키는 전송하지 않습니다.
3. 구성 후 표시된 **실제 주소**를 복사하세요. Discord의 **OAuth2 → Redirects → Add Redirect**에 `/api/callback/discord`로 끝나는 전체 주소를 등록하고 저장합니다. Telegram은 **Web Login → Allowed URLs**에 대시보드 origin과 `/api/callback/telegram` 콜백을 등록합니다. `<subdomain>`이 남은 예시 주소를 등록하지 마세요.
4. 봇 토큰이나 로그인 키를 바꾸면 **Cloudflare 구성**을 다시 실행합니다. 이 단계를 건너뛰면 원격 로그인과 독립 장애 감시가 동작하지 않습니다.

## 6. 방과 첫 게임

방 이름을 정하고 사용할 플랫폼을 고릅니다.

- **Discord·Telegram**은 **연결 코드 발급**을 누릅니다. 5분 안에 테스트 채널에 표시된 명령 전체를 보내세요. Discord는 `!link 코드`, Telegram은 `/link 코드`입니다. **채널 확인됨**이 표시되면 채널 ID가 맞는지 보고 **확인**으로 권한을 검사합니다. **저장하면 명령을 보낸 계정에 전체 봇 관리자 권한이 부여됩니다.** 코드를 다른 사람에게 보내지 마세요.
- **외부 봇 API**는 채팅방마다 다른 별칭을 입력하고 **외부 채널 추가**를 누릅니다. 외부 봇은 참여자 권한만 갖습니다.

수동 연결이나 다른 방장 지정은 **직접 연결·방장 지정**에서 합니다. Discord는 사용자 설정 → 고급 → 개발자 모드를 켜고 서버, 채널, 사용자를 각각 우클릭하여 필요한 ID를 복사할 수 있습니다.

- **지금 게임 만들기**를 선택하면 게임 이름과 선택 사항인 규칙을 입력합니다. 첫 게임이 기본 게임이 됩니다.
- **방만 초기화**를 선택하면 프로젝트 없이 수집을 시작할 수 있습니다. 대시보드에서 [원하는 기간의 대화로 시작](operations.md#waiting)하기 전까지 게임 개발은 대기합니다.

## 7. 연결 확인과 시작

**연결 테스트**에서 봇, AI, 배포 항목을 확인합니다. 외부 봇은 먼저 **연결 파일 발급**을 누릅니다. PC 로그인 시 자동 시작을 원하면 체크하고 **서버 시작**을 누릅니다. 외부 봇은 서버 시작 후 연결 파일을 읽고 공지를 조회해야 연결이 확인됩니다. **참여 안내 보내기**를 누른 뒤 각 참여자가 직접 **참여**를 누르거나 외부 봇 채널에서 `!agree`를 보냅니다.

첫 메시지를 보내고 대시보드의 수집 개수를 확인하세요. 게임을 미리 만들었다면 첫 유효 수집이 끝날 때 개발이 시작됩니다. 방만 초기화했다면 대화 범위를 고르고 **대화로 시작하기**를 누르세요. 이후 같은 게임에 변경을 요청하고 **업데이트 기록**에서 이전 버전과 변경 내역을 확인하세요. 장애는 [운영 가이드](operations.md)에서 원인별로 확인할 수 있습니다.
