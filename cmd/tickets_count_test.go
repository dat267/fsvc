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

func TestOverviewAwaitingAgentShowsMessagesSinceMyLastReply(t *testing.T) {
	setNow(t, time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/_/tickets", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tickets":[{"id":10,"subject":"Needs reply","responder_id":7,"created_at":"2026-08-01T00:00:00Z"}],"meta":{"has_next":false}}`)
	})
	mux.HandleFunc("/api/_/tickets/10/conversations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") == "1" {
			fmt.Fprint(w, `{"conversations":[{"id":5,"user_id":9,"created_at":"2026-08-05T00:00:00Z"}]}`)
			return
		}
		fmt.Fprint(w, `{"conversations":[{"id":5,"user_id":9,"created_at":"2026-08-05T00:00:00Z"},{"id":4,"user_id":8,"created_at":"2026-08-04T00:00:00Z"},{"id":3,"user_id":7,"created_at":"2026-08-03T00:00:00Z"},{"id":2,"user_id":9,"created_at":"2026-08-02T00:00:00Z"}],"meta":{"has_next":false}}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	out := captureStdout(t, func() {
		if err := (&TicketsOverviewCmd{OlderThanDays: 1, Page: 1, PerPage: 100}).Run(context.Background(), newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "Messages since your last reply") || !strings.Contains(out, "| 2 ") {
		t.Fatalf("awaiting-agent table should show two non-agent messages since last reply:\n%s", out)
	}
}
