package svc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var ErrNotRunning = errors.New("not running")

type RunningError struct {
	Name string
	PID  int
}

func (e *RunningError) Error() string {
	if e.PID == 0 {
		return e.Name + " already runs"
	}
	return fmt.Sprintf("%s already runs (pid %d)", e.Name, e.PID)
}

type Lock struct{ f *os.File }

func Acquire(name, pidFile string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(pidFile, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			pid, _ := readPID(pidFile)
			return nil, &RunningError{Name: name, PID: pid}
		}
		return nil, fmt.Errorf("lock %s: %w", pidFile, err)
	}
	if err := f.Truncate(0); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func (l *Lock) Release() error {
	err := os.Remove(l.f.Name())
	return errors.Join(err, l.f.Close())
}

func Running(pidFile string) (pid int, ok bool, err error) {
	f, err := os.Open(pidFile)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	switch {
	case err == nil:
		return 0, false, syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	case errors.Is(err, syscall.EWOULDBLOCK):
		pid, _ = readPID(pidFile)
		return pid, true, nil
	default:
		return 0, false, fmt.Errorf("lock %s: %w", pidFile, err)
	}
}

func readPID(pidFile string) (int, error) {
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

type Service struct {
	Name    string
	PIDFile string
	LogFile string
	Args    []string
	Exe     string

	Ready func(ctx context.Context) error
	Wait  time.Duration
}

const poll = 100 * time.Millisecond

func (s Service) wait() time.Duration {
	if s.Wait > 0 {
		return s.Wait
	}
	return 15 * time.Second
}

func (s Service) Start(ctx context.Context) (pid int, err error) {
	if pid, ok, err := Running(s.PIDFile); err != nil {
		return 0, err
	} else if ok {
		return 0, &RunningError{Name: s.Name, PID: pid}
	}
	exe := s.Exe
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return 0, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.LogFile), 0o700); err != nil {
		return 0, err
	}
	logf, err := os.OpenFile(s.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer logf.Close()
	start, _ := logf.Seek(0, io.SeekEnd)

	cmd := exec.Command(exe, s.Args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid = cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	ctx, cancel := context.WithTimeout(ctx, s.wait())
	defer cancel()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case err := <-exited:
			return 0, fmt.Errorf("%s exited (%v):\n%s", s.Name, err, logSince(s.LogFile, start))
		case <-ctx.Done():
			return pid, fmt.Errorf("%s (pid %d) is not ready after %s; see %s", s.Name, pid, s.wait(), s.LogFile)
		case <-tick.C:
		}
		if got, ok, _ := Running(s.PIDFile); !ok || got != pid {
			continue
		}
		if s.Ready == nil || s.Ready(ctx) == nil {
			return pid, nil
		}
	}
}

func (s Service) Stop(ctx context.Context) error {
	pid, ok, err := Running(s.PIDFile)
	if err != nil {
		return err
	}
	if !ok || pid == 0 {
		return fmt.Errorf("%s: %w", s.Name, ErrNotRunning)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return s.waitExit(ctx, pid)
}

func (s Service) waitExit(ctx context.Context, pid int) error {
	ctx, cancel := context.WithTimeout(ctx, s.wait())
	defer cancel()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if got, ok, _ := Running(s.PIDFile); !ok || got != pid {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s (pid %d) still runs after %s; stop it with: kill -9 %d", s.Name, pid, s.wait(), pid)
		case <-tick.C:
		}
	}
}

func Tail(ctx context.Context, path string, w io.Writer, follow bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(w, f); err != nil || !follow {
		return err
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if _, err := io.Copy(w, f); err != nil {
			return err
		}
	}
}

func logSince(path string, offset int64) string {
	b, err := os.ReadFile(path)
	if err != nil || offset > int64(len(b)) {
		return "(no log)"
	}
	b = bytes.TrimSpace(b[offset:])
	lines := bytes.Split(b, []byte("\n"))
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return string(bytes.Join(lines, []byte("\n")))
}
