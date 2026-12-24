package applet

import (
	"encoding/binary"
	"net"
	"syscall"
)

func attach(l Leaf) bool {
	i, e := net.InterfaceByName(l.Dev)
	if e != nil {
		return false
	}
	fd, e := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if e != nil {
		return false
	}
	defer syscall.Close(fd)
	if syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Usec: 50000}) != nil {
		return false
	}
	if syscall.Sendto(fd, packet(i.Index, l.Minor), 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}) != nil {
		return false
	}
	var b [512]byte
	n, _, e := syscall.Recvfrom(fd, b[:], 0)
	return e == nil && n >= 20 && binary.LittleEndian.Uint16(b[4:]) == 2 && binary.LittleEndian.Uint32(b[16:]) == 0
}
