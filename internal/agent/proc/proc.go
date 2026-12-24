package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Config struct {
	Binary  string
	Args    []string
	Dir     string
	BaseEnv Env
	Env     map[string]string
	Stderr  io.Writer
}

type Proc struct {
	cmd    *exec.Cmd
	Stdin  io.WriteCloser
	Stdout io.ReadCloser

	tail     *tailBuffer
	waitOnce sync.Once
	done     chan struct{}
	exitCode int
	waitErr  error
}

func Start(cfg Config) (*Proc, error) {
	bin, err := Find(cfg.Binary)
	if err != nil {
		return nil, fmt.Errorf("start %w", err)
	}
	cmd := exec.Command(bin, cfg.Args...)
	cmd.Dir = cfg.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	env, err := cfg.BaseEnv.Build(os.Environ(), cfg.Env)
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", cfg.Binary, err)
	}
	cmd.Env = childEnv(env, bin)
	tail := &tailBuffer{max: 8 << 10}
	if cfg.Stderr != nil {
		cmd.Stderr = io.MultiWriter(cfg.Stderr, tail)
	} else {
		cmd.Stderr = tail
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cfg.Binary, err)
	}
	return &Proc{cmd: cmd, Stdin: stdin, Stdout: stdout, tail: tail, done: make(chan struct{}), exitCode: -1}, nil
}

func (p *Proc) Wait() (exitCode int, err error) {
	p.waitOnce.Do(func() {
		p.waitErr = p.cmd.Wait()
		if p.cmd.ProcessState != nil {
			p.exitCode = p.cmd.ProcessState.ExitCode()
		}
		close(p.done)
	})
	return p.exitCode, p.waitErr
}

func (p *Proc) Done() <-chan struct{} { return p.done }

func (p *Proc) Pid() int { return p.cmd.Process.Pid }

func (p *Proc) StderrTail() string { return strings.TrimSpace(p.tail.String()) }

func (p *Proc) Signal(sig syscall.Signal) {
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
}

func (p *Proc) Stop(ctx context.Context, grace time.Duration) error {
	_ = p.Stdin.Close()
	for _, sig := range []syscall.Signal{0, syscall.SIGTERM, syscall.SIGKILL} {
		if sig != 0 {
			p.Signal(sig)
		}
		t := time.NewTimer(grace)
		select {
		case <-p.done:
			t.Stop()
			return nil
		case <-ctx.Done():
			t.Stop()
			p.Signal(syscall.SIGKILL)
			return ctx.Err()
		case <-t.C:
		}
	}
	return errors.New("proc: process did not exit after SIGKILL")
}

func Version(ctx context.Context, binary string, args ...string) (string, error) {
	return (Env{}).Version(ctx, binary, args...)
}

func Output(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return (Env{}).Output(ctx, binary, args...)
}

func Stdout(ctx context.Context, binary string, args ...string) ([]byte, error) {
	return (Env{}).Stdout(ctx, binary, args...)
}

type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (t *tailBuffer) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(b)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	return len(b), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}
