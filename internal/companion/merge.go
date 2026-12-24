package companion

import (
	"bytes"
	"encoding/json"
	"strings"
)

// MergeList joins in, a JSON list from another device, to kept, this one's.
// Items are told apart by key ("" drops one) and pick chooses between two of
// the same key. Joining the same list again changes nothing.
func MergeList[T any](kept, in []byte, key func(T) string, pick func(kept, in T) T) ([]byte, error) {
	var a, b []T
	if len(bytes.TrimSpace(kept)) > 0 {
		_ = json.Unmarshal(kept, &a) // an unreadable file here gives way
	}
	if err := json.Unmarshal(in, &b); err != nil {
		return nil, err
	}
	at := map[string]int{}
	out := make([]T, 0, len(a)+len(b))
	for _, v := range a {
		if k := key(v); k != "" {
			at[k] = len(out)
			out = append(out, v)
		}
	}
	for _, v := range b {
		k := key(v)
		if k == "" {
			continue
		}
		if i, ok := at[k]; ok {
			out[i] = pick(out[i], v)
			continue
		}
		at[k] = len(out)
		out = append(out, v)
	}
	return json.MarshalIndent(out, "", "  ")
}

// MergeObject joins in, a JSON object from another device, to kept, this
// one's: in's values win, and keys only kept has stay.
func MergeObject(kept, in []byte) ([]byte, error) {
	var a, b map[string]json.RawMessage
	if len(bytes.TrimSpace(kept)) > 0 {
		_ = json.Unmarshal(kept, &a)
	}
	if err := json.Unmarshal(in, &b); err != nil {
		return nil, err
	}
	if a == nil {
		a = map[string]json.RawMessage{}
	}
	for k, v := range b {
		a[k] = v
	}
	return json.MarshalIndent(a, "", "  ")
}

// MergePluginState joins in, a plugin's settings, keys or allowed addresses
// from another device, to kept, this one's. ok is false when rel is none of
// those files.
func MergePluginState(rel string, kept, in []byte) (out []byte, ok bool, err error) {
	switch {
	case strings.HasSuffix(rel, "-kv.json"), strings.HasSuffix(rel, "-secrets.json"):
		out, err = MergeObject(kept, in)
	case strings.HasSuffix(rel, "-origins.json"):
		out, err = MergeList(kept, in, func(o string) string { return o }, func(k, _ string) string { return k })
	default:
		return nil, false, nil
	}
	return out, true, err
}
