package plugin

import (
	"sync/atomic"
	"testing"
)

func TestXHS1080PStreamExtractionAndQualityOrdering1271(t *testing.T) {
	t.Parallel()
	t.Run("avc1 and hev1 1080p streams selected over 720p", func(t *testing.T) {
		var reqs atomic.Int32
		s := xhsVideoServer(t, `{"media":{"stream":{
			"h264":[
				{"width":720,"height":1280,"video_codec":"h264","audio_codec":"aac","avg_bitrate":1200000,"master_url":"https://cdn/720-h264"},
				{"width":1072,"height":1906,"video_codec":"avc1.64002a","audio_codec":"aac","avg_bitrate":3800000,"master_url":"https://cdn/1080-hi","backup_urls":["https://cdn/1080-bk"]},
				{"width":1080,"height":1920,"video_codec":"avc1.64002a","audio_codec":"aac","avg_bitrate":2200000,"master_url":"https://cdn/1080-lo"}
			],
			"h265":[
				{"width":1080,"height":1920,"video_codec":"hev1.1.6.L120","audio_codec":"aac","avg_bitrate":4500000,"master_url":"https://cdn/1080-hevc"}
			],
			"av1":[
				{"width":1080,"height":1920,"video_codec":"av01","audio_codec":"aac","avg_bitrate":5000000,"master_url":"https://cdn/1080-av1"}
			]
		}}}`, &reqs)

		st, err := s.ResolvePlayable(t.Context(), "xhs:6b2400010000000000000011", "")
		if err != nil {
			t.Fatal(err)
		}
		// H.264 1080P (highest bitrate among avc1 streams) is chosen by default over 720P and HEVC/AV1.
		if st.StreamURL != "https://cdn/1080-hi" || st.Label != "1080P" || st.ProviderID != "1080p" {
			t.Fatalf("default stream = %+v, want 1080P https://cdn/1080-hi", st)
		}
		if len(st.Lines) != 2 || st.Lines[0].Label != "1080P" || st.Lines[1].Label != "720P" {
			t.Fatalf("lines = %+v, want [1080P, 720P]", st.Lines)
		}

		// User can switch explicitly to 720P and back to 1080P.
		s720, err := s.ResolvePlayable(t.Context(), "xhs:6b2400010000000000000011", "720p")
		if err != nil || s720.StreamURL != "https://cdn/720-h264" || s720.Label != "720P" {
			t.Fatalf("720p select = %+v, err=%v", s720, err)
		}
	})

	t.Run("quality_type fallback when width and height omitted", func(t *testing.T) {
		var reqs atomic.Int32
		s := xhsVideoServer(t, `{"media":{"stream":{
			"h264":[
				{"quality_type":"HD","audio_codec":"aac","master_url":"https://cdn/hd-720"},
				{"quality_type":"1080P","audio_codec":"aac","master_url":"https://cdn/fhd-1080"}
			]
		}}}`, &reqs)

		st, err := s.ResolvePlayable(t.Context(), "xhs:6b2400010000000000000012", "")
		if err != nil {
			t.Fatal(err)
		}
		if st.StreamURL != "https://cdn/fhd-1080" || st.Label != "1080P" {
			t.Fatalf("stream = %+v, want 1080P https://cdn/fhd-1080", st)
		}
		if len(st.Lines) != 2 || st.Lines[0].Label != "1080P" || st.Lines[1].Label != "720P" {
			t.Fatalf("lines = %+v", st.Lines)
		}
	})

	t.Run("origin_video_key exposed alongside 720p stream", func(t *testing.T) {
		var reqs atomic.Int32
		s := xhsVideoServer(t, `{"consumer":{"origin_video_key":"orig1080.mp4"},"media":{"stream":{
			"h264":[{"width":720,"height":1280,"audio_codec":"aac","master_url":"https://cdn/only-720"}]
		}}}`, &reqs)

		st, err := s.ResolvePlayable(t.Context(), "xhs:6b2400010000000000000013", "")
		if err != nil {
			t.Fatal(err)
		}
		if st.StreamURL != "https://sns-video-qc.xhscdn.com/orig1080.mp4" || st.Label != "原画" {
			t.Fatalf("default stream = %+v, want origin 原画", st)
		}
		if len(st.Lines) != 2 || st.Lines[0].ProviderID != "origin" || st.Lines[1].ProviderID != "720p" {
			t.Fatalf("lines = %+v, want [origin, 720p]", st.Lines)
		}
	})
}
