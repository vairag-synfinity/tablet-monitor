// tabmon: use the Lenovo tablet (Tablet Monitor app) as an extra screen with touch control.
//
//	tabmon                    USB cable if connected, else finds the tablet on Wi-Fi
//	tabmon -host 192.168.7.69
//	tabmon -list              show monitors (Windows)
//	tabmon -monitor 2         use monitor #2 from -list
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Screen is implemented per platform: it captures + encodes one monitor and injects mouse input there.
type Screen interface {
	Describe() string
	// Run captures and encodes until Stop; it calls onAU for every H.264 access unit (Annex B).
	Run(onAU func(au []byte)) error
	Stop()
	// Restart re-creates the encoder so the next frame is a keyframe (used after reconnecting).
	Restart()
	// SetQuality changes frame rate / bitrate (cable <-> Wi-Fi) and restarts the encoder.
	SetQuality(fps, kbps int)
	Move(nx, ny float64) // normalized 0..1 inside the shared monitor
	Button(b int, down bool)
	Scroll(dx, dy float64) // pixels, finger direction already applied (positive dy = content moves up)
}

type Options struct {
	Host     string
	W, H     int
	FPS      int
	Kbps     int
	Monitor  int
	List     bool
	TestH264 string // Linux test only: stream this H.264 file instead of capturing
}

// ---------------------------------------------------------------- input from the user

// guiMode: started by the Tablet Monitor window (-gui). Lines on stdin are the pairing code or
// "quit"; stdin closing (the window went away) also means quit.
var guiMode bool
var inputLines = make(chan string, 8)
var quitHook atomic.Pointer[func()]

func startInput() {
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			t := strings.TrimSpace(sc.Text())
			if guiMode && t == "quit" {
				break
			}
			select {
			case inputLines <- t:
			default:
			}
		}
		if guiMode {
			if f := quitHook.Load(); f != nil {
				(*f)()
			}
			os.Exit(0)
		}
	}()
}

// readLine waits for one line typed by the user (or sent by the window).
func readLine() string { return <-inputLines }

func logf(format string, a ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

// ---------------------------------------------------------------- config (token, last address)

func cfgDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "tabmon")
}

func cfgGet(name string) string {
	b, _ := os.ReadFile(filepath.Join(cfgDir(), name))
	return strings.TrimSpace(string(b))
}

func cfgSet(name, v string) {
	os.MkdirAll(cfgDir(), 0o700)
	os.WriteFile(filepath.Join(cfgDir(), name), []byte(v), 0o600)
}

// ---------------------------------------------------------------- finding the tablet

func adbPath() string {
	exe, _ := os.Executable()
	for _, n := range []string{"adb.exe", "adb", filepath.Join("platform-tools", "adb.exe"), filepath.Join("platform-tools", "adb")} {
		p := filepath.Join(filepath.Dir(exe), n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	return ""
}

func runQuiet(timeout time.Duration, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return strings.TrimSpace(out.String()), err
	case <-time.After(timeout):
		cmd.Process.Kill()
		return "", errors.New("timeout")
	}
}

// usbReady reports whether adb sees the tablet over the USB cable.
func usbReady() bool {
	adb := adbPath()
	if adb == "" {
		return false
	}
	st, _ := runQuiet(3*time.Second, adb, "get-state")
	return st == "device"
}

// prepareUSB forwards the tablet port through adb and (optionally) brings the app to the front.
func prepareUSB(openApp bool) bool {
	adb := adbPath()
	if _, err := runQuiet(5*time.Second, adb, "forward", "tcp:8443", "tcp:8443"); err != nil {
		return false
	}
	if openApp {
		runQuiet(5*time.Second, adb, "shell", "-n", "input", "keyevent", "KEYCODE_WAKEUP")
		runQuiet(5*time.Second, adb, "shell", "-n", "am", "start", "-n", "com.vairag.tabletmonitor/.MainActivity")
	}
	return true
}

// ---------------------------------------------------------------- H.264 access-unit splitting

// splitAUs reads an Annex B stream that has access-unit delimiters (NAL type 9) and calls
// emit once per complete access unit.
func splitAUs(r io.Reader, emit func([]byte)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var cur []byte
	buf := make([]byte, 64*1024)
	scanFrom := 0
	for {
		n, err := br.Read(buf)
		if n > 0 {
			cur = append(cur, buf[:n]...)
			for {
				// find the next AUD start code after the beginning of the current AU
				// (skip the delimiter the current AU starts with: search from byte 5)
				i := findAUD(cur, max(scanFrom, 5))
				if i < 0 {
					scanFrom = max(len(cur)-5, 5)
					break
				}
				au := make([]byte, i)
				copy(au, cur[:i])
				if hasStartCode(au) {
					emit(au)
				}
				cur = cur[i:]
				scanFrom = 5
			}
			if len(cur) > 8<<20 { // corrupt stream guard
				cur, scanFrom = nil, 0
			}
		}
		if err != nil {
			if len(cur) > 0 && hasStartCode(cur) {
				emit(cur)
			}
			return err
		}
	}
}

func hasStartCode(b []byte) bool { return len(b) > 4 && b[0] == 0 && b[1] == 0 }

// findAUD returns the index of a 00 00 00 01 09 / 00 00 01 09 sequence at or after from.
func findAUD(b []byte, from int) int {
	for i := from; i+3 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 {
			if b[i+2] == 1 && b[i+3]&0x1f == 9 {
				if i > 0 && b[i-1] == 0 {
					return i - 1
				}
				return i
			}
		}
	}
	return -1
}

