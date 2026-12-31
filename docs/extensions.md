# 확장 가이드 · Extension contracts

진입점은 `cmd/acogb`입니다. `internal/core/model.go`가 Go 계약을 정의하고 `internal/app`에서 어댑터를 연결합니다. 게임 코드와 채팅에는 어댑터 등록, 모델 인증, 명령 인자와 배포 설정을 바꿀 권한이 없습니다. 바꾸면 안 되는 동작과 작업 상태는 [요구사항과 상태 흐름](requirements.md)에 있습니다.

| 계약 | 구현과 책임 |
| --- | --- |
| `ChatProvider` | `internal/chat`의 Discord Gateway, Telegram Bot API, 외부 봇 HTTP API. 입력 이벤트 변환, 권한 확인, 메시지와 투표 버튼 전송 |
| `CommandRegistry` | `internal/chat/commands.go`의 Registry. 권한별 실행과 한국어·영어 도움말 |
| `AgentProvider`, `AgentHook` | `internal/agent/adapters.go`. 실행 요청 구성, 결과와 진행·오류·사용량 이벤트. 제공자별 인자, 인증, 허용 경로와 이벤트 해석은 `codex.go`, `claude.go`, `plugin.go`에 둡니다. |
| `IsolationProvider` | `internal/agent/docker.go`. 일회용 컨테이너, 소스 사본, 자원 한도와 취소 |
| `SourceProvider` | `internal/ship/git.go`. 게임별 bare Git, 임시 체크아웃, 후보 저장, 성공 브랜치 전환, ZIP과 백업 |
| `DeploymentProvider` | `internal/ship/workers.go`, `tunnel.go`. 사전 검사, 배포와 상태 검증, 실패 시 복원 |

## 외부 봇 · HTTP v1

다른 언어로 작성된 봇도 Go 코드를 수정하지 않고 연결할 수 있습니다. [외부 봇 규격](bridge.md)과 [Node.js 예제](../examples/bridge.mjs)를 참고하세요. 채팅방 하나마다 별도 연결 파일을 사용해 `POST /v1/events`로 대화와 버튼을 전달하고 `POST /v1/poll`로 발송할 공지와 투표를 받습니다. 어댑터는 플랫폼의 발신자를 검증하고 채팅방을 구분해야 합니다.

## 프로세스형 에이전트 · JSON Lines v1

1. **실행 이미지 준비**로 현재 버전과 맞는 로컬 이미지를 생성합니다. `docker image ls acogb-runner`에서 태그를 확인합니다. 기본 이미지 구성은 `internal/agent/runtime/Dockerfile`에 있습니다.
2. 기본 이미지를 상속해 실행 가능 파일 `/usr/local/bin/acogb-plugin`을 추가합니다. 기본 ENTRYPOINT, 사용자, `/opt/acogb/relay.mjs`와 검증기를 유지하세요. 이미지에는 비밀값을 넣지 않습니다.
3. 로컬에서 빌드한 이미지 이름과 태그를 **서버 설정 → AI 에이전트 → 외부 에이전트 이미지**에 넣고 저장합니다. **외부 플러그인**을 선택합니다. 코드로 다른 이름을 추가하면 실행 파일 이름은 `acogb-<provider>`입니다.
4. 네트워크가 없는 컨테이너 안에서 한 번에 한 요청을 처리하고 종료합니다. 작업 폴더는 `/work`, 원래 소스는 읽기 전용 `/source`입니다. 현재 외부 플러그인 계약은 오프라인 실행용입니다. 새 원격 모델을 쓰려면 호스트 어댑터에서 허용할 경로와 인증 경계를 별도로 구현하세요.

stdin은 UTF-8 JSON 한 줄입니다. 아래의 prompt는 설명용 축약입니다. 실제 prompt에는 언어와 호스팅, 규칙, 현재 단계 지시와 익명화한 입력이 담깁니다.

```json
{"version":1,"type":"run","phase":"develop","prompt":"Implement the approved game plan.","model":"local","effort":"medium"}
```

stdout에는 한 줄에 한 객체만 씁니다. `progress`와 `usage`는 선택 사항입니다. `result`는 한 번만 반환합니다. 보고하는 토큰 수는 해당 호출의 합계입니다. `approved`는 실제로 검증한 결과에 맞게 설정합니다.

```jsonl
{"version":1,"type":"progress"}
{"version":1,"type":"usage","tokens":520}
{"version":1,"type":"result","result":{"summary":"열매를 모아 달빛을 충전합니다.","approved":true,"decisions":[{"kind":"merged","change":"달빛 수확","reason":"농장과 야간 탐험을 결합했습니다."}]}}
```

- `analyze`는 입력 순서가 보존된 부분 요약입니다. `plan`은 종합 계획을 작성합니다. `review`에서는 최신 규칙과 실제 파일을 점검합니다. 세 단계에서 파일 변경은 반영하지 않습니다.
- `develop`과 `repair`에서만 작업 사본을 수정합니다. 보고서는 요약 1,800자, 결정 64개까지입니다. 결정은 `applied`, `merged`, `deferred`, `discarded` 중 하나로 분류하고 변경 내용과 사유를 기록합니다.
- 선택이 필요한 `plan`에서는 아래 한 줄을 최종 출력하고 종료합니다. 질문은 200자, 서로 다른 보기는 2~5개, 보기당 80자까지입니다. 추천안은 0부터 시작합니다. 다음 호출의 `choices`에 결과가 포함됩니다.
- 오류는 `{"version":1,"type":"error"}` 또는 0이 아닌 종료 코드로 전달합니다. 토큰, 제공자 원문 오류, 채팅 원문은 출력하지 마세요. 권한 문제를 질문으로 우회하지 마세요.

