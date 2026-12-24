package core

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
)

func mockWebviewSOCKS(t *testing.T, wantHost string) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				var b [260]byte
				ok := func(n int, want string) bool {
					_, err := io.ReadFull(c, b[:n])
					return err == nil && (want == "" || string(b[:n]) == want)
				}
				if !ok(2, "") || b[0] != 5 || !ok(int(b[1]), "\x00\x02") {
					return
				}
				_, _ = c.Write([]byte{5, 2})
				if !ok(10, "\x01\x04test\x03a:b") {
					return
				}
				_, _ = c.Write([]byte{1, 0})
				if !ok(5, "") || string(b[:4]) != "\x05\x01\x00\x03" {
					return
				}
				n := int(b[4])
				if !ok(n+2, "") || string(b[:n]) != wantHost {
					return
				}
				_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
				if binary.BigEndian.Uint16(b[n:n+2]) == 80 {
					if r, err := http.ReadRequest(bufio.NewReader(c)); err == nil && !r.URL.IsAbs() && r.Host == wantHost && r.Header.Get("Proxy-Authorization") == "" {
						_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n%s", r.RequestURI)
					}
				} else if data, err := io.ReadAll(c); err == nil {
					_, _ = fmt.Fprintf(c, "reply:%s", data)
				}
			}()
		}
	}()
	return "socks5://test:a%3Ab@" + ln.Addr().String()
}

func TestWebviewForwardProxySchemesSplitAndSwitch(t *testing.T) {
	t.Parallel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for host, want := range map[string]bool{
		"www.tiktok.com": true, "lf16-tiktok-web.ttwstatic.com": true, "v19.tiktokcdn-us.com": true,
		"mon.byteoversea.com": true, "mssdk-va.sgsnssdk.com": true, "www.youtube.com": true, "x.com": true,
		"www.douyin.com": false, "live.douyin.com": false, "lf-cdn.byteimg.com": false,
		"is.snssdk.com": false, "fanqienovel.com": false, "eviltiktok.com": false, "tiktok.com.evil.example": false,
	} {
		if isOverseasWebHost(host) != want {
			t.Errorf("isOverseasWebHost(%q) != %v", host, want)
		}
	}

	const overseasHost = "www.tiktok.com"
	var upstreamHits atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		r.Header.Set("Authorization", r.Header.Get("Proxy-Authorization"))
		if u, p, ok := r.BasicAuth(); !ok || u != "test" || p != "a:b" {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			if !r.URL.IsAbs() || r.URL.Host != overseasHost {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, r.URL.RequestURI())
			return
		}
		if c, rw, err := http.NewResponseController(w).Hijack(); err == nil && r.Host == overseasHost+":443" {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\nfirst:")
			if data, err := io.ReadAll(rw.Reader); err == nil {
				_, _ = fmt.Fprintf(c, "reply:%s", data)
			}
		}
	})
	httpProxy, httpsProxy := httptest.NewServer(handler), httptest.NewTLSServer(handler)
	directTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "direct-ok") }))
	defer func() { httpProxy.Close(); httpsProxy.Close(); directTarget.Close() }()
	p, err := newWebviewForwardProxy()
	must(err)
	defer p.close()
	local, _ := url.Parse(p.endpoint)
	tr := &http.Transport{Proxy: http.ProxyURL(local)}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for _, raw := range []string{httpProxy.URL, httpsProxy.URL, mockWebviewSOCKS(t, overseasHost)} {
		u, _ := url.Parse(raw)
		t.Run(u.Scheme, func(t *testing.T) {
			want := "reply:hello"
			u.User = url.UserPassword("test", "a:b")
			if u.Scheme != "socks5" {
				want = "first:" + want
			}
			p.setURL(u)
			if u.Scheme == "https" {
				roots := httpsProxy.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
				up := p.upstream.Load()
				up.tlsConfig.RootCAs, up.transport.TLSClientConfig.RootCAs = roots, roots
			}
			const path = "/explore?x=a%2Bb&y=2"
			req, _ := http.NewRequest(http.MethodGet, "http://"+overseasHost+path, nil)
			req.Header.Set("Proxy-Authorization", "must-not-forward")
			resp, err := client.Do(req)
			must(err)
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(body) != path {
				t.Fatalf("HTTP %s: status=%d body=%q", u.Scheme, resp.StatusCode, body)
			}
			conn, err := net.DialTimeout("tcp", local.Host, 5*time.Second)
			must(err)
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			_, _ = io.WriteString(conn, "CONNECT "+overseasHost+":443 HTTP/1.1\r\nHost: "+overseasHost+":443\r\n\r\nhello")
			_ = conn.(*net.TCPConn).CloseWrite()
			if data, err := io.ReadAll(conn); err != nil || string(data) != "HTTP/1.1 200 Connection Established\r\n\r\n"+want {
				t.Fatalf("CONNECT %s: got %q err=%v", u.Scheme, data, err)
			}
		})
	}

	beforeHits := upstreamHits.Load()
	resp, err := client.Get(directTarget.URL)
	must(err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("loopback status = %d, want 403", resp.StatusCode)
	}
	p.allowLoopback = true
	resp, err = client.Get(directTarget.URL)
	must(err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "direct-ok" || upstreamHits.Load() != beforeHits {
		t.Fatalf("direct status=%d body=%q hits=%d/%d", resp.StatusCode, body, upstreamHits.Load(), beforeHits)
	}
	c, err := net.DialTimeout("tcp", local.Host, 5*time.Second)
	must(err)
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(c, "CONNECT "+overseasHost+":443 HTTP/1.1\r\nHost: "+overseasHost+":443\r\n\r\n")
	r := bufio.NewReader(c)
	if resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect}); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT failed: %v %v", resp, err)
	}
	p.setURL(nil)
	if _, err := r.ReadByte(); err != io.EOF {
		t.Fatalf("old tunnel not closed: %v", err)
	}
}

