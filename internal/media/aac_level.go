package media

// aacBits reads n bits of b from bit at, n at most 32; ok is false past the
// end.
func aacBits(b []byte, at, n int) (v uint32, ok bool) {
	if at < 0 || at+n > 8*len(b) {
		return 0, false
	}
	for i := at; i < at+n; i++ {
		v = v<<1 | uint32(b[i/8]>>(7-i%8)&1)
	}
	return v, true
}

// aacDynamicRange is EXT_DYNAMIC_RANGE, the type of the ID_FIL that holds a
// dynamic_range_info.
const aacDynamicRange = 0xb

// aacReferenceLevel reads the dynamic_range_info at bit at, after its type,
// and returns its program reference level, -1 for none, and its length.
func aacReferenceLevel(b []byte, at int) (level, n int) {
	from := at
	flag := func() bool {
		v, _ := aacBits(b, at, 1)
		at++
		return v == 1
	}
	if flag() { // pce_tag_present
		at += 8
	}
	if flag() { // excluded_chns_present
		for more := true; more; {
			at += 7
			more = at < 8*len(b) && flag()
		}
	}
	bands := 1
	if flag() { // drc_bands_present
		v, _ := aacBits(b, at, 4)
		bands += int(v)
		at += 8 + 8*bands
	}
	level = -1
	if flag() { // prog_ref_level_present
		v, _ := aacBits(b, at, 7)
		level = int(v)
		at += 8
	}
	return level, at + 8*bands - from
}

// aacLevelAt finds the dynamic range element of an AAC frame, among the
// elements that start it or those that end it, where encoders put it, and
// returns the bit its extension type is at and its program reference level;
// -1, -1 for none. The spectrum is not parsed, so the end of a frame in some
// hundreds without the element looks as if it had one.
func aacLevelAt(b []byte) (at, level int) {
	for at := 0; ; {
		n, head := 0, 7
		if v, ok := aacBits(b, at, 7); !ok || v>>4 != 6 { // ID_FIL
			break
		} else if n = int(v & 15); n == 15 {
			esc, _ := aacBits(b, at+7, 8)
			n, head = 14+int(esc), 15
		}
		if v, ok := aacBits(b, at+head, 4); ok && v == aacDynamicRange && n > 0 {
			if l, size := aacReferenceLevel(b, at+head+4); size == 8*n-4 {
				return at + head, l
			}
		}
		at += head + 8*n
	}
	end := 8 * len(b)
	for end > 0 && b[(end-1)/8]>>(7-(end-1)%8)&1 == 0 {
		end--
	}
	if v, ok := aacBits(b, end-3, 3); !ok || v != 7 { // ID_END
		return -1, -1
	}
	return aacLevelBefore(b, end-3, 3)
}

// aacLevelBefore looks for it in the up to depth ID_FIL that end at bit end.
func aacLevelBefore(b []byte, end, depth int) (at, level int) {
	for n := 1; n <= 269 && depth > 0; n++ { // the bytes it holds
		head, count := 7, uint32(n)
		if n >= 15 {
			head, count = 15, 15
		}
		id := end - 8*n - head
		if v, ok := aacBits(b, id, 7); !ok {
			break
		} else if v != 6<<4|count {
			continue
		}
		if n >= 15 {
			if v, _ := aacBits(b, id+7, 8); int(v) != n-14 {
				continue
			}
		}
		switch v, _ := aacBits(b, id+head, 4); v {
		case aacDynamicRange:
			if l, size := aacReferenceLevel(b, id+head+4); size == 8*n-4 {
				return id + head, l
			}
		case 0, 1, 13, 14: // padding, SBR
			if at, level := aacLevelBefore(b, id, depth-1); at >= 0 {
				return at, level
			}
		}
	}
	return -1, -1
}

// dropAACReferenceLevel takes the program reference level out of a segment's
// AAC, in place: its elements become padding of the same length. Windows'
// decoder turns the sound to -16 dBFS by it, as much as 16 dB down, where
// browsers' and Apple's play it as it is, so a room whose encoder tells one was
// quiet in the app alone (#1289). One that few frames have is a spectrum that
// looks like it (aacLevelAt), and stays.
func dropAACReferenceLevel(frames []fMP4Sample) {
	var at []int
	for _, f := range frames {
		i, level := aacLevelAt(f.Data)
		if level < 0 {
			i = -1
		}
		at = append(at, i)
	}
	found := 0
	for _, i := range at {
		if i >= 0 {
			found++
		}
	}
	if found < 3 || 2*found < len(frames) {
		return
	}
	for n, i := range at {
		if i < 0 {
			continue
		}
		for bit := i; bit < i+4; bit++ { // EXT_FILL
			frames[n].Data[bit/8] &^= 0x80 >> (bit % 8)
		}
	}
}
