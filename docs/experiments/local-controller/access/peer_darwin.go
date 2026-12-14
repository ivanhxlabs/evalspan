package main

import (
 "net"
 "golang.org/x/sys/unix"
)
func peerUID(c *net.UnixConn) (uid uint32, err error) {
 raw, err := c.SyscallConn(); if err != nil {return}
 var op error
 err = raw.Control(func(fd uintptr){x,e := unix.GetsockoptXucred(int(fd),unix.SOL_LOCAL,unix.LOCAL_PEERCRED); op=e; if e == nil {uid=x.Uid}})
 if err==nil {err=op}; return
}
