package media

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/bits"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dashMaxInitIndexBytes = 4 << 20
	dashMaxSubsegBytes    = 32 << 20
	dashAudioCacheLimit   = 8
	dashHeadProbeBytes    = 32 << 10
)

// DASHTrack describes one elementary DASH stream (video or audio) backed by
// an fMP4 file with SegmentBase init and sidx byte ranges.
type DASHTrack struct {
	URLs       []string
	InitRange  string // e.g. "0-983"; if this or IndexRange is empty, moov and sidx are found in the file head
	IndexRange string // e.g. "984-1527"
	Bandwidth  int
	Codecs     string
	Width      int
	Height     int
	FrameRate  string
	// DecryptKey is the 16-byte AES-128 content key of a CENC (cenc,
	// AES-CTR) protected track; nil for clear tracks.
	DecryptKey []byte
}

// DASHSource configures a split-track DASH VOD stream bridged over the local
// loopback proxy as HLS (zero FFmpeg: split HLS v7 fMP4 on macOS; muxed
// single-stream HLS v7 fMP4 on Windows).
type DASHSource struct {
	Video          DASHTrack
	Audio          *DASHTrack
	Duration       time.Duration
	ForceMuxedFMP4 bool // forces single-stream muxed fMP4 HLS (used by cross-platform tests)
	// Accel, when set, fetches the tracks' bytes over parallel connections
	// and CDN hosts and the next video subsegments ahead (dash_ripper.go).
	Accel *DASHAccel
	// Refresh, when set, asks the service for the tracks' addresses again, as
	// those above fail or prove too slow (dash_readdress.go). They must be of
	// the very same files: the plan keeps the indexes it read.
	Refresh func(context.Context) (DASHAddresses, error)
}

type dashMuxMode int

const (
	dashModeSplitFMP4 dashMuxMode = iota
	dashModeMuxedFMP4
)

type dashTrackState struct {
	track      DASHTrack
	hosts      []string // track.URLs' hosts
	findRanges bool     // init/index ranges come from the file head, not the manifest
	initStart  int64
	initEnd    int64
	indexStart int64
	indexEnd   int64

	mu           sync.Mutex
	activeURLIdx int   // of track.URLs, which setURLs replaces
	slow         int   // subsegments in a row that took longer than they play
	totalSize    int64 // real upstream entity length from Content-Range

	// Cached head bytes covering initRange (and usually indexRange too) so
	// AVPlayer's initial #EXT-X-MAP fetch returns from RAM in 0 ms.
	cacheStart int64
	cacheData  []byte
	initBytes  []byte
	hevcDiag   string

	videoRange    string // "PQ", "HLG", or ""
	audioChannels int    // detected channel count (e.g. 2)
	hlsCodec      string // RFC 6381 codec for the HLS CODECS attribute

	// cenc decrypts a CENC track: cacheData is decrypted once at init, media
	// bytes as they are fetched.
	cenc *cencPlan

	sidx   *SIDX
	meta   *InitTrackMeta // populated in muxed fMP4 mode
	cumDur []uint64       // length = len(sidx.Refs)+1, cumulative ticks in sidx.Timescale

	// Small bounded cache of recently fetched audio subsegments for muxing.
	segMu    sync.Mutex
	segOrder []int
	segCache map[int][]fMP4Sample

	// ahead holds video subsegments fetched ahead of the player; nil without
	// DASHSource.Accel and for audio.
	ahead *aheadCache
}

type dashPlan struct {
	client  *http.Client
	headers map[string]string
	mode    dashMuxMode
	accel   *DASHAccel // nil: one connection at a time, host after host
	// addresses replaces the tracks' addresses; nil without DASHSource.Refresh.
	addresses *readdresser

	video *dashTrackState
	audio *dashTrackState

	initMP4    []byte
	masterM3U8 string
	videoM3U8  string
	audioM3U8  string

	// The picture without the sound, and the sound as audio.ts, for a player
	// that plays the sound itself (StreamOptions.SplitAudio): nil where the
	// muxed stream is all the plan serves.
	videoOnlyInit []byte
	videoOnlyM3U8 string
	playheadMu    sync.Mutex
	playhead      time.Duration // where the picture is: audio.ts fetches no further than splitAhead past it
	splitOver     bool          // restoreNative took the stream's own sound: audio.ts ends

	onBytesMu sync.RWMutex
	onBytes   func(int)
}

func (p *dashPlan) setOnBytes(fn func(int)) {
	p.onBytesMu.Lock()
	p.onBytes = fn
	p.onBytesMu.Unlock()
}

func (p *dashPlan) noteBytes(n int) {
	if n <= 0 {
		return
	}
	p.onBytesMu.RLock()
	fn := p.onBytes
	p.onBytesMu.RUnlock()
	if fn != nil {
		fn(n)
	}
}

const (
	dashSplitVideo     = "video-only.m3u8"
	dashSplitVideoInit = "video-only-init.mp4"
	// Each track whole, as a file, which macOS plays at any rate (#284).
	dashVideoFile = "video.mp4"
	dashAudioFile = "audio.mp4"
)

func newDASHPlan(ctx context.Context, client *http.Client, src *DASHSource, headers map[string]string, onBytes func(int)) (*dashPlan, error) {
	if src == nil {
		return nil, errors.New("media: nil DASH source")
	}
	vState, err := newDASHTrackState(src.Video)
	if err != nil {
		return nil, fmt.Errorf("media: invalid DASH video track: %w", err)
	}
	var aState *dashTrackState
	if src.Audio != nil && len(src.Audio.URLs) > 0 {
		aState, err = newDASHTrackState(*src.Audio)
		if err != nil {
			if len(src.Audio.DecryptKey) > 0 {
				return nil, fmt.Errorf("media: invalid DASH audio track: %w", err)
			}
			// Fall back to video-only if audio track metadata is malformed.
			aState = nil
		}
	}

	var mode dashMuxMode
	if src.ForceMuxedFMP4 || runtime.GOOS == "windows" {
		mode = dashModeMuxedFMP4
	}
	p := &dashPlan{
		client:  client,
		headers: headers,
		mode:    mode,
		accel:   src.Accel,
		video:   vState,
		audio:   aState,
		onBytes: onBytes,
	}
	if p.accel != nil && p.accel.lookahead > 0 {
		vState.ahead = &aheadCache{entries: map[int]*aheadEntry{}}
	}

	// Fetch video and audio init+sidx headers concurrently.
	parseInit := mode != dashModeSplitFMP4
	var (
		wg   sync.WaitGroup
		vErr error
		aErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		vErr = p.initTrack(ctx, vState, parseInit)
	}()
	if aState != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			aErr = p.initTrack(ctx, aState, parseInit)
		}()
	}
	wg.Wait()
	if vErr != nil {
		return nil, fmt.Errorf("media: load DASH video index: %w", vErr)
	}
	// An unmarked (no colr) track plays as SDR, so it is logged as one.
	log.Printf("dash: video %s %dx%d transfer=%s", vState.track.Codecs, vState.track.Width, vState.track.Height, cmp.Or(vState.videoRange, "SDR"))
	if aErr != nil {
		// Degrade gracefully if optional audio fails to probe? No: missing audio
		// on a video is broken UX; surface error so caller can try fallback.
		return nil, fmt.Errorf("media: load DASH audio index: %w", aErr)
	}

	switch mode {
	case dashModeMuxedFMP4:
		if vState.meta == nil || (vState.meta.Codec != "avc" && vState.meta.Codec != "hevc") {
			return nil, fmt.Errorf("media: muxed fMP4 DASH bridge requires H.264/HEVC video (got %q): %w", vState.track.Codecs, errNotMuxable)
		}
		var (
			aInit []byte
			aMeta *InitTrackMeta
		)
		if aState != nil {
			if aState.meta == nil || aState.meta.Codec != "aac" {
				return nil, fmt.Errorf("media: muxed fMP4 DASH bridge requires AAC audio (got %q): %w", aState.track.Codecs, errNotMuxable)
			}
			aInit = aState.initBytes
			aMeta = aState.meta
		}
		initMP4, err := buildDASHMuxedInit(vState.initBytes, vState.meta, aInit, aMeta, vState.track.Width, vState.track.Height, 0)
		if err != nil {
			return nil, err
		}
		p.initMP4 = initMP4
		p.masterM3U8 = buildMuxedFMP4Playlist(vState, "init.mp4", "seg_")
		if aMeta != nil && tsAudioSupported(aMeta) == nil {
			if p.videoOnlyInit, err = buildDASHMuxedInit(vState.initBytes, vState.meta, nil, nil, vState.track.Width, vState.track.Height, 0); err != nil {
				return nil, err
			}
			p.videoOnlyM3U8 = buildMuxedFMP4Playlist(vState, dashSplitVideoInit, "vseg_")
		}
	default:
		p.masterM3U8 = buildFMP4MasterPlaylist(vState, aState)
		p.videoM3U8 = buildFMP4MediaPlaylist(vState, "video.m4s")
		if aState != nil {
			p.audioM3U8 = buildFMP4MediaPlaylist(aState, "audio.m4s")
		}
	}
	if src.Refresh != nil {
		// Not before: an opening that fails has other streams to try.
		p.addresses = newReaddresser(src.Refresh)
	}
	return p, nil
}

