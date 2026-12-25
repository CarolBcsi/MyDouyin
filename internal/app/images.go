package app

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

// images loads pictures (covers, avatars) by address for the view, a few at
// a time, and keeps those shown lately: a grid scrolled far down lets the
// ones above go, and loads them again if they come back.
type images struct {
	fetch         func(url string) ([]byte, error)
	post          func(func()) // runs on the main thread, where get and sweep run
	m             map[string]*picture
	slots         chan struct{} // downloads at once
	soft          chan struct{}
	decoding      chan struct{} // full-size source images being decoded at once
	cacheDir      string        // optional bounded disk cache of scaled cover bytes
	cacheKeep     int           // files kept there; 0 for coverCacheMaxFiles
	frame         int
	bytes         int
	releasePixels bool        // true on GPU windows: drop CPU pixels after GPU upload
	failed        func(error) // on the main thread, when a picture fails to load
	keep, budget  int         // past these many pictures or decoded bytes sweep evicts; 0 for keepPictures, pictureBudget
}

type imageLane uint8

const (
	imageLaneMain imageLane = iota
	imageLaneSoft
)

type picture struct {
	bmp      *ui.Bitmap
	url      string // where it was last asked for from
	loading  bool
	failed   bool // kept, so a broken address is not asked for every frame
	retries  int  // how often it was asked for again on its own (pictureRetries)
	retryAt  time.Time
	used     int  // the frame that last showed it
	drawn    int  // first frame (1-based) that returned bmp to the view
	released bool // ReleasePixels called after GPU upload
	bytes    int
	player   *ui.VideoPlayer // its frames, for a moving one asked for by getMotion; closed as it goes
}

// drop closes p's player, as p leaves the cache.
func (p *picture) drop() {
	if p.player != nil {
		p.player.Close()
	}
	arrivalsMu.Lock()
	delete(arrivals, p.bmp)
	arrivalsMu.Unlock()
}

// arrivals is the frame each picture's bitmap first went to the view, and
// the images whose frames those are, so that a cover fades in as it arrives
// (coverFadeFor) and not again whenever its element is built anew: a list
// coming back from a page laid over it, a post opened and closed, built
// every cover again and faded them all in, as if they loaded again. Each
// window's images go on its own main thread, so arrivalsMu guards it.
var (
	arrivalsMu sync.Mutex
	arrivals   = map[*ui.Bitmap]arrival{}
)

type arrival struct {
	im    *images
	frame int
}

// noFade shows an element at once, with no Enter.
var noFade = ui.ElementTransition{Duration: -1}

// coverFadeFor is coverFade for a picture that arrived this frame, and
// noFade for one the cache already had.
func coverFadeFor(bmp *ui.Bitmap) ui.ElementTransition {
	arrivalsMu.Lock()
	a, ok := arrivals[bmp]
	arrivalsMu.Unlock()
	if ok && a.im.frame-a.frame <= 1 {
		return coverFade
	}
	return noFade
}

const (
	keepPictures    = 48
	pictureBudget   = 12 << 20 // decoded pixels; GPU textures may hold another copy
	commentFullEdge = 1600
	wideCoverEdge   = 1760 // 精选's 16:9 cover, whole, for its big card
	pictureEdge     = 720
	coverEdge       = 640 // 精选's and 直播's covers whole: a card 2x wide needs about as much
	thumbEdge       = 320
	commentPicEdge  = 256
	avatarEdge      = 160
	emojiEdge       = 64
	// readLongEdge caps a picture read across (getReadable) on its longer
	// side: the largest texture a D3D11 or Metal device takes.
	readLongEdge = 16384
)

func newImages(fetch func(string) ([]byte, error), post func(func())) *images {
	return &images{fetch: fetch, post: post, m: map[string]*picture{}, slots: make(chan struct{}, 12), soft: make(chan struct{}, 2), decoding: make(chan struct{}, 4)}
}

func (a *app) initFeedImages() {
	a.img = newImages(a.fetchImage, a.post)
	a.img.failed = a.imageFailed
	a.img.cacheDir = a.coverCacheDir()
	a.img.releasePixels = true
	// Two 20-card grids at 640×480 need 47 MiB, plus avatars and posters.
	a.img.keep, a.img.budget = 96, 56<<20
}

// get returns the picture at url decoded up to pictureEdge, nil while it loads
// or if it failed; asking starts the loading. A nil images has none, as in a
// test without a client.
func (im *images) get(url string) *ui.Bitmap {
	return im.getSized(url, pictureEdge)
}

