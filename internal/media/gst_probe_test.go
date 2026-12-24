package media

import (
	"bytes"
	"testing"
)

// fakeGstRegistry lays features out as GStreamer's registry cache does: the
// magic and version, then per feature its fixed-size record, its name and its
// type name, each string ending in a NUL (gstregistrychunks.c).
func fakeGstRegistry(features ...string) []byte {
	var b bytes.Buffer
	b.WriteString(gstRegistryMagic)
	b.Write(append([]byte("1.23.90"), make([]byte, 64-len("1.23.90"))...))
	for _, f := range features {
		b.Write([]byte{0x80, 0x01, 0, 0, 0x2c, 0, 0, 0})
		b.WriteString(f + "\x00")
		b.WriteString("GstElementFactory\x00")
	}
	return b.Bytes()
}

func TestGstRegistryFindsHardwareDecoders(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		registry []byte
		want     hwDecoders
	}{
		{"VA-API HEVC and AV1", fakeGstRegistry("playbin", "vah265dec", "vah264dec", "vaav1dec"), hwDecoders{hevc: true, av1: true}},
		{"NVDEC HEVC", fakeGstRegistry("nvh265dec", "avdec_h265"), hwDecoders{hevc: true}},
		{"software only", fakeGstRegistry("avdec_h265", "dav1ddec", "vah264dec"), hwDecoders{}},
		// A longer name holding a decoder's is not the decoder.
		{"names within names", fakeGstRegistry("xvah265dec", "my-vaav1dec"), hwDecoders{}},
		{"not a registry", []byte("vah265dec\x00vaav1dec\x00"), hwDecoders{}},
		{"empty", nil, hwDecoders{}},
	} {
		if got := hwDecodersFrom(gstRegistryHas(tc.registry)); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGstInspectListingFindsHardwareDecoders(t *testing.T) {
	t.Parallel()
	va := "Plugin Details:\n  Name                     va\n\n  vah264dec: VA-API H.264 Decoder\n  vah265dec: VA-API H.265 Decoder\n  vaav1dec: VA-API AV1 Decoder\n\n  3 features:\n"
	if got := hwDecodersFrom(gstInspectHas(va)); got != (hwDecoders{hevc: true, av1: true}) {
		t.Fatalf("va listing: %+v", got)
	}
	if got := hwDecodersFrom(gstInspectHas("  vah264dec: VA-API H.264 Decoder\n")); got != (hwDecoders{}) {
		t.Fatalf("H.264-only listing: %+v", got)
	}
}

func TestGstRegistryPathFollowsGStreamer(t *testing.T) {
	t.Parallel()
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	for _, tc := range []struct {
		env    map[string]string
		goarch string
		want   string
	}{
		{map[string]string{"GST_REGISTRY_1_0": "/r1.bin", "GST_REGISTRY": "/r0.bin", "HOME": "/home/u"}, "amd64", "/r1.bin"},
		{map[string]string{"GST_REGISTRY": "/r0.bin", "HOME": "/home/u"}, "amd64", "/r0.bin"},
		{map[string]string{"XDG_CACHE_HOME": "/xdg", "HOME": "/home/u"}, "amd64", "/xdg/gstreamer-1.0/registry.x86_64.bin"},
		{map[string]string{"XDG_CACHE_HOME": "relative", "HOME": "/home/u"}, "arm64", "/home/u/.cache/gstreamer-1.0/registry.aarch64.bin"},
		{map[string]string{}, "amd64", ""},
	} {
		if got := gstRegistryPath(env(tc.env), tc.goarch); got != tc.want {
			t.Errorf("gstRegistryPath(%v, %s) = %q, want %q", tc.env, tc.goarch, got, tc.want)
		}
	}
}
