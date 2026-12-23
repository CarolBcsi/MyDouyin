package core

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/url"
	"time"
)

// silence is half a minute of nothing, 8 kHz 16-bit mono, for a post without
// music to play (dyMode.playPhotos).
var silence = func() []byte {
	const rate, seconds = 8000, 30
	b := bytes.NewBufferString("RIFF")
	le := func(v any) { _ = binary.Write(b, binary.LittleEndian, v) }
	size := uint32(rate * 2 * seconds)
	le(36 + size)
	b.WriteString("WAVEfmt ")
	le(uint32(16))
	le(uint16(1)) // PCM
	le(uint16(1)) // mono
	le(uint32(rate))
	le(uint32(rate * 2))
	le(uint16(2))
	le(uint16(16))
	b.WriteString("data")
	le(size)
	return append(b.Bytes(), make([]byte, size)...)
}

func (e *env) silenceURL() string {
	return e.apiBase + "/api/v1/silence?" + url.Values{"token": {e.token}}.Encode()
}

func serveSilence(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeContent(w, r, "silence.wav", time.Time{}, bytes.NewReader(silence()))
}