// getSized returns the picture at url scaled to fit within maxEdge pixels on
// its longest side, keeping memory proportional to the display size.
func (im *images) getSized(raw string, maxEdge int) *ui.Bitmap {
	key := raw
	if maxEdge == coverEdge || maxEdge == pictureEdge {
		key = douyinCoverKey(raw)
	}
	return im.getKeyed(key, raw, maxEdge)
}

func (im *images) getSizedSoft(raw string, maxEdge int) *ui.Bitmap {
	return im.show(im.picture(raw, raw, maxEdge, false, false, imageLaneSoft))
}

// warm starts loading, on the soft lane, the picture getKeyed(key, url,
// maxEdge) will ask for, and keeps it this frame. It stays undrawn, so its
// pixels wait in memory rather than being decoded again when it shows.
func (im *images) warm(key, url string, maxEdge int) {
	im.picture(key, url, maxEdge, false, false, imageLaneSoft)
}

// show is p's bitmap for the view, marking it drawn so sweep releases its
// pixels once the GPU has them.
func (im *images) show(p *picture) *ui.Bitmap {
	if p == nil {
		return nil
	}
	if p.bmp != nil && p.drawn == 0 {
		p.drawn = im.frame + 1
		arrivalsMu.Lock()
		arrivals[p.bmp] = arrival{im, im.frame}
		arrivalsMu.Unlock()
	}
	return p.bmp
}

// Douyin rotates signatures, request IDs and CDN shards for the same cover.
// Keep the image path (including its crop) and any rendering parameters.
func douyinCoverKey(raw string) string {
	if !strings.Contains(raw, ".douyinpic.com/") || !strings.Contains(raw, "x-signature=") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(u.Host, ".douyinpic.com") || u.Path == "" {
		return raw
	}
	q := u.Query()
	q.Del("x-signature")
	q.Del("x-expires")
	q.Del("l")
	u.RawQuery = q.Encode()
	if strings.HasSuffix(u.Host, "-pc-sign.douyinpic.com") {
		u.Host = "pc-sign.douyinpic.com"
	}
	return u.String()
}

// getFull returns the picture at url decoded up to commentFullEdge under a
// distinct cache key so a lightbox never reuses a 256px comment thumbnail,
// and the player of its frames if it moves (getMotion).
func (im *images) getFull(url string) (*ui.Bitmap, *ui.VideoPlayer) {
	return im.getMotion("@full:"+url, url, commentFullEdge)
}

// loadedCopy returns the largest picture already loaded from one of urls,
// under any key, with the player of its frames if it moves; nil for none. It
// shows at once what another size of the same picture is loading for.
func (im *images) loadedCopy(urls ...string) (*ui.Bitmap, *ui.VideoPlayer) {
	if im == nil {
		return nil, nil
	}
	var best *picture
	var bestKey string
	for key, p := range im.m {
		if p.bmp == nil || !slices.Contains(urls, p.url) {
			continue
		}
		if best == nil || p.bytes > best.bytes || p.bytes == best.bytes && key < bestKey {
			best, bestKey = p, key
		}
	}
	if best == nil {
		return nil, nil
	}
	best.used = im.frame
	return im.show(best), best.player
}

// getReadable returns the picture at url to read at full width: its shorter
// side, not its longer, up to photoEdge, so a long picture (a screenshot, a
// poster) keeps the width it has rather than a few hundred pixels (#740).
func (im *images) getReadable(url string) *ui.Bitmap {
	return im.show(im.picture("@read:"+url, url, photoEdge, false, true, imageLaneMain))
}

func (im *images) getKeyed(key, url string, maxEdge int) *ui.Bitmap {
	return im.show(im.picture(key, url, maxEdge, false, false, imageLaneMain))
}

// getMotion is getKeyed for a picture that may move, a comment's GIF or
// animated WebP (#230): with its still, the player of its frames, which
// ui.Video plays while it shows; nil for a still one.
func (im *images) getMotion(key, url string, maxEdge int) (*ui.Bitmap, *ui.VideoPlayer) {
	if p := im.picture("@motion:"+key, url, maxEdge, true, false, imageLaneMain); p != nil {
		return im.show(p), p.player
	}
	return nil, nil
}

