package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const (
	// AVFoundation 要求 STREAMINFO 声明固定块长，4096 也符合 48 kHz 及以下的 FLAC 子集限制。
	flacPCMBlockSamples = 4096
	mkvMaxPCMBlockBytes = 4 << 20
	mkvMaxPCMBlocks     = 1 << 16
)

func (t *mkvTrack) isPCM() bool {
	return t != nil && (t.codecID == "A_PCM/INT/LIT" || t.codecID == "A_PCM/INT/BIG")
}

func (t *mkvTrack) pcmSampleBytes() int64 {
	return int64(t.channels) * int64(t.bitDepth/8)
}

func isSupportedMKVPCM(bitDepth, channels uint16, sampleRate uint32) bool {
	switch bitDepth {
	case 8, 16, 24:
	default:
		return false
	}
	return channels >= 1 && channels <= 8 && sampleRate >= 1 && sampleRate <= 655350
}

func buildDFLA(sampleRate uint32, channels, bitDepth uint16) []byte {
	var body [4 + 34]byte
	// 唯一的元数据块为 STREAMINFO。流式封装时帧字节数、总采样数及 MD5 留空。
	body[0] = 0x80
	body[3] = 34

	si := body[4:]
	binary.BigEndian.PutUint16(si[0:2], flacPCMBlockSamples)
	binary.BigEndian.PutUint16(si[2:4], flacPCMBlockSamples)
	packed := (uint64(sampleRate) << 44) |
		(uint64(channels-1) << 41) |
		(uint64(bitDepth-1) << 36)
	binary.BigEndian.PutUint64(si[10:18], packed)
	return buildMP4FullBox("dfLa", 0, 0, body[:])
}

// 同一分片的压缩帧复用解压器和缓冲区。解压结果只在下一次读取前有效。
type mkvPCMDecoder struct {
	reader io.ReadCloser
	buf    bytes.Buffer
	total  int
}

func (d *mkvPCMDecoder) decode(track *mkvTrack, data []byte) ([]byte, error) {
	if len(track.stripPrefix) > mkvMaxPCMBlockBytes || len(data) > mkvMaxSegBytes-len(track.stripPrefix) {
		return nil, errors.New("media: MKV PCM block too large")
	}
	data = prependStripPrefix(track.stripPrefix, data)
	if track.zlibCompressed {
		src := bytes.NewReader(data)
		var err error
		if d.reader == nil {
			d.reader, err = zlib.NewReader(src)
		} else {
			err = d.reader.(zlib.Resetter).Reset(src, nil)
		}
		if err != nil {
			return nil, err
		}
		d.buf.Reset()
		_, err = d.buf.ReadFrom(io.LimitReader(d.reader, mkvMaxPCMBlockBytes+1))
		d.reader.Close()
		if err != nil {
			return nil, err
		}
		data = d.buf.Bytes()
		if len(data) > mkvMaxPCMBlockBytes {
			return nil, errors.New("media: decompressed MKV PCM block too large")
		}
	}
	d.total += len(data)
	if d.total > mkvMaxSegBytes {
		return nil, errors.New("media: MKV PCM segment too large")
	}
	if len(data) == 0 || int64(len(data))%track.pcmSampleBytes() != 0 {
		return nil, errors.New("media: incomplete MKV PCM sample")
	}
	return data, nil
}

func (p *mkvPlan) pcmBlock(block []byte, clusterTime uint64) mkvAudioSample {
	ticks := int64(clusterTime) + int64(int16(binary.BigEndian.Uint16(block)))
	pts := math.Round(float64(ticks) * float64(p.timestampScale) * float64(p.audio.sampleRate) / 1e9)
	// 固定块 FLAC 帧号最多占 31 位。
	if math.Abs(pts) >= flacPCMBlockSamples*(1<<31) {
		return mkvAudioSample{}
	}
	return mkvAudioSample{ptsSample: int64(pts), lacing: (block[2] >> 1) & 3, data: block[3:]}
}

