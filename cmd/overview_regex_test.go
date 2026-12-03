package cmd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// overviewRegexServer serves three self-assigned tickets whose latest message
// is the operator's own, so without the regex all of them wait on the customer.
func overviewRegexServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/_/tickets", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tickets":[`+
			`{"id":10,"subject":"Needs confirmation","responder_id":7,"created_at":"2026-08-01T00:00:00Z"},`+
			`{"id":11,"subject":"Signed off","responder_id":7,"created_at":"2026-08-01T00:00:00Z"},`+
			`{"id":12,"subject":"Silent ticket","responder_id":7,"created_at":"2026-08-01T00:00:00Z"}`+
			`],"meta":{"has_next":false}}`)
	})
	mux.HandleFunc("/api/_/tickets/", func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/_/tickets/10/"):
			body = `{"conversations":[{"id":3,"user_id":7,"body_text":"Please confirm the fix","created_at":"2026-08-03T00:00:00Z"}]}`
		case strings.HasPrefix(r.URL.Path, "/api/_/tickets/11/"):
			body = `{"conversations":[{"id":4,"user_id":7,"body_text":"All done, closing","created_at":"2026-08-03T00:00:00Z"}]}`
		default:
			body = `{"conversations":[]}`
		}
		fmt.Fprint(w, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// tableSection returns the part of out that starts at the heading containing
// want and ends at the next "## " heading.
func tableSection(t *testing.T, out, want string) string {
	t.Helper()
	i := strings.Index(out, want)
	if i < 0 {
		t.Fatalf("missing section %q in:\n%s", want, out)
	}
	rest := out[i:]
	if j := strings.Index(rest[len(want):], "\n## "); j >= 0 {
		return rest[:len(want)+j]
	}
	return rest
}

func TestOverviewRegexPromotesMatchingTicketToAwaitingAgent(t *testing.T) {
	setNow(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	clearTimeZone(t)
	setAwaitingAgentRegex(t, `(?i)please confirm`)
	srv := overviewRegexServer(t)

	out := captureStdout(t, func() {
		if err := (&TicketsOverviewCmd{OlderThanDays: 1, Page: 1, PerPage: 100}).Run(context.Background(), newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})

	awaiting := tableSection(t, out, awaitingAgentHeading())
	if !strings.Contains(awaiting, "/a/tickets/10") {
		t.Errorf("the ticket whose last comment matches should await an agent:\n%s", out)
	}
	if strings.Contains(awaiting, "/a/tickets/11") || strings.Contains(awaiting, "/a/tickets/12") {
		t.Errorf("only matching tickets belong in the awaiting-agent list:\n%s", out)
	}

	waiting := tableSection(t, out, "## Waiting on customer")
	if !strings.Contains(waiting, "/a/tickets/11") {
		t.Errorf("a non-matching ticket should keep waiting on the customer:\n%s", out)
	}
	if !strings.Contains(waiting, "/a/tickets/12") {
		t.Errorf("a ticket with no comment should keep waiting on the customer:\n%s", out)
	}
}

func TestOverviewWithoutRegexLeavesMatchingTicketWaiting(t *testing.T) {
	setNow(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	clearTimeZone(t)
	setAwaitingAgentRegex(t, "")
	srv := overviewRegexServer(t)

	out := captureStdout(t, func() {
		if err := (&TicketsOverviewCmd{OlderThanDays: 1, Page: 1, PerPage: 100}).Run(context.Background(), newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})

	awaiting := tableSection(t, out, awaitingAgentHeading())
	if strings.Contains(awaiting, "/a/tickets/10") {
		t.Errorf("without a pattern the last comment's author decides:\n%s", out)
	}
	waiting := tableSection(t, out, "## Waiting on customer")
	if !strings.Contains(waiting, "/a/tickets/10") {
		t.Errorf("expected ticket 10 to wait on the customer:\n%s", out)
	}
}

func TestOverviewRegexInvalidPattern(t *testing.T) {
	setNow(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	clearTimeZone(t)
	setAwaitingAgentRegex(t, "(")
	srv := overviewRegexServer(t)

	err := (&TicketsOverviewCmd{OlderThanDays: 1, Page: 1, PerPage: 100}).Run(context.Background(), newTestClient(srv.URL))
	if err == nil {
		t.Fatal("expected an error for an invalid pattern")
	}
	if !strings.Contains(err.Error(), "awaiting-agent-regex") {
		t.Errorf("expected the error to name the flag, got: %v", err)
	}
}

// The config file and environment set the pattern through the root flag.
func TestAwaitingAgentRegexIsConfigurable(t *testing.T) {
	t.Setenv("FSVC_AWAITING_AGENT_REGEX", "")
	app := setupTestApp(t)

	out := captureStdout(t, func() {
		if err := (&ConfigSetCmd{Key: "awaiting-agent-regex", Value: "(?i)confirm"}).Run(app); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	if !strings.Contains(out, "(?i)confirm") {
		t.Errorf("expected the pattern to be echoed, got:\n%s", out)
	}

	values, err := loadConfigFile(app.CfgPath())
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}
	if values["awaiting-agent-regex"] != "(?i)confirm" {
		t.Errorf("expected the pattern in the config file, got %v", values)
	}
}

// An unassigned ticket that happens to match belongs to the unassigned table:
// it has no responder to count messages against.
func TestOverviewRegexLeavesUnassignedTicketAlone(t *testing.T) {
	setNow(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	clearTimeZone(t)
	setAwaitingAgentRegex(t, `(?i)please confirm`)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/_/tickets", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tickets":[{"id":20,"subject":"Nobody owns this","responder_id":-1,"created_at":"2026-08-01T00:00:00Z"}],"meta":{"has_next":false}}`)
	})
	mux.HandleFunc("/api/_/tickets/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"conversations":[{"id":7,"user_id":7,"body_text":"Please confirm the fix","created_at":"2026-08-03T00:00:00Z"}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	out := captureStdout(t, func() {
		if err := (&TicketsOverviewCmd{OlderThanDays: 1, Page: 1, PerPage: 100}).Run(context.Background(), newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})

	awaiting := tableSection(t, out, awaitingAgentHeading())
	if strings.Contains(awaiting, "/a/tickets/20") {
		t.Errorf("an unassigned ticket has no responder to await:\n%s", out)
	}
}