// picture is the picture kept by key, nil until it has loaded or failed;
// asking starts the loading, with a player of its frames if motion. maxEdge
// bounds its longer side, or its shorter one across.
func (im *images) picture(key, url string, maxEdge int, motion, across bool, lane imageLane) *picture {
	if im == nil || url == "" {
		return nil
	}
	if maxEdge <= 0 {
		maxEdge = pictureEdge
	}
	ch := im.slots
	if lane == imageLaneSoft {
		ch = im.soft
	}
	p := im.m[key]
	if p == nil {
		select {
		case ch <- struct{}{}:
		default:
			return nil // the next redraw retries visible pictures; no unbounded map or queue
		}
		p = &picture{url: url, loading: true, used: im.frame}
		im.m[key] = p
		go im.load(key, url, p, maxEdge, motion, across, lane)
		return nil
	}
	p.used = im.frame
	if p.failed && !p.loading && p.url != url { // a renewed signature may work where the old one failed
		p.failed, p.retries, p.retryAt = false, 0, time.Time{}
	}
	if p.bmp == nil && !p.loading && (!p.failed || !p.retryAt.IsZero() && !time.Now().Before(p.retryAt)) {
		select {
		case ch <- struct{}{}:
		default:
			return nil
		}
		p.loading, p.url = true, url
		go im.load(key, url, p, maxEdge, motion, across, lane)
		return nil
	}
	return p
}

const maxPicturePixels = 16 << 20

// maxLargePixels bounds the picture decoded only to be scaled down, a phone's
// photo at its full 24 or 48 megapixels. Go takes 176 MB for a progressive
// JPEG of 24, so largePicture lets one at a time through.
const maxLargePixels = 64 << 20

var largePicture sync.Mutex

