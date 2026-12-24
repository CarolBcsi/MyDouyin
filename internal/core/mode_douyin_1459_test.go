package core

import (
	"errors"
	"testing"

	"douyin/internal/dy"
)

// walledAPI is an author whose posts after the first page Douyin gives only to a login.
type walledAPI struct {
	fakeDYAPI
	open bool
}

func (a *walledAPI) Profile(id string) (dy.User, error) {
	return dy.User{ID: id, Name: "作者", Works: 2}, nil
}

func (a *walledAPI) Posts(string) dy.Pager[dy.Video] {
	pages := [][]dy.Video{{{ID: "p1", Author: "作者"}}, {{ID: "p2", Author: "作者"}}, nil}
	return func() ([]dy.Video, error) {
		if len(pages) == 2 && !a.open {
			return nil, dy.ErrNeedLogin
		}
		page := pages[0]
		pages = pages[1:]
		return page, nil
	}
}

// The list goes on from where Douyin asked for a login once there is one (#1459).
func TestDouyinAuthorFeedAsksForALoginAndGoesOn(t *testing.T) {
	api := &walledAPI{}
	m := newTestDYMode(t, api, false)
	first, err := m.Feed(t.Context(), FeedQuery{Channel: "author:sec"})
	if err != nil || len(first.Items) != 1 || !first.HasMore {
		t.Fatalf("first page %+v, %v", first, err)
	}
	more := FeedQuery{Channel: "author:sec", Cursor: first.NextCursor}
	_, err = m.Feed(t.Context(), more)
	var e *Error
	if !errors.As(err, &e) || e.Code != "need_login" || e.Message != "未登录时，抖音只给看作者前面的一部分作品。登录抖音后可以看全部" {
		t.Fatalf("second page: %v", err)
	}
	api.open = true
	if next, err := m.Feed(t.Context(), more); err != nil || len(next.Items) != 1 || next.Items[0].ID != "p2" {
		t.Fatalf("second page after a login: %+v, %v", next, err)
	}
}
