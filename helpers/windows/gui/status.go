package main

// What the window shows, worked out from tabmon's log lines (shared by all platforms, tested on Linux).

import (
	"regexp"
	"strings"
)

type State int

const (
	Stopped State = iota
	Starting
	Setup
	Searching
	Pairing
	Connected
	Reconnecting
	Failed
)

type Status struct {
	State   State
	How     string // "USB cable" / "Wi-Fi 192.168.x.x"
	Backup  string
	Quality string
	Note    string // overrides the normal detail text
	Last    string // last log line (shown if tabmon stops with an error)
}

var (
	reTime      = regexp.MustCompile(`^\d\d:\d\d:\d\d `)
	reConnected = regexp.MustCompile(`(?:connected over|switched to) (.+)$`)
	reQuality   = regexp.MustCompile(`quality: (.+)$`)
	reBackup    = regexp.MustCompile(`backup link ready over (.+)$`)
)

// Handle updates the status from one line of tabmon output. Returns true if something changed.
func (s *Status) Handle(line string) bool {
	t := strings.TrimSpace(reTime.ReplaceAllString(line, ""))
	if t == "" {
		return false
	}
	s.Last = t
	if m := reConnected.FindStringSubmatch(t); m != nil {
		s.How, s.State, s.Note = strings.TrimSpace(m[1]), Connected, ""
		if s.Backup == s.How {
			s.Backup = ""
		}
		return true
	}
	if m := reQuality.FindStringSubmatch(t); m != nil {
		s.Quality = m[1]
		return true
	}
	if m := reBackup.FindStringSubmatch(t); m != nil {
		s.Backup = strings.TrimSpace(m[1])
		return true
	}
	switch {
	case strings.Contains(t, "backup link over") && strings.Contains(t, "lost"):
		s.Backup = ""
	case strings.HasPrefix(t, "first-time setup"), strings.HasPrefix(t, "waiting for the extra screen"):
		s.State, s.Note = Setup, ""
	case strings.HasPrefix(t, "looking for the tablet"):
		s.State, s.Note = Searching, ""
	case strings.Contains(t, "6-digit code"):
		s.State, s.Note = Pairing, ""
	case strings.HasPrefix(t, "paired with"):
		s.State, s.Note = Starting, "Paired. Starting the extra screen..."
	case strings.HasPrefix(t, "connection lost"):
		s.State, s.Note = Reconnecting, ""
	case strings.HasPrefix(t, "ready"):
		s.State, s.Note = Connected, ""
	default:
		return false
	}
	return true
}

// Title is the big status line.
func (s *Status) Title() string {
	switch s.State {
	case Starting:
		return "Starting..."
	case Setup:
		return "Setting up the extra screen..."
	case Searching:
		return "Looking for the tablet..."
	case Pairing:
		return "Pair with the tablet"
	case Connected:
		return "Connected over " + s.How
	case Reconnecting:
		return "Reconnecting..."
	}
	return "Stopped"
}

// Detail is the smaller text under the title.
func (s *Status) Detail() string {
	if s.Note != "" {
		return s.Note
	}
	switch s.State {
	case Stopped:
		return "The extra screen is off."
	case Setup:
		return "First time only. If Windows asks \"Do you want to allow this app to make changes?\", click Yes."
	case Searching:
		return "Plug in the USB cable or join the same Wi-Fi, and open Tablet Monitor on the tablet."
	case Pairing:
		return "Type the 6-digit code shown on the tablet."
	case Reconnecting:
		return "The extra screen stays; it comes back by itself."
	case Connected:
		var parts []string
		if s.Quality != "" {
			parts = append(parts, s.Quality)
		}
		if s.Backup != "" {
			parts = append(parts, "backup: "+s.Backup)
		} else {
			parts = append(parts, "no backup link")
		}
		return strings.Join(parts, " - ") + "\r\nDrag windows onto the tablet screen."
	case Failed:
		return s.Last
	}
	return ""
}

// Color of the status dot: 0 grey, 1 orange, 2 green, 3 red, 4 blue.
func (s *Status) Color() int {
	switch s.State {
	case Starting, Setup, Searching, Reconnecting:
		return 1
	case Connected:
		return 2
	case Failed:
		return 3
	case Pairing:
		return 4
	}
	return 0
}
