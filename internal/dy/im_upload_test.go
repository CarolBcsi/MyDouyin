package dy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"douyin/internal/sign"
)

func TestDMFavoritesPaging(t *testing.T) {
	t.Parallel()
	c := &Client{signer: sign.New(ua), http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.URL.Path != "/aweme/v1/web/im/resource/list/aggregation/" || !slices.Equal(q["aid"], []string{"1128"}) || q.Get("app_id") != "1128" {
			t.Fatal("incorrect favorites catalog")
		}
		var page string
		switch q.Get("custom_cursor") {
		case "0":
			page = `{"resources":[{"stickers":[{"id":9007199254740993,"static_url":{"url_list":["https://example.test/a"]}}]}],"next_cursor":43}`
		case "43":
			page = `{"resources":[{"stickers":[{"id_str":"9007199254740995","animate_url":{"url_list":["https://example.test/b"]}}]}],"is_completed":true}`
		default:
			t.Fatal("unexpected cursor")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status_code":0,"custom_sticker_page_list":` + page + `}`))}, nil
	})}}
	c.login.Store(&login{cookie: "sessionid=test"})
	var cursor int64
	for i, want := range []string{"9007199254740993", "9007199254740995"} {
		list, next, err := c.DMStickers(Favorites, cursor)
		if err != nil || len(list) != 1 || next != []int64{43, 0}[i] {
			t.Fatalf("page %d: items %d, next %d, err %v", i, len(list), next, err)
		}
		var body struct {
			ID flexID `json:"image_id"`
		}
		if json.Unmarshal(list[0].Attachment().content, &body) != nil || string(body.ID) != want {
			t.Fatal("saved sticker lost its original ID")
		}
		cursor = next
	}
}

