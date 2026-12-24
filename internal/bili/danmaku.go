package bili

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	errProtoTruncated = errors.New("bili: protobuf truncated")
	errProtoWireType  = errors.New("bili: unsupported protobuf wire type")
)

type protoReader struct {
	buf []byte
	pos int
}

func (r *protoReader) eof() bool { return r.pos >= len(r.buf) }

func (r *protoReader) readVarint() (uint64, error) {
	if r.pos >= len(r.buf) {
		return 0, errProtoTruncated
	}
	v, n := binary.Uvarint(r.buf[r.pos:])
	if n <= 0 {
		return 0, errProtoTruncated
	}
	r.pos += n
	return v, nil
}

func (r *protoReader) readTag() (field int, wire int, ok bool, err error) {
	if r.eof() {
		return 0, 0, false, nil
	}
	tag, err := r.readVarint()
	if err != nil {
		return 0, 0, false, err
	}
	return int(tag >> 3), int(tag & 0x7), true, nil
}

func (r *protoReader) readBytes() ([]byte, error) {
	n, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(r.buf)-r.pos) {
		return nil, errProtoTruncated
	}
	end := r.pos + int(n)
	s := r.buf[r.pos:end]
	r.pos = end
	return s, nil
}

func (r *protoReader) skip(wire int) error {
	switch wire {
	case 0:
		_, err := r.readVarint()
		return err
	case 1:
		if len(r.buf)-r.pos < 8 {
			return errProtoTruncated
		}
		r.pos += 8
		return nil
	case 2:
		_, err := r.readBytes()
		return err
	case 5:
		if len(r.buf)-r.pos < 4 {
			return errProtoTruncated
		}
		r.pos += 4
		return nil
	default:
		return errProtoWireType
	}
}

// ParseDanmakuSeg decodes a Bilibili DmSegMobileReply protobuf binary from
// /x/v2/dm/web/seg.so without external protobuf dependencies.
//
// Wire layout:
//
//	message DmSegMobileReply { repeated DanmakuElem elems = 1; }
//	message DanmakuElem {
//	  int64  id       = 1;
//	  int32  progress = 2; // milliseconds
//	  int32  mode     = 3;
//	  int32  fontsize = 4;
//	  uint32 color    = 5; // 0xRRGGBB
//	  string midHash  = 6;
//	  string content  = 7;
//	  int64  ctime    = 8;
//	  int32  weight   = 9;
//	}
func ParseDanmakuSeg(data []byte, limit int) []Danmaku {
	items, _ := parseDanmakuSeg(data, limit)
	return items
}

func parseDanmakuSeg(data []byte, limit int) ([]Danmaku, error) {
	var out []Danmaku
	r := protoReader{buf: data}
	for !r.eof() {
		field, wire, ok, err := r.readTag()
		if err != nil {
			return out, err
		}
		if !ok || field == 0 || (field == 1 && wire != 2) {
			return out, errProtoWireType
		}
		if field == 1 {
			if limit > 0 && len(out) >= limit {
				break
			}
			raw, err := r.readBytes()
			if err != nil {
				return out, err
			}
			if dm, ok := parseDanmakuElem(raw); ok {
				out = append(out, dm)
			}
		} else if err := r.skip(wire); err != nil {
			return out, err
		}
	}
	return out, nil
}

func parseDanmakuElem(raw []byte) (Danmaku, bool) {
	dm := Danmaku{
		Mode:  1,
		Color: 0xFFFFFF,
	}
	r := protoReader{buf: raw}
	for !r.eof() {
		field, wire, ok, err := r.readTag()
		if err != nil || !ok {
			break
		}
		switch field {
		case 1: // id
			if wire == 0 {
				if v, err := r.readVarint(); err == nil {
					dm.ID = int64(v)
				} else {
					return Danmaku{}, false
				}
			} else if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		case 2: // progress (ms)
			if wire == 0 {
				if v, err := r.readVarint(); err == nil {
					ms := int32(v)
					if ms < 0 {
						ms = 0
					}
					dm.At = time.Duration(ms) * time.Millisecond
				} else {
					return Danmaku{}, false
				}
			} else if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		case 3: // mode
			if wire == 0 {
				if v, err := r.readVarint(); err == nil {
					dm.Mode = int(int32(v))
				} else {
					return Danmaku{}, false
				}
			} else if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		case 5: // color
			if wire == 0 {
				if v, err := r.readVarint(); err == nil {
					dm.Color = uint32(v)
				} else {
					return Danmaku{}, false
				}
			} else if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		case 7: // content
			if wire == 2 {
				if b, err := r.readBytes(); err == nil {
					dm.Text = string(b)
				} else {
					return Danmaku{}, false
				}
			} else if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		default:
			if err := r.skip(wire); err != nil {
				return Danmaku{}, false
			}
		}
	}
	return normalizeDanmaku(dm)
}

