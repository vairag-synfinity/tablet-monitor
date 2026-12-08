package main

import (
	"os"
	"path/filepath"
	"strings"
)

func settingsDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "tabmon")
}

func setting(name, def string) string {
	b, err := os.ReadFile(filepath.Join(settingsDir(), "gui_"+name))
	if err != nil {
		return def
	}
	return strings.TrimSpace(string(b))
}

func setSetting(name, v string) {
	os.MkdirAll(settingsDir(), 0o700)
	os.WriteFile(filepath.Join(settingsDir(), "gui_"+name), []byte(v), 0o600)
}

// engineArgs turns the window's options into tabmon flags.
func engineArgs(backup, smooth, keepScreen bool) []string {
	args := []string{"-gui"}
	if !backup {
		args = append(args, "-no-backup")
	}
	if smooth {
		args = append(args, "-fps", "60")
	}
	if keepScreen {
		args = append(args, "-keep-screen")
	}
	return args
}
