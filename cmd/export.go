package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type TicketsExportCmd struct {
	Format   string `help:"Export format" enum:"md,html" default:"md"`
	Messages int    `help:"Latest conversations per ticket, including all message types" default:"3"`
}

type exportConversation struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Incoming  bool      `json:"incoming"`
	Private   bool      `json:"private"`
	CreatedAt time.Time `json:"created_at"`
	BodyText  string    `json:"body_text"`
	Body      string    `json:"body"`
}

func (m exportConversation) kind() string {
	if m.Private {
		return "Private note"
	}
	if m.Incoming {
		return "Incoming reply"
	}
	return "Outgoing reply / public note"
}

func (m exportConversation) text() string {
	if m.BodyText != "" {
		return m.BodyText
	}
	return m.Body
}

func (c *TicketsExportCmd) Run(ctx context.Context, client *Client) error {
	if c.Messages < 1 {
		return fmt.Errorf("--messages must be at least 1")
	}
	tickets, err := SelfAssignedTickets(100).List(ctx, client, 1)
	if err != nil {
		return err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# Assigned unresolved tickets (%d)\n\n", len(tickets))
	for _, ticket := range tickets {
		var messages []exportConversation
		perPage := min(c.Messages, 100)
		for page := 1; len(messages) < c.Messages; page++ {
			data, err := client.Get(ctx, fmt.Sprintf("tickets/%d/conversations", ticket.ID), url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}, "order_by": {"created_at"}, "order_type": {"desc"}})
			if err != nil {
				return fmt.Errorf("ticket %d conversations: %w", ticket.ID, err)
			}
			var doc struct {
				Conversations []exportConversation `json:"conversations"`
				Meta          struct {
					HasNext *bool `json:"has_next"`
				} `json:"meta"`
			}
			if err := json.Unmarshal(data, &doc); err != nil {
				return fmt.Errorf("ticket %d conversations: %w", ticket.ID, err)
			}
			messages = append(messages, doc.Conversations...)
			if len(doc.Conversations) == 0 || (doc.Meta.HasNext != nil && !*doc.Meta.HasNext) || (doc.Meta.HasNext == nil && len(doc.Conversations) < perPage) {
				break
			}
		}
		sort.SliceStable(messages, func(i, j int) bool { return messages[i].CreatedAt.After(messages[j].CreatedAt) })
		if len(messages) > c.Messages {
			messages = messages[:c.Messages]
		}
		sort.SliceStable(messages, func(i, j int) bool { return messages[i].CreatedAt.Before(messages[j].CreatedAt) })
		fmt.Fprintf(&out, "## #%d: %s\n\nLink: %s/a/tickets/%d\n\nStatus: %d | Priority: %d | Created: %s\n\n", ticket.ID, html.EscapeString(ticket.Subject), client.BaseURL(), ticket.ID, ticket.Status, ticket.Priority, ticket.CreatedAt.Format(time.RFC3339))
		if len(messages) == 0 {
			out.WriteString("No conversations.\n\n")
		}
		for _, message := range messages {
			fmt.Fprintf(&out, "### Message %s: %s\n\nUser: %d | Created: %s\n\n", strconv.FormatInt(message.ID, 10), message.kind(), message.UserID, message.CreatedAt.Format(time.RFC3339))
			for _, line := range strings.Split(message.text(), "\n") {
				fmt.Fprintf(&out, "> %s\n", html.EscapeString(line))
			}
			out.WriteString("\n")
		}
	}
	text := out.String()
	if c.Format == "html" {
		text = "<!doctype html>\n<html><head><meta charset=\"utf-8\"><title>Assigned unresolved tickets</title></head><body><pre style=\"white-space:pre-wrap\">" + html.EscapeString(html.UnescapeString(text)) + "</pre></body></html>\n"
	}
	_, err = fmt.Fprint(os.Stdout, text)
	return err
}
