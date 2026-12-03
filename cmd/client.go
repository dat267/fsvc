package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ClientConfig is the connection configuration a Client needs.
type ClientConfig struct {
	Subdomain       string
	ItildeskSession string
	CSRF            string
	BaseURL         string
}

// itildeskSessionCookie is the cookie name whose value authenticates the
// private API (the other session cookies, e.g. helpdesk_node_session, are not
// required).
const itildeskSessionCookie = "_itildesk_session"

// Timeouts and limits for one request.
const (
	// requestTimeout bounds a whole request, including the body read.
	requestTimeout = 30 * time.Second
	// errorBodyLimit is how many bytes of a failed response are quoted.
	errorBodyLimit = 512
)

// Errors the client reports before any request leaves the process.
var (
	// ErrNoBaseURL means no subdomain or --base-url was configured.
	ErrNoBaseURL = errors.New("no API base URL configured (set subdomain or --base-url; run 'fsvc config set subdomain <domain>')")
	// ErrNoSession means no session cookie was configured.
	ErrNoSession = errors.New("no session configured (run 'fsvc config set itildesk-session <value>')")
	// ErrSessionRejected means the API answered 401 or 403.
	ErrSessionRejected = errors.New("session invalid or expired (run 'fsvc config set itildesk-session <value>')")
	// ErrRequestFailed means the API answered with a non-2xx status.
	ErrRequestFailed = errors.New("request failed")
)

// Client is an authenticated Freshservice private-API client.
type Client struct {
	mu              sync.RWMutex
	baseURL         string
	itildeskSession string
	csrf            string
	http            *http.Client
}

// New builds a client from cfg. Missing credentials are reported on first use,
// not here, so flag handling can finish first.
func New(cfg ClientConfig) *Client {
	baseURL := cfg.BaseURL
	if baseURL == "" && cfg.Subdomain != "" {
		baseURL = "https://" + cfg.Subdomain + ".freshservice.com"
	}
	return &Client{
		baseURL:         strings.TrimSuffix(baseURL, "/"),
		itildeskSession: cfg.ItildeskSession,
		csrf:            cfg.CSRF,
		http:            &http.Client{Timeout: requestTimeout},
	}
}

// Update reconfigures the connection credentials. Called after Kong resolves
// flags/env/config-file values, before commands run. Empty session/CSRF values
// clear the previous credentials.
func (c *Client) Update(cfg ClientConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cfg.BaseURL != "" {
		c.baseURL = strings.TrimSuffix(cfg.BaseURL, "/")
	} else if cfg.Subdomain != "" {
		c.baseURL = "https://" + cfg.Subdomain + ".freshservice.com"
	}
	c.itildeskSession = cfg.ItildeskSession
	c.csrf = cfg.CSRF
}

// BaseURL returns the API base URL, or "" when none is configured.
func (c *Client) BaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL
}

// Get fetches path with query and returns the response body.
func (c *Client) Get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	return c.Do(ctx, http.MethodGet, path, query, nil)
}

// Put sends body as JSON to path and returns the response body.
func (c *Client) Put(ctx context.Context, path string, body []byte) ([]byte, error) {
	return c.Do(ctx, http.MethodPut, path, nil, body)
}

// Do sends one API request, adopting any rotated session cookie, and returns
// the response body.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body []byte) ([]byte, error) {
	req, err := c.newRequest(ctx, method, path, query, body)
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	c.captureSession(resp)
	if statusErr := c.CheckStatus(resp); statusErr != nil {
		return nil, statusErr
	}
	data, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read %s response: %w", path, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close %s response: %w", path, closeErr)
	}
	return data, nil
}

// newRequest builds one authenticated request from the current credentials.
func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, body []byte) (*http.Request, error) {
	c.mu.RLock()
	baseURL := c.baseURL
	itildeskSession := c.itildeskSession
	csrf := c.csrf
	c.mu.RUnlock()

	if baseURL == "" {
		return nil, ErrNoBaseURL
	}
	if itildeskSession == "" {
		return nil, ErrNoSession
	}

	u := baseURL + "/api/_/" + strings.TrimPrefix(path, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", itildeskSessionCookie+"="+itildeskSession)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if csrf != "" {
		req.Header.Set("X-Csrf-Token", csrf)
	}
	return req, nil
}

// captureSession adopts a rotated _itildesk_session from the response so the
// next request sends exactly one, current credential. The Client is the sole
// owner of the session cookie value.
func (c *Client) captureSession(resp *http.Response) {
	for _, ck := range resp.Cookies() {
		if ck.Name == itildeskSessionCookie && ck.Value != "" {
			c.mu.Lock()
			c.itildeskSession = ck.Value
			c.mu.Unlock()
			return
		}
	}
}

// CheckStatus converts a non-2xx response into an error, quoting at most
// errorBodyLimit bytes of the body. It leaves the body open for the caller.
func (c *Client) CheckStatus(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
	if err != nil {
		return fmt.Errorf("HTTP %d: %w", resp.StatusCode, err)
	}
	msg := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%s: %w", msg, ErrSessionRejected)
	}
	return fmt.Errorf("%w: %s", ErrRequestFailed, msg)
}

// clientConfigFromCLI maps resolved CLI values to a ClientConfig.
func clientConfigFromCLI(cli *CLI) ClientConfig {
	return ClientConfig{
		Subdomain:       cli.Subdomain,
		ItildeskSession: cli.ItildeskSession,
		CSRF:            cli.CSRFToken,
		BaseURL:         cli.BaseURL,
	}
}
