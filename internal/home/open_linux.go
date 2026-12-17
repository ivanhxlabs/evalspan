package home

import "golang.org/x/sys/unix"

// O_PATH pins the folder without requiring permission to list it.
const directoryAccess = unix.O_PATH
