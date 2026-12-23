// Package wirepb decodes the Protobuf body of POST /aweme/v2/feed/.
//
// Field numbers come from the Wire ProtoAdapters of Douyin 41.6.1
// (FeedItemList = X.1Jir, Aweme = X.0gs7). Unknown fields are skipped.
package wirepb

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

var errMalformed = errors.New("wirepb: malformed message")

type field struct {
	num uint64
	v   uint64 // varint value, or the bits of a 64-bit one
	raw []byte // length-delimited payload
}

func (f field) str() string  { return string(f.raw) }
func (f field) i32() int32   { return int32(f.v) }
func (f field) i64() int64   { return int64(f.v) }
func (f field) f64() float64 { return math.Float64frombits(f.v) }

// walk calls fn for each varint, 64-bit and length-delimited field of msg.
func walk(msg []byte, fn func(field) error) error {
	for len(msg) > 0 {
		tag, n := binary.Uvarint(msg)
		if n <= 0 || tag>>3 == 0 {
			return errMalformed
		}
		msg = msg[n:]
		f := field{num: tag >> 3}
		switch tag & 7 {
		case 0:
			if f.v, n = binary.Uvarint(msg); n <= 0 {
				return errMalformed
			}
			msg = msg[n:]
		case 2:
			size, n := binary.Uvarint(msg)
			if n <= 0 || size > uint64(len(msg)-n) {
				return errMalformed
			}
			f.raw = msg[n : n+int(size)]
			msg = msg[n+int(size):]
		case 1:
			if len(msg) < 8 {
				return errMalformed
			}
			f.v = binary.LittleEndian.Uint64(msg)
			msg = msg[8:]
		case 5:
			if len(msg) < 4 {
				return errMalformed
			}
			msg = msg[4:]
			continue // no 32-bit field is used
		default:
			return errMalformed
		}
		if err := fn(f); err != nil {
			return err
		}
	}
	return nil
}

// DecodeFeedResponse decodes a FeedItemList message.
func DecodeFeedResponse(data []byte) (*FeedResponse, error) {
	out := &FeedResponse{}
	err := walk(data, func(f field) error {
		switch f.num {
		case 1:
			out.StatusCode = f.i32()
		case 2:
			out.MinCursor = f.i64()
		case 3:
			out.MaxCursor = f.i64()
		case 4:
			out.HasMore = f.v != 0
		case 5:
			var a Aweme
			if err := a.decode(f.raw); err != nil {
				return fmt.Errorf("aweme %d: %w", len(out.Items), err)
			}
			out.Items = append(out.Items, a)
		case 6:
			out.RequestID = f.str()
		case 10:
			return walk(f.raw, func(f field) error {
				if f.num == 2 {
					out.ImprID = f.str()
				}
				return nil
			})
		case 14:
			out.StatusMsg = f.str()
		case 17:
			out.EnableReRank = f.v != 0
		case 24:
			out.SatiParamForPitaya = f.str()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (a *Aweme) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			a.ID = f.str()
		case 2:
			a.Desc = f.str()
		case 3:
			a.CreateTime = f.i64()
		case 4:
			return a.Author.decode(f.raw)
		case 5:
			a.Music = &Music{}
			return a.Music.decode(f.raw)
		case 7:
			a.Video = &Video{}
			return a.Video.decode(f.raw)
		case 9:
			a.UserDigged = f.i32()
		case 10:
			return a.Stats.decode(f.raw)
		case 14:
			var t TextExtra
			if err := t.decode(f.raw); err != nil {
				return err
			}
			a.TextExtras = append(a.TextExtras, t)
		case 27:
			a.IsAd = f.v != 0
		case 29:
			a.Duration = f.i32()
		case 30:
			a.AwemeType = f.i32()
		case 54:
			a.CollectStatus = f.i32()
		case 113:
			a.Mix = &MixInfo{}
			return a.Mix.decode(f.raw)
		case 126:
			a.LiveRoom = &LiveRoom{}
			return a.LiveRoom.decode(f.raw)
		case 180:
			var p Photo
			if err := p.decode(f.raw); err != nil {
				return err
			}
			a.Images = append(a.Images, p)
		case 196:
			a.Series = &SeriesInfo{}
			return a.Series.decode(f.raw)
		case 258:
			var c Chapter
			if err := walk(f.raw, func(f field) error {
				switch f.num {
				case 2:
					c.Desc = f.str()
				case 3:
					c.Timestamp = f.i64()
				}
				return nil
			}); err != nil {
				return err
			}
			a.Chapters = append(a.Chapters, c)
		case 282:
			return walk(f.raw, func(f field) error {
				if f.num != 3 {
					return nil
				}
				var c CoCreator
				if err := c.decode(f.raw); err != nil {
					return err
				}
				a.CoCreators = append(a.CoCreators, c)
				return nil
			})
		}
		return nil
	})
}

func (u *User) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			u.UID = f.str()
		case 2:
			u.ShortID = f.str()
		case 3:
			u.Nickname = f.str()
		case 5:
			u.Signature = f.str()
		case 7:
			var a URLAddr
			err := a.decode(f.raw)
			u.AvatarURLs = a.URLs
			return err
		case 12:
			u.FollowStatus = f.i32()
		case 26:
			u.UniqueID = f.str()
		case 191:
			u.SecUID = f.str()
		}
		return nil
	})
}

