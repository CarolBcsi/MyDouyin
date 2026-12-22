package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"time"
)

// SubtitlePicture is a subtitle drawn as pictures, as a Blu-ray's PGS ones
// are, over a frame W by H that covers the video's picture.
type SubtitlePicture struct {
	Start time.Duration
	W, H  int
	Parts []SubtitlePart
}

// SubtitlePart is one picture of a SubtitlePicture, its top left corner at
// X, Y of the frame.
type SubtitlePart struct {
	X, Y  int
	Image *image.RGBA
}

func (p *SubtitlePicture) bytes() (n int) {
	if p != nil {
		for _, part := range p.Parts {
			n += len(part.Image.Pix)
		}
	}
	return n
}

// pgsMaxPixels bounds what one subtitle may draw, whatever sizes damaged data
// claims: a whole 4K frame, where a line of text takes some 100,000.
const pgsMaxPixels = 4096 * 2160

// pgsMaxShown bounds the objects of a composition, two at most on a disc.
const pgsMaxShown = 16

// PGS segment types, and the state of a composition that needs nothing before
// it: an acquisition point or the start of an epoch.
const (
	pgsPalette      = 0x14
	pgsObjectData   = 0x15
	pgsComposition  = 0x16
	pgsWindow       = 0x17
	pgsRefreshState = 0xC0
	pgsEpochStart   = 0x80
)

type pgsObject struct {
	w, h int
	rle  []byte
	more bool // its data goes on in further segments
}

// pgsPlacement is an object as a composition shows it.
type pgsPlacement struct {
	object uint16
	window byte
	at     image.Point
	crop   image.Rectangle // of the object; empty for the whole
}

// pgsDecoder keeps what the display sets of an epoch define for the later
// ones: palettes, objects and windows.
type pgsDecoder struct {
	w, h     int
	palette  byte
	shown    []pgsPlacement
	palettes map[byte]*[256]color.RGBA
	objects  map[uint16]*pgsObject
	windows  map[byte]image.Rectangle
}

// pgsSegments calls fn with each segment of a display set, up to where the
// data ends or goes wrong.
func pgsSegments(set []byte, fn func(kind byte, body []byte)) {
	for len(set) >= 3 {
		n := int(binary.BigEndian.Uint16(set[1:]))
		if len(set) < 3+n {
			return
		}
		fn(set[0], set[3:3+n])
		set = set[3+n:]
	}
}

// pgsStandsAlone reports whether a display set needs none before it.
func pgsStandsAlone(set []byte) (alone bool) {
	pgsSegments(set, func(kind byte, b []byte) {
		if kind == pgsComposition && len(b) >= 11 {
			alone = b[7]&pgsRefreshState != 0
		}
	})
	return alone
}

// decodePGS draws the last of sets, display sets in order from one that
// stands alone; nil where it shows nothing. Damaged segments are left out.
func decodePGS(sets [][]byte) *SubtitlePicture {
	d := &pgsDecoder{palettes: map[byte]*[256]color.RGBA{}, objects: map[uint16]*pgsObject{}, windows: map[byte]image.Rectangle{}}
	for _, set := range sets {
		pgsSegments(set, d.segment)
	}
	return d.draw()
}

func (d *pgsDecoder) segment(kind byte, b []byte) {
	u16 := func(at int) int { return int(binary.BigEndian.Uint16(b[at:])) }
	switch kind {
	case pgsComposition:
		if len(b) < 11 {
			return
		}
		d.w, d.h, d.palette = u16(0), u16(2), b[9]
		if b[7]&pgsRefreshState == pgsEpochStart {
			clear(d.palettes)
			clear(d.objects)
			clear(d.windows)
		}
		d.shown = nil
		n := min(int(b[10]), pgsMaxShown)
		b = b[11:]
		for ; n > 0 && len(b) >= 8; n-- {
			p := pgsPlacement{object: uint16(u16(0)), window: b[2], at: image.Pt(u16(4), u16(6))}
			size := 8
			if b[3]&0x80 != 0 {
				if size = 16; len(b) < size {
					return
				}
				p.crop = image.Rect(u16(8), u16(10), u16(8)+u16(12), u16(10)+u16(14))
			}
			d.shown = append(d.shown, p)
			b = b[size:]
		}
	case pgsWindow:
		if len(b) == 0 {
			return
		}
		for b = b[1:]; len(b) >= 9; b = b[9:] {
			d.windows[b[0]] = image.Rect(u16(1), u16(3), u16(1)+u16(5), u16(3)+u16(7))
		}
	case pgsPalette:
		if len(b) < 2 {
			return
		}
		pal := d.palettes[b[0]]
		if pal == nil {
			pal = new([256]color.RGBA)
			d.palettes[b[0]] = pal
		}
		for b = b[2:]; len(b) >= 5; b = b[5:] {
			pal[b[0]] = pgsColor(b[1], b[2], b[3], b[4], d.h)
		}
	case pgsObjectData:
		if len(b) < 4 {
			return
		}
		id := uint16(u16(0))
		if b[3]&0x80 == 0 { // the rest of one begun before
			if o := d.objects[id]; o != nil && o.more {
				o.rle, o.more = append(o.rle, b[4:]...), b[3]&0x40 == 0
			}
			return
		}
		if len(b) < 11 {
			delete(d.objects, id)
			return
		}
		o := &pgsObject{w: u16(7), h: u16(9), rle: b[11:], more: b[3]&0x40 == 0}
		if o.more {
			o.rle = bytes.Clone(o.rle) // to append to
		}
		d.objects[id] = o
	}
}

