package plugin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// NoSeason is an EpisodeRef's Season when it is not known.
const NoSeason = -1

// EpisodeRef is an episode's place in its series and its own name. String is
// the one wording of it: 第1季 第2集 事故.
type EpisodeRef struct {
	Season int // 0 is 特别篇
	Number int
	Name   string
}

func (e EpisodeRef) String() string {
	name := e.ownName()
	if e.Number <= 0 && name == "" {
		return ""
	}
	var parts []string
	switch {
	case e.Season > 0:
		parts = append(parts, fmt.Sprintf("第%d季", e.Season))
	case e.Season == 0:
		parts = append(parts, "特别篇")
	}
	if e.Number > 0 {
		parts = append(parts, fmt.Sprintf("第%d集", e.Number))
	}
	if name != "" {
		parts = append(parts, name)
	}
	return strings.Join(parts, " ")
}

// Unnamed is String without the episode's name: 第1季 第2集.
func (e EpisodeRef) Unnamed() string {
	return EpisodeRef{Season: e.Season, Number: e.Number}.String()
}

// Short is for a list that already names the season: 第2集.
func (e EpisodeRef) Short() string {
	return EpisodeRef{Season: NoSeason, Number: e.Number}.String()
}

var reEpisodeNumber = regexp.MustCompile(`(?i)^(?:(?:S(\d+) ?)?E(?:P|pisode)?[ .]*(\d+)|第 *([0-9]+|[零一二三四五六七八九十]+) *[集话話回期]|(\d+)$)(?:$|[\s.·:：、,，_—–-]+)`)

// ownName is Name without the numbers a server puts in it when it has no
// name for the episode: 第 2 集, Episode 2, S01E02.
func (e EpisodeRef) ownName() string {
	name := strings.TrimSpace(e.Name)
	for e.Number > 0 {
		m := reEpisodeNumber.FindStringSubmatch(name)
		if m == nil {
			break
		}
		if s, err := strconv.Atoi(m[1]); err == nil && e.Season != NoSeason && s != e.Season {
			break
		}
		num := m[2] + m[3] + m[4]
		if n, err := strconv.Atoi(num); (err != nil || n != e.Number) && num != hanNumber(e.Number) {
			break
		}
		name = name[len(m[0]):]
	}
	return name
}

// hanNumber writes 1 to 99 in Chinese.
func hanNumber(n int) string {
	digits := []rune("零一二三四五六七八九")
	if n <= 0 || n > 99 {
		return ""
	}
	if n < 10 {
		return string(digits[n])
	}
	s := "十"
	if n >= 20 {
		s = string(digits[n/10]) + s
	}
	if n%10 > 0 {
		s += string(digits[n%10])
	}
	return s
}

var (
	// Both what String writes and what MyEmby stored before it: E01 第 1 集, S01E01 · 事故.
	reEpisodeTitle = regexp.MustCompile(`^(?:(?:S(\d{2,}))?E(\d{2,})|(?:(?:第(\d+)季|(特别篇)) )?第(\d+)集)(?:[ ·]+(.+))?$`)
	// How far it was watched, which those titles ended with.
	reEpisodeProgress = regexp.MustCompile(` · (?:已看|\d{1,3}%)$`)
)

// ParseEpisodeRef reads an episode's title back.
func ParseEpisodeRef(title string) (EpisodeRef, bool) {
	m := reEpisodeTitle.FindStringSubmatch(reEpisodeProgress.ReplaceAllString(strings.TrimSpace(title), ""))
	if m == nil {
		return EpisodeRef{}, false
	}
	e := EpisodeRef{Season: NoSeason, Name: m[6]}
	if s, err := strconv.Atoi(m[1] + m[3]); err == nil {
		e.Season = s
	} else if m[4] != "" {
		e.Season = 0
	}
	e.Number, _ = strconv.Atoi(m[2] + m[5])
	return e, true
}

// EpisodeTitle is what to show of an episode's title, just played or stored by
// an earlier version, next to the title of its work. It is "" for a film whose
// only episode has the film's own name.
func EpisodeTitle(work, title string) string {
	title = reEpisodeProgress.ReplaceAllString(strings.TrimSpace(title), "")
	if work = strings.TrimSpace(work); work != "" {
		if rest, ok := strings.CutPrefix(title, work); ok {
			rest = strings.TrimSpace(rest)
			if _, isEpisode := ParseEpisodeRef(rest); isEpisode || rest == "" {
				title = rest
			}
		}
	}
	if e, ok := ParseEpisodeRef(title); ok {
		return e.String()
	}
	return title
}

// EpisodeText is EpisodeTitle of the episode the entry stopped at. Earlier
// versions kept the season in Remarks alone, of the episode the card stood for.
func (e HistoryEntry) EpisodeText() string {
	text := EpisodeTitle(e.Title, e.EpisodeTitle)
	if ref, ok := ParseEpisodeRef(text); ok && ref.Season == NoSeason && e.EpisodeID == e.VariantID {
		if card, ok := ParseEpisodeRef(e.Remarks); ok && card.Number == ref.Number {
			ref.Season = card.Season
			return ref.String()
		}
	}
	return text
}
