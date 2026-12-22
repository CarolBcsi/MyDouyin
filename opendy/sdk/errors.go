package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors matched with errors.Is.
var (
	ErrInvalidOptions    = errors.New("opendy: invalid options")
	ErrProfileNotFound   = errors.New("opendy: profile not found")
	ErrSessionNotFound   = errors.New("opendy: session not found")
	ErrNeedLogin         = errors.New("opendy: login required")
	ErrVerifyRequired    = errors.New("opendy: verification required")
	ErrEmptyResponse     = errors.New("opendy: empty response")
	ErrNotFound          = errors.New("opendy: not found")
	ErrRateLimited       = errors.New("opendy: rate limited")
	ErrTransport         = errors.New("opendy: transport failure")
	ErrSignerUnavailable = errors.New("opendy: signer unavailable")
)

// APIError represents an HTTP or Douyin business-code error from an API endpoint.
type APIError struct {
	HTTPStatus int
	StatusCode int32
	StatusMsg  string
	Path       string
}

func (e *APIError) Error() string {
	if e == nil {
		return "opendy: api error"
	}
	if e.StatusCode != 0 {
		if e.StatusMsg != "" {
			return fmt.Sprintf("opendy: %s (status_code=%d, path=%s)", e.StatusMsg, e.StatusCode, e.Path)
		}
		return fmt.Sprintf("opendy: status_code=%d (path=%s)", e.StatusCode, e.Path)
	}
	return fmt.Sprintf("opendy: HTTP %d (path=%s)", e.HTTPStatus, e.Path)
}

// Is maps Douyin HTTP and business status codes onto the package sentinel errors.
func (e *APIError) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	switch target {
	case ErrNeedLogin:
		return e.HTTPStatus == 401 || e.HTTPStatus == 403 ||
			e.StatusCode == 2483 || e.StatusCode == 8 || e.StatusCode == 2002 || e.StatusCode == 2151
	case ErrVerifyRequired:
		return e.StatusCode == 2154 || e.StatusCode == 10000 ||
			strings.Contains(strings.ToLower(e.StatusMsg), "verify")
	case ErrNotFound:
		return e.HTTPStatus == 404 || e.StatusCode == 2053 || e.StatusCode == 2054
	case ErrRateLimited:
		return e.HTTPStatus == 429 || e.StatusCode == 2153
	default:
		return false
	}
}

// Retryable reports whether retrying the same request may succeed.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrTransport) || errors.Is(err, ErrRateLimited) {
		return true
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus == 0 || apiErr.HTTPStatus >= 500
	}
	return false
}

func checkJSONStatus(body []byte, path string) error {
	var env struct {
		StatusCode  int32  `json:"status_code"`
		StatusMsg   string `json:"status_msg"`
		VerifyCheck string `json:"verify_check"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return err
	}
	if env.VerifyCheck != "" {
		return &APIError{
			HTTPStatus: 200,
			StatusCode: 10000,
			StatusMsg:  "verify required",
			Path:       path,
		}
	}
	if env.StatusCode != 0 {
		return &APIError{
			HTTPStatus: 200,
			StatusCode: env.StatusCode,
			StatusMsg:  env.StatusMsg,
			Path:       path,
		}
	}
	return nil
}
