//go:build windows

package main

// Windows: finds the extra (virtual or dummy-plug) monitor, captures it with ffmpeg (gdigrab),
// encodes H.264 with the GPU when possible, and moves the real mouse with SendInput.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	pEnumDisplayMonitors    = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW        = user32.NewProc("GetMonitorInfoW")
	pEnumDisplayDevicesW    = user32.NewProc("EnumDisplayDevicesW")
	pSendInput              = user32.NewProc("SendInput")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pSetProcessDpiAwareness = user32.NewProc("SetProcessDpiAwarenessContext")
)

type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfoEx struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
	SzDevice  [32]uint16
}

type displayDevice struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

type monitor struct {
	Index   int
	Device  string
	Adapter string
	R       rect
	Primary bool
	Virtual bool
}

func (m monitor) W() int { return int(m.R.Right - m.R.Left) }
func (m monitor) H() int { return int(m.R.Bottom - m.R.Top) }

func init() {
	// Physical pixels everywhere (otherwise scaled monitors report wrong sizes).
	if pSetProcessDpiAwareness.Find() == nil {
		pSetProcessDpiAwareness.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	}
}

func adapterFor(device string) string {
	for i := uint32(0); ; i++ {
		var dd displayDevice
		dd.Cb = uint32(unsafe.Sizeof(dd))
		r, _, _ := pEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if r == 0 {
			return ""
		}
		if syscall.UTF16ToString(dd.DeviceName[:]) == device {
			return syscall.UTF16ToString(dd.DeviceString[:])
		}
	}
}

func monitors() []monitor {
	var out []monitor
	cb := syscall.NewCallback(func(hmon, hdc, lprc, lparam uintptr) uintptr {
		var mi monitorInfoEx
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
		dev := syscall.UTF16ToString(mi.SzDevice[:])
		ad := adapterFor(dev)
		l := strings.ToLower(ad)
		virt := false
		for _, k := range []string{"virtual", "idd", "parsec", "usbmmidd", "dummy", "spacedesk", "deskreen"} {
			if strings.Contains(l, k) {
				virt = true
			}
		}
		out = append(out, monitor{Index: len(out) + 1, Device: dev, Adapter: ad, R: mi.RcMonitor,
			Primary: mi.DwFlags&1 != 0, Virtual: virt})
		return 1
	})
	pEnumDisplayMonitors.Call(0, 0, cb, 0)
	return out
}

func listMonitors() {
	for _, m := range monitors() {
		tag := ""
		if m.Primary {
			tag += " [main]"
		}
		if m.Virtual {
			tag += " [virtual]"
		}
		fmt.Printf("%d) %dx%d at (%d,%d)  %s  %s%s\n", m.Index, m.W(), m.H(), m.R.Left, m.R.Top, m.Device, m.Adapter, tag)
	}
}

func pickMonitor(want int) (monitor, error) {
	ms := monitors()
	if want > 0 {
		for _, m := range ms {
			if m.Index == want {
				return m, nil
			}
		}
		return monitor{}, fmt.Errorf("no monitor %d (run tabmon -list)", want)
	}
	for _, m := range ms {
		if m.Virtual {
			return m, nil
		}
	}
	if len(ms) == 2 { // e.g. an HDMI dummy plug: use the one that isn't the main screen
		for _, m := range ms {
			if !m.Primary {
				return m, nil
			}
		}
	}
	return monitor{}, errors.New("no extra screen found.\n" +
		"  Install the free Virtual Display Driver (see README.txt) or plug in an HDMI dummy plug,\n" +
		"  then run again. To choose a screen yourself: tabmon -list, then tabmon -monitor N")
}

// ---------------------------------------------------------------- capture + encode

type winScreen struct {
	o             Options
	mon           monitor
	ffmpeg        string
	enc           string
	scale         float64
	offX, offY    float64 // letterbox offset inside the stream
	mu            sync.Mutex
	cmd           *exec.Cmd
	stop, restart atomic.Bool
}