// normalizeDanmaku filters unsupported/scripted modes (8=code, 9=BAS), extracts
// human text from mode-7 advanced JSON arrays, strips newlines/control chars,
// and normalizes colors so every returned Danmaku renders cleanly on screen.
func normalizeDanmaku(dm Danmaku) (Danmaku, bool) {
	if dm.At < 0 {
		dm.At = 0
	}
	switch dm.Mode {
	case 1, 2, 3, 6:
		dm.Mode = 1
	case 4, 5:
		// 4 = bottom pinned, 5 = top pinned
	case 7:
		text, ok := extractMode7DanmakuText(dm.Text)
		if !ok {
			return Danmaku{}, false
		}
		dm.Mode = 1
		dm.Text = text
	default:
		// Drop mode 8 (scripted code), mode 9 (BAS structured animation), and unknown modes.
		return Danmaku{}, false
	}

	dm.Text = sanitizeDanmakuText(dm.Text)
	if dm.Text == "" {
		return Danmaku{}, false
	}
	// Normalize black (0x000000) and out-of-range values (e.g. 255255255) to white.
	if dm.Color == 0 || dm.Color > 0xFFFFFF {
		dm.Color = 0xFFFFFF
	}
	return dm, true
}

// extractMode7DanmakuText parses Bilibili mode-7 advanced positioned danmaku
// JSON arrays: [x, y, alpha, duration, "text", ...]. Returns the cleaned text
// from element [4], or false when the payload is not a valid text array.
func extractMode7DanmakuText(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "[") {
		return "", false
	}
	var elems []json.RawMessage
	if err := json.Unmarshal([]byte(s), &elems); err != nil || len(elems) < 5 {
		return "", false
	}
	var text string
	if err := json.Unmarshal(elems[4], &text); err != nil {
		return "", false
	}
	// Bilibili mode-7 arrays sometimes encode line breaks as literal "/n".
	text = strings.ReplaceAll(text, "/n", " ")
	text = sanitizeDanmakuText(text)
	if text == "" {
		return "", false
	}
	return text, true
}

// sanitizeDanmakuText collapses newlines/tabs into single spaces, strips ASCII
// control bytes and Unicode bidi-override characters, and trims whitespace.
func sanitizeDanmakuText(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	prevSpace := true
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		switch {
		case r == '\r' || r == '\n' || r == '\t' || r == '\v' || r == '\f':
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		case r < 0x20 || r == 0x7F:
			continue
		case isUnsafeDanmakuFormatRune(r):
			continue
		case unicode.IsSpace(r):
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func isUnsafeDanmakuFormatRune(r rune) bool {
	switch {
	case r == '\uFEFF': // BOM
		return true
	case r == '\u200E' || r == '\u200F': // LRM / RLM
		return true
	case r >= '\u202A' && r <= '\u202E': // LRE, RLE, PDF, LRO, RLO
		return true
	case r >= '\u2066' && r <= '\u2069': // LRI, RLI, FSI, PDI
		return true
	}
	return false
}

// ParseDanmakuXML decodes Bilibili's XML danmaku fallback (/x/v1/dm/list.so),
// transparently decompressing raw deflate, zlib, or gzip payloads.
//
// Format: <d p="sec,mode,fontsize,color,ctime,pool,midHash,dmid,...">text</d>
func ParseDanmakuXML(raw []byte, limit int) []Danmaku {
	items, _ := parseDanmakuXML(decompressDanmakuBody(raw, ""), limit)
	return items
}

func parseDanmakuXML(xmlBytes []byte, limit int) ([]Danmaku, error) {
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	dec.Strict = false
	var out []Danmaku
	var seenList bool
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			if !seenList {
				return out, errors.New("bili: missing danmaku XML list")
			}
			break
		}
		if err != nil {
			return out, err
		}
		se, ok := tok.(xml.StartElement)
		if ok && se.Name.Local == "i" {
			seenList = true
		}
		if !ok || se.Name.Local != "d" {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		var pAttr string
		for _, a := range se.Attr {
			if a.Name.Local == "p" {
				pAttr = a.Value
				break
			}
		}
		var content string
		if err := dec.DecodeElement(&content, &se); err != nil {
			return out, err
		}
		if dm, ok := parseDanmakuXMLElem(pAttr, content); ok {
			out = append(out, dm)
		}
	}
	return out, nil
}

func parseDanmakuXMLElem(pAttr, content string) (Danmaku, bool) {
	parts := strings.Split(pAttr, ",")
	if len(parts) < 4 {
		return Danmaku{}, false
	}
	sec, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return Danmaku{}, false
	}
	if sec < 0 {
		sec = 0
	}
	mode, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return Danmaku{}, false
	}
	col64, _ := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
	var id int64
	if len(parts) >= 8 {
		id, _ = strconv.ParseInt(strings.TrimSpace(parts[7]), 10, 64)
	}
	return normalizeDanmaku(Danmaku{
		ID:    id,
		At:    time.Duration(math.Round(sec * float64(time.Second))),
		Mode:  mode,
		Color: uint32(col64),
		Text:  content,
	})
}

