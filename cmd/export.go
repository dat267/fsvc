package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TicketsExportCmd exports the operator's unresolved tickets with their most
// recent conversations, as Markdown or HTML.
type TicketsExportCmd struct {
	Format   string `help:"Export format" enum:"md,html" default:"md"`
	Messages int    `help:"Latest conversations per ticket, including all message types" default:"3"`
}

// exportTicketPage is the tickets page size the export requests.
const exportTicketPage = 100

// exportConversation is one conversation as the export renders it. Body_text
// is plain text; body is HTML and is used only when body_text is absent.
type exportConversation struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Incoming  bool      `json:"incoming"`
	Private   bool      `json:"private"`
	CreatedAt time.Time `json:"created_at"`
	BodyText  string    `json:"body_text"`
	Body      string    `json:"body"`
}

// kind labels the conversation for a triage reader.
func (m exportConversation) kind() string {
	if m.Private {
		return "Private note"
	}
	if m.Incoming {
		return "Incoming reply"
	}
	return "Outgoing reply / public note"
}

// text returns the message body, preferring the plain-text field.
func (m exportConversation) text() string {
	return messageText(m.BodyText, m.Body)
}

// ErrNoMessagesLimit reports a --messages value below one.
var ErrNoMessagesLimit = errors.New("--messages must be at least 1")

// Run writes the export to stdout.
func (c *TicketsExportCmd) Run(ctx context.Context, client *Client) error {
	if c.Messages < 1 {
		return ErrNoMessagesLimit
	}
	tickets, err := SelfAssignedTickets(exportTicketPage).List(ctx, client, 1)
	if err != nil {
		return err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# Assigned unresolved tickets (%d)\n\n", len(tickets))
	for _, ticket := range tickets {
		messages, err := c.recentMessages(ctx, client, ticket.ID)
		if err != nil {
			return err
		}
		c.writeTicket(&out, client, ticket, messages)
	}
	if _, err := fmt.Fprint(os.Stdout, c.render(out.String())); err != nil {
		return fmt.Errorf("write export: %w", err)
	}
	return nil
}

// recentMessages fetches the newest conversations for a ticket, oldest first.
func (c *TicketsExportCmd) recentMessages(ctx context.Context, client *Client, ticketID int64) ([]exportConversation, error) {
	var messages []exportConversation
	perPage := min(c.Messages, exportTicketPage)
	for page := 1; len(messages) < c.Messages; page++ {
		data, err := client.Get(ctx, fmt.Sprintf("tickets/%d/conversations", ticketID), url.Values{
			"per_page":   {strconv.Itoa(perPage)},
			"page":       {strconv.Itoa(page)},
			"order_by":   {"created_at"},
			"order_type": {"desc"},
		})
		if err != nil {
			return nil, fmt.Errorf("ticket %d conversations: %w", ticketID, err)
		}
		var doc struct {
			Conversations []exportConversation `json:"conversations"`
			Meta          struct {
				HasNext *bool `json:"has_next"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("ticket %d conversations: %w", ticketID, err)
		}
		messages = append(messages, doc.Conversations...)
		if !morePages(doc.Meta.HasNext, len(doc.Conversations), perPage) {
			break
		}
	}
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].CreatedAt.After(messages[j].CreatedAt) })
	if len(messages) > c.Messages {
		messages = messages[:c.Messages]
	}
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].CreatedAt.Before(messages[j].CreatedAt) })
	return messages, nil
}

// morePages reports whether another conversations page should be fetched.
func morePages(hasNext *bool, got, perPage int) bool {
	if got == 0 {
		return false
	}
	if hasNext != nil {
		return *hasNext
	}
	return got >= perPage
}

// writeTicket appends one ticket section with its conversations.
func (c *TicketsExportCmd) writeTicket(out *strings.Builder, client *Client, ticket Ticket, messages []exportConversation) {
	fmt.Fprintf(out, "## #%d: %s\n\nLink: %s/a/tickets/%d\n\nStatus: %d | Priority: %d | Created: %s\n\n",
		ticket.ID, html.EscapeString(ticket.Subject), client.BaseURL(), ticket.ID,
		ticket.Status, ticket.Priority, ticket.CreatedAt.Format(time.RFC3339))
	if len(messages) == 0 {
		out.WriteString("No conversations.\n\n")
		return
	}
	for _, message := range messages {
		fmt.Fprintf(out, "### Message %d: %s\n\nUser: %d | Created: %s\n\n",
			message.ID, message.kind(), message.UserID, message.CreatedAt.Format(time.RFC3339))
		for line := range strings.SplitSeq(message.text(), "\n") {
			fmt.Fprintf(out, "> %s\n", html.EscapeString(line))
		}
		out.WriteString("\n")
	}
}

// render wraps the Markdown report for the requested format.
func (c *TicketsExportCmd) render(markdown string) string {
	if c.Format != "html" {
		return markdown
	}
	return "<!doctype html>\n<html><head><meta charset=\"utf-8\"><title>Assigned unresolved tickets</title></head><body><pre style=\"white-space:pre-wrap\">" +
		html.EscapeString(html.UnescapeString(markdown)) + "</pre></body></html>\n"
}
