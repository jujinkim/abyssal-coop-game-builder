package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/agent"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/ship"
	"golang.org/x/term"
)

type setupConfig struct {
	Settings   app.Settings    `json:"settings"`
	Configured map[string]bool `json:"configured"`
	Handoff    string          `json:"handoff"`
}

type setupWizard struct {
	ctx      context.Context
	request  func(context.Context, string, any, any) error
	read     func(bool) (string, error)
	out      io.Writer
	localURL string
	lang     string
	start    string
	cfg      setupConfig
	poll     time.Duration
}

var continueLocal = errors.New("continue setup locally")

func runSetup(ctx context.Context, root string, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	lang := fs.String("lang", "", "ko | en")
	start := fs.String("start", "", "room | game · CLI에서 방만 초기화하거나 게임까지 생성 / Start a room or game in the terminal")
	local := fs.Bool("local", false, "로컬 화면에서 계속 / Continue in the local web console")
	cancel := fs.Bool("cancel", false, "대기 중인 이관 취소 / Cancel a pending handoff")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "acogb [--data DIR] init|setup [--lang ko|en] [--start room|game | --local | --cancel]")
		fmt.Fprintln(os.Stderr, "기본값은 Cloudflare 대시보드입니다. 비밀값은 터미널에서 입력하세요.")
		fmt.Fprintln(os.Stderr, "The default target is the Cloudflare dashboard. Enter credentials at the prompts.")
		fmt.Fprintln(os.Stderr, "외부 봇만으로 시작 / Start with a custom bot only: acogb bridge init ROOM_NAME ALIAS NEW_FILE.json [GAME_NAME]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return core.ErrInvalid
	}
	if fs.NArg() != 0 || *local && *cancel || *lang != "" && *lang != "ko" && *lang != "en" ||
		*start != "" && (*local || *cancel || *start != "room" && *start != "game") {
		fs.Usage()
		return core.ErrInvalid
	}
	s, err := ensureDaemon(ctx, root)
	if err != nil {
		return err
	}
	var version struct{ Handoff *string }
	if err = s.request(ctx, "config", nil, &version); err != nil {
		return err
	}
	if version.Handoff == nil {
		fmt.Fprintln(os.Stderr, "기존 데몬을 종료하고 새 실행 파일로 시작하세요. / Stop the older daemon and restart with this binary.")
		return core.ErrUnavailable
	}
	w := setupWizard{ctx: ctx, request: s.request, out: os.Stdout, lang: *lang, start: *start, poll: 1500 * time.Millisecond}
	w.read = terminalReader(ctx, os.Stdin, os.Stdout)
	if term.IsTerminal(int(os.Stdout.Fd())) {
		w.localURL = s.URL()
	}
	return w.run(*local, *cancel)
}

// Credential input never appears in flags, process arguments or prompts.
// Restore the terminal even if Ctrl+C interrupts a password read.
func terminalReader(ctx context.Context, in *os.File, out io.Writer) func(bool) (string, error) {
	fd := int(in.Fd())
	tty := term.IsTerminal(fd)
	reader := bufio.NewReader(in)
	type line struct {
		value string
		err   error
	}
	return func(secret bool) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		hidden := secret && tty
		if hidden {
			state, err := term.GetState(fd)
			if err != nil {
				return "", core.ErrUnavailable
			}
			defer term.Restore(fd, state)
			defer fmt.Fprintln(out)
		}
		result := make(chan line, 1)
		go func() {
			if hidden {
				value, err := term.ReadPassword(fd)
				result <- line{string(value), err}
				clear(value)
			} else {
				data, err := reader.ReadString('\n')
				if errors.Is(err, io.EOF) && data != "" {
					err = nil
				}
				result <- line{data, err}
			}
		}()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case v := <-result:
			if v.err != nil {
				return "", context.Canceled
			}
			return strings.TrimSpace(v.value), nil
		}
	}
}

