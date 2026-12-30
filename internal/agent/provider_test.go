package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func TestKeysReachOnlyTheirOwnService(t *testing.T) {
	hosts := map[string]string{"codex": "api.openai.com", "claude": "api.anthropic.com"}
	if len(Providers) != len(hosts) {
		t.Fatal("add the new provider here")
	}
	for _, p := range Providers {
		for _, other := range Providers {
			for _, route := range append([]string{"/v1/files", "/v1/models"}, other.routes...) {
				var sent *http.Request
				d := &Docker{Keys: map[string]string{"codex": "key-codex", "claude": "key-claude"}, Client: &http.Client{Transport: localAPI(func(r *http.Request) (*http.Response, error) {
					sent = r
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				})}}
				err := d.forward(t.Context(), p.Name, frame{ID: 1, Route: route, Data: []byte("{}")}, &writer{encoder: json.NewEncoder(io.Discard)})
				if p != other || strings.HasPrefix(route, "/v1/files") || route == "/v1/models" {
					if err != core.ErrDenied || sent != nil {
						t.Fatal("unexpected route allowed", p.Name, route, err)
					}
					continue
				}
				if err != nil || sent.URL.Scheme != "https" || sent.URL.Host != hosts[p.Name] || sent.URL.Path != route {
					t.Fatal("wrong destination", p.Name, route, err)
				}
				var headers strings.Builder
				_ = sent.Header.Write(&headers)
				for _, name := range Names() {
					if strings.Contains(headers.String(), "key-"+name) != (name == p.Name) {
						t.Fatal("wrong key", p.Name, headers.String())
					}
				}
			}
		}
	}
}
