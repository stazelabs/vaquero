//go:build darwin || linux

package main

import (
	"bufio"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// isTerminal reports whether fd is a terminal: the one that has termios.
func isTerminal(fd int) bool {
	_, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	return err == nil
}

// quitSignals are the signals that end a password prompt: each restores
// the terminal first.
var quitSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// readTerminalLine reads one line from the terminal fd (stdin) with echo
// off, and puts the terminal back as it was on every path: a read that
// fails, one that finishes, and SIGINT, SIGTERM, SIGHUP or SIGQUIT, caught
// before echo goes off. A signal restores the terminal, then takes its
// default course again, so the process ends as that signal ends it (Ctrl-C
// shows as 130). The line is returned without its line ending.
func readTerminalLine(fd int, in io.Reader) (string, error) {
	old, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return "", err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, quitSignals...)
	defer signal.Stop(sig)
	var once sync.Once
	restore := func() { once.Do(func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, old) }) }
	defer restore()
	go func() {
		s, ok := <-sig
		if !ok {
			return
		}
		restore()
		_, _ = os.Stderr.WriteString("\n")
		signal.Reset(s)
		if n, isSys := s.(syscall.Signal); isSys {
			_ = syscall.Kill(os.Getpid(), n)
			time.Sleep(time.Second) // the default action should have ended us
			os.Exit(128 + int(n))
		}
		os.Exit(130)
	}()
	quiet := *old
	quiet.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, &quiet); err != nil {
		return "", err
	}
	return readLine(bufio.NewReader(in))
}
