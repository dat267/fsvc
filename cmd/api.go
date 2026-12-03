package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// conversationPageSize is the largest conversations page the API serves.
const conversationPageSize = 100

// ListTickets fetches tickets matching query, returning them and whether more
// pages exist.
func (c *Client) ListTickets(ctx context.Context, query url.Values) ([]Ticket, bool, error) {
	data, err := c.Get(ctx, "tickets", query)
	if err != nil {
		return nil, false, err
	}
	return decodeTickets(data)
}

// ErrNoConversation reports that a ticket has no conversations.
var ErrNoConversation = errors.New("no conversations")

// MessagesSinceLastReply counts the conversations authored by someone other
// than userID that precede that user's most recent message, newest first. A
// ticket with no message from userID counts every conversation. Pages are
// fetched only until the user's last message is found.
func (c *Client) MessagesSinceLastReply(ctx context.Context, ticketID, userID int64) (int, error) {
	count := 0
	for page := 1; ; page++ {
		pageCount, foundReply, hasMore, err := c.countPageSinceReply(ctx, ticketID, userID, page)
		if err != nil {
			return 0, err
		}
		count += pageCount
		if foundReply || !hasMore {
			return count, nil
		}
	}
}

// countPageSinceReply counts the messages on one conversations page that are
// not from userID, reporting whether userID's message is on the page and
// whether further pages exist.
func (c *Client) countPageSinceReply(ctx context.Context, ticketID, userID int64, page int) (int, bool, bool, error) {
	q := url.Values{
		"per_page":   {strconv.Itoa(conversationPageSize)},
		"page":       {strconv.Itoa(page)},
		"order_by":   {"created_at"},
		"order_type": {"desc"},
	}
	data, err := c.Get(ctx, fmt.Sprintf("tickets/%d/conversations", ticketID), q)
	if err != nil {
		return 0, false, false, err
	}
	var doc struct {
		Conversations []struct {
			UserID int64 `json:"user_id"`
		} `json:"conversations"`
		Meta struct {
			HasNext *bool `json:"has_next"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, false, false, fmt.Errorf("decode conversations: %w", err)
	}
	count := 0
	for _, message := range doc.Conversations {
		if message.UserID == userID {
			return count, true, false, nil
		}
		count++
	}
	if len(doc.Conversations) == 0 {
		return count, false, false, nil
	}
	hasMore := len(doc.Conversations) >= conversationPageSize
	if doc.Meta.HasNext != nil {
		hasMore = *doc.Meta.HasNext
	}
	return count, false, hasMore, nil
}

// LatestConversation returns the most recent conversation for a ticket, or
// ErrNoConversation wrapped when the ticket has none. Conversations are
// latest-first per the API.
func (c *Client) LatestConversation(ctx context.Context, ticketID int64) (*Conversation, error) {
	q := url.Values{
		"per_page":   {"1"},
		"order_by":   {"created_at"},
		"order_type": {"desc"},
	}
	data, err := c.Get(ctx, fmt.Sprintf("tickets/%d/conversations", ticketID), q)
	if err != nil {
		return nil, err
	}
	convs, err := decodeConversations(data)
	if err != nil {
		return nil, err
	}
	if len(convs) == 0 {
		return nil, fmt.Errorf("ticket %d: %w", ticketID, ErrNoConversation)
	}
	return &convs[0], nil
}
