package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func TestDockerStatus(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	d := &Docker{Instance: "test-" + core.ID()}
	if got := d.Status(t.Context()); got != core.DockerMissing || d.Check(t.Context()) != core.ErrSandbox {
		t.Fatalf("missing CLI: %s", got)
	}
	if runtime.GOOS == "windows" {
		t.Skip("remaining cases use a POSIX shell fixture")
	}
	fixture := `#!/bin/sh
case "$1" in
  image)
    case "$FAULT" in
      ok) echo linux; exit 0 ;;
      timeout) exec /bin/sleep 2 ;;
      missing) echo 'Error response from daemon: No such image: private-fixture' >&2 ;;
      denied) echo 'permission denied while accessing /private-fixture/docker.sock' >&2 ;;
      *) echo 'private-fixture' >&2 ;;
    esac ;;
  info)
    case "$FAULT" in
      windows) echo windows; exit 0 ;;
      offline) echo 'Cannot connect to the Docker daemon' >&2 ;;
      win-denied) echo 'Access is denied.' >&2 ;;
      *) echo linux; exit 0 ;;
    esac ;;
  *) echo "unexpected action" > "$PATH/unexpected" ;;
esac
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, image string
		want        core.DockerStatus
	}{
		{"ok", "", core.DockerReady},
		{"missing", "", core.RunnerMissing},
		{"missing", "private-fixture:v1", core.CustomRunnerMissing},
		{"offline", "", core.DockerOffline},
		{"denied", "", core.DockerDenied},
		{"win-denied", "", core.DockerDenied},
		{"windows", "", core.DockerPlatform},
		{"timeout", "", core.DockerTimeout},
		{"unknown", "", core.DockerError},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("FAULT", tc.mode)
			d.CustomImage = tc.image
			ctx := t.Context()
			if tc.mode == "timeout" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 100*time.Millisecond)
				defer stop()
			}
			got := d.Status(ctx)
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
			for _, lang := range []string{"ko", "en"} {
				msg := got.Alert(lang)
				if strings.Contains(msg, "private-fixture") || (msg != "") != (tc.want != core.DockerReady) {
					t.Fatal("wrong diagnostic or command output leaked")
				}
			}
		})
	}
	if _, err := os.Stat(filepath.Join(bin, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("probe invoked a command other than image or info")
	}
}

func dockerFixture(t *testing.T) (*Docker, string) {
	t.Helper()
	if os.Getenv("ACOGB_CONTAINER_TEST") != "1" {
		t.Skip("Set ACOGB_CONTAINER_TEST=1 for isolated Docker checks")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	d := &Docker{Instance: "test-" + core.ID(), Keys: map[string]string{"codex": "synthetic-api-credential", "claude": "synthetic-api-credential"}}
	if err := d.Check(t.Context()); err != nil {
		if err = d.Prepare(t.Context(), t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	return d, dir
}
func TestNetworklessWorkspace(t *testing.T) {
	d, dir := dockerFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("readable"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Setenv("ACOGB_PRIVATE_VALUE", "private")
	defer os.Unsetenv("ACOGB_PRIVATE_VALUE")
	var out bytes.Buffer
	ctx, end := context.WithTimeout(t.Context(), 25*time.Second)
	defer end()
	err := d.Execute(ctx, core.Process{Program: "node", Args: []string{"-e", `
 const fs=require("fs")
 if(process.getuid()===0 || Object.keys(require("os").networkInterfaces()).some(k=>k!=="lo") || process.env.ACOGB_PRIVATE_VALUE || fs.existsSync("/var/run/docker.sock"))process.exit(1)
 try{fs.writeFileSync("/source/leak","x");process.exit(1)}catch{}
 fs.writeFileSync("result.txt",fs.readFileSync("hello.txt"))
 console.log("ok")
 `}, Dir: dir}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "result.txt")); err != nil || string(got) != "readable" || out.String() != "ok\n" {
		t.Fatal(out.String(), err)
	}
	ctx, end = context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer end()
	err = d.Execute(ctx, core.Process{Program: "node", Args: []string{"-e", "setTimeout(()=>{},60000)"}, Dir: dir}, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	b, err := exec.Command("docker", "ps", "-aq", "--filter", "label=acogb.job="+d.Instance).Output()
	if err != nil || len(b) > 0 {
		t.Fatal("orphan", err)
	}
}

type localAPI func(*http.Request) (*http.Response, error)

func (l localAPI) RoundTrip(r *http.Request) (*http.Response, error) { return l(r) }
func TestCLIProxyAuthBoundary(t *testing.T) {
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			d, dir := dockerFixture(t)
			called := false
			d.Client = &http.Client{Transport: localAPI(func(r *http.Request) (*http.Response, error) {
				data, _ := io.ReadAll(r.Body)
				if !strings.Contains(r.Header.Get("Authorization")+r.Header.Get("x-api-key"), "synthetic-api-credential") || bytes.Contains(data, []byte("synthetic-api-credential")) {
					t.Error("credential boundary")
				}
				called = true
				return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			a := Adapter{Provider: name, HasKey: true, Sandbox: d}
			ctx, end := context.WithTimeout(t.Context(), 20*time.Second)
			defer end()
			_, err := a.Run(ctx, core.Request{Phase: "plan", Workspace: dir, Prompt: "Return JSON only."}, nil)
			if !called || !errors.Is(err, core.ErrAuth) {
				t.Fatal("missing intercepted API call", called, err)
			}
		})
	}
}

// Neither CLI survives a rate limit by itself: Codex gives up at once. The host
// waits it out, while other temporary failures reach the CLI's own retry.
func TestTemporaryProviderFailures(t *testing.T) {
	const private = "org-private-fixture"
	for _, tc := range []struct {
		name       string
		status     []int
		after      string
		body       string
		calls      int
		want       error
		wantStatus int
	}{
		{"rate limit clears", []int{429, 529, 200}, "", private, 3, nil, 200},
		{"provider names the delay", []int{429, 200}, "0", private, 2, nil, 200},
		{"rate limit persists", []int{429}, "", private, 5, core.ErrAgent, 0},
		{"long lockout", []int{429}, "3600", private, 1, core.ErrAgent, 0},
		{"overflowing delay", []int{429}, "9999999999999", private, 1, core.ErrAgent, 0},
		{"no credit left", []int{429}, "", `{"error":{"code":"insufficient_quota"}}`, 1, core.ErrAgent, 0},
		{"server error", []int{500}, "", private, 1, nil, 500},
		{"connection lost", []int{0}, "", "", 1, nil, 503},
		{"bad request", []int{400}, "", private, 1, core.ErrAgent, 0},
		{"wrong key", []int{403}, "", private, 1, core.ErrAuth, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			d := &Docker{backoff: time.Millisecond, Keys: map[string]string{"codex": "synthetic-api-credential"}, Client: &http.Client{Transport: localAPI(func(r *http.Request) (*http.Response, error) {
				if data, _ := io.ReadAll(r.Body); string(data) != "{}" {
					t.Error("retry lost the request body")
				}
				status := tc.status[min(calls, len(tc.status)-1)]
				calls++
				if status == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {tc.after}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			var out bytes.Buffer
			err := d.forward(t.Context(), "codex", frame{ID: 1, Route: "/v1/responses", Data: []byte("{}")}, &writer{encoder: json.NewEncoder(&out)})
			if !errors.Is(err, tc.want) || calls != tc.calls {
				t.Fatal(err, calls)
			}
			var head frame
			_ = json.NewDecoder(&out).Decode(&head)
			if head.Status != tc.wantStatus {
				t.Fatal("wrong status relayed", head.Status)
			}
			for line := range strings.Lines(out.String()) {
				var f frame
				if json.Unmarshal([]byte(line), &f) != nil || tc.wantStatus != 200 && bytes.Contains(f.Data, []byte(private)) {
					t.Fatal("provider error text relayed")
				}
			}
		})
	}
}

func brokenStream(data string) io.Reader {
	return io.MultiReader(strings.NewReader(data), iotest.ErrReader(io.ErrUnexpectedEOF))
}

// Ending a truncated response normally would let the CLI act on half an answer.
func TestBrokenStreamIsNotPresentedAsComplete(t *testing.T) {
	d := &Docker{Keys: map[string]string{"claude": "synthetic-api-credential"}, Client: &http.Client{Transport: localAPI(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(brokenStream("event: message_start"))}, nil
	})}}
	send := func(ctx context.Context) (string, error) {
		var out bytes.Buffer
		err := d.forward(ctx, "claude", frame{ID: 1, Route: "/v1/messages", Data: []byte("{}")}, &writer{encoder: json.NewEncoder(&out)})
		var kinds []string
		for line := range strings.Lines(out.String()) {
			var f frame
			if json.Unmarshal([]byte(line), &f) != nil {
				t.Fatal("bad frame")
			}
			kinds = append(kinds, f.Kind)
		}
		return strings.Join(kinds, " "), err
	}
	if kinds, err := send(t.Context()); err != nil || kinds != "head chunk abort" {
		t.Fatal("the CLI cannot retry", kinds, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := send(ctx); err != core.ErrAgent {
		t.Fatal("a cancelled job kept going", err)
	}
}
func TestAdapters(t *testing.T) {
	for _, name := range []string{"codex", "claude", "extension"} {
		a := Adapter{Provider: name}
		req := core.Request{Phase: "plan", Settings: core.AgentSettings{Model: "model", Effort: "high"}}
		p, err := a.process(req)
		if err != nil || !p.ReadOnly {
			t.Fatal(p, err)
		}
		body := `{"summary":"changed","approved":true}`
		var input string
		switch name {
		case "claude":
			input = fmt.Sprintf(`{"type":"result","result":%q,"usage":{"input_tokens":3,"output_tokens":2}}`, body)
		case "codex":
			input = fmt.Sprintf(`{"type":"item.completed","item":{"type":"agent_message","text":%q}}
{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":2}}`, body)
		default:
			input = `{"version":1,"type":"usage","tokens":5}
{"version":1,"type":"result","result":` + body + "}"
		}
		res, err := a.parse(t.Context(), []byte(input), nil)
		if err != nil || !res.Approved || res.Tokens != 5 {
			t.Fatal(name, res, err)
		}
	}
}