func newDASHTrackState(t DASHTrack) (*dashTrackState, error) {
	urls := make([]string, 0, len(t.URLs))
	seen := make(map[string]bool, len(t.URLs))
	for _, raw := range t.URLs {
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[raw] {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		seen[raw] = true
		urls = append(urls, raw)
	}
	if len(urls) == 0 {
		return nil, errors.New("empty track URLs")
	}
	if len(t.DecryptKey) > 0 && len(t.DecryptKey) != 16 {
		return nil, fmt.Errorf("decrypt key must be 16 bytes (got %d)", len(t.DecryptKey))
	}
	t.URLs = urls
	hosts := urlHosts(urls)
	if strings.TrimSpace(t.InitRange) == "" || strings.TrimSpace(t.IndexRange) == "" {
		return &dashTrackState{
			track:      t,
			hosts:      hosts,
			findRanges: true,
			segCache:   make(map[int][]fMP4Sample),
		}, nil
	}
	iStart, iEnd, ok1 := ParseByteRange(t.InitRange)
	xStart, xEnd, ok2 := ParseByteRange(t.IndexRange)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("missing init/index byte ranges (%q, %q)", t.InitRange, t.IndexRange)
	}
	if iEnd-iStart+1 > dashMaxInitIndexBytes || xEnd-xStart+1 > dashMaxInitIndexBytes {
		return nil, errors.New("init/index range too large")
	}
	return &dashTrackState{
		track:      t,
		hosts:      hosts,
		initStart:  iStart,
		initEnd:    iEnd,
		indexStart: xStart,
		indexEnd:   xEnd,
		segCache:   make(map[int][]fMP4Sample),
	}, nil
}

func (p *dashPlan) initTrack(ctx context.Context, ts *dashTrackState, parseInit bool) error {
	// Fetch init and index ranges in 1 RTT when contiguous/nearby (standard for Bilibili DASH).
	combStart := min(ts.initStart, ts.indexStart)
	combEnd := max(ts.initEnd, ts.indexEnd)

	var (
		initBytes  []byte
		indexBytes []byte
		err        error
	)
	if ts.findRanges {
		if err := p.findInitIndex(ctx, ts); err != nil {
			return err
		}
		initBytes = ts.cacheData[ts.initStart : ts.initEnd+1]
		indexBytes = ts.cacheData[ts.indexStart : ts.indexEnd+1]
	} else if combEnd-combStart+1 <= dashMaxInitIndexBytes && (combEnd-combStart) <= (ts.initEnd-ts.initStart)+(ts.indexEnd-ts.indexStart)+65536 {
		buf, ferr := p.fetchRangeFailover(ctx, ts, combStart, combEnd)
		if ferr != nil {
			return ferr
		}
		ts.cacheStart = combStart
		ts.cacheData = buf
		if int64(len(buf)) < combEnd-combStart+1 {
			return errors.New("short init+index range response")
		}
		initBytes = buf[ts.initStart-combStart : ts.initEnd-combStart+1]
		indexBytes = buf[ts.indexStart-combStart : ts.indexEnd-combStart+1]
	} else {
		initBytes, err = p.fetchRangeFailover(ctx, ts, ts.initStart, ts.initEnd)
		if err != nil {
			return err
		}
		ts.cacheStart = ts.initStart
		ts.cacheData = initBytes
		indexBytes, err = p.fetchRangeFailover(ctx, ts, ts.indexStart, ts.indexEnd)
		if err != nil {
			return err
		}
	}

	if len(ts.track.DecryptKey) > 0 {
		plan, err := newFragmentedCENCPlan(p.client, ts.track.URLs[0], p.headers, ts.track.DecryptKey, initBytes, uint64(ts.initStart))
		if err != nil {
			return err
		}
		ts.cenc = plan
		// initBytes is a slice of cacheData: one pass turns encv/enca back
		// into the clear sample entry and sinf/pssh into free, in place.
		plan.transformChunk(ts.cacheData, uint64(ts.cacheStart))
	}
	ts.hevcDiag = lowerInitHEVCLevel(initBytes)
	if ts.cenc != nil && ts.cenc.hevcDiag.Len() != 0 {
		// Decryption already patched hvcC before the clear init was scanned.
		ts.hevcDiag = ts.cenc.hevcDiag.String()
	}
	ts.initBytes = initBytes

	sidx, err := ParseSIDX(indexBytes, uint64(ts.indexStart))
	if err != nil {
		return err
	}
	ts.sidx = sidx
	ts.cumDur = make([]uint64, len(sidx.Refs)+1)
	var acc uint64
	for i, r := range sidx.Refs {
		acc += uint64(r.Duration)
		ts.cumDur[i+1] = acc
	}
	ts.videoRange = extractInitVideoRange(initBytes)
	if parseInit {
		meta, err := ParseInitTrack(initBytes)
		if err != nil {
			return err
		}
		ts.meta = meta
	} else {
		ts.audioChannels = extractInitAudioChannels(initBytes)
		ts.hlsCodec = hlsCodec(ts.track.Codecs, initBytes)
	}
	return nil
}

