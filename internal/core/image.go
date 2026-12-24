package core

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"douyin/internal/fq"
	"douyin/internal/netproxy"
	"douyin/internal/plugin"
	"github.com/gen2brain/h265/heic"
	"golang.org/x/image/draw"
)

// imageReferer is the Referer each built-in site's image CDN wants; plugins
// configure theirs via Manifest.Network.ImageReferer.
var imageReferer = map[Mode]string{
	ModeBili:     "https://www.bilibili.com/",
	ModeDouyin:   "https://www.douyin.com/",
	ModeTikTok:   "https://www.tiktok.com/",
	ModeFanqie:   "https://fanqienovel.com/",
	ModeXimalaya: "https://www.ximalaya.com/",
}

const maxImageBytes = 12 << 20

var imageProxy netproxy.Resolver

// imageClient fetches overseas covers through the configured/system proxy.
// The proxy resolves the host, so each hop's address is checked before it.
var imageClient = &http.Client{Timeout: 20 * time.Second, Transport: netproxy.NewTransport(imageProxy.Proxy), CheckRedirect: checkImageRedirect}

// directImageClient fetches domestic covers directly without routing through
// an overseas or system proxy. It dials only the public addresses it checked.
var directImageClient = &http.Client{Timeout: 20 * time.Second, Transport: publicImageTransport(), CheckRedirect: checkImageRedirect}

// configuredOriginDirectTransport dials plugin-authorized origins directly,
// pinning resolved addresses (admitting LAN/Tailscale only for authorized hosts
// while still rejecting cloud metadata, link-local, unspecified, and multicast).
var configuredOriginDirectTransport = configuredOriginImageTransport()

// configuredOriginProxyTransport routes external plugin-authorized origins
// through imageProxy while automatically bypassing proxy for LAN/Tailscale hosts.
var configuredOriginProxyTransport = netproxy.NewTransport(func(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && plugin.IsLANOrTailscaleHost(req.URL.Hostname()) {
		return nil, nil
	}
	return imageProxy.Proxy(req)
})

const maxImageRedirects = 5

var (
	awsIPv6Metadata  = netip.MustParseAddr("fd00:ec2::254")
	cloudIPv4MetaAlt = netip.MustParseAddr("100.100.100.200")
	errImageBlocked  = errBadRequest("图片地址指向本机或内网，已拒绝")
)

// imageAddrOK is the address policy of GET /api/v1/image. Covers live on
// public CDNs; lan admits loopback and private ranges, which TVBox needs for
// its local engine and NAS libraries. Link-local (cloud metadata), multicast
// and unspecified addresses are never fetched. Tests swap it to reach
// httptest servers.
var imageAddrOK = func(a netip.Addr, lan bool) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsMulticast() || a == awsIPv6Metadata || a == cloudIPv4MetaAlt {
		return false
	}
	return lan || !(a.IsLoopback() || a.IsPrivate() || cgnatPrefix.Contains(a))
}

// imageLookup resolves cover hosts; tests swap it to fake DNS answers.
var imageLookup = net.DefaultResolver.LookupNetIP

// imageHostAddrs resolves host and returns its addresses only if every one
// passes imageAddrOK, so a name cannot mix a public and a private answer.
func imageHostAddrs(ctx context.Context, host string, lan bool) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = imageLookup(ctx, "ip", host); err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errImageBlocked
	}
	for _, a := range addrs {
		if !imageAddrOK(a, lan) {
			return nil, errImageBlocked
		}
	}
	return addrs, nil
}

// checkImageURL admits an http(s) URL whose host resolves only to addresses
// imageAddrOK allows.
func checkImageURL(ctx context.Context, u *url.URL, lan bool) error {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errBadRequest("图片地址无效")
	}
	_, err := imageHostAddrs(ctx, u.Hostname(), lan)
	return err
}

func checkImageRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxImageRedirects {
		return errBadRequest("图片地址跳转次数过多")
	}
	return checkImageURL(req.Context(), req.URL, false)
}

// publicImageTransport dials only the addresses its own lookup checked, so a
// name that rebinds after the route's check still cannot reach a private one.
func publicImageTransport() *http.Transport {
	tr := netproxy.NewTransport(nil)
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		addrs, err := imageHostAddrs(ctx, host, false)
		if err != nil {
			return nil, err
		}
		var last error
		for _, a := range addrs {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return tr
}

type imageLANHostsKey struct{}

type imageLANHosts struct {
	mu    sync.RWMutex
	hosts map[string]bool
}

func (h *imageLANHosts) allow(host string) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return
	}
	h.mu.Lock()
	if h.hosts == nil {
		h.hosts = map[string]bool{}
	}
	h.hosts[host] = true
	h.mu.Unlock()
}

