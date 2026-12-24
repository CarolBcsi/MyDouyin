package yt

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// accountTimeout bounds a playback request made as the account, so that
	// one that hangs leaves time to play anonymously.
	accountTimeout = 8 * time.Second
	// accountPause is how long playback stops asking as the account first
	// once YouTube has refused it.
	accountPause = 30 * time.Minute
	// accountTrial is how soon after a session was fetched its stream being
	// turned away counts against the account, not the session's age.
	accountTrial = time.Minute
)

func cookieValue(cookie, name string) string {
	cs, err := http.ParseCookie(cookie)
	if err != nil {
		return ""
	}
	for _, k := range cs {
		if k.Name == name {
			return k.Value
		}
	}
	return ""
}

// webAuthorization is the Authorization header youtube.com's own pages send
// with a web sign-in's cookies, "" when they lack the ones it is made of.
// As in the browser, __Secure-3PAPISID stands in for a missing SAPISID.
func webAuthorization(cookie string, now time.Time) string {
	third := cookieValue(cookie, "__Secure-3PAPISID")
	sapisid := cookieValue(cookie, "SAPISID")
	if sapisid == "" {
		sapisid = third
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	var out []string
	for _, s := range []struct{ scheme, sid string }{
		{"SAPISIDHASH", sapisid},
		{"SAPISID1PHASH", cookieValue(cookie, "__Secure-1PAPISID")},
		{"SAPISID3PHASH", third},
	} {
		if s.sid != "" {
			sum := sha1.Sum([]byte(ts + " " + s.sid + " " + defaultBaseURL))
			out = append(out, s.scheme+" "+ts+"_"+hex.EncodeToString(sum[:]))
		}
	}
	return strings.Join(out, " ")
}

func (c *Client) webCookie() string {
	if c.cfg.WebCookies == nil {
		return ""
	}
	return c.cfg.WebCookies()
}

func (c *Client) accountFirst() bool {
	return c.cfg.AnonymousFirst == nil || !c.cfg.AnonymousFirst()
}

// webLogin and tvLogin name a login in c.refused. YouTube renews the other
// cookies of a web sign-in all the time; SAPISID lasts as long as it does.
func webLogin(cookie string) string {
	for _, name := range []string{"SAPISID", "__Secure-3PAPISID"} {
		if v := cookieValue(cookie, name); v != "" {
			return "web " + v
		}
	}
	return "web " + cookie
}

func (c *Client) tvLogin() string {
	_, gen := c.oauthSession()
	return fmt.Sprintf("tv %d", gen)
}

func (c *Client) refuse(login string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refused == nil {
		c.refused = map[string]time.Time{}
	}
	c.refused[login] = c.now().Add(accountPause)
}

func (c *Client) isRefused(login string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now().Before(c.refused[login])
}

func (s *WatchSession) playable() bool {
	return s.PlayabilityErr == "" && (s.ServerABRURL != "" || s.HLSManifestURL != "")
}

// watchSignedIn is Watch as the web sign-in of cookie, nil when YouTube
// does not give that account something to play. The stream itself needs no
// cookies: the account is in the URL and the ustreamer config it answers.
func (c *Client) watchSignedIn(ctx context.Context, id, cookie string, sts int, jsURL string) *WatchSession {
	actx, cancel := context.WithTimeout(ctx, accountTimeout)
	defer cancel()
	var sess *WatchSession
	var err error
	if sts > 0 && webAuthorization(cookie, c.now()) != "" {
		var player map[string]any
		if player, err = c.postWebAs(actx, "player", playerBody(id, sts), cookie); err == nil {
			sess = c.playerSession(id, jsURL, player)
		}
	} else {
		var wp watchPage
		if wp, err = c.readWatchPage(actx, watchPath(id), cookie); err == nil {
			sess = c.pageSession(id, wp, true)
		}
	}
	if err == nil && sess.playable() {
		sess.SignedIn, sess.fetched = true, c.now()
		return sess
	}
	if ctx.Err() == nil && (err != nil || sess.NeedSignIn) {
		c.refuse(webLogin(cookie))
	}
	return nil
}

// watchAccount asks the TV client the account signed in with for id. An
// answer without a SABR stream this app can play is an error. Without sts, the player's
// signatureTimestamp, the TV client answers UNPLAYABLE whatever the login.
func (c *Client) watchAccount(ctx context.Context, id string, sts int) (*WatchSession, error) {
	if !c.hasOAuth() {
		return nil, ErrNeedLogin
	}
	if sts <= 0 {
		return nil, errors.New("yt: no signatureTimestamp")
	}
	ctx, cancel := context.WithTimeout(ctx, accountTimeout)
	defer cancel()
	player, err := c.accountPlayer(ctx, id, sts)
	if err != nil {
		return nil, err
	}
	if got := asString(getPath(player, "videoDetails", "videoId")); got != "" && got != id {
		return nil, errors.New("yt: answer for another video")
	}
	sess := &WatchSession{VideoID: id, TVClient: true, fetched: c.now(),
		ClientVersion: asString(getPath(c.tvContext(), "client", "clientVersion"))}
	populateWatchFromPlayer(sess, player)
	if sess.PlayabilityErr != "" {
		return nil, errors.New(sess.PlayabilityErr)
	}
	if sess.ServerABRURL == "" || len(sess.UstreamerConfig) == 0 || len(sess.Formats) == 0 {
		return nil, errors.New("yt: no playable stream")
	}
	return sess, nil
}

// playerSTS is the signatureTimestamp of the player script at url.
type playerSTS struct {
	url string
	sts int
}

// stsOf reads the signatureTimestamp out of the player script itself, for a
// watch page that leaves it out; 0 when it cannot.
func (c *Client) stsOf(ctx context.Context, jsURL string) int {
	c.mu.RLock()
	known := c.scriptSTS
	c.mu.RUnlock()
	if known.url == jsURL {
		return known.sts
	}
	code, err := c.FetchText(ctx, jsURL)
	if err != nil {
		return 0
	}
	sts := ExtractSTS(code)
	if sts > 0 {
		c.mu.Lock()
		c.scriptSTS = playerSTS{jsURL, sts}
		c.mu.Unlock()
	}
	return sts
}

// passBotCheck has s, an answer that wants a sign-in, play all the same
// where another way to ask gets the video. /player and the watch page are
// checked apart (#1071), and asked tells whether /player has had its turn: a
// core whose companion signs for it never loads the player script, so only
// the watch page tells it sts. The TV login comes last: it is the one account
// a TV has, web sign-ins staying on the desktop (#1377).
func (c *Client) passBotCheck(ctx context.Context, s *WatchSession, sts int, asked bool) *WatchSession {
	if sts <= 0 {
		sts = c.stsOf(ctx, s.PlayerJSURL)
	}
	if !asked && sts > 0 {
		if player, err := c.postInnerTube(ctx, "player", playerBody(s.VideoID, sts)); err == nil {
			if sess := c.playerSession(s.VideoID, s.PlayerJSURL, player); sess.playable() {
				sess.YTCfgRaw, sess.BgChallenge = s.YTCfgRaw, s.BgChallenge
				c.skipPreroll(ctx, sess, sts)
				return sess
			}
		}
	}
	acc, err := c.watchAccount(ctx, s.VideoID, sts)
	if err != nil {
		log.Printf("youtube: %s wants a sign-in (%s), TV login: %v", s.VideoID, s.PlayabilityErr, err)
		return s
	}
	s.playAs(acc)
	s.DetailPending, s.AccountPending = s.Detail.CommentsToken == "", true
	return s
}

// skipPreroll has s, an anonymous answer YouTube will hold back for an ad,
// play as the TV account when that account gets the video without one, as
// Premium does. Any other account would only trade one wait for another.
func (c *Client) skipPreroll(ctx context.Context, s *WatchSession, sts int) {
	login := c.tvLogin()
	if !s.preroll || !c.accountFirst() || c.isRefused(login) {
		return
	}
	acc, err := c.watchAccount(ctx, s.VideoID, sts)
	if err == nil && !acc.preroll {
		s.playAs(acc)
	} else if ctx.Err() == nil {
		c.refuse(login)
	}
}

// playAs has s play acc's stream, the same video as the TV account got it,
// and keeps what s knows about the video, most of which the TV leaves out.
func (s *WatchSession) playAs(acc *WatchSession) {
	s.TVClient, s.ClientVersion, s.fetched = true, acc.ClientVersion, acc.fetched
	s.SignedIn, s.preroll = false, acc.preroll
	s.PlayabilityErr, s.NeedSignIn = "", false
	s.ServerABRURL, s.UstreamerConfig, s.HLSManifestURL = acc.ServerABRURL, acc.UstreamerConfig, acc.HLSManifestURL
	s.Formats, s.Loudness = acc.Formats, acc.Loudness
	s.IsLive, s.Detail.IsLive = acc.IsLive, acc.IsLive
	if s.Detail.DurationSec == 0 {
		s.Detail.DurationSec, s.Detail.DurationText = acc.Detail.DurationSec, acc.Detail.DurationText
	}
	if s.Detail.Title == "" {
		s.Detail.Title = acc.Detail.Title
	}
	if s.Detail.Author == "" {
		s.Detail.Author = acc.Detail.Author
	}
	if s.Detail.ChannelID == "" {
		s.Detail.ChannelID = acc.Detail.ChannelID
	}
	if len(s.Subtitles) == 0 {
		s.Subtitles = acc.Subtitles
	}
	if s.Frames == nil {
		s.Frames = acc.Frames
	}
}

// hasPreroll tells whether a player answer opens with an ad, for whose
// length YouTube then holds the video back (#1169).
func hasPreroll(player map[string]any) bool {
	for _, p := range asSlice(player["adPlacements"]) {
		if asString(getPath(p, "adPlacementRenderer", "config", "adPlacementConfig", "kind")) == "AD_PLACEMENT_KIND_START" {
			return true
		}
	}
	for _, s := range asSlice(player["adSlots"]) {
		if asString(getPath(s, "adSlotRenderer", "adSlotMetadata", "triggerEvent")) == "SLOT_TRIGGER_EVENT_BEFORE_CONTENT" {
			return true
		}
	}
	return false
}

// Renew watches ws's video again after its stream was turned away. When
// that was an account's stream that had only just been fetched, playback
// goes back to asking anonymously first.
func Renew(ctx context.Context, svc Service, ws *WatchSession) (*WatchSession, error) {
	if c, ok := svc.(*Client); ok && c.now().Sub(ws.fetched) < accountTrial {
		switch {
		case ws.TVClient:
			c.refuse(c.tvLogin())
		case ws.SignedIn:
			c.refuse(webLogin(c.webCookie()))
		}
	}
	return svc.Watch(ctx, ws.VideoID)
}
