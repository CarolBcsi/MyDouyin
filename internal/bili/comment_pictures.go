package bili

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
)

// Pictures of a comment (#1395), as bilibili.com's own comment box sends them
// (bili-comments.js, read 2026-12-23): each goes to upload_bfs, and reply/add
// names them in pictures. The limits are that script's. Its box lets nobody
// choose a GIF, but its uploader has a limit for one, the endpoint takes it
// (pskdje/bilibili-API-collect, docs/dynamic/publish.md), and the comments'
// GIFs lie whole in the folder it uploads to, /bfs/new_dyn.
const (
	MaxCommentPictures     = 9
	MaxCommentPictureBytes = 20 << 20 // a picture must be smaller
	MaxCommentGIFBytes     = 8 << 20  // and a GIF
	MinCommentPictureEdge  = 10
)

// ErrGIFMadeStill is an uploaded GIF that Bilibili kept as a still picture.
var ErrGIFMadeStill = errors.New("B 站把这张 GIF 转成了静态图，评论没有发送")

// CommentPictureService posts comments with pictures. Only a top-level
// comment has them: the site's reply box offers none.
type CommentPictureService interface {
	UploadCommentPicture(ctx context.Context, data []byte, format string) (CommentPicture, error)
	PostCommentWithPictures(ctx context.Context, commentType int, oid int64, message string, pics []CommentPicture) (Comment, error)
}

// UploadCommentPicture uploads data as it is; format is "jpeg", "png" or
// "gif". ctx bounds it, not the client's timeout, which 8 MB may outlast.
func (c *Client) UploadCommentPicture(ctx context.Context, data []byte, format string) (CommentPicture, error) {
	if err := c.requireCSRF(); err != nil {
		return CommentPicture{}, err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="file_up"; filename="image.%s"`, format)}, // not the file's own name
		"Content-Type":        {"image/" + format},
	})
	if err != nil {
		return CommentPicture{}, err
	}
	part.Write(data)
	for _, f := range [][2]string{{"biz", "new_dyn"}, {"category", "daily"}, {"csrf", c.csrfToken()}} {
		mw.WriteField(f[0], f[1])
	}
	mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/x/dynamic/feed/draw/upload_bfs", &body)
	if err != nil {
		return CommentPicture{}, err
	}
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Referer", defaultReferer)
	req.Header.Set("Origin", defaultWebURL)
	req.Header.Set("Cookie", c.cookieHeader(ctx))
	hc := *c.http
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return CommentPicture{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		return CommentPicture{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return CommentPicture{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return CommentPicture{}, fmt.Errorf("解析响应失败：%w", err)
	}
	if env.Code != 0 {
		return CommentPicture{}, &apiError{Code: env.Code, Message: env.errText()}
	}
	var up struct {
		URL    string  `json:"image_url"`
		Width  int     `json:"image_width"`
		Height int     `json:"image_height"`
		Size   float64 `json:"img_size"`
	}
	if err := json.Unmarshal(env.Data, &up); err != nil {
		return CommentPicture{}, fmt.Errorf("解析响应失败：%w", err)
	}
	if up.URL == "" {
		return CommentPicture{}, errors.New("B 站没有返回图片地址")
	}
	if format == "gif" && !IsGIFURL(up.URL) {
		return CommentPicture{}, ErrGIFMadeStill
	}
	return CommentPicture{URL: up.URL, Width: up.Width, Height: up.Height, SizeKB: up.Size}, nil
}

// PostCommentWithPictures publishes a top-level comment with uploaded pics;
// message may be empty.
func (c *Client) PostCommentWithPictures(ctx context.Context, commentType int, oid int64, message string, pics []CommentPicture) (Comment, error) {
	if len(pics) == 0 || len(pics) > MaxCommentPictures {
		return Comment{}, fmt.Errorf("bili: %d comment pictures", len(pics))
	}
	return c.postComment(ctx, commentType, oid, 0, 0, message, pics)
}

// commentPicturesJSON is pics as reply/add takes them.
func commentPicturesJSON(pics []CommentPicture) (string, error) {
	type picture struct {
		Src    string  `json:"img_src"`
		Width  int     `json:"img_width"`
		Height int     `json:"img_height"`
		Size   float64 `json:"img_size"`
	}
	out := make([]picture, len(pics))
	for i, p := range pics {
		out[i] = picture{p.URL, p.Width, p.Height, p.SizeKB}
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// IsGIFURL reports whether raw is the address of a GIF, resized or not.
func IsGIFURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	file, _, _ := strings.Cut(path.Base(u.Path), "@")
	return strings.EqualFold(path.Ext(file), ".gif")
}

// ThumbURL is ResizeImageURL for a picture that may be a GIF, which comes as
// a small animated WebP: the JPEG has only its first frame.
func ThumbURL(raw string, width, height int) string {
	u := ResizeImageURL(raw, width, height)
	if still, ok := strings.CutSuffix(u, ".jpg"); ok && IsGIFURL(raw) {
		return still + ".webp"
	}
	return u
}
