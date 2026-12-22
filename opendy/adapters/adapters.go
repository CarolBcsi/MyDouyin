// Package adapters wires the SDK to the network and the disk.
package adapters

import (
	"fmt"

	"github.com/margbug01/opendy/adapters/filestore"
	"github.com/margbug01/opendy/adapters/httptransport"
	"github.com/margbug01/opendy/sdk"
)

// NewClient fills in opts.Transport with httptransport and opts.ProfileStore
// with a file at profilePath, unless they are already set.
func NewClient(profilePath string, opts sdk.Options) (*sdk.Client, error) {
	if opts.Transport == nil {
		opts.Transport = httptransport.New()
	}
	if opts.ProfileStore == nil {
		if profilePath == "" {
			return nil, fmt.Errorf("%w: profile path is empty", sdk.ErrInvalidOptions)
		}
		opts.ProfileStore = filestore.New(profilePath)
	}
	return sdk.NewClient(opts)
}
