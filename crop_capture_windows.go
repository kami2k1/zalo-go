//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"image"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winSMXVirtual   = 76
	winSMYVirtual   = 77
	winSMCXVirtual  = 78
	winSMCYVirtual  = 79
	winSRCCOPY      = 0x00CC0020
	winDIBRGBColors = 0
	winCFDIB        = 8
	winGMEMMoveable = 0x0002
)

type cropBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

func desktopCaptureBounds() image.Rectangle {
	metrics := windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")
	metric := func(id uintptr) int { v, _, _ := metrics.Call(id); return int(int32(v)) }
	x, y := metric(winSMXVirtual), metric(winSMYVirtual)
	return image.Rect(x, y, x+metric(winSMCXVirtual), y+metric(winSMCYVirtual))
}

// captureOSDesktopImage captures the entire virtual desktop via GDI BitBlt
// into an opaque top-down image.NRGBA with zero GDI handle leaks.
func captureOSDesktopImage() (*image.NRGBA, error) {
	user := windows.NewLazySystemDLL("user32.dll")
	gdi := windows.NewLazySystemDLL("gdi32.dll")

	getDC := user.NewProc("GetDC")
	releaseDC := user.NewProc("ReleaseDC")
	createCompatDC := gdi.NewProc("CreateCompatibleDC")
	deleteDC := gdi.NewProc("DeleteDC")
	createCompatBmp := gdi.NewProc("CreateCompatibleBitmap")
	selectObj := gdi.NewProc("SelectObject")
	deleteObj := gdi.NewProc("DeleteObject")
	bitBlt := gdi.NewProc("BitBlt")
	getDIBits := gdi.NewProc("GetDIBits")

	bounds := desktopCaptureBounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < 1 || h < 1 || w > maxViewerDim || h > maxViewerDim || int64(w)*int64(h) > maxViewerPixels {
		return nil, errors.New("unsupported desktop dimensions")
	}

	screenDC, _, _ := getDC.Call(0)
	if screenDC == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer releaseDC.Call(0, screenDC)

	memDC, _, _ := createCompatDC.Call(screenDC)
	if memDC == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	defer deleteDC.Call(memDC)

	bmp, _, _ := createCompatBmp.Call(screenDC, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, errors.New("CreateCompatibleBitmap failed")
	}
	defer deleteObj.Call(bmp)

	oldObj, _, _ := selectObj.Call(memDC, bmp)
	if oldObj == 0 || oldObj == ^uintptr(0) {
		return nil, errors.New("SelectObject failed")
	}

	ok, _, _ := bitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screenDC, uintptr(bounds.Min.X), uintptr(bounds.Min.Y), winSRCCOPY|0x40000000)
	// GetDIBits requires the bitmap to be deselected first.
	selectObj.Call(memDC, oldObj)
	if ok == 0 {
		return nil, errors.New("BitBlt failed")
	}

	bi := cropBitmapInfoHeader{
		Size:     uint32(unsafe.Sizeof(cropBitmapInfoHeader{})),
		Width:    int32(w),
		Height:   -int32(h), // negative = top-down scanlines
		Planes:   1,
		BitCount: 32,
	}
	bgra := make([]byte, w*h*4)
	lines, _, _ := getDIBits.Call(
		memDC,
		bmp,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&bgra[0])),
		uintptr(unsafe.Pointer(&bi)),
		winDIBRGBColors,
	)
	runtime.KeepAlive(bgra)
	runtime.KeepAlive(&bi)
	if int(lines) != h {
		return nil, errors.New("GetDIBits failed")
	}

	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(bgra); i += 4 {
		im.Pix[i] = bgra[i+2]   // R
		im.Pix[i+1] = bgra[i+1] // G
		im.Pix[i+2] = bgra[i]   // B
		im.Pix[i+3] = 255       // opaque desktop capture
	}
	return im, nil
}

// copyNRGBAToOSClipboard writes an image.NRGBA to the Windows clipboard as CF_DIB.
func copyNRGBAToOSClipboard(im *image.NRGBA) error {
	if im == nil {
		return errors.New("nil image")
	}
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 || int64(w)*int64(h) > maxViewerPixels {
		return errors.New("invalid image bounds")
	}
	const hdrSize = 40
	pixBytes := w * h * 4
	dib := make([]byte, hdrSize+pixBytes)
	binary.LittleEndian.PutUint32(dib[0:4], hdrSize)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(int32(w)))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(int32(h))) // positive = bottom-up DIB
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 32)
	binary.LittleEndian.PutUint32(dib[20:24], uint32(pixBytes))

	dst := dib[hdrSize:]
	for y := 0; y < h; y++ {
		srcY := h - 1 - y
		off := im.PixOffset(b.Min.X, b.Min.Y+srcY)
		srcRow := im.Pix[off : off+w*4]
		dstRow := dst[y*w*4 : (y+1)*w*4]
		for x := 0; x < w; x++ {
			si := x * 4
			dstRow[si] = srcRow[si+2]   // B
			dstRow[si+1] = srcRow[si+1] // G
			dstRow[si+2] = srcRow[si]   // R
			dstRow[si+3] = srcRow[si+3] // A
		}
	}

	user := windows.NewLazySystemDLL("user32.dll")
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	openClip := user.NewProc("OpenClipboard")
	closeClip := user.NewProc("CloseClipboard")
	emptyClip := user.NewProc("EmptyClipboard")
	setClip := user.NewProc("SetClipboardData")
	globalAlloc := kernel.NewProc("GlobalAlloc")
	globalLock := kernel.NewProc("GlobalLock")
	globalUnlock := kernel.NewProc("GlobalUnlock")
	globalFree := kernel.NewProc("GlobalFree")
	rtlMove := kernel.NewProc("RtlMoveMemory")

	hMem, _, _ := globalAlloc.Call(winGMEMMoveable, uintptr(len(dib)))
	if hMem == 0 {
		return errors.New("GlobalAlloc failed")
	}
	ptr, _, _ := globalLock.Call(hMem)
	if ptr == 0 {
		globalFree.Call(hMem)
		return errors.New("GlobalLock failed")
	}
	rtlMove.Call(ptr, uintptr(unsafe.Pointer(&dib[0])), uintptr(len(dib)))
	runtime.KeepAlive(dib)
	globalUnlock.Call(hMem)

	if ok, _, _ := openClip.Call(0); ok == 0 {
		globalFree.Call(hMem)
		return errors.New("OpenClipboard failed")
	}
	defer closeClip.Call()
	emptyClip.Call()
	if res, _, _ := setClip.Call(winCFDIB, hMem); res == 0 {
		globalFree.Call(hMem)
		return errors.New("SetClipboardData failed")
	}
	return nil
}
