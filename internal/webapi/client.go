package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const base = "https://api.spotify.com/"

var (
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("not found")
	ErrTooManyRequests = errors.New("the app has exceeded its rate limits")
)

// Client implements spotify.Doer against api.spotify.com.
type Client struct {
	auth *Auth
	http *http.Client
}

func NewClient(auth *Auth) *Client {
	return &Client{auth: auth, http: &http.Client{Timeout: 30 * time.Second}}
}

// Auth exposes the token manager (for login / logout).
func (c *Client) Auth() *Auth { return c.auth }

// WebAPI performs one request and returns the JSON body (nil on 204). A
// non-nil body is sent as JSON. A single 429 is retried after Retry-After
// when it is short.
func (c *Client) WebAPI(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("spotify api %s %s: encode body: %w", method, path, err)
		}
	}
	for attempt := 0; ; attempt++ {
		body, retry, err := c.once(ctx, method, path, query, payload)
		if err == nil {
			return body, nil
		}
		if retry > 0 && retry <= 5*time.Second && attempt == 0 {
			select {
			case <-time.After(retry):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return nil, err
	}
}

func (c *Client) once(ctx context.Context, method, path string, query url.Values, payload []byte) (json.RawMessage, time.Duration, error) {
	tok, err := c.auth.Token(ctx)
	if err != nil {
		return nil, 0, err
	}
	u := base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reqBody io.Reader
	if payload != nil {
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reqBody)
	if err != nil {
		return nil, 0, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))

	switch {
	case resp.StatusCode == 204 || resp.StatusCode == 200 && len(data) == 0:
		return nil, 0, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return data, 0, nil
	case resp.StatusCode == 401:
		return nil, 0, fmt.Errorf("%w (token rejected)", ErrNotAuthorized)
	case resp.StatusCode == 403:
		return nil, 0, fmt.Errorf("%w: %s", ErrForbidden, apiMessage(data))
	case resp.StatusCode == 404:
		return nil, 0, fmt.Errorf("%w: %s", ErrNotFound, apiMessage(data))
	case resp.StatusCode == 429:
		var wait time.Duration
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			wait = time.Duration(s) * time.Second
		}
		return nil, wait, fmt.Errorf("%w (retry after %s)", ErrTooManyRequests, wait)
	default:
		return nil, 0, fmt.Errorf("spotify api %s %s: %s: %s", method, path, resp.Status, apiMessage(data))
	}
}

func apiMessage(data []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	if len(data) > 200 {
		data = data[:200]
	}
	return string(data)
}
