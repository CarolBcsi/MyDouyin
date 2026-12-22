package media

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"io"
	"slices"
	"sort"
	"sync"
	"time"
)

// mkvCodecPGS is a Blu-ray's picture subtitles in Matroska: a display set to
// a block, without the PG header each segment has on the disc.
const mkvCodecPGS = "S_HDMV/PGS"

// Picture reports a track drawn as pictures (SubtitlePicture), with no text.
func (t SubtitleTrack) Picture() bool { return t.Codec == mkvCodecPGS }

const (
	pgsMaxSet   = 4 << 20 // a display set's bytes, also once inflated
	pgsMaxChain = 8 << 20 // the bytes of the sets decoded for one subtitle
	pgsMaxHeld  = 8 << 20 // the bytes of display sets kept
	pgsMaxPics  = 4       // decoded subtitles kept, within pgsPicBytes
	pgsPicBytes = 48 << 20

	// pgsIdle is how long after it was last asked for a track counts as
	// shown; pgsRetry how long a display set that failed to load rests.
	pgsIdle  = 30 * time.Second
	pgsRetry = 5 * time.Second

	pgsPoll     = 40 * time.Millisecond  // to look again for one being decoded
	pgsPollRead = 250 * time.Millisecond // or for a part of the file on its way
)

// mkvPGSStore serves the PGS subtitles of an MKV. Of every segment remuxed it
// notes only where the display sets are and when they show. The track being
// watched has them kept as they pass, or read again by their byte ranges, and
// decoded on a goroutine, one ahead.
type mkvPGSStore struct {
	fetch  func(off int64, size int) ([]byte, error)
	starts []time.Duration // of the segments

	mu      sync.Mutex
	tracks  map[uint64]*pgsTrack
	seen    []bool // the segments noted
	noted   int    // how many
	asked   uint64 // the track last asked for, and when
	askedAt time.Time
	held    int // the bytes of display sets kept, all asked's
	pics    []pgsPicture
	loading bool
	gen     int // counts the times asked changed, which outdates a loading
}

type pgsTrack struct {
	spec mkvSubTrackSpec
	sets []pgsSet // by start
}

// pgsSet is a display set in the file: on screen from start until the next
// one, or end where the block says so.
type pgsSet struct {
	start, end time.Duration
	seg, size  int
	off        int64
	data       []byte // as in the file, while kept
}

// pgsPicture is what the display set at off shows, nil for nothing.
type pgsPicture struct {
	off   int64
	pic   *SubtitlePicture
	noted int       // where sets before it were missing, how many segments were known
	retry time.Time // when to load one that failed again
}

func newMKVPGSStore(tracks []mkvTrack, segments []mkvSegment, fetch func(int64, int) ([]byte, error)) *mkvPGSStore {
	s := &mkvPGSStore{fetch: fetch, tracks: map[uint64]*pgsTrack{}, seen: make([]bool, len(segments))}
	for _, tr := range tracks {
		if tr.codecID == mkvCodecPGS {
			s.tracks[tr.number] = &pgsTrack{spec: newMKVSubTrackSpec(tr)}
		}
	}
	if len(s.tracks) == 0 {
		return nil
	}
	for _, seg := range segments {
		s.starts = append(s.starts, time.Duration(seg.startSec*float64(time.Second)))
	}
	return s
}

// addSegment notes the display sets in data, segment idx of the file from
// byte off on.
func (s *mkvPGSStore) addSegment(idx int, off int64, data []byte, timestampScale uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.askedAt) > pgsIdle {
		s.drop()
	}
	known := s.seen[idx]
	added := map[*pgsTrack]bool{}
	walkMKVBlocks(data, func(blk []byte, clusterTime uint64, _, _ bool, dur uint64, _ bool) {
		num, n, _, ok := readEBMLVINT(blk)
		if !ok || len(blk) <= n+3 || blk[n+2]>>1&0x03 != 0 { // never laced
			return
		}
		tr := s.tracks[num]
		body := blk[n+3:]
		if tr == nil || len(body) > pgsMaxSet {
			return
		}
		// The block shares data's array, so their ends tell how far in it is.
		at := off + int64(cap(data)-cap(body))
		keep := num == s.asked
		if known {
			if keep {
				s.keep(tr, at, body)
			}
			return
		}
		if len(tr.sets) >= mkvMaxSubCuesPerTrack {
			return
		}
		ticks := int64(clusterTime) + int64(int16(binary.BigEndian.Uint16(blk[n:])))
		set := pgsSet{start: max(0, time.Duration(ticks*int64(timestampScale))), seg: idx, size: len(body), off: at}
		if dur > 0 {
			set.end = set.start + time.Duration(dur*timestampScale)
		}
		tr.sets = append(tr.sets, set)
		if keep {
			s.keep(tr, at, body)
		}
		added[tr] = true
	})
	for tr := range added {
		slices.SortFunc(tr.sets, func(x, y pgsSet) int { return cmp.Or(cmp.Compare(x.start, y.start), cmp.Compare(x.off, y.off)) })
	}
	if !known {
		s.seen[idx] = true
		s.noted++
	}
}

// drop forgets the bytes and pictures kept for the track last asked for.
func (s *mkvPGSStore) drop() {
	if tr := s.tracks[s.asked]; tr != nil {
		for i := range tr.sets {
			tr.sets[i].data = nil
		}
	}
	s.asked, s.held, s.pics = 0, 0, nil
	s.loading, s.gen = false, s.gen+1
}

// keep holds on to a copy of the display set at off, if tr has it without.
func (s *mkvPGSStore) keep(tr *pgsTrack, off int64, data []byte) {
	if i := tr.index(off); i >= 0 && tr.sets[i].data == nil {
		tr.sets[i].data = bytes.Clone(data) // data may lie in a whole segment
		s.held += len(data)
	}
}

