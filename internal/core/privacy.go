package core

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/unicode/norm"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Vault struct {
	key  []byte
	aead cipher.AEAD
}

func ID() string { var b [9]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func OpenVault(dir string) (*Vault, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "master.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Stat(filepath.Join(dir, "state.db")); !errors.Is(e, os.ErrNotExist) {
			return nil, ErrAuth
		}
		key = make([]byte, 32)
		rand.Read(key)
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, err = f.Write(key)
		if e = f.Close(); err == nil {
			err = e
		}
	}
	if err != nil || len(key) != 32 {
		return nil, ErrAuth
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Vault{key: key, aead: aead}, nil
}
func (v *Vault) Seal(scope string, data []byte) []byte {
	return v.aead.Seal(nil, nil, data, []byte(scope))
}
func (v *Vault) Open(scope string, data []byte) ([]byte, error) {
	return v.aead.Open(nil, nil, data, []byte(scope))
}
func (v *Vault) Hash(parts ...string) string {
	h := hmac.New(sha256.New, v.key)
	for _, p := range parts {
		fmt.Fprintf(h, "%d:", len(p))
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (v *Vault) AccountKey() string { return v.Hash("role-key") }
func (v *Vault) Account(platform, id string) string {
	h := hmac.New(sha256.New, []byte(v.AccountKey()))
	h.Write([]byte(platform + ":" + id))
	return hex.EncodeToString(h.Sum(nil))
}
func Truncate(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// Visual extracts coarse shape, tone and palette locally. Pixels, text, faces,
// EXIF and file names never enter the queue or leave the host.
func Visual(data []byte) (string, error) {
	if len(data) == 0 || len(data) > 8<<20 {
		return "", ErrInvalid
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 16<<20 {
		return "", ErrInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", ErrInvalid
	}
	b := img.Bounds()
	palette := map[string]int{}
	var total, light int
	for y := b.Min.Y; y < b.Max.Y; y += max(1, b.Dy()/64) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/64) {
			r, g, bl, a := img.At(x, y).RGBA()
			if a < 32768 {
				continue
			}
			total++
			light += int((r + g + bl) / 3 >> 8)
			palette[fmt.Sprintf("#%02x%02x%02x", r>>13*36, g>>13*36, bl>>13*36)]++
		}
	}
	if total == 0 {
		return "", ErrInvalid
	}
	var colors []string
	for len(colors) < 3 && len(palette) > 0 {
		best := ""
		for c, count := range palette {
			if count > palette[best] || count == palette[best] && c < best {
				best = c
			}
		}
		colors = append(colors, best)
		delete(palette, best)
	}
	shape := "square"
	if cfg.Width > cfg.Height {
		shape = "landscape"
	} else if cfg.Width < cfg.Height {
		shape = "portrait"
	}
	return fmt.Sprintf("%s artwork, palette %s, light %d%%", shape, strings.Join(colors, ", "), light*100/total/255), nil
}

const (
	credential = `(?:api[_ -]?key|access[_ -]?token|password|secret|token|bearer|비밀번호|토큰)`
	// Key prefixes also occur inside words, as in "task-" or "disk-". Checked
	// text may be JSON, where an escape such as \n directly precedes the key.
	keyStart = `(?:\b|_|\\[nrt]|\\u[0-9a-f]{4})`
)

// Words such as "secret" and "token" are ordinary game vocabulary. Without a
// separator, only a following value that mixes letters and digits is removed.
var spoken = regexp.MustCompile(`(?i)(?:` + credential + `(?:는|은|이|가)?\s+(?:is\s+)?)+["']?[!-~]{6,}`)
var private = regexp.MustCompile(`(?i)(?:https?://|www\.|discord\.gg/|t\.me/)\S+|<[@#:!&][^>\n]+>|[\pL\pN._%+-]*@[\pL\pN._+-]+|` + credential + `["']?\s*[:=]\s*["']?[^\s"',;]{4,}|` + keyStart + `(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-z0-9_-]{6,}|\b[\w-]{20,}\.[\w-]{5,}\.[\w-]{15,}|\b[\w-]{32,}\b|\d{6,}:[a-zA-Z0-9_-]{15,}|(?:\+?\d[ ().-]*){7,}\d|\b(?:\d{1,3}\.){3}\d{1,3}\b|(?:my name is |제 이름은 |내 이름은 )[^\s,]+`)

// plain unifies character forms, such as full-width digits, and drops invisible
// characters so that filters see one spelling.
func plain(s string) string {
	s = norm.NFKC.String(strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
			return -1
		}
		return r
	}, s))
}

func Clean(s string, n int, names ...string) string {
	s = plain(s)
	s = private.ReplaceAllString(s, "…")
	s = spoken.ReplaceAllStringFunc(s, func(match string) string {
		words := strings.Fields(match)
		value := strings.ToLower(words[len(words)-1])
		if strings.ContainsAny(value, "0123456789") && strings.ContainsAny(value, "abcdefghijklmnopqrstuvwxyz") {
			return "…"
		}
		return match
	})
	for _, name := range names {
		name = strings.TrimSpace(norm.NFKC.String(name))
		if name != "" && len(name) <= 512 {
			s = regexp.MustCompile("(?i)"+regexp.QuoteMeta(name)).ReplaceAllString(s, "…")
		}
	}
	return Truncate(strings.TrimSpace(s), n)
}