// 分片从视频关键帧开始。只探读下一片开头，凑齐跨片的一个 FLAC 块。
func (p *mkvPlan) pcmPrefix(ctx context.Context, idx int, probe bool) ([]mkvAudioSample, error) {
	seg := p.segments[idx]
	const initial = 64 << 10
	size := int64(initial)
	if seg.start < int64(len(p.head)) {
		size = min(int64(len(p.head))-seg.start, mkvMaxElementFetch)
	}
	for {
		end := min(seg.start+size, seg.end)
		data, err := fetchMKVRange(ctx, p.client, p.source, p.headers, p.head, seg.start, end)
		if err != nil {
			return nil, err
		}
		var blocks []mkvAudioSample
		enough := false
		walkMKVBlocks(data, func(blk []byte, clusterTime uint64, _, _ bool, _ uint64, _ bool) {
			if enough || len(blocks) >= mkvMaxPCMBlocks {
				return
			}
			num, n, _, ok := readEBMLVINT(blk)
			if !ok || num != p.audio.number || len(blk) < n+3 {
				return
			}
			b := p.pcmBlock(blk[n:], clusterTime)
			blocks = append(blocks, b)
			enough = probe || b.ptsSample-blocks[0].ptsSample >= flacPCMBlockSamples
		})
		if len(blocks) >= mkvMaxPCMBlocks {
			return nil, errors.New("media: too many MKV PCM blocks")
		}
		if enough || end == seg.end {
			return blocks, nil
		}
		if size >= mkvMaxElementFetch {
			return nil, errors.New("media: MKV PCM prefix exceeds probe limit")
		}
		size = min(max(initial, size*4), mkvMaxElementFetch)
	}
}

func (p *mkvPlan) probePCM(ctx context.Context) error {
	blocks, err := p.pcmPrefix(ctx, 0, true)
	if err != nil || len(blocks) == 0 {
		return err
	}
	b := blocks[0]
	frames := splitMKVLacedFrames(b.data, b.lacing)
	if len(frames) == 0 {
		return errors.New("media: invalid MKV PCM lacing")
	}
	var decoder mkvPCMDecoder
	raw, err := decoder.decode(p.audio, frames[0])
	if err != nil {
		return err
	}
	p.pcmOrigin = max(0, b.ptsSample)
	p.pcmPacketSize = int64(len(raw)) / p.audio.pcmSampleBytes()
	return nil
}

// 毫秒时间戳可能将 44.1/48 kHz 的包边界舍入到相邻采样。用首包长度还原等长包的位置。
func (p *mkvPlan) pcmPosition(pts int64) int64 {
	if n := p.pcmPacketSize; n > 0 {
		nearest := p.pcmOrigin + (pts-p.pcmOrigin+n/2)/n*n
		tol := int64(min(p.timestampScale, 1_000_000)) * int64(p.audio.sampleRate) / 1e9
		if delta := nearest - pts; delta >= -tol && delta <= tol {
			return nearest
		}
	}
	return pts
}

type mkvPCMWriter struct {
	track      *mkvTrack
	origin     int64
	start, end int64
	pos        int64
	buf        []byte
	out        []mkvAudioSample
}

func (w *mkvPCMWriter) flush() {
	pts := w.start + int64(len(w.out))*flacPCMBlockSamples
	num := (pts - w.origin) / flacPCMBlockSamples
	t := w.track
	w.out = append(w.out, mkvAudioSample{
		ptsSample: pts,
		samples:   uint32(int64(len(w.buf)) / t.pcmSampleBytes()),
		data:      encodeFLACVerbatimFrame(w.buf, t.codecID == "A_PCM/INT/LIT", t.sampleRate, t.channels, t.bitDepth, uint64(num)),
	})
	w.buf = w.buf[:0]
}

// 只写入本片负责的采样区间。空档和实际采样共用一个块缓冲，避免按时间差分配内存。
func (w *mkvPCMWriter) write(data []byte, count int64) error {
	stride := w.track.pcmSampleBytes()
	count = min(count, w.end-w.pos)
	skip := min(count, max(0, w.start-w.pos))
	w.pos += count
	if w.pos-w.start > mkvMaxSegBytes/stride {
		return errors.New("media: MKV PCM timeline too large")
	}
	if data != nil {
		data = data[skip*stride : count*stride]
	}
	for remaining := int((count - skip) * stride); remaining > 0; {
		n := min(cap(w.buf)-len(w.buf), remaining)
		dst := w.buf[len(w.buf) : len(w.buf)+n]
		switch {
		case data != nil:
			copy(dst, data[:n])
			data = data[n:]
		case w.track.bitDepth == 8:
			for i := range dst {
				dst[i] = 0x80
			}
		default:
			clear(dst)
		}
		w.buf = w.buf[:len(w.buf)+n]
		remaining -= n
		if len(w.buf) == cap(w.buf) {
			w.flush()
		}
	}
	return nil
}