// Bilibili can fit an oversized original inside a box without cropping it.
// Copy and save still use fetch directly to get the original file.
func (im *images) fetchForDisplay(raw string) ([]byte, error) {
	data, err := im.fetch(raw)
	if err != nil || !strings.Contains(raw, ".hdslb.com/bfs/") || strings.ContainsAny(raw, "@?#") {
		return data, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && int64(cfg.Width)*int64(cfg.Height) > maxPicturePixels {
		return im.fetch(raw + "@3840w_3840h.jpg")
	}
	return data, nil
}

// failedAt reports whether the picture asked for by key failed to load. It
// may be on its way again.
func (im *images) failedAt(key string) bool {
	if im == nil {
		return false
	}
	p := im.m[key]
	return p != nil && p.failed
}

// gaveUp reports whether the picture asked for by key failed for good: it is
// asked for no more until retry.
func (im *images) gaveUp(key string) bool {
	return im.failedAt(key) && !im.m[key].loading && im.m[key].retryAt.IsZero()
}

// retry has the next frame ask again for the picture kept by key, which
// failed.
func (im *images) retry(key string) {
	if im.failedAt(key) && !im.m[key].loading {
		delete(im.m, key)
	}
}

// pictureRetries is how long after each failure a picture still showing is
// asked for again.
var pictureRetries = [...]time.Duration{2 * time.Second, 6 * time.Second, 20 * time.Second}

// refusedPicture matches how the clients report an HTTP status that asking
// again does not change, all of 4xx but a timeout and being asked too often.
var refusedPicture = regexp.MustCompile(`(?i)\b(?:http|media|image) 4(?:0[0-79]|1\d|2[0-46-8]|[3-9]\d)\b`)

func (im *images) load(key, url string, p *picture, maxEdge int, motion, across bool, lane imageLane) {
	var bmp *ui.Bitmap
	var player *ui.VideoPlayer
	var encoded []byte
	var err error
	passing := false // err may be gone if asked again
	playing := 0     // the bytes the player holds
	cacheDir := im.cacheDir
	if cached := readCoverCache(cacheDir, key, maxEdge); len(cached) > 0 && !motion {
		if b, derr := ui.DecodeBitmap(cached); derr == nil {
			bmp = b
		}
	}
	if bmp == nil {
		var raw []byte
		raw, err = im.fetchForDisplay(url)
		passing = err != nil && !refusedPicture.MatchString(err.Error())
		if err == nil {
			im.decoding <- struct{}{}
			bmp, encoded, err = decodePictureBytes(raw, maxEdge, across)
			if motion && err == nil {
				if d, n := motionDecoder(raw); d != nil {
					if player, _ = ui.NewVideoPlayer(d); player != nil {
						player.SetLoop(true)
						playing = n
					}
				}
			}
			<-im.decoding
		}
	}
	if lane == imageLaneSoft {
		<-im.soft
	} else {
		<-im.slots
	}
	im.post(func() {
		if im.m[key] != p {
			if player != nil {
				player.Close()
			}
			return
		}
		p.loading, p.bmp, p.player, p.failed = false, bmp, player, err != nil
		if err != nil {
			p.retryAt = time.Time{}
			if passing && p.retries < len(pictureRetries) {
				wait := pictureRetries[p.retries]
				p.retries++
				p.retryAt = time.Now().Add(wait)
				time.AfterFunc(wait, func() { im.post(func() {}) }) // a frame, which asks if it still shows
			}
			if im.failed != nil {
				im.failed(err)
			}
		}
		if bmp != nil {
			w, h := bmp.Size()
			p.bytes = w*h*4 + playing
			im.bytes += p.bytes
		}
	})
	if err == nil {
		queueCoverWrite(cacheDir, key, maxEdge, encoded, cmp.Or(im.cacheKeep, coverCacheMaxFiles))
	}
}

// clear drops all cached pictures and resets accounted bytes so inactive modes
// or left photo albums release decoded bitmaps back to GC.
func (im *images) clear() {
	if im == nil {
		return
	}
	for _, p := range im.m {
		p.drop()
	}
	clear(im.m)
	im.bytes = 0
}

// sweep ends a frame: releases CPU pixels of bitmaps already uploaded to the
// GPU, then evicts the least recently seen pictures until back within budget.
func (im *images) sweep() {
	if im == nil {
		return
	}
	if im.releasePixels {
		for _, p := range im.m {
			if p.bmp != nil && !p.released && p.drawn > 0 && im.frame >= p.drawn {
				p.bmp.ReleasePixels()
				p.released = true
			}
		}
	}
	keep, budget := keepPictures, pictureBudget
	if im.keep > 0 {
		keep, budget = im.keep, im.budget
	}
	if len(im.m) > keep || im.bytes > budget {
		var stale []string
		for key, p := range im.m {
			if !p.loading && p.used < im.frame {
				stale = append(stale, key)
			}
		}
		// A list left all at once was last seen in one frame: its top, which
		// showed first, goes before the end it was scrolled to.
		slices.SortFunc(stale, func(a, b string) int {
			return cmp.Or(cmp.Compare(im.m[a].used, im.m[b].used), cmp.Compare(im.m[a].drawn, im.m[b].drawn))
		})
		for _, key := range stale {
			if len(im.m) <= keep && im.bytes <= budget {
				break
			}
			p := im.m[key]
			im.bytes -= p.bytes
			p.drop()
			delete(im.m, key)
		}
	}
	im.frame++
}

func decodePicture(data []byte) (*ui.Bitmap, error) {
	return decodePictureEdge(data, pictureEdge)
}

func decodePictureEdge(data []byte, maxEdge int) (*ui.Bitmap, error) {
	bmp, _, err := decodePictureEdgeBytes(data, maxEdge)
	return bmp, err
}

func decodePictureEdgeBytes(data []byte, maxEdge int) (*ui.Bitmap, []byte, error) {
	return decodePictureBytes(data, maxEdge, false)
}

// fitPicture is the size a w×h picture decodes to, never scaled up: its
// longer side at most edge or, across, its shorter side at most edge and
// its longer at most readLongEdge.
func fitPicture(w, h, edge int, across bool) (int, int) {
	long, side := max(w, h), max(w, h)
	if across {
		side = min(w, h)
	}
	num, den := 1, 1
	if side > edge {
		num, den = edge, side
	}
	if across && long*num > readLongEdge*den {
		num, den = readLongEdge, long
	}
	if num == den {
		return w, h
	}
	return max(1, w*num/den), max(1, h*num/den)
}

// decodePictureBytes decodes data with its longer side up to maxEdge or,
// across, its shorter side up to maxEdge and its longer up to readLongEdge.
func decodePictureBytes(data []byte, maxEdge int, across bool) (*ui.Bitmap, []byte, error) {
	if isSVG(data) {
		var err error
		if data, err = svgPicture(data, maxEdge, across); err != nil {
			return nil, nil, err
		}
	}
	data = webPPreview(data)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		rgba, nerr := decodeNativeImage(data, onOff(across, readLongEdge, maxEdge))
		if nerr != nil {
			return nil, nil, err
		}
		var buf bytes.Buffer
		if isOpaqueRGBA(rgba) {
			err = jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 84})
		} else {
			err = png.Encode(&buf, rgba)
		}
		if err == nil {
			if bmp, derr := ui.DecodeBitmap(buf.Bytes()); derr == nil {
				return bmp, buf.Bytes(), nil
			}
		}
		return ui.NewBitmap(rgba), nil, nil
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width <= 0 || cfg.Height <= 0 || pixels > maxLargePixels {
		return nil, nil, fmt.Errorf("cover dimensions exceed limit: %dx%d", cfg.Width, cfg.Height)
	}
	w, h := fitPicture(cfg.Width, cfg.Height, maxEdge, across)
	if int64(w)*int64(h) > maxPicturePixels {
		return nil, nil, fmt.Errorf("cover dimensions exceed limit: %dx%d", cfg.Width, cfg.Height)
	}
	if w == cfg.Width && h == cfg.Height && format != "heic" {
		bmp, derr := ui.DecodeBitmap(data)
		if derr != nil {
			return nil, nil, derr
		}
		return bmp, data, nil
	}
	var small *image.RGBA
	if pixels > maxPicturePixels {
		largePicture.Lock()
		defer largePicture.Unlock()
		small, _ = decodeNativeImage(data, max(w, h)) // macOS scales as it decodes
	}
	if small == nil {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, nil, err
		}
		small = image.NewRGBA(image.Rect(0, 0, w, h))
		if w == img.Bounds().Dx() && h == img.Bounds().Dy() {
			draw.Copy(small, image.Point{}, img, img.Bounds(), draw.Src, nil)
		} else {
			draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		}
	}
	// Re-encode the downscaled image so ui.DecodeBitmap keeps only compact
	// compressed bytes and ReleasePixels can drop 100% of CPU RGBA pixels.
	var buf bytes.Buffer
	if format == "jpeg" || isOpaqueRGBA(small) {
		err = jpeg.Encode(&buf, small, &jpeg.Options{Quality: 82})
	} else {
		err = png.Encode(&buf, small)
	}
	if err == nil {
		if bmp, derr := ui.DecodeBitmap(buf.Bytes()); derr == nil {
			return bmp, buf.Bytes(), nil
		}
	}
	return ui.NewBitmap(small), nil, nil
}

