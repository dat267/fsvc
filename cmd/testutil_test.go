package cmd

import (
	"bytes"
	"os"
	"testing"
	"time"
)

// setNow pins the clock for the duration of the test so time-sensitive
// commands behave deterministically regardless of when the suite runs.
func setNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

// captureStdout runs fn and returns everything written to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("failed to close pipe writer: %v", err)
	}
	os.Stdout = old
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("failed to read captured output: %v", err)
	}
	return buf.String()
}

// putRecord is a PUT body captured by a test server.
type putRecord struct {
	Path string
	Body string
}

// clearTimeZone pins an empty --time-zone for the duration of a test, so the
// account timezone is inferred from ticket dates rather than the environment.
func clearTimeZone(t *testing.T) {
	t.Helper()
	old := tz
	tz = ""
	t.Cleanup(func() { tz = old })
}

// setAwaitingAgentRegex pins the configured awaiting-agent pattern for the
// duration of a test.
func setAwaitingAgentRegex(t *testing.T, pattern string) {
	t.Helper()
	old := awaitingAgentRegex
	awaitingAgentRegex = pattern
	t.Cleanup(func() { awaitingAgentRegex = old })
}
