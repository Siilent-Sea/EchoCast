//go:build !windows

package ffmpeg

import (
	"os/exec"
	"syscall"
)

type processGroup struct{ pid int }

func prepare(cmd *exec.Cmd) (*processGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &processGroup{}, nil
}
func (g *processGroup) attach(pid int) error { g.pid = pid; return nil }
func (g *processGroup) term()                { syscall.Kill(-g.pid, syscall.SIGTERM) }
func (g *processGroup) kill()                { syscall.Kill(-g.pid, syscall.SIGKILL) }
func (g *processGroup) close()               {}
