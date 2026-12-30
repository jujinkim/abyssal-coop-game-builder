package core

// DockerStatus is the only Docker diagnostic shared with a room. Command
// output can contain user names, registry URLs, image names and socket paths.
type DockerStatus string

const (
	DockerReady         DockerStatus = "ok"
	DockerMissing       DockerStatus = "docker-missing"
	DockerOffline       DockerStatus = "docker-offline"
	DockerDenied        DockerStatus = "docker-denied"
	DockerTimeout       DockerStatus = "docker-timeout"
	DockerPlatform      DockerStatus = "docker-platform"
	DockerError         DockerStatus = "docker-error"
	RunnerMissing       DockerStatus = "runner-missing"
	CustomRunnerMissing DockerStatus = "custom-runner-missing"
)

func (s DockerStatus) Blocked() bool { return s != "" && s != DockerReady }

func (s DockerStatus) Advice(lang string) string {
	switch s {
	case DockerMissing:
		return Local(lang, "서버에서 Docker를 찾을 수 없습니다. Docker를 설치하거나 PATH를 확인한 뒤 심연빌더를 다시 시작하세요. https://docs.docker.com/get-docker/", "Docker was not found on the host. Install Docker or check PATH, then restart ACOGB. https://docs.docker.com/get-docker/")
	case DockerOffline:
		return Local(lang, "Docker에 연결할 수 없습니다. 서버에서 Docker Desktop 또는 Docker Engine을 시작한 뒤 docker info로 연결을 확인하세요.", "Cannot reach Docker. Start Docker Desktop or Docker Engine on the host and check the connection with docker info.")
	case DockerDenied:
		return Local(lang, "Docker 접근이 거부됐습니다. 심연빌더 실행 계정의 Docker 사용 권한을 확인한 뒤 같은 계정에서 docker info를 실행하세요.", "Docker access denied. Check the ACOGB service account’s Docker permissions and run docker info as that account.")
	case DockerTimeout:
		return Local(lang, "Docker 응답 시간이 초과됐습니다. 서버에서 Docker 시작이 끝났는지, docker info가 응답하는지 확인하세요.", "Docker timed out. Wait for Docker to finish starting on the host and verify that docker info responds.")
	case DockerPlatform:
		return Local(lang, "Linux 컨테이너가 필요합니다. Docker를 Linux 컨테이너 모드로 전환하고 Linux용 실행 이미지를 준비하세요.", "Linux containers are required. Switch Docker to Linux containers and prepare a Linux runner image.")
	case RunnerMissing:
		return Local(lang, "게임 개발용 Docker 이미지가 없습니다. 서버에서 실행 이미지 준비를 누르거나 acogb prepare를 실행하세요.", "The Docker runner image is missing. On the host, choose Prepare runner or run acogb prepare.")
	case CustomRunnerMissing:
		return Local(lang, "지정한 Docker 이미지가 없습니다. 서버 설정 → AI 에이전트에서 이미지 이름과 태그를 확인하고 서버에 준비하세요.", "The custom Docker image is missing. Verify its name and tag under Server setup → AI agents and make it available on the host.")
	case DockerReady, "":
		return ""
	default:
		return Local(lang, "Docker 실행 환경을 확인할 수 없습니다. 서버에서 docker info와 docker image ls를 확인한 뒤 다시 검사하세요.", "Cannot check the Docker runner. Check docker info and docker image ls on the host, then retry.")
	}
}

func (s DockerStatus) Alert(lang string) string {
	if !s.Blocked() {
		return ""
	}
	return Local(lang, "⚠️ 게임 개발 대기 · Docker\n", "⚠️ Game development on hold · Docker\n") +
		Local(lang, "AI 작업과 게임 테스트를 격리하려면 Docker가 필요합니다. 참여한 분들의 대화는 계속 모읍니다. 복구되면 대기 작업을 자동으로 재개합니다.\n서버 관리자 · ", "Docker is required to isolate AI tasks and game tests. Opted-in messages are still collected. Queued work resumes automatically after recovery.\nHost administrator · ") + s.Advice(lang)
}
