package upgrade

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func counting(name string, n *int, err error) Task {
	return Task{Name: name, Run: func(context.Context) error { *n++; return err }}
}

func TestRunRecordsSuccess(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	tasks := []Task{counting("a", &n, nil)}
	Run(context.Background(), d, tasks, quiet())
	Run(context.Background(), d, tasks, quiet())
	if n != 1 {
		t.Fatalf("ran %d times, want 1", n)
	}
}

func TestRunRetriesFailure(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n, after int
	tasks := []Task{counting("bad", &n, errors.New("boom")), counting("next", &after, nil)}
	Run(context.Background(), d, tasks, quiet())
	Run(context.Background(), d, tasks, quiet())
	if n != 2 {
		t.Fatalf("failing task ran %d times, want 2", n)
	}
	if after != 1 {
		t.Fatalf("following task ran %d times, want 1", after)
	}
}

func TestMarkAllDoneSkipsTasks(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	tasks := []Task{counting("a", &n, nil), counting("b", &n, nil)}
	if err := MarkAllDone(context.Background(), d, tasks); err != nil {
		t.Fatal(err)
	}
	Run(context.Background(), d, tasks, quiet())
	if n != 0 {
		t.Fatalf("ran %d times, want 0", n)
	}
}