// findInitIndex walks the top-level boxes at the head of a track whose
// manifest gave no byte ranges (红果 DASH), sets the init (ftyp..moov) and
// sidx ranges from them, and caches the head bytes covering both.
func (p *dashPlan) findInitIndex(ctx context.Context, ts *dashTrackState) error {
	buf, err := p.fetchPrefixFailover(ctx, ts, 0, dashHeadProbeBytes-1)
	if err != nil {
		return err
	}
	eof := len(buf) < dashHeadProbeBytes
	grow := func(need int) error {
		if need > dashMaxInitIndexBytes {
			return fmt.Errorf("moov/sidx not within the first %d bytes", dashMaxInitIndexBytes)
		}
		for len(buf) < need {
			if eof {
				return io.ErrUnexpectedEOF
			}
			end := min(max(need, len(buf)+dashHeadProbeBytes), dashMaxInitIndexBytes)
			more, err := p.fetchPrefixFailover(ctx, ts, int64(len(buf)), int64(end-1))
			if err != nil {
				return err
			}
			eof = len(buf)+len(more) < end
			buf = append(buf, more...)
		}
		return nil
	}

	var moov, sidx *mp4Box
	pos := 0
	for moov == nil || sidx == nil {
		if err := grow(pos + 8); err != nil {
			return fmt.Errorf("media: DASH head has no moov+sidx: %w", err)
		}
		_ = grow(pos + 32) // room for a largesize or uuid header; a file may end sooner
		box, err := parseBoxHeader(buf[pos:], uint64(pos), math.MaxInt64)
		if err != nil {
			return fmt.Errorf("media: DASH head box at %d: %w", pos, err)
		}
		switch box.typ {
		case fourCC("moov"):
			moov = &box
		case fourCC("sidx"):
			sidx = &box
		case fourCC("moof"), fourCC("mdat"):
			return errors.New("media: DASH track has media data before moov+sidx")
		}
		if box.end() > dashMaxInitIndexBytes {
			return fmt.Errorf("media: DASH head box %q ends past %d bytes", string(box.typ[:]), dashMaxInitIndexBytes)
		}
		pos = int(box.end())
	}
	if err := grow(pos); err != nil {
		return fmt.Errorf("media: read DASH moov+sidx: %w", err)
	}
	ts.initStart, ts.initEnd = 0, int64(moov.end())-1
	ts.indexStart, ts.indexEnd = int64(sidx.offset), int64(sidx.end())-1
	// Cache exactly the header boxes: bytes past them belong to the first
	// fragment, which for a CENC track is decrypted only once its moof is known.
	ts.cacheStart = 0
	ts.cacheData = buf[:pos]
	return nil
}

func (ts *dashTrackState) setTotalSize(n int64) {
	if n <= 0 {
		return
	}
	ts.mu.Lock()
	if n > ts.totalSize {
		ts.totalSize = n
	}
	ts.mu.Unlock()
}

func (ts *dashTrackState) getTotalSize() int64 {
	ts.mu.Lock()
	n := ts.totalSize
	ts.mu.Unlock()
	return n
}

// orderedURLs returns the track's addresses, the one that worked last first.
func (ts *dashTrackState) orderedURLs() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]string, 0, len(ts.track.URLs))
	if i := ts.activeURLIdx; i >= 0 && i < len(ts.track.URLs) {
		out = append(out, ts.track.URLs[i])
	}
	for i, u := range ts.track.URLs {
		if i != ts.activeURLIdx {
			out = append(out, u)
		}
	}
	return out
}

func (ts *dashTrackState) setActiveURL(u string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if i := slices.Index(ts.track.URLs, u); i >= 0 {
		ts.activeURLIdx = i
	}
}

// fetchRangeFailover returns exactly bytes [start, end] of the track.
func (p *dashPlan) fetchRangeFailover(ctx context.Context, ts *dashTrackState, start, end int64) ([]byte, error) {
	return p.fetchUpstreamRange(ctx, ts, start, end, false)
}

// fetchPrefixFailover returns bytes [start, end] of the track, or fewer when
// the file ends first.
func (p *dashPlan) fetchPrefixFailover(ctx context.Context, ts *dashTrackState, start, end int64) ([]byte, error) {
	return p.fetchUpstreamRange(ctx, ts, start, end, true)
}

func (p *dashPlan) fetchUpstreamRange(ctx context.Context, ts *dashTrackState, start, end int64, allowEOF bool) ([]byte, error) {
	if want := end - start + 1; want <= 0 || want > dashMaxSubsegBytes {
		return nil, fmt.Errorf("media: invalid DASH range %d-%d", start, end)
	}
	return p.fetchReaddressed(ctx, func(ctx context.Context) ([]byte, error) {
		return p.fetchFromURLs(ctx, ts, start, end, allowEOF)
	})
}

