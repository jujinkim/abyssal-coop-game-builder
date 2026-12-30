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
	method := "GET"
	if path == "shutdown" {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+s.Host+"/api/"+path, bytes.NewBufferString("{}"))
	if err != nil {
		return err
	}
	req.AddCookie(&http.Cookie{Name: "acogb", Value: s.Token})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+s.Host)
	client := http.Client{Timeout: 1500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return core.ErrDenied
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
func openUI(ctx context.Context, root string, printOnly bool) error {
	s, err := load(root)
	if err != nil || s.call(ctx, "config") != nil {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.Command(exe, "--data", root, "serve")
		detach(cmd)
		if err = cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		deadline := time.Now().Add(25 * time.Second)
		for {
			s, err = load(root)
			if err == nil && s.call(ctx, "config") == nil {
				break
			}
			if time.Now().After(deadline) {
				return core.ErrUnavailable
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(160 * time.Millisecond):
			}
		}
	}
	if printOnly || browser(s.URL()) != nil {
		fmt.Println(s.URL())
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
		fmt.Fprintln(os.Stderr, "acogb [--data DIR] [open | url | serve | stop | status | service install|remove|status | version]")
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
	case "serve":
		return serve(ctx, root)
	case "service":
		return app.Service(ctx, root, flag.Arg(1))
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
		return nil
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
		os.Exit(1)
	}
}
