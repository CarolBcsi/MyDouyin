package core

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"douyin/internal/plugin"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEncryptedPoster1487(t *testing.T) {
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	trustImageHosts(t)
	c := startCore(t, Config{})
	fake := registerFakeDongpian(t, c, "")
	p := &pluginMode{mode: ModeDongpian, e: c.env, inst: fake, reg: c.Plugins()}
	for _, size := range []int{16, 24, 32} {
		spec := &plugin.PosterTransform{Type: "aes-cbc", Key: strings.Repeat("K", size), IV: strings.Repeat("I", 16)}
		pad := 16 - original.Len()%16
		data := append(bytes.Clone(original.Bytes()), bytes.Repeat([]byte{byte(pad)}, pad)...)
		b, _ := aes.NewCipher([]byte(spec.Key))
		cipher.NewCBCEncrypter(b, []byte(spec.IV)).CryptBlocks(data, data)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/bad" {
				w.Write(data[:3])
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(data)
		}))
		defer srv.Close()
		card := plugin.CatalogCard{ID: "demo", PosterURL: srv.URL + "/poster", PosterTransform: spec}
		cover := p.catalogCard(card).Cover
		if strings.Contains(cover, spec.Key) {
			t.Fatal("key exposed")
		}
		resp, got := coverBytes(t, c, cover, "")
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(got, original.Bytes()) {
			t.Fatalf("proxy AES %d: status %d", size, resp.StatusCode)
		}
		for _, u := range []string{strings.Replace(cover, "poster%23", "rebound%23", 1), strings.Replace(cover, "source=dongpian", "source=bili", 1)} {
			r, _ := coverBytes(t, c, u, "")
			if r.StatusCode != 400 {
				t.Errorf("rebound: %d", r.StatusCode)
			}
		}
		card.PosterURL = srv.URL + "/bad"
		resp, _ = coverBytes(t, c, p.catalogCard(card).Cover, "")
		if resp.StatusCode != 502 {
			t.Errorf("truncated: %d", resp.StatusCode)
		}
	}
}
