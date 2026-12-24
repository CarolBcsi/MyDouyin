//go:build windows

package media

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui/video"
)

// mp4Sound tracks this decoder's errors. The audio mixer's Err is for the
// output device, and a streaming voice treats decoder errors like EOF.
type mp4Sound struct {
	*AudioDecoder
	first   []float32
	frame   int64
	failed  atomic.Bool
	ended   atomic.Bool
	proxy   *mp4Split // nil for a file decoded entirely by Source Reader
	onClose func()
}

func (d *mp4Sound) Close() error {
	err := d.AudioDecoder.Close()
	if d.onClose != nil {
		d.onClose()
	}
	return err
}

func (d *mp4Sound) Read(samples []float32) (int, error) {
	if len(d.first) > 0 {
		n := copy(samples, d.first)
		d.first = d.first[n:]
		d.frame += int64(n / d.Channels())
		return n, nil
	}
	n, err := d.AudioDecoder.Read(samples)
	d.frame += int64(n / d.Channels())
	if err != nil {
		if !errors.Is(err, io.EOF) || d.shortEOF() {
			d.failed.Store(true)
		} else {
			d.ended.Store(true)
		}
	}
	return n, err
}

func (d *mp4Sound) shortEOF() bool {
	if d.proxy != nil && d.proxy.failed.Load() {
		return true
	}
	return splitShortEOF(d.frame, d.Len())
}

func (d *mp4Sound) SetPosition(frame int64) error {
	d.first = nil
	d.frame = frame
	d.ended.Store(false)
	err := d.AudioDecoder.SetPosition(frame)
	if err != nil {
		d.failed.Store(true)
	}
	return err
}

func openProxiedVideo(ctx context.Context, original string, release func(), vod bool, opts StreamOptions) (*Live, error) {
	route := localProxy.routeOf(original)
	base := original[:strings.LastIndexByte(original, '/')+1]
	var openSplit func() *Live
	switch {
	case route == nil:
	case route.mp4 != nil:
		openSplit = func() *Live {
			l := openMP4Split(ctx, original, base, release, opts, route.mp4)
			if l != nil {
				route.setPlayerURL(base + mp4SplitVideo)
			}
			return l
		}
	case route.dash != nil && route.dash.videoOnlyInit != nil && opts.SplitAudio && vod:
		openSplit = func() *Live {
			l := openDASHSplit(original, base, release, opts, route.dash)
			if l != nil {
				route.setPlayerURL(base + dashSplitVideo)
			}
			return l
		}
	}
	stop := context.AfterFunc(ctx, release)
	defer stop()
	if openSplit != nil {
		l := openSplit()
		if err := ctx.Err(); err != nil {
			if l != nil {
				l.Close()
			}
			release()
			return nil, err
		}
		if l != nil {
			l.route = route
			l.diagRoute = route
			l.subtitleInput.url = original
			return l, nil
		}
	}
	vp, err := openVideoURL(original)
	if err != nil {
		if route != nil {
			route.logMFPlaybackFailure(strings.ReplaceAll(err.Error(), original, "<proxy>"))
		}
		release()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		release()
		closeWindowsPlayer(vp)
		return nil, err
	}
	l := newLive(vp, release, vod, opts)
	l.route = route
	l.diagRoute = route
	l.subtitleInput.url = original
	if route != nil && route.split != nil {
		// native: the same playlist, its segments served whole once the
		// split sound fails (restoreNative, #259)
		l.split = &splitAudio{split: route.split, base: base + "audio.ts", native: original}
		video.OnUnseen(vp, func() { l.onVideoUnseen(vp) })
	}
	return l, nil
}

// mp4SplitOpenTimeout is how long the split sound may take to give its first
// frame before Media Foundation plays the stream whole instead. A link too slow
// for that is not split at all (proxyRoute.slowMP4).
var mp4SplitOpenTimeout = 4 * time.Second

// openMP4SplitSound is openMP4Sound; tests put a decoder that hangs here.
var openMP4SplitSound = openMP4Sound

func openMP4Split(ctx context.Context, original, base string, release func(), opts StreamOptions, s *mp4Split) *Live {
	s.active.Store(true)
	ctx, cancel := context.WithTimeout(ctx, mp4SplitOpenTimeout)
	defer cancel()
	// Let D3D and the sound decoder open together. Both readers share the
	// proxy cache and we publish the player only after audio has decoded.
	sound := make(chan *mp4Sound, 1)
	playback.jobs.Go(func() { sound <- openMP4SplitSound(base+mp4SplitAudio, s) })
	vp, err := openVideoURL(base + mp4SplitVideo)
	var d *mp4Sound
	if err != nil {
		VideoDiagf("split MP4 video open: %v", err)
	} else {
		select {
		case d = <-sound:
		case <-ctx.Done():
			err = ctx.Err()
			VideoDiagf("split MP4 audio open: %v", err)
		}
	}
	if d == nil {
		s.disable()
		if err != nil { // the sound is still opening
			playback.jobs.Go(func() {
				if d := <-sound; d != nil {
					d.Close()
				}
			})
		}
		if vp != nil {
			closeWindowsPlayer(vp)
		}
		return nil
	}
	l := newLive(vp, release, true, opts)
	l.split = &splitAudio{mp4: d, p: newAudioPlayer(d, &l.boost), native: original}
	l.split.setSpeed(l.speed, l.speed)
	l.split.attachEnd(l)
	video.OnUnseen(vp, func() { l.onVideoUnseen(vp) })
	vp.SetVolume(l.volumeLocked()) // l is not shared yet
	return l
}

func openMP4Sound(source string, s *mp4Split) *mp4Sound {
	ensureMTAAnchor()
	dec, err := openAudioReader(source, func() (uintptr, error) { return createMP4SplitReader(s) })
	if err != nil && s.playCtx.Err() == nil {
		VideoDiagf("split MP4 audio in process: %v", err)
		dec, err = openAudioDecoder(source)
	}
	if err != nil {
		VideoDiagf("split MP4 audio open: %v", err)
		return nil
	}
	first := make([]float32, dec.Channels())
	n, err := dec.Read(first)
	if err != nil || n == 0 || dec.Len() <= 0 {
		dec.Close()
		VideoDiagf("split MP4 first audio frame: %v", err)
		return nil
	}
	return &mp4Sound{AudioDecoder: dec, first: first[:n], proxy: s}
}
