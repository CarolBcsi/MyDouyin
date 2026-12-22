// Package signerclient calls an opendy-signer service, which runs the App's own
// signing library.
package signerclient

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Client talks to one signer. The zero value is not usable; see New.
type Client struct {
	baseURL, token string
	http           *http.Client
}

// New returns a client for the signer at baseURL. token may be empty.
func New(baseURL, token string, httpClient *http.Client) *Client {
	return &Client{baseURL: baseURL, token: token, http: httpClient}
}

// Sign returns the signature headers for a request to url with body.
func (c *Client) Sign(ctx context.Context, url string, body []byte) (map[string]string, error) {
	payload, err := json.Marshal(map[string]string{"url": url, "body_hex": hex.EncodeToString(body)})
	if err != nil {
		return nil, err
	}
	var out struct {
		Headers map[string]string `json:"headers"`
	}
	if err := c.do(ctx, http.MethodPost, "/feature-hash", payload, &out); err != nil {
		return nil, err
	}
	if len(out.Headers) == 0 {
		return nil, errors.New("signer returned no headers")
	}
	return out.Headers, nil
}

// Ready reports whether the signer has finished starting.
func (c *Client) Ready(ctx context.Context) error {
	var out struct {
		Ready bool `json:"ready"`
	}
	if err := c.do(ctx, http.MethodGet, "/ready", nil, &out); err != nil {
		return err
	}
	if !out.Ready {
		return errors.New("signer is not ready")
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		return fmt.Errorf("signer answered HTTP %d: %s", resp.StatusCode, e.Error)
	}
	return json.Unmarshal(data, out)
}
