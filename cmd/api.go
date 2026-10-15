package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// ListTickets fetches tickets matching query, returning them and whether more
// pages exist.
func (c *Client) ListTickets(ctx context.Context, query url.Values) ([]Ticket, bool, error) {
	data, err := c.Get(ctx, "tickets", query)
	if err != nil {
		return nil, false, err
	}
	return decodeTickets(data)
}

func (c *Client) MessagesSinceLastReply(ctx context.Context, ticketID, userID int64) (int, error) {
	const perPage = 100
	count := 0
	for page := 1; ; page++ {
		q := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}, "order_by": {"created_at"}, "order_type": {"desc"}}
		data, err := c.Get(ctx, fmt.Sprintf("tickets/%d/conversations", ticketID), q)
		if err != nil {
			return 0, err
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
			return 0, err
		}
		foundReply := false
		for _, message := range doc.Conversations {
			if message.UserID == userID {
				foundReply = true
				break
			}
			count++
		}
		if foundReply || len(doc.Conversations) == 0 || (doc.Meta.HasNext != nil && !*doc.Meta.HasNext) || (doc.Meta.HasNext == nil && len(doc.Conversations) < perPage) {
			return count, nil
		}
	}
}

// LatestConversation returns the most recent conversation for a ticket, or
// nil when the ticket has none. Conversations are latest-first per the API.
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
		return nil, nil
	}
	return &convs[0], nil
}