// isSVG reports whether data is an SVG document, as 知乎 sends its formulas.
func isSVG(data []byte) bool {
	head := bytes.TrimSpace(bytes.TrimPrefix(data[:min(len(data), 1024)], []byte("\xef\xbb\xbf")))
	if bytes.HasPrefix(head, []byte("<svg")) {
		return true
	}
	return (bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<!--")) || bytes.HasPrefix(head, []byte("<!DOCTYPE svg"))) &&
		bytes.Contains(head, []byte("<svg"))
}

// svgPicture draws an SVG document at twice its size, to stay sharp, as a PNG
// on white: a formula is black on nothing, which a dark page would hide.
func svgPicture(data []byte, maxEdge int, across bool) ([]byte, error) {
	s, err := ui.ParseSVG(data)
	if err != nil {
		return nil, err
	}
	const margin = 8
	sw, sh := s.Size()
	if !(sw > 0 && sh > 0 && sw <= readLongEdge && sh <= readLongEdge) {
		return nil, fmt.Errorf("SVG size out of bounds: %gx%g", sw, sh)
	}
	w, h := fitPicture(max(1, int(2*sw)), max(1, int(2*sh)), max(1, maxEdge-2*margin), across)
	if int64(w)*int64(h) > maxPicturePixels {
		return nil, fmt.Errorf("SVG size out of bounds: %gx%g", sw, sh)
	}
	img := image.NewRGBA(image.Rect(0, 0, w+2*margin, h+2*margin))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(margin, margin, margin+w, margin+h), s.Image(w, h, nil), image.Point{}, draw.Over)
	var buf bytes.Buffer
	err = png.Encode(&buf, img)
	return buf.Bytes(), err
}

// webPPreview rewrites the first frame of an animated WebP as a still WebP.
// The shared image cache keeps a single preview, as it does for a GIF.
func webPPreview(data []byte) []byte {
	const frameHeaderSize = 16
	if len(data) < webPHeader || string(data[:4]) != "RIFF" || string(data[8:16]) != "WEBPVP8X" ||
		binary.LittleEndian.Uint32(data[16:20]) != 10 || data[20]&0x02 == 0 {
		return data
	}
	for chunks := data[webPHeader:]; len(chunks) >= 8; {
		size := uint64(binary.LittleEndian.Uint32(chunks[4:8]))
		padded := size + size%2
		if padded > uint64(len(chunks)-8) {
			break
		}
		if string(chunks[:4]) == "ANMF" && size >= frameHeaderSize+8 {
			frame := chunks[8 : 8+size]
			var dims [6]byte // the frame's dimensions, without its canvas offset
			copy(dims[:], frame[6:12])
			return webPStill(nil, data, dims, frame[frameHeaderSize:])
		}
		chunks = chunks[8+padded:]
	}
	return data
}

func isOpaqueRGBA(img *image.RGBA) bool {
	pix := img.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0xff {
			return false
		}
	}
	return true
}
