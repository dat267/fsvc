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

func TestTicketsExportHTML(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.BindTo(context.Background(), (*context.Context)(nil)))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.Parse([]string{"tickets", "export", "--format", "html"})
	if err != nil {
		t.Fatalf("HTML export unavailable: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/_/tickets" {
			fmt.Fprint(w, `{"tickets":[{"id":10,"subject":"<script>bad</script>"}]}`)
			return
		}
		fmt.Fprint(w, `{"conversations":[{"id":1,"body":"<img src=x onerror=alert(1)>","private":true}]}`)
	}))
	defer srv.Close()
	out := captureStdout(t, func() {
		if err := parsed.Run(newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"<!doctype html>", "<meta charset=\"utf-8\">", "&lt;script&gt;bad&lt;/script&gt;", "&lt;img src=x onerror=alert(1)&gt;", "Private note"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if strings.Contains(out, "<script>") || strings.Contains(out, "<img") {
		t.Fatal("active ticket HTML in export")
	}
}

func TestTicketsExportMessageLimitAcrossPages(t *testing.T) {
	var cli CLI
	parser, err := kong.New(&cli, kong.BindTo(context.Background(), (*context.Context)(nil)))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.Parse([]string{"tickets", "export", "--messages", "4"})
	if err != nil {
		t.Fatalf("configurable message limit unavailable: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/_/tickets" {
			fmt.Fprint(w, `{"tickets":[{"id":10}],"meta":{"has_next":false}}`)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
			fmt.Fprint(w, `{"conversations":[{"id":5,"body_text":"newest","created_at":"2026-08-05T00:00:00Z"},{"id":4,"body_text":"second","created_at":"2026-08-04T00:00:00Z"}],"meta":{"has_next":true}}`)
		case "2":
			fmt.Fprint(w, `{"conversations":[{"id":3,"body_text":"third","created_at":"2026-08-03T00:00:00Z"},{"id":2,"body_text":"fourth","created_at":"2026-08-02T00:00:00Z"},{"id":1,"body_text":"excluded","created_at":"2026-08-01T00:00:00Z"}],"meta":{"has_next":false}}`)
		default:
			t.Error("unexpected page")
			fmt.Fprint(w, `{"conversations":[]}`)
		}
	}))
	defer srv.Close()
	out := captureStdout(t, func() {
		if err := parsed.Run(newTestClient(srv.URL)); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out, "excluded") || !strings.Contains(out, "fourth") || !strings.Contains(out, "newest") {
		t.Fatalf("wrong selection:\n%s", out)
	}
}