func (w *setupWizard) text(ko, en string) string { return core.Local(w.lang, ko, en) }
func (w *setupWizard) say(ko, en string)         { fmt.Fprintln(w.out, w.text(ko, en)) }
func (w *setupWizard) ask(label string, hidden bool) (string, error) {
	fmt.Fprint(w.out, label+" > ")
	value, err := w.read(hidden)
	if err != nil {
		return "", err
	}
	if value == ":local" {
		return "", continueLocal
	}
	return value, nil
}
func (w *setupWizard) confirm(ko, en string) error {
	value, err := w.ask(w.text(ko, en)+" [y/N]", false)
	if err != nil {
		return err
	}
	switch strings.ToLower(value) {
	case "y", "yes", "예", "네":
		return nil
	}
	return context.Canceled
}
func (w *setupWizard) choice(prompt string, options []string, preferred int) (int, error) {
	for {
		v, err := w.ask(fmt.Sprintf("%s [%d]", prompt, preferred+1), false)
		if err != nil {
			return 0, err
		}
		if v == "" {
			return preferred, nil
		}
		for i, option := range options {
			if v == strconv.Itoa(i+1) || strings.EqualFold(option, v) {
				return i, nil
			}
		}
		w.say("목록에서 번호를 선택하세요.", "Choose a number from the list.")
	}
}
func (w *setupWizard) get(path string, value any) error { return w.request(w.ctx, path, nil, value) }
func (w *setupWizard) post(path string, body, out any) error {
	if body == nil {
		body = struct{}{}
	}
	return w.request(w.ctx, path, body, out)
}
func (w *setupWizard) save(step int, key, secret string) error {
	w.cfg.Settings.Step = step
	values := map[string]string{}
	if secret != "" {
		values[key] = secret
	}
	var cfg setupConfig
	if err := w.post("config", map[string]any{"settings": w.cfg.Settings, "secrets": values}, &cfg); err != nil {
		return err
	}
	w.cfg = cfg
	return nil
}
func (w *setupWizard) credential(step int, key, label string) error {
	if w.cfg.Configured[key] {
		label += w.text(" [저장됨 · Enter로 유지]", " [saved · Enter to keep]")
	}
	v, err := w.ask(label, true)
	if err != nil {
		return err
	}
	if v == "" && !w.cfg.Configured[key] {
		return continueLocal
	}
	return w.save(step, key, v)
}
func (w *setupWizard) local() {
	w.say("로컬 관리 화면에서 이어서 설정하세요. 접속 주소에 관리자 키가 포함되므로 공유하지 마세요.", "Continue in the local console. Keep its URL private because it includes an administrator key.")
	if w.localURL != "" {
		fmt.Fprintln(w.out, w.localURL)
	} else {
		w.say("같은 데이터 폴더로 acogb url을 실행하세요.", "Run acogb url with the same data directory.")
	}
}

func (w *setupWizard) run(local, cancel bool) error {
	if err := w.get("config", &w.cfg); err != nil {
		return err
	}
	if w.lang == "" {
		w.lang = w.cfg.Settings.Language
	}
	w.say("심연빌더 · CLI 초기 설정", "ACOGB · Terminal setup")
	if cancel {
		if w.cfg.Handoff == "" {
			return core.ErrDenied
		}
		if err := w.post("handoff/cancel", nil, nil); err != nil {
			return err
		}
		w.say("이관을 취소했습니다. 저장된 키와 Cloudflare 자원은 유지됩니다.", "Handoff cancelled. Saved keys and Cloudflare resources are unchanged.")
		return nil
	}
	if w.cfg.Settings.Enabled {
		w.say("이미 실행 중입니다. 기존 설정을 유지합니다.", "Already running. Configuration unchanged.")
		if !local && w.cfg.Settings.Dashboard != "" {
			fmt.Fprintln(w.out, w.cfg.Settings.Dashboard)
		} else {
			w.local()
		}
		return nil
	}
	if w.cfg.Handoff != "" {
		if local {
			w.local()
			return nil
		}
		if w.start != "" {
			w.say("이관이 이미 진행 중입니다. 대시보드에서 시작 방식을 선택하세요.", "A handoff is already pending. Select the start mode on the dashboard.")
		}
		return w.dashboard(w.cfg.Handoff)
	}
	var state struct{ Rooms []core.Room }
	if err := w.get("state", &state); err != nil {
		return err
	}
	if len(state.Rooms) > 0 {
		w.say("저장된 방이 있어 기존 설정 화면으로 연결합니다.", "Existing rooms found. Continue with the saved setup.")
		w.local()
		return nil
	}
	w.say("비밀값은 터미널에서 숨겨집니다. 어느 단계에서든 :local을 입력하면 로컬 화면으로 이어집니다.", "Credentials are hidden in the terminal. Enter :local at any prompt to switch to the local console.")
	if local {
		w.say("AI와 봇 인증 후 로컬 설정을 이어갑니다.", "Verify the agent and bot, then continue locally.")
	} else if w.start != "" {
		w.say("인증과 채널 연결 후 터미널에서 시작합니다. 추가 설정은 대시보드에서 변경할 수 있습니다.", "Finish setup in this terminal, then manage the room on the dashboard.")
	} else {
		w.say("인증과 채널 연결만 진행합니다. Cloudflare 대시보드에서 방만 초기화하거나 게임도 바로 만들 수 있습니다.", "Set up credentials and link one chat here. Choose room-only setup or create a game in the Cloudflare dashboard.")
	}
	err := w.setup(local)
	if errors.Is(err, continueLocal) {
		w.local()
		return nil
	}
	if err != nil {
		w.say("저장한 단계는 유지됩니다. 다시 시작하려면 acogb setup을 실행하세요.", "Saved progress is kept. Run acogb setup to resume.")
	}
	return err
}
func (w *setupWizard) runnerWarning(status core.DockerStatus) {
	fmt.Fprintln(w.out, "⚠ "+status.Advice(w.lang))
	w.say("방 연결과 대화 수집은 진행할 수 있습니다. 게임 개발은 Docker가 준비될 때까지 대기합니다.", "You can connect the chat and collect messages. Game development will wait for Docker.")
}

