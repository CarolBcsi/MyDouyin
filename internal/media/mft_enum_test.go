//go:build amd64 || arm64

package media

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

func TestCallMFTEnumExARM64ABI(t *testing.T) {
	t.Parallel()
	const (
		sOK       uintptr = 0
		ePointer  uintptr = 0x80004003
		gSyscall  uint32  = 3
		wantFlags uintptr = 0x1 | 0x2 | 0x4 | 0x40
		fakeArray uintptr = 0x12345678
	)
	category := mfGUID{0xd6c02d4b, 0x6833, 0x45b4, [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91}}
	mediaVideo := mfGUID{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	subHEVC := mfGUID{0x43564548, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}

	type registerTypeInfo struct {
		major, sub mfGUID
	}
	input := registerTypeInfo{major: mediaVideo, sub: subHEVC}
	var activates uintptr
	var count uint32 = 99
	goroutineAtomicStatus := gSyscall

	arm64Callee := func(args ...uintptr) (uintptr, uintptr, error) {
		var regs [7]uintptr
		regs[6] = uintptr(unsafe.Pointer(&goroutineAtomicStatus))
		copy(regs[:], args)

		outActivates := (*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&regs[5])))
		outCount := (*uint32)(*(*unsafe.Pointer)(unsafe.Pointer(&regs[6])))
		if outActivates == nil || outCount == nil {
			return ePointer, 0, nil
		}
		*outActivates = 0
		*outCount = 0

		var rawGUID [16]byte
		binary.LittleEndian.PutUint64(rawGUID[0:8], uint64(regs[0]))
		binary.LittleEndian.PutUint64(rawGUID[8:16], uint64(regs[1]))
		gotCategory := *(*mfGUID)(unsafe.Pointer(&rawGUID[0]))

		gotFlags := uintptr(uint32(regs[2]))
		if gotCategory != category || gotFlags != wantFlags || regs[3] == 0 || regs[4] != 0 {
			return sOK, 0, nil
		}
		gotInput := *(*registerTypeInfo)(*(*unsafe.Pointer)(unsafe.Pointer(&regs[3])))
		if gotInput != input {
			return sOK, 0, nil
		}
		*outActivates = fakeArray
		*outCount = 2
		return sOK, 0, nil
	}

	hr := callMFTEnumExForArch("arm64", arm64Callee, category, wantFlags,
		unsafe.Pointer(&input), nil, &activates, &count)

	if goroutineAtomicStatus != gSyscall {
		t.Fatalf("ARM64 untouched X6 (&gp.atomicstatus) was overwritten from 3 to %d", goroutineAtomicStatus)
	}
	if int32(uint32(hr)) < 0 {
		t.Fatalf("hr = %#x, want S_OK", uint32(hr))
	}
	if activates != fakeArray || count != 2 {
		t.Fatalf("activates=%#x count=%d, want %#x and 2", activates, count, fakeArray)
	}
}

func TestCallMFTEnumExAMD64ABI(t *testing.T) {
	t.Parallel()
	const (
		sOK       uintptr = 0
		wantFlags uintptr = 0x47
		fakeArray uintptr = 0x87654320
	)
	category := mfGUID{0xd6c02d4b, 0x6833, 0x45b4, [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91}}
	origCategory := category
	mediaVideo := mfGUID{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	subAV1 := mfGUID{0x31305641, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}

	type registerTypeInfo struct {
		major, sub mfGUID
	}
	input := registerTypeInfo{major: mediaVideo, sub: subAV1}
	var activates uintptr
	var count uint32

	amd64Callee := func(args ...uintptr) (uintptr, uintptr, error) {
		if len(args) != 6 {
			t.Fatalf("amd64 arg count = %d, want 6", len(args))
		}
		if args[0] == 0 || args[0]&15 != 0 {
			t.Fatalf("amd64 by-value GUID copy pointer %#x is not 16-byte aligned", args[0])
		}
		catPtr := (*mfGUID)(*(*unsafe.Pointer)(unsafe.Pointer(&args[0])))
		if *catPtr != origCategory {
			t.Fatalf("amd64 GUID = %+v, want %+v", *catPtr, origCategory)
		}
		*catPtr = mfGUID{}
		if args[1] != wantFlags || args[2] != uintptr(unsafe.Pointer(&input)) || args[3] != 0 {
			t.Fatalf("amd64 args[1..3] = %#x, %#x, %#x", args[1], args[2], args[3])
		}
		outActivates := (*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&args[4])))
		outCount := (*uint32)(*(*unsafe.Pointer)(unsafe.Pointer(&args[5])))
		*outActivates = fakeArray
		*outCount = 1
		return sOK, 0, nil
	}

	hr := callMFTEnumExForArch("amd64", amd64Callee, category, wantFlags,
		unsafe.Pointer(&input), nil, &activates, &count)
	if int32(uint32(hr)) < 0 {
		t.Fatalf("hr = %#x, want S_OK", uint32(hr))
	}
	if category != origCategory {
		t.Fatalf("caller category was mutated: %+v", category)
	}
	if activates != fakeArray || count != 1 {
		t.Fatalf("activates=%#x count=%d, want %#x and 1", activates, count, fakeArray)
	}
}

func TestCallMFTEnumExUnsupportedArch(t *testing.T) {
	t.Parallel()
	called := false
	var activates uintptr
	var count uint32
	hr := callMFTEnumExForArch("386", func(a ...uintptr) (uintptr, uintptr, error) {
		called = true
		return 0, 0, nil
	}, mfGUID{}, 0x47, nil, nil, &activates, &count)
	if called {
		t.Fatal("unsupported arch must not invoke MFTEnumEx with mismatched ABI")
	}
	if int32(uint32(hr)) >= 0 {
		t.Fatalf("hr = %#x, want failure HRESULT", uint32(hr))
	}
}
