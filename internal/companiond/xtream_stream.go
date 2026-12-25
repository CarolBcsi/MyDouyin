package companiond

import (
	"cmp"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"time"

	"douyin/internal/live"
	"douyin/internal/media"
)

type xtMedia struct {
	source *iptv
	slots  chan struct{}
}
type station struct {
	GuideNumber, GuideName string
	room                   live.Channel
}
type guideChannel struct {
	ID    string   `xml:"id,attr"`
	Names []string `xml:"display-name"`
}
type guideProgramme struct {
	Channel string     `xml:"channel,attr"`
	Start   string     `xml:"start,attr"`
	Stop    string     `xml:"stop,attr"`
	Title   string     `xml:"title"`
	Desc    string     `xml:"desc"`
	Icon    *guideIcon `xml:"icon,omitempty"`
}
type guideIcon struct {
	Src string `xml:"src,attr"`
}

func writeGuide(w http.ResponseWriter, stations []station, now time.Time) {
	var guide struct {
		XMLName  xml.Name         `xml:"tv"`
		Channels []guideChannel   `xml:"channel"`
		Shows    []guideProgramme `xml:"programme"`
	}
	const layout = "20060102150405 -0700"
	start := now.Truncate(time.Hour)
	for _, s := range stations {
		id := s.GuideNumber
		guide.Channels = append(guide.Channels, guideChannel{id, []string{id + " " + s.GuideName, s.GuideName, id}})
		ch := s.room
		show := guideProgramme{id, start.Format(layout), start.Add(time.Hour).Format(layout), cmp.Or(ch.Name, s.GuideName), ch.Programme, nil}
		if u, e := url.Parse(ch.Artwork); e == nil && u.Scheme == "https" && u.Hostname() != "" {
			show.Icon = &guideIcon{ch.Artwork}
		}
		guide.Shows = append(guide.Shows, show)
		// Upcoming live rankings are unknown. Do not project the current host into future slots.
		show.Title = s.GuideName
		show.Desc = "直播内容以开台时为准"
		show.Icon = nil
		show.Start = show.Stop
		show.Stop = start.Add(48 * time.Hour).Format(layout)
		guide.Shows = append(guide.Shows, show)
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	io.WriteString(w, xml.Header)
	xml.NewEncoder(w).Encode(guide)
}

func (t *xtMedia) stream(w http.ResponseWriter, r *http.Request, ch live.Channel) {
	if r.Method == "HEAD" {
		w.Header().Set("Content-Type", "video/mp2t")
		return
	}
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	default:
		http.Error(w, "streams busy", 503)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(t.source.ctx, cancel)
	defer stop()
	lookup, done := context.WithTimeout(ctx, 18*time.Second)
	plan, err := t.source.resolve(lookup, live.StreamRequest{Platform: ch.Platform, RoomID: ch.RoomID})
	done()
	if err != nil {
		http.Error(w, "no stream", 502)
		return
	}
	var src io.ReadCloser
	if plan.FlvURL != "" { // first: a 抖音 HLS often leads to a CDN that is not allowed
		res, e := t.openFLV(ctx, ch, plan)
		if e == nil {
			src = res.Body
		} else if plan.HlsURL == "" {
			http.Error(w, "no live media", 502)
			return
		}
	}
	if src == nil {
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(pumpTS(ctx, pw, ch.Platform, plan)) }()
		src = pr
	}
	defer src.Close()
	serveTransport(w, src, cancel)
}

// serveTransport sends src on as MPEG-TS until it ends, the viewer leaves, or
// nothing has gone out for 30 seconds: cancel then ends src.
func serveTransport(w http.ResponseWriter, src io.Reader, cancel context.CancelFunc) {
	out := &transportWriter{w: w, idle: time.AfterFunc(30*time.Second, cancel)}
	defer out.idle.Stop()
	if media.CopyLiveTS(out, src); !out.wrote {
		http.Error(w, "no transport stream", 502)
	}
}

type transportWriter struct {
	w     http.ResponseWriter
	idle  *time.Timer
	wrote bool
}

func (t *transportWriter) Write(p []byte) (int, error) {
	if !t.wrote {
		t.wrote = true
		t.w.Header().Set("Content-Type", "video/mp2t")
	}
	n, err := t.w.Write(p)
	t.idle.Reset(30 * time.Second)
	return n, err
}
