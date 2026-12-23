package media

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// AudioTrack describes a playable audio track discovered inside an MKV stream.
type AudioTrack struct {
	TrackNum uint64
	Codec    string // "AAC", "AC-3", "E-AC-3"
	Language string // BCP-47 / ISO-639 tag, e.g. "zh-Hans", "chi", "eng"
	Name     string // Matroska TrackEntry Name metadata
	Channels int
	Default  bool
	Label    string // human-readable label, e.g. "国语 · AAC 2.0"
}

// SubtitleTrack describes a container-embedded subtitle track inside an MKV
// stream: text, or pictures where Picture says so.
type SubtitleTrack struct {
	TrackNum uint64
	Codec    string // "S_TEXT/UTF8", "S_TEXT/ASS", "S_TEXT/SSA", "S_TEXT/WEBVTT", "S_TEXT/ASCII", "S_HDMV/PGS"
	Language string
	Name     string
	Default  bool
	Forced   bool
	Label    string // human-readable label, e.g. "简体中文", "English"
}

// SubtitleCue is a timed subtitle line extracted from a container track.
type SubtitleCue struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

const (
	mkvMaxSubCuesPerTrack = 50000
	mkvMaxZlibSubBytes    = 256 << 10
	mkvDefaultSubDuration = 4 * time.Second
)

var (
	mkvASSOverrideRe = regexp.MustCompile(`\{[^}]*\}`)
	mkvASSDrawOnRe   = regexp.MustCompile(`\\p[1-9]\d*`)
	mkvASSDrawOffRe  = regexp.MustCompile(`\\p0\b`)
	mkvHTMLTagRe     = regexp.MustCompile(`<[^>]*>`)
)

// isSupportedMKVTextSubtitleCodec reports whether codecID is a Matroska text
// subtitle codec that can be decoded into timed UTF-8 cues.
func isSupportedMKVTextSubtitleCodec(codecID string) bool {
	switch codecID {
	case "S_TEXT/UTF8", "S_TEXT/ASS", "S_TEXT/SSA", "S_TEXT/WEBVTT", "S_TEXT/ASCII":
		return true
	default:
		return false
	}
}

func mkvCodecDisplayName(mp4Codec string) string {
	switch mp4Codec {
	case "mp4a":
		return "AAC"
	case "ac-3":
		return "AC-3"
	case "ec-3":
		return "E-AC-3"
	default:
		return strings.ToUpper(mp4Codec)
	}
}

func mkvChannelLayout(ch int) string {
	switch ch {
	case 1:
		return "1.0"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	default:
		if ch > 0 {
			return fmt.Sprintf("%dch", ch)
		}
		return ""
	}
}

func mkvEffectiveLang(langIETF, lang string) string {
	if s := strings.TrimSpace(langIETF); s != "" && !strings.EqualFold(s, "und") {
		return s
	}
	if s := strings.TrimSpace(lang); s != "" && !strings.EqualFold(s, "und") {
		return s
	}
	return ""
}

