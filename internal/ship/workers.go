package ship

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

//go:embed worker.mjs
var worker string

const CompatibilityDate = "2026-12-30"
const GamePolicy = "default-src 'self' data: blob:; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval' blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'"

type Wrangler struct {
	Bin, Account, Token, Scratch string
}
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (w Wrangler) Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	bin := w.Bin
	if bin == "" {
		bin = "wrangler"
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	// npm installs a .cmd shim on Windows. Prefer the Node entry point.
	if path, err := exec.LookPath(bin); err == nil && strings.HasSuffix(strings.ToLower(path), ".cmd") {
		entry := filepath.Join(filepath.Dir(path), "node_modules", "wrangler", "bin", "wrangler.js")
		if _, err = os.Stat(entry); err == nil {
			cmd = exec.CommandContext(ctx, "node", append([]string{entry}, args...)...)
		}
	}
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), "WRANGLER_SEND_METRICS=false", "NO_COLOR=1", "CI=true", "WRANGLER_LOG_PATH="+filepath.Join(dir, "wrangler.log"))
	if w.Account != "" {
		cmd.Env = append(cmd.Env, "CLOUDFLARE_ACCOUNT_ID="+w.Account)
	}
	if w.Token != "" {
		cmd.Env = append(cmd.Env, "CLOUDFLARE_API_TOKEN="+w.Token)
	}
	return cmd
}
func (w Wrangler) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, err := w.Command(ctx, dir, args...).Output()
	if err != nil {
		return nil, core.ErrDeploy
	}
	return out, nil
}
func (w Wrangler) Accounts(ctx context.Context) ([]Account, error) {
	dir, err := os.MkdirTemp(w.Scratch, "whoami-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := w.Command(ctx, dir, "whoami", "--json")
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		return nil, core.ErrWrangler
	}
	out, err := cmd.Output()
	var result struct {
		Accounts []Account `json:"accounts"`
	}
	if err != nil || json.Unmarshal(out, &result) != nil {
		return nil, w.accountFailure(ctx)
	}
	if len(result.Accounts) == 0 {
		return nil, core.ErrAuth
	}
	return result.Accounts, nil
}