// isKey reports whether the access unit contains an IDR slice (NAL type 5).
func isKey(au []byte) bool {
	for i := 0; i+3 < len(au); i++ {
		if au[i] == 0 && au[i+1] == 0 && au[i+2] == 1 && au[i+3]&0x1f == 5 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- main

func main() {
	var o Options
	flag.StringVar(&o.Host, "host", "", "tablet Wi-Fi address (default: found automatically); the USB cable is still preferred")
	size := flag.String("size", "1280x720", "stream size sent to the tablet")
	flag.IntVar(&o.FPS, "fps", 30, "frames per second (30 or 60)")
	flag.IntVar(&o.Kbps, "bitrate", 0, "video bitrate in kbit/s (default: 4000 over USB, 3000 over Wi-Fi)")
	flag.IntVar(&o.Monitor, "monitor", 0, "monitor number from -list (default: the virtual display)")
	flag.BoolVar(&o.List, "list", false, "list monitors and exit")
	keepScreen := flag.Bool("keep-screen", false, "leave the extra screen on after closing tabmon")
	noBackup := flag.Bool("no-backup", false, "don't keep a standby link on the other path (cable/Wi-Fi)")
	flag.StringVar(&o.TestH264, "test-h264", "", "testing only: send this H.264 file")
	installDriver := flag.Bool("install-driver", false, "internal: first-run setup step that needs admin rights")
	flag.BoolVar(&guiMode, "gui", false, "internal: started by the Tablet Monitor window")
	flag.Parse()
	if *installDriver {
		os.Exit(installDriverElevated())
	}
	startInput()
	fmt.Sscanf(*size, "%dx%d", &o.W, &o.H)
	fixedKbps := o.Kbps
	quality := func(usb bool) (int, int) {
		switch {
		case fixedKbps > 0:
			return o.FPS, fixedKbps
		case usb:
			return o.FPS, 4000
		}
		return min(o.FPS, 30), 3000 // this tablet's 2.4 GHz Wi-Fi can't carry more smoothly
	}

	if o.List {
		listMonitors()
		return
	}
	// First run: create the extra screen (installs the virtual screen driver, asks for admin once).
	if err := firstRunSetup(o); err != nil {
		logf("%v", err)
		pause()
		os.Exit(1)
	}
	beacon := startBeacon()

	// Connect (and pair if needed) before sharing the screen.
	var scrMu sync.Mutex
	var scr Screen
	links := &Links{}
	links.onText = func(l *Link, t string) {
		scrMu.Lock()
		s := scr
		scrMu.Unlock()
		if s == nil {
			return
		}
		switch {
		case t == "key":
			s.Restart()
		case t == "pong":
		case strings.HasPrefix(t, "fps:"):
			l.LastFPS, _ = strconv.Atoi(strings.Split(t, ":")[1])
		case strings.HasPrefix(t, "m:"):
			p := strings.Split(t, ":")
			if len(p) == 3 {
				x, _ := strconv.Atoi(p[1])
				y, _ := strconv.Atoi(p[2])
				s.Move(float64(x)/65535, float64(y)/65535)
			}
		case strings.HasPrefix(t, "d:"), strings.HasPrefix(t, "u:"):
			b, _ := strconv.Atoi(t[2:])
			s.Button(b, t[0] == 'd')
		case strings.HasPrefix(t, "s:"):
			p := strings.Split(t, ":")
			if len(p) == 3 {
				dx, _ := strconv.ParseFloat(p[1], 64)
				dy, _ := strconv.ParseFloat(p[2], 64)
				s.Scroll(dx, dy)
			}
		}
	}
	links.onSwitch = func(l *Link) {
		scrMu.Lock()
		defer scrMu.Unlock()
		s := scr
		if s == nil {
			return
		}
		fps, kbps := quality(l.USB)
		if fps != o.FPS || kbps != o.Kbps {
			o.FPS, o.Kbps = fps, kbps
			logf("quality: %d fps, %d kbit/s", fps, kbps)
			s.SetQuality(fps, kbps)
		} else {
			s.Restart() // fresh keyframe for the new link
		}
	}

	name := hostName() + " (" + osName() + ")"
	wifiIP := func() string {
		if o.Host != "" {
			return o.Host
		}
		if ip := beacon.IP(); ip != "" {
			return ip
		}
		return cfgGet("last_host")
	}
	dial := func(host string, standby bool) (*Link, error) {
		l := newLink(host, o.W, o.H)
		if err := l.Connect(name, standby); err != nil {
			if errors.Is(err, errPairing) {
				logf("%v", err)
				pause()
				os.Exit(1)
			}
			return nil, err
		}
		if !l.USB {
			cfgSet("last_host", host)
		}
		links.Add(l, !standby)
		return l, nil
	}
	connectActive := func(quiet bool) *Link {
		var hosts []string
		if usbReady() && prepareUSB(true) {
			hosts = append(hosts, "127.0.0.1")
		}
		ip := wifiIP()
		if ip == "" && len(hosts) == 0 {
			ip = beacon.Wait(3 * time.Second)
		}
		if ip != "" {
			hosts = append(hosts, ip)
		}
		if len(hosts) == 0 && !quiet {
			logf("looking for the tablet... plug in the USB cable or join the same Wi-Fi, and open Tablet Monitor")
		}
		for _, h := range hosts {
			l, err := dial(h, false)
			if err == nil {
				return l
			}
			if !quiet {
				logf("can't reach the tablet over %s: %v", newLink(h, 0, 0).How, err)
			}
		}
		return nil
	}

	var first *Link
	for first == nil {
		if first = connectActive(false); first == nil {
			time.Sleep(2 * time.Second)
		}
	}
	logf("connected over %s", first.How)
	o.FPS, o.Kbps = quality(first.USB)
	logf("quality: %d fps, %d kbit/s", o.FPS, o.Kbps)

	s, err := newScreen(o)
	if err != nil {
		logf("%v", err)
		pause()
		os.Exit(1)
	}
	scrMu.Lock()
	scr = s
	scrMu.Unlock()
	logf("sharing: %s", s.Describe())

	// Maintainer: reconnects, keeps the standby link warm, moves back to the cable when it returns.
	go func() {
		nextStandby := time.Time{}
		for range time.Tick(500 * time.Millisecond) {
			a, sb := links.Active(), links.Standby()
			if a == nil {
				if connectActive(true) == nil {
					time.Sleep(time.Second)
				}
				continue
			}
			if sb != nil {
				if !a.USB && sb.USB {
					links.Promote("USB cable is back")
				}
				continue
			}
			if *noBackup || time.Now().Before(nextStandby) {
				continue
			}
			host := ""
			if a.USB {
				host = wifiIP()
			} else if usbReady() && prepareUSB(false) {
				host = "127.0.0.1"
			}
			if host == "" {
				nextStandby = time.Now().Add(2 * time.Second)
				continue
			}
			if l, err := dial(host, true); err == nil {
				logf("backup link ready over %s", l.How)
			} else {
				nextStandby = time.Now().Add(3 * time.Second) // e.g. Wi-Fi off: try again later
			}
		}
	}()
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			links.Ping()
		}
	}()
	go func() {
		for range time.Tick(30 * time.Second) {
			if a := links.Active(); a != nil {
				logf("tablet showing %d fps over %s", a.LastFPS, a.How)
			}
		}
	}()

	// Closing: the X button, Ctrl+C, logging off or shutting down all end up here. Stop capturing and
	// switch the extra screen off (unless -keep-screen), so windows go back to the main screen.
	var once sync.Once
	shutdown := func() {
		once.Do(func() {
			s.Stop()
			if !*keepScreen {
				screenOff(s)
			}
			logf("stopped")
		})
	}
	quitHook.Store(&shutdown)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		shutdown()
		os.Exit(0)
	}()

	logf("ready - drag windows onto the tablet screen, or use touch on the tablet")
	logf("to stop: close this window or press Ctrl+C (the extra screen turns off)")
	err = s.Run(func(au []byte) { links.SendVideo(au, isKey(au)) })
	shutdown()
	if err != nil {
		logf("capture stopped: %v", err)
		pause()
	}
}

func hostName() string {
	h, err := os.Hostname()
	if err != nil {
		return "Computer"
	}
	return h
}

// pause keeps the console window open when the app was started by double-click.
func pause() {
	if osName() == "Windows" && !guiMode {
		fmt.Print("Press Enter to close...")
		readLine()
	}
}
