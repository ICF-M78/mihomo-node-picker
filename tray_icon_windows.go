package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"image/png"
	"math"
	"runtime"
	"unsafe"
)

//go:embed macos/StatusIcon.png
var trayIconPNG []byte

// Render the existing ladder artwork on the requested white circle.
func createTrayIcon() (uintptr, error) {
	source, err := png.Decode(bytes.NewReader(trayIconPNG))
	if err != nil {
		return 0, err
	}
	const size = 32
	const headerSize = 40
	const pixelSize = size * size * 4
	const maskSize = size * 4
	data := make([]byte, headerSize+pixelSize+maskSize)
	binary.LittleEndian.PutUint32(data[0:], headerSize)
	binary.LittleEndian.PutUint32(data[4:], size)
	binary.LittleEndian.PutUint32(data[8:], size*2)
	binary.LittleEndian.PutUint16(data[12:], 1)
	binary.LittleEndian.PutUint16(data[14:], 32)
	bounds := source.Bounds()
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			ink := uint32(0)
			if x >= 4 && x < 28 && y >= 5 && y < 26 {
				r, g, b, a := source.At(bounds.Min.X+(x-4)*bounds.Dx()/24, bounds.Min.Y+(y-5)*bounds.Dy()/21).RGBA()
				ink = a - (r+g+b)/3
			}
			offset := headerSize + ((size-1-y)*size+x)*4
			shade := byte(255 - 255*ink/65535)
			data[offset] = shade
			data[offset+1] = shade
			data[offset+2] = shade
			distance := math.Hypot(float64(x)+0.5-size/2, float64(y)+0.5-size/2)
			coverage := math.Max(0, math.Min(1, size/2-distance))
			data[offset+3] = byte(255 * coverage)
		}
	}
	icon, _, err := user32.NewProc("CreateIconFromResourceEx").Call(
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x00030000, size, size, 0,
	)
	runtime.KeepAlive(data)
	if icon == 0 {
		return 0, fmt.Errorf("创建托盘图标: %w", err)
	}
	return icon, nil
}
