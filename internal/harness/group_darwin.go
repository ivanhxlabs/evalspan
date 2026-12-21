package harness

import "golang.org/x/sys/unix"

func liveMembers(pgid int) bool {
	return unix.Kill(-pgid, 0) == nil
}
