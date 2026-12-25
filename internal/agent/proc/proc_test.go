package proc

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestStopKillsStuckProcess(t *testing.T) {
	p, err := Start(Config{Binary: "sh", Args: []string{"-c", "trap '' TERM; sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout); _, _ = p.Wait() }()
	start := time.Now()
	if err := p.Stop(context.Background(), 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Stop took %v", d)
	}
}
