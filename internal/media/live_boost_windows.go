//go:build windows

package media

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"github.com/egoist/mygo/audio/aac"
	"github.com/egoist/mygo/audio/mp4"
)

// The codecs of a boosted live stream (live_boost.go) are Media Foundation's:
// mygo's decoder, and the AAC encoder every Windows but the N editions has.

var (
	procMFCreateSample       = dllMFPlat.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer = dllMFPlat.NewProc("MFCreateMemoryBuffer")

	// Verified against the Windows SDK's wmcodecdsp.h, mftransform.h and mfapi.h.
	clsidAACMFTEncoder     = mfGUID{0x93af0c51, 0x2275, 0x45d2, [8]byte{0xa3, 0x5b, 0xf2, 0xba, 0x21, 0xca, 0xed, 0x00}}
	iidIMFTransform        = mfGUID{0xbf94c121, 0x5b05, 0x4e6f, [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	mfAudioFormatPCM       = mfGUID{0x00000001, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfAudioFormatAAC       = mfGUID{0x00001610, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMTAudioAvgBytesPerSe = mfGUID{0x1aab75c8, 0xcfef, 0x451c, [8]byte{0xab, 0x95, 0xac, 0x03, 0x4b, 0x8e, 0x17, 0x31}}
)

const (
	clsctxInprocServer = 1

	vtMFTGetOutputStreamInfo = 7
	vtMFTSetInputType        = 15
	vtMFTSetOutputType       = 16
	vtMFTProcessMessage      = 23
	vtMFTProcessInput        = 24
	vtMFTProcessOutput       = 25

	mftBeginStreaming = 0x10000000
	mftStartOfStream  = 0x10000003
	mftNeedMoreInput  = 0xc00d6d72

	vtSampleSetTime     = 36
	vtSampleSetDuration = 38
	vtSampleAddBuffer   = 42
	vtBufGetLength      = 5
	vtBufSetLength      = 6

	// mfEncoderPrime is the frames of silence the encoder starts on: an AAC
	// packet's sound overlaps the one before.
	mfEncoderPrime = aacFrameSamples
)

type mfAAC struct {
	dec      mp4.Codec
	enc      uintptr
	channels int
	sbr      bool
	hz       int64
	fed      int64 // frames the encoder took
	last     []fMP4Sample
	pcm      []byte
}

type mftOutputBuffer struct {
	stream uint32
	sample uintptr
	status uint32
	events uintptr
}

// newAACCodec decodes the AAC of asc, at half of hz where it has SBR, and
// encodes AAC-LC of hz. prime is the frames the encoder starts on.
func newAACCodec(asc [2]byte, hz, channels uint32, sbr bool) (codec aacCodec, prime int64, err error) {
	if hz != 44100 && hz != 48000 {
		return nil, 0, fmt.Errorf("Windows encodes no AAC of %d Hz", hz)
	}
	if err := ensureMF(); err != nil {
		return nil, 0, err
	}
	dec, err := aac.NewCodec(asc[:])
	if err != nil {
		return nil, 0, err
	}
	leave, err := enterMediaCOM()
	if err != nil {
		return nil, 0, err
	}
	defer leave()
	c := &mfAAC{dec: dec, channels: int(channels), sbr: sbr, hz: int64(hz)}
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidAACMFTEncoder)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIMFTransform)), uintptr(unsafe.Pointer(&c.enc))); mfFailed(hr) || c.enc == 0 {
		return nil, 0, fmt.Errorf("AAC encoder: %#x", uint32(hr))
	}
	set := func(slot int, subtype *mfGUID, attrs map[*mfGUID]uint32) error {
		var mt uintptr
		if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); mfFailed(hr) || mt == 0 {
			return fmt.Errorf("AAC encoder's type: %#x", uint32(hr))
		}
		defer mfRelease(&mt)
		mfCall(mt, vtAttrSetGUID, uintptr(unsafe.Pointer(&mfMTMajorType)), uintptr(unsafe.Pointer(&mfMediaTypeAudio)))
		mfCall(mt, vtAttrSetGUID, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(subtype)))
		mfCall(mt, vtAttrSetUINT32, uintptr(unsafe.Pointer(&mfMTAudioBitsPerSample)), 16)
		mfCall(mt, vtAttrSetUINT32, uintptr(unsafe.Pointer(&mfMTAudioSamplesPerSec)), uintptr(hz))
		mfCall(mt, vtAttrSetUINT32, uintptr(unsafe.Pointer(&mfMTAudioNumChannels)), uintptr(channels))
		for key, v := range attrs {
			mfCall(mt, vtAttrSetUINT32, uintptr(unsafe.Pointer(key)), uintptr(v))
		}
		if hr := mfCall(c.enc, slot, 0, mt, 0); mfFailed(hr) {
			return fmt.Errorf("AAC encoder's type at %d: %#x", slot, uint32(hr))
		}
		return nil
	}
	err = set(vtMFTSetInputType, &mfAudioFormatPCM, nil)
	if err == nil { // 96 kbps a channel, the least it encodes at being 96
		err = set(vtMFTSetOutputType, &mfAudioFormatAAC, map[*mfGUID]uint32{&mfMTAudioAvgBytesPerSe: 12000 * channels})
	}
	if err != nil {
		mfRelease(&c.enc)
		return nil, 0, err
	}
	mfCall(c.enc, vtMFTProcessMessage, mftBeginStreaming, 0)
	mfCall(c.enc, vtMFTProcessMessage, mftStartOfStream, 0)
	return c, mfEncoderPrime, nil
}

