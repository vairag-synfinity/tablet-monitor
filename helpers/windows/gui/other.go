//go:build !windows

package main

// Not Windows: a text version of the window, used to test the engine/status code on Linux.
//   go run ./gui ../build/tabmon-linux -test-h264 file.h264

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
)

func hideConsole(*exec.Cmd) {}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: gui <tabmon binary> [extra flags]")
		os.Exit(2)
	}
	var e Engine
	var st Status
	done := make(chan struct{})
	show := func() { fmt.Printf("[%d] %s | %s\n", st.Color(), st.Title(), st.Detail()) }
	args := append(engineArgs(setting("backup", "1") == "1", false, false), os.Args[2:]...)
	err := e.Start(os.Args[1], args, func(l string) {
		fmt.Println("  >", l)
		if st.Handle(l) {
			show()
		}
	}, func(err error) {
		if err != nil {
			st.State = Failed
		} else {
			st.State = Stopped
		}
		show()
		close(done)
	})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	st.State = Starting
	show()
	go func() { // type a code, or "q" to stop
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			if sc.Text() == "q" {
				e.Stop()
			} else {
				e.Send(sc.Text())
			}
		}
	}()
	<-done
}
