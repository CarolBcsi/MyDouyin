package sign

import (
	"encoding/binary"
	"math/bits"
)

// sm3Sum is the SM3 hash (GB/T 32905-2016).
func sm3Sum(msg []byte) [32]byte {
	h := [8]uint32{0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600, 0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e}
	buf := append(append([]byte{}, msg...), 0x80)
	for len(buf)%64 != 56 {
		buf = append(buf, 0)
	}
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(msg))*8)

	p0 := func(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 9) ^ bits.RotateLeft32(x, 17) }
	p1 := func(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 15) ^ bits.RotateLeft32(x, 23) }
	for ; len(buf) > 0; buf = buf[64:] {
		var w [68]uint32
		for i := range 16 {
			w[i] = binary.BigEndian.Uint32(buf[i*4:])
		}
		for j := 16; j < 68; j++ {
			w[j] = p1(w[j-16]^w[j-9]^bits.RotateLeft32(w[j-3], 15)) ^ bits.RotateLeft32(w[j-13], 7) ^ w[j-6]
		}
		v := h
		for j := range 64 {
			t := uint32(0x79cc4519)
			ff, gg := v[0]^v[1]^v[2], v[4]^v[5]^v[6]
			if j >= 16 {
				t = 0x7a879d8a
				ff = v[0]&v[1] | v[0]&v[2] | v[1]&v[2]
				gg = v[4]&v[5] | ^v[4]&v[6]
			}
			ss1 := bits.RotateLeft32(bits.RotateLeft32(v[0], 12)+v[4]+bits.RotateLeft32(t, j%32), 7)
			ss2 := ss1 ^ bits.RotateLeft32(v[0], 12)
			tt1 := ff + v[3] + ss2 + (w[j] ^ w[j+4])
			tt2 := gg + v[7] + ss1 + w[j]
			v = [8]uint32{tt1, v[0], bits.RotateLeft32(v[1], 9), v[2], p0(tt2), v[4], bits.RotateLeft32(v[5], 19), v[6]}
		}
		for i := range h {
			h[i] ^= v[i]
		}
	}
	var out [32]byte
	for i, x := range h {
		binary.BigEndian.PutUint32(out[i*4:], x)
	}
	return out
}
