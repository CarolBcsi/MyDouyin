package app

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"unicode/utf16"
)

type peVerNode struct {
	key      string
	text     bool
	value    []byte
	valueLen int // UTF-16 code units including NUL for text nodes, bytes for binary nodes
	children []peVerNode
}

func align4(n int) int {
	return (n + 3) &^ 3
}

func encodeVerString(s string) ([]byte, int) {
	u := utf16.Encode([]rune(s + "\x00"))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b, len(u)
}

func makeVerStringNode(key, val string) peVerNode {
	b, n := encodeVerString(val)
	return peVerNode{key: key, text: true, value: b, valueLen: n}
}

func (n peVerNode) encode() ([]byte, error) {
	b := make([]byte, 6)
	for _, u := range utf16.Encode([]rune(n.key + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	pad := func() {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	pad()
	b = append(b, n.value...)
	for _, child := range n.children {
		pad()
		cb, err := child.encode()
		if err != nil {
			return nil, err
		}
		b = append(b, cb...)
	}
	if len(b) > math.MaxUint16 {
		return nil, fmt.Errorf("version info node %q exceeds 65535 bytes (%d)", n.key, len(b))
	}
	if n.valueLen > math.MaxUint16 {
		return nil, fmt.Errorf("version info node %q value length exceeds 65535 (%d)", n.key, n.valueLen)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(n.valueLen))
	if n.text {
		binary.LittleEndian.PutUint16(b[4:], 1)
	}
	return b, nil
}

func parseVerNode(buf []byte) (peVerNode, int, error) {
	if len(buf) < 6 {
		return peVerNode{}, 0, errors.New("version info node truncated header")
	}
	le := binary.LittleEndian
	wLength := int(le.Uint16(buf[0:2]))
	wValueLength := int(le.Uint16(buf[2:4]))
	wType := le.Uint16(buf[4:6])
	if wLength < 6 || wLength > len(buf) {
		return peVerNode{}, 0, fmt.Errorf("invalid version info node length %d (available %d)", wLength, len(buf))
	}
	if wType != 0 && wType != 1 {
		return peVerNode{}, 0, fmt.Errorf("invalid version info node type %d", wType)
	}
	node := buf[:wLength]

	pos := 6
	var keyUnits []uint16
	foundNul := false
	for pos+2 <= wLength {
		u := le.Uint16(node[pos : pos+2])
		pos += 2
		if u == 0 {
			foundNul = true
			break
		}
		keyUnits = append(keyUnits, u)
	}
	if !foundNul {
		return peVerNode{}, 0, errors.New("version info key missing NUL terminator")
	}
	key := string(utf16.Decode(keyUnits))

	valBytes := wValueLength
	if wType == 1 {
		valBytes = wValueLength * 2
	}
	pos = align4(pos)
	var value []byte
	if valBytes > 0 {
		if pos+valBytes > wLength {
			return peVerNode{}, 0, fmt.Errorf("version info node %q value exceeds bounds (%d+%d > %d)", key, pos, valBytes, wLength)
		}
		value = slices.Clone(node[pos : pos+valBytes])
		pos += valBytes
	}

	var children []peVerNode
	for {
		pos = align4(pos)
		if pos >= wLength {
			break
		}
		child, consumed, err := parseVerNode(node[pos:wLength])
		if err != nil {
			return peVerNode{}, 0, err
		}
		if consumed <= 0 {
			return peVerNode{}, 0, errors.New("version info child consumed zero bytes")
		}
		children = append(children, child)
		pos += consumed
	}

	return peVerNode{
		key:      key,
		text:     wType == 1,
		value:    value,
		valueLen: wValueLength,
		children: children,
	}, wLength, nil
}

func patchStringTable(table *peVerNode, fileDesc, exeFilename string) {
	updates := [][2]string{
		{"FileDescription", fileDesc},
		{"InternalName", exeFilename},
		{"OriginalFilename", exeFilename},
	}
	seen := [3]bool{}
	for i := range table.children {
		for j, u := range updates {
			if table.children[i].key == u[0] {
				table.children[i] = makeVerStringNode(u[0], u[1])
				seen[j] = true
			}
		}
	}
	for j, u := range updates {
		if !seen[j] {
			table.children = append(table.children, makeVerStringNode(u[0], u[1]))
		}
	}
}

func buildMinimalVersionInfo(fileDesc, exeFilename string) ([]byte, error) {
	fixed := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(fixed[0:], 0xFEEF04BD)  // dwSignature
	le.PutUint32(fixed[4:], 0x00010000)  // dwStrucVersion
	le.PutUint32(fixed[24:], 0x3F)       // dwFileFlagsMask
	le.PutUint32(fixed[32:], 0x00040004) // dwFileOS: VOS_NT_WINDOWS32
	le.PutUint32(fixed[36:], 1)          // dwFileType: VFT_APP

	makeTable := func(code string) peVerNode {
		t := peVerNode{key: code, text: true}
		patchStringTable(&t, fileDesc, exeFilename)
		return t
	}
	translation := []byte{0x09, 0x04, 0xB0, 0x04, 0x04, 0x08, 0xB0, 0x04}
	root := peVerNode{
		key:      "VS_VERSION_INFO",
		value:    fixed,
		valueLen: len(fixed),
		children: []peVerNode{
			{
				key:      "StringFileInfo",
				text:     true,
				children: []peVerNode{makeTable("040904b0"), makeTable("080404b0")},
			},
			{
				key:  "VarFileInfo",
				text: true,
				children: []peVerNode{
					{key: "Translation", value: translation, valueLen: len(translation)},
				},
			},
		},
	}
	return root.encode()
}

// patchVersionInfo parses a Windows VS_VERSIONINFO resource (or builds a
// minimal one when raw is empty) and updates FileDescription, InternalName,
// and OriginalFilename in every StringTable while leaving ProductName,
// ProductVersion, MyGoIdentifier, VS_FIXEDFILEINFO, and VarFileInfo intact.
func patchVersionInfo(raw []byte, fileDesc, exeFilename string) ([]byte, error) {
	if len(raw) == 0 {
		return buildMinimalVersionInfo(fileDesc, exeFilename)
	}
	root, _, err := parseVerNode(raw)
	if err != nil {
		return nil, err
	}
	if root.key != "VS_VERSION_INFO" {
		return nil, fmt.Errorf("unexpected version info root key %q", root.key)
	}
	sfiIdx := -1
	for i := range root.children {
		if root.children[i].key == "StringFileInfo" {
			sfiIdx = i
			break
		}
	}
	if sfiIdx < 0 {
		tbl := peVerNode{key: "040904b0", text: true}
		patchStringTable(&tbl, fileDesc, exeFilename)
		root.children = append(root.children, peVerNode{
			key:      "StringFileInfo",
			text:     true,
			children: []peVerNode{tbl},
		})
	} else {
		sfi := &root.children[sfiIdx]
		if len(sfi.children) == 0 {
			tbl := peVerNode{key: "040904b0", text: true}
			patchStringTable(&tbl, fileDesc, exeFilename)
			sfi.children = append(sfi.children, tbl)
		} else {
			for i := range sfi.children {
				patchStringTable(&sfi.children[i], fileDesc, exeFilename)
			}
		}
	}
	return root.encode()
}