func (tr *pgsTrack) index(off int64) int {
	return slices.IndexFunc(tr.sets, func(d pgsSet) bool { return d.off == off })
}

// at is the subtitle of track num on screen at t, nil for none, and how long
// until another is, 0 if none is known of. It never waits: with reading, what
// shows is still to be read, and next is when to look again.
func (s *mkvPGSStore) at(num uint64, t time.Duration) (pic *SubtitlePicture, next time.Duration, reading bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.tracks[num]
	if tr == nil {
		return nil, 0, false
	}
	if s.asked != num {
		s.drop()
		s.asked = num
	}
	s.askedAt = time.Now()

	i := sort.Search(len(tr.sets), func(i int) bool { return tr.sets[i].start > t }) - 1
	if i+1 < len(tr.sets) {
		next = tr.sets[i+1].start - t
	}
	here := sort.Search(len(s.starts), func(i int) bool { return s.starts[i] > t }) - 1
	// Past a part of the file not read yet, whether it still shows is unknown.
	if i < 0 || !s.contiguous(tr.sets[i].seg, here) || tr.sets[i].end > 0 && t >= tr.sets[i].end {
		s.load(tr, i+1)
		if !s.contiguous(here, here) {
			return nil, pgsPollRead, true
		}
		return nil, next, false
	}
	if end := tr.sets[i].end; end > 0 && (next == 0 || end-t < next) {
		next = end - t
	}
	p, fresh := s.picture(tr.sets[i].off)
	if !fresh {
		s.load(tr, i)
	} else {
		s.load(tr, i+1)
	}
	if p == nil {
		return nil, pgsPoll, true
	}
	return p.pic, next, false
}

// contiguous reports whether every segment from x to y, or y to x, is noted.
func (s *mkvPGSStore) contiguous(x, y int) bool {
	x, y = max(0, min(x, y)), max(0, x, y)
	return y < len(s.seen) && !slices.Contains(s.seen[x:y+1], false)
}

// picture is the decoded display set at off, nil before it is, and whether
// decoding it again would tell nothing more.
func (s *mkvPGSStore) picture(off int64) (p *pgsPicture, fresh bool) {
	i := slices.IndexFunc(s.pics, func(p pgsPicture) bool { return p.off == off })
	if i < 0 {
		return nil, false
	}
	p = &s.pics[i]
	return p, (p.noted == 0 || p.noted == s.noted) && (p.retry.IsZero() || time.Now().Before(p.retry))
}

// load decodes the display set i of tr on a goroutine, unless it is there or
// one is being decoded.
func (s *mkvPGSStore) load(tr *pgsTrack, i int) {
	if s.loading || i >= len(tr.sets) {
		return
	}
	if _, fresh := s.picture(tr.sets[i].off); fresh {
		return
	}
	s.loading = true
	go s.decode(s.gen, tr, tr.sets[i].off)
}

func (s *mkvPGSStore) decode(gen int, tr *pgsTrack, off int64) {
	out := pgsPicture{off: off}
	var chain [][]byte // from off back to one that stands alone
	size, at := 0, off
	for size < pgsMaxChain {
		s.mu.Lock()
		i := tr.index(at)
		set := tr.sets[i]
		prev := int64(-1)
		if i > 0 && s.contiguous(tr.sets[i-1].seg, set.seg) {
			prev = tr.sets[i-1].off
		}
		noted := s.noted
		s.mu.Unlock()

		if set.data == nil {
			b, err := s.fetch(set.off, set.size)
			if err != nil || len(b) != set.size {
				out.retry = time.Now().Add(pgsRetry)
				break
			}
			set.data = b
			s.mu.Lock()
			if s.gen == gen {
				s.keep(tr, at, b)
			}
			s.mu.Unlock()
		}
		plain, ok := inflatePGS(tr.spec, set.data)
		size += len(plain) + 1
		if ok {
			chain = append(chain, plain)
		}
		if ok && pgsStandsAlone(plain) {
			break
		}
		if prev < 0 {
			out.noted = noted // what it builds on may turn up yet
			break
		}
		at = prev
	}
	if out.retry.IsZero() {
		slices.Reverse(chain)
		out.pic = decodePGS(chain)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return // the track was changed, or left
	}
	s.loading = false
	here := tr.index(off)
	if out.pic != nil {
		out.pic.Start = tr.sets[here].start
	}
	s.pics = append(slices.DeleteFunc(s.pics, func(p pgsPicture) bool { return p.off == off }), out)
	total := 0
	for _, p := range s.pics {
		total += p.pic.bytes()
	}
	for len(s.pics) > 1 && (len(s.pics) > pgsMaxPics || total > pgsPicBytes) {
		total -= s.pics[0].pic.bytes()
		s.pics = slices.Delete(s.pics, 0, 1)
	}
	if s.held <= pgsMaxHeld {
		return
	}
	// The display sets farthest from here go, to be read again if need be.
	for lo, hi := 0, len(tr.sets)-1; lo < hi && s.held > pgsMaxHeld/2; {
		far := &tr.sets[lo]
		if here-lo > hi-here {
			lo++
		} else {
			far = &tr.sets[hi]
			hi--
		}
		s.held -= len(far.data)
		far.data = nil
	}
}

// inflatePGS undoes a track's ContentCompression. A display set larger than
// pgsMaxSet, or cut short, is refused.
func inflatePGS(spec mkvSubTrackSpec, raw []byte) ([]byte, bool) {
	b := prependStripPrefix(spec.stripPrefix, raw)
	if !spec.zlibCompressed {
		return b, true
	}
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, pgsMaxSet+1))
	return out, err == nil && len(out) <= pgsMaxSet
}
