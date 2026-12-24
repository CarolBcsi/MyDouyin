//go:build windows

package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// The split sound's Source Reader reads the shared blocks in this process,
// through an IStream over mp4SplitReader, not over HTTP (#1501).

var (
	procMFCreateMFByteStreamOnStream       = dllMFPlat.NewProc("MFCreateMFByteStreamOnStream")
	procMFCreateSourceReaderFromByteStream = dllMFReadWrite.NewProc("MFCreateSourceReaderFromByteStream")

	// Verified against the Windows SDK's objidl.h, mfobjects.h and mfapi.h.
	iidISequentialStream    = mfGUID{0x0c733a30, 0x2a1c, 0x11ce, [8]byte{0xad, 0xe5, 0x00, 0xaa, 0x00, 0x44, 0x77, 0x3d}}
	iidIStream              = mfGUID{0x0000000c, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIMFAttributes        = mfGUID{0x2cd2d921, 0xc447, 0x44a7, [8]byte{0xa1, 0x3c, 0x4a, 0xda, 0xbf, 0xc2, 0x47, 0xe3}}
	mfByteStreamContentType = mfGUID{0xfc358289, 0x3cb6, 0x460c, [8]byte{0xa4, 0x24, 0xb6, 0x68, 0x12, 0x60, 0x37, 0x5a}}
)

const (
	vtAttrSetString = 25

	comFalse            = 1
	comNotImpl          = 0x80004001
	comNoInterface      = 0x80004002
	stgInvalidFunction  = 0x80030001
	stgAccessDenied     = 0x80030005
	stgReadFault        = 0x8003001e
	stgTypeStream       = 2
	mp4StreamSlots      = 14
	mp4StreamSlotStat   = 12
	mp4StreamSlotCommit = 8
)

// mp4Stream is the COM object: COM holds its address, and mp4Streams keeps it
// from the garbage collector until the last reference goes.
type mp4Stream struct {
	vtbl   *[mp4StreamSlots]uintptr
	refs   atomic.Int32
	r      *mp4SplitReader
	cancel context.CancelFunc
}

// statStg is a STATSTG on 64-bit Windows.
type statStg struct {
	name                uintptr
	typ                 uint32
	size                uint64
	mtime, ctime, atime [2]uint32
	mode, locks         uint32
	clsid               mfGUID
	stateBits, reserved uint32
}

var mp4Streams sync.Map // *mp4Stream -> nothing

var mp4StreamVtbl = sync.OnceValue(func() *[mp4StreamSlots]uintptr {
	var v [mp4StreamSlots]uintptr
	notImpl := syscall.NewCallback(func(this uintptr) uintptr { return comNotImpl })
	for i := range v { // SetSize, CopyTo, Revert, LockRegion, UnlockRegion, Clone
		v[i] = notImpl
	}
	v[vtQueryInterface] = syscall.NewCallback(func(this, riid, out uintptr) uintptr {
		switch *(*mfGUID)(mfCPtr(riid)) {
		case iidIUnknown, iidISequentialStream, iidIStream:
			mp4StreamAt(this).refs.Add(1)
			*(*uintptr)(mfCPtr(out)) = this
			return 0
		}
		*(*uintptr)(mfCPtr(out)) = 0
		return comNoInterface
	})
	v[1] = syscall.NewCallback(func(this uintptr) uintptr { return uintptr(mp4StreamAt(this).refs.Add(1)) })
	v[vtRelease] = syscall.NewCallback(func(this uintptr) uintptr {
		s := mp4StreamAt(this)
		n := s.refs.Add(-1)
		if n == 0 {
			s.cancel()
			mp4Streams.Delete(s)
		}
		return uintptr(n)
	})
	v[3] = syscall.NewCallback(mp4StreamRead)
	v[4] = syscall.NewCallback(func(this, data, size, wrote uintptr) uintptr { return stgAccessDenied })
	v[5] = syscall.NewCallback(func(this, offset, whence, at uintptr) uintptr {
		// STREAM_SEEK_SET, CUR and END are io's.
		pos, err := mp4StreamAt(this).r.Seek(int64(offset), int(uint32(whence)))
		if err != nil {
			return stgInvalidFunction
		}
		if at != 0 {
			*(*int64)(mfCPtr(at)) = pos
		}
		return 0
	})
	v[mp4StreamSlotCommit] = syscall.NewCallback(func(this, flags uintptr) uintptr { return 0 })
	v[mp4StreamSlotStat] = syscall.NewCallback(func(this, stat, flags uintptr) uintptr {
		*(*statStg)(mfCPtr(stat)) = statStg{typ: stgTypeStream, size: uint64(mp4StreamAt(this).r.split.total)}
		return 0
	})
	return &v
})

func mp4StreamAt(this uintptr) *mp4Stream { return (*mp4Stream)(mfCPtr(this)) }

func mp4StreamRead(this, data, size, read uintptr) uintptr {
	var n int
	var err error
	if uint32(size) > 0 {
		n, err = mp4StreamAt(this).r.Read(unsafe.Slice((*byte)(mfCPtr(data)), int(uint32(size))))
	}
	if read != 0 {
		*(*uint32)(mfCPtr(read)) = uint32(n)
	}
	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return stgReadFault
	case n < int(uint32(size)):
		return comFalse
	}
	return 0
}

// createMP4SplitReader opens a Source Reader on the sound of s.
func createMP4SplitReader(s *mp4Split) (uintptr, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return 0, errors.New("media: IStream.Seek needs 64-bit arguments")
	}
	if err := ensureMF(); err != nil {
		return 0, err
	}
	for _, p := range []*syscall.LazyProc{procMFCreateMFByteStreamOnStream, procMFCreateSourceReaderFromByteStream} {
		if err := p.Find(); err != nil {
			return 0, err
		}
	}
	ctx, cancel := context.WithCancel(s.playCtx)
	obj := &mp4Stream{vtbl: mp4StreamVtbl(), r: &mp4SplitReader{split: s, ctx: ctx}, cancel: cancel}
	obj.refs.Store(1)
	mp4Streams.Store(obj, nil)
	stream := uintptr(unsafe.Pointer(obj))
	defer mfRelease(&stream) // the reader holds what it reads

	var bytes uintptr
	if hr, _, _ := procMFCreateMFByteStreamOnStream.Call(stream, uintptr(unsafe.Pointer(&bytes))); mfFailed(hr) || bytes == 0 {
		return 0, fmt.Errorf("media: MFCreateMFByteStreamOnStream failed (%#x)", uint32(hr))
	}
	defer mfRelease(&bytes)
	// Media Foundation knows a stream with no name by its type.
	var attrs uintptr
	if hr := mfCall(bytes, vtQueryInterface, uintptr(unsafe.Pointer(&iidIMFAttributes)), uintptr(unsafe.Pointer(&attrs))); !mfFailed(hr) && attrs != 0 {
		mp4 := syscall.StringToUTF16Ptr("video/mp4")
		mfCall(attrs, vtAttrSetString, uintptr(unsafe.Pointer(&mfByteStreamContentType)), uintptr(unsafe.Pointer(mp4)))
		runtime.KeepAlive(mp4)
		mfRelease(&attrs)
	}
	var reader uintptr
	if hr, _, _ := procMFCreateSourceReaderFromByteStream.Call(bytes, 0, uintptr(unsafe.Pointer(&reader))); mfFailed(hr) || reader == 0 {
		return 0, &mfOpenError{path: mp4SplitAudio, hr: uint32(hr)}
	}
	return reader, nil
}
