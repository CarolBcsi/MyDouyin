package app

import (
	"fmt"
	"log"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var (
	underUser32         = windows.NewLazySystemDLL("user32.dll")
	underFindWindowEx   = underUser32.NewProc("FindWindowExW")
	underGetProp        = underUser32.NewProc("GetPropW")
	underSetProp        = underUser32.NewProc("SetPropW")
	underD3D11CreateDev = windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")

	iidDXGIDevice1  = windows.GUID{Data1: 0x77db970f, Data2: 0x6276, Data3: 0x48ba, Data4: [8]byte{0xba, 0x28, 0x07, 0x01, 0x43, 0xb4, 0x39, 0x2c}}
	iidDXGIFactory2 = windows.GUID{Data1: 0x50c83a1c, Data2: 0xe072, Data3: 0x4c48, Data4: [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	iidD3D11Texture = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

// underDelay lets the first frame over the web views show before the one
// under it goes black, so that no black frame shows between the two.
const underDelay = 200 * time.Millisecond

// dropFrameUnder replaces what a window showed before its first web view
// with black (#1457). MyGo then draws the window through DirectComposition,
// with the frames' alpha, instead of the window's own swap chain, but DWM
// goes on composing that one's last frame under them. Where a frame's alpha
// is 0, the old one is added to it: a whole window of an earlier video over
// the one playing.
func dropFrameUnder(w *mygo.Window) {
	class, _ := windows.UTF16PtrFromString("MyGoSurface")
	surface, _, _ := underFindWindowEx.Call(w.NativeHandle(), 0, uintptr(unsafe.Pointer(class)), 0)
	if surface == 0 {
		return
	}
	// Marked on the surface itself, the mark goes with the window.
	mark, _ := windows.UTF16PtrFromString("MyDouyin.FrameUnderDropped")
	if done, _, _ := underGetProp.Call(surface, uintptr(unsafe.Pointer(mark))); done != 0 {
		return
	}
	underSetProp.Call(surface, uintptr(unsafe.Pointer(mark)), 1)
	go func() {
		var err error
		for range 10 { // MyGo's own swap chain may not be gone yet
			time.Sleep(underDelay)
			if err = presentBlack(surface); err == nil {
				return
			}
		}
		log.Printf("douyin: the frame under the web views stays: %v", err)
	}()
}

// presentBlack shows one black frame through a swap chain of hwnd's own. GDI
// cannot: DWM keeps showing the last frame flipped into the window over it.
func presentBlack(hwnd uintptr) error {
	const (
		driverHardware, driverWARP = 1, 5
		bgraSupport, sdkVersion    = 0x20, 7
	)
	var objs []uintptr
	defer func() {
		for i := len(objs) - 1; i >= 0; i-- {
			dxgiRelease(objs[i])
		}
	}()
	keep := func(what string, hr uintptr, p *uintptr) error {
		if dxgiFailed(hr) || *p == 0 {
			return fmt.Errorf("%s: %#x", what, uint32(hr))
		}
		objs = append(objs, *p)
		return nil
	}
	var dev, ctx uintptr
	hr, _, _ := underD3D11CreateDev.Call(0, driverHardware, 0, bgraSupport, 0, 0, sdkVersion, uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&ctx)))
	if dxgiFailed(hr) {
		hr, _, _ = underD3D11CreateDev.Call(0, driverWARP, 0, bgraSupport, 0, 0, sdkVersion, uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&ctx)))
	}
	if err := keep("D3D11CreateDevice", hr, &dev); err != nil {
		return err
	}
	objs = append(objs, ctx)
	var dxgi, adapter, factory, chain, back, view uintptr
	if err := keep("IDXGIDevice1", dxgiCall(dev, 0, uintptr(unsafe.Pointer(&iidDXGIDevice1)), uintptr(unsafe.Pointer(&dxgi))), &dxgi); err != nil {
		return err
	}
	if err := keep("GetAdapter", dxgiCall(dxgi, 7, uintptr(unsafe.Pointer(&adapter))), &adapter); err != nil {
		return err
	}
	if err := keep("IDXGIFactory2", dxgiCall(adapter, 6, uintptr(unsafe.Pointer(&iidDXGIFactory2)), uintptr(unsafe.Pointer(&factory))), &factory); err != nil {
		return err
	}
	desc := struct { // DXGI_SWAP_CHAIN_DESC1: 8×8, stretched over the window
		w, h, format, stereo, samples, quality, usage, buffers, scaling, effect, alpha, flags uint32
	}{w: 8, h: 8, format: 87 /* B8G8R8A8_UNORM */, samples: 1, usage: 0x20 /* render target */, buffers: 2, effect: 3 /* flip sequential */}
	if err := keep("CreateSwapChainForHwnd", dxgiCall(factory, 15, dev, hwnd, uintptr(unsafe.Pointer(&desc)), 0, 0, uintptr(unsafe.Pointer(&chain))), &chain); err != nil {
		return err
	}
	if err := keep("GetBuffer", dxgiCall(chain, 9, 0, uintptr(unsafe.Pointer(&iidD3D11Texture)), uintptr(unsafe.Pointer(&back))), &back); err != nil {
		return err
	}
	if err := keep("CreateRenderTargetView", dxgiCall(dev, 9, back, 0, uintptr(unsafe.Pointer(&view))), &view); err != nil {
		return err
	}
	black := [4]float32{0, 0, 0, 1}
	dxgiCall(ctx, 50, view, uintptr(unsafe.Pointer(&black))) // ClearRenderTargetView
	if hr := dxgiCall(chain, 8, 0, 0); dxgiFailed(hr) {
		return fmt.Errorf("Present: %#x", uint32(hr))
	}
	return nil
}
