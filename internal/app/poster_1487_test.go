package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"douyin/internal/plugin"
	"github.com/egoist/mygo/ui"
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
	p := &pluginApp{id: "photos"}
	p.initImages(&app{})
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
		bound := p.bindPoster(card)
		if strings.Contains(bound.PosterURL, spec.Key) || bound.PosterURL == card.PosterURL {
			t.Fatal("unbound poster")
		}
		got, err := p.img.fetchForDisplay(bound.PosterURL)
		if err != nil || !bytes.Equal(got, original.Bytes()) {
			t.Fatalf("desktop AES %d: %v", size, err)
		}
		if _, err := ui.DecodeBitmap(got); err != nil {
			t.Fatal(err)
		}
		card.PosterURL = srv.URL + "/bad"
		if _, err := p.img.fetchForDisplay(p.bindPoster(card).PosterURL); err == nil {
			t.Fatal("accepted truncated image")
		}
	}
}
