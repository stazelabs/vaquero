//go:build !darwin && !linux

package procs

func parent(int) (int, error) { return 0, ErrUnsupported }