// pgsColor is a palette entry in RGB: limited-range BT.709 for HD, BT.601
// for SD, as the video it lies on.
func pgsColor(y, cr, cb, a byte, frameH int) color.RGBA {
	kr, kb := 0.2126, 0.0722
	if frameH > 0 && frameH < 720 {
		kr, kb = 0.299, 0.114
	}
	l := (float64(y) - 16) / 219
	r := l + 2*(1-kr)*(float64(cr)-128)/224
	bl := l + 2*(1-kb)*(float64(cb)-128)/224
	g := (l - kr*r - kb*bl) / (1 - kr - kb)
	c := func(v float64) byte { return byte(max(0, min(v, 1))*float64(a) + 0.5) } // premultiplied
	return color.RGBA{c(r), c(g), c(bl), a}
}

func (d *pgsDecoder) draw() *SubtitlePicture {
	if d.w <= 0 || d.h <= 0 {
		return nil
	}
	pal := d.palettes[d.palette]
	pic := &SubtitlePicture{W: d.w, H: d.h}
	left := pgsMaxPixels
	for _, p := range d.shown {
		o := d.objects[p.object]
		if o == nil || pal == nil {
			continue
		}
		crop := image.Rect(0, 0, o.w, o.h)
		if !p.crop.Empty() {
			crop = crop.Intersect(p.crop)
		}
		// The window hides what of the object is past it, but one drawn
		// wholly outside is a disc's mistake, which players show.
		move := p.at.Sub(crop.Min)
		clip := image.Rect(0, 0, d.w, d.h)
		if win, ok := d.windows[p.window]; ok && win.Overlaps(crop.Add(move)) {
			clip = clip.Intersect(win)
		}
		crop = crop.Add(move).Intersect(clip).Sub(move)
		if crop.Empty() || crop.Dx()*crop.Dy() > left {
			continue
		}
		left -= crop.Dx() * crop.Dy()
		im := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
		o.draw(im, pal, crop)
		at := crop.Min.Add(move)
		pic.Parts = append(pic.Parts, SubtitlePart{X: at.X, Y: at.Y, Image: im})
	}
	if len(pic.Parts) == 0 {
		return nil
	}
	return pic
}

// draw decodes the runs of o within crop onto im. Data that ends early leaves
// the rest clear.
func (o *pgsObject) draw(im *image.RGBA, pal *[256]color.RGBA, crop image.Rectangle) {
	x, y := 0, 0
	for b := o.rle; len(b) > 0 && y < crop.Max.Y; {
		c, n, used := b[0], 1, 1
		if c == 0 {
			if len(b) < 2 {
				return
			}
			f := b[1]
			used, n = 2, int(f&0x3F)
			if f&0x40 != 0 {
				if len(b) < 3 {
					return
				}
				n, used = n<<8|int(b[2]), 3
			}
			if f&0x80 != 0 {
				if len(b) <= used {
					return
				}
				c = b[used]
				used++
			}
			if f == 0 { // the line ends
				x, y = 0, y+1
				b = b[used:]
				continue
			}
		}
		b = b[used:]
		if px := pal[c]; px.A != 0 && y >= crop.Min.Y {
			row := im.Pix[(y-crop.Min.Y)*im.Stride:]
			for i := max(x, crop.Min.X); i < min(x+n, crop.Max.X); i++ {
				at := (i - crop.Min.X) * 4
				row[at], row[at+1], row[at+2], row[at+3] = px.R, px.G, px.B, px.A
			}
		}
		x = min(x+n, o.w)
	}
}
