package dy

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/sign"
)

// A caption's text_extra names the @某人 it holds, by UTF-16 offsets: an
// emoji before them shifts nothing, an offset inside its surrogate pair names
// no one, and a #话题 carries no sec_uid.
func TestVideoMentions(t *testing.T) {
	t.Parallel()
	var a aweme
	if err := json.Unmarshal([]byte(`{
		"desc":"👋 @甲 和 @乙，去 #风景",
		"text_extra":[
			{"start":3,"end":5,"type":0,"sec_uid":"s1"},
			{"start":1,"end":5,"type":0,"sec_uid":"inside"},
			{"start":5,"end":7,"type":0,"sec_uid":"no_at"},
			{"start":8,"end":10,"type":0,"sec_uid":"s2"},
			{"start":13,"end":16,"type":1,"sec_uid":"s3"},
			{"start":2,"end":10,"type":5,"search_text":"风景"}
		]
	}`), &a); err != nil {
		t.Fatal(err)
	}
	got := a.mentions()
	if len(got) != 2 || a.Desc[got[0].Start:got[0].End] != "@甲" || got[0].SecUID != "s1" ||
		a.Desc[got[1].Start:got[1].End] != "@乙" || got[1].SecUID != "s2" {
		t.Fatalf("mentions = %+v", got)
	}
}

func TestSearchMention(t *testing.T) {
	t.Parallel()
	const user = `{"user_info":{"nickname":"甲","sec_uid":"s1"}}`
	const sameName = `{"user_info":{"nickname":"甲","sec_uid":"s2"}}`
	offline := errors.New("offline")
	for _, tc := range []struct {
		name, body, want string
		err              error
	}{
		{name: "unique", body: `{"has_more":0,"user_list":[` + user + `]}`, want: "s1"},
		{name: "shared nickname", body: `{"has_more":0,"user_list":[` + user + `,` + sameName + `]}`},
		{name: "another page", body: `{"has_more":1,"user_list":[` + user + `]}`},
		{name: "unknown completeness", body: `{"user_list":[` + user + `]}`},
		{name: "offline", err: offline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{
				http: &http.Client{Transport: funcRT(func(req *http.Request) (*http.Response, error) {
					if got := req.URL.Query().Get("keyword"); got != "甲" {
						t.Fatalf("keyword = %q", got)
					}
					if tc.err != nil {
						return nil, tc.err
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				})},
				signer: sign.New(ua),
			}
			u, err := c.SearchMention("甲")
			if u.ID != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("account = %q, error = %v, want %q, %v", u.ID, err, tc.want, tc.err)
			}
		})
	}
}
