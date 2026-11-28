package procs

import "golang.org/x/sys/unix"

// parent asks the kernel for pid's kinfo_proc (sysctl kern.proc.pid.{pid}).
// A pid with no process answers no record, which SysctlKinfoProc refuses.
func parent(pid int) (int, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(k.Eproc.Ppid), nil
}