func mkvLangDisplay(tag string, forSubtitle bool) string {
	low := strings.ToLower(strings.TrimSpace(tag))
	if low == "" || low == "und" {
		return ""
	}
	switch {
	case low == "yue" || low == "zh-yue":
		return "粤语"
	case low == "zh-hans" || low == "zh-cn" || low == "zh-sg" || low == "chs" || low == "sc":
		if forSubtitle {
			return "简体中文"
		}
		return "中文"
	case low == "zh-hant" || low == "zh-tw" || low == "zh-hk" || low == "cht" || low == "tc":
		if forSubtitle {
			return "繁体中文"
		}
		return "中文"
	case low == "zh" || low == "chi" || low == "zho" || strings.HasPrefix(low, "zh-"):
		return "中文"
	case low == "en" || low == "eng" || strings.HasPrefix(low, "en-"):
		return "English"
	case low == "ja" || low == "jpn" || strings.HasPrefix(low, "ja-"):
		return "日本語"
	case low == "ko" || low == "kor" || strings.HasPrefix(low, "ko-"):
		return "한국어"
	case low == "fr" || low == "fre" || low == "fra" || strings.HasPrefix(low, "fr-"):
		return "Français"
	case low == "de" || low == "ger" || low == "deu" || strings.HasPrefix(low, "de-"):
		return "Deutsch"
	case low == "es" || low == "spa" || strings.HasPrefix(low, "es-"):
		return "Español"
	case low == "ru" || low == "rus" || strings.HasPrefix(low, "ru-"):
		return "Русский"
	case low == "it" || low == "ita" || strings.HasPrefix(low, "it-"):
		return "Italiano"
	case low == "pt" || low == "por" || strings.HasPrefix(low, "pt-"):
		return "Português"
	case low == "th" || low == "tha" || strings.HasPrefix(low, "th-"):
		return "ไทย"
	case low == "vi" || low == "vie" || strings.HasPrefix(low, "vi-"):
		return "Tiếng Việt"
	default:
		return strings.ToUpper(tag)
	}
}

func buildAudioTrackInfo(tr mkvTrack, idx int) AudioTrack {
	langTag := mkvEffectiveLang(tr.languageIETF, tr.language)
	langLabel := mkvLangDisplay(langTag, false)
	codec := mkvCodecDisplayName(tr.mp4Codec)
	if tr.isPCM() {
		codec = "PCM"
	}
	chLayout := mkvChannelLayout(int(tr.channels))

	title := strings.TrimSpace(tr.name)
	if title == "" {
		title = langLabel
	}
	if title == "" {
		title = fmt.Sprintf("音轨 %d", idx+1)
	}

	tech := codec
	if chLayout != "" {
		if tech != "" {
			tech += " " + chLayout
		} else {
			tech = chLayout
		}
	}
	label := title
	if tech != "" && !strings.Contains(strings.ToUpper(title), strings.ToUpper(codec)) {
		label = title + " · " + tech
	}
	return AudioTrack{
		TrackNum: tr.number,
		Codec:    codec,
		Language: langTag,
		Name:     strings.TrimSpace(tr.name),
		Channels: int(tr.channels),
		Default:  tr.flagDefault,
		Label:    label,
	}
}

func buildSubtitleTrackInfo(tr mkvTrack, idx int) SubtitleTrack {
	langTag := mkvEffectiveLang(tr.languageIETF, tr.language)
	langLabel := mkvLangDisplay(langTag, true)
	name := strings.TrimSpace(tr.name)

	var label string
	switch {
	case name != "" && langLabel != "":
		lowName := strings.ToLower(name)
		lowLang := strings.ToLower(langLabel)
		bothChinese := strings.Contains(langLabel, "中文") &&
			(strings.Contains(name, "中") || strings.Contains(name, "简") || strings.Contains(name, "繁") ||
				strings.Contains(lowName, "chs") || strings.Contains(lowName, "cht"))
		if strings.Contains(lowName, lowLang) || bothChinese {
			label = name
		} else {
			label = langLabel + " · " + name
		}
	case name != "":
		label = name
	case langLabel != "":
		label = langLabel
	default:
		label = fmt.Sprintf("字幕 %d", idx+1)
	}
	if tr.codecID == mkvCodecPGS && !strings.Contains(strings.ToUpper(label), "PGS") {
		label += " · PGS" // beside a text track of the same language
	}

	return SubtitleTrack{
		TrackNum: tr.number,
		Codec:    tr.codecID,
		Language: langTag,
		Name:     name,
		Default:  tr.flagDefault,
		Forced:   tr.flagForced,
		Label:    label,
	}
}

// mkvSubTrackSpec holds the immutable parsing metadata for one embedded MKV
// text subtitle track.
type mkvSubTrackSpec struct {
	number          uint64
	codecID         string
	defaultDuration uint64
	stripPrefix     []byte
	zlibCompressed  bool
	assTextIndex    int // comma-separated field index of Text inside Matroska ASS/SSA block
}

