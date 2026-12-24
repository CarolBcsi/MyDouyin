package app

import (
	"testing"

	"douyin/internal/dy"
	livepkg "douyin/internal/live"
)

func TestLiveAuthCookiesReadyWaitsForHuyaDeviceCookies(t *testing.T) {
	t.Parallel()
	bare := []dy.Cookie{
		{Name: "yyuid", Value: "123456"},
		{Name: "udb_biztoken", Value: "biz"},
	}
	if !hasLiveAuthCookies(livepkg.PlatformHuya, bare) {
		t.Fatal("bare Huya cookies should count as authenticated")
	}
	if liveAuthCookiesReady(livepkg.PlatformHuya, bare) {
		t.Fatal("bare Huya cookies without udb_passdata and device cookies should not finish WebView login immediately")
	}

	onlyPassdata := append(append([]dy.Cookie{}, bare...), dy.Cookie{Name: "udb_passdata", Value: "pass"})
	if liveAuthCookiesReady(livepkg.PlatformHuya, onlyPassdata) {
		t.Fatal("Huya cookies without guid/udb_deviceid/udb_guiddata should wait")
	}

	for _, devName := range []string{"guid", "udb_deviceid", "udb_guiddata"} {
		noQimei := append(append([]dy.Cookie{}, onlyPassdata...), dy.Cookie{Name: devName, Value: "dev"})
		if liveAuthCookiesReady(livepkg.PlatformHuya, noQimei) {
			t.Fatalf("Huya cookies with udb_passdata and %s but without _qimei_uuid42 should wait", devName)
		}
		full := append(append([]dy.Cookie{}, noQimei...), dy.Cookie{Name: "_qimei_uuid42", Value: "qimei"})
		if !liveAuthCookiesReady(livepkg.PlatformHuya, full) {
			t.Fatalf("Huya cookies with udb_passdata, %s and _qimei_uuid42 should be ready", devName)
		}
	}

	douyu := []dy.Cookie{{Name: "acf_uid", Value: "12345"}}
	if !liveAuthCookiesReady(livepkg.PlatformDouyu, douyu) {
		t.Fatal("Douyu should remain ready as soon as hasLiveAuthCookies is true")
	}
}

func TestAllowedLiveQRURL(t *testing.T) {
	t.Parallel()
	for _, okURL := range []string{
		"https://udblgn.huya.com/qrLgn/getQrImg?k=abc&appId=5002",
		"https://passport.douyu.com/qr.png",
	} {
		if !allowedLiveQRURL(okURL) {
			t.Errorf("expected allowed URL: %s", okURL)
		}
	}
	for _, badURL := range []string{
		"http://udblgn.huya.com/qr.png",
		"https://evil.example.com/qr.png",
		"https://huya.com.evil.com/qr.png",
	} {
		if allowedLiveQRURL(badURL) {
			t.Errorf("expected rejected URL: %s", badURL)
		}
	}
}
