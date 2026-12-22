// Package sdk provides the public Go client for Douyin's mobile App API.
package sdk

import (
	"context"

	"github.com/margbug01/opendy/sdk/model"
)

// Request is a single HTTP request dispatched through Transport.
type Request struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    []byte
}

// Response is a raw HTTP response returned by Transport.
// Body may still be gzip-encoded if Content-Encoding: gzip is present in Headers.
type Response struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
	Cookies    map[string]string
}

// Transport executes HTTP requests for Client.
// Non-2xx HTTP status codes must be returned as a Response, not an error.
type Transport interface {
	Do(ctx context.Context, req *Request) (*Response, error)
}

// ProfileStore persists an anonymous device profile across runs.
type ProfileStore interface {
	Load(ctx context.Context) (*model.Profile, error)
	Save(ctx context.Context, profile *model.Profile) error
	Reset(ctx context.Context) error
}

// SessionStore persists optional authenticated user session state across runs.
type SessionStore interface {
	Load(ctx context.Context) (*model.Session, error)
	Save(ctx context.Context, session *model.Session) error
	Clear(ctx context.Context) error
}
