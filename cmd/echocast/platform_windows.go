package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"net"
	"syscall"
)

func listenConfig() net.ListenConfig {
	return net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if ctrl := c.Control(func(fd uintptr) { err = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, -5, 1) }); ctrl != nil {
			return ctrl
		}
		return err
	}}
}
func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	value, err := windows.WaitForSingleObject(h, 0)
	return err == nil && value == uint32(windows.WAIT_TIMEOUT)
}

func addressInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES)
}
