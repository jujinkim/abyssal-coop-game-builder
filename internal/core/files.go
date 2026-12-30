package core

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const (
	MaxAsset  = 25 << 20
	MaxAssets = 20000
	MaxTree   = 192 << 20
)

var embeddedSecret = regexp.MustCompile(`(?i)(?:-----BEGIN [A-Z ]*PRIVATE KEY-----|` + keyStart + `sk-(?:proj-|ant-)?[a-z0-9_-]{18,}|github_pat_[a-z0-9_]{20,}|gh[pousr]_[a-z0-9]{20,}|(?:\d{7,12}:[a-z0-9_-]{30,})|(?:discord(?:app)?\.com/(?:channels|api/webhooks)/|t\.me/)|<@!?\d{5,}>|\b[\w-]{22,}\.[\w-]{6}\.[\w-]{24,})`)

func SafeFile(name string) bool {
	if !fs.ValidPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) || strings.ContainsAny(name, ":\\") || len(name) > 512 || strings.IndexFunc(name, unicode.IsControl) != -1 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || len(part) > 180 {
			return false
		}
		switch strings.ToLower(part) {
		case "node_modules", "_headers", "_redirects", "_worker.js", "_routes.json", "wrangler.json", "wrangler.jsonc", "wrangler.toml", "agents.md", "claude.md", "con", "prn", "nul", "aux":
			return false
		}
	}
	return true
}
func HasSecret(data []byte, deny []string) bool {
	for _, s := range deny {
		if len(s) >= 6 && bytes.Contains(data, []byte(s)) {
			return true
		}
	}
	return embeddedSecret.Match(data) || bytes.Contains(data, []byte("acogb_bridge_"))
}

// Inspect validates every file before a sandbox mount, Git write or upload.
// A project cannot provide host build configuration, hooks or special files.
func Inspect(dir string, deny []string, ready bool) error {
	var total int64
	var count int
	entry := false
	tests := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return ErrBuild
		}
		if path == dir {
			if !d.IsDir() {
				return ErrBuild
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return ErrBuild
		}
		rel = filepath.ToSlash(rel)
		if !SafeFile(rel) || d.Type()&os.ModeSymlink != 0 {
			return ErrBuild
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > MaxAsset {
			return ErrBuild
		}
		total += info.Size()
		if strings.HasPrefix(rel, "public/") {
			count++
		}
		if total > MaxTree || count > MaxAssets {
			return ErrBuild
		}
		data, err := os.ReadFile(path)
		if err != nil || HasSecret(data, deny) || HasSecret([]byte(rel), deny) {
			return ErrBuild
		}
		if rel == "public/index.html" && len(bytes.TrimSpace(data)) > 0 {
			entry = true
		}
		if rel == "test.mjs" && len(bytes.TrimSpace(data)) > 0 {
			tests = true
		}
		return nil
	})
	if err != nil || ready && (!entry || !tests) {
		return ErrBuild
	}
	return nil
}
