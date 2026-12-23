package bili

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func movingGIF(t *testing.T) []byte {
	t.Helper()
	g := &gif.GIF{}
	for i := range 3 {
		m := image.NewPaletted(image.Rect(0, 0, 12, 12), color.Palette{color.Black, color.White})
		m.SetColorIndex(i, i, 1)
		g.Image, g.Delay = append(g.Image, m), append(g.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A comment's GIF goes up byte for byte, and the comment names it (#1395).
func TestCommentWithPictures(t *testing.T) {
	raw := movingGIF(t)
	reply, posts := "http://i0.hdslb.com/bfs/new_dyn/a.gif", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/dynamic/feed/draw/upload_bfs":
			if ck, err := r.Cookie("SESSDATA"); err != nil || ck.Value != "s" {
				t.Errorf("upload without the session: %v", err)
			}
			f, h, err := r.FormFile("file_up")
			if err != nil {
				t.Error(err)
				return
			}
			got, _ := io.ReadAll(f)
			if !bytes.Equal(got, raw) || h.Header.Get("Content-Type") != "image/gif" || h.Filename != "image.gif" {
				t.Errorf("uploaded %d bytes of %s as %s, want the GIF's own %d", len(got), h.Header.Get("Content-Type"), h.Filename, len(raw))
			}
			if r.FormValue("biz") != "new_dyn" || r.FormValue("category") != "daily" || r.FormValue("csrf") != "j" {
				t.Errorf("upload form = %v", r.Form)
			}
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"image_url": reply, "image_width": 12, "image_height": 12, "img_size": 0.5}})
		case "/x/v2/reply/add":
			posts++
			want := `[{"img_src":"http://i0.hdslb.com/bfs/new_dyn/a.gif","img_width":12,"img_height":12,"img_size":0.5}]`
			if r.PostFormValue("pictures") != want || r.PostFormValue("type") != "1" || r.PostFormValue("oid") != "100" ||
				r.PostFormValue("message") != "" || r.PostFormValue("root") != "" || r.PostFormValue("csrf") != "j" {
				t.Errorf("comment form = %v", r.PostForm)
			}
			w.Write([]byte(`{"code":0,"data":{"rpid":9}}`))
		}
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if _, err := c.UploadCommentPicture(t.Context(), raw, "gif"); err == nil {
		t.Fatal("uploaded signed out")
	}
	c.SetSession(Session{SESSDATA: "s", BiliJCT: "j", DedeUserID: "77"})
	pic, err := c.UploadCommentPicture(t.Context(), raw, "gif")
	if err != nil {
		t.Fatal(err)
	}
	cm, err := c.PostCommentWithPictures(t.Context(), 1, 100, "", []CommentPicture{pic})
	if err != nil || cm.RPID != 9 || len(cm.Pictures) != 1 || posts != 1 {
		t.Fatalf("comment = %+v, %v", cm, err)
	}

	reply = "http://i0.hdslb.com/bfs/new_dyn/a.jpg"
	if _, err := c.UploadCommentPicture(t.Context(), raw, "gif"); !errors.Is(err, ErrGIFMadeStill) {
		t.Fatalf("a GIF kept as a still: %v", err)
	}
}

func TestThumbURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://i0.hdslb.com/bfs/new_dyn/a.gif":  "https://i0.hdslb.com/bfs/new_dyn/a.gif@300w_300h_1c.webp",
		"https://i0.hdslb.com/bfs/new_dyn/a.png": "https://i0.hdslb.com/bfs/new_dyn/a.png@300w_300h_1c.jpg",
		"https://example.com/a.gif":              "https://example.com/a.gif",
	} {
		if got := ThumbURL(in, 300, 300); got != want {
			t.Errorf("ThumbURL(%s) = %s", in, got)
		}
	}
}