func (h *imageLANHosts) allowed(host string) bool {
	if h == nil {
		return false
	}
	host = strings.ToLower(strings.TrimSpace(host))
	h.mu.RLock()
	ok := h.hosts[host]
	h.mu.RUnlock()
	return ok
}

func configuredOriginImageTransport() *http.Transport {
	tr := netproxy.NewTransport(nil)
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		allowLAN := false
		if allowed, ok := ctx.Value(imageLANHostsKey{}).(*imageLANHosts); ok && allowed.allowed(host) {
			allowLAN = true
		}
		addrs, err := imageHostAddrs(ctx, host, allowLAN)
		if err != nil {
			return nil, err
		}
		var last error
		for _, a := range addrs {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return tr
}

func closeIdleImageConnections() {
	imageClient.CloseIdleConnections()
	directImageClient.CloseIdleConnections()
	configuredOriginDirectTransport.CloseIdleConnections()
	configuredOriginProxyTransport.CloseIdleConnections()
}

func (c *Core) isPluginConfiguredImageURL(m Mode, u *url.URL) bool {
	if u == nil || c.plugins == nil {
		return false
	}
	pm, ok := c.pluginManifest(m)
	return ok && pm.Network.AllowConfiguredOrigins && c.plugins.IsConfiguredOrigin(string(m), u)
}

// modeNeedsProxy reports whether m requires the overseas proxy for image
// fetches: TikTok, YouTube, TVBox when TVBoxUseProxy is enabled, or plugins
// whose manifest requests ProxyPolicy "proxy". All domestic modes go direct.
func (c *Core) modeNeedsProxy(m Mode) bool {
	switch m {
	case ModeTikTok, ModeYouTube:
		return true
	case ModeTVBox:
		return c.env != nil && c.env.settings != nil && c.env.settings.Get().TVBoxUseProxy
	default:
		if pm, ok := c.pluginManifest(m); ok {
			return strings.EqualFold(strings.TrimSpace(pm.Network.ProxyPolicy), "proxy")
		}
		return false
	}
}

// image is GET /api/v1/image: the mode fetches a cover it guards, else a
// plain GET with its site's Referer. Both paths negotiate HEIC before caching.
func (c *Core) image(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	m, _ := c.parseMode(q.Get("source"))
	raw, transform, err := c.env.posters.Resolve(string(m), q.Get("url"))
	if err != nil {
		writeError(w, errBadRequest("封面凭据无效"))
		return
	}
	u, err := url.Parse(raw)
	if m == ModeFanqie && fq.IsLocalCover(raw) {
		a, err := c.mode(m)
		if err == nil {
			var data []byte
			if data, _, _, err = a.Image(r.Context(), raw); err == nil {
				servePoster(w, r, nil, "", data)
				return
			}
		}
		writeError(w, asError(err))
		return
	}
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		writeError(w, errBadRequest("图片地址无效"))
		return
	}
	w.Header().Add("Vary", "Accept")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	isConfiguredOrigin := c.isPluginConfiguredImageURL(m, u)
	// Mode fetchers use their own clients, so the target is checked here
	// before any of them, as the proxied client relies on too.
	var resolvedToLAN bool
	if isConfiguredOrigin {
		addrs, err := imageHostAddrs(ctx, u.Hostname(), true)
		if err != nil {
			writeError(w, asError(err))
			return
		}
		for _, a := range addrs {
			a = a.Unmap()
			if a.IsLoopback() || a.IsPrivate() || cgnatPrefix.Contains(a) {
				resolvedToLAN = true
				break
			}
		}
	} else if err := checkImageURL(ctx, u, m == ModeTVBox); err != nil {
		writeError(w, asError(err))
		return
	}
	if m != "" {
		if a, err := c.mode(m); err == nil {
			data, ct, ok, err := a.Image(ctx, raw)
			if err != nil {
				writeError(w, asError(err))
				return
			}
			if ok {
				servePoster(w, r, transform, ct, data)
				return
			}
		}
	}
	var client *http.Client
	if isConfiguredOrigin {
		allowed := &imageLANHosts{}
		allowed.allow(u.Hostname())
		ctx = context.WithValue(ctx, imageLANHostsKey{}, allowed)
		tr := configuredOriginDirectTransport
		if c.modeNeedsProxy(m) && !plugin.IsLANOrTailscaleHost(u.Hostname()) && !resolvedToLAN {
			if c.env != nil && c.env.settings != nil {
				_ = imageProxy.Set(c.env.settings.Get().ProxyURL)
			}
			tr = configuredOriginProxyTransport
		}
		client = &http.Client{
			Timeout:   20 * time.Second,
			Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxImageRedirects {
					return errBadRequest("图片地址跳转次数过多")
				}
				if c.isPluginConfiguredImageURL(m, req.URL) {
					if err := checkImageURL(req.Context(), req.URL, true); err != nil {
						return err
					}
					allowed.allow(req.URL.Hostname())
					return nil
				}
				return checkImageURL(req.Context(), req.URL, false)
			},
		}
	} else {
		client = directImageClient
		if c.modeNeedsProxy(m) {
			_ = imageProxy.Set(c.env.settings.Get().ProxyURL)
			client = imageClient
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 12) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	ref := imageReferer[m]
	if pm, ok := c.pluginManifest(m); ok {
		ref = strings.TrimSpace(pm.Network.ImageReferer)
	}
	if ref != "" {
		req.Header.Set("Referer", ref)
	}
	resp, err := client.Do(req)
	if err != nil {
		if e := (*Error)(nil); errors.As(err, &e) {
			writeError(w, e)
		} else {
			writeError(w, ErrUpstream(err))
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeError(w, &Error{Status: http.StatusBadGateway, Code: "upstream", Message: "图片加载失败：" + resp.Status, Action: ActionRetry})
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		writeError(w, ErrUpstream(err))
		return
	}
	servePoster(w, r, transform, resp.Header.Get("Content-Type"), data)
}

func servePoster(w http.ResponseWriter, r *http.Request, transform *plugin.PosterTransform, ct string, data []byte) {
	if len(data) > maxImageBytes {
		writeError(w, ErrUpstream(errors.New("image too large")))
		return
	}
	if transform != nil {
		plain, err := transform.Decode(data)
		if err != nil || !strings.HasPrefix(hgImageType(plain), "image/") {
			writeError(w, ErrUpstream(errors.New("invalid encrypted image")))
			return
		}
		data, ct = plain, hgImageType(plain)
	}
	data, ct = maybeTranscodeHEIC(r, ct, data)
	writeImage(w, ct, data)
}

func writeImage(w http.ResponseWriter, ct string, data []byte) {
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}

func maybeTranscodeHEIC(r *http.Request, ct string, data []byte) ([]byte, string) {
	if strings.EqualFold(ct, "image/heic") || strings.EqualFold(ct, "image/heif") || hgImageType(data) == "image/heic" {
		ct = "image/heic"
		if !acceptsHEIF(r) {
			if jpg := heicToJPEG(data); jpg != nil {
				return jpg, "image/jpeg"
			}
		}
	}
	return data, ct
}

// An explicit retry overrides Accept. Legacy clients without Accept keep the original.
func acceptsHEIF(r *http.Request) bool {
	format := strings.TrimSpace(r.URL.Query().Get("format"))
	if strings.EqualFold(format, "jpeg") || strings.EqualFold(format, "jpg") {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return accept == "" || strings.Contains(accept, "image/heic") || strings.Contains(accept, "image/heif")
}

// readerImageURL proxies a chapter illustration with format=jpeg so Android
// 6–10 and clients without HEIC support never receive raw HEIC bytes (#1104).
func (e *env) readerImageURL(m Mode, raw string) string {
	u := e.ImageURL(m, raw)
	if u == "" {
		return ""
	}
	return u + "&format=jpeg"
}

// maxCoverPixels bounds the picture heicToJPEG decodes: 32M pixels covers tall
// vertical comic/book strips (e.g. 1200×16000 in 半小时漫画) as well as covers.
const maxCoverPixels = 32 << 20

// heicToJPEG re-encodes a HEIC cover as JPEG, or returns nil when it does not
// decode, and the route serves the original bytes as before.
func heicToJPEG(data []byte) []byte {
	cfg, err := heic.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxCoverPixels {
		return nil
	}
	img, err := heic.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	// Decode gives NRGBA; jpeg encodes RGBA without going through At per pixel.
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Copy(rgba, image.Point{}, img, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 82}); err != nil {
		return nil
	}
	return buf.Bytes()
}