func newScreen(o Options) (Screen, error) {
	m, err := pickMonitor(o.Monitor)
	if err != nil {
		return nil, err
	}
	ff := findFFmpeg()
	if ff == "" {
		return nil, errors.New("ffmpeg.exe not found: put it next to tabmon.exe (see README.txt)")
	}
	s := &winScreen{o: o, mon: m, ffmpeg: ff}
	s.scale = min(float64(o.W)/float64(m.W()), float64(o.H)/float64(m.H()))
	s.offX = (float64(o.W) - float64(m.W())*s.scale) / 2
	s.offY = (float64(o.H) - float64(m.H())*s.scale) / 2
	s.enc = s.pickEncoder()
	return s, nil
}

func findFFmpeg() string {
	exe, _ := os.Executable()
	p := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

var encoderOpts = map[string][]string{
	"h264_qsv":   {"-preset", "veryfast", "-look_ahead", "0", "-async_depth", "1", "-profile:v", "main"},
	"h264_nvenc": {"-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-delay", "0", "-profile:v", "main"},
	"h264_amf":   {"-usage", "ultralowlatency", "-quality", "speed", "-profile:v", "main"},
	"h264_mf":    {"-hw_encoding", "1", "-rate_control", "cbr", "-scenario", "display_remoting"},
	"libx264":    {"-preset", "ultrafast", "-tune", "zerolatency", "-profile:v", "baseline"},
}

// pickEncoder tries GPU encoders first (Intel, NVIDIA, AMD, Windows built-in), then software.
func (s *winScreen) pickEncoder() string {
	for _, e := range []string{"h264_qsv", "h264_nvenc", "h264_amf", "h264_mf"} {
		args := []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=black:s=320x180:r=30",
			"-frames:v", "5", "-vf", "format=nv12", "-c:v", e}
		args = append(args, encoderOpts[e]...)
		args = append(args, "-f", "null", "-")
		if _, err := runQuiet(15*time.Second, s.ffmpeg, args...); err == nil {
			return e
		}
	}
	return "libx264"
}

func (s *winScreen) Describe() string {
	kind := "GPU"
	if s.enc == "libx264" {
		kind = "CPU"
	}
	return fmt.Sprintf("monitor %d (%dx%d, %s) with %s encoder (%s)", s.mon.Index, s.mon.W(), s.mon.H(), s.mon.Adapter, kind, s.enc)
}

func (s *winScreen) args() []string {
	s.mu.Lock()
	o, m := s.o, s.mon
	s.mu.Unlock()
	pix := "nv12"
	if s.enc == "libx264" {
		pix = "yuv420p"
	}
	vf := fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:flags=fast_bilinear,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,format=%s",
		o.W, o.H, o.W, o.H, pix)
	a := []string{"-hide_banner", "-loglevel", "error", "-fflags", "nobuffer",
		"-f", "gdigrab", "-framerate", fmt.Sprint(o.FPS), "-draw_mouse", "1",
		"-offset_x", fmt.Sprint(m.R.Left), "-offset_y", fmt.Sprint(m.R.Top),
		"-video_size", fmt.Sprintf("%dx%d", m.W(), m.H()), "-i", "desktop",
		"-vf", vf, "-c:v", s.enc}
	a = append(a, encoderOpts[s.enc]...)
	a = append(a, "-g", fmt.Sprint(o.FPS*2), "-bf", "0",
		"-b:v", fmt.Sprintf("%dk", o.Kbps), "-maxrate", fmt.Sprintf("%dk", o.Kbps), "-bufsize", fmt.Sprintf("%dk", o.Kbps/2),
		"-bsf:v", "h264_metadata=aud=insert", "-flush_packets", "1", "-f", "h264", "pipe:1")
	return a
}