func (w *setupWizard) setup(local bool) error {
	w.cfg.Settings.Language = w.lang
	var env struct {
		Git, Docker, Engine, Runner, Wrangler bool
		DockerStatus                          core.DockerStatus
	}
	if err := w.get("environment", &env); err != nil {
		return err
	}
	if !env.Engine || env.DockerStatus == core.CustomRunnerMissing {
		if env.DockerStatus == "" {
			env.DockerStatus = core.DockerMissing
			if env.Docker {
				env.DockerStatus = core.DockerOffline
			}
		}
		w.runnerWarning(env.DockerStatus)
	}
	if !env.Git || !env.Wrangler {
		if !env.Git {
			w.say("Git 설치 필요 · https://git-scm.com/downloads", "Install Git · https://git-scm.com/downloads")
		}
		if !env.Wrangler {
			w.say("Wrangler 설치 필요 · npm install -g wrangler@4.177.0", "Install Wrangler · npm install -g wrangler@4.177.0")
		}
		if !local {
			w.say("설치 후 데몬을 재시작하세요. 로컬 설정은 acogb setup --local로 가능합니다.", "Restart the daemon after installation. Use acogb setup --local to continue locally.")
			return core.ErrUnavailable
		}
	}
	if err := w.save(1, "", ""); err != nil {
		return err
	}
	names := agent.Names()
	var labels []string
	for i, p := range agent.Providers {
		labels = append(labels, fmt.Sprintf("%d %s", i+1, p.Label))
	}
	i, err := w.choice(w.text("AI · ", "Agent · ")+strings.Join(labels, "  "), names, max(0, slices.Index(names, w.cfg.Settings.Default.Provider)))
	if err != nil {
		return err
	}
	if w.cfg.Settings.Default.Provider != names[i] {
		w.cfg.Settings.Default = core.AgentSettings{Provider: names[i]}
	}
	if err = w.credential(1, names[i], agent.Providers[i].KeyLabel); err != nil {
		return err
	}
	w.say("API 인증 확인 중…", "Checking API access…")
	if err = w.post("agent", map[string]string{"name": names[i]}, nil); err != nil {
		w.say("AI 키와 모델 목록 조회 권한을 확인하세요.", "Check the API key and model-list access.")
		return err
	}
	if env.Engine && !env.Runner && env.DockerStatus != core.CustomRunnerMissing {
		w.say("Docker 실행 이미지 준비 중…", "Preparing the Docker runner…")
		if err = w.post("prepare", nil, nil); err != nil {
			if !errors.Is(err, core.ErrSandbox) {
				return err
			}
			w.say("이미지 준비에 실패했습니다. 서버의 인터넷 연결과 디스크 여유 공간을 확인하세요.", "Runner preparation failed. Check the host’s network connection and free disk space.")
			w.runnerWarning(core.RunnerMissing)
		}
	}
	if err = w.save(2, "", ""); err != nil {
		return err
	}
	preferred := 0
	if !w.cfg.Configured["discord"] && w.cfg.Configured["telegram"] {
		preferred = 1
	}
	platforms := []string{core.Discord, core.Telegram}
	i, err = w.choice(w.text("채팅 · 1 Discord  2 Telegram", "Chat · 1 Discord  2 Telegram"), platforms, preferred)
	if err != nil {
		return err
	}
	platform := platforms[i]
	if platform == core.Discord {
		w.say("Discord Developer Portal → Bot → Message Content Intent를 켜세요.", "Discord Developer Portal → Bot → enable Message Content Intent.")
	} else {
		w.say("BotFather의 전용 봇을 그룹 관리자로 추가하세요.", "Add a dedicated BotFather bot as a group administrator.")
	}
	if err = w.credential(2, platform, w.text("봇 토큰", "Bot token")); err != nil {
		return err
	}
	info, err := w.verifyLink(core.Link{Platform: platform})
	if err != nil {
		return err
	}
	if platform == core.Discord {
		w.cfg.Settings.DiscordClient = info.ID
	}
	w.say("봇 초대 링크", "Bot invite link")
	fmt.Fprintln(w.out, info.Invite)
	if platform == core.Discord {
		w.say("이 링크로 기존 서버에 초대하세요. 비공개 채널은 봇에 채널 보기와 메시지 보내기를 허용하세요.", "Invite the bot to an existing server. Grant View Channel and Send Messages in the private channel.")
	}
	if err = w.save(3, "", ""); err != nil {
		return err
	}
	if local {
		return continueLocal
	}
	if err = w.hosting(platform); err != nil {
		return err
	}
	if err = w.pair(platform); err != nil {
		return err
	}
	return w.dashboard(platform)
}