func (p *dashPlan) fetchFromURLs(ctx context.Context, ts *dashTrackState, start, end int64, allowEOF bool) ([]byte, error) {
	want := end - start + 1
	rangeHdr := fmt.Sprintf("bytes=%d-%d", start, end)
	if p.accel != nil && !allowEOF {
		buf, err := p.fetchAccel(ctx, ts, start, end)
		if err == nil || ctx.Err() != nil {
			return buf, err
		}
		log.Printf("dash: accelerated fetch of %s: %v; one connection instead", rangeHdr, err)
	}
	var lastErr error
	for _, u := range ts.orderedURLs() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		for k, v := range p.headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Range", rangeHdr)
		resp, err := fetch(p.client, req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusPartialContent {
			total, hasTotal := parseContentRangeTotal(resp.Header.Get("Content-Range"))
			if hasTotal {
				ts.setTotalSize(total)
			}
			body, rerr := io.ReadAll(io.LimitReader(&progressReader{r: resp.Body, onBytes: p.noteBytes}, want+1))
			resp.Body.Close()
			atEOF := allowEOF && hasTotal && len(body) > 0 && start+int64(len(body)) == total
			if rerr == nil && (int64(len(body)) == want || atEOF) {
				ts.setActiveURL(u)
				return body, nil
			}
			if rerr != nil {
				lastErr = rerr
			} else {
				lastErr = fmt.Errorf("media: short DASH range (%d/%d bytes)", len(body), want)
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if resp.ContentLength > 0 {
				ts.setTotalSize(resp.ContentLength)
			}
			counted := &progressReader{r: resp.Body, onBytes: p.noteBytes}
			// Rare origin ignoring Range: skip to start and read want bytes.
			if start > 0 {
				if _, derr := io.CopyN(io.Discard, counted, start); derr != nil {
					resp.Body.Close()
					lastErr = derr
					continue
				}
			}
			body, rerr := io.ReadAll(io.LimitReader(counted, want))
			resp.Body.Close()
			if rerr == nil && (int64(len(body)) == want || (allowEOF && len(body) > 0)) {
				ts.setActiveURL(u)
				return body, nil
			}
			if rerr == nil {
				rerr = fmt.Errorf("media: short DASH body (%d/%d bytes)", len(body), want)
			}
			lastErr = rerr
			continue
		}
		resp.Body.Close()
		lastErr = fmt.Errorf("media: DASH upstream HTTP %d", resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("media: all DASH URLs failed")
	}
	return nil, lastErr
}

func (p *dashPlan) serve(ctx context.Context, w http.ResponseWriter, r *http.Request, leaf string) {
	if leaf == "stream.m3u8" {
		serveM3U8(w, r, p.masterM3U8)
		return
	}
	if p.mode == dashModeMuxedFMP4 && p.audio != nil && r.Header.Get(subtitleAudioHeader) != "" {
		switch leaf {
		case "audio.m3u8":
			serveM3U8(w, r, buildFMP4MediaPlaylist(p.audio, "audio.m4s"))
			return
		case "audio.m4s":
			p.serveM4S(ctx, w, r, p.audio, "audio/mp4")
			return
		}
	}
	switch p.mode {
	case dashModeSplitFMP4:
		switch {
		case leaf == "video.m3u8":
			serveM3U8(w, r, p.videoM3U8)
		case leaf == "audio.m3u8" && p.audio != nil:
			serveM3U8(w, r, p.audioM3U8)
		case leaf == "video.m4s":
			p.serveM4S(ctx, w, r, p.video, "video/iso.segment")
		case leaf == "audio.m4s" && p.audio != nil:
			p.serveM4S(ctx, w, r, p.audio, "audio/mp4")
		case leaf == dashVideoFile:
			p.serveTrackFile(ctx, w, r, p.video, "video/mp4")
		case leaf == dashAudioFile && p.audio != nil:
			p.serveTrackFile(ctx, w, r, p.audio, "audio/mp4")
		default:
			http.NotFound(w, r)
		}
	case dashModeMuxedFMP4:
		split := p.videoOnlyInit != nil
		switch {
		case leaf == "init.mp4":
			serveBytesWithRange(w, r, "video/mp4", p.initMP4)
		case strings.HasPrefix(leaf, "seg_") && strings.HasSuffix(leaf, ".m4s"):
			idx, ok := p.parseSegIndex(strings.TrimPrefix(leaf, "seg_"), ".m4s")
			if !ok {
				http.NotFound(w, r)
				return
			}
			p.serveMuxedFMP4Segment(ctx, w, r, idx, true)
		case split && leaf == dashSplitVideo:
			serveM3U8(w, r, p.videoOnlyM3U8)
		case split && leaf == dashSplitVideoInit:
			serveBytesWithRange(w, r, "video/mp4", p.videoOnlyInit)
		case split && strings.HasPrefix(leaf, "vseg_") && strings.HasSuffix(leaf, ".m4s"):
			idx, ok := p.parseSegIndex(strings.TrimPrefix(leaf, "vseg_"), ".m4s")
			if !ok {
				http.NotFound(w, r)
				return
			}
			p.serveMuxedFMP4Segment(ctx, w, r, idx, false)
		case split && leaf == "audio.ts":
			p.serveSplitAudio(ctx, w, r)
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

// serveTrackFile serves ts whole, as a file (dashVideoFile, dashAudioFile).
// AVFoundation plays HEVC from a file only as hvc1, where HLS took hev1 too.
func (p *dashPlan) serveTrackFile(ctx context.Context, w http.ResponseWriter, r *http.Request, ts *dashTrackState, contentType string) {
	if rewriteHEV1 {
		hw := &hev1ResponseWriter{ResponseWriter: w, pw: hev1PatchWriter{dst: w}}
		defer hw.pw.Flush()
		w = hw
	}
	p.serveM4S(ctx, w, r, ts, contentType)
}

// hev1ResponseWriter writes a response through hev1PatchWriter.
type hev1ResponseWriter struct {
	http.ResponseWriter
	pw hev1PatchWriter
}

func (w *hev1ResponseWriter) Write(b []byte) (int, error) { return w.pw.Write(b) }

func (p *dashPlan) parseSegIndex(name, suffix string) (int, bool) {
	idx, err := strconv.Atoi(strings.TrimSuffix(name, suffix))
	if err != nil || idx < 0 || idx >= len(p.video.sidx.Refs) {
		return 0, false
	}
	return idx, true
}

func serveM3U8(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func (p *dashPlan) serveM4S(ctx context.Context, w http.ResponseWriter, r *http.Request, ts *dashTrackState, defaultCT string) {
	// Serve directly from cached init+index bytes when the request is a single
	// Range completely inside the cached prefix (0 ms TTFB for #EXT-X-MAP).
	if len(ts.cacheData) > 0 && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if reqRange := r.Header.Get("Range"); strings.HasPrefix(reqRange, "bytes=") {
			if rs, re, ok := ParseByteRange(strings.TrimPrefix(reqRange, "bytes=")); ok {
				cEnd := ts.cacheStart + int64(len(ts.cacheData)) - 1
				if rs >= ts.cacheStart && re <= cEnd {
					slice := ts.cacheData[rs-ts.cacheStart : re-ts.cacheStart+1]
					total := ts.getTotalSize()
					if total <= 0 {
						total = estimatedTrackSize(ts)
					}
					w.Header().Set("Content-Type", defaultCT)
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rs, re, total))
					w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusPartialContent)
					if r.Method != http.MethodHead {
						_, _ = w.Write(slice)
					}
					return
				}
			}
		}
	}

	if ts.cenc != nil {
		p.serveDecryptedM4S(ctx, w, r, ts, defaultCT)
		return
	}
	if p.accel != nil && r.Method == http.MethodGet && p.serveAccel(ctx, w, r, ts, defaultCT) {
		return
	}

	method := r.Method
	if method != http.MethodHead {
		method = http.MethodGet
	}

	gen := 0
	if p.addresses != nil {
		gen, _ = p.addresses.now()
	}
	var lastErr error
	for _, u := range ts.orderedURLs() {
		if ctx.Err() != nil {
			return
		}
		upReq, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		for k, v := range p.headers {
			upReq.Header.Set(k, v)
		}
		// Forward only Range (never If-Range/If-None-Match) so multi-CDN mirror
		// failover never receives mismatched validator responses (200/412).
		if v := r.Header.Get("Range"); v != "" {
			upReq.Header.Set("Range", v)
		}
		resp, err := fetch(p.client, upReq)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound ||
			resp.StatusCode == http.StatusGone || resp.StatusCode >= 500 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		ts.setActiveURL(u)
		defer resp.Body.Close()
		ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
		if ct == "" || strings.EqualFold(ct, "application/octet-stream") {
			ct = defaultCT
		}
		w.Header().Set("Content-Type", ct)
		for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		if method == http.MethodGet {
			_, _ = io.Copy(w, resp.Body)
		}
		return
	}
	if ctx.Err() == nil && p.readdress(ctx, gen, false) {
		p.serveM4S(ctx, w, r, ts, defaultCT) // nothing is written yet
		return
	}
	if lastErr != nil {
		http.Error(w, lastErr.Error(), http.StatusBadGateway)
	} else {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
	}
}

// serveDecryptedM4S answers a byte-range request on a CENC track with clear
// fMP4 bytes, one sidx subsegment at a time so memory stays bounded.
func (p *dashPlan) serveDecryptedM4S(ctx context.Context, w http.ResponseWriter, r *http.Request, ts *dashTrackState, contentType string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	total := ts.getTotalSize()
	if total <= 0 {
		total = estimatedTrackSize(ts)
	}
	start, end, partial, ok := parseSingleByteRange(r.Header.Get("Range"), total)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	var chunk []byte
	if r.Method == http.MethodGet {
		var err error
		if chunk, err = p.decryptedChunk(ctx, ts, start, end); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	writeRangeHeaders(w, contentType, start, end, total, partial)
	if r.Method == http.MethodHead {
		return
	}
	for cur := start; ; {
		if _, err := w.Write(chunk); err != nil {
			return
		}
		cur += int64(len(chunk))
		if cur > end {
			return
		}
		var err error
		if chunk, err = p.decryptedChunk(ctx, ts, cur, end); err != nil {
			return // headers are out; the short body tells the player
		}
	}
}

// decryptedChunk returns clear bytes of ts starting at cur and ending at end
// or at the end of the cached head, sidx subsegment or gap holding cur.
func (p *dashPlan) decryptedChunk(ctx context.Context, ts *dashTrackState, cur, end int64) ([]byte, error) {
	if cEnd := ts.cacheStart + int64(len(ts.cacheData)) - 1; cur >= ts.cacheStart && cur <= cEnd {
		return ts.cacheData[cur-ts.cacheStart : min(end, cEnd)-ts.cacheStart+1], nil
	}
	refs := ts.sidx.Refs
	i := sort.Search(len(refs), func(i int) bool { return int64(refs[i].Offset+refs[i].Size) > cur })
	if i < len(refs) && int64(refs[i].Offset) <= cur {
		// Always fetch from the subsegment start: its moof must be parsed
		// before any of its mdat bytes can be decrypted. Players request
		// whole subsegments, so this costs nothing in practice.
		ref := refs[i]
		buf, err := p.fetchSubsegment(ctx, ts, int64(ref.Offset), min(end, int64(ref.Offset+ref.Size)-1))
		if err != nil {
			return nil, err
		}
		return buf[cur-int64(ref.Offset):], nil
	}
	gapEnd := min(end, cur+dashMaxSubsegBytes-1)
	if i < len(refs) {
		gapEnd = min(gapEnd, int64(refs[i].Offset)-1)
	}
	buf, err := p.fetchRangeFailover(ctx, ts, cur, gapEnd)
	if err != nil {
		return nil, err
	}
	ts.cenc.transformChunk(buf, uint64(cur))
	return buf, nil
}

// fetchSubsegment returns bytes [start, end] of ts, where start is a sidx
// subsegment start, decrypted when the track is CENC protected.
func (p *dashPlan) fetchSubsegment(ctx context.Context, ts *dashTrackState, start, end int64) ([]byte, error) {
	ended := p.pace(ctx, ts, start)
	buf, err := p.fetchRangeFailover(ctx, ts, start, end)
	ended(err == nil)
	if err != nil || ts.cenc == nil {
		return buf, err
	}
	if err := ts.cenc.parseFragments(ctx, buf, uint64(start)); err != nil {
		return nil, err
	}
	ts.cenc.transformChunk(buf, uint64(start))
	cursor := ts.cenc.hevcCursor(uint64(start), uint64(start)+uint64(len(buf)))
	cursor.lower(buf, uint64(start))
	return buf, nil
}

func estimatedTrackSize(ts *dashTrackState) int64 {
	total := ts.cacheStart + int64(len(ts.cacheData))
	if ts.sidx != nil && len(ts.sidx.Refs) > 0 {
		last := ts.sidx.Refs[len(ts.sidx.Refs)-1]
		if end := int64(last.Offset + last.Size); end > total {
			total = end
		}
	}
	return total
}

func (p *dashPlan) loadSegmentSamples(ctx context.Context, segIdx int, withAudio bool) (vSamples, aSamples []fMP4Sample, err error) {
	vRef := p.video.sidx.Refs[segIdx]
	vStartSec := float64(p.video.cumDur[segIdx]) / float64(p.video.sidx.Timescale)
	vEndSec := float64(p.video.cumDur[segIdx+1]) / float64(p.video.sidx.Timescale)
	isLast := segIdx == len(p.video.sidx.Refs)-1

	var (
		wg   sync.WaitGroup
		vErr error
		aErr error
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		raw, rerr := p.fetchSubsegment(ctx, p.video, int64(vRef.Offset), int64(vRef.Offset+vRef.Size-1))
		if rerr != nil {
			vErr = rerr
			return
		}
		vSamples, vErr = ParseMoofSegment(raw, p.video.meta)
	}()

	if withAudio && p.audio != nil && p.audio.sidx != nil && p.audio.meta != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			aSamples, aErr = p.loadAudioSamplesForWindow(ctx, vStartSec, vEndSec, segIdx == 0, isLast)
		}()
	}

	wg.Wait()
	if vErr != nil {
		return nil, nil, vErr
	}
	if aErr != nil {
		return nil, nil, aErr
	}
	return vSamples, aSamples, nil
}

func (p *dashPlan) muxedInit(dur time.Duration) ([]byte, error) {
	var (
		aInit []byte
		aMeta *InitTrackMeta
	)
	if p.audio != nil {
		aInit = p.audio.initBytes
		aMeta = p.audio.meta
	}
	return buildDASHMuxedInit(p.video.initBytes, p.video.meta, aInit, aMeta, p.video.track.Width, p.video.track.Height, dur)
}

func (p *dashPlan) muxedSegment(ctx context.Context, segIdx int) ([]byte, error) {
	vSamples, aSamples, err := p.loadSegmentSamples(ctx, segIdx, true)
	if err != nil {
		return nil, err
	}
	var aMeta *InitTrackMeta
	if p.audio != nil {
		aMeta = p.audio.meta
	}
	return muxDASHSegmentToFMP4(uint32(segIdx+1), p.video.meta, vSamples, aMeta, aSamples)
}

func (p *dashPlan) serveMuxedFMP4Segment(ctx context.Context, w http.ResponseWriter, r *http.Request, segIdx int, withAudio bool) {
	vSamples, aSamples, err := p.loadSegmentSamples(ctx, segIdx, withAudio)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	var aMeta *InitTrackMeta
	if withAudio && p.audio != nil {
		aMeta = p.audio.meta
	}
	fragBytes, err := muxDASHSegmentToFMP4(uint32(segIdx+1), p.video.meta, vSamples, aMeta, aSamples)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	serveBytesWithRange(w, r, "video/iso.segment", fragBytes)
}

// loadAudioSamplesForWindow fetches the overlapping audio sidx subsegments
// (using a small bounded in-memory cache so neighboring video segments share
// audio chunks without redundant CDN requests) and filters frames strictly to
// the half-open interval [winStart, winEnd) for glitch-free concatenation.
func (p *dashPlan) loadAudioSamplesForWindow(ctx context.Context, winStart, winEnd float64, isFirst, isLast bool) ([]fMP4Sample, error) {
	a := p.audio
	// Expand search window slightly when choosing which sidx refs to load so
	// elst/priming offsets never clip boundary frames.
	searchStart := max(0.0, winStart-0.5)
	searchEnd := winEnd + 0.5
	if isLast {
		searchEnd = math.MaxFloat64
	}

	var refIdxs []int
	aScale := float64(a.sidx.Timescale)
	for i := range a.sidx.Refs {
		rStart := float64(a.cumDur[i]) / aScale
		rEnd := float64(a.cumDur[i+1]) / aScale
		if rEnd >= searchStart && rStart <= searchEnd {
			refIdxs = append(refIdxs, i)
		}
	}
	if len(refIdxs) == 0 {
		return nil, nil
	}

	var filtered []fMP4Sample
	for _, ri := range refIdxs {
		samples, err := p.getAudioSubsegment(ctx, ri)
		if err != nil {
			return nil, err
		}
		for _, s := range samples {
			t := trackTimeSeconds(s.PTS, a.meta)
			if !isFirst && t < winStart {
				continue
			}
			if !isLast && t >= winEnd {
				continue
			}
			filtered = append(filtered, s)
		}
	}
	return filtered, nil
}

func (p *dashPlan) getAudioSubsegment(ctx context.Context, refIdx int) ([]fMP4Sample, error) {
	a := p.audio
	a.segMu.Lock()
	if cached, ok := a.segCache[refIdx]; ok {
		a.segMu.Unlock()
		return cached, nil
	}
	a.segMu.Unlock()

	ref := a.sidx.Refs[refIdx]
	raw, err := p.fetchSubsegment(ctx, a, int64(ref.Offset), int64(ref.Offset+ref.Size-1))
	if err != nil {
		return nil, err
	}
	samples, err := ParseMoofSegment(raw, a.meta)
	if err != nil {
		return nil, err
	}

	a.segMu.Lock()
	if _, exists := a.segCache[refIdx]; !exists {
		if len(a.segOrder) >= dashAudioCacheLimit {
			evict := a.segOrder[0]
			a.segOrder = a.segOrder[1:]
			delete(a.segCache, evict)
		}
		a.segOrder = append(a.segOrder, refIdx)
		a.segCache[refIdx] = samples
	}
	a.segMu.Unlock()
	return samples, nil
}

// The split sound (split_windows.go) plays audio.ts from the audio
// subsegment a position is in, on the timeline the muxed stream gives both
// tracks: the track's own, less its edit (trackTimeSeconds).

func (p *dashPlan) current() splitState { return splitOn }

// audioTime is where the audio subsegment that begins ticks (in sidx
// timescale) after the track's first one begins.
func (p *dashPlan) audioTime(ticks uint64) time.Duration {
	a := p.audio
	at := float64(a.sidx.EarliestPresentationTime+ticks) / float64(a.sidx.Timescale)
	at -= float64(a.meta.MediaTimeOffset-a.meta.EditDelayTicks) / float64(a.meta.Timescale)
	return time.Duration(at * float64(time.Second))
}

// locate returns the audio subsegment t is in and where it begins.
func (p *dashPlan) locate(t time.Duration) (int, time.Duration) {
	cum := p.audio.cumDur
	n := len(cum) - 1
	i := min(sort.Search(n, func(i int) bool { return p.audioTime(cum[i+1]) > t }), n-1)
	return i, p.audioTime(cum[i])
}

func (p *dashPlan) length() time.Duration {
	return p.audioTime(p.audio.cumDur[len(p.audio.cumDur)-1])
}

// leadOf is 0: audio.ts?from=i begins with the first frame of subsegment i,
// where locate says it does.
func (p *dashPlan) leadOf(int) time.Duration { return 0 }

func (p *dashPlan) setPlayhead(t time.Duration) {
	p.playheadMu.Lock()
	p.playhead = t
	p.playheadMu.Unlock()
}

// restore ends audio.ts: the stream's own sound plays from the muxed
// stream, which the plan serves apart.
func (p *dashPlan) restore() {
	p.playheadMu.Lock()
	p.splitOver = true
	p.playheadMu.Unlock()
}

// serveSplitAudio serves audio.ts?from=i: the audio subsegments from i on,
// decrypted, as MPEG-TS without picture, one stream of unknown length, no
// further ahead of the picture than splitAhead.
func (p *dashPlan) serveSplitAudio(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	a := p.audio
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	if from < 0 || from >= len(a.sidx.Refs) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	flusher, _ := w.(http.Flusher)
	// All subsegments share one TS connection and its per-PID counters.
	var mux tsMuxer
	for i := from; i < len(a.sidx.Refs); i++ {
		if i > from && p.waitForAudio(ctx, i) != nil {
			return
		}
		samples, err := p.getAudioSubsegment(ctx, i)
		var ts []byte
		if err == nil {
			ts, err = mux.muxSegment(nil, nil, a.meta, samples)
		}
		if err != nil {
			VideoDiagf("DASH split audio %d: %v", i, err)
			if i == from {
				http.Error(w, err.Error(), http.StatusBadGateway)
			}
			return
		}
		if i == from {
			w.WriteHeader(http.StatusOK)
		}
		if _, err := w.Write(ts); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// waitForAudio waits until audio subsegment i is due: within splitAhead of
// the playhead.
func (p *dashPlan) waitForAudio(ctx context.Context, i int) error {
	start := p.audioTime(p.audio.cumDur[i])
	for {
		p.playheadMu.Lock()
		due, over := start <= p.playhead+splitAhead, p.splitOver
		p.playheadMu.Unlock()
		if over {
			return errSplitOver
		}
		if due {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func buildFMP4MasterPlaylist(v, a *dashTrackState) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	b.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")

	bw := v.track.Bandwidth
	if bw <= 0 {
		bw = 2_000_000
	}
	var codecs []string
	if v.hlsCodec != "" {
		codecs = append(codecs, v.hlsCodec)
	}
	if a != nil {
		if a.track.Bandwidth > 0 {
			bw += a.track.Bandwidth
		}
		if a.hlsCodec != "" {
			codecs = append(codecs, a.hlsCodec)
		}
		ch := a.audioChannels
		if ch <= 0 {
			ch = 2
		}
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio\",NAME=\"Audio\",DEFAULT=YES,AUTOSELECT=YES,CHANNELS=\"%d\",URI=\"audio.m3u8\"\n", ch)
	}

	fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,AVERAGE-BANDWIDTH=%d", bw, bw)
	if v.track.Width > 0 && v.track.Height > 0 {
		fmt.Fprintf(&b, ",RESOLUTION=%dx%d", v.track.Width, v.track.Height)
	}
	if fps := formatHLSFrameRate(v.track.FrameRate); fps != "" {
		fmt.Fprintf(&b, ",FRAME-RATE=%s", fps)
	}
	if len(codecs) > 0 {
		fmt.Fprintf(&b, `,CODECS="%s"`, strings.Join(codecs, ","))
	}
	vr := v.videoRange
	if vr == "" {
		low := strings.ToLower(strings.TrimSpace(v.track.Codecs))
		if strings.HasPrefix(low, "dvh1") || strings.HasPrefix(low, "dvhe") {
			vr = "PQ"
		}
	}
	if vr != "" {
		fmt.Fprintf(&b, ",VIDEO-RANGE=%s", vr)
	}
	if a != nil {
		b.WriteString(`,AUDIO="audio"`)
	}
	b.WriteString("\nvideo.m3u8\n")
	return b.String()
}

// hlsCodec picks the CODECS entry for one track. A declared RFC 6381 string
// ("avc1.64001f", "mp4a.40.2") is kept; a bare name such as 红果's
// "bytevc1", or none, is replaced by the one the init segment describes.
func hlsCodec(declared string, init []byte) string {
	declared = strings.TrimSpace(declared)
	if strings.Contains(declared, ".") {
		return declared
	}
	if c := initCodecString(init); c != "" {
		return c
	}
	return declared
}

// initCodecString derives the RFC 6381 codec string of an init segment's
// first AVC, HEVC, Dolby Vision, AV1, AAC, (E-)AC-3 or FLAC sample entry, or "".
func initCodecString(init []byte) string {
	entries, payload := findInitStsdEntries(init)
	for _, e := range entries {
		ep := e.payload(payload, 0)
		typ := string(e.typ[:])
		switch typ {
		case "avc1", "avc3":
			if c := sampleEntryChild(ep, 78, "avcC"); len(c) >= 4 {
				return fmt.Sprintf("%s.%02x%02x%02x", typ, c[1], c[2], c[3])
			}
		case "hvc1", "hev1":
			if c := sampleEntryChild(ep, 78, "hvcC"); len(c) >= 13 {
				return typ + "." + hevcCodecSuffix(c)
			}
		case "dvh1", "dvhe":
			// Dolby Vision profile and level, ETSI TS 103 572 §5.2: dvcC up
			// to profile 7, dvvC above it, laid out alike.
			c := sampleEntryChild(ep, 78, "dvcC")
			if len(c) < 4 {
				c = sampleEntryChild(ep, 78, "dvvC")
			}
			if len(c) >= 4 {
				return fmt.Sprintf("%s.%02d.%02d", typ, c[2]>>1, (c[2]&1)<<5|c[3]>>3)
			}
		case "av01":
			// AV1 ISOBMFF binding §5: av01.P.LLT.DD.
			if c := sampleEntryChild(ep, 78, "av1C"); len(c) >= 3 {
				tier, depth := "M", 8
				if c[2]&0x80 != 0 {
					tier = "H"
				}
				if c[2]&0x40 != 0 {
					depth = 10
					if c[1]>>5 == 2 && c[2]&0x20 != 0 {
						depth = 12
					}
				}
				return fmt.Sprintf("av01.%d.%02d%s.%02d", c[1]>>5, c[1]&0x1f, tier, depth)
			}
		case "ec-3", "ac-3", "fLaC":
			return typ // their RFC 6381 names carry no parameters
		case "mp4a":
			if meta, err := ParseInitTrack(init); err == nil && meta.Codec == "aac" && meta.AudioObjectType > 0 {
				return fmt.Sprintf("mp4a.40.%d", meta.AudioObjectType)
			}
		}
	}
	return ""
}

func sampleEntryChild(entry []byte, headerLen int, typ string) []byte {
	if len(entry) < headerLen {
		return nil
	}
	kids, err := parseBoxes(entry[headerLen:], 0)
	if err != nil {
		return nil
	}
	for _, k := range kids {
		if k.typ == fourCC(typ) {
			return k.payload(entry[headerLen:], 0)
		}
	}
	return nil
}

// hevcCodecSuffix formats an hvcC record per ISO/IEC 14496-15 Annex E, e.g.
// "1.6.L120.90": profile, reversed compatibility flags, tier+level, then the
// constraint bytes without trailing zeros.
func hevcCodecSuffix(c []byte) string {
	var b strings.Builder
	if space := c[1] >> 6; space > 0 {
		b.WriteByte('A' + space - 1)
	}
	tier := "L"
	if c[1]&0x20 != 0 {
		tier = "H"
	}
	fmt.Fprintf(&b, "%d.%X.%s%d", c[1]&0x1f, bits.Reverse32(binary.BigEndian.Uint32(c[2:6])), tier, c[12])
	cons := c[6:12]
	n := len(cons)
	for n > 0 && cons[n-1] == 0 {
		n--
	}
	for _, x := range cons[:n] {
		fmt.Fprintf(&b, ".%X", x)
	}
	return b.String()
}

func buildFMP4MediaPlaylist(ts *dashTrackState, mediaURI string) string {
	targetDur := maxSegmentDurationCeil(ts.sidx)
	initLen := ts.initEnd - ts.initStart + 1

	var b strings.Builder
	b.Grow(256 + len(ts.sidx.Refs)*64)
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", targetDur)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")
	b.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	fmt.Fprintf(&b, "#EXT-X-MAP:URI=%q,BYTERANGE=\"%d@%d\"\n", mediaURI, initLen, ts.initStart)

	scale := float64(ts.sidx.Timescale)
	for _, ref := range ts.sidx.Refs {
		dur := float64(ref.Duration) / scale
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n", dur)
		fmt.Fprintf(&b, "#EXT-X-BYTERANGE:%d@%d\n", ref.Size, ref.Offset)
		b.WriteString(mediaURI)
		b.WriteByte('\n')
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

func maxSegmentDurationCeil(s *SIDX) int {
	maxSec := 1.0
	if s != nil && s.Timescale > 0 {
		scale := float64(s.Timescale)
		for _, r := range s.Refs {
			if d := float64(r.Duration) / scale; d > maxSec {
				maxSec = d
			}
		}
	}
	return max(1, int(math.Ceil(maxSec)))
}

func formatHLSFrameRate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		num, err1 := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
		den, err2 := strconv.ParseFloat(strings.TrimSpace(denStr), 64)
		if err1 == nil && err2 == nil && den > 0 && num > 0 {
			return fmt.Sprintf("%.3f", num/den)
		}
		return ""
	}
	if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
		return fmt.Sprintf("%.3f", v)
	}
	return ""
}

type mpdDoc struct {
	Duration string      `xml:"mediaPresentationDuration,attr"`
	BaseURLs []string    `xml:"BaseURL"`
	Periods  []mpdPeriod `xml:"Period"`
}

type mpdPeriod struct {
	Duration       string             `xml:"duration,attr"`
	BaseURLs       []string           `xml:"BaseURL"`
	AdaptationSets []mpdAdaptationSet `xml:"AdaptationSet"`
}

type mpdAdaptationSet struct {
	ContentType       string                `xml:"contentType,attr"`
	MimeType          string                `xml:"mimeType,attr"`
	Codecs            string                `xml:"codecs,attr"`
	Width             int                   `xml:"width,attr"`
	Height            int                   `xml:"height,attr"`
	FrameRate         string                `xml:"frameRate,attr"`
	BaseURLs          []string              `xml:"BaseURL"`
	SegmentBase       *mpdSegmentBase       `xml:"SegmentBase"`
	ContentComponents []mpdContentComponent `xml:"ContentComponent"`
	Representations   []mpdRepresentation   `xml:"Representation"`
}

type mpdContentComponent struct {
	ContentType string `xml:"contentType,attr"`
}

type mpdRepresentation struct {
	ID          string          `xml:"id,attr"`
	Bandwidth   int             `xml:"bandwidth,attr"`
	Codecs      string          `xml:"codecs,attr"`
	MimeType    string          `xml:"mimeType,attr"`
	Width       int             `xml:"width,attr"`
	Height      int             `xml:"height,attr"`
	FrameRate   string          `xml:"frameRate,attr"`
	BaseURLs    []string        `xml:"BaseURL"`
	SegmentBase *mpdSegmentBase `xml:"SegmentBase"`
}

type mpdSegmentBase struct {
	IndexRange     string `xml:"indexRange,attr"`
	Initialization *struct {
		Range string `xml:"range,attr"`
	} `xml:"Initialization"`
}

// parseMPD extracts the best native-compatible video track and AAC audio track
// from an ISO-BMFF on-demand DASH MPD (SegmentBase + Initialization ranges) so
// it can be bridged through newDASHPlan on both macOS and Windows.
func parseMPD(data []byte, manifestURL *url.URL) (*DASHSource, error) {
	var doc mpdDoc
	if err := xml.Unmarshal(bytes.TrimPrefix(bytes.TrimSpace(data), []byte("\ufeff")), &doc); err != nil {
		return nil, fmt.Errorf("media: invalid DASH MPD: %w", err)
	}
	dur := parseISODuration(doc.Duration)
	mpdBases := resolveMPDBases([]*url.URL{manifestURL}, doc.BaseURLs)

	var videos []DASHTrack
	var audios []DASHTrack

	for _, period := range doc.Periods {
		if dur <= 0 {
			dur = parseISODuration(period.Duration)
		}
		periodBases := resolveMPDBases(mpdBases, period.BaseURLs)
		for _, as := range period.AdaptationSets {
			asBases := resolveMPDBases(periodBases, as.BaseURLs)
			asKind := mpdMediaKind(as.ContentType, as.MimeType, as.Codecs, as.ContentComponents)
			for _, rep := range as.Representations {
				seg := rep.SegmentBase
				if seg == nil {
					seg = as.SegmentBase
				}
				if seg == nil || seg.Initialization == nil {
					continue
				}
				initRange := strings.TrimSpace(seg.Initialization.Range)
				indexRange := strings.TrimSpace(seg.IndexRange)
				if _, _, ok := ParseByteRange(initRange); !ok {
					continue
				}
				if _, _, ok := ParseByteRange(indexRange); !ok {
					continue
				}
				repBases := resolveMPDBases(asBases, rep.BaseURLs)
				urls := make([]string, 0, len(repBases))
				for _, u := range repBases {
					if u != nil && (u.Scheme == "http" || u.Scheme == "https") {
						urls = append(urls, u.String())
					}
				}
				if len(urls) == 0 {
					continue
				}
				codecs := firstNonEmptyStr(rep.Codecs, as.Codecs)
				mimeType := firstNonEmptyStr(rep.MimeType, as.MimeType)
				kind := asKind
				if kind == "" {
					kind = mpdMediaKind("", mimeType, codecs, nil)
				}
				w, h := rep.Width, rep.Height
				if w == 0 {
					w = as.Width
				}
				if h == 0 {
					h = as.Height
				}
				track := DASHTrack{
					URLs:       urls,
					InitRange:  initRange,
					IndexRange: indexRange,
					Bandwidth:  rep.Bandwidth,
					Codecs:     codecs,
					Width:      w,
					Height:     h,
					FrameRate:  firstNonEmptyStr(rep.FrameRate, as.FrameRate),
				}
				switch kind {
				case "video":
					videos = append(videos, track)
				case "audio":
					audios = append(audios, track)
				}
			}
		}
		if len(videos) > 0 {
			break // first Period carrying playable tracks
		}
	}

	video, ok := pickMPDVideo(videos)
	if !ok {
		return nil, errors.New("media: unsupported DASH manifest (no SegmentBase video track)")
	}
	src := &DASHSource{
		Video:    video,
		Duration: dur,
	}
	if audio, ok := pickMPDAudio(audios); ok {
		src.Audio = &audio
	}
	return src, nil
}

func resolveMPDBases(parents []*url.URL, rawBases []string) []*url.URL {
	if len(rawBases) == 0 {
		return parents
	}
	var out []*url.URL
	seen := make(map[string]bool, len(rawBases))
	for _, raw := range rawBases {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		ref, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if ref.IsAbs() {
			s := ref.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, ref)
			}
			continue
		}
		for _, p := range parents {
			if p == nil {
				continue
			}
			res := p.ResolveReference(ref)
			s := res.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, res)
			}
		}
	}
	if len(out) == 0 {
		return parents
	}
	return out
}