func newMKVSubTrackSpec(tr mkvTrack) mkvSubTrackSpec {
	spec := mkvSubTrackSpec{
		number:          tr.number,
		codecID:         tr.codecID,
		defaultDuration: tr.defaultDuration,
		stripPrefix:     tr.stripPrefix,
		zlibCompressed:  tr.zlibCompressed,
		assTextIndex:    8,
	}
	if tr.codecID == "S_TEXT/ASS" || tr.codecID == "S_TEXT/SSA" {
		spec.assTextIndex = parseMKVASSBlockTextIndex(tr.codecPrivate)
	}
	return spec
}

// parseMKVASSBlockTextIndex reads the [Events] Format line from ASS/SSA
// CodecPrivate to find the 0-based field index of Text inside a Matroska block.
// Per Matroska spec, Start and End are removed from Dialogue and ReadOrder is
// prepended, yielding 8 for the standard 10-field Format line.
func parseMKVASSBlockTextIndex(codecPrivate []byte) int {
	const defaultIdx = 8
	if len(codecPrivate) == 0 {
		return defaultIdx
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(codecPrivate), "\r\n", "\n"), "\r", "\n")
	inEvents := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if !inEvents {
			continue
		}
		v, ok := strings.CutPrefix(line, "Format:")
		if !ok {
			continue
		}
		fields := strings.Split(v, ",")
		beforeText := 0
		foundText := false
		for _, raw := range fields {
			name := strings.ToLower(strings.TrimSpace(raw))
			if name == "text" {
				foundText = true
				break
			}
			if name == "start" || name == "end" {
				continue
			}
			beforeText++
		}
		if foundText && beforeText > 0 {
			return beforeText + 1 // +1 for Matroska's prepended ReadOrder
		}
	}
	return defaultIdx
}

func decompressMKVZlib(data []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, mkvMaxZlibSubBytes))
}

func decodeMKVSubtitlePayload(spec mkvSubTrackSpec, raw []byte) string {
	frame := prependStripPrefix(spec.stripPrefix, raw)
	if spec.zlibCompressed {
		dec, err := decompressMKVZlib(frame)
		if err != nil {
			return ""
		}
		frame = dec
	}
	s := strings.TrimPrefix(string(frame), "\ufeff")
	s = strings.TrimRight(s, "\x00")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	switch spec.codecID {
	case "S_TEXT/ASS", "S_TEXT/SSA":
		return decodeMKVASSBlockText(s, spec.assTextIndex)
	default:
		return cleanMKVPlainSubtitleText(s)
	}
}

func decodeMKVASSBlockText(s string, textIdx int) string {
	if textIdx < 1 {
		textIdx = 8
	}
	s = strings.TrimPrefix(strings.TrimSpace(s), "Dialogue:")
	parts := strings.SplitN(s, ",", textIdx+1)
	if len(parts) <= textIdx {
		return ""
	}
	body := stripMKVASSDrawings(parts[textIdx])
	body = mkvASSOverrideRe.ReplaceAllString(body, "")
	body = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ", "\r\n", "\n", "\r", "\n").Replace(body)
	return normalizeMKVSubtitleLines(body)
}

// stripMKVASSDrawings drops vector drawing commands between {\p1..} and {\p0}
// so ASS typesetting shapes never appear as raw coordinate text.
func stripMKVASSDrawings(s string) string {
	if !strings.Contains(s, `\p`) {
		return s
	}
	var out strings.Builder
	drawing := false
	for i := 0; i < len(s); {
		if s[i] == '{' {
			end := strings.IndexByte(s[i:], '}')
			if end >= 0 {
				tag := s[i : i+end+1]
				if mkvASSDrawOffRe.MatchString(tag) {
					drawing = false
				} else if mkvASSDrawOnRe.MatchString(tag) {
					drawing = true
				}
				if !drawing {
					out.WriteString(tag)
				}
				i += end + 1
				continue
			}
		}
		if !drawing {
			out.WriteByte(s[i])
		}
		i++
	}
	return out.String()
}