// Wrangler fails alike for a rejected login, a lost connection and a Cloudflare
// outage. It even reports a login it could not renew offline as logged out.
// Ask Cloudflare itself, and blame the login only if Cloudflare does.
func (w Wrangler) accountFailure(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.cloudflare.com/client/v4/accounts", nil)
	if err != nil {
		return core.ErrUnavailable
	}
	if w.Token != "" {
		req.Header.Set("Authorization", "Bearer "+w.Token)
	}
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return core.ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 400, 401, 403:
		return core.ErrAuth
	case 200:
		var list struct{ Result []Account }
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&list) == nil && len(list.Result) == 0 {
			return core.ErrAuth
		}
	}
	return core.ErrUnavailable
}
func (w Wrangler) Login(ctx context.Context) error {
	dir, err := os.MkdirTemp(w.Scratch, "login-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	w.Token = ""
	_, err = w.Run(ctx, dir, "login")
	return err
}
func WorkerURL(name string, out []byte) (string, error) {
	match := regexp.MustCompile(`https://` + regexp.QuoteMeta(name) + `\.[a-z0-9-]+\.workers\.dev\b`).Find(out)
	if len(match) == 0 {
		return "", core.ErrDeploy
	}
	return string(match), nil
}
func WriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

type Workers struct {
	Wrangler
	Source core.SourceProvider
	Deny   []string
}

// Cloudflare's codes for a Worker that does not exist.
var missingWorker = regexp.MustCompile(`\[code: (10007|10090)\]`)

func WorkerName(pid string) string { return "acogb-game-" + pid }
func (w Workers) stage(rel core.Release) (string, error) {
	if !core.ValidID.MatchString(rel.Project.ID) || rel.Project.Hosting != core.Workers {
		return "", core.ErrInvalid
	}
	if err := core.Inspect(rel.Path, w.Deny, true); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(w.Scratch, "worker-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	if err = os.CopyFS(filepath.Join(dir, "public"), os.DirFS(filepath.Join(rel.Path, "public"))); err != nil {
		return "", err
	}
	headers := "/*\n  Content-Security-Policy: " + GamePolicy + "\n  Referrer-Policy: no-referrer\n  X-Content-Type-Options: nosniff\n  Permissions-Policy: camera=(), microphone=(), geolocation=()\n"
	if err = os.WriteFile(filepath.Join(dir, "public", "_headers"), []byte(headers), 0600); err != nil {
		return "", err
	}
	cfg := map[string]any{
		"name": WorkerName(rel.Project.ID), "main": "index.mjs", "compatibility_date": CompatibilityDate, "workers_dev": true, "preview_urls": false, "find_additional_modules": false,
		"assets":        map[string]any{"directory": "./public", "binding": "ASSETS", "run_worker_first": []string{"/api", "/ws/*", "/__acogb/status"}},
		"observability": map[string]any{"enabled": true, "logs": map[string]any{"enabled": true, "invocation_logs": false}, "traces": map[string]any{"enabled": true, "head_sampling_rate": 0.01}},
	}
	// Keep the namespace and migration even in static versions. This lets a
	// project disable and later restore multiplayer without deleting game data.
	cfg["durable_objects"] = map[string]any{"bindings": []any{map[string]string{"class_name": "GameSession", "name": "GAMES"}}}
	cfg["migrations"] = []any{map[string]any{"tag": "v1", "new_sqlite_classes": []string{"GameSession"}}}
	script := strings.Replace(worker, "// __ACOGB_GAME__", "const game = {};", 1)
	server, err := os.ReadFile(filepath.Join(rel.Path, "server.mjs"))
	if err == nil {
		// Transform one string without resolving imports or running project code.
		result := api.Transform(string(server), api.TransformOptions{Format: api.FormatIIFE, GlobalName: "game", Target: api.ES2022, Loader: api.LoaderJS, LegalComments: api.LegalCommentsNone})
		if len(result.Errors) > 0 || len(result.Code)+len(worker) > 64<<20 {
			return "", core.ErrBuild
		}
		script = strings.Replace(worker, "// __ACOGB_GAME__", string(result.Code), 1)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", core.ErrBuild
	}
	script = strings.ReplaceAll(script, "__ACOGB_RELEASE__", rel.Commit)
	if err = os.WriteFile(filepath.Join(dir, "index.mjs"), []byte(script), 0600); err != nil {
		return "", err
	}
	if err = WriteJSON(filepath.Join(dir, "wrangler.jsonc"), cfg); err != nil {
		return "", err
	}
	ok = true
	return dir, nil
}
func (w Workers) Check(ctx context.Context, rel core.Release) error {
	dir, err := w.stage(rel)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	_, err = w.Run(ctx, dir, "deploy", "--config", "wrangler.jsonc", "--no-bundle", "--dry-run")
	return err
}
func (w Workers) Deploy(ctx context.Context, rel core.Release) (string, error) {
	if w.Account == "" || !revision.MatchString(rel.Commit) {
		return "", core.ErrInvalid
	}
	dir, err := w.stage(rel)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	out, err := w.Run(ctx, dir, "deploy", "--config", "wrangler.jsonc", "--no-bundle")
	if err != nil {
		return "", err
	}
	return WorkerURL(WorkerName(rel.Project.ID), out)
}
func CheckURL(ctx context.Context, origin, commit string) error {
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", origin+"/__acogb/status", nil)
	if err != nil {
		return core.ErrDeploy
	}
	res, err := client.Do(req)
	if err != nil {
		return core.ErrDeploy
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 100))
	if res.StatusCode != 200 || err != nil || !bytes.Equal(bytes.TrimSpace(body), []byte(commit)) {
		return core.ErrDeploy
	}
	return nil
}
func (w Workers) Healthy(ctx context.Context, rel core.Release) error {
	tries := 7
	if rel.Previous == "" {
		// A new workers.dev address can take about a minute to answer.
		tries = 40
	}
	for range tries {
		if CheckURL(ctx, rel.URL, rel.Commit) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return core.ErrDeploy
}

// remove deletes a game's Worker together with its stored game state. Only call
// it for a game that was never released. A missing Worker counts as removed
// because the deployment may have failed before creating one.
func (w Workers) remove(ctx context.Context, pid string) error {
	if w.Account == "" {
		return nil // Deploy publishes nothing without an account.
	}
	if !core.ValidID.MatchString(pid) {
		return core.ErrInvalid
	}
	dir, err := os.MkdirTemp(w.Scratch, "remove-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err = WriteJSON(filepath.Join(dir, "wrangler.jsonc"), map[string]string{"name": WorkerName(pid)}); err != nil {
		return err
	}
	for range 3 {
		_, err = w.Command(ctx, dir, "delete", "--config", "wrangler.jsonc", "--force").Output()
		var exit *exec.ExitError
		if err == nil || errors.As(err, &exit) && missingWorker.Match(exit.Stderr) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return core.ErrDeploy
}
func (w Workers) Rollback(ctx context.Context, rel core.Release) error {
	if rel.Previous == "" {
		return w.remove(ctx, rel.Project.ID)
	}
	path, err := w.Source.Checkout(ctx, rel.Project.ID, rel.Previous)
	if err != nil {
		return err
	}
	defer os.RemoveAll(path)
	rel.Path = path
	rel.Commit = rel.Previous
	rel.URL, err = w.Deploy(ctx, rel)
	if err != nil {
		return err
	}
	return w.Healthy(ctx, rel)
}