func mpdMediaKind(contentType, mimeType, codecs string, comps []mpdContentComponent) string {
	check := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		switch {
		case s == "video" || strings.HasPrefix(s, "video/"):
			return "video"
		case s == "audio" || strings.HasPrefix(s, "audio/"):
			return "audio"
		}
		return ""
	}
	if k := check(contentType); k != "" {
		return k
	}
	for _, c := range comps {
		if k := check(c.ContentType); k != "" {
			return k
		}
	}
	if k := check(mimeType); k != "" {
		return k
	}
	c := strings.ToLower(strings.TrimSpace(codecs))
	switch {
	case strings.HasPrefix(c, "avc"), strings.HasPrefix(c, "hvc"), strings.HasPrefix(c, "hev"),
		strings.HasPrefix(c, "av01"), strings.HasPrefix(c, "vp09"), strings.HasPrefix(c, "vp9"):
		return "video"
	case strings.HasPrefix(c, "mp4a"), strings.HasPrefix(c, "opus"),
		strings.HasPrefix(c, "ac-3"), strings.HasPrefix(c, "ec-3"), strings.HasPrefix(c, "flac"):
		return "audio"
	}
	return ""
}

func mpdVideoCodecRank(codecs string) int {
	c := strings.ToLower(strings.TrimSpace(codecs))
	switch {
	case strings.HasPrefix(c, "avc1"), strings.HasPrefix(c, "avc3"):
		return 3
	case strings.HasPrefix(c, "hvc1"):
		return 2
	case strings.HasPrefix(c, "hev1"):
		return 1
	default:
		return 0
	}
}