func (c *mfAAC) decode(data []byte) ([]float32, error) {
	// The cutter takes a reference level out too late for this decoder, which
	// turns the sound down by it.
	if c.last = append(c.last, fMP4Sample{Data: data}); len(c.last) > 3 {
		c.last = c.last[1:]
	}
	dropAACReferenceLevel(c.last)
	pcm, err := c.dec.Decode(nil, data) // stereo, a mono stream's in both
	if err != nil {
		return nil, err
	}
	switch {
	case c.sbr && len(pcm) == 2*aacFrameSamples:
		pcm = doubleRate(pcm) // no SBR in it, or none yet
	case !c.sbr && len(pcm) > 2*aacFrameSamples, len(pcm) > 4*aacFrameSamples:
		return nil, fmt.Errorf("a packet of %d frames", len(pcm)/2)
	}
	if c.channels == 1 {
		for i := range len(pcm) / 2 {
			pcm[i] = pcm[2*i]
		}
		pcm = pcm[:len(pcm)/2]
	}
	return pcm, nil
}

// doubleRate is stereo pcm with a frame halfway between each two.
func doubleRate(pcm []float32) []float32 {
	out := make([]float32, 0, 2*len(pcm))
	for i := 0; i < len(pcm); i += 2 {
		next := min(i+2, len(pcm)-2)
		out = append(out, pcm[i], pcm[i+1], (pcm[i]+pcm[next])/2, (pcm[i+1]+pcm[next+1])/2)
	}
	return out
}

func (c *mfAAC) encode(pcm []float32) ([][]byte, error) {
	leave, err := enterMediaCOM()
	if err != nil {
		return nil, err
	}
	defer leave()
	c.pcm = c.pcm[:0]
	for _, v := range pcm {
		c.pcm = binary.LittleEndian.AppendUint16(c.pcm, uint16(int16(clamp(float64(v), -1, 1)*32767)))
	}
	frames := int64(len(pcm) / c.channels)
	sample, buffer, err := newMFSample(len(c.pcm))
	if err != nil {
		return nil, err
	}
	defer mfRelease(&sample)
	defer mfRelease(&buffer)
	if err := lockMFBuffer(buffer, func(b []byte) { copy(b, c.pcm) }, len(c.pcm)); err != nil {
		return nil, err
	}
	mfCall(buffer, vtBufSetLength, uintptr(len(c.pcm)))
	mfCall(sample, vtSampleSetTime, uintptr(c.fed*10_000_000/c.hz))
	mfCall(sample, vtSampleSetDuration, uintptr(frames*10_000_000/c.hz))
	c.fed += frames
	if hr := mfCall(c.enc, vtMFTProcessInput, 0, sample, 0); mfFailed(hr) {
		return nil, fmt.Errorf("AAC encode: %#x", uint32(hr))
	}
	var out [][]byte
	for {
		packet, err := c.packet()
		if packet == nil || err != nil {
			return out, err
		}
		out = append(out, packet)
	}
}

// packet is the encoder's next packet, nil before it has one.
func (c *mfAAC) packet() ([]byte, error) {
	var info struct{ flags, size, align uint32 }
	if hr := mfCall(c.enc, vtMFTGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&info))); mfFailed(hr) {
		return nil, fmt.Errorf("AAC encoder's output: %#x", uint32(hr))
	}
	sample, buffer, err := newMFSample(max(int(info.size), 768*c.channels))
	if err != nil {
		return nil, err
	}
	defer mfRelease(&sample)
	defer mfRelease(&buffer)
	out := mftOutputBuffer{sample: sample}
	var status uint32
	hr := mfCall(c.enc, vtMFTProcessOutput, 0, 1, uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&status)))
	mfRelease(&out.events)
	if uint32(hr) == mftNeedMoreInput {
		return nil, nil
	}
	if mfFailed(hr) {
		return nil, fmt.Errorf("AAC encode: %#x", uint32(hr))
	}
	var size uint32
	mfCall(buffer, vtBufGetLength, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, nil
	}
	var packet []byte
	err = lockMFBuffer(buffer, func(b []byte) { packet = append(packet, b...) }, int(size))
	return packet, err
}

func (c *mfAAC) dispose() {
	leave, err := enterMediaCOM()
	if err != nil {
		return
	}
	defer leave()
	mfRelease(&c.enc)
}

// newMFSample is an IMFSample with one buffer of size bytes.
func newMFSample(size int) (sample, buffer uintptr, err error) {
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if mfFailed(hr) || sample == 0 {
		return 0, 0, fmt.Errorf("media: MFCreateSample failed (%#x)", uint32(hr))
	}
	if hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&buffer))); !mfFailed(hr) {
		hr = mfCall(sample, vtSampleAddBuffer, buffer)
	}
	if mfFailed(hr) {
		mfRelease(&buffer)
		mfRelease(&sample)
		return 0, 0, fmt.Errorf("media: a buffer of %d bytes failed (%#x)", size, uint32(hr))
	}
	return sample, buffer, nil
}

// lockMFBuffer hands do the first size bytes of an IMFMediaBuffer.
func lockMFBuffer(buffer uintptr, do func([]byte), size int) error {
	var data uintptr
	if hr := mfCall(buffer, vtBufLock, uintptr(unsafe.Pointer(&data)), 0, 0); mfFailed(hr) || data == 0 {
		return fmt.Errorf("media: IMFMediaBuffer.Lock failed (%#x)", uint32(hr))
	}
	do(unsafe.Slice((*byte)(mfCPtr(data)), size))
	mfCall(buffer, vtBufUnlock)
	return nil
}
