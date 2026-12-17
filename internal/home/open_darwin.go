package home

import "golang.org/x/sys/unix"

// Looking up a known name needs search permission, not a directory listing.
const directoryAccess = unix.O_SEARCH
