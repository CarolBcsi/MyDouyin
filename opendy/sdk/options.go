package sdk

import (
	"time"

	"github.com/margbug01/opendy/internal/protocol/register"
	"github.com/margbug01/opendy/sdk/model"
)

const (
	DefaultAPIOrigin      = "https://api3-normal-c.amemv.com"
	DefaultDetailOrigin   = "https://aweme.snssdk.com"
	DefaultRegisterOrigin = register.DefaultRegisterOrigin
)

// Logger receives diagnostic log lines with device identifiers redacted.
type Logger interface {
	Printf(format string, args ...any)
}

// Options configures a Client. Transport and ProfileStore are required when
// calling sdk.NewClient directly; adapters.NewClient supplies defaults.
type Options struct {
	Transport    Transport
	ProfileStore ProfileStore
	SessionStore SessionStore

	// Device sets the emulated Android handset for newly registered profiles.
	// Zero-valued fields fall back to model.DefaultDevice.
	Device model.Device

	// RetryAttempts bounds total attempts per request for transient failures
	// (transport, 429, 5xx). Values <= 1 disable retries.
	RetryAttempts int

	Logger Logger

	APIOrigin      string
	DetailOrigin   string
	RegisterOrigin string

	// SignerURL upgrades built-in signing by delegating signature headers to
	// an external opendy-signer service. SignerToken is optional.
	SignerURL   string
	SignerToken string

	// Now provides the current time; defaults to time.Now.
	Now func() time.Time
}
