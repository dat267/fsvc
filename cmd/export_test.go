package cmd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

func TestTicketsExportMarkdown(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.BindTo(context.Background(), (*context.Context)(nil)))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.Parse([]string{"tickets", "export"})
	if err != nil {
		t.Fatalf("export command unavailable: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/_/tickets" {
			if r.URL.Query().Get("query_hash") != string(viewSelfAssigned) {
				t.Error("not the overview self-assigned view")
			}
			if r.URL.Query().Get("page") == "1" {
				fmt.Fprint(w, `{"tickets":[{"id":10,"subject":"Printer failure","status":2,"priority":3,"created_at":"2026-08-01T00:00:00Z"}],"meta":{"has_next":true}}`)
			} else {
				fmt.Fprint(w, `{"tickets":[{"id":20,"subject":"No messages"}],"meta":{"has_next":false}}`)
			}
			return
		}
		if strings.Contains(r.URL.Path, "/10/") {
			if r.URL.Query().Get("per_page") != "3" || r.URL.Query().Get("order_type") != "desc" || r.URL.Query().Get("order_by") != "created_at" {
				t.Errorf("wrong conversation query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"conversations":[{"id":3,"user_id":77,"private":true,"body_text":"Internal diagnosis","created_at":"2026-08-03T00:00:00Z"},{"id":2,"user_id":88,"incoming":true,"body_text":"Still broken","created_at":"2026-08-02T00:00:00Z"},{"id":1,"user_id":77,"body_text":"Please restart","created_at":"2026-08-01T00:00:00Z"}]}`)
		} else {
			fmt.Fprint(w, `{"conversations":[]}`)
		}
	}))
	defer srv.Close()
	out := captureStdout(t, func() {
		if err := parsed.Run(newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"# Assigned unresolved tickets (2)", "Printer failure", srv.URL + "/a/tickets/10", "Status: 2", "Priority: 3", "2026-08-01T00:00:00Z", "User: 77", "Private note", "Incoming reply", "No messages", "No conversations."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !(strings.Index(out, "Please restart") < strings.Index(out, "Still broken") && strings.Index(out, "Still broken") < strings.Index(out, "Internal diagnosis")) {
		t.Errorf("messages not chronological:\n%s", out)
	}
}
