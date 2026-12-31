package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/app"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
	"gopkg.in/natefinch/lumberjack.v2"
)

var version = "dev"

// exitNewer tells the command that started a daemon why it refused to run.
const exitNewer = 3

type session struct{ Host, Token string }

func (s session) URL() string { return "http://" + s.Host + "/#key=" + s.Token }
func load(root string) (session, error) {
	var s session
	data, err := os.ReadFile(filepath.Join(root, "control.json"))
	if err != nil {
		return s, err
	}
	if json.Unmarshal(data, &s) != nil || !strings.HasPrefix(s.Host, "127.0.0.1:") || len(s.Token) != 64 {
		return s, core.ErrInvalid
	}
	h, _, e := net.SplitHostPort(s.Host)
	if e != nil || h != "127.0.0.1" {
		return s, core.ErrInvalid
	}
	return s, nil
}
func (s session) call(ctx context.Context, path string) error {
	check, end := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer end()
	if path == "shutdown" {
		return s.request(check, path, struct{}{}, nil)
	}
	return s.request(check, path, nil, nil)
}

// Use the running daemon's authenticated local API. The CLI never opens a
// second database writer or reads back saved credentials.
func (s session) request(ctx context.Context, path string, input, output any) error {
	method := "GET"
	var body io.Reader
	if input != nil {
		method = "POST"
		data, err := json.Marshal(input)
		if err != nil {
			return core.ErrInvalid
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+s.Host+"/api/"+path, body)
	if err != nil {
		return core.ErrInvalid
	}
	req.AddCookie(&http.Cookie{Name: "acogb", Value: s.Token})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+s.Host)
	client := http.Client{Timeout: 13 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return core.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		for _, kind := range []error{core.ErrAuth, core.ErrInvalid, core.ErrExpired, core.ErrChanged, core.ErrSource, core.ErrSandbox, core.ErrUnavailable, core.ErrDeploy, core.ErrWrangler} {
			if e.Error == core.Code(kind) {
				return kind
			}
		}
		return core.ErrDenied
	}
	if output == nil {
		_, err = io.Copy(io.Discard, resp.Body)
	} else {
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(output)
	}
	if err != nil {
		return core.ErrUnavailable
	}
	return nil
}
func browser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Run()
}
func serve(ctx context.Context, root string) error {
	lock := flock.New(filepath.Join(root, "daemon.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	defer lock.Unlock()
	logs := &lumberjack.Logger{Filename: filepath.Join(root, "daemon.log"), MaxSize: 4, MaxBackups: 3, MaxAge: 7, Compress: true, LocalTime: true}
	defer logs.Close()
	log.SetOutput(logs)
	a, err := app.Open(root)
	if err != nil {
		log.Printf("start failed: %s", core.Code(err))
		return err
	}
	defer a.Store.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	var buf [32]byte
	rand.Read(buf[:])
	info := session{Host: ln.Addr().String(), Token: hex.EncodeToString(buf[:])}
	control := filepath.Join(root, "control.json")
	data, _ := json.Marshal(info)
	if err = os.WriteFile(control, data, 0600); err != nil {
		return err
	}
	defer os.Remove(control)
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: &app.Local{App: a, Host: info.Host, Token: info.Token, Shutdown: cancel}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	log.Printf("ACOGB %s started", version)
	jobs := make(chan error, 1)
	go func() { jobs <- a.Run(life); cancel() }()
	go func() {
		if e := server.Serve(ln); e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Print("console failed")
			cancel()
		}
	}()
	<-life.Done()
	shutdown, end := context.WithTimeout(context.Background(), 15*time.Second)
	defer end()
	_ = server.Shutdown(shutdown)
	err = <-jobs
	log.Print("stopped")
	return err
}
func ensureDaemon(ctx context.Context, root string) (session, error) {
	s, err := load(root)
	if err != nil || s.call(ctx, "config") != nil {
		exe, err := os.Executable()
		if err != nil {
			return session{}, err
		}
		cmd := exec.Command(exe, "--data", root, "serve")
		detach(cmd)
		if err = cmd.Start(); err != nil {
			return session{}, err
		}
		stopped := make(chan error, 1)
		go func() { stopped <- cmd.Wait() }()
		deadline := time.Now().Add(25 * time.Second)
		for {
			s, err = load(root)
			if err == nil && s.call(ctx, "config") == nil {
				break
			}
			if time.Now().After(deadline) {
				return session{}, core.ErrUnavailable
			}
			select {
			case <-ctx.Done():
				return session{}, ctx.Err()
			case err := <-stopped:
				// Without an error, another daemon holds the lock and is starting.
				var exit *exec.ExitError
				if errors.As(err, &exit) && exit.ExitCode() == exitNewer {
					return session{}, core.ErrNewer
				}
				if err != nil {
					return session{}, core.ErrUnavailable
				}
			case <-time.After(160 * time.Millisecond):
			}
		}
	}
	return s, nil
}
func openUI(ctx context.Context, root string, printOnly bool) error {
	s, err := ensureDaemon(ctx, root)
	if err != nil {
		return err
	}
	if printOnly || browser(s.URL()) != nil {
		fmt.Println(s.URL())
	}
	return nil
}

func (s session) runner(ctx context.Context, prepare bool) error {
	var info struct {
		Status   core.DockerStatus
		Language string
	}
	if err := s.request(ctx, "docker", nil, &info); err != nil {
		return err
	}
	if prepare && info.Status == core.RunnerMissing {
		fmt.Println(core.Local(info.Language, "Docker 실행 이미지 준비 중…", "Preparing the Docker runner…"))
		if err := s.request(ctx, "prepare", struct{}{}, nil); err != nil {
			fmt.Fprintln(os.Stderr, core.Local(info.Language, "서버의 인터넷 연결과 디스크 여유 공간을 확인하고 다시 시도하세요.", "Check the host’s network connection and free disk space, then retry."))
			return err
		}
		info.Status = core.DockerReady
	}
	if info.Status == core.DockerReady {
		fmt.Println(core.Local(info.Language, "Docker · 실행 환경 준비 완료", "Docker · Runner ready"))
		return nil
	}
	fmt.Println(info.Status.Advice(info.Language))
	if prepare {
		return core.ErrSandbox
	}
	return nil
}

func run() error {
	home, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := flag.String("data", filepath.Join(home, "ACOGB"), "private state directory")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "acogb [--data DIR] [init | setup | bridge | prepare | open | url | serve | stop | status | service install|remove|status | version]\nacogb init --help    CLI 초기 설정 / Set up from a terminal\nacogb bridge --help  외부 봇 연결 / Connect an external bot\nacogb prepare        Docker 실행 이미지 준비 / Prepare the Docker runner")
	}
	flag.Parse()
	if flag.Arg(0) == "version" {
		fmt.Println(version)
		return nil
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	ctx, end := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer end()
	switch flag.Arg(0) {
	case "bridge":
		return runBridge(ctx, root, flag.Args()[1:])
	case "init", "setup":
		return runSetup(ctx, root, flag.Args()[1:])
	case "serve":
		return serve(ctx, root)
	case "service":
		return app.Service(ctx, root, flag.Arg(1))
	case "prepare":
		s, err := ensureDaemon(ctx, root)
		if err != nil {
			return err
		}
		return s.runner(ctx, true)
	case "stop", "status":
		s, err := load(root)
		if err != nil {
			return core.ErrUnavailable
		}
		if flag.Arg(0) == "stop" {
			return s.call(ctx, "shutdown")
		}
		if err = s.call(ctx, "config"); err != nil {
			return err
		}
		fmt.Println("ACOGB running on " + s.Host)
		return s.runner(ctx, false)
	case "", "open", "url":
		return openUI(ctx, root, flag.Arg(0) == "url")
	default:
		flag.Usage()
		return core.ErrInvalid
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ACOGB:", core.Code(err))
		if errors.Is(err, core.ErrNewer) {
			fmt.Fprintln(os.Stderr, "더 새로운 버전에서 사용한 데이터입니다. 최신 버전을 설치하세요. / A newer version has used this data. Install the latest version.")
			os.Exit(exitNewer)
		}
		os.Exit(1)
	}
}
