package core

import (
	"context"
	"net/http"
	"strings"
	"time"

	"douyin/internal/live"
)

// liveTarget is the room a pasted link, share text or room number names,
// with its status, or what the link itself suggested when the status check
// failed.
type liveTarget struct {
	platform          live.Platform
	roomID            string
	status            live.RoomStatus
	suggestedName     string
	suggestedCategory string
}

func (m *liveMode) resolveInput(ctx context.Context, raw string) (liveTarget, error) {
	var t liveTarget
	if p, rid, err := parseLiveRoomID(raw); err == nil {
		t.platform, t.roomID = p, rid
	} else {
		parsed, rerr := m.hub.ResolveInput(ctx, raw, "")
		if rerr != nil || !isPlayableParsedLive(parsed) {
			msg := parsed.Reason
			if msg == "" {
				msg = "未能识别虎牙 / 斗鱼 / B站 / 抖音 / Twitch 直播间"
			}
			return t, errBadRequest(msg)
		}
		t.platform, t.roomID = parsed.Platform, parsed.RoomID
		t.suggestedName, t.suggestedCategory = parsed.SuggestedName, parsed.SuggestedCategory
	}
	sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	st, err := m.hub.CheckStatus(sctx, t.platform, t.roomID)
	cancel()
	if err != nil {
		st = live.RoomStatus{
			Platform: t.platform,
			RoomID:   t.roomID,
			Title:    t.suggestedName,
			Anchor:   t.suggestedName,
			Category: t.suggestedCategory,
			State:    live.StateUnknown,
		}
	}
	t.status = st
	return t, nil
}

// displayName is name if given, else the best the room or its link offers.
func (t liveTarget) displayName(name string) string {
	return firstNonEmptyString(
		strings.TrimSpace(name),
		t.status.Anchor,
		t.suggestedName,
		t.status.Title,
		livePlatformLabel(t.platform)+" "+t.roomID,
	)
}

// follow adds t to the follow list, filed under group or the group its
// category matches. A given name or group is locked against later renames.
func (m *liveMode) follow(t liveTarget, name, group string) (live.Channel, bool, error) {
	fs := m.hub.Follows()
	if fs == nil {
		return live.Channel{}, false, ErrUnsupported("关注存储未初始化")
	}
	name, group = strings.TrimSpace(name), strings.TrimSpace(group)
	g := group
	if g == "" {
		groups := fs.Groups()
		g = live.MatchGroup(firstNonEmptyString(t.status.Category, t.suggestedCategory), t.status.Title, t.displayName(name), groups)
		if g == "" {
			g = live.FallbackGroup(groups)
		}
	}
	return fs.Add(live.Channel{
		Platform:     t.platform,
		RoomID:       t.roomID,
		Name:         t.displayName(name),
		Group:        g,
		URL:          live.CanonicalURL(t.platform, t.roomID),
		RemarkLocked: name != "",
		GroupLocked:  group != "",
	})
}

func (c *Core) liveHub() (*liveMode, error) {
	a, err := c.modeLocked(ModeLive)
	if err != nil {
		return nil, err
	}
	lm, ok := a.(*liveMode)
	if !ok {
		return nil, ErrUnsupported("聚合直播尚未接入")
	}
	return lm, nil
}

// LiveFollowRequest is POST /api/v1/live/follows: a room link, share text or
// room number to follow (#1111).
type LiveFollowRequest struct {
	Input string `json:"input"`
}

// LiveFollowResult is the room followed; Added is false when it already was.
type LiveFollowResult struct {
	Card  MediaCard `json:"card"`
	Added bool      `json:"added"`
}

func (c *Core) liveFollow(r *http.Request) (any, error) {
	var body LiveFollowRequest
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(body.Input)
	if raw == "" {
		return nil, errBadRequest("请先粘贴直播间链接、分享口令或房间号")
	}
	lm, err := c.liveHub()
	if err != nil {
		return nil, err
	}
	t, err := lm.resolveInput(r.Context(), raw)
	if err != nil {
		return nil, err
	}
	ch, added, err := lm.follow(t, "", "")
	if err != nil {
		return nil, err
	}
	return LiveFollowResult{Card: lm.statusCard(t.platform, t.roomID, t.status, &ch), Added: added}, nil
}