func cleanMKVPlainSubtitleText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = mkvASSOverrideRe.ReplaceAllString(s, "")
	s = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(s)
	s = html.UnescapeString(mkvHTMLTagRe.ReplaceAllString(s, ""))
	return normalizeMKVSubtitleLines(s)
}

func normalizeMKVSubtitleLines(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

type mkvCollectedCue struct {
	trackNum uint64
	cue      SubtitleCue
}

type mkvSubTrackBuf struct {
	cues   []SubtitleCue
	maxEnd []time.Duration
}

// mkvSubtitleStore collects embedded subtitle cues streamed out of MKV Clusters
// during remuxing and serves fast concurrent reads by timestamp.
type mkvSubtitleStore struct {
	mu     sync.RWMutex
	tracks map[uint64]*mkvSubTrackBuf
}

func newMKVSubtitleStore(tracks []SubtitleTrack) *mkvSubtitleStore {
	if len(tracks) == 0 {
		return nil
	}
	m := make(map[uint64]*mkvSubTrackBuf, len(tracks))
	for _, tr := range tracks {
		if !tr.Picture() {
			m[tr.TrackNum] = &mkvSubTrackBuf{}
		}
	}
	return &mkvSubtitleStore{tracks: m}
}

func (s *mkvSubtitleStore) addBatch(batch []mkvCollectedCue) {
	if s == nil || len(batch) == 0 {
		return
	}
	grouped := make(map[uint64][]SubtitleCue)
	for _, item := range batch {
		if item.cue.Text == "" || item.cue.End <= item.cue.Start {
			continue
		}
		grouped[item.trackNum] = append(grouped[item.trackNum], item.cue)
	}
	if len(grouped) == 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for trackNum, incoming := range grouped {
		buf := s.tracks[trackNum]
		if buf == nil {
			buf = &mkvSubTrackBuf{}
			s.tracks[trackNum] = buf
		}
		merged := append(buf.cues, incoming...)
		sort.SliceStable(merged, func(i, j int) bool {
			if merged[i].Start != merged[j].Start {
				return merged[i].Start < merged[j].Start
			}
			if merged[i].End != merged[j].End {
				return merged[i].End < merged[j].End
			}
			return merged[i].Text < merged[j].Text
		})
		dedup := merged[:0]
		for _, c := range merged {
			if len(dedup) > 0 && dedup[len(dedup)-1] == c {
				continue
			}
			if len(dedup) >= mkvMaxSubCuesPerTrack {
				break
			}
			dedup = append(dedup, c)
		}
		buf.cues = dedup
		buf.maxEnd = make([]time.Duration, len(dedup))
		var latest time.Duration
		for i, c := range dedup {
			if c.End > latest {
				latest = c.End
			}
			buf.maxEnd[i] = latest
		}
	}
}

func (s *mkvSubtitleStore) active(trackNum uint64, at time.Duration) string {
	if s == nil || trackNum == 0 {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	buf := s.tracks[trackNum]
	if buf == nil || len(buf.cues) == 0 {
		return ""
	}
	i := sort.Search(len(buf.maxEnd), func(i int) bool { return buf.maxEnd[i] > at })
	var lines []string
	for _, c := range buf.cues[i:] {
		if c.Start > at {
			break
		}
		if at < c.End {
			lines = append(lines, c.Text)
		}
	}
	return strings.Join(lines, "\n")
}

func (s *mkvSubtitleStore) cues(trackNum uint64) []SubtitleCue {
	if s == nil || trackNum == 0 {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	buf := s.tracks[trackNum]
	if buf == nil || len(buf.cues) == 0 {
		return nil
	}
	out := make([]SubtitleCue, len(buf.cues))
	copy(out, buf.cues)
	return out
}
