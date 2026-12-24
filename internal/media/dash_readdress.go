package media

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"sync"
	"time"
)

// A DASH video's addresses are signed and name a few CDN hosts. In a long
// video they can all come to be refused, or give less than the video plays,
// while the service hands out good ones to anyone who asks again (#1427).
// DASHSource.Refresh asks. The proxy asks for data well before it is shown,
// so new addresses can take over with the player none the wiser.

// DASHAddresses are the addresses of a DASH video's two tracks.
type DASHAddresses struct {
	Video, Audio []string
}

const dashReaddressTimeout = 15 * time.Second

var (
	// dashReaddressEvery is the least time between two asks: a player tries a
	// failed segment again every couple of seconds.
	dashReaddressEvery = 10 * time.Second
	// dashSlowEvery is the same for addresses that work, but too slowly. It
	// doubles with each ask: on a line too slow for the video, new addresses
	// do not help.
	dashSlowEvery = time.Minute
	// dashPaceMin keeps a hiccup in a very short subsegment from counting.
	dashPaceMin = 2 * time.Second
)

// readdresser replaces the addresses of a plan's tracks.
type readdresser struct {
	ask func(context.Context) (DASHAddresses, error)

	asking sync.Mutex // held over an ask: those that failed meanwhile share it

	mu        sync.Mutex
	gen       int           // how often the addresses were replaced
	replaced  chan struct{} // closed as they are
	asked     time.Time     // zero before the first ask
	slowEvery time.Duration
}

func newReaddresser(ask func(context.Context) (DASHAddresses, error)) *readdresser {
	return &readdresser{ask: ask, replaced: make(chan struct{}), slowEvery: dashSlowEvery}
}

func (r *readdresser) now() (gen int, replaced <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gen, r.replaced
}

// readdress replaces the addresses that failed (slow: that work, but not
// fast enough), which gen names, and reports whether there are others to try.
func (p *dashPlan) readdress(ctx context.Context, gen int, slow bool) bool {
	r := p.addresses
	if r == nil {
		return false
	}
	r.asking.Lock()
	defer r.asking.Unlock()
	r.mu.Lock()
	if r.gen != gen {
		r.mu.Unlock()
		return true
	}
	every := dashReaddressEvery
	if slow {
		every = r.slowEvery
	}
	if time.Since(r.asked) < every {
		r.mu.Unlock()
		return false
	}
	r.asked = time.Now()
	if slow {
		r.slowEvery *= 2
	}
	r.mu.Unlock()

	// The answer serves every request, not only the one that asked for it.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dashReaddressTimeout)
	defer cancel()
	why := "the addresses fail"
	if slow {
		why = "the video downloads slower than it plays"
	}
	got, err := r.ask(actx)
	if err == nil && (len(got.Video) == 0 || p.audio != nil && len(got.Audio) == 0) {
		err = errors.New("none given")
	}
	if err != nil {
		log.Printf("dash: %s; no new ones: %v", why, err)
		return false
	}
	p.video.setURLs(got.Video)
	if p.audio != nil {
		p.audio.setURLs(got.Audio)
	}
	if p.accel != nil {
		p.accel.nodes.forgive(urlHosts(slices.Concat(got.Video, got.Audio)))
	}
	r.mu.Lock()
	r.gen++
	close(r.replaced)
	r.replaced = make(chan struct{})
	r.mu.Unlock()
	log.Printf("dash: %s: goes on with new ones", why)
	return true
}

// fetchReaddressed runs fetch until it brings the bytes, or no new addresses
// are to be had. Addresses replaced while it runs end it: a fetch from a host
// that hangs would otherwise outlast the player's buffer.
func (p *dashPlan) fetchReaddressed(ctx context.Context, fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	if p.addresses == nil {
		return fetch(ctx)
	}
	for {
		gen, replaced := p.addresses.now()
		fctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-replaced:
				cancel()
			case <-fctx.Done():
			}
		}()
		buf, err := fetch(fctx)
		cancel()
		if err == nil || ctx.Err() != nil {
			return buf, err
		}
		if !p.readdress(ctx, gen, false) {
			return nil, err
		}
	}
}

// pace watches the fetch of ts's subsegment at offset start for one slower
// than the subsegment plays. Two of those in a row, or one that takes twice
// that long, have the addresses replaced. The caller reports how it ended.
func (p *dashPlan) pace(ctx context.Context, ts *dashTrackState, start int64) (ended func(ok bool)) {
	if p.addresses == nil {
		return func(bool) {}
	}
	plays := max(ts.playsAt(start), dashPaceMin)
	gen, _ := p.addresses.now()
	late := time.AfterFunc(2*plays, func() { p.readdress(ctx, gen, true) })
	began := time.Now()
	return func(ok bool) {
		late.Stop()
		if !ok {
			return // failing addresses are fetchReaddressed's
		}
		ts.mu.Lock()
		if time.Since(began) <= plays {
			ts.slow = 0
		} else {
			ts.slow++
		}
		slow := ts.slow >= 2
		if slow {
			ts.slow = 0
		}
		ts.mu.Unlock()
		if slow {
			go p.readdress(ctx, gen, true)
		}
	}
}

// playsAt is how long the subsegment that begins at offset start plays.
func (ts *dashTrackState) playsAt(start int64) time.Duration {
	refs := ts.sidx.Refs
	i := sort.Search(len(refs), func(i int) bool { return int64(refs[i].Offset) >= start })
	if i == len(refs) || ts.sidx.Timescale == 0 {
		return 0
	}
	return time.Duration(float64(refs[i].Duration) / float64(ts.sidx.Timescale) * float64(time.Second))
}

// setURLs replaces the track's addresses.
func (ts *dashTrackState) setURLs(urls []string) {
	ts.mu.Lock()
	ts.track.URLs, ts.hosts, ts.activeURLIdx = slices.Clone(urls), urlHosts(urls), 0
	ts.mu.Unlock()
}

// urls returns the track's addresses and their hosts.
func (ts *dashTrackState) urls() (urls, hosts []string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.track.URLs, ts.hosts
}

// forgive clears the failures of hosts: it was their old addresses that failed.
func (t *nodeTable) forgive(hosts []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, h := range hosts {
		n := t.node(h)
		n.fails, n.coolUntil = 0, time.Time{}
	}
}
