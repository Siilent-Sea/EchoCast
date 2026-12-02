//go:build !windows

package main

import (
	"errors"
	"net"
	"syscall"
)

func listenConfig() net.ListenConfig { return net.ListenConfig{} }
func processAlive(pid int) bool      { return syscall.Kill(pid, 0) == nil }

func addressInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
