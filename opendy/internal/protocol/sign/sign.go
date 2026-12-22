package sign

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math/bits"
	"net/url"
	"strconv"
	"strings"
)

const (
	appID     = "1128"
	licenseID = "1611921764"
)

// EncodeQuery percent-encodes pairs, keeping their order.
func EncodeQuery(pairs [][2]string) string {
	var b strings.Builder
	for i, kv := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(kv[0]))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(kv[1]))
	}
	return b.String()
}

// SignGET signs a request without a body.
func SignGET(pairs [][2]string, nowMillis int64, opts Options) SignedRequest {
	return signRequest(pairs, nowMillis, opts, nil, false)
}

// SignPOST signs a request with body, which may be empty.
func SignPOST(pairs [][2]string, nowMillis int64, opts Options, body []byte) SignedRequest {
	return signRequest(pairs, nowMillis, opts, body, true)
}

func signRequest(pairs [][2]string, nowMillis int64, opts Options, body []byte, post bool) SignedRequest {
	query := EncodeQuery(pairs)
	ts := uint32(nowMillis / 1000)
	headers := map[string]string{
		"X-Khronos": strconv.FormatUint(uint64(ts), 10),
		"X-Gorgon":  Gorgon(query, body, opts.Cookie, ts),
		"X-Ladon":   ladon(ts, randomUint32()),
	}
	var stub [16]byte
	if post {
		stub = md5.Sum(body)
		headers["X-SS-STUB"] = strings.ToUpper(hex.EncodeToString(stub[:]))
	}
	headers["X-Argus"] = argus(query, stub, ts, randomUint32(), opts)
	return SignedRequest{Query: query, Headers: headers, Timestamp: ts}
}

func randomUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24
	return binary.LittleEndian.Uint32(b[:])
}

var gorgonKey = [20]byte{
	0xdf, 0x77, 0xb9, 0x40, 0xb9, 0x9b, 0x84, 0x83, 0xd1, 0xb9,
	0xcb, 0xd1, 0xf7, 0xc2, 0xb9, 0x85, 0xc3, 0xd0, 0xfb, 0xc3,
}

// Gorgon returns the X-Gorgon 0404 header.
func Gorgon(query string, body []byte, cookie string, ts uint32) string {
	var d [20]byte
	sum := md5.Sum([]byte(query))
	copy(d[0:4], sum[:])
	if len(body) > 0 {
		sum = md5.Sum(body)
		copy(d[4:8], sum[:])
	}
	if cookie != "" {
		sum = md5.Sum([]byte(cookie))
		copy(d[8:12], sum[:])
	}
	binary.BigEndian.PutUint32(d[16:], ts)
	for i := range d {
		d[i] ^= gorgonKey[i]
	}
	for i := range d {
		swapped := d[i]<<4 | d[i]>>4
		d[i] = bits.Reverse8(swapped^d[(i+1)%len(d)]) ^ 0xff
	}
	return "0404b0d30000" + hex.EncodeToString(d[:])
}

func ladon(ts, nonce uint32) string {
	seed := binary.LittleEndian.AppendUint32(nil, nonce)
	digest := md5.Sum(append(seed[:4:4], appID...))
	key := []byte(hex.EncodeToString(digest[:]))
	word := func(i int) uint64 { return binary.LittleEndian.Uint64(key[i*8:]) }

	var round [34]uint64
	k, pending := word(0), [3]uint64{word(1), word(2), word(3)}
	for i := range round {
		round[i] = k
		x := (bits.RotateLeft64(pending[0], -8) + k) ^ uint64(i)
		pending = [3]uint64{pending[1], pending[2], x}
		k = x ^ bits.RotateLeft64(k, 3)
	}
	data := pkcs7([]byte(strconv.FormatUint(uint64(ts), 10) + "-" + licenseID + "-" + appID))
	for at := 0; at < len(data); at += 16 {
		a, b := binary.LittleEndian.Uint64(data[at:]), binary.LittleEndian.Uint64(data[at+8:])
		for _, rk := range round {
			b = rk ^ (a + bits.RotateLeft64(b, -8))
			a = b ^ bits.RotateLeft64(a, 3)
		}
		binary.LittleEndian.PutUint64(data[at:], a)
		binary.LittleEndian.PutUint64(data[at+8:], b)
	}
	return base64.StdEncoding.EncodeToString(append(seed, data...))
}

