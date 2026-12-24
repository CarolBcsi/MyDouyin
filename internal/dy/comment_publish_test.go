package dy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPublishCommentTextReplyAndImage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{
		replies: []string{
			reply(`{"status_code":0,"comment":{"cid":"c99","text":"真不错[赞]","create_time":1700000000,"user":{"nickname":"我"},"image_list":[{"medium_url":{"url_list":["m1"]},"origin_url":{"url_list":["o1"]}}]}}`),
		},
		cookies: []Cookie{{Name: "sessionid", Value: "s"}},
	}
	c := &Client{}
	c.SetWeb(w)

	cm, err := c.PublishComment(PublishCommentReq{
		VideoID:        "v123",
		Text:           "真不错[赞]",
		ReplyID:        "c1",
		ReplyToReplyID: "c2",
		Image:          &CommentImage{URI: "tos-cn-i-abc/img1", Width: 800, Height: 600, Format: "jpeg"},
		Pasted:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cm.ID != "c99" || cm.Text != "真不错[赞]" || cm.Author != "我" || !slices.Equal(cm.Pics, []CommentPic{{Thumb: "m1", Origin: "o1"}}) {
		t.Fatalf("unexpected comment: %+v", cm)
	}
	if len(w.scripts) != 1 {
		t.Fatalf("expected 1 publish call, got %d", len(w.scripts))
	}
	js := w.scripts[0]
	if !strings.Contains(js, "/aweme/v1/web/comment/publish") || !strings.Contains(js, "x-secsdk-csrf-token") {
		t.Fatalf("missing publish path or csrf downgrade header: %s", js)
	}
	// Extract the encoded form body from const [bodyStr] = ["..."];
	start := strings.Index(js, `["`)
	end := strings.Index(js, `"]`)
	var arr []string
	if err := json.Unmarshal([]byte(js[start:end+2]), &arr); err != nil || len(arr) != 1 {
		t.Fatalf("cannot parse bodyStr: %v", err)
	}
	form, err := url.ParseQuery(arr[0])
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"aweme_id":               "v123",
		"text":                   "真不错[赞]",
		"reply_id":               "c1",
		"reply_to_reply_id":      "c2",
		"image_uri_list":         "tos-cn-i-abc/img1",
		"image_widths":           "800",
		"image_heights":          "600",
		"image_formats":          "jpeg",
		"paste_edit_method":      "paste",
		"one_level_comment_rank": "-1",
	} {
		if got := form.Get(k); got != want {
			t.Errorf("form[%q] = %q, want %q", k, got, want)
		}
	}
}

func TestPublishCommentErrorsDoNotRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := &Client{}
	w := &fakeWeb{replies: []string{`{"http":200,"text":"","verify":true}`}}
	c.SetWeb(w)
	if _, err := c.PublishComment(PublishCommentReq{VideoID: "v1", Text: "hi"}); !errors.Is(err, ErrVerify) || len(w.scripts) != 1 {
		t.Fatalf("verify: err=%v calls=%d", err, len(w.scripts))
	}
	w.replies, w.scripts = []string{reply(`{"status_code":8,"status_msg":"用户未登录"}`)}, nil
	if _, err := c.PublishComment(PublishCommentReq{VideoID: "v1", Text: "hi"}); !errors.Is(err, ErrNeedLogin) || len(w.scripts) != 1 {
		t.Fatalf("need login: err=%v calls=%d", err, len(w.scripts))
	}
}

