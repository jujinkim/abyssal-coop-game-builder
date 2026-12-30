// Package ship implements host-only promotion of validated artifacts.
package ship

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

type Git struct {
	Root    string
	Scratch string
	Deny    []string
}

var revision = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func cleanEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "LOCALAPPDATA", "APPDATA", "TMP", "TEMP", "TMPDIR", "SSH_AUTH_SOCK", "XDG_CONFIG_HOME", "LANG", "PATHEXT"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_LFS_SKIP_SMUDGE=1")
}
func (g Git) git(ctx context.Context, id string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--git-dir=" + filepath.Join(g.Root, id+".git"), "-c", "core.hooksPath=" + os.DevNull, "-c", "core.autocrlf=false", "-c", "user.name=ACOGB", "-c", "user.email=builder@localhost"}, args...)...)
	cmd.Env = cleanEnv()
	cmd.Dir = g.Root
	return cmd
}
func (g Git) Checkout(ctx context.Context, id, commit string) (string, error) {
	if !core.ValidID.MatchString(id) || commit != "" && !revision.MatchString(commit) {
		return "", core.ErrInvalid
	}
	if err := os.MkdirAll(g.Root, 0700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(g.Scratch, 0700); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(g.Root, id+".git", "HEAD")); os.IsNotExist(err) {
		if err = g.git(ctx, id, "init", "--bare", "--initial-branch=main").Run(); err != nil {
			return "", core.ErrSource
		}
	}
	dir, err := os.MkdirTemp(g.Scratch, "game-")
	if err != nil {
		return "", err
	}
	if commit == "" {
		return dir, nil
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	cmd := g.git(ctx, id, "archive", "--format=tar", commit)
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	defer func() {
		if !ok {
			stream.Close()
			_ = cmd.Wait()
		}
	}()
	ar := tar.NewReader(stream)
	var total int64
	for {
		item, err := ar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if item.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(item.Name, "/")
		if !core.SafeFile(name) {
			return "", core.ErrDenied
		}
		if item.Typeflag == tar.TypeDir {
			continue
		}
		total += item.Size
		if item.Typeflag != tar.TypeReg || item.Size > core.MaxAsset || total > core.MaxTree {
			return "", core.ErrDenied
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return "", err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		_, err = io.CopyN(f, ar, item.Size)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return "", core.ErrSource
		}
	}
	_, _ = io.Copy(io.Discard, stream)
	if err = cmd.Wait(); err != nil {
		return "", core.ErrSource
	}
	ok = true
	return dir, nil
}
func (g Git) Save(ctx context.Context, id, dir, parent, summary string) (string, error) {
	if !core.ValidID.MatchString(id) || parent != "" && !revision.MatchString(parent) || core.HasSecret([]byte(summary), g.Deny) {
		return "", core.ErrInvalid
	}
	if err := core.Inspect(dir, g.Deny, true); err != nil {
		return "", err
	}
	index := filepath.Join(g.Scratch, "index-"+core.ID())
	defer os.Remove(index)
	defer os.Remove(index + ".lock")
	run := func(args ...string) *exec.Cmd {
		cmd := g.git(ctx, id, append([]string{"--work-tree=" + dir}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
		return cmd
	}
	if err := run("add", "--force", "--all", "--", ".").Run(); err != nil {
		return "", core.ErrSource
	}
	tree, err := run("write-tree").Output()
	if err != nil {
		return "", core.ErrSource
	}
	args := []string{"commit-tree", strings.TrimSpace(string(tree))}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	cmd := run(args...)
	cmd.Stdin = strings.NewReader(core.Clean(summary, 500) + "\n")
	b, err := cmd.Output()
	if err != nil {
		return "", core.ErrSource
	}
	commit := strings.TrimSpace(string(b))
	// Leave the candidate unreferenced until its public endpoint is healthy.
	if !revision.MatchString(commit) {
		return "", core.ErrSource
	}
	return commit, nil
}
func (g Git) SetLive(ctx context.Context, id, commit string) error {
	if !core.ValidID.MatchString(id) || commit != "" && !revision.MatchString(commit) {
		return core.ErrInvalid
	}
	args := []string{"update-ref", "refs/heads/main", commit}
	if commit == "" {
		args = []string{"update-ref", "-d", "refs/heads/main"}
	}
	if g.git(ctx, id, args...).Run() != nil {
		return core.ErrSource
	}
	return nil
}

// Compact packs a game's repository once about 1,000 loose objects pile up.
// Never prune: any released version can be restored later.
func (g Git) Compact(ctx context.Context, id string) error {
	if !core.ValidID.MatchString(id) {
		return core.ErrInvalid
	}
	if _, err := os.Stat(filepath.Join(g.Root, id+".git", "HEAD")); os.IsNotExist(err) {
		return nil
	}
	if g.git(ctx, id, "-c", "gc.auto=1000", "-c", "gc.autoDetach=false", "-c", "gc.pruneExpire=never", "gc", "--auto", "--quiet").Run() != nil {
		return core.ErrSource
	}
	return nil
}
func (g Git) Export(ctx context.Context, id, commit string, out io.Writer) error {
	if !core.ValidID.MatchString(id) || !revision.MatchString(commit) {
		return core.ErrInvalid
	}
	cmd := g.git(ctx, id, "archive", "--format=zip", commit)
	cmd.Stdout = out
	return cmd.Run()
}
func (g Git) Backup(ctx context.Context, p core.Project, commit string) error {
	if !p.Valid() || p.Backup == "" || !revision.MatchString(commit) {
		return core.ErrInvalid
	}
	// Resolve and check visibility on every push. No implicit repository
	// creation, permission changes, force pushes or fallback to public repos.
	cmd := exec.CommandContext(ctx, "gh", "api", "repos/"+p.Backup, "--jq", ".visibility")
	cmd.Env = append(cleanEnv(), "GH_HOST=github.com")
	b, err := cmd.Output()
	if err != nil || !bytes.Equal(bytes.TrimSpace(b), []byte("private")) {
		return core.ErrDenied
	}
	return g.pushBackup(ctx, p.ID, commit, "git@github.com:"+p.Backup+".git")
}

// A private backup may use a different Git object format from a local game.
// Only retry that specific mismatch, never permission or non-fast-forward errors.
func (g Git) pushBackup(ctx context.Context, id, commit, remote string) error {
	push := func(repo Git, source string) (bool, error) {
		cmd := repo.git(ctx, id, "push", remote, source+":refs/heads/acogb-"+id)
		cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes")
		out, err := cmd.CombinedOutput()
		if err == nil {
			return false, nil
		}
		return bytes.Contains(out, []byte("the receiving end does not support this repository's hash algorithm")), core.ErrSource
	}
	if mismatch, err := push(g, commit); !mismatch {
		return err
	}

	// Git's native interchange preserves trees, parents, timestamps and messages.
	// Never rewrite local history. Only this snapshot's ancestors are exported.
	dir, err := os.MkdirTemp(g.Scratch, "incoming-")
	if err != nil {
		return core.ErrSource
	}
	defer os.RemoveAll(dir)
	mirror := Git{Root: dir}
	format := "sha256"
	if len(commit) == 64 {
		format = "sha1"
	}
	if mirror.git(ctx, id, "init", "--bare", "--initial-branch=main", "--object-format="+format).Run() != nil {
		return core.ErrSource
	}
	ref := "refs/acogb/export-" + core.ID()
	if g.git(ctx, id, "update-ref", ref, commit).Run() != nil {
		return core.ErrSource
	}
	defer func() {
		cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer end()
		_ = g.git(cleanup, id, "update-ref", "-d", ref, commit).Run()
	}()
	export := g.git(ctx, id, "fast-export", "--refspec="+ref+":refs/heads/main", ref)
	stream, err := export.StdoutPipe()
	if err != nil || export.Start() != nil {
		return core.ErrSource
	}
	load := mirror.git(ctx, id, "fast-import", "--quiet")
	load.Stdin = stream
	err = load.Run()
	stream.Close()
	if end := export.Wait(); err != nil || end != nil {
		return core.ErrSource
	}
	_, err = push(mirror, "refs/heads/main")
	return err
}
