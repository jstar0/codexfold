// winres writes what Windows shows about a program and what the program asks of
// Windows: its icon, name and version, and its manifest. The go command links a
// file called *_windows_ARCH.syso into the package it is in.
//
//	go run ./scripts/winres -arch amd64 -version 1.2.3 -name "CodexFold setup" -out cmd/x/x_windows_amd64.syso
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"unicode/utf16"

	"github.com/jstar0/codexfold/internal/desktop"
)

// The controls of today's Windows, sharp on every screen, and no administrator
// rights.
const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
  </windowsSettings></application>
</assembly>
`

const (
	typeIcon, typeIconGroup, typeVersion, typeManifest = 3, 14, 16, 24
	english                                            = 0x0409
)

type resource struct {
	kind, id uint32
	data     []byte
}

func main() {
	arch := flag.String("arch", "amd64", "amd64 or arm64")
	version := flag.String("version", "0.0.0", "version")
	name := flag.String("name", "CodexFold", "what Windows calls the program")
	out := flag.String("out", "", "file to write")
	flag.Parse()
	object, err := build(*arch, *version, *name)
	if err == nil {
		err = os.WriteFile(*out, object, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
}

func build(arch, version, name string) ([]byte, error) {
	machine, relative := uint16(0x8664), uint16(3) // IMAGE_REL_AMD64_ADDR32NB
	switch arch {
	case "amd64":
	case "arm64":
		machine, relative = 0xAA64, 2 // IMAGE_REL_ARM64_ADDR32NB
	default:
		return nil, fmt.Errorf("unknown architecture %q", arch)
	}
	// Windows wants the kinds in this order.
	resources := append(icon(desktop.IconFile()), resource{typeVersion, 1, versionInfo(version, name)}, resource{typeManifest, 1, []byte(manifest)})
	section, relocations := lay(resources)

	const header, sectionHeader, symbol, relocation = 20, 40, 18, 10
	at := uint32(header + sectionHeader)
	afterData := at + uint32(len(section))
	symbols := afterData + uint32(len(relocations)*relocation)
	var object bytes.Buffer
	put := func(values ...any) {
		for _, value := range values {
			_ = binary.Write(&object, binary.LittleEndian, value)
		}
	}
	put(machine, uint16(1), uint32(0), symbols, uint32(1), uint16(0), uint16(0))
	put([8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), uint32(0), uint32(len(section)), at, afterData, uint32(0), uint16(len(relocations)), uint16(0), uint32(0x40000040))
	object.Write(section)
	for _, offset := range relocations {
		put(offset, uint32(0), relative)
	}
	put([8]byte{'.', 'r', 's', 'r', 'c'}, uint32(0), int16(1), uint16(0), uint8(3), uint8(0))
	put(uint32(4)) // an empty string table
	return object.Bytes(), nil
}

// lay builds the section: a tree of kind, number and language, then where each
// resource is, then the resources. It returns the places that hold addresses.
func lay(resources []resource) (section []byte, relocations []uint32) {
	const directory, entry, place = 16, 8, 16
	var kinds [][]resource
	for _, one := range resources {
		if last := len(kinds) - 1; last >= 0 && kinds[last][0].kind == one.kind {
			kinds[last] = append(kinds[last], one)
		} else {
			kinds = append(kinds, []resource{one})
		}
	}
	u32 := func(value uint32) { section = binary.LittleEndian.AppendUint32(section, value) }
	table := func(entries int) {
		u32(0)
		u32(0)
		u32(0)
		section = binary.LittleEndian.AppendUint16(section, 0)
		section = binary.LittleEndian.AppendUint16(section, uint16(entries))
	}
	const deeper = 1 << 31
	numbers := uint32(directory + entry*len(kinds))
	languages := numbers + uint32(directory*len(kinds)+entry*len(resources))
	places := languages + uint32((directory+entry)*len(resources))
	data := places + uint32(place*len(resources))

	table(len(kinds))
	next := numbers
	for _, kind := range kinds {
		u32(kind[0].kind)
		u32(next | deeper)
		next += uint32(directory + entry*len(kind))
	}
	next = languages
	for _, kind := range kinds {
		table(len(kind))
		for _, one := range kind {
			u32(one.id)
			u32(next | deeper)
			next += directory + entry
		}
	}
	for i := range resources {
		table(1)
		u32(english)
		u32(places + uint32(i*place))
	}
	next = data
	for _, one := range resources {
		relocations = append(relocations, uint32(len(section)))
		u32(next)
		u32(uint32(len(one.data)))
		u32(0)
		u32(0)
		next += (uint32(len(one.data)) + 7) &^ 7
	}
	for _, one := range resources {
		section = append(section, one.data...)
		for len(section)%8 != 0 {
			section = append(section, 0)
		}
	}
	return section, relocations
}

// icon turns a .ico file into resources: the pictures and a list of them.
func icon(file []byte) []resource {
	count := int(binary.LittleEndian.Uint16(file[4:]))
	group := append([]byte{}, file[:6]...)
	var resources []resource
	for i := range count {
		entry := file[6+16*i : 6+16*(i+1)]
		size, offset := binary.LittleEndian.Uint32(entry[8:]), binary.LittleEndian.Uint32(entry[12:])
		resources = append(resources, resource{typeIcon, uint32(i + 1), file[offset : offset+size]})
		group = append(group, entry[:12]...)
		group = binary.LittleEndian.AppendUint16(group, uint16(i+1))
	}
	return append(resources, resource{typeIconGroup, 1, group})
}

var numbers = regexp.MustCompile(`\d+`)

// versionInfo writes a VS_VERSIONINFO.
func versionInfo(version, name string) []byte {
	var parts [4]uint16
	for i, number := range numbers.FindAllString(version, 3) {
		value, _ := strconv.ParseUint(number, 10, 16)
		parts[i] = uint16(value)
	}
	high, low := uint32(parts[0])<<16|uint32(parts[1]), uint32(parts[2])<<16
	var fixed []byte
	for _, value := range []uint32{0xFEEF04BD, 0x00010000, high, low, high, low, 0x3F, 0, 0x40004, 1, 0, 0, 0} {
		fixed = binary.LittleEndian.AppendUint32(fixed, value)
	}
	var strings [][]byte
	for _, one := range [][2]string{
		{"CompanyName", "CodexFold"}, {"FileDescription", name}, {"FileVersion", version},
		{"LegalCopyright", "Apache-2.0. The setup includes WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos"},
		{"ProductName", "CodexFold"}, {"ProductVersion", version},
	} {
		value := wide(one[1])
		strings = append(strings, block(one[0], value, len(value)/2, true))
	}
	return block("VS_VERSION_INFO", fixed, len(fixed), false,
		block("StringFileInfo", nil, 0, true, block("040904B0", nil, 0, true, strings...)),
		block("VarFileInfo", nil, 0, true, block("Translation", []byte{0x09, 0x04, 0xB0, 0x04}, 4, false)))
}

func block(key string, value []byte, valueLength int, text bool, children ...[]byte) []byte {
	kind := uint16(0)
	if text {
		kind = 1
	}
	out := make([]byte, 6)
	align := func() {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	out = append(out, wide(key)...)
	align()
	out = append(out, value...)
	for _, child := range children {
		align()
		out = append(out, child...)
	}
	binary.LittleEndian.PutUint16(out, uint16(len(out)))
	binary.LittleEndian.PutUint16(out[2:], uint16(valueLength))
	binary.LittleEndian.PutUint16(out[4:], kind)
	return out
}

func wide(text string) []byte {
	var out []byte
	for _, unit := range append(utf16.Encode([]rune(text)), 0) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}
