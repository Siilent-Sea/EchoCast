//go:build darwin || windows

package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
)

func supported(exe string) bool { return helper(exe) != nil }
func runTray(ctx context.Context, exe string, count func() int, notices <-chan string, actions Actions, ready func()) {
	cmd := helper(exe)
	if cmd == nil {
		return
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		scan := bufio.NewScanner(output)
		for scan.Scan() {
			if scan.Text() == "ready" {
				ready()
			} else {
				commandAction(actions, scan.Text())
			}
		}
	}()
	stop := context.AfterFunc(ctx, func() { input.Close(); cmd.Process.Kill() })
	encoder := json.NewEncoder(input)
	updateStatus(ctx, count, notices, func(s Status) error { return encoder.Encode(s) })
	cancel()
	cmd.Wait()
	stop()
	<-readDone
}
