package win

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32i      = windows.NewLazySystemDLL("shell32.dll")
	user32i       = windows.NewLazySystemDLL("user32.dll")
	gdi32i        = windows.NewLazySystemDLL("gdi32.dll")
	ole32i        = windows.NewLazySystemDLL("ole32.dll")
	shGetFileInfo = shell32i.NewProc("SHGetFileInfoW")
	getIconInfo   = user32i.NewProc("GetIconInfo")
	destroyIcon   = user32i.NewProc("DestroyIcon")
	getDC         = user32i.NewProc("GetDC")
	releaseDC     = user32i.NewProc("ReleaseDC")
	getObject     = gdi32i.NewProc("GetObjectW")
	getDIBits     = gdi32i.NewProc("GetDIBits")
	deleteObject  = gdi32i.NewProc("DeleteObject")
	coInitialize  = ole32i.NewProc("CoInitializeEx")
	coUninitial   = ole32i.NewProc("CoUninitialize")
)

type shFileInfo struct {
	icon        uintptr
	index       int32
	attributes  uint32
	displayName [260]uint16
	typeName    [80]uint16
}

type iconInfo struct {
	isIcon      int32
	x, y        uint32
	mask, color uintptr
}

type gdiBitmap struct {
	typ, width, height, widthBytes int32
	planes, bits                   uint16
	data                           uintptr
}

type bitmapHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xppm, yppm    int32
	used, needed  uint32
}

// bitmapPixels returns a bitmap as top-down 32-bit BGRA.
func bitmapPixels(dc, bmp uintptr, w, h int) []byte {
	// The structure is followed by room for a colour table.
	var info struct {
		h      bitmapHeader
		colors [256]uint32
	}
	info.h = bitmapHeader{size: uint32(unsafe.Sizeof(info.h)), width: int32(w), height: int32(-h), planes: 1, bits: 32}
	out := make([]byte, w*h*4)
	if r, _, _ := getDIBits.Call(dc, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&info)), 0); r == 0 {
		return nil
	}
	return out
}

// IconPNG returns the icon Explorer shows for a program, or nil.
func IconPNG(path string) []byte {
	if path == "" {
		return nil
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitialize.Call(0, 2 /* apartment threaded */); r == 0 || r == 1 {
		defer coUninitial.Call()
	}
	var fi shFileInfo
	const shgfiIcon, shgfiLargeIcon = 0x100, 0
	r, _, _ := shGetFileInfo.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&fi)), unsafe.Sizeof(fi), shgfiIcon|shgfiLargeIcon)
	if r == 0 || fi.icon == 0 {
		return nil
	}
	defer destroyIcon.Call(fi.icon)

	var ii iconInfo
	if r, _, _ := getIconInfo.Call(fi.icon, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer deleteObject.Call(ii.mask)
	if ii.color == 0 {
		return nil // monochrome icon
	}
	defer deleteObject.Call(ii.color)

	var bm gdiBitmap
	getObject.Call(ii.color, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	w, h := int(bm.width), int(bm.height)
	if w <= 0 || h <= 0 || w > 256 || h > 256 {
		return nil
	}
	dc, _, _ := getDC.Call(0)
	defer releaseDC.Call(0, dc)
	px := bitmapPixels(dc, ii.color, w, h)
	if px == nil {
		return nil
	}
	alpha := false
	for i := 3; i < len(px); i += 4 {
		if px[i] != 0 {
			alpha = true
			break
		}
	}
	var mask []byte
	if !alpha { // old icons keep transparency in the mask
		mask = bitmapPixels(dc, ii.mask, w, h)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(px); i += 4 {
		a := px[i+3]
		if !alpha {
			a = 255
			if mask != nil && mask[i] != 0 {
				a = 0
			}
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px[i+2], px[i+1], px[i], a
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}
