package bili

import (
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDanmakuVoucherRetriesSigned1495(t *testing.T) {
	for _, login := range []bool{false, true} {
		t.Run(fmt.Sprintf("login=%t", login), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, sessionErr := r.Cookie("SESSDATA")
				if _, err := r.Cookie("buvid3"); err != nil || (sessionErr == nil) != login || r.URL.Query().Get("oid") != "123" {
					t.Errorf("wrong device, session or cid for %s", r.URL.Path)
				}
				switch r.URL.Path {
				case "/x/v2/dm/web/seg.so":
					fmt.Fprint(w, `{"code":0,"message":"0","data":{"v_voucher":"test"}}`)
				case "/x/v2/dm/wbi/web/seg.so":
					if r.URL.Query().Get("w_rid") == "" || r.URL.Query().Get("wts") == "" {
						t.Error("missing WBI signature")
					}
					w.Write(wrapSegElems(encodeTestDanmakuElem(1, 2000, 1, 0xffffff, "签名弹幕")))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			c := New(Config{BaseURL: srv.URL})
			c.buvid3, c.wbiKey, c.wbiAt = "device", strings.Repeat("a", 32), time.Now()
			if login {
				c.session.SESSDATA = "fixture"
			}
			got, err := c.Danmaku(t.Context(), 123, time.Minute)
			if err != nil || len(got) != 1 || got[0].Text != "签名弹幕" {
				t.Fatalf("signed retry got %v, %v", got, err)
			}
		})
	}
}

func TestDanmakuMissingSegmentAndBrokenFallback1495(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/v2/dm/web/seg.so":
			if r.URL.Query().Get("segment_index") == "2" {
				w.Write(wrapSegElems(encodeTestDanmakuElem(2, 370000, 1, 0xffffff, "第二段")))
			} else {
				w.Write([]byte{0x0a, 0xff})
			}
		case "/x/v1/dm/list.so":
			if r.URL.Query().Get("oid") == "456" {
				http.Error(w, "unavailable", 503)
				return
			}
			z := gzip.NewWriter(w)
			fmt.Fprint(z, `<i><d p="1,1,25,16777215,0,0,h,1">首段</d><d p="370,1,25,16777215,0,0,h,2">重复</d></i>`)
			z.Close()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL})
	c.buvid3 = "device"
	got, err := c.Danmaku(t.Context(), 123, 7*time.Minute)
	if err != nil || len(got) != 2 || got[0].Text != "首段" || got[1].Text != "第二段" {
		t.Errorf("partial recovery got %v, %v", got, err)
	}
	if _, err := c.Danmaku(t.Context(), 456, time.Minute); err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "protobuf") {
		t.Errorf("missing segment or fallback error: %v", err)
	}
}