type botInfo struct{ ID, Invite string }

func (w *setupWizard) verifyLink(link core.Link) (botInfo, error) {
	var info botInfo
	err := w.post("link", link, &info)
	if err != nil || info.ID == "" || info.Invite == "" {
		w.say("봇 토큰과 채널 접근·전송 권한을 확인하세요.", "Check the bot token and channel access and send permissions.")
		if err == nil {
			err = core.ErrInvalid
		}
	}
	return info, err
}

func (w *setupWizard) hosting(platform string) error {
	var accounts []ship.Account
	w.say("Cloudflare 계정 확인 중…", "Checking Cloudflare accounts…")
	// A new token does not help if the login was never judged.
	list := func() error {
		err := w.post("accounts", nil, &accounts)
		if errors.Is(err, core.ErrUnavailable) {
			w.say("Cloudflare에 연결하지 못했습니다. 인터넷 연결을 확인하고 다시 실행하세요.", "Could not reach Cloudflare. Check the internet connection and run this again.")
		}
		return err
	}
	err := list()
	if errors.Is(err, core.ErrUnavailable) || errors.Is(err, core.ErrWrangler) {
		return err
	}
	if err != nil || len(accounts) == 0 {
		w.say("Wrangler 인증이 필요합니다. 다른 터미널에서 wrangler login 후 Enter를 누르거나 API 토큰을 입력하세요.", "Sign in with wrangler login in another terminal and press Enter, or enter a Cloudflare API token.")
		token, err := w.ask("Cloudflare API token", true)
		if err != nil {
			return err
		}
		if token != "" {
			if err = w.save(3, "cloudflare", token); err != nil {
				return err
			}
		} else if w.cfg.Configured["cloudflare"] {
			w.say("저장된 토큰을 유지합니다. 삭제는 로컬 관리 화면에서 가능합니다.", "Keeping the stored token. Remove it in the local console to use Wrangler login.")
		}
		if err = list(); errors.Is(err, core.ErrUnavailable) {
			return err
		}
		if err != nil || len(accounts) == 0 {
			return core.ErrAuth
		}
	}
	selected := 0
	if len(accounts) > 1 {
		ids := make([]string, len(accounts))
		for i, account := range accounts {
			fmt.Fprintf(w.out, "%d  %q  %s\n", i+1, account.Name, account.ID)
			ids[i] = account.ID
			if account.ID == w.cfg.Settings.Account {
				selected = i
			}
		}
		var err error
		selected, err = w.choice(w.text("Cloudflare 계정", "Cloudflare account"), ids, selected)
		if err != nil {
			return err
		}
	}
	account := accounts[selected]
	fmt.Fprintf(w.out, "Cloudflare · %q (%s)\n", account.Name, account.ID)
	w.cfg.Settings.Account = account.ID
	if err := w.save(4, "", ""); err != nil {
		return err
	}
	if platform == core.Discord {
		w.say("Discord Developer Portal → 앱 → OAuth2 → Client Secret", "Discord Developer Portal → Application → OAuth2 → Client Secret")
	} else {
		w.say("BotFather → Bot Settings → Web Login에서 로그인 정보를 확인하세요.", "Find your login credentials in BotFather → Bot Settings → Web Login.")
		for {
			label := "Telegram Login Client ID"
			if id := w.cfg.Settings.TelegramClient; id != "" {
				label += " [" + id + "]"
			}
			id, err := w.ask(label, false)
			if err != nil {
				return err
			}
			if id == "" {
				id = w.cfg.Settings.TelegramClient
			}
			if core.ValidAccount(id) {
				w.cfg.Settings.TelegramClient = id
				break
			}
			w.say("숫자로 된 Client ID를 입력하세요.", "Enter a numeric Client ID.")
		}
	}
	if err := w.credential(4, platform+"Secret", "Client Secret"); err != nil {
		return err
	}
	w.say("이 계정에 대시보드·감시 Worker 2개와 D1을 생성 또는 갱신하고, 봇·로그인 비밀값을 Worker에 등록합니다. 사용료가 발생할 수 있습니다.", "Create or update two Workers and one D1 database, and register bot and login secrets on Cloudflare. Usage charges may apply.")
	if err := w.confirm("Cloudflare에 배포할까요?", "Deploy to Cloudflare?"); err != nil {
		return err
	}
	w.say("대시보드 배포 중…", "Deploying the dashboard…")
	var provision struct{ URL string }
	if err := w.post("provision", nil, &provision); err != nil {
		return err
	}
	if err := w.get("config", &w.cfg); err != nil {
		return err
	}
	if provision.URL == "" || provision.URL != w.cfg.Settings.Dashboard {
		return core.ErrDeploy
	}
	w.callback(platform)
	return w.save(5, "", "")
}