func TestUploadToImageXEndToEnd(t *testing.T) {
	t.Parallel()
	payload := []byte("123456789")
	var steps []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("Action") {
		case "ApplyImageUpload":
			steps = append(steps, "apply")
			if r.Method != http.MethodGet {
				t.Errorf("apply method %s", r.Method)
			}
			authHdr := r.Header.Get("Authorization")
			if !strings.Contains(authHdr, "SignedHeaders=x-amz-date;x-amz-security-token,") {
				t.Errorf("apply signed headers wrong: %s", authHdr)
			}
			if r.Header.Get("X-Amz-Security-Token") != "tok" {
				t.Errorf("missing security token")
			}
			host := strings.TrimPrefix(srv.URL, "http://")
			json.NewEncoder(w).Encode(map[string]any{
				"Result": map[string]any{
					"UploadAddress": map[string]any{
						"UploadHosts":  []string{host},
						"SessionKey":   "SESSION==",
						"UploadHeader": map[string]string{"X-Extra": "1"},
						"StoreInfos":   []map[string]string{{"StoreUri": "tos-cn-i-abc/0123", "Auth": "SpaceKey/sig"}},
					},
				},
			})
		case "CommitImageUpload":
			steps = append(steps, "commit")
			if r.Method != http.MethodPost {
				t.Errorf("commit method %s", r.Method)
			}
			authHdr := r.Header.Get("Authorization")
			if !strings.Contains(authHdr, "SignedHeaders=x-amz-content-sha256;x-amz-date;x-amz-security-token,") {
				t.Errorf("commit signed headers wrong: %s", authHdr)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"SessionKey":"SESSION=="}` {
				t.Errorf("commit body %s", body)
			}
			if r.Header.Get("X-Amz-Content-Sha256") != sha256Hex(body) {
				t.Errorf("commit sha256 mismatch")
			}
			json.NewEncoder(w).Encode(map[string]any{
				"Result": map[string]any{
					"Results":      []map[string]any{{"Uri": "tos-cn-i-abc/0123"}},
					"PluginResult": []map[string]any{{"ImageUri": "tos-cn-i-abc/0123", "ImageWidth": 640, "ImageHeight": 480, "ImageFormat": "jpeg"}},
				},
			})
		default:
			if r.URL.Path != "/upload/v1/tos-cn-i-abc/0123" {
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
			steps = append(steps, "upload")
			if r.Header.Get("Authorization") != "SpaceKey/sig" {
				t.Errorf("upload auth %q", r.Header.Get("Authorization"))
			}
			if r.Header.Get("Content-CRC32") != "cbf43926" {
				t.Errorf("upload crc32 %q, want cbf43926", r.Header.Get("Content-CRC32"))
			}
			if r.Header.Get("X-Storage-U") != "12345" || r.Header.Get("X-Extra") != "1" {
				t.Errorf("upload headers X-Storage-U=%q X-Extra=%q", r.Header.Get("X-Storage-U"), r.Header.Get("X-Extra"))
			}
			if got := r.Header.Get("Content-Disposition"); got != `attachment; filename="%E8%AF%84%E8%AE%BA%20%E5%9B%BE.jpg"` {
				t.Errorf("content-disposition %q", got)
			}
			if r.Header.Get("Cookie") != "" {
				t.Errorf("upload must not send Douyin cookies")
			}
			w.Write([]byte(`{"code":2000,"message":"Success"}`))
		}
	}))
	defer srv.Close()

	auth := commentUploadAuth{AccessKey: "ak", SecretKey: "sk", SessionToken: "tok", ServiceID: "svc1"}
	got, err := uploadToImageX(srv.Client(), srv.URL, auth, payload, "评论 图.jpg", "12345", CommentImage{Width: 10, Height: 20, Format: "png"}, time.Date(2026, 11, 17, 1, 53, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(steps, []string{"apply", "upload", "commit"}) {
		t.Fatalf("steps = %v", steps)
	}
	want := CommentImage{URI: "tos-cn-i-abc/0123", Width: 640, Height: 480, Format: "jpeg"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// #260, #555: a comment held for identity verification is ErrVerifyPassport
// with the raw gateway decision preserved for Douyin's verification SDK; the
// resent script posts the same comment without the hidden-page captcha abort
// guard or 15s timeout that breaks Resend on a visible verification page.
func TestPublishCommentHeldForPassportVerification(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	decision := `{"account_flow":"verify","url":"https://lf-douyin-pc-web.douyinstatic.com/obj/passport-fe/verify.js","event_params":{"verify_reason":"gateway_biz_verify","verify_scene":"/aweme/v1/web/comment/publish"},"verify_way_name_list":"mobile_sms_verify,qr_code_verify"}`
	held, _ := json.Marshal(map[string]any{"http": 200, "code": nil, "text": "", "passport": decision})
	w := &fakeWeb{replies: []string{string(held),
		`{"http":200,"code":0,"text":"{\"status_code\":0,\"comment\":{\"cid\":\"c9\",\"text\":\"hi\"}}"}`}}
	c := &Client{}
	c.SetWeb(w)
	_, err := c.PublishComment(PublishCommentReq{VideoID: "v1", Text: "hi"})
	var pe *PassportError
	if !errors.As(err, &pe) || len(w.scripts) != 1 {
		t.Fatalf("held comment: %v after %d sends", err, len(w.scripts))
	}
	if pe.Scene != "/aweme/v1/web/comment/publish" || pe.Decision != decision {
		t.Fatalf("passport error scene=%q decision=%q, want %q", pe.Scene, pe.Decision, decision)
	}
	b, err := pe.Resend(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cm, err := PublishedComment(b); err != nil || cm.ID != "c9" || cm.Text != "hi" {
		t.Fatalf("resent comment: %+v %v", cm, err)
	}
	if parsePublishForm(t, w.scripts[1]).Encode() != parsePublishForm(t, w.scripts[0]).Encode() {
		t.Fatalf("resent form body changed: got %s, want %s", parsePublishForm(t, w.scripts[1]).Encode(), parsePublishForm(t, w.scripts[0]).Encode())
	}
	if strings.Contains(w.scripts[1], "hasCaptcha") || strings.Contains(w.scripts[1], "setTimeout") {
		t.Fatalf("resent comment script must not keep hidden-page captcha abort or timeout: %s", w.scripts[1])
	}
}

func parsePublishForm(t *testing.T, js string) url.Values {
	t.Helper()
	start := strings.Index(js, `["`)
	end := strings.Index(js, `"]`)
	var arr []string
	if start < 0 || end < start || json.Unmarshal([]byte(js[start:end+2]), &arr) != nil || len(arr) != 1 {
		t.Fatalf("cannot parse bodyStr from publish script")
	}
	form, err := url.ParseQuery(arr[0])
	if err != nil {
		t.Fatal(err)
	}
	return form
}

func TestPublishCommentMentionsUTF16AndRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// Leading/trailing whitespace is trimmed before computing UTF-16 offsets.
	// Trimmed text: "👋 @阿🧈 和 @小明，快看"
	// UTF-16 indices: 👋(0..2) ' '(2..3) @阿🧈(3..7) ' '(7..8) 和(8..9) ' '(9..10) @小明(10..13)
	w := &fakeWeb{
		replies: []string{
			// Server omits text_extra in publish response; PublishComment fills local Links.
			reply(`{"status_code":0,"comment":{"cid":"c10","text":"👋 @阿🧈 和 @小明，快看","create_time":1700000000,"user":{"nickname":"我"}}}`),
		},
		cookies: []Cookie{{Name: "sessionid", Value: "s"}},
	}
	c := &Client{}
	c.SetWeb(w)

	cm, err := c.PublishComment(PublishCommentReq{
		VideoID: "v42",
		Text:    "  👋 @阿🧈 和 @小明，快看  ",
		Mentions: []PublishMention{
			{UserID: "202", SecUID: "sec-ming", Nickname: "小明"},
			{UserID: "101", SecUID: "sec-abu", Nickname: "阿🧈"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	form := parsePublishForm(t, w.scripts[0])
	if got := form.Get("text"); got != "👋 @阿🧈 和 @小明，快看" {
		t.Fatalf("text = %q", got)
	}
	rawExtra := form.Get("text_extra")
	var gotExtras []publishTextExtra
	if err := json.Unmarshal([]byte(rawExtra), &gotExtras); err != nil {
		t.Fatalf("unmarshal text_extra %q: %v", rawExtra, err)
	}
	wantExtras := []publishTextExtra{
		{Start: 3, End: 7, UserID: "101", SecUID: "sec-abu", Type: 0},
		{Start: 10, End: 13, UserID: "202", SecUID: "sec-ming", Type: 0},
	}
	if !slices.Equal(gotExtras, wantExtras) {
		t.Fatalf("text_extra = %+v, want %+v (raw=%s)", gotExtras, wantExtras, rawExtra)
	}

	// Verify round-trip decoding through Douyin's comment parser and optimistic Links.
	var decoded []commentExtra
	if err := json.Unmarshal([]byte(rawExtra), &decoded); err != nil {
		t.Fatal(err)
	}
	rt := (comment{Text: form.Get("text"), Extra: decoded}).comment()
	for name, gotLinks := range map[string][]CommentLink{"round-trip": rt.Links, "returned": cm.Links} {
		if len(gotLinks) != 2 {
			t.Fatalf("%s links = %+v, want 2 mentions", name, gotLinks)
		}
		if gotLinks[0].Kind != CommentMention || gotLinks[0].Target != "sec-abu" || cm.Text[gotLinks[0].Start:gotLinks[0].End] != "@阿🧈" {
			t.Fatalf("%s link[0] = %+v (%q)", name, gotLinks[0], cm.Text[gotLinks[0].Start:gotLinks[0].End])
		}
		if gotLinks[1].Kind != CommentMention || gotLinks[1].Target != "sec-ming" || cm.Text[gotLinks[1].Start:gotLinks[1].End] != "@小明" {
			t.Fatalf("%s link[1] = %+v (%q)", name, gotLinks[1], cm.Text[gotLinks[1].Start:gotLinks[1].End])
		}
	}
}

func TestPublishCommentMentionsDuplicatesPrefixAndOrphanPruning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{
		replies: []string{
			reply(`{"status_code":0,"comment":{"cid":"c11","text":"@小明 @小 和 @小明"}}`),
			reply(`{"status_code":0,"comment":{"cid":"c12","text":"删掉了 @小"}}`),
		},
		cookies: []Cookie{{Name: "sessionid", Value: "s"}},
	}
	c := &Client{}
	c.SetWeb(w)

	// Prefix nickname ("小") listed before longer ("小明"), duplicate "@小明"
	// where only 2 exist in text (3rd orphaned), plus edited/deleted "@已删".
	if _, err := c.PublishComment(PublishCommentReq{
		VideoID: "v42",
		Text:    "@小明 @小 和 @小明",
		Mentions: []PublishMention{
			{UserID: "1", SecUID: "sec-short", Nickname: "小"},
			{UserID: "2", SecUID: "sec-m1", Nickname: "小明"},
			{UserID: "3", SecUID: "sec-m2", Nickname: "小明"},
			{UserID: "4", SecUID: "sec-extra", Nickname: "小明"},
			{UserID: "5", SecUID: "sec-del", Nickname: "已删"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	form1 := parsePublishForm(t, w.scripts[0])
	var got []publishTextExtra
	if err := json.Unmarshal([]byte(form1.Get("text_extra")), &got); err != nil {
		t.Fatal(err)
	}
	// "@小明"(0..3) ' '(3..4) "@小"(4..6) ' '(6..7) '和'(7..8) ' '(8..9) "@小明"(9..12)
	want := []publishTextExtra{
		{Start: 0, End: 3, UserID: "2", SecUID: "sec-m1", Type: 0},
		{Start: 4, End: 6, UserID: "1", SecUID: "sec-short", Type: 0},
		{Start: 9, End: 12, UserID: "3", SecUID: "sec-m2", Type: 0},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("text_extra = %+v, want %+v", got, want)
	}

	// When the user edits "@小明" down to "@小", the orphaned mention is dropped
	// and text_extra falls back to "[]".
	if _, err := c.PublishComment(PublishCommentReq{
		VideoID: "v42",
		Text:    "删掉了 @小",
		Mentions: []PublishMention{
			{UserID: "2", SecUID: "sec-m1", Nickname: "小明"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	form2 := parsePublishForm(t, w.scripts[1])
	if got := form2.Get("text_extra"); got != "[]" {
		t.Fatalf("orphaned text_extra = %q, want []", got)
	}
}

func TestPublishCommentWaitsForSigningAndWarmsPointer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{replies: []string{`{"http":0,"text":"","notReady":true}`}}
	c := &Client{}
	c.SetWeb(w)

	_, err := c.PublishComment(PublishCommentReq{VideoID: "v1", Text: "你好"})
	if err == nil || !strings.Contains(err.Error(), "签名尚未就绪") {
		t.Fatalf("notReady error = %v, want 签名尚未就绪", err)
	}
	if len(w.scripts) != 1 {
		t.Fatalf("expected 1 eval, got %d", len(w.scripts))
	}
	js := w.scripts[0]
	for _, want := range []string{"window.bdms", "ucSecureConsumerSDK", "mousemove", "__mdPointerSeen"} {
		if !strings.Contains(js, want) {
			t.Errorf("PublishComment script missing %q", want)
		}
	}

	// SendLiveComment script accepts trailing slash and interactive readyState once bdms is loaded.
	room := Live{RoomID: "7709459422975970086", WebRID: "615189692839"}
	var liveJS string
	_, _ = SendLiveComment(t.Context(), func(_ context.Context, script string) (any, error) {
		liveJS = script
		return `{"http":200,"body":"{\"status_code\":0,\"data\":{\"msg_id_str\":\"1\",\"content\":\"ok\",\"user\":{\"nickname\":\"u\"}}}"}`, nil
	}, room, "ok")
	if !strings.Contains(liveJS, "replace(/\\/+$/, '')") || !strings.Contains(liveJS, "document.readyState !== 'interactive'") {
		t.Fatalf("SendLiveComment script missing trailing-slash or interactive readyState handling: %s", liveJS)
	}
}
