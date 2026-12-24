package plugin

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

type PosterTransform struct {
	Type    string `json:"type"`
	Key     string `json:"key"`
	IV      string `json:"iv"`
	Padding string `json:"padding,omitempty"`
}

var errPoster = errors.New("invalid encrypted poster")

func posterBytes(s string) ([]byte, error) {
	switch {
	case strings.HasPrefix(s, "hex:"):
		return hex.DecodeString(s[4:])
	case strings.HasPrefix(s, "base64:"):
		return base64.StdEncoding.DecodeString(s[7:])
	default:
		return []byte(strings.TrimPrefix(s, "utf8:")), nil
	}
}

// Decode makes a private copy because an ImageFetcher can return a cached slice.
func (t *PosterTransform) Decode(data []byte) ([]byte, error) {
	if t == nil {
		return data, nil
	}
	if t.Type != "aes-cbc" || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errPoster
	}
	key, err := posterBytes(t.Key)
	if err != nil {
		return nil, errPoster
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errPoster
	}
	iv, err := posterBytes(t.IV)
	if err != nil || len(iv) != aes.BlockSize {
		return nil, errPoster
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, data)
	switch strings.ToLower(t.Padding) {
	case "", "pkcs7":
		n := int(plain[len(plain)-1])
		if n < 1 || n > aes.BlockSize {
			return nil, errPoster
		}
		for _, b := range plain[len(plain)-n:] {
			if int(b) != n {
				return nil, errPoster
			}
		}
		plain = plain[:len(plain)-n]
	case "zero":
		plain = bytes.TrimRight(plain, "\x00")
	case "nopadding", "none":
	default:
		return nil, errPoster
	}
	if len(plain) == 0 {
		return nil, errPoster
	}
	return plain, nil
}

// Only the host issues references. The fragment survives ImageURL and history
// round trips, distinguishes cache entries and is removed before fetching.
const posterTag = "#mydy-poster="
const maxPosterRefs = 8192

type PosterStore struct {
	mu    sync.Mutex
	refs  map[string]PosterTransform
	order []string
	next  int
}

func posterRef(source, raw string, t *PosterTransform) string {
	b, _ := json.Marshal([]any{source, raw, t})
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

func (s *PosterStore) Bind(source string, c CatalogCard) string {
	raw := strings.TrimSpace(c.PosterURL)
	t := c.PosterTransform
	if t == nil || raw == "" {
		return raw
	}
	if len(t.Key) > 128 || len(t.IV) > 128 || len(t.Type) > 32 || len(t.Padding) > 32 {
		return ""
	}
	id := posterRef(source, raw, t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == nil {
		s.refs = make(map[string]PosterTransform)
	}
	if _, ok := s.refs[id]; !ok {
		if len(s.order) == maxPosterRefs {
			delete(s.refs, s.order[s.next])
			s.order[s.next] = id
			s.next = (s.next + 1) % maxPosterRefs
		} else {
			s.order = append(s.order, id)
		}
		s.refs[id] = *t
	}
	return raw + posterTag + id
}

func (s *PosterStore) Resolve(source, ref string) (string, *PosterTransform, error) {
	i := strings.LastIndex(ref, posterTag)
	if i < 0 {
		return ref, nil, nil
	}
	raw, id := ref[:i], ref[i+len(posterTag):]
	s.mu.Lock()
	t, ok := s.refs[id]
	s.mu.Unlock()
	if !ok || posterRef(source, raw, &t) != id {
		return "", nil, errPoster
	}
	return raw, &t, nil
}
