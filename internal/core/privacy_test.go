package core

import (
	"bytes"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

func TestFilterKeepsGameWordsAndRemovesCredentials(t *testing.T) {
	for _, name := range []string{"Secret Garden", "Token Tower", "비밀의 숲"} {
		if !ValidName(name) {
			t.Errorf("game name rejected: %q", name)
		}
	}
	for _, text := range []string{
		"add a secret boss room", "collect tokens to upgrade", "task-oriented quest log", "password puzzle door",
		"토큰 100개를 모으면 문이 열림", "비밀번호 퍼즐 추가", "secret password door", "the standard bearer returns", "risk-reward-system",
	} {
		if got := Clean(text, 500); got != text {
			t.Errorf("idea changed: %q -> %q", text, got)
		}
	}
	for text, private := range map[string]string{
		"password:SUPERSECRET":                    "SUPERSECRET",
		"password = hunter":                       "hunter",
		`{"token": "private"}`:                    "private",
		"비밀번호：동해물과":                               "동해물과",
		"password hunter2":                        "hunter2",
		"비밀번호는 abcd1234":                          "abcd1234",
		"the secret password is hunter2":          "hunter2",
		"Authorization: Bearer abc123def456":      "abc123def456",
		"key sk-ant-abcdef":                       "abcdef",
		"키sk-abcdefgh":                            "abcdefgh",
		"KEY_ghp_abcdefgh":                        "abcdefgh",
		"xoxb-abcdefgh":                           "abcdefgh",
		"acogb_bridge_" + strings.Repeat("a", 64): "aaaa",
	} {
		if got := Clean(text, 500); strings.Contains(got, private) {
			t.Errorf("credential kept: %q -> %q", text, got)
		}
	}
	for _, code := range []string{`<div class="task-list-container-wrapper">`, `.disk-rotation-animation-speed{}`, `mask-border-outset-transition`} {
		if HasSecret([]byte(code), nil) {
			t.Errorf("game source flagged: %s", code)
		}
	}
	key := "sk-" + strings.Repeat("a1", 12)
	for _, data := range [][]byte{
		[]byte(key), []byte("const k='" + key + "'"), []byte("KEY_" + key),
		encode("first line\n" + key), encode("<b>" + key), encode("a\t" + key),
	} {
		if !HasSecret(data, nil) {
			t.Errorf("embedded key missed: %s", data)
		}
	}
}

func TestPollTextIsCleanedInsteadOfFailingTheJob(t *testing.T) {
	ask := func(q Question) (Result, error) { return safeResult(Result{Question: &q}, nil) }
	long := strings.Repeat("ab ", 100)
	for _, q := range []Question{
		{Prompt: "Where should the secret boss appear?", Options: []string{"Cave", "Sky"}},
		{Prompt: " 음… 어느 쪽？ ", Options: []string{"달 ", "바다…"}},
		{Prompt: long, Options: []string{long, "Sky"}},
		{Prompt: "Use https://example.invalid/a?", Options: []string{"Yes", "No"}},
	} {
		if res, err := ask(q); err != nil || !res.Question.Valid() || strings.Contains(res.Question.Prompt, "example.invalid") {
			t.Errorf("usable question rejected: %q %v", q.Prompt, err)
		}
	}
	for _, q := range []Question{
		{Prompt: "Which?", Options: []string{"Cave"}},
		{Prompt: "Which?", Options: []string{"Cave", "Cave "}},
		{Prompt: " ", Options: []string{"Cave", "Sky"}},
		{Prompt: "Which?", Options: []string{"Cave", "Sky"}, Recommend: 2},
	} {
		if _, err := ask(q); err != ErrAgent {
			t.Errorf("unusable question accepted: %q", q.Prompt)
		}
	}
}

func TestPhonePhotosAreReadWithinTheLimit(t *testing.T) {
	for size, ok := range map[image.Point]bool{{X: 4032, Y: 3024}: true, {X: 4096, Y: 4096}: true, {X: 4096, Y: 4097}: false, {X: 8193, Y: 10}: false} {
		var photo bytes.Buffer
		check(t, jpeg.Encode(&photo, image.NewGray(image.Rectangle{Max: size}), nil))
		if _, err := Visual(photo.Bytes()); (err == nil) != ok {
			t.Error("wrong size limit", size, err)
		}
	}
}
