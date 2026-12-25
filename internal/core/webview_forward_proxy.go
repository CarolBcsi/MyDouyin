package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/proxy"

	"douyin/internal/netproxy"
)

const webviewTunnelIdle = 2 * time.Minute

// overseasWebDomains routes overseas WebView traffic through the configured
// proxy while domestic sites (Douyin, Bilibili, Fanqie, etc.) dial directly.
var overseasWebDomains = []string{
	"tiktok.com", "tiktokcdn.com", "tiktokcdn-us.com", "tiktokcdn-eu.com", "tiktokv.com", "tiktokv.us", "tiktokv.eu",
	"tiktokw.us", "tiktokw.eu", "tiktokapis.com", "ttwstatic.com", "byteoversea.com", "ibytedtos.com", "ibyteimg.com",
	"ipstatp.com", "muscdn.com", "musical.ly", "sgsnssdk.com", "isnssdk.com", "byteintl.com", "byteintlapi.com", "byted-static.com",
	"youtube.com", "youtu.be", "ytimg.com", "googlevideo.com", "google.com", "gstatic.com", "googleapis.com", "ggpht.com",
	"x.com", "twitter.com", "twimg.com", "t.co", "instagram.com", "cdninstagram.com", "fbcdn.net", "facebook.com", "fbsbx.com",
	"reddit.com", "redd.it", "redditmedia.com", "redditstatic.com",
	"recaptcha.net", "hcaptcha.com", "arkoselabs.com", "funcaptcha.com", "cloudflare.com",
}

func isOverseasWebHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	for _, d := range overseasWebDomains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func isLoopbackOrUnspecifiedHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// webviewForwardProxy is a loopback HTTP/CONNECT proxy for Android WebView:
// overseas domains use the configured proxy; domestic hosts dial directly (#1250).
type webviewForwardProxy struct {
	endpoint      string
	server        *http.Server
	ctx           context.Context
	cancel        context.CancelFunc
	dialer        *net.Dialer
	direct        *http.Transport
	upstream      atomic.Pointer[webviewProxyUpstream]
	allowLoopback bool
}

type webviewProxyUpstream struct {
	url       *url.URL
	ctx       context.Context
	cancel    context.CancelFunc
	transport *http.Transport
	tlsConfig *tls.Config
}

func newWebviewForwardProxy() (*webviewForwardProxy, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	direct := &http.Transport{Proxy: nil, DialContext: dialer.DialContext, ResponseHeaderTimeout: 20 * time.Second, MaxIdleConns: 16, MaxIdleConnsPerHost: 8, IdleConnTimeout: 60 * time.Second}
	p := &webviewForwardProxy{endpoint: "http://" + ln.Addr().String(), ctx: ctx, cancel: cancel, dialer: dialer, direct: direct}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go p.server.Serve(ln)
	return p, nil
}

func (p *webviewForwardProxy) setURL(u *url.URL) {
	var next *webviewProxyUpstream
	if u != nil {
		ctx, cancel := context.WithCancel(p.ctx)
		tr := netproxy.NewTransport(http.ProxyURL(u))
		tr.ForceAttemptHTTP2 = false
		var tlsCfg *tls.Config
		if strings.EqualFold(u.Scheme, "https") {
			tlsCfg = &tls.Config{ServerName: u.Hostname(), NextProtos: []string{"http/1.1"}}
			tr.TLSClientConfig = tlsCfg
		}
		next = &webviewProxyUpstream{u, ctx, cancel, tr, tlsCfg}
	}
	if old := p.upstream.Swap(next); old != nil {
		old.cancel()
		old.transport.CloseIdleConnections()
	}
}
func (p *webviewForwardProxy) active() bool { return p.upstream.Load() != nil }
func (p *webviewForwardProxy) close() {
	p.setURL(nil)
	p.cancel()
	p.direct.CloseIdleConnections()
	_ = p.server.Close()
}

func (p *webviewForwardProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r.Host)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	host := r.URL.Hostname()
	if !p.allowLoopback && isLoopbackOrUnspecifiedHost(host) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	tr, lifeCtx := p.direct, p.ctx
	if up := p.upstream.Load(); up != nil && isOverseasWebHost(host) {
		tr, lifeCtx = up.transport, up.ctx
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(lifeCtx, cancel)()
	(&httputil.ReverseProxy{Transport: tr, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.Out.Header.Del("Proxy-Authorization")
		pr.Out.URL.RawQuery = pr.In.URL.RawQuery
	}}).ServeHTTP(w, r.WithContext(ctx))
}

func (p *webviewForwardProxy) handleConnect(w http.ResponseWriter, target string) {
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || port == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !p.allowLoopback && isLoopbackOrUnspecifiedHost(host) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var remote net.Conn
	var reader io.Reader
	lifeCtx := p.ctx
	if up := p.upstream.Load(); up != nil && isOverseasWebHost(host) {
		lifeCtx = up.ctx
		remote, reader, err = up.connect(target)
	} else {
		dialCtx, cancel := context.WithTimeout(p.ctx, 20*time.Second)
		remote, err = p.dialer.DialContext(dialCtx, "tcp", target)
		cancel()
		reader = remote
	}
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer remote.Close()
	client, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	closeBoth := func() { _ = client.Close(); _ = remote.Close() }
	defer context.AfterFunc(lifeCtx, closeBoth)()
	idle := time.AfterFunc(webviewTunnelIdle, closeBoth)
	defer idle.Stop()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	copyTo := func(dst net.Conn, src io.Reader) {
		if _, err := io.Copy(webviewTunnelWriter{dst, idle}, src); err != nil {
			closeBoth()
		} else if c, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		}
	}
	done := make(chan struct{})
	go func() { copyTo(remote, rw.Reader); close(done) }()
	copyTo(client, reader)
	<-done
}

type webviewTunnelWriter struct {
	conn net.Conn
	idle *time.Timer
}

func (w webviewTunnelWriter) Write(b []byte) (int, error) {
	w.idle.Reset(webviewTunnelIdle)
	return w.conn.Write(b)
}

var defaultProxyPorts = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}

func (up *webviewProxyUpstream) connect(target string) (net.Conn, io.Reader, error) {
	ctx, cancel := context.WithTimeout(up.ctx, 20*time.Second)
	defer cancel()
	u, scheme := up.url, strings.ToLower(up.url.Scheme)
	port := u.Port()
	if port == "" {
		port = defaultProxyPorts[scheme]
	}
	conn, err := up.transport.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return nil, nil, err
	}
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	if scheme == "socks5" || scheme == "socks5h" {
		if d, err := proxy.FromURL(u, nil); err == nil {
			if _, err = d.(interface {
				DialWithConn(context.Context, net.Conn, string, string) (net.Addr, error)
			}).DialWithConn(ctx, conn, "tcp", target); err == nil {
				return conn, conn, nil
			}
		}
		_ = conn.Close()
		return nil, nil, fmt.Errorf("socks5 connect %s failed", target)
	}
	stream := conn
	if scheme == "https" {
		tlsConn := tls.Client(conn, up.tlsConfig.Clone())
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, nil, err
		}
		stream = tlsConn
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if u.User != nil {
		pw, _ := u.User.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pw)))
	}
	if err := req.Write(stream); err != nil {
		_ = stream.Close()
		return nil, nil, err
	}
	reader := bufio.NewReader(stream)
	if resp, err := http.ReadResponse(reader, req); err != nil || resp.StatusCode != http.StatusOK {
		_ = stream.Close()
		if err == nil {
			err = fmt.Errorf("proxy CONNECT status %d", resp.StatusCode)
		}
		return nil, nil, err
	}
	return stream, reader, nil
}
