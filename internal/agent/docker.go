// Package agent runs untrusted game work in disposable Linux containers.
// On macOS and Windows the same boundary is provided by Docker Desktop.
package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

//go:embed runtime/*
var Runtime embed.FS

func Image() string {
	h := sha256.New()
	files, _ := Runtime.ReadDir("runtime")
	for _, f := range files {
		data, _ := Runtime.ReadFile("runtime/" + f.Name())
		h.Write(data)
	}
	return fmt.Sprintf("acogb-runner:%x", h.Sum(nil)[:8])
}

type Docker struct {
	Instance string
	Keys     map[string]string
	Client   *http.Client
	// Custom images are local administrator choices for process plugins.
	CustomImage string
	backoff     time.Duration // first pause after a rate limit without Retry-After
}

func (d *Docker) Image() string {
	if d.CustomImage != "" {
		return d.CustomImage
	}
	return Image()
}
func (d *Docker) Prepare(ctx context.Context, root string) error {
	if d.CustomImage != "" {
		return d.Check(ctx)
	}
	dir, err := os.MkdirTemp(root, "runner-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	files, err := Runtime.ReadDir("runtime")
	if err != nil {
		return err
	}
	for _, f := range files {
		data, err := Runtime.ReadFile("runtime/" + f.Name())
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, f.Name()), data, 0600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "docker", "build", "--tag", Image(), ".")
	cmd.Dir = dir
	if cmd.Run() != nil {
		return core.ErrSandbox
	}
	return d.Check(ctx)
}
func (d *Docker) Check(ctx context.Context) error {
	if d.Status(ctx) != core.DockerReady {
		return core.ErrSandbox
	}
	return nil
}

// Status checks the local image first so a healthy host needs just one
// command. Never pull an image or return Docker's output to callers.
func (d *Docker) Status(ctx context.Context) core.DockerStatus {
	if !core.ValidID.MatchString(d.Instance) {
		return core.DockerError
	}
	path, err := exec.LookPath("docker")
	if err != nil {
		return core.DockerMissing
	}
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	run := func(args ...string) (string, string) {
		cmd := exec.CommandContext(probe, path, args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		if err == nil {
			return strings.TrimSpace(string(out)), ""
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// Output retains only a bounded prefix and suffix of stderr.
			return "", strings.ToLower(string(exit.Stderr))
		}
		return "", ""
	}
	platform, issue := run("image", "inspect", "--format", "{{.Os}}", d.Image())
	if platform == "linux" {
		return core.DockerReady
	}
	if platform != "" {
		return core.DockerPlatform
	}
	engine, info := run("info", "--format", "{{.OSType}}")
	if probe.Err() != nil {
		return core.DockerTimeout
	}
	for _, msg := range []string{issue, info} {
		if strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied") || strings.Contains(msg, "access denied") || strings.Contains(msg, "operation not permitted") {
			return core.DockerDenied
		}
	}
	if engine == "" {
		return core.DockerOffline
	}
	if engine != "linux" {
		return core.DockerPlatform
	}
	if !strings.Contains(issue, "no such image") && !strings.Contains(issue, "no such object") && !strings.Contains(issue, "not found") {
		return core.DockerError
	}
	if d.CustomImage != "" {
		return core.CustomRunnerMissing
	}
	return core.RunnerMissing
}
func (d *Docker) Cleanup(ctx context.Context) error {
	if !core.ValidID.MatchString(d.Instance) {
		return core.ErrSandbox
	}
	b, err := exec.CommandContext(ctx, "docker", "ps", "-aq", "--filter", "label=acogb.job="+d.Instance).Output()
	if err != nil {
		return core.ErrSandbox
	}
	if ids := strings.Fields(string(b)); len(ids) > 0 {
		return exec.CommandContext(ctx, "docker", append([]string{"rm", "-f"}, ids...)...).Run()
	}
	return nil
}
func SandboxArgs(dir, name, label string) []string {
	uid, gid := os.Getuid(), os.Getgid()
	if uid <= 0 || gid <= 0 {
		uid, gid = 1000, 1000
	}
	// If an image disappears after the probe, wait for local preparation.
	return []string{"run", "--pull=never", "--rm", "-i", "--init", "--name", name, "--label", label,
		"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--pids-limit=160", "--cpus=2", "--memory=1536m", "--memory-swap=1536m",
		"--ulimit", "nofile=1024:1024", "--ulimit", "fsize=268435456:268435456",
		"--log-driver=none", "--user", fmt.Sprintf("%d:%d", uid, gid),
		"--tmpfs", "/work:rw,exec,nosuid,nodev,size=256m,mode=1777",
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=256m,mode=1777",
		"--mount", "type=bind,src=" + dir + ",dst=/source,readonly"}
}

