//go:build !windows && (!darwin || ios)

package media

import "errors"

// FileThumbnail is not had here: no system service makes one.
func FileThumbnail(string, int) ([]byte, error) {
	return nil, errors.New("media: no thumbnails on this system")
}