func (w *setupWizard) callback(platform string) {
	if platform == core.Discord {
		w.say("Discord Developer Portal → OAuth2 → Redirects → Add Redirect에 아래 주소를 등록하고 Save Changes를 누르세요.", "Add this URL in Discord Developer Portal → OAuth2 → Redirects → Add Redirect, then Save Changes.")
	} else {
		w.say("BotFather의 Web Login에 대시보드 주소와 아래 콜백 주소를 등록하세요.", "Register the dashboard origin and this callback URL for Web Login in BotFather.")
		fmt.Fprintln(w.out, w.cfg.Settings.Dashboard)
	}
	fmt.Fprintln(w.out, w.cfg.Settings.Dashboard+"/api/callback/"+platform)
}

func linkCommand(platform string) string {
	if platform == core.Telegram {
		return "/link"
	}
	return "!link"
}

func (w *setupWizard) name(ko, en string) (string, error) {
	for {
		v, err := w.ask(w.text(ko, en), false)
		if err != nil {
			return "", err
		}
		if core.ValidName(v) {
			return v, nil
		}
		w.say("이름은 1~48자로 입력하세요. 대괄호, 슬래시, 개인 정보는 제외하세요.", "Use 1–48 characters. Omit brackets, slashes and personal data.")
	}
}

