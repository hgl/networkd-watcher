package main

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// networkd's IPv6AddressState can stay "routable" across a renumbering.
// Subscribe to the same link and address multicast groups as networkd.
// Messages are hints only. Never take hook inputs from a raw notification.
func watchLinks(ctx context.Context) (<-chan error, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	addr := unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR}
	if err = unix.Bind(fd, &addr); err != nil {
		unix.Close(fd)
		return nil, err
	}
	sock := os.NewFile(uintptr(fd), "rtnetlink")
	events := make(chan error, 1)
	go func() {
		defer sock.Close()
		stop := context.AfterFunc(ctx, func() { sock.Close() })
		defer stop()
		b := make([]byte, 8192)
		for {
			_, err := sock.Read(b)
			if err != nil && !errors.Is(err, unix.ENOBUFS) {
				select {
				case events <- err:
				case <-ctx.Done():
				}
				return
			}
			// One pending refresh also covers receive-buffer overflows.
			select {
			case events <- nil:
			default:
			}
		}
	}()
	return events, nil
}
