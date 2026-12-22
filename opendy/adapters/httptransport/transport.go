// Package httptransport is the default sdk.Transport, built on net/http.
package httptransport

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"github.com/margbug01/opendy/sdk"
)

const maxBody = 16 << 20

// Transport sends requests and keeps no cookies. It is safe for concurrent use.
type Transport struct{ client *http.Client }

// New returns a Transport with a 30-second timeout that honours the proxy
// environment variables.
func New() *Transport { return NewWithClient(&http.Client{Timeout: 30 * time.Second}) }

// NewWithClient returns a Transport that sends through c.
func NewWithClient(c *http.Client) *Transport { return &Transport{client: c} }

// Do sends req. The response body is returned as received, still compressed.
func (t *Transport) Do(ctx context.Context, req *sdk.Request) (*sdk.Response, error) {
	r, err := http.NewRequestWithContext(ctx, req.Method, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	for k, v := range req.Headers {
		r.Header.Set(k, v)
	}
	resp, err := t.client.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	out := &sdk.Response{StatusCode: resp.StatusCode, Body: body, Headers: map[string]string{}, Cookies: map[string]string{}}
	for k := range resp.Header {
		if k != "Set-Cookie" {
			out.Headers[k] = resp.Header.Get(k)
		}
	}
	for _, c := range resp.Cookies() {
		out.Cookies[c.Name] = c.Value
	}
	return out, nil
}