var (
	argusSimonKey = unhex("fc78e0a9657a0c748ce51559903ccf03510e51d3cff232d71343e88a321c5304")
	argusAESKey   = unhex("d31e3718288a1027baab59f146a09a9c")
	argusAESIV    = unhex("ea180a0336ed352fcd24e4d50018ae54")
	argusMask     = unhex("f2f7fcfff2f7fcff")
	argusTail     = unhex("eafb2cfe8568519154")
)

// argus returns the X-Argus header of protocol 551 (SDK v04.04.05).
func argus(query string, stub [16]byte, ts, nonce uint32, opts Options) string {
	signedQuery := []byte(query)
	if query == "" {
		signedQuery = make([]byte, 16)
	}
	bodyHash, queryHash := sm3Sum(stub[:]), sm3Sum(signedQuery)

	var counters, device, m message
	counters.varint(1, 1)
	counters.varint(2, 1)
	counters.varint(3, 1)
	counters.varint(7, 0xc792eccc)
	device.bytes(1, []byte(opts.DeviceType))
	device.varint(2, 8196)
	device.varint(4, 0x80e0d800)

	m.varint(1, 1077940818)
	m.varint(2, 2)
	m.varint(3, uint64(nonce))
	m.bytes(4, []byte(appID))
	m.bytes(5, []byte(opts.DeviceID))
	m.bytes(6, []byte(licenseID))
	m.bytes(7, []byte(opts.VersionName))
	m.bytes(8, []byte("v04.04.05-ov-android"))
	m.varint(9, 134744640)
	m.bytes(10, make([]byte, 8))
	m.varint(11, 0)
	m.varint(12, uint64(ts)<<1)
	m.bytes(13, bodyHash[:6])
	m.bytes(14, queryHash[:6])
	m.bytes(15, counters)
	m.bytes(16, []byte(opts.InstallID))
	m.bytes(20, []byte("none"))
	m.varint(21, 738)
	m.bytes(23, device)
	m.varint(25, 2)

	body := pkcs7(m)
	simonEncrypt(body)
	frame := append(append(append([]byte{}, argusMask...), body...), argusTail...)
	for i := len(argusMask); i < len(frame); i++ {
		frame[i] ^= argusMask[i%len(argusMask)]
	}
	for i, j := 0, len(frame)-1; i < j; i, j = i+1, j-1 {
		frame[i], frame[j] = frame[j], frame[i]
	}
	frame = pkcs7(append(frame, 'a', 'o'))
	block, _ := aes.NewCipher(argusAESKey)
	cipher.NewCBCEncrypter(block, argusAESIV).CryptBlocks(frame, frame)
	return base64.StdEncoding.EncodeToString(append([]byte{0xf2, 0x81}, frame...))
}

// simonEncrypt runs Simon-128/256 over data in place, 16 bytes at a time.
func simonEncrypt(data []byte) {
	const z uint64 = 0x3dc94c3a046d678b
	var k [72]uint64
	for i := range 4 {
		k[i] = binary.LittleEndian.Uint64(argusSimonKey[i*8:])
	}
	for i := 4; i < len(k); i++ {
		x := bits.RotateLeft64(k[i-1], -3) ^ k[i-3]
		x ^= bits.RotateLeft64(x, -1)
		k[i] = ^k[i-4] ^ x ^ (z >> uint((i-4)%62) & 1) ^ 3
	}
	for at := 0; at < len(data); at += 16 {
		a, b := binary.LittleEndian.Uint64(data[at:]), binary.LittleEndian.Uint64(data[at+8:])
		for _, rk := range k {
			a, b = b, a^(bits.RotateLeft64(b, 1)&bits.RotateLeft64(b, 8))^bits.RotateLeft64(b, 2)^rk
		}
		binary.LittleEndian.PutUint64(data[at:], a)
		binary.LittleEndian.PutUint64(data[at+8:], b)
	}
}

// message is a Protobuf message under construction.
type message []byte

func (m *message) varint(num, v uint64) {
	*m = binary.AppendUvarint(binary.AppendUvarint(*m, num<<3), v)
}

func (m *message) bytes(num uint64, b []byte) {
	*m = binary.AppendUvarint(binary.AppendUvarint(*m, num<<3|2), uint64(len(b)))
	*m = append(*m, b...)
}

func pkcs7(b []byte) []byte {
	pad := 16 - len(b)%16
	out := append([]byte{}, b...)
	for range pad {
		out = append(out, byte(pad))
	}
	return out
}

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}
