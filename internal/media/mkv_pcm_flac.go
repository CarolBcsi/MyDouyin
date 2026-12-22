package media

import "encoding/binary"

const (
	// flacPCMBlockSamples is the fixed block size when wrapping Matroska PCM
	// tracks into lossless verbatim FLAC frames for fMP4/HLS playback (#1354).
	// CoreMedia/AVFoundation requires min_block_size == max_block_size in dfLa
	// STREAMINFO; 4096 stays within the FLAC Subset limit for <= 48 kHz so
	// Windows Media Foundation, Apple AVFoundation, ExoPlayer, and GStreamer
	// all decode the stream natively.
	flacPCMBlockSamples = 4096
)

func (t *mkvTrack) isPCM() bool {
	return t != nil && (t.codecID == "A_PCM/INT/LIT" || t.codecID == "A_PCM/INT/BIG")
}

func isSupportedMKVPCM(bitDepth, channels uint16, sampleRate uint32) bool {
	switch bitDepth {
	case 8, 16, 24:
	default:
		return false
	}
	return channels >= 1 && channels <= 8 && sampleRate >= 1 && sampleRate <= 655350
}

// buildDFLA builds the ISO-BMFF FLACSpecificBox ('dfLa') containing a single
// STREAMINFO metadata block for lossless verbatim PCM remuxing (#1354).
func buildDFLA(sampleRate uint32, channels, bitDepth uint16) []byte {
	var body [4 + 34]byte
	// Metadata block header: last=1 (0x80) | type=0 (STREAMINFO), length=34.
	body[0] = 0x80
	body[3] = 34

	si := body[4:]
	binary.BigEndian.PutUint16(si[0:2], flacPCMBlockSamples)
	binary.BigEndian.PutUint16(si[2:4], flacPCMBlockSamples)
	// min_frame_size (si[4:7]) and max_frame_size (si[7:10]) stay 0 (unknown).
	packed := (uint64(sampleRate) << 44) |
		(uint64(channels-1) << 41) |
		(uint64(bitDepth-1) << 36)
	binary.BigEndian.PutUint64(si[10:18], packed)
	// MD5 (si[18:34]) stays 0 (unset/streaming).
	return buildMP4FullBox("dfLa", 0, 0, body[:])
}

// repackMKVPCMToFLAC packs contiguous Matroska integer PCM blocks into
// fixed-blocksize verbatim FLAC frames with exact per-frame sample counts.
func repackMKVPCMToFLAC(track *mkvTrack, raw []mkvAudioSample) []mkvAudioSample {
	if !track.isPCM() || len(raw) == 0 {
		return raw
	}
	bps := int(track.bitDepth / 8)
	ch := int(track.channels)
	frameBytes := ch * bps
	if frameBytes <= 0 {
		return nil
	}
	littleEndian := track.codecID == "A_PCM/INT/LIT"
	// Matroska's default 1 ms TimestampScale rounds consecutive 44.1/48 kHz
	// block timestamps by up to ±0.5 ms; allow ±2 ms before splitting a run.
	gapTol := max(int64(track.sampleRate)/500, 4)

	var out []mkvAudioSample
	var runBuf []byte
	var runStart, runSamples int64
	var frameIdx uint64

	flushRun := func() {
		total := len(runBuf) / frameBytes
		if total == 0 {
			runBuf = runBuf[:0]
			runSamples = 0
			return
		}
		off := 0
		curPTS := runStart
		for off < total {
			n := min(total-off, flacPCMBlockSamples)
			chunk := runBuf[off*frameBytes : (off+n)*frameBytes]
			frame := encodeFLACVerbatimFrame(chunk, littleEndian, track.sampleRate, track.channels, track.bitDepth, frameIdx)
			frameIdx++
			out = append(out, mkvAudioSample{
				ptsSample: curPTS,
				samples:   uint32(n),
				data:      frame,
			})
			off += n
			curPTS += int64(n)
		}
		runBuf = runBuf[:0]
		runSamples = 0
	}

	for _, s := range raw {
		n := len(s.data) / frameBytes
		if n == 0 {
			continue
		}
		aligned := s.data[:n*frameBytes]
		if len(runBuf) == 0 {
			runStart = s.ptsSample
		} else {
			gap := s.ptsSample - (runStart + runSamples)
			if gap < -gapTol || gap > gapTol {
				flushRun()
				runStart = s.ptsSample
			}
		}
		runBuf = append(runBuf, aligned...)
		runSamples += int64(n)
	}
	flushRun()
	return out
}

// encodeFLACVerbatimFrame encodes interleaved integer PCM samples into one
// RFC 9639 fixed-blocksize FLAC frame using uncompressed VERBATIM subframes.
func encodeFLACVerbatimFrame(pcm []byte, littleEndian bool, sampleRate uint32, channels, bitDepth uint16, frameNum uint64) []byte {
	ch := int(channels)
	bps := int(bitDepth / 8)
	frameBytes := ch * bps
	blockSize := len(pcm) / frameBytes

	var bsCode byte
	switch {
	case blockSize == 4096:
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
	// Sync code (14 bits: 0x3FFE), reserved 0, blocking strategy 0 (fixed).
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

	// Each channel subframe starts with 0x02 (zero=0, type=VERBATIM=1, wasted=0)
	// followed by blockSize big-endian signed samples (byte-aligned for 8/16/24-bit).
	for c := range ch {
		out = append(out, 0x02)
		base := c * bps
		switch bps {
		case 1:
			// Matroska 8-bit integer PCM is unsigned; FLAC verbatim is signed.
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
	case v < 0x80000000:
		return append(dst, byte(0xFC|(v>>30)), byte(0x80|((v>>24)&0x3F)), byte(0x80|((v>>18)&0x3F)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	default:
		return append(dst, 0xFE, byte(0x80|((v>>30)&0x3F)), byte(0x80|((v>>24)&0x3F)), byte(0x80|((v>>18)&0x3F)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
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

func flacCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