func (a *URLAddr) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			a.URI = f.str()
		case 2:
			a.URLs = append(a.URLs, f.str())
		case 3:
			a.Width = f.i32()
		case 4:
			a.Height = f.i32()
		case 6:
			a.DataSize = f.i64()
		}
		return nil
	})
}

func (v *Video) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			return v.PlayAddr.decode(f.raw)
		case 2:
			return v.Cover.decode(f.raw)
		case 3:
			v.Height = f.i32()
		case 4:
			v.Width = f.i32()
		case 5:
			return v.DynamicCover.decode(f.raw)
		case 6:
			return v.OriginCover.decode(f.raw)
		case 11:
			var r BitRate
			if err := r.decode(f.raw); err != nil {
				return err
			}
			v.BitRates = append(v.BitRates, r)
		case 13:
			v.Duration = f.i32()
		case 29:
			var t BigThumb
			if err := t.decode(f.raw); err != nil {
				return err
			}
			v.BigThumbs = append(v.BigThumbs, t)
		case 30:
			v.Meta = f.str()
		}
		return nil
	})
}

// decode reads a big_thumbs entry. Its numbers were matched against a feed
// page of 2026-12-23: 99 frames of 240x136 for a 297 s video, 3.003 s apart on
// 4 sheets of 1200x680. Rows and columns were both 5 there, so which of 6 and 7
// is which follows the JSON's order (img_x_len, img_y_len).
func (t *BigThumb) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			t.Count = f.i32()
		case 4:
			t.Width = f.i32()
		case 5:
			t.Height = f.i32()
		case 6:
			t.Cols = f.i32()
		case 7:
			t.Rows = f.i32()
		case 9:
			t.Interval = f.f64()
		case 12:
			t.URLs = append(t.URLs, f.str())
		}
		return nil
	})
}

func (r *BitRate) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			r.GearName = f.str()
		case 2:
			r.Quality = f.i32()
		case 3:
			r.BitRate = f.i32()
		case 4:
			return r.PlayAddr.decode(f.raw)
		case 5, 7: // is_h265, is_bytevc1: both mean HEVC
			r.IsH265 |= f.i32()
		case 13:
			r.Format = f.str()
		}
		return nil
	})
}

func (p *Photo) decode(b []byte) error {
	var clean []string
	err := walk(b, func(f field) error {
		switch f.num {
		case 2:
			p.URLs = append(p.URLs, f.str())
		case 3:
			p.DownloadURLs = append(p.DownloadURLs, f.str())
		case 5:
			p.Height = f.i32()
		case 6:
			p.Width = f.i32()
		case 8:
			p.LiveVideo = &Video{}
			return p.LiveVideo.decode(f.raw)
		case 23: // watermark_free_download_url_list
			clean = append(clean, f.str())
		}
		return nil
	})
	if len(clean) > 0 {
		p.DownloadURLs = clean
	}
	return err
}

func (m *Music) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			m.ID = f.i64()
		case 3:
			m.Title = f.str()
		case 4:
			m.Author = f.str()
		case 10:
			var a URLAddr
			err := a.decode(f.raw)
			m.PlayURLs = a.URLs
			return err
		case 15:
			m.Duration = f.i32()
		}
		return nil
	})
}

func (s *Statistics) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 2:
			s.CommentCount = f.i64()
		case 3:
			s.DiggCount = f.i64()
		case 5:
			s.PlayCount = f.i64()
		case 6:
			s.ShareCount = f.i64()
		case 11:
			s.CollectCount = f.i64()
		}
		return nil
	})
}

func (m *MixInfo) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			m.MixID = f.str()
		case 2:
			m.MixName = f.str()
		case 6:
			return walk(f.raw, func(f field) error {
				switch f.num {
				case 3:
					m.Episode = f.i64()
				case 4:
					m.UpdatedTo = f.i64()
				}
				return nil
			})
		}
		return nil
	})
}

func (s *SeriesInfo) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			s.SeriesID = f.str()
		case 2:
			s.Name = f.str()
		case 6:
			return walk(f.raw, func(f field) error {
				switch f.num {
				case 3:
					s.Episode = f.i64()
				case 4:
					s.UpdatedTo = f.i64()
				}
				return nil
			})
		}
		return nil
	})
}

func (r *LiveRoom) decode(b []byte) error {
	return walk(b, func(f field) error {
		if f.num != 8 {
			return nil
		}
		r.RawData = f.str()
		var room struct {
			ID json.Number `json:"id"`
		}
		if json.Unmarshal(f.raw, &room) == nil {
			r.RoomID, _ = room.ID.Int64()
		}
		return nil
	})
}

func (c *CoCreator) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			c.UID = f.str()
		case 2:
			c.SecUID = f.str()
		case 3:
			c.Nickname = f.str()
		case 4:
			var a URLAddr
			err := a.decode(f.raw)
			c.AvatarURLs = a.URLs
			return err
		case 6:
			c.RoleTitle = f.str()
		case 9:
			c.FollowStatus = f.i32()
		}
		return nil
	})
}

func (t *TextExtra) decode(b []byte) error {
	return walk(b, func(f field) error {
		switch f.num {
		case 1:
			t.Start = f.i32()
		case 2:
			t.End = f.i32()
		case 3:
			t.UserID = f.str()
		case 4:
			t.Type = f.i32()
		case 5:
			t.Hashtag = f.str()
		case 9:
			t.SecUID = f.str()
		}
		return nil
	})
}
