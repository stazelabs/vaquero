//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The helper process of TestPromptRestoresEchoOnEverySignal: it reads one
// line with echo off, on the terminal it was given as standard input.
func TestEchoHelperProcess(t *testing.T) {
	if os.Getenv("VQ_ECHO_HELPER") != "1" {
		t.Skip("helper")
	}
	_, _ = readTerminalLine(0, os.Stdin)
	os.Exit(0)
}

// A signal during the prompt leaves the terminal with echo on and ends the
// process by that signal (VAQ-310).
func TestPromptRestoresEchoOnEverySignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		t.Run(sig.String(), func(t *testing.T) {
			_, slave := openPty(t)
			fd := int(slave.Fd())
			cmd := exec.Command(os.Args[0], "-test.run=^TestEchoHelperProcess$")
			cmd.Env = append(os.Environ(), "VQ_ECHO_HELPER=1")
			cmd.Stdin = slave
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			defer func() { _ = cmd.Process.Kill() }()
			deadline := time.Now().Add(10 * time.Second)
			for {
				tm, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
				if err != nil {
					t.Fatal(err)
				}
				if tm.Lflag&unix.ECHO == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("echo never went off")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					t.Fatalf("the helper ended with %v", err)
				}
				ws, ok := ee.Sys().(syscall.WaitStatus)
				switch {
				case sig == syscall.SIGQUIT && ok && ws.Exited() && ws.ExitStatus() == 2:
					// Go's own default for SIGQUIT: a goroutine dump, exit 2.
				case !ok || !ws.Signaled() || ws.Signal() != sig:
					t.Fatalf("ended with %v, want signal %v", ee, sig)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the helper didn't end")
			}
			tm, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
			if err != nil {
				t.Fatal(err)
			}
			if tm.Lflag&unix.ECHO == 0 {
				t.Fatal("echo is still off")
			}
		})
	}
}
