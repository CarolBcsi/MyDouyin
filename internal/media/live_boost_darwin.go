//go:build darwin && !ios

package media

import (
	"encoding/binary"
	"fmt"
	"sync"
	"unsafe"
)

// The codecs of a boosted live stream (live_boost.go) are AudioToolbox's.

const (
	acPrimeInfoProperty   = 0x7072696d // 'prim'
	acEncodeBitRate       = 0x62726174 // 'brat'
	acMaxOutputPacketSize = 0x786f7073 // 'xops'
	acNeedMore            = 0x6d6f7265 // 'more', our own status: no more input for now
	fourccAACH            = 0x61616368 // 'aach', HE-AAC
)

type toolboxAAC struct {
	dec, enc uintptr
	decID    uint64
	encID    uint64
	channels int
	out      []byte
	outDesc  audioStreamPacketDescription
}

var pcmFeeds sync.Map // uint64 -> *pcmFeed

// newAACCodec decodes the AAC of asc, at half of hz where it has SBR, and
// encodes AAC-LC of hz. prime is the frames the encoder starts on.
func newAACCodec(asc [2]byte, hz, ch uint32, sbr bool) (codec aacCodec, prime int64, err error) {
	loudnessOnce.Do(loudnessInit)
	if loudnessErr != nil {
		return nil, 0, loudnessErr
	}
	rate := float64(hz)
	pcm := audioStreamBasicDescription{
		SampleRate: rate, FormatID: fourccLPCM,
		FormatFlags:    audioFlagIsFloat | audioFlagIsPacked,
		BytesPerPacket: 4 * ch, FramesPerPacket: 1, BytesPerFrame: 4 * ch,
		ChannelsPerFrame: ch, BitsPerChannel: 32,
	}
	aac := audioStreamBasicDescription{SampleRate: rate, FormatID: fourccAAC, FormatFlags: mpeg4ObjectAACLC, FramesPerPacket: aacFrameSamples, ChannelsPerFrame: ch}
	c := &toolboxAAC{channels: int(ch)}
	in, config := aac, asc[:]
	if sbr {
		in.FormatID, in.FormatFlags, in.FramesPerPacket = fourccAACH, 0, 2*aacFrameSamples
		// AudioToolbox decodes nothing unless the config says so: type 5, the
		// AAC's own rate, its channels, the sound's rate, then type 2 under it.
		rate, channels := uint32(asc[0]&7)<<1|uint32(asc[1]>>7), uint32(asc[1]>>3&15)
		config = binary.BigEndian.AppendUint32(nil, 5<<27|rate<<23|channels<<19|(rate-3)<<15|mpeg4ObjectAACLC<<10)
	}
	if st := acNew(&in, &pcm, &c.dec); st != 0 || c.dec == 0 {
		return nil, 0, fmt.Errorf("AAC decoder: %d", st)
	}
	cookie := buildESDSBytes(config)[12:]
	acSetProp(c.dec, acMagicCookieProperty, uint32(len(cookie)), unsafe.Pointer(&cookie[0]))
	if st := acNew(&pcm, &aac, &c.enc); st != 0 || c.enc == 0 {
		acDispose(c.dec)
		return nil, 0, fmt.Errorf("AAC encoder: %d", st)
	}
	bitrate := uint32(96000 * ch)
	acSetProp(c.enc, acEncodeBitRate, 4, unsafe.Pointer(&bitrate))
	leading := int64(2112)
	var info [2]uint32 // AudioConverterPrimeInfo: leading, trailing
	if size := uint32(8); acGetProp(c.enc, acPrimeInfoProperty, &size, unsafe.Pointer(&info)) == 0 {
		leading = int64(info[0])
	}
	maxOut := uint32(768 * ch)
	if size := uint32(4); acGetProp(c.enc, acMaxOutputPacketSize, &size, unsafe.Pointer(&maxOut)) != 0 || maxOut == 0 {
		maxOut = 768 * ch
	}
	c.out = make([]byte, maxOut)
	c.decID, c.encID = aacFeedLast.Add(1), aacFeedLast.Add(1)
	aacFeeds.Store(c.decID, &aacFeed{channels: ch})
	pcmFeeds.Store(c.encID, &pcmFeed{channels: int(ch)})
	return c, leading, nil
}

func (c *toolboxAAC) decode(data []byte) ([]float32, error) {
	v, _ := aacFeeds.Load(c.decID)
	feed := v.(*aacFeed)
	feed.frames, feed.next = [][]byte{data}, 0
	ch := uint32(c.channels)
	var pcm []float32
	chunk := make([]float32, 2*aacFrameSamples*c.channels)
	for {
		packets := uint32(len(chunk)) / ch
		abl := audioBufferList1{NumberBuffers: 1, NumberChannels: ch, DataByteSize: uint32(len(chunk)) * 4, Data: unsafe.Pointer(&chunk[0])}
		st := acFillBuffer(c.dec, acInputProcPtr, uintptr(c.decID), &packets, &abl, 0)
		pcm = append(pcm, chunk[:packets*ch]...)
		if st != 0 || packets == 0 {
			return pcm, nil
		}
	}
}

func (c *toolboxAAC) encode(pcm []float32) ([][]byte, error) {
	v, _ := pcmFeeds.Load(c.encID)
	feed := v.(*pcmFeed)
	feed.pcm = append(feed.pcm, pcm...)
	var out [][]byte
	for {
		packets := uint32(1)
		abl := audioBufferList1{NumberBuffers: 1, NumberChannels: uint32(c.channels), DataByteSize: uint32(len(c.out)), Data: unsafe.Pointer(&c.out[0])}
		st := acFillBuffer(c.enc, pcmInputProcPtr, uintptr(c.encID), &packets, &abl, uintptr(unsafe.Pointer(&c.outDesc)))
		if packets == 0 {
			if st != 0 && st != acNeedMore {
				return out, fmt.Errorf("AAC encode: %d", st)
			}
			return out, nil
		}
		size := abl.DataByteSize
		if c.outDesc.DataByteSize != 0 {
			size = c.outDesc.DataByteSize
		}
		out = append(out, append([]byte(nil), c.out[:size]...))
	}
}

func (c *toolboxAAC) dispose() {
	acDispose(c.dec)
	acDispose(c.enc)
	aacFeeds.Delete(c.decID)
	pcmFeeds.Delete(c.encID)
}

// pcmFeed is the encoder's input: interleaved float32 PCM.
type pcmFeed struct {
	pcm      []float32
	hand     []float32 // what the encoder took last, which it may read until it asks again
	channels int
}

// pcmInputProc hands the encoder what PCM there is, or says there is none
// for now, which leaves it as it is for the next call.
func pcmInputProc(conv, packets, bufferList, descOut, userData uintptr) int32 {
	v, ok := pcmFeeds.Load(uint64(userData))
	if !ok {
		*ptrAt[uint32](packets) = 0
		return acNeedMore
	}
	f := v.(*pcmFeed)
	n := min(int(*ptrAt[uint32](packets)), len(f.pcm)/f.channels)
	if n == 0 {
		*ptrAt[uint32](packets) = 0
		return acNeedMore
	}
	f.hand = append(f.hand[:0], f.pcm[:n*f.channels]...)
	f.pcm = f.pcm[n*f.channels:]
	abl := ptrAt[audioBufferList1](bufferList)
	abl.NumberBuffers = 1
	abl.NumberChannels = uint32(f.channels)
	abl.DataByteSize = uint32(n * f.channels * 4)
	abl.Data = unsafe.Pointer(&f.hand[0])
	*ptrAt[uint32](packets) = uint32(n)
	return 0
}
