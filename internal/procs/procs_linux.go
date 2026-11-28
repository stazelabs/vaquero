package procs

func parent(pid int) (int, error) { return procParent("/proc", pid) }
