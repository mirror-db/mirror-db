package main

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestRunVersion(t *testing.T) {
	oldVersion, oldCommit, oldDate := version, commit, date
	version, commit, date = "1.2.3", "abc123", "2026-01-01"
	t.Cleanup(func() { version, commit, date = oldVersion, oldCommit, oldDate })
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, nil, &stdout, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, want := stdout.String(), "gget 1.2.3 abc123 2026-01-01\n"; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}