func TestCLIExecutesEditFromLocalModelStream(t *testing.T) {
	const answer = `{\"summary\":\"night shift\",\"decisions\":[],\"approved\":true}`
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			d, dir := dockerFixture(t)
			var calls atomic.Int32
			d.Client = &http.Client{Transport: localAPI(func(r *http.Request) (*http.Response, error) {
				// A rate limit and a server error first. The job must survive both.
				call := calls.Add(1)
				if call <= 2 {
					status := map[int32]int{1: 429, 2: 500}[call]
					return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"0"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				}
				var payload strings.Builder
				event := func(typ, obj string) { fmt.Fprintf(&payload, "event: %s\ndata: %s\n\n", typ, obj) }
				// Call 3 breaks off after a finished command, before the response
				// completes. Call 4 repeats it in full.
				first := call <= 4
				if first && name == "codex" {
					event("response.created", `{"type":"response.created","response":{"id":"resp_1","object":"response","status":"in_progress","output":[]}}`)
					event("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":""}}`)
					event("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":"{\"cmd\":\"printf edited >> candidate.txt\"}"}}`)
					event("response.completed", `{"type":"response.completed","response":{"id":"resp_1","object":"response","status":"completed","output":[],"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`)
				} else if first {
					event("message_start", `{"type":"message_start","message":{"id":"msg_start","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":2,"output_tokens":1}}}`)
					event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_demo","name":"Bash","input":{}}}`)
					event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"printf edited >> candidate.txt\"}"}}`)
					event("content_block_stop", `{"type":"content_block_stop","index":0}`)
					event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":3}}`)
					event("message_stop", `{"type":"message_stop"}`)
				} else if name == "codex" {
					event("response.created", `{"type":"response.created","response":{"id":"resp_demo","object":"response","status":"in_progress","output":[]}}`)
					event("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m1","status":"in_progress","role":"assistant","content":[]}}`)
					event("response.output_text.delta", `{"type":"response.output_text.delta","item_id":"m1","output_index":0,"content_index":0,"delta":"`+answer+`"}`)
					event("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"m1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"`+answer+`"}]}}`)
					event("response.completed", `{"type":"response.completed","response":{"id":"resp_demo","object":"response","status":"completed","output":[],"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`)
				} else {
					event("message_start", `{"type":"message_start","message":{"id":"msg_example","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":2,"output_tokens":1}}}`)
					event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
					event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+answer+`"}}`)
					event("content_block_stop", `{"type":"content_block_stop","index":0}`)
					event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":3}}`)
					event("message_stop", `{"type":"message_stop"}`)
				}
				var body io.Reader = strings.NewReader(payload.String())
				if call == 3 {
					before, _, _ := strings.Cut(payload.String(), map[string]string{"codex": "event: response.completed", "claude": "event: message_delta"}[name])
					body = brokenStream(before)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(body)}, nil
			})}
			a := Adapter{Provider: name, HasKey: true, Sandbox: d}
			ctx, end := context.WithTimeout(t.Context(), 30*time.Second)
			defer end()
			res, err := a.Run(ctx, core.Request{Phase: "develop", Workspace: dir, Prompt: "Create candidate.txt in the workspace, then return JSON only."}, nil)
			if err != nil || res.Summary != "night shift" || !res.Approved {
				t.Fatal(res, err)
			}
			data, e := os.ReadFile(filepath.Join(dir, "candidate.txt"))
			// Both CLIs may start a finished command before they notice the
			// break, so it can run once or twice in the disposable workspace.
			if got := string(data); e != nil || got != "edited" && got != "editededited" || calls.Load() < 5 {
				t.Fatalf("expected a real CLI file edit: %q %v after %d calls", got, e, calls.Load())
			}
		})
	}
}