```json
{"version":1,"type":"choice","question":{"prompt":"어떤 기상 효과를 쓸까요?","options":["안개","장대비"],"recommend":0}}
```

어댑터는 이미지를 실행할 때 호스트의 홈 폴더, 인증 파일, Git 저장소, Docker 소켓을 전달하지 않습니다. 기본 제공 CLI만 호스트의 제한된 추론 중계 경로를 사용합니다. 새 어댑터는 컨텍스트 취소와 시간 초과를 전체 프로세스 트리에 전파하고, 비공개 작업 폴더와 잔여 컨테이너를 정리해야 합니다.

## 새 기본 제공 에이전트

1. `internal/agent`에 `codex.go`와 같은 형식의 `Provider` 정의를 추가하고 `provider.go`의 `Providers`에 등록합니다. 키 저장, 인증 확인, 터미널 설정과 추론 중계는 이 목록을 사용합니다.
2. `internal/agent/runtime`의 `Dockerfile`에 CLI를 설치하고 `relay.mjs`에서 CLI가 중계 주소를 사용하게 설정합니다. 두 파일을 바꾸면 실행 이미지를 다시 준비해야 합니다.
3. `web/src/model.svelte.ts`의 `agents`와 `Environment` 타입에 이름, 키 발급 주소와 추론 강도를 추가합니다.

## 게임 소스 계약

| 경로 | 역할 |
| --- | --- |
| `public/index.html` | 필수 웹 진입점. 배포 파일은 `public/` 아래에만 둡니다. |
| `DESIGN.md` | 현재 설계와 익명화한 판단 기록. 다음 버전이 이어서 읽습니다. |
| `build.mjs` | 선택 사항. 필요하면 네트워크 없이 배포 파일을 만듭니다. |
| `test.mjs` | 필수. Node 22 기본 모듈로 핵심 게임 동작을 확인하고 실패 시 0이 아닌 코드로 종료합니다. |
| `server.mjs` | 선택 사항. 의존성 없이 하나의 모듈에서 동기식 `update` 또는 `api`를 내보냅니다. |

```js
export function update(state, input, player) {
  const scores = { ...state.scores }
  if (input?.action === 'harvest') scores[player] = (scores[player] ?? 0) + 1
  return { ...state, scores }
}

export function api(state) {
  return { total: Object.values(state.scores ?? {}).reduce((a, b) => a + b, 0) }
}
```

- `POST /api`가 JSON 본문을 `api(state, input)`에 전달합니다. `main` 방의 상태를 읽고 JSON으로 응답합니다.
- `/ws/<room>`에서 WebSocket을 엽니다. 방 이름은 영문, 숫자, 밑줄, 하이픈 1~48자입니다. 연결 직후 `{"state":{},"you":"…"}`가 옵니다. 클라이언트는 JSON 텍스트를 보내며 `update(state, input, player)`의 반환값이 같은 방의 모든 연결에 `{"state":{…},"player":"…"}`로 전달됩니다.
- 최초 상태는 빈 객체입니다. 입력은 8 KiB 이내, 반환 상태는 전송 프레임 여유를 두어 64,000바이트 이내로 유지하세요. 방당 현재 연결은 최대 64개입니다. 이전 버전의 상태를 읽을 수 있게 작성하세요.
- 숨김 파일, 심볼릭 링크, 실행 환경 설정, `node_modules`, 외부 요청이나 자격 증명에 의존하지 마세요. 사전 검사는 파일당 25 MiB, 공개 파일 20,000개, 전체 작업 폴더 192 MiB까지 허용합니다. 호스팅별 실행 한도는 별도로 적용됩니다.

## 새 배포 어댑터

`internal/core/model.go`의 `DeploymentProvider`를 구현합니다. 다음 네 메서드는 모두 `context.Context`를 받고 취소를 따라야 합니다.

1. `Check(ctx, rel)`에서 관리자 지정 호스팅, 파일 검사와 서비스 한도를 확인합니다. 프로젝트 설정 파일을 배포 명령으로 실행하지 마세요. 신뢰할 수 있는 별도 경로에서 패키지를 만드세요.
2. `Deploy(ctx, rel)`에서 `rel.Commit`에 해당하는 버전을 게시하고 공개 HTTPS origin을 반환합니다. 설정된 계정과 프로젝트 전용 자원만 사용합니다.
3. `Healthy(ctx, rel)`에서 `/__acogb/status`가 캐시 없이 기대한 커밋을 반환하는지 확인합니다. 상태 검증 뒤에만 엔진이 성공 브랜치와 DB를 갱신합니다.
4. `Rollback(ctx, rel)`에서 `rel.Previous`를 복원하고 상태를 검증합니다. 이전 버전이 없다면 이번 시도의 후보만 격리하세요. 실패는 숨기지 말고 `ErrRollback`으로 보고합니다.

새 호스팅 상수와 `Project.Valid`, `internal/app/runtime.go`의 엔진 조립, `internal/app/health.go`의 상태 검사, `internal/core/prompt.go`의 고정 제약, 로컬 `ProjectFields.svelte`와 타입을 함께 갱신합니다. 호스팅은 원격 방장 명령으로 수정할 수 없도록 유지하세요. `internal/ship/local_test.go`와 `internal/chat/flow_test.go`를 토대로 정상 배포, 사전 검사 실패, 배포 후 장애, 복원과 임시 파일 정리를 검증하세요.