func (w *setupWizard) pair(platform string) error {
	approved := platform == core.Telegram
	request := app.SetupRequest{Start: w.start, TelegramApproved: approved}
	if w.start != "" {
		var err error
		request.RoomName, err = w.name("방 이름", "Room name")
		if err != nil {
			return err
		}
		if w.start == "game" {
			request.GameName, err = w.name("첫 게임 이름", "First game name")
			if err != nil {
				return err
			}
			w.say("참여 후 첫 수집부터 게임을 개발해 공개합니다. AI와 호스팅 사용료가 발생할 수 있습니다.", "After opt-in and the first collection, development and public hosting begin. AI and hosting charges may apply.")
		} else {
			w.say("동의 후 보낸 텍스트만 암호화해 보관합니다. 20분당 1인 최근 10개, 각 500자까지입니다. 대시보드에서 기간을 선택할 때까지 개발은 대기합니다.", "Store opted-in text encrypted on the host, up to 10 messages per person every 20 minutes, 500 characters each. Select a range on the dashboard to start development.")
		}
	}
	if approved {
		if err := w.confirm("Telegram 그룹에서 대화 이용 조건과 참여자 동의를 확인했나요?", "Have you verified the Telegram group's permissions and participant consent?"); err != nil {
			return err
		}
	} else {
		if err := w.confirm("봇을 초대하고 콜백 주소를 저장했나요?", "Have you invited the bot and registered the callback URL?"); err != nil {
			return err
		}
	}
	var pair app.Pair
	if err := w.post("pair", map[string]string{"platform": platform}, &pair); err != nil {
		return err
	}
	if pair.Code == "" || pair.Platform != platform {
		return core.ErrInvalid
	}
	w.say("5분 안에 연결할 채널에서 직접 아래 명령을 보내세요. 보낸 계정이 초기 관리자가 됩니다.", "Send this command yourself in the target chat within 5 minutes. The sender becomes the first administrator.")
	fmt.Fprintf(w.out, "%s %s\n", linkCommand(platform), pair.Code)
	code := pair.Code
	for pair.Link == nil {
		if pair.Expires <= time.Now().Unix() {
			return core.ErrExpired
		}
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-time.After(w.poll):
		}
		pair = app.Pair{}
		if err := w.get("pair", &pair); err != nil {
			return err
		}
		if pair.Code != code || pair.Platform != platform {
			return core.ErrExpired
		}
	}
	if pair.Link.Platform != platform || pair.Link.Channel == "" {
		return core.ErrInvalid
	}
	if _, err := w.verifyLink(*pair.Link); err != nil {
		return err
	}
	if pair.Link.Guild != "" {
		fmt.Fprintln(w.out, "Discord · Server ID", pair.Link.Guild)
	}
	fmt.Fprintln(w.out, w.text("채널 ID", "Channel ID"), pair.Link.Channel)
	ko, en := "이 채널과 명령을 보낸 계정으로 대시보드 설정을 이어갈까요?", "Continue dashboard setup with this chat and the account that sent the command?"
	if w.start != "" {
		ko, en = "명령을 보낸 계정을 관리자로 지정하고 이 채널에서 수집을 시작할까요?", "Grant administrator access to the sender and start opt-in collection in this chat?"
	}
	if err := w.confirm(ko, en); err != nil {
		return err
	}
	request.Code = code
	return w.post("handoff", request, nil)
}

func (w *setupWizard) dashboard(platform string) error {
	if w.cfg.Handoff != "" {
		w.callback(platform)
	}
	w.say("대시보드 동기화 중…", "Syncing with the dashboard…")
	var state struct {
		LastSync int64
		Online   bool
	}
	for i := 0; i < 8; i++ {
		if err := w.get("state", &state); err != nil {
			return err
		}
		if time.Since(time.Unix(state.LastSync, 0)) < 90*time.Second {
			break
		}
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-time.After(w.poll):
		}
	}
	if time.Since(time.Unix(state.LastSync, 0)) >= 90*time.Second {
		w.say("첫 동기화 대기 중입니다. 서버를 켜 두고 잠시 후 acogb setup으로 다시 확인하세요.", "Waiting for the first sync. Keep the host running and retry acogb setup shortly.")
	}
	w.say("대시보드", "Dashboard")
	fmt.Fprintln(w.out, w.cfg.Settings.Dashboard)
	if state.Online {
		cmd := strings.TrimSuffix(linkCommand(platform), "link") + "join"
		w.say("연결한 채널에서 참여 안내 명령을 보내세요. 참여한 뒤 보낸 대화만 수집합니다.", "Send the opt-in command in the linked chat. Only messages after joining are collected.")
		fmt.Fprintln(w.out, cmd)
	} else {
		w.say("연결 명령을 보낸 계정으로 로그인하세요. ‘방만 초기화’를 선택하면 참여 후 대화를 모았다가 원하는 기간으로 게임을 시작할 수 있습니다.", "Sign in with the account that sent the link command. Choose room-only setup to collect opted-in messages and select a time range later.")
		w.say("이관 취소 · acogb setup --cancel", "Cancel handoff · acogb setup --cancel")
	}
	return nil
}
