//go:build linux

package main

// Linux build = test harness only (Ubuntu uses helpers/linux/tabmon.py). It streams an H.264 file
// and prints input events, so the shared networking/pairing/framing code can be tested against
// the real tablet without a Windows PC.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

type testScreen struct {
	file    string
	fps     int
	stop    atomic.Bool
	restart atomic.Bool
	Events  atomic.Int64
}

func newScreen(o Options) (Screen, error) {
	if o.TestH264 == "" {
		return nil, errors.New("the Linux build is a test harness: pass -test-h264 <file> (use helpers/linux/tabmon.py on Ubuntu)")
	}
	return &testScreen{file: o.TestH264, fps: o.FPS}, nil
}

func (t *testScreen) Describe() string { return "test file " + t.file }

func (t *testScreen) Run(onAU func([]byte)) error {
	data, err := os.ReadFile(t.file)
	if err != nil {
		return err
	}
	var aus [][]byte
	splitAUs(bytes.NewReader(data), func(au []byte) { aus = append(aus, au) })
	if len(aus) == 0 {
		return errors.New("no access units found (encode with access-unit delimiters)")
	}
	keys := 0
	for _, a := range aus {
		if isKey(a) {
			keys++
		}
	}
	logf("test stream: %d access units, %d keyframes", len(aus), keys)
	tick := time.NewTicker(time.Second / time.Duration(t.fps))
	for i := 0; !t.stop.Load(); i = (i + 1) % len(aus) {
		if t.restart.Swap(false) {
			i = 0 // restart from the first (key) frame, like re-creating the encoder
		}
		onAU(aus[i])
		<-tick.C
	}
	return nil
}

func (t *testScreen) Stop()    { t.stop.Store(true) }
func (t *testScreen) Restart() { t.restart.Store(true) }
func (t *testScreen) SetQuality(fps, kbps int) {
	fmt.Printf("QUALITY %d fps %d kbps\n", fps, kbps)
	t.restart.Store(true)
}
func (t *testScreen) Move(x, y float64) {
	t.Events.Add(1)
	fmt.Printf("INPUT move %.3f %.3f\n", x, y)
}
func (t *testScreen) Button(b int, down bool) {
	t.Events.Add(1)
	fmt.Printf("INPUT button %d down=%v\n", b, down)
}
func (t *testScreen) Scroll(dx, dy float64) {
	t.Events.Add(1)
	fmt.Printf("INPUT scroll %.0f %.0f\n", dx, dy)
}

func listMonitors()        { fmt.Println("-list is only available on Windows") }
func hideWindow(*exec.Cmd) {}
func osName() string       { return "Linux test" }

func firstRunSetup(Options) error { return nil }
func installDriverElevated() int  { return 1 }
func screenOff(Screen)            {}