// decompressDanmakuBody decompresses gzip, zlib, or raw deflate payloads when
// indicated by Content-Encoding or magic bytes, returning body unchanged if
// already uncompressed.
func decompressDanmakuBody(body []byte, contentEncoding string) []byte {
	if len(body) == 0 {
		return body
	}
	enc := strings.ToLower(strings.TrimSpace(contentEncoding))
	tryGzip := func(b []byte) ([]byte, bool) {
		gr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, false
		}
		defer gr.Close()
		out, err := io.ReadAll(io.LimitReader(gr, maxSegBodyBytes))
		if err != nil || len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	tryZlib := func(b []byte) ([]byte, bool) {
		zr, err := zlib.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, false
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, maxSegBodyBytes))
		if err != nil || len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	tryFlate := func(b []byte) ([]byte, bool) {
		fr := flate.NewReader(bytes.NewReader(b))
		defer fr.Close()
		out, err := io.ReadAll(io.LimitReader(fr, maxSegBodyBytes))
		if err != nil || len(out) == 0 {
			return nil, false
		}
		return out, true
	}

	switch enc {
	case "gzip":
		if out, ok := tryGzip(body); ok {
			return out
		}
	case "deflate":
		if out, ok := tryZlib(body); ok {
			return out
		}
		if out, ok := tryFlate(body); ok {
			return out
		}
	}

	// Sniff magic bytes when Content-Encoding is omitted (e.g. /x/v1/dm/list.so).
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		if out, ok := tryGzip(body); ok {
			return out
		}
	}
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
		return body
	}
	if enc == "" {
		// Only auto-try zlib/raw-deflate if the payload isn't already valid XML or JSON.
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 && trimmed[0] != '{' && trimmed[0] != '<' {
			if out, ok := tryZlib(body); ok && bytes.HasPrefix(bytes.TrimSpace(out), []byte("<")) {
				return out
			}
			if out, ok := tryFlate(body); ok && bytes.HasPrefix(bytes.TrimSpace(out), []byte("<")) {
				return out
			}
		}
	}
	return body
}

// detectDanmakuBodyError returns a non-nil error if a seg.so response body is
// actually a Bilibili JSON error envelope (e.g. {"code":-352,...}) or an HTML
// risk-control page instead of protobuf bytes.
func detectDanmakuBodyError(body []byte) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' {
		var env apiEnvelope
		if json.Unmarshal(trimmed, &env) == nil {
			if env.Code == 0 && isVoucherChallenge(env.Data) {
				return &apiError{Code: riskCodeBlocked, Voucher: true}
			}
			if env.Code == 0 {
				return errors.New("bili: unexpected JSON instead of danmaku")
			}
			return &apiError{Code: env.Code, Message: env.errText()}
		}
	}
	if bytes.HasPrefix(trimmed, []byte("<!")) || bytes.HasPrefix(bytes.ToLower(trimmed), []byte("<html")) {
		return &apiError{Code: riskCodeBlocked, Message: "返回了验证页面"}
	}
	return nil
}
