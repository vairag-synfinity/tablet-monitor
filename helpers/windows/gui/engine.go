package main

// Runs tabmon (the engine) in the background and talks to it over stdin/stdout.

import (
	"bufio"
	"io"
	"os/exec"
	"sync"
	"time"
)

type Engine struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

// Start runs exe with args. onLine gets every output line, onExit is called once when it ends.
func (e *Engine) Start(exe string, args []string, onLine func(string), onExit func(error)) error {
	cmd := exec.Command(exe, args...)
	hideConsole(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return err
	}
	e.mu.Lock()
	e.cmd, e.stdin = cmd, in
	e.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			onLine(sc.Text())
		}
	}()
	go func() {
		err := cmd.Wait()
		pw.Close()
		e.mu.Lock()
		e.cmd, e.stdin = nil, nil
		e.mu.Unlock()
		onExit(err)
	}()
	return nil
}

func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cmd != nil
}

// Send writes one line to the engine (the pairing code).
func (e *Engine) Send(line string) {
	e.mu.Lock()
	in := e.stdin
	e.mu.Unlock()
	if in != nil {
		io.WriteString(in, line+"\n")
	}
}

// Stop asks the engine to finish (it turns the extra screen off), and kills it if it doesn't.
func (e *Engine) Stop() {
	e.mu.Lock()
	cmd, in := e.cmd, e.stdin
	e.mu.Unlock()
	if cmd == nil {
		return
	}
	io.WriteString(in, "quit\n")
	go func() {
		time.Sleep(8 * time.Second)
		e.mu.Lock()
		still := e.cmd == cmd
		e.mu.Unlock()
		if still {
			cmd.Process.Kill()
		}
	}()
}
