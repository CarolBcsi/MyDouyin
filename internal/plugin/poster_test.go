package plugin

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPosterScript1487(t *testing.T) {
	m := Manifest{ID: "photos", Entry: "plugin.ts", Capabilities: []string{CapDetail, CapHome}}
	const source = `const spec={type:'aes-cbc',key:'demo',iv:'demo'};
 export function homeFeed(){return {sections:[{cards:[{id:'1',poster_url:'https://example.org/a',posterTransform:spec}]}]}}
 export function detail(){return {card:{id:'1',poster_url:'https://example.org/a',poster_transform:spec}}}`
	cp, err := compilePluginFS(m, fstest.MapFS{"plugin.ts": {Data: []byte(source)}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := newScriptInstance(m, RuntimeConfig{}, nil, cp)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	home, err := s.HomeFeed(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Detail(t.Context(), "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range []CatalogCard{home.Sections[0].Cards[0], d.Card} {
		if card.PosterTransform == nil || card.PosterTransform.Type != "aes-cbc" || card.PosterTransform.Key != "demo" {
			t.Fatal("missing poster transform")
		}
	}
}

func TestPosterCBC1487(t *testing.T) {
	iv := bytes.Repeat([]byte{3}, 16)
	for _, size := range []int{16, 24, 32} {
		key := bytes.Repeat([]byte{5}, size)
		b, _ := aes.NewCipher(key)
		for _, pad := range []string{"", "zero", "nopadding"} {
			spec := PosterTransform{Type: "aes-cbc", Key: "hex:" + hex.EncodeToString(key), IV: "base64:" + base64.StdEncoding.EncodeToString(iv), Padding: pad}
			raw := []byte("abcd1234567890")
			plain := append(bytes.Clone(raw), 2, 2)
			if pad == "zero" {
				plain = append(bytes.Clone(raw), 0, 0)
			} else if pad == "nopadding" {
				raw = bytes.Clone(plain)
			}
			cipher.NewCBCEncrypter(b, iv).CryptBlocks(plain, plain)
			got, err := spec.Decode(plain)
			if err != nil || !bytes.Equal(got, raw) {
				t.Fatalf("AES %d, %q: %v", size, pad, err)
			}
		}
	}
	valid := PosterTransform{Type: "aes-cbc", Key: strings.Repeat("K", 16), IV: string(iv)}
	bad := append(bytes.Repeat([]byte{1}, 15), 2)
	b, _ := aes.NewCipher([]byte(valid.Key))
	cipher.NewCBCEncrypter(b, iv).CryptBlocks(bad, bad)
	for _, data := range [][]byte{nil, {1}, bad} {
		if _, err := valid.Decode(data); err == nil {
			t.Error("accepted invalid ciphertext or padding")
		}
	}
	for _, field := range []string{"key", "iv", "type", "padding"} {
		v := valid
		v.Padding = "none"
		switch field {
		case "key":
			v.Key = "hex:0"
		case "iv":
			v.IV = "short"
		case "type":
			v.Type = "other"
		case "padding":
			v.Padding = "other"
		}
		if _, err := v.Decode(bad); err == nil {
			t.Errorf("accepted invalid %s", field)
		}
	}
}
