package ffmpeg

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"time"
)

const tailLimit = 64 << 10

type tail struct {
	data     []byte
	callback func([]byte)
}

func (t *tail) Write(p []byte) (int, error) {
	if t.callback != nil {
		t.callback(p)
	}
	if len(p) >= tailLimit {
		t.data = append(t.data[:0], p[len(p)-tailLimit:]...)
	} else {
		if excess := len(t.data) + len(p) - tailLimit; excess > 0 {
			copy(t.data, t.data[excess:])
			t.data = t.data[:len(t.data)-excess]
		}
		t.data = append(t.data, p...)
	}
	return len(p), nil
}

type Result struct {
	Stdout, Stderr string
	Finalization   string
}
type Supervisor struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	active map[int]bool
	closed bool
	wait   sync.WaitGroup
}

func New(ctx context.Context) *Supervisor {
	ctx, cancel := context.WithCancel(ctx)
	return &Supervisor{ctx: ctx, cancel: cancel, active: map[int]bool{}}
}
func (s *Supervisor) Active() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.active) }
func (s *Supervisor) Close() {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wait.Wait()
}
func (s *Supervisor) RunCancellable(ctx context.Context, path string, args []string, input io.Reader, onStdout, onStderr func([]byte)) (Result, error) {
	return s.run(ctx, path, append([]string{"-nostdin"}, args...), input, nil, false, onStdout, onStderr)
}
func (s *Supervisor) RunProbe(ctx context.Context, path string, args []string, input io.Reader) (Result, error) {
	return s.run(ctx, path, args, input, nil, false, nil, nil)
}
func (s *Supervisor) Recording() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, recording := range s.active {
		if recording {
			return true
		}
	}
	return false
}
func (s *Supervisor) RunInteractiveRecorder(ctx context.Context, path string, args []string) (Result, error) {
	return s.run(ctx, path, args, nil, nil, true, nil, nil)
}

// Capture writes the muxed output to a file opened by the rooted caller.
func (s *Supervisor) Capture(ctx context.Context, path string, args []string, output io.Writer) (Result, error) {
	return s.run(ctx, path, args, nil, output, true, nil, nil)
}
func (s *Supervisor) Output(ctx context.Context, path string, args []string, input io.Reader, output io.Writer) (Result, error) {
	return s.run(ctx, path, append([]string{"-nostdin"}, args...), input, output, false, nil, nil)
}
func (s *Supervisor) run(ctx context.Context, path string, args []string, input io.Reader, output io.Writer, interactive bool, onStdout, onStderr func([]byte)) (Result, error) {
	if path == "" {
		return Result{}, errors.New("media tool unavailable")
	}
	cmd := exec.Command(path, args...)
	cmd.WaitDelay = 2 * time.Second
	stdout, stderr := &tail{callback: onStdout}, &tail{callback: onStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if output != nil {
		cmd.Stdout = output
	}
	cmd.Stdin = input
	var stdin io.WriteCloser
	var err error
	if interactive {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return Result{}, err
		}
		defer stdin.Close()
	}
	group, err := prepare(cmd)
	if err != nil {
		return Result{}, err
	}
	defer group.close()
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil || ctx.Err() != nil {
		s.mu.Unlock()
		return Result{}, context.Canceled
	}
	if err = cmd.Start(); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	pid := cmd.Process.Pid
	s.active[pid] = interactive
	s.wait.Add(1)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.active, pid); s.mu.Unlock(); s.wait.Done() }()
	if err = group.attach(pid); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return Result{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finalization := "natural"
	select {
	case err = <-done:
	case <-ctx.Done():
		finalization, err = terminate(group, stdin, done)
	case <-s.ctx.Done():
		finalization, err = terminate(group, stdin, done)
	}
	return Result{Stdout: string(stdout.data), Stderr: string(stderr.data), Finalization: finalization}, err
}
func terminate(group *processGroup, stdin io.WriteCloser, done <-chan error) (string, error) {
	if stdin != nil {
		_, writeErr := io.WriteString(stdin, "q\n")
		stdin.Close()
		if err, ok := waitFor(done, 5*time.Second); ok {
			if writeErr == nil && err == nil {
				return "graceful_q", nil
			}
			return "interrupted", err
		}
		group.term()
		if err, ok := waitFor(done, 2*time.Second); ok {
			return "signal_term", err
		}
	}
	group.kill()
	<-done
	return "signal_kill", context.Canceled
}
func waitFor(done <-chan error, d time.Duration) (error, bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case err := <-done:
		return err, true
	case <-timer.C:
		return nil, false
	}
}