// Uploads use HTTP. The final send goes through the signed-in page.
func TestDMNativeAttachments(t *testing.T) {
	t.Parallel()
	var kinds []uint64
	var ids []string
	var uploads, parts int
	var c Client
	c.signer = sign.New(ua)
	c.login.Store(&login{cookie: "sessionid=test"})
	ch := Chat{ID: "group", ShortID: 44, Group: true, ownerUID: "1", ownerSession: imSession(c.cookies())}
	c.http = &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		var reply string
		q := r.URL.Query()
		switch r.URL.Path {
		case "/aweme/v1/web/im/upload/config/v2":
			space := `{"space_name":"test","access_key_id":"a","secret_access_key":"b","session_token":"c"}`
			reply = fmt.Sprintf(`{"status_code":0,"public_image_config":%s,"inner_image_config":%s,"public_file_config":%s}`, space, space, space)
		case "/":
			if r.URL.Host != "vod.bytedanceapi.com" || r.Header.Get("Cookie") != "" {
				t.Fatal("unexpected storage request")
			}
			switch q.Get("Action") {
			case "ApplyUploadInner":
				uploads++
				if q.Get("FileType") == "object" && q.Get("OpenGcmEnc") != "true" {
					t.Fatal("missing file encryption")
				}
				reply = `{"Result":{"SDKParam":{"server_gcm_encryption_mode":2},"InnerUploadAddress":{"AdvanceOption":{"EncryptionKey":"test"},"UploadNodes":[{"UploadHost":"store.test","SessionKey":"s","StoreInfos":[{"StoreUri":"item","Auth":"test"}]}]}}}`
			case "CommitUploadInner":
				reply = `{"Result":{"Results":[{"Uri":"cover","VideoMeta":{"Width":128,"Height":72},"Encryption":{"Uri":"result","SourceMd5":"digest","SecretKey":"test","Extra":{"img_width":"80","img_height":"60","img_size":"900","thumb_uri":"thumb","thumb_md5":"digest","thumb_secret":"test"}}}]}}`
			default:
				t.Fatal("unexpected VOD action")
			}
		case "/upload/v1/item":
			if r.URL.Host != "store.test" || r.Header.Get("Cookie") != "" {
				t.Fatal("unexpected storage host or login header")
			}
			if q.Get("phase") == "transfer" {
				parts++
				if r.Header.Get("X-Upload-Server-Gcm-Encryption-Mode") != "" || q.Get("uploadid") != "u" || r.ContentLength != []int64{5 << 20, 1 << 20}[parts-1] {
					t.Fatal("incorrect part")
				}
			} else if q.Get("phase") == "finish" && r.Header.Get("X-Upload-Server-Gcm-Encryption-Mode") != "2" {
				t.Fatal("missing file encryption at finish")
			}
			reply = `{"code":2000,"data":{"uploadid":"u","key":"item"}}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	c.configDir = t.TempDir()
	w := &imTestWeb{send: func(raw []byte) (imSendReply, error) {
		get := func(b []byte, n int) field {
			fs, _ := fields(b)
			for _, f := range fs {
				if f.n == n {
					return f
				}
			}
			t.Fatalf("missing field %d", n)
			return field{}
		}
		msg := get(get(raw, 8).raw, 100).raw
		if string(get(msg, 1).raw) != "group" || get(msg, 2).v != 2 {
			t.Fatal("wrong recipient")
		}
		kind := get(msg, 6).v
		kinds = append(kinds, kind)
		ids = append(ids, string(get(msg, 8).raw))
		var body map[string]any
		if json.Unmarshal(get(msg, 4).raw, &body) != nil {
			t.Fatal("invalid content")
		}
		switch kind {
		case 27:
			if body["resource_url"] == nil || body["cover_width"] != float64(80) {
				t.Fatal("missing image metadata")
			}
		case 30:
			if body["poster"] == nil || body["video"] == nil || len(body["check_pics"].([]any)) != 1 {
				t.Fatal("missing video cover")
			}
		case 150:
			if body["name"] != "file.pdf" || body["uri"] != "result" {
				t.Fatal("missing file metadata")
			}
		case 5:
			if body["aweType"] != float64(501) {
				t.Fatal("wrong sticker type")
			}
		}
		if len(ids) == 1 {
			return imSendReply{}, errors.New("lost ack")
		}
		return imSendReply{HTTP: 200, Body: pb(nil).bytes(6, pb(nil).bytes(100, pb(nil).uint(1, 123)))}, nil
	}}
	w.cookies = []Cookie{{Name: "sessionid", Value: "test"}}
	c.SetWeb(w)
	img, err := DMFile("", []byte("image"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.SendAttachment(ch, img, nil); err == nil || len(ids) != 1 {
		t.Fatal("expected a single unacknowledged send")
	}
	if _, err = c.SendAttachment(ch, img, nil); err != nil || uploads != 1 || ids[0] != ids[1] {
		t.Fatal("retry must reuse the resource and message ID")
	}
	for _, name := range []string{"test.mp4", "file.pdf"} {
		path := filepath.Join(t.TempDir(), name)
		size := 10
		if name == "file.pdf" {
			size = 6 << 20
		}
		if err = os.WriteFile(path, bytes.Repeat([]byte{42}, size), 0600); err != nil {
			t.Fatal(err)
		}
		f, e := DMFile(path, nil)
		if e != nil {
			t.Fatal(e)
		}
		if f.IsVideo() {
			f.Preview = []byte("poster")
		}
		if _, err = c.SendAttachment(ch, f, nil); err != nil {
			t.Fatal(err)
		}
	}
	sticker := DMSticker{tab: GIFs, Animated: stickerURL{URLs: []string{"https://example.test/sticker"}}}.Attachment()
	if _, err = c.SendAttachment(ch, sticker, nil); err != nil {
		t.Fatal(err)
	}
	c.login.Store(&login{cookie: "sessionid=changed"})
	if _, err = c.SendAttachment(ch, sticker, nil); !errors.Is(err, ErrNeedLogin) {
		t.Fatal("stale account was allowed to send")
	}
	if uploads != 4 || parts != 2 || !slices.Equal(kinds, []uint64{27, 27, 30, 150, 5}) {
		t.Fatalf("uploads %d parts %d kinds %v", uploads, parts, kinds)
	}
}
