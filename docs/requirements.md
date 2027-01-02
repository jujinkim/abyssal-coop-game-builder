# 요구사항과 상태 흐름 · Requirements and state flow

[확장](extensions.md) · [운영](operations.md) · [검증](verification.md) · [English](#english)

코드를 고칠 때 지켜야 할 동작과 그 동작을 확인하는 테스트입니다. 현재 소스가 하는 일만 적었으며 계획은 포함하지 않습니다. 동작을 바꾸면 이 문서와 테스트를 함께 고치세요.

## 역할

| 역할 | 할 수 있는 일 | 필요한 것 |
| --- | --- | --- |
| 서버 관리자 | 서버 PC의 로컬 화면과 CLI로 설치, 키, 모델, 배포 위치, 채널을 관리 | Git과 Docker. Cloudflare를 쓰면 Wrangler와 로그인 또는 API 토큰 |
| 봇 관리자 `Admin` | 채팅과 원격 대시보드에서 모든 방의 규칙과 게임을 관리 | 연결한 채널의 계정 |
| 방장 `Owner` | 지정된 방의 규칙과 게임을 관리 | 연결한 채널의 계정 |
| 채널 사용자 `Participant` | 참여와 철회, 투표, 현황 조회. 참여한 사람의 대화만 수집 | 없음 |
| 멤버 `Viewer` | 원격 대시보드 조회 | 연결한 채널을 볼 수 있는 계정 |

Docker와 Wrangler 명령은 심연빌더가 서버 PC에서 실행합니다. 서버 관리자 외에는 설치할 것이 없습니다. 권한을 지정하는 방법은 [운영 가이드](operations.md#채널과-권한)에 있습니다.

## 구성

화살표는 코드가 의존하는 방향입니다. `internal/core`는 다른 내부 패키지를 가져오지 않습니다. 외부 연동은 core의 인터페이스를 구현하고 `internal/app`이 이를 조립합니다. 계약별 구현 위치는 [확장 가이드](extensions.md)를 참고하세요.

```mermaid
flowchart LR
  app["internal/app<br/>조립, 설정, 상태 검사"]
  chat["internal/chat<br/>Discord, Telegram, 외부 봇"]
  agent["internal/agent<br/>Docker, Codex, Claude Code"]
  ship["internal/ship<br/>Git, Workers, Tunnel"]
  console["internal/console<br/>로컬 화면 파일"]
  core["internal/core<br/>동의, 수집, 예약, 투표, 배포 판단"]
  cloud["cloud<br/>원격 대시보드, 감시 Worker"]
  app --> chat --> core
  app --> agent --> core
  app --> ship --> core
  ship --> agent
  app --> core
  app --> console
  app -. "HTTPS 동기화" .-> cloud
```

데몬은 다음 다섯 가지를 동시에 실행합니다. 하나가 느려져도 나머지를 막지 않아야 합니다.

| `internal/app` | 하는 일 | 주기 |
| --- | --- | --- |
| `listen` | 채팅 수신 | 계속 |
| `work` | 수집 구간 마감, 작업 시작 | 다음 마감 시각 또는 변경 즉시 |
| `report` | 수집 공지 발송 | 구간 마감마다 |
| `checks` | Docker, AI, 배포, 채팅 검사 | 1분 |
| `syncLoop` | 원격 대시보드 동기화 | 30초 또는 변경 즉시 |

시작할 때 배포 도중 끊긴 게임이 있으면 `recoverReleases`가 공개 버전을 되돌리고 끝납니다.

## 상태 흐름

### 첫 방

```mermaid
stateDiagram-v2
  state "설정 중" as setup
  state "대시보드 이관 대기" as pending
  state "첫 게임 대기" as waiting
  state "게임별 수집" as active
  [*] --> setup
  setup --> pending: 이관 시작
  pending --> setup: 취소
  pending --> waiting: room-only
  pending --> active: first-game
  setup --> waiting: 방만 초기화
  setup --> active: 게임 생성
  waiting --> active: start-game
```

이관 대기 상태는 `Config.Pending`에, 취소한 방 번호는 원격 상태를 비울 때까지 `Config.Revoke`에 남습니다. 첫 게임을 기다리는 방은 `waiting_rooms`에 있습니다.

### 메시지

```mermaid
stateDiagram-v2
  state "첫 게임 대기" as waiting
  state "수집됨" as collected
  state "작업에 배정" as assigned
  [*] --> waiting: 게임이 없는 방
  [*] --> collected: 게임이 있는 방
  waiting --> collected: 선택한 기간에 포함
  waiting --> [*]: 기간 밖, 철회
  collected --> assigned: Claim
  assigned --> collected: 작업이 다시 대기
  collected --> [*]: 철회, 설정 해제
  assigned --> [*]: 작업 종료, 철회
```

첫 게임 대기 중인 메시지는 `waiting_messages`, 나머지는 `messages`에 있습니다. `messages.job`이 0이면 아직 배정되지 않은 메시지입니다. 한 구간에서 개인 한도를 넘으면 오래된 메시지부터 지웁니다. 일상 대화나 이미지 수집을 끄면 배정된 메시지에도 적용합니다.

### 작업

```mermaid
stateDiagram-v2
  [*] --> queued: 구간 마감, 복원 요청
  queued --> running: Claim
  running --> queued: 중단
  running --> success
  running --> failed
  queued --> [*]: 남은 입력 없음
  success --> [*]
  failed --> [*]
  state running {
    [*] --> planning
    planning --> analyze: 입력이 많을 때
    analyze --> plan
    planning --> plan
    plan --> develop
    develop --> test
    repair --> test
    test --> review
    test --> repair: 실패
    review --> repair: 거절
    review --> review: 규칙이나 설정 변경
    review --> save: Seal
    save --> deploy
  }
```

`queued`, `running`, `success`, `failed`는 `jobs.state`, 안쪽 단계는 `jobs.stage` 값입니다. 모은 대화로 시작한 첫 게임은 구간 마감을 기다리지 않고 바로 `queued`가 됩니다. 배포 사전 검사에서 파일 문제가 나와도 `repair`로 갑니다. 복원 작업은 계획과 개발을 건너뛰고 `planning`에서 `test`로 가며, 검사나 검토에 실패하면 수정하지 않고 끝냅니다.

| 사건 | 작업 | 입력 | 방 공지 |
| --- | --- | --- | --- |
| 배포 성공 | `success` | 삭제 | 요약, 링크, 폐기 사유 |
| 모든 아이디어를 보류하거나 폐기 | `success`, 새 버전 없음 | 삭제 | 요약, 기존 링크, 폐기 사유 |
| 개발, 규칙, 배포 실패 또는 시간 초과 | `failed`와 오류 코드 | 삭제 | 오류 코드 |
| 참여 철회, 채팅방 연결 해제 | `queued` | 해당 입력만 삭제 | 없음 |
| 일상 대화 수집 해제 | `queued` | 태그 없는 대화 삭제 | 없음 |
| 이미지 수집 해제 | `queued` | 이미지 정보 삭제, 글은 유지 | 없음 |
| 게임 중지 | `queued`, 재개할 때까지 대기 | 유지 | 없음 |
| Docker 장애 | `queued`, 단계 `runner-wait` | 유지 | Docker 안내만 |
| 서버 종료 | `queued` | 유지 | 없음 |
| 배포 도중 서버 종료 | `queued`, 단계 `recover`. 공개 버전을 되돌린 뒤 시작 | 유지 | 없음 |
| 규칙 변경 | 계속 진행, 배포 전 다시 검토 | 유지 | 없음 |

다시 대기한 작업에 남은 입력이 없으면 다음 `Claim`에서 작업을 지웁니다. 철회나 설정 해제는 Seal 전까지만 진행 중인 작업을 멈춥니다.

### 배포

`Store.Seal`이 경계입니다. 검토한 규칙과 입력이 그대로인지 한 트랜잭션에서 확인하고 단계를 `save`로 바꿉니다. 이후의 철회, 중지, 규칙 변경은 바로 저장되지만 다음 버전부터 적용됩니다.

```mermaid
sequenceDiagram
  participant E as Engine
  participant H as 호스팅
  participant S as Store
  participant G as Git
  E->>H: Check
  E->>S: Seal
  alt 규칙이나 설정이 바뀜
    S-->>E: false, 새 규칙으로 다시 검토
  else 입력 철회 또는 게임 중지
    S-->>E: ErrChanged, 다시 대기
  else 그대로
    S-->>E: true
    E->>G: Save, 후보 커밋
    E->>H: Deploy
    E->>H: Healthy
    E->>G: SetLive
    E->>S: Finish, 공개 버전 기록
  end
  opt Deploy부터 Finish 사이에 실패
    E->>G: SetLive, 옮겼다면 이전 커밋으로
    E->>H: Rollback, 이전 버전으로<br/>첫 버전이면 삭제
  end
```

## 요구사항

† 표시한 테스트는 `ACOGB_CONTAINER_TEST=1`, ‡ 표시한 테스트는 `ACOGB_WORKER_TEST=1`이 있어야 실행됩니다. 명령은 [검증 기록](verification.md#재현)에 있습니다.

### 동의와 수집

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| C1 | 참여한 뒤에 쓴 메시지만 모읍니다. Discord와 Telegram은 초 단위로 비교합니다. 봇, 명령, 버튼 응답은 제외합니다. | `Store.Collect`, `fromDiscord`, `Telegram.decode` | `TestWaitingRoomConsentPrivacyAndRestart`, `TestBridgeConsentDeliveryAndWithdrawal`, `TestBridgeKeyPersistenceRotationAndUnlink`, `TestBotMessagesAreNotCollected` |
| C2 | Discord 동의는 같은 방의 채널이 공유합니다. Telegram과 외부 봇은 채팅마다 따로 받습니다. | `Store.linkID` | `TestLinksShareDiscordLimitsButIsolateTelegramConsent`, `TestBridgeConsentDeliveryAndWithdrawal` |
| C3 | 운영자가 허용을 확인하지 않은 Telegram 그룹에서는 모으지 않습니다. | `Store.Collect` | `TestOptInTagAndWithdrawal` |
| C4 | 다시 전달된 메시지는 48시간 동안 한 번만 받습니다. | `Store.Collect` | `TestCrossPlatformCollectionAndPrivacy` |
| C5 | 한 구간에 한 사람의 최근 메시지만 한도까지 남기고, 작성 시각과 수신 순서로 처리합니다. | `Store.Collect`, `Store.Ideas` | `TestCrossPlatformCollectionAndPrivacy`, `TestLinksShareDiscordLimitsButIsolateTelegramConsent` |
| C6 | 태그가 있으면 그 게임에, 없으면 기본 게임에 넣습니다. 모르는 태그나 서로 다른 태그가 섞인 메시지는 받지 않습니다. | `Store.Route` | `TestCrossPlatformCollectionAndPrivacy` |
| C7 | 중지된 게임은 태그를 붙인 메시지에만 답합니다. | `Handler.Receive` | `TestPausedGameRepliesOnlyToItsTag` |
| C8 | 일상 대화를 끄면 태그가 붙은 메시지만 받습니다. 이미지를 끄면 내려받지 않습니다. | `Store.Collect` | `TestOptInTagAndWithdrawal` |
| C9 | 철회하거나 채팅방 연결을 끊으면 처리하지 않은 입력을 바로 지웁니다. | `Store.forget` | `TestOptInTagAndWithdrawal`, `TestWaitingRoomUnlink` |
| C10 | 일상 대화를 끄면 이미 모은 태그 없는 대화를, 이미지를 끄면 이미 모은 이미지 정보를 지웁니다. | `Store.restrict` | `TestDisabledCollectionForgetsGatheredMaterial` |

### 첫 방과 첫 게임

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| W1 | 이관은 연결 코드를 보낸 계정만 한 번 마칠 수 있고, 취소한 요청은 거부합니다. | `App.finishHandoff` | `TestPendingHandoffSurvivesRestartAndStartsExactlyOnce`, `TestCancelHandoffAndRePair` |
| W2 | 게임이 없는 방은 글만 모으고 작업을 만들지 않습니다. | `Store.collectWaiting` | `TestWaitingRoomRangeAndImmediateQueue`, `TestWaitingRoomConsentPrivacyAndRestart` |
| W3 | 선택한 기간의 대화만 첫 작업으로 옮기고 나머지는 지웁니다. | `Store.startFromChat` | `TestWaitingRoomRangeAndImmediateQueue` |
| W4 | 기간에 해당하는 대화가 없으면 아무것도 바꾸지 않습니다. | `Store.startFromChat` | `TestWaitingRoomNoMatchPreservesMessages` |

### 작업

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| J1 | 한 게임은 한 번에 한 작업만 실행합니다. 그동안 지난 구간은 다음 작업 하나로 합칩니다. | `Store.Claim`, `Store.Advance` | `TestQueueCoalescesAfterRestart` |
| J2 | 재시작하면 진행하던 작업을 남은 입력으로 다시 시작합니다. | `Store.Recovery` | `TestQueueCoalescesAfterRestart` |
| J3 | 작업을 더 쓸 수 없게 되면 AI 요청과 투표를 바로 끊고 결과를 버립니다. 대체 에이전트로도 넘어가지 않습니다. | `Store.Watch`, `Store.Finish` | `TestInvalidWorkStopsDuringTheModelCall`, `TestInvalidWorkEndsItsVote`, `TestWithdrawnMaterialIsNeverAnnounced` |
| J4 | 규칙이 바뀌면 작업을 이어가되 새 규칙으로 다시 검토한 뒤 배포합니다. | `Store.Seal` | `TestChangesBeforeReleaseStopIt`, `TestInvalidWorkStopsDuringTheModelCall` |
| J5 | 실패한 후보는 두 번까지 고칩니다. 2분 안에 끝나지 않는 게임 테스트도 실패입니다. | `run.work`, `run.verify` | `TestHangingGameTestIsRepaired`, `TestTwoPlatformsTwoReleases`† |
| J6 | Docker 장애는 실패가 아닙니다. 입력을 유지하고 복구되면 다시 시작합니다. | `Engine.Run`, `Store.ResumeRunner` | `TestRunnerOutageKeepsQueueAndWithdrawal`, `TestAutomaticRunnerRecovery` |
| J7 | 성공이든 실패든 끝난 작업의 입력은 지웁니다. 실패해도 공개된 버전은 그대로입니다. | `Store.Finish` | `TestCrossPlatformCollectionAndPrivacy`, `TestQueueCoalescesAfterRestart` |
| J8 | AI 제공자의 요청 한도는 정해진 만큼 기다립니다. 끊긴 응답을 완성된 응답으로 넘기지 않습니다. | `Docker.forward` | `TestTemporaryProviderFailures`, `TestBrokenStreamIsNotPresentedAsComplete` |
| J9 | 제한 시간이 지나면 AI 요청을 끊고 `timeout`으로 실패합니다. 기본은 30분입니다. | `Engine.Run` | `TestJobTimeLimitEndsTheModelCall`, `TestHostRunsNoMoreJobsThanAllowed` |
| J10 | 서버 전체에서 설정한 수만큼만 동시에 작업합니다. | `App.work` | `TestHostRunsNoMoreJobsThanAllowed` |
| J11 | 에이전트 오류나 인증 실패에만 대체 에이전트로 바꿉니다. 모델과 추론 강도 설정은 넘기지 않습니다. | `run.ask` | `TestFallbackAgentTakesOver` |
| J12 | 입력이 많으면 순서대로 나누어 요약하고 빠뜨리지 않습니다. | `run.plan` | `TestLargeInputIsSummarizedInOrder` |

### 투표

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| V1 | 질문이 몇 개든 한 작업의 투표 대기는 합쳐서 180초입니다. | `Store.StartPoll` | `TestVoteBudgetAndTies` |
| V2 | 플랫폼 계정마다, 외부 봇은 채팅의 작성자마다 마지막 표 하나만 셉니다. | `Store.Vote` | `TestLastVotePerAccountCounts`, `TestBridgeGameAndVote` |
| V3 | 표가 없거나 추천안이 동률이면 추천안, 다른 보기끼리 동률이면 앞의 보기를 고릅니다. | `Winner` | `TestVoteBudgetAndTies` |
| V4 | 한 채팅에라도 전달되면 투표를 계속하고, 모두 실패하면 추천안으로 바로 진행합니다. | `Store.Ask` | `TestVoteContinuesWhenOneChatIsDown` |

### 배포

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| D1 | Seal 이후의 변경은 배포를 멈추지 않으며 배포가 끝나기를 기다리지도 않습니다. | `Store.Seal`, `run.promote` | `TestSlowDeploymentNeverBlocksChat` |
| D2 | 상태 검사를 통과한 버전만 공개 버전으로 기록합니다. 실패하면 이전 버전으로 되돌리고, 되돌리기도 실패하면 `rollback` 오류로 알립니다. | `run.promote` | `TestFailedReleaseRestoresThePreviousVersion`, `TestTwoPlatformsTwoReleases`† |
| D3 | 배포에 성공했던 버전만 복원합니다. 복원도 현재 규칙의 검토와 테스트를 거쳐 새로 배포합니다. | `restore`, `run.work` | `TestRestoreAcceptsOnlyReleasedVersions`, `TestRestoredVersionMeetsCurrentRules`, `TestTwoPlatformsTwoReleases`† |
| D4 | 게임이 배포 설정, 심볼릭 링크, 비밀값을 넣을 수 없습니다. | `Inspect`, `Workers.stage` | `TestIsolatedGitAndExport`, `TestWorkerPackage` |
| D5 | 첫 배포에 실패하면 그 게임의 Worker를 지웁니다. 배포에 성공한 적이 있는 게임의 Worker는 지우지 않습니다. | `Workers.Rollback` | `TestFailedFirstReleaseRemovesItsWorker`, `TestReleasedWorkerIsNeverRemoved`, `TestWranglerRemovesOnlyTheGameWorker`‡ |
| D6 | 새 주소가 열릴 시간을 주려고 첫 배포의 상태 검사는 약 2분까지 기다립니다. | `Workers.Healthy` | `TestNewAddressGetsTimeToAnswer` |
| D7 | 배포 도중 서버가 꺼졌다면 재시작 후 기록된 버전을 다시 공개하고, 첫 버전이면 지웁니다. 그동안 그 게임의 작업은 시작하지 않습니다. | `Store.Recovery`, `Engine.Recover`, `App.recoverReleases` | `TestCutOffReleaseHoldsTheNextJob`, `TestRecoverPutsTheRecordedVersionBack`, `TestCutOffReleaseIsRepairedAfterRestart` |

### 권한

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| A1 | 규칙과 게임을 바꾸는 명령은 방장 이상만 씁니다. 외부 봇 사용자는 방장이나 관리자가 될 수 없습니다. | `Registry.Execute`, `Handler.Receive` | `TestPermissions`, `TestBridgeConsentDeliveryAndWithdrawal`, `TestBridgeAccessStaysLocal` |
| A2 | 원격 요청으로 모델, 배포 위치, 키를 바꿀 수 없습니다. | `Store.apply`, `cloud/policy.ts` | `TestPendingHandoffSurvivesRestartAndStartsExactlyOnce`, `cloud/policy.test.mts` |
| A3 | 다시 전달된 관리 요청은 한 번만 적용합니다. 동시에 들어온 변경은 서로 덮어쓰지 않습니다. | `Store.Apply` | `TestWaitingRoomRangeAndImmediateQueue`, `TestConcurrentCommandsKeepEachOther` |
| A4 | 원격 대시보드는 조회할 때마다 채널 접근 권한을 확인합니다. | `cloud/auth.ts` | `cloud/runtime.test.mts` |
| A5 | 로컬 화면과 외부 봇 API는 키가 없거나 다른 호스트 이름으로 온 요청을 거부합니다. | `Local.ServeHTTP`, `Bridge.handler` | `TestLoopbackAndSavedSettings`, `TestBridgeHTTPBoundary` |

### 정보 보호

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| S1 | 이름, 연락처, 링크, 키 형식을 거른 뒤 저장합니다. 등록한 비밀값이 들어간 규칙과 설정은 거부합니다. 자유 문장의 개인정보를 모두 찾지는 못합니다. | `Clean`, `Store.cleanText`, `HasSecret` | `TestCrossPlatformCollectionAndPrivacy`, `TestFilterKeepsGameWordsAndRemovesCredentials`, `TestConfiguredSecretsStayOutOfIntakeCommandsAndPolls` |
| S2 | 처리 전 입력과 설정은 암호화해 저장합니다. | `Vault.Seal` | `TestCrossPlatformCollectionAndPrivacy`, `TestLoopbackAndSavedSettings` |
| S3 | 에이전트 CLI와 생성한 코드는 네트워크가 없는 컨테이너에서만 실행합니다. | `SandboxArgs`, `Docker.Execute` | `TestNetworklessWorkspace`† |
| S4 | AI 키는 해당 제공자에게만 보내고 컨테이너에 넣지 않습니다. | `Docker.forward` | `TestKeysReachOnlyTheirOwnService`, `TestCLIProxyAuthBoundary`† |

### 운영

| 번호 | 지켜야 할 동작 | 코드 | 테스트 |
| --- | --- | --- | --- |
| O1 | 끝난 작업 기록은 새 작업이 끝났을 때만 동기화합니다. 받는 쪽에 기록이 없으면 전체를 다시 보냅니다. | `App.cloudBody`, `cloud/dashboard.ts` | `TestEndedJobsAreSentOnlyWhenTheyChange`, `cloud/runtime.test.mts` |
| O2 | 90초 동안 신호가 없으면 감시 Worker가 알리고, 복구되면 다시 알립니다. | `cloud/policy.ts` | `cloud/policy.test.mts`, `cloud/runtime.test.mts` |
| O3 | 이미지 준비가 오래 걸려도 설정 저장과 동기화를 막지 않습니다. | `App.tools`, `App.writes` | `TestSlowSetupBlocksNeitherSettingsNorHeartbeat` |
| O4 | 데이터 구조는 시작할 때 모두 바꾸거나 전혀 바꾸지 않습니다. 더 새로운 데이터는 열지 않습니다. | `Store.upgrade` | `TestEarlierDataMatchesANewInstall`, `TestUpgradesApplyOnceAndTogether`, `TestNewerDataIsLeftAlone` |
| O5 | Cloudflare 연결 장애를 로그인 실패로 알리지 않습니다. | `Wrangler.Accounts` | `TestCloudAccountCheck`, `TestSetupBlamesTheConnectionNotTheLogin` |

## 알려진 한계

- 배포 도중 꺼진 게임을 재시작 후 약 1시간 동안 되돌리지 못하면 기다리던 작업을 시작합니다. 그 작업이 배포 전에 끝나면 공개된 버전이 기록과 다를 수 있습니다.
- 서버가 켜진 상태에서 되돌리기에 실패하면 `rollback` 오류로 알리고 다시 시도하지 않습니다.

<a id="english"></a>

## English

This page lists the behavior that code changes must preserve, with the code and tests behind each rule. The diagrams and tables use the state names, functions and test names from the source. Update the page and the tests together.

- **Roles.** The host administrator installs Git, Docker and, for Cloudflare, Wrangler on the server computer. ACOGB runs those tools itself. Room owners, participants and dashboard members install nothing.
- **Structure.** `internal/core` imports no other internal package. Integrations implement its interfaces and `internal/app` connects them. The arrows in the first diagram show code dependencies.
- **Input.** Only messages written after opting in are collected. They are filtered and encrypted before storage. Withdrawal and unlinking delete unprocessed input at once. A finished job deletes its input whether it succeeded or failed.
- **Jobs.** Each game runs one job at a time. Collection windows that pass meanwhile become one follow-up job. A withdrawal, unlinked chat, disabled collection setting or paused game stops the model call and the vote, discards the result and queues the remaining input. Docker faults and shutdowns also queue the job again. A rule edit lets the job continue but requires a new review. The time limit ends the model call and fails the job.
- **Votes.** All questions in a job share 180 seconds. The last vote per account counts. The recommendation wins ties it is part of, silence and failed delivery to every chat.
- **Releases.** `Store.Seal` is the point of no return. Changes before it stop the job or force another review. Changes after it are stored immediately and apply to the next version. A version is recorded as live only after its health check. Otherwise the previous version is restored. A failed first release on Workers is deleted, because there is nothing to restore. If the host stops during a release, the next start puts the recorded version back before that game's jobs continue. Restoring an earlier version by hand accepts only released versions and repeats the tests and review with current rules.
- **Access.** Remote requests cannot change models, hosting or credentials. Redelivered requests apply once.

Tests marked † need `ACOGB_CONTAINER_TEST=1`. Tests marked ‡ need `ACOGB_WORKER_TEST=1`.

**Known limits.** If a release cut off by a stopped host cannot be repaired within about an hour, the waiting job starts anyway. If that job ends before deploying, the public version can differ from the recorded one. A rollback that fails while the host is running is reported as `rollback` and not retried.