func (s *winScreen) Run(onAU func([]byte)) error {
	fails := 0
	for !s.stop.Load() {
		cmd := exec.Command(s.ffmpeg, s.args()...)
		hideWindow(cmd)
		cmd.Stderr = os.Stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		s.mu.Lock()
		s.cmd = cmd
		s.mu.Unlock()
		started := time.Now()
		splitAUs(out, onAU)
		cmd.Wait()
		if s.stop.Load() {
			break
		}
		if s.restart.Swap(false) {
			continue // asked for a fresh keyframe
		}
		if time.Since(started) < 3*time.Second {
			fails++
			if fails >= 5 {
				return errors.New("ffmpeg keeps stopping; see the messages above")
			}
		} else {
			fails = 0
		}
		time.Sleep(time.Second)
	}
	return nil
}

func (s *winScreen) kill() {
	s.mu.Lock()
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	s.mu.Unlock()
}

func (s *winScreen) Stop() { s.stop.Store(true); s.kill() }

func (s *winScreen) SetQuality(fps, kbps int) {
	s.mu.Lock()
	s.o.FPS, s.o.Kbps = fps, kbps
	s.mu.Unlock()
	s.Restart()
}
func (s *winScreen) Restart() { s.restart.Store(true); s.kill() }

// ---------------------------------------------------------------- mouse input

type mouseInput struct {
	Dx, Dy    int32
	MouseData uint32
	DwFlags   uint32
	Time      uint32
	ExtraInfo uintptr
}

type input struct {
	Type uint32
	Mi   mouseInput
}

const (
	mMove        = 0x0001
	mLeftDown    = 0x0002
	mLeftUp      = 0x0004
	mRightDown   = 0x0008
	mRightUp     = 0x0010
	mMiddleDown  = 0x0020
	mMiddleUp    = 0x0040
	mWheel       = 0x0800
	mHWheel      = 0x1000
	mVirtualDesk = 0x4000
	mAbsolute    = 0x8000
)

func sendMouse(mi mouseInput) {
	in := input{Type: 0, Mi: mi}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func metric(i int) int { r, _, _ := pGetSystemMetrics.Call(uintptr(i)); return int(int32(r)) }

func (s *winScreen) Move(nx, ny float64) {
	// tablet point (0..1 of the stream) -> pixel on the shared monitor (undo letterbox + scale)
	px := (nx*float64(s.o.W) - s.offX) / s.scale
	py := (ny*float64(s.o.H) - s.offY) / s.scale
	px = max(0, min(px, float64(s.mon.W()-1)))
	py = max(0, min(py, float64(s.mon.H()-1)))
	x := float64(s.mon.R.Left) + px
	y := float64(s.mon.R.Top) + py
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79) // virtual desktop
	ax := int32((x - float64(vx)) * 65535 / float64(max(vw-1, 1)))
	ay := int32((y - float64(vy)) * 65535 / float64(max(vh-1, 1)))
	sendMouse(mouseInput{Dx: ax, Dy: ay, DwFlags: mMove | mAbsolute | mVirtualDesk})
}

func (s *winScreen) Button(b int, down bool) {
	f := map[int][2]uint32{1: {mLeftDown, mLeftUp}, 2: {mMiddleDown, mMiddleUp}, 3: {mRightDown, mRightUp}}[b]
	if f[0] == 0 {
		return
	}
	if down {
		sendMouse(mouseInput{DwFlags: f[0]})
	} else {
		sendMouse(mouseInput{DwFlags: f[1]})
	}
}

func (s *winScreen) Scroll(dx, dy float64) {
	// Windows: positive wheel = scroll up. Finger moving up (dy > 0 here) should scroll content down.
	if d := int32(-dy * 3); d != 0 {
		sendMouse(mouseInput{MouseData: uint32(d), DwFlags: mWheel})
	}
	if d := int32(dx * 3); d != 0 {
		sendMouse(mouseInput{MouseData: uint32(d), DwFlags: mHWheel})
	}
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func osName() string { return "Windows" }