type frame struct {
	Kind   string `json:"kind"`
	Data   []byte `json:"data,omitempty"`
	ID     int    `json:"id,omitempty"`
	Code   int    `json:"code"`
	Name   string `json:"name,omitempty"`
	Route  string `json:"route,omitempty"`
	Status int    `json:"status,omitempty"`
	Type   string `json:"type,omitempty"`
	Beta   string `json:"beta,omitempty"`
}
type writer struct {
	mu      sync.Mutex
	encoder *json.Encoder
}

func (w *writer) send(v frame) error { w.mu.Lock(); defer w.mu.Unlock(); return w.encoder.Encode(v) }

// overloaded is Anthropic's status for a temporary lack of capacity.
const overloaded = 529

// limited reports how long to wait out a rate limit. The CLIs give up on these
// at once or within seconds, so the host retries them itself. An exhausted
// quota or a long lockout does not clear in time to save the job.
func limited(res *http.Response, wait time.Duration) (time.Duration, bool) {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if bytes.Contains(body, []byte("insufficient_quota")) {
		return 0, false
	}
	if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds >= 0 {
		wait = time.Duration(min(seconds, 3600)) * time.Second
	}
	return wait, wait <= 2*time.Minute
}

// busy hands other temporary failures to the CLI, which retries them itself.
// The provider's own message may name an account, so only the status is passed.
func (w *writer) busy(id, status int) error {
	for _, f := range []frame{
		{Kind: "head", ID: id, Status: status, Type: "application/json"},
		{Kind: "chunk", ID: id, Data: []byte(`{"type":"error","error":{"type":"api_error","message":"Temporarily unavailable"}}`)},
		{Kind: "end", ID: id},
	} {
		if w.send(f) != nil {
			return core.ErrAgent
		}
	}
	return nil
}
func (d *Docker) forward(ctx context.Context, provider string, f frame, w *writer) error {
	var origin string
	switch {
	case provider == "codex" && f.Route == "/v1/responses":
		origin = "https://api.openai.com"
	case provider == "claude" && (f.Route == "/v1/messages" || f.Route == "/v1/messages/count_tokens"):
		origin = "https://api.anthropic.com"
	default:
		return core.ErrDenied
	}
	if len(f.Data) > 12<<20 || !json.Valid(f.Data) || len(f.Beta) > 2048 || strings.ContainsAny(f.Beta, "\r\n") {
		return core.ErrDenied
	}
	key := d.Keys[provider]
	if key == "" {
		return core.ErrAuth
	}
	client := http.Client{Timeout: 10 * time.Minute}
	if d.Client != nil {
		client = *d.Client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	wait := d.backoff
	if wait <= 0 {
		wait = 5 * time.Second
	}
	var res *http.Response
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", origin+f.Route, bytes.NewReader(f.Data))
		if err != nil {
			return core.ErrAgent
		}
		req.Header.Set("Content-Type", "application/json")
		if provider == "codex" {
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Accept", "text/event-stream")
		} else {
			req.Header.Set("x-api-key", key)
			req.Header.Set("anthropic-version", "2023-06-01")
			if f.Beta != "" {
				req.Header.Set("anthropic-beta", f.Beta)
			}
		}
		res, err = client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return core.ErrAgent
			}
			return w.busy(f.ID, http.StatusServiceUnavailable)
		}
		if res.StatusCode != http.StatusTooManyRequests && res.StatusCode != overloaded {
			break
		}
		delay, ok := limited(res, wait<<attempt)
		if !ok || attempt == 4 {
			return core.ErrAgent
		}
		select {
		case <-ctx.Done():
			return core.ErrAgent
		case <-time.After(delay):
		}
	}
	defer res.Body.Close()
	switch code := res.StatusCode; {
	case code == 401 || code == 403:
		return core.ErrAuth
	case code == http.StatusRequestTimeout || code >= 500 && code < 600:
		return w.busy(f.ID, code)
	case code < 200 || code >= 300:
		return core.ErrAgent
	}
	typ := "application/json"
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		typ = "text/event-stream"
	}
	if err := w.send(frame{Kind: "head", ID: f.ID, Status: res.StatusCode, Type: typ}); err != nil {
		return core.ErrAgent
	}
	buf := make([]byte, 32<<10)
	for {
		n, e := res.Body.Read(buf)
		if n > 0 {
			if err := w.send(frame{Kind: "chunk", ID: f.ID, Data: buf[:n]}); err != nil {
				return core.ErrAgent
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			if ctx.Err() != nil {
				return core.ErrAgent
			}
			// Drop the CLI's connection as well. Ending the response normally
			// would present a truncated answer as a complete one.
			return w.send(frame{Kind: "abort", ID: f.ID})
		}
	}
	return w.send(frame{Kind: "end", ID: f.ID})
}
func (d *Docker) Execute(ctx context.Context, p core.Process, output io.Writer) error {
	if !core.ValidID.MatchString(d.Instance) || !filepath.IsAbs(p.Dir) || strings.Contains(p.Dir, ",") {
		return core.ErrSandbox
	}
	if err := core.Inspect(p.Dir, nil, false); err != nil {
		return err
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	name := "acogb-job-" + core.ID()
	args := SandboxArgs(p.Dir, name, "acogb.job="+d.Instance)
	cmd := exec.CommandContext(run, "docker", append(args, d.Image())...)
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return core.ErrSandbox
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return core.ErrSandbox
	}
	if err = cmd.Start(); err != nil {
		return core.ErrSandbox
	}
	waited := false
	var workers sync.WaitGroup
	defer func() {
		cancel()
		stdin.Close()
		if !waited {
			_ = cmd.Wait()
		}
		workers.Wait()
		if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			stop, end := context.WithTimeout(context.Background(), 8*time.Second)
			defer end()
			_ = exec.CommandContext(stop, "docker", "rm", "-f", name).Run()
		}
	}()
	w := &writer{encoder: json.NewEncoder(stdin)}
	if err = w.encoder.Encode(map[string]any{"program": p.Program, "args": p.Args, "input": p.Input, "provider": p.Provider, "readOnly": p.ReadOnly}); err != nil {
		return core.ErrSandbox
	}
	scratch, err := os.MkdirTemp(filepath.Dir(p.Dir), "incoming-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 36<<20)
	done := false
	total, files, printed, calls := 0, 0, 0, 0
	fail := make(chan error, 1)
	permits := make(chan struct{}, 4)
	for scanner.Scan() {
		var f frame
		if done || json.Unmarshal(scanner.Bytes(), &f) != nil {
			return core.ErrSandbox
		}
		switch f.Kind {
		case "request":
			calls++
			if p.Provider == "" || calls > 120 {
				return core.ErrDenied
			}
			select {
			case permits <- struct{}{}:
			default:
				return core.ErrDenied
			}
			workers.Go(func() {
				defer func() { <-permits }()
				if e := d.forward(run, p.Provider, f, w); e != nil {
					select {
					case fail <- e:
					default:
					}
					cancel()
				}
			})
		case "stdout":
			printed += len(f.Data)
			if printed > 12<<20 {
				return core.ErrAgent
			}
			if _, err = output.Write(f.Data); err != nil {
				return err
			}
		case "file":
			total += len(f.Data)
			files++
			if p.ReadOnly || !core.SafeFile(f.Name) || len(f.Data) > core.MaxAsset || total > core.MaxTree || files > core.MaxAssets+2000 {
				return core.ErrBuild
			}
			dest := filepath.Join(scratch, filepath.FromSlash(f.Name))
			if os.MkdirAll(filepath.Dir(dest), 0700) != nil {
				return core.ErrBuild
			}
			file, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return core.ErrBuild
			}
			_, e = file.Write(f.Data)
			closeErr := file.Close()
			if e != nil || closeErr != nil {
				return core.ErrBuild
			}
		case "exit":
			if f.Code != 0 {
				if p.Provider != "" {
					return core.ErrAgent
				}
				return core.ErrBuild
			}
			done = true
		default:
			return core.ErrSandbox
		}
	}
	err = cmd.Wait()
	waited = true
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case e := <-fail:
		return e
	default:
	}
	if !done || err != nil || scanner.Err() != nil {
		return core.ErrSandbox
	}
	if !p.ReadOnly {
		if err = core.Inspect(scratch, []string{d.Keys["codex"], d.Keys["claude"]}, false); err != nil {
			return err
		}
		// Both trees are private throwaway checkouts. Published source is immutable.
		if os.RemoveAll(p.Dir) != nil || os.Rename(scratch, p.Dir) != nil {
			return core.ErrBuild
		}
	}
	return nil
}
