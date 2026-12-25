package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procGetProcessMemoryInfo  = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	procGetProcessHandleCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	procCreateDXGIFactory1    = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
)

// osVersion is Windows' edition, feature update and build, as 设置 → 系统 →
// 关于 shows them: "Windows 11 24H2 (10.0.26100)".
func osVersion() string {
	v := windows.RtlGetVersion()
	name := "Windows 10"
	if v.BuildNumber >= 22000 { // 11 still answers 10.0
		name = "Windows 11"
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		if dv, _, err := k.GetStringValue("DisplayVersion"); err == nil && dv != "" {
			name += " " + dv
		}
		k.Close()
	}
	return fmt.Sprintf("%s (%d.%d.%d)", name, v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

// displayClass is the device class of display adapters; each adapter is a
// numbered subkey holding its driver's description and version.
const displayClass = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`

// gpuNames lists every display adapter with its driver version: a machine
// with two GPUs plays on either (#27), and a decode failure depends on the
// driver (#52).
func gpuNames() []string {
	var names []string
	eachGPU(func(desc, ver, _ string) {
		if ver != "" {
			desc += " 驱动 " + ver
		}
		names = append(names, desc)
	})
	return names
}

// gpuIDs lists the hardware ID each display adapter's driver was installed
// for, as "PCI\VEN_1002&DEV_15DD".
func gpuIDs() []string {
	var ids []string
	eachGPU(func(_, _, id string) { ids = append(ids, id) })
	return ids
}

// eachGPU calls fn with every display adapter's description, driver version
// and hardware ID.
func eachGPU(fn func(desc, ver, id string)) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, displayClass, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return
	}
	defer k.Close()
	subs, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return
	}
	for _, s := range subs {
		if len(s) != 4 || strings.Trim(s, "0123456789") != "" { // 0000, 0001…; not Properties
			continue
		}
		a, err := registry.OpenKey(k, s, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		desc, _, err := a.GetStringValue("DriverDesc")
		ver, _, _ := a.GetStringValue("DriverVersion")
		id, _, _ := a.GetStringValue("MatchingDeviceId")
		a.Close()
		if err != nil || desc == "" || strings.Contains(desc, "Basic Display") || strings.Contains(desc, "Remote Display") {
			continue
		}
		fn(desc, ver, id)
	}
}

func processResources() string {
	var parts []string
	h, err := windows.GetCurrentProcess()
	if err == nil {
		type memCountersEx struct {
			CB                         uint32
			PageFaultCount             uint32
			PeakWorkingSetSize         uintptr
			WorkingSetSize             uintptr
			QuotaPeakPagedPoolUsage    uintptr
			QuotaPagedPoolUsage        uintptr
			QuotaPeakNonPagedPoolUsage uintptr
			QuotaNonPagedPoolUsage     uintptr
			PagefileUsage              uintptr
			PeakPagefileUsage          uintptr
			PrivateUsage               uintptr
		}
		var mc memCountersEx
		mc.CB = uint32(unsafe.Sizeof(mc))
		if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.CB)); r != 0 {
			parts = append(parts, fmt.Sprintf("私有内存 %.1f MiB", float64(mc.PrivateUsage)/(1<<20)))
		}
		if n := currentProcessThreads(); n > 0 {
			parts = append(parts, fmt.Sprintf("线程 %d", n))
		}
		var handles uint32
		if r, _, _ := procGetProcessHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&handles))); r != 0 {
			parts = append(parts, fmt.Sprintf("句柄 %d", handles))
		}
	}
	parts = append(parts, goAndPlayerResources())
	return strings.Join(parts, "，")
}

func currentProcessThreads() int {
	pid := windows.GetCurrentProcessId()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	if err := windows.Thread32First(snap, &te); err != nil {
		return 0
	}
	n := 0
	for {
		if te.OwnerProcessID == pid {
			n++
		}
		te.Size = uint32(unsafe.Sizeof(te))
		if windows.Thread32Next(snap, &te) != nil {
			break
		}
	}
	return n
}

var (
	iidIDXGIFactory1 = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidIDXGIOutput6  = windows.GUID{Data1: 0x068346e8, Data2: 0xaaec, Data3: 0x4b84, Data4: [8]byte{0xad, 0xd7, 0x13, 0x7f, 0x51, 0x3f, 0x77, 0xa1}}
)

// dxgiOutputDesc mirrors DXGI_OUTPUT_DESC (dxgi.h).
type dxgiOutputDesc struct {
	DeviceName               [32]uint16
	Left, Top, Right, Bottom int32
	AttachedToDesktop        int32
	Rotation                 uint32
	Monitor                  uintptr
}

// dxgiOutputDesc1 mirrors DXGI_OUTPUT_DESC1 (dxgi1_6.h).
type dxgiOutputDesc1 struct {
	DeviceName               [32]uint16
	Left, Top, Right, Bottom int32
	AttachedToDesktop        int32
	Rotation                 uint32
	Monitor                  uintptr
	BitsPerColor             uint32
	ColorSpace               uint32
	RedPrimary               [2]float32
	GreenPrimary             [2]float32
	BluePrimary              [2]float32
	WhitePoint               [2]float32
	MinLuminance             float32
	MaxLuminance             float32
	MaxFullFrameLuminance    float32
}

func dxgiPtr(a uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&a)) }

//go:uintptrescapes
func dxgiCall(obj uintptr, index int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(dxgiPtr(obj))
	fn := *(*uintptr)(unsafe.Add(dxgiPtr(vtbl), index*int(unsafe.Sizeof(uintptr(0)))))
	var a [8]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

func dxgiFailed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func dxgiRelease(obj uintptr) {
	if obj != 0 {
		dxgiCall(obj, 2) // IUnknown::Release
	}
}

// displayDiagnostics reports Windows display HDR/bit-depth state, DirectX
// Auto HDR / GPU preferences, and known injected DXGI overlay/filter DLLs so
// D3D11 blow-out or hook conflicts (#457) show up on first look.
func displayDiagnostics() []string {
	var lines []string
	if displays := dxgiDisplaySummaries(); len(displays) > 0 {
		lines = append(lines, "显示输出："+strings.Join(displays, "；"))
	}
	if prefs := dxGraphicsPrefs(); prefs != "" {
		lines = append(lines, "图形首选项："+prefs)
	}
	if hooks := injectedOverlayDLLs(); len(hooks) > 0 {
		lines = append(lines, "已注入叠加层："+strings.Join(hooks, "、"))
	}
	return lines
}

func dxgiDisplaySummaries() []string {
	if procCreateDXGIFactory1.Find() != nil {
		return nil
	}
	var factory uintptr
	hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if dxgiFailed(hr) || factory == 0 {
		return nil
	}
	defer dxgiRelease(factory)

	const (
		factoryEnumAdapters1 = 12 // IDXGIFactory1::EnumAdapters1
		adapterEnumOutputs   = 7  // IDXGIAdapter::EnumOutputs
		outputGetDesc        = 7  // IDXGIOutput::GetDesc
		output6GetDesc1      = 27 // IDXGIOutput6::GetDesc1
	)
	var out []string
	for i := uintptr(0); ; i++ {
		var adapter uintptr
		if dxgiFailed(dxgiCall(factory, factoryEnumAdapters1, i, uintptr(unsafe.Pointer(&adapter)))) || adapter == 0 {
			break
		}
		for j := uintptr(0); ; j++ {
			var output uintptr
			if dxgiFailed(dxgiCall(adapter, adapterEnumOutputs, j, uintptr(unsafe.Pointer(&output)))) || output == 0 {
				break
			}
			var output6 uintptr
			if !dxgiFailed(dxgiCall(output, 0, uintptr(unsafe.Pointer(&iidIDXGIOutput6)), uintptr(unsafe.Pointer(&output6)))) && output6 != 0 {
				var d dxgiOutputDesc1
				if !dxgiFailed(dxgiCall(output6, output6GetDesc1, uintptr(unsafe.Pointer(&d)))) && d.AttachedToDesktop != 0 {
					out = append(out, formatDXGIDisplay(d.Left == 0 && d.Top == 0, int(d.Right-d.Left), int(d.Bottom-d.Top), d.BitsPerColor, d.ColorSpace, d.MaxLuminance))
				}
				dxgiRelease(output6)
			} else {
				var d dxgiOutputDesc
				if !dxgiFailed(dxgiCall(output, outputGetDesc, uintptr(unsafe.Pointer(&d)))) && d.AttachedToDesktop != 0 {
					out = append(out, formatDXGIDisplay(d.Left == 0 && d.Top == 0, int(d.Right-d.Left), int(d.Bottom-d.Top), 0, 0, 0))
				}
			}
			dxgiRelease(output)
		}
		dxgiRelease(adapter)
	}
	return out
}

// dxGraphicsPrefs reads Windows' DirectX user graphics preferences (Auto HDR,
// windowed-game swap-effect optimizations, and per-app GPU choice) without
// writing anything or leaking the executable path.
func dxGraphicsPrefs() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\DirectX\UserGpuPreferences`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	var parts []string
	if v, _, err := k.GetStringValue("DirectXUserGlobalSettings"); err == nil {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, "全局 "+v)
		}
	}
	if exe, err := os.Executable(); err == nil {
		if v, _, err := k.GetStringValue(exe); err == nil {
			if v = strings.TrimSpace(v); v != "" {
				parts = append(parts, "本程序 "+v)
			}
		}
	}
	return strings.Join(parts, "；")
}

// injectedOverlayDLLs scans loaded module basenames of the current process for
// well-known DXGI/D3D11 OSD, capture, and post-processing hooks (no full paths).
func injectedOverlayDLLs() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, windows.GetCurrentProcessId())
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var me windows.ModuleEntry32
	me.Size = uint32(unsafe.Sizeof(me))
	if err := windows.Module32First(snap, &me); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var matched []string
	for {
		name := windows.UTF16ToString(me.Module[:])
		if matchOverlayDLL(name) {
			key := strings.ToLower(name)
			if !seen[key] {
				seen[key] = true
				matched = append(matched, name)
			}
		}
		me.Size = uint32(unsafe.Sizeof(me))
		if windows.Module32Next(snap, &me) != nil {
			break
		}
	}
	slices.Sort(matched)
	return matched
}
