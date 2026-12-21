package harness

import "golang.org/x/sys/unix"

func LiveMembers(pgid int) bool {
	return unix.Kill(-pgid, 0) == nil
}
