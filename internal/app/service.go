package app

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jujinkim/abyssal-coop-game-builder/internal/core"
)

func systemdQuote(value string) string {
	return strconv.Quote(strings.ReplaceAll(strings.ReplaceAll(value, "%", "%%"), "$", "$$"))
}
func unitFile(exe, root, path string) string {
	return "[Unit]\nDescription=ACOGB game builder\nAfter=network-online.target\n\n[Service]\nType=simple\nEnvironment=" + systemdQuote("PATH="+path) + "\nExecStart=" + systemdQuote(exe) + " --data " + systemdQuote(root) + " serve\nRestart=on-failure\nRestartSec=10\nUMask=0077\n\n[Install]\nWantedBy=default.target\n"
}
func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
func launchFile(exe, root, path string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>dev.acogb.host</string>
<key>ProgramArguments</key><array><string>%s</string><string>--data</string><string>%s</string><string>serve</string></array>
<key>EnvironmentVariables</key><dict><key>PATH</key><string>%s</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
</dict></plist>`, escape(exe), escape(root), escape(path))
}
func Service(ctx context.Context, root, action string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if action != "install" && action != "remove" && action != "status" {
		return core.ErrInvalid
	}
	path := os.Getenv("PATH")
	command := func(program string, args ...string) error { return exec.CommandContext(ctx, program, args...).Run() }
	save := func(file, contents string) error {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		return os.WriteFile(file, []byte(contents), 0600)
	}
	remove := func(file string) error {
		err := os.Remove(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	switch runtime.GOOS {
	case "windows":
		task := "ACOGB"
		if action == "status" {
			return command("schtasks.exe", "/Query", "/TN", task)
		}
		if action == "remove" {
			return command("schtasks.exe", "/Delete", "/TN", task, "/F")
		}
		return command("schtasks.exe", "/Create", "/SC", "ONLOGON", "/TN", task, "/TR", fmt.Sprintf(`"%s" --data "%s" serve`, exe, root), "/RL", "LIMITED", "/F")
	case "darwin":
		file := filepath.Join(home, "Library", "LaunchAgents", "dev.acogb.host.plist")
		domain := "gui/" + strconv.Itoa(os.Getuid())
		if action == "status" {
			_, err = os.Stat(file)
			return err
		}
		if action == "remove" {
			_ = command("launchctl", "bootout", domain, file)
			return remove(file)
		}
		return save(file, launchFile(exe, root, path))
	case "linux":
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		file := filepath.Join(cfg, "systemd", "user", "acogb.service")
		if action == "status" {
			return command("systemctl", "--user", "is-enabled", "acogb.service")
		}
		if action == "remove" {
			if err = command("systemctl", "--user", "disable", "acogb.service"); err != nil {
				return err
			}
			if err = remove(file); err != nil {
				return err
			}
			return command("systemctl", "--user", "daemon-reload")
		}
		if err = save(file, unitFile(exe, root, path)); err != nil {
			return err
		}
		if err = command("systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		return command("systemctl", "--user", "enable", "acogb.service")
	}
	return core.ErrUnavailable
}
