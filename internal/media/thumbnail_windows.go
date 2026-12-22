package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	dllShell32 = syscall.NewLazyDLL("shell32.dll")
	dllGDI32   = syscall.NewLazyDLL("gdi32.dll")

	procSHCreateItemFromParsingName = dllShell32.NewProc("SHCreateItemFromParsingName")
	procCreateCompatibleDC          = dllGDI32.NewProc("CreateCompatibleDC")
	procDeleteDC                    = dllGDI32.NewProc("DeleteDC")
	procDeleteObject                = dllGDI32.NewProc("DeleteObject")
	procGetObjectW                  = dllGDI32.NewProc("GetObjectW")
	procGetDIBits                   = dllGDI32.NewProc("GetDIBits")

	// IShellItemImageFactory, shobjidl_core.h.
	iidShellItemImageFactory = mfGUID{0xbcc18b79, 0xba16, 0x442f, [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b}}
)

const (
	vtImageFactoryGetImage = 3
	siigbfThumbnailOnly    = 0x8 // no file icon where there is no picture
)

// gdiBitmap is BITMAP, wingdi.h.
type gdiBitmap struct {
	typ, width, height, widthBytes int32
	planes, bitsPixel              uint16
	bits                           uintptr
}

// gdiBitmapInfo is a BITMAPINFO of 32-bit pixels.
type gdiBitmapInfo struct {
	size                         uint32
	width, height                int32
	planes, bitCount             uint16
	compression, sizeImage       uint32
	xPelsPerMeter, yPelsPerMeter int32
	clrUsed, clrImportant        uint32
	colors                       [1]uint32
}

// FileThumbnail is a JPEG of a picture of the video file at path, within
// edge pixels a side, as Explorer shows it and from its cache where it has
// one. It fails for a file Explorer has no picture of.
func FileThumbnail(path string, edge int) ([]byte, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	for _, p := range []*syscall.LazyProc{
		procCoInitializeEx, procSHCreateItemFromParsingName, procCreateCompatibleDC,
		procDeleteDC, procDeleteObject, procGetObjectW, procGetDIBits,
	} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartmentThreaded, disableOLE1DDE = 0x2, 0x4
	if hr, _, _ := procCoInitializeEx.Call(0, apartmentThreaded|disableOLE1DDE); hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}

	var factory uintptr
	hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&iidShellItemImageFactory)), uintptr(unsafe.Pointer(&factory)))
	if mfFailed(hr) || factory == 0 {
		return nil, fmt.Errorf("media: thumbnail of %s: %#x", path, uint32(hr))
	}
	defer mfRelease(&factory)
	size := uintptr(uint32(edge)) | uintptr(uint32(edge))<<32 // a SIZE goes by value, in one register
	var bitmap uintptr
	hr = mfCall(factory, vtImageFactoryGetImage, size, siigbfThumbnailOnly, uintptr(unsafe.Pointer(&bitmap)))
	if mfFailed(hr) || bitmap == 0 {
		return nil, fmt.Errorf("media: thumbnail of %s: %#x", path, uint32(hr))
	}
	defer procDeleteObject.Call(bitmap)

	img, err := bitmapImage(bitmap)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 84}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// bitmapImage copies the pixels of an HBITMAP, opaque.
func bitmapImage(bitmap uintptr) (*image.RGBA, error) {
	var bm gdiBitmap
	if n, _, _ := procGetObjectW.Call(bitmap, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); n == 0 {
		return nil, errors.New("media: GetObject failed")
	}
	w, h := int(bm.width), int(bm.height)
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 {
		return nil, fmt.Errorf("media: thumbnail of %dx%d", w, h)
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil, errors.New("media: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(dc)
	info := gdiBitmapInfo{width: int32(w), height: -int32(h), planes: 1, bitCount: 32} // top row first
	info.size = uint32(unsafe.Offsetof(info.colors))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	n, _, _ := procGetDIBits.Call(dc, bitmap, 0, uintptr(h), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&info)), 0)
	if int(n) != h {
		return nil, errors.New("media: GetDIBits failed")
	}
	for i := 0; i < len(img.Pix); i += 4 { // BGRX
		img.Pix[i], img.Pix[i+2], img.Pix[i+3] = img.Pix[i+2], img.Pix[i], 255
	}
	return img, nil
}
