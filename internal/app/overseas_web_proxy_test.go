package app

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Wait for the client FIN before replying, so losing either the buffered
// bytes following CONNECT or the half-close breaks the test.
func replyAfterFIN(c net.Conn, r io.Reader) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	data, err := io.ReadAll(r)
	if err == nil {
		fmt.Fprintf(c, "reply:%s", data)
	}
}

func mockWebSOCKS(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				var b [260]byte
				if _, err := io.ReadFull(c, b[:2]); err != nil || b[0] != 5 {
					return
				}
				methods := b[:b[1]]
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				switch string(methods) {
				case "\x00":
					c.Write([]byte{5, 0})
				case "\x00\x02":
					c.Write([]byte{5, 2})
					const auth = "\x01\x04test\x03a:b"
					if _, err := io.ReadFull(c, b[:len(auth)]); err != nil || string(b[:len(auth)]) != auth {
						return
					}
					c.Write([]byte{1, 0})
				default:
					return
				}
				if _, err := io.ReadFull(c, b[:5]); err != nil || string(b[:4]) != "\x05\x01\x00\x03" {
					return
				}
				n := int(b[4])
				if _, err := io.ReadFull(c, b[:n+2]); err != nil || string(b[:n]) != "site.invalid" {
					return
				}
				port := binary.BigEndian.Uint16(b[n : n+2])
				c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
				switch port {
				case 80:
					r, err := http.ReadRequest(bufio.NewReader(c))
					if err != nil || r.URL.IsAbs() || r.Host != "site.invalid" || r.Header.Get("Proxy-Authorization") != "" {
						return
					}
					fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n%s", r.RequestURI)
				case 443:
					replyAfterFIN(c, c)
				}
			}()
		}
	}()
	return "socks5://" + ln.Addr().String()
}

func TestWebProxySwitchClosesTunnels(t *testing.T) {
	t.Parallel()
	upstream, _ := url.Parse(mockWebSOCKS(t))
	p, err := newWebProxy(upstream)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	local, _ := url.Parse(p.endpoint)
	second, _ := url.Parse(mockWebSOCKS(t))
	for _, next := range []*url.URL{second, nil} {
		c, err := net.DialTimeout("tcp", local.Host, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(c, "CONNECT site.invalid:443 HTTP/1.1\r\nHost: site.invalid:443\r\n\r\n")
		r := bufio.NewReader(c)
		resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
		if err != nil || resp.StatusCode != 200 {
			t.Fatal("could not establish tunnel", err)
		}
		p.set(next)
		if _, err := r.ReadByte(); err != io.EOF {
			t.Fatal("old tunnel was not closed", err)
		}
	}
}

func TestWebProxyForwardAndConnect(t *testing.T) {
	t.Parallel()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", r.Header.Get("Proxy-Authorization"))
		user, pass, ok := r.BasicAuth()
		if !ok || user != "test" || pass != "a:b" {
			w.WriteHeader(407)
			return
		}
		if r.Method != http.MethodConnect {
			if !r.URL.IsAbs() || r.URL.Host != "site.invalid" {
				w.WriteHeader(400)
				return
			}
			io.WriteString(w, r.URL.RequestURI())
			return
		}
		if r.Host != "site.invalid:443" {
			w.WriteHeader(400)
			return
		}
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\nfirst:")
		replyAfterFIN(c, rw.Reader)
	})
	h := httptest.NewServer(handler)
	defer h.Close()
	s := httptest.NewTLSServer(handler)
	defer s.Close()
	p, err := newWebProxy(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	local, _ := url.Parse(p.endpoint)
	if local.Hostname() != "127.0.0.1" {
		t.Fatal("not loopback")
	}
	tr := &http.Transport{Proxy: http.ProxyURL(local)}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for _, raw := range []string{strings.Replace(h.URL, "127.0.0.1", "localhost", 1), mockWebSOCKS(t), s.URL} {
		u, _ := url.Parse(raw)
		t.Run(u.Scheme, func(t *testing.T) {
			want := "reply:hello"
			u.User = url.UserPassword("test", "a:b")
			if u.Scheme != "socks5" {
				want = "first:" + want
			}
			p.set(u)
			if u.Scheme == "https" {
				p.upstream.Load().transport.TLSClientConfig.RootCAs = s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
			}
			const path = "/plain?x=a%2Bb&x=2"
			req, _ := http.NewRequest("GET", "http://site.invalid"+path, nil)
			req.Header.Set("Proxy-Authorization", "must-not-forward")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 || string(data) != path {
				t.Fatalf("HTTP %d %q %v", resp.StatusCode, data, err)
			}
			c, err := net.DialTimeout("tcp", local.Host, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			io.WriteString(c, "CONNECT site.invalid:443 HTTP/1.1\r\nHost: site.invalid:443\r\n\r\nhello")
			c.(*net.TCPConn).CloseWrite()
			data, err = io.ReadAll(c)
			if err != nil || string(data) != "HTTP/1.1 200 Connection Established\r\n\r\n"+want {
				t.Fatalf("tunnel %q %v", data, err)
			}
		})
	}
}