func TestCoreBridgeSyncsWebviewProxy(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	putProxy := func(v string) {
		if st := call(t, c, http.MethodPut, "/api/v1/settings", map[string]any{"proxyUrl": v}, nil); st != http.StatusOK {
			t.Fatalf("PUT proxyUrl=%q status=%d", v, st)
		}
	}
	putProxy("https://user:pass@proxy.example:443")
	conn := dialWS(t, c, "/api/v1/native/bridge")
	type msg struct {
		ID, Method string
		Params     struct {
			ProxyURL string `json:"proxyUrl"`
			Reset    bool   `json:"reset"`
		}
	}
	readAck := func(res any) (m msg) {
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			t.Fatalf("ws read: %v", err)
		}
		if err := wsjson.Write(ctx, conn, map[string]any{"id": m.ID, "result": res}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	initPush := readAck(map[string]any{"ok": true})
	if initPush.Method != "webview.proxy" || !strings.HasPrefix(initPush.Params.ProxyURL, "http://127.0.0.1:") || initPush.Params.Reset {
		t.Fatalf("initial push: %+v", initPush)
	}
	done := make(chan error, 1)
	go func() { _, err := c.env.Web("tiktok").Eval(ctx, "return true"); done <- err }()
	if evalReq := readAck(map[string]any{"value": true}); evalReq.Method != "webview.eval" || evalReq.Params.ProxyURL != initPush.Params.ProxyURL {
		t.Fatalf("eval req: %+v", evalReq)
	}
	if err := <-done; err != nil {
		t.Fatalf("eval err: %v", err)
	}
	putProxy("")
	if clearPush := readAck(map[string]any{"ok": true}); clearPush.Method != "webview.proxy" || clearPush.Params.ProxyURL != "" || !clearPush.Params.Reset {
		t.Fatalf("clear push: %+v", clearPush)
	}
}