func (w *mkvPCMWriter) writeBlock(b mkvAudioSample, decoder *mkvPCMDecoder) error {
	tol := max(int64(w.track.sampleRate)/500, 4)
	var overlap int64
	if gap := b.ptsSample - w.pos; gap > tol {
		if err := w.write(nil, gap); err != nil {
			return err
		}
	} else if gap < -tol {
		overlap = -gap
	}
	frames := splitMKVLacedFrames(b.data, b.lacing)
	if len(frames) == 0 {
		return errors.New("media: invalid MKV PCM lacing")
	}
	for _, f := range frames {
		if w.pos >= w.end {
			break
		}
		data, err := decoder.decode(w.track, f)
		if err != nil {
			return err
		}
		stride := w.track.pcmSampleBytes()
		n := int64(len(data)) / stride
		trim := min(n, overlap)
		overlap -= trim
		if err := w.write(data[trim*stride:], n-trim); err != nil {
			return err
		}
	}
	return nil
}

// 每片只输出起点位于本片内的 FLAC 帧。后片跳过已由前片编码的开头，允许独立定位和乱序请求。
func (p *mkvPlan) repackMKVPCMToFLAC(ctx context.Context, raw []mkvAudioSample, idx int) ([]mkvAudioSample, error) {
	if len(raw) == 0 && idx+1 >= len(p.segments) {
		return nil, nil
	}
	// 整个分片缺少音频时，用视频索引确定静音区间，下一片的开头仍按同一块边界拼接。
	firstPTS := func(blocks []mkvAudioSample, i int) int64 {
		if len(blocks) > 0 {
			return p.pcmPosition(blocks[0].ptsSample)
		}
		return int64(math.Round(p.segments[i].startSec * float64(p.audio.sampleRate)))
	}
	pos := firstPTS(raw, idx)
	origin := p.pcmOrigin
	if len(p.segments) <= 1 {
		origin = max(0, pos)
	}
	boundary := func(pts int64) int64 {
		n := max(0, pts-origin)
		return origin + (n+flacPCMBlockSamples-1)/flacPCMBlockSamples*flacPCMBlockSamples
	}
	w := mkvPCMWriter{
		track: p.audio, origin: origin, pos: pos,
		start: boundary(pos), end: math.MaxInt64,
		buf: make([]byte, 0, flacPCMBlockSamples*p.audio.pcmSampleBytes()),
	}
	var padEnd bool
	if idx+1 < len(p.segments) {
		next, err := p.pcmPrefix(ctx, idx+1, false)
		if err != nil {
			return nil, err
		}
		w.end = boundary(firstPTS(next, idx+1))
		padEnd = len(next) == 0
		raw = append(raw, next...)
	}
	var decoder mkvPCMDecoder
	for _, b := range raw {
		if w.pos >= w.end {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.ptsSample = p.pcmPosition(b.ptsSample)
		if err := w.writeBlock(b, &decoder); err != nil {
			return nil, err
		}
	}
	if padEnd && w.pos < w.end {
		if err := w.write(nil, w.end-w.pos); err != nil {
			return nil, err
		}
	}
	if len(w.buf) > 0 {
		w.flush()
	}
	return w.out, nil
}

// 按 RFC 9639 将交错 PCM 拆成各声道的 VERBATIM 子帧。
func encodeFLACVerbatimFrame(pcm []byte, littleEndian bool, sampleRate uint32, channels, bitDepth uint16, frameNum uint64) []byte {
	ch := int(channels)
	bps := int(bitDepth / 8)
	frameBytes := ch * bps
	blockSize := len(pcm) / frameBytes

	var bsCode byte
	switch {
	case blockSize == flacPCMBlockSamples:
		bsCode = 0x0C
	case blockSize <= 256:
		bsCode = 0x06
	default:
		bsCode = 0x07
	}

	srCode, srExtra := flacSampleRateField(sampleRate)
	var bpsCode byte
	switch bitDepth {
	case 8:
		bpsCode = 1
	case 16:
		bpsCode = 4
	case 24:
		bpsCode = 6
	}

	out := make([]byte, 0, 16+ch*(1+blockSize*bps)+2)
	out = append(out, 0xFF, 0xF8)
	out = append(out, (bsCode<<4)|srCode)
	out = append(out, (byte(channels-1)<<4)|(bpsCode<<1))
	out = appendFLACUTF8(out, frameNum&((1<<31)-1))
	switch bsCode {
	case 0x06:
		out = append(out, byte(blockSize-1))
	case 0x07:
		out = binary.BigEndian.AppendUint16(out, uint16(blockSize-1))
	}
	out = append(out, srExtra...)
	out = append(out, flacCRC8(out))

	// VERBATIM 子帧头为 0x02，后接大端有符号采样。
	for c := range ch {
		out = append(out, 0x02)
		base := c * bps
		switch bps {
		case 1:
			// Matroska 的 8 位整数 PCM 是无符号数。
			for i := range blockSize {
				out = append(out, pcm[i*frameBytes+base]^0x80)
			}
		case 2:
			if littleEndian {
				for i := range blockSize {
					p := i*frameBytes + base
					out = append(out, pcm[p+1], pcm[p])
				}
			} else {
				for i := range blockSize {
					p := i*frameBytes + base
					out = append(out, pcm[p], pcm[p+1])
				}
			}
		case 3:
			if littleEndian {
				for i := range blockSize {
					p := i*frameBytes + base
					out = append(out, pcm[p+2], pcm[p+1], pcm[p])
				}
			} else {
				for i := range blockSize {
					p := i*frameBytes + base
					out = append(out, pcm[p], pcm[p+1], pcm[p+2])
				}
			}
		}
	}

	out = binary.BigEndian.AppendUint16(out, flacCRC16(out))
	return out
}

func flacSampleRateField(sr uint32) (code byte, extra []byte) {
	switch sr {
	case 88200:
		return 1, nil
	case 176400:
		return 2, nil
	case 192000:
		return 3, nil
	case 8000:
		return 4, nil
	case 16000:
		return 5, nil
	case 22050:
		return 6, nil
	case 24000:
		return 7, nil
	case 32000:
		return 8, nil
	case 44100:
		return 9, nil
	case 48000:
		return 10, nil
	case 96000:
		return 11, nil
	}
	if sr%1000 == 0 && sr/1000 <= 255 {
		return 0x0C, []byte{byte(sr / 1000)}
	}
	if sr <= 65535 {
		return 0x0D, []byte{byte(sr >> 8), byte(sr)}
	}
	if sr%10 == 0 && sr/10 <= 65535 {
		v := sr / 10
		return 0x0E, []byte{byte(v >> 8), byte(v)}
	}
	return 0x00, nil
}

func appendFLACUTF8(dst []byte, v uint64) []byte {
	switch {
	case v < 0x80:
		return append(dst, byte(v))
	case v < 0x800:
		return append(dst, byte(0xC0|(v>>6)), byte(0x80|(v&0x3F)))
	case v < 0x10000:
		return append(dst, byte(0xE0|(v>>12)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	case v < 0x200000:
		return append(dst, byte(0xF0|(v>>18)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	case v < 0x4000000:
		return append(dst, byte(0xF8|(v>>24)), byte(0x80|((v>>18)&0x3F)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	default:
		return append(dst, byte(0xFC|(v>>30)), byte(0x80|((v>>24)&0x3F)), byte(0x80|((v>>18)&0x3F)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	}
}

func flacCRC8(data []byte) byte {
	var crc byte
	for _, b := range data {
		crc ^= b
		for range 8 {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// FLAC 逐字节校验使用多项式 0x8005，表在包初始化时生成一次。
var flacCRC16Table = func() [256]uint16 {
	var table [256]uint16
	for i := range table {
		crc := uint16(i) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x8005
			} else {
				crc <<= 1
			}
		}
		table[i] = crc
	}
	return table
}()

func flacCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc = crc<<8 ^ flacCRC16Table[byte(crc>>8)^b]
	}
	return crc
}