func pickMPDVideo(tracks []DASHTrack) (DASHTrack, bool) {
	if len(tracks) == 0 {
		return DASHTrack{}, false
	}
	hasNative := false
	for _, t := range tracks {
		if mpdVideoCodecRank(t.Codecs) > 0 {
			hasNative = true
			break
		}
	}
	bestIdx := -1
	for i, t := range tracks {
		r := mpdVideoCodecRank(t.Codecs)
		if hasNative && r == 0 {
			continue
		}
		if bestIdx < 0 {
			bestIdx = i
			continue
		}
		b := tracks[bestIdx]
		br := mpdVideoCodecRank(b.Codecs)
		if t.Height != b.Height {
			if t.Height > b.Height {
				bestIdx = i
			}
			continue
		}
		if r != br {
			if r > br {
				bestIdx = i
			}
			continue
		}
		if t.Bandwidth > b.Bandwidth {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return DASHTrack{}, false
	}
	return tracks[bestIdx], true
}

func pickMPDAudio(tracks []DASHTrack) (DASHTrack, bool) {
	if len(tracks) == 0 {
		return DASHTrack{}, false
	}
	isAAC := func(codecs string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(codecs)), "mp4a")
	}
	hasAAC := false
	for _, t := range tracks {
		if isAAC(t.Codecs) {
			hasAAC = true
			break
		}
	}
	bestIdx := -1
	for i, t := range tracks {
		if hasAAC && !isAAC(t.Codecs) {
			continue
		}
		if bestIdx < 0 || t.Bandwidth > tracks[bestIdx].Bandwidth {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return DASHTrack{}, false
	}
	return tracks[bestIdx], true
}

func parseISODuration(s string) time.Duration {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !strings.HasPrefix(s, "PT") {
		return 0
	}
	s = s[2:]
	var total float64
	numStart := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || c == '.' {
			continue
		}
		v, err := strconv.ParseFloat(s[numStart:i], 64)
		numStart = i + 1
		if err != nil || v < 0 {
			return 0
		}
		switch c {
		case 'H':
			total += v * 3600
		case 'M':
			total += v * 60
		case 'S':
			total += v
		}
	}
	if total <= 0 {
		return 0
	}
	return time.Duration(total * float64(time.Second))
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
