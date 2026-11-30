//go:build darwin || linux

package main

import (
	"bufio"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// isTerminal reports whether fd is a terminal: the one that has termios.
func isTerminal(fd int) bool {
	_, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	return err == nil
}

// readTerminalLine reads one line from the terminal fd (stdin) with echo
// off, and puts the terminal back as it was on every path: a read that
// fails, one that finishes, and a SIGINT, which then ends the process with
// 130 as Ctrl-C does. The line is returned without its line ending.
func readTerminalLine(fd int, in io.Reader) (string, error) {
	old, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return "", err
	}
	quiet := *old
	quiet.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, &quiet); err != nil {
		return "", err
	}
	var once sync.Once
	restore := func() { once.Do(func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, old) }) }
	defer restore()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; ok {
			restore()
			_, _ = os.Stderr.WriteString("\n")
			os.Exit(130)
		}
	}()
	return readLine(bufio.NewReader(in))
}
