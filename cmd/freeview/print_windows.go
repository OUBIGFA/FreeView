//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comdlg32          = windows.NewLazySystemDLL("comdlg32.dll")
	gdi32             = windows.NewLazySystemDLL("gdi32.dll")
	procPrintDlgW     = comdlg32.NewProc("PrintDlgW")
	procCommDlgError  = comdlg32.NewProc("CommDlgExtendedError")
	procResetDCW      = gdi32.NewProc("ResetDCW")
	procDeleteDC      = gdi32.NewProc("DeleteDC")
	procStartDocW     = gdi32.NewProc("StartDocW")
	procEndDoc        = gdi32.NewProc("EndDoc")
	procAbortDoc      = gdi32.NewProc("AbortDoc")
	procStartPage     = gdi32.NewProc("StartPage")
	procEndPage       = gdi32.NewProc("EndPage")
	procGetDeviceCaps = gdi32.NewProc("GetDeviceCaps")
	procSetMapMode    = gdi32.NewProc("SetMapMode")
	procStretchDIBits = gdi32.NewProc("StretchDIBits")
	procGlobalLock    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock  = kernel32.NewProc("GlobalUnlock")
	procGlobalFree    = kernel32.NewProc("GlobalFree")
	procGlobalSize    = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory = kernel32.NewProc("RtlMoveMemory")
)

type printDlgW struct {
	Size           uint32
	Owner          windows.Handle
	DevMode        uintptr
	DevNames       uintptr
	DC             windows.Handle
	Flags          uint32
	FromPage       uint16
	ToPage         uint16
	MinPage        uint16
	MaxPage        uint16
	Copies         uint16
	Instance       windows.Handle
	CustData       uintptr
	PrintHook      uintptr
	SetupHook      uintptr
	PrintTemplate  *uint16
	SetupTemplate  *uint16
	PrintTemplateH windows.Handle
	SetupTemplateH windows.Handle
}

type docInfoW struct {
	Size     int32
	DocName  *uint16
	Output   *uint16
	DataType *uint16
	FWType   uint32
}

type bitmapInfoHeader struct {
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

const (
	pdReturnDC           = 0x00000100
	pdNoSelection        = 0x00000004
	pdNoPageNumbers      = 0x00000008
	pdUseDevMode         = 0x00040000
	pdHidePrintToFile    = 0x00100000
	pdNoCurrentPage      = 0x00800000
	pdDisablePrintToFile = 0x00080000

	dmOrientationField = 0x00000001
	dmPaperSizeField   = 0x00000002
	dmPaperLengthField = 0x00000004
	dmPaperWidthField  = 0x00000008
	dmOrientPortrait   = 1
	dmOrientLandscape  = 2

	dcHorzResolution  = 8
	dcVertResolution  = 10
	dcLogPixelsX      = 88
	dcLogPixelsY      = 90
	dcPhysicalWidth   = 110
	dcPhysicalHeight  = 111
	dcPhysicalOffsetX = 112
	dcPhysicalOffsetY = 113

	mmText           = 1
	biRGB            = 0
	dibRGBA          = 0
	sourceCopy       = 0x00cc0020
	printDlgResultOK = 1
)

func printToWindows(request printRequest, progress func(done, total int)) (bool, error) {
	if len(request.Sources) == 0 {
		return false, fmt.Errorf("no images selected")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return false, fmt.Errorf("initialize print dialog: %w", err)
	}
	defer windows.CoUninitialize()

	dialog := printDlgW{
		Size:  uint32(unsafe.Sizeof(printDlgW{})),
		Owner: windows.Handle(request.Owner), Copies: 1,
		Flags: pdReturnDC | pdNoSelection | pdNoPageNumbers | pdUseDevMode | pdHidePrintToFile | pdDisablePrintToFile | pdNoCurrentPage,
	}
	result, _, _ := procPrintDlgW.Call(uintptr(unsafe.Pointer(&dialog)))
	defer freePrintDialogMemory(&dialog)
	if result == 0 {
		code, _, _ := procCommDlgError.Call()
		if code == 0 {
			return false, nil
		}
		return false, fmt.Errorf("choose printer: %w", syscall.Errno(code))
	}
	if result != printDlgResultOK || dialog.DC == 0 {
		return false, fmt.Errorf("choose printer: unexpected dialog result")
	}
	defer func() { procDeleteDC.Call(uintptr(dialog.DC)) }()

	if err := printPages(&dialog, request, nil, progress); err != nil {
		return true, err
	}
	return true, nil
}

func freePrintDialogMemory(dialog *printDlgW) {
	if dialog.DevMode != 0 {
		procGlobalFree.Call(dialog.DevMode)
		dialog.DevMode = 0
	}
	if dialog.DevNames != 0 {
		procGlobalFree.Call(dialog.DevNames)
		dialog.DevNames = 0
	}
}

func configurePrintDevice(dialog *printDlgW, paper string, landscape bool) error {
	if dialog.DevMode == 0 {
		return fmt.Errorf("read printer configuration: the print dialog returned no configuration")
	}
	size, _, _ := procGlobalSize.Call(dialog.DevMode)
	if size < 96 {
		return fmt.Errorf("read printer configuration: invalid device mode size %d", size)
	}
	pointer, _, lockErr := procGlobalLock.Call(dialog.DevMode)
	if pointer == 0 {
		return fmt.Errorf("read printer configuration: %w", lockErr)
	}
	defer procGlobalUnlock.Call(dialog.DevMode)

	// DEVMODE.dmFields, dmOrientation and dmPaperSize are contiguous at
	// these offsets. Copy through Win32 so go vet does not treat the uintptr
	// returned by GlobalLock as a Go pointer.
	devMode := make([]byte, 8)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&devMode[0])), pointer+72, uintptr(len(devMode)))
	fields := binary.LittleEndian.Uint32(devMode[0:4])
	fields &^= dmPaperLengthField | dmPaperWidthField
	fields |= dmOrientationField | dmPaperSizeField
	binary.LittleEndian.PutUint32(devMode[0:4], fields)
	if landscape {
		binary.LittleEndian.PutUint16(devMode[4:6], dmOrientLandscape)
	} else {
		binary.LittleEndian.PutUint16(devMode[4:6], dmOrientPortrait)
	}
	switch paper {
	case "a3":
		binary.LittleEndian.PutUint16(devMode[6:8], 8)
	case "letter":
		binary.LittleEndian.PutUint16(devMode[6:8], 1)
	default:
		binary.LittleEndian.PutUint16(devMode[6:8], 9)
	}
	procRtlMoveMemory.Call(pointer+72, uintptr(unsafe.Pointer(&devMode[0])), uintptr(len(devMode)))

	updated, _, resetErr := procResetDCW.Call(uintptr(dialog.DC), pointer)
	if updated == 0 {
		return fmt.Errorf("apply paper and orientation: %w", resetErr)
	}
	dialog.DC = windows.Handle(updated)
	return nil
}

// A single document can contain both portrait and landscape pages. ResetDC
// is permitted only outside a StartPage/EndPage pair. The optional output is
// passed to DOCINFO for file-backed print devices.
func printPages(dialog *printDlgW, request printRequest, output *uint16, progress func(done, total int)) error {
	name, err := windows.UTF16PtrFromString("FreeView")
	if err != nil {
		return err
	}
	info := docInfoW{Size: int32(unsafe.Sizeof(docInfoW{})), DocName: name, Output: output}
	started, landscape := false, false
	defer func() {
		if started {
			procAbortDoc.Call(uintptr(dialog.DC))
		}
	}()
	total := len(request.Sources)
	for index, source := range request.Sources {
		data, err := source.read()
		if err != nil {
			return fmt.Errorf("%s: %w", source.label(), err)
		}
		pixels, err := decodeWorkImage(data, source.item.Name)
		if err != nil {
			return fmt.Errorf("%s: %w", source.label(), err)
		}
		if next := landscapeFor(request.Orientation, pixels); !started || next != landscape {
			if err := configurePrintDevice(dialog, request.Paper, next); err != nil {
				return err
			}
			landscape = next
		}
		dc := dialog.DC
		if !started {
			if job, _, e := procStartDocW.Call(uintptr(dc), uintptr(unsafe.Pointer(&info))); int32(job) <= 0 {
				return fmt.Errorf("start print job: %w", e)
			}
			started = true
			if progress != nil {
				progress(0, total)
			}
		}
		if ok, _, e := procStartPage.Call(uintptr(dc)); int32(ok) <= 0 {
			return fmt.Errorf("start page %d: %w", index+1, e)
		}
		if err := drawPrintPage(dc, pixels, request); err != nil {
			return fmt.Errorf("draw page %d: %w", index+1, err)
		}
		if ok, _, e := procEndPage.Call(uintptr(dc)); int32(ok) <= 0 {
			return fmt.Errorf("finish page %d: %w", index+1, e)
		}
		if progress != nil {
			progress(index+1, total)
		}
	}
	if ok, _, e := procEndDoc.Call(uintptr(dialog.DC)); int32(ok) <= 0 {
		return fmt.Errorf("finish print job: %w", e)
	}
	started = false
	return nil
}

func drawPrintPage(dc windows.Handle, pixels *image.RGBA, request printRequest) error {
	procSetMapMode.Call(uintptr(dc), mmText)
	dpiX, dpiY := deviceCap(dc, dcLogPixelsX), deviceCap(dc, dcLogPixelsY)
	if dpiX <= 0 || dpiY <= 0 {
		return fmt.Errorf("invalid printer resolution")
	}
	// Margins are relative to the physical sheet. Clamp each edge to
	// the printer's actual imageable area without adding its margin twice.
	axis := func(dpi, physical, offset, printable int) (int, int) {
		margin := int(math.Round(request.MarginMM * float64(dpi) / 25.4))
		return max(0, margin-offset), min(printable, physical-margin-offset)
	}
	x0, x1 := axis(dpiX, deviceCap(dc, dcPhysicalWidth), deviceCap(dc, dcPhysicalOffsetX), deviceCap(dc, dcHorzResolution))
	y0, y1 := axis(dpiY, deviceCap(dc, dcPhysicalHeight), deviceCap(dc, dcPhysicalOffsetY), deviceCap(dc, dcVertResolution))
	area := image.Rectangle{Min: image.Pt(x0, y0), Max: image.Pt(x1, y1)}
	if area.Empty() {
		return fmt.Errorf("page margins leave no printable area")
	}
	src, dst := printPlacement(pixels.Bounds(), area, dpiX, dpiY, request.Fill)
	buffer := compositeOnWhite(pixels.SubImage(src).(*image.RGBA))
	return stretchDIB(dc, buffer, src.Dx(), src.Dy(), dst.Min.X, dst.Min.Y, dst.Dx(), dst.Dy())
}

// With Fit the destination shrinks, with Fill the source is center-cropped.
// Account for devices whose vertical and horizontal resolutions differ.
func printPlacement(src, dst image.Rectangle, dpiX, dpiY int, fill bool) (image.Rectangle, image.Rectangle) {
	center := func(r image.Rectangle, w, h float64) image.Rectangle {
		size := image.Pt(min(r.Dx(), max(1, int(math.Round(w)))), min(r.Dy(), max(1, int(math.Round(h)))))
		start := r.Min.Add(r.Size().Sub(size).Div(2))
		return image.Rectangle{Min: start, Max: start.Add(size)}
	}
	sx, sy := float64(dst.Dx())/float64(dpiX), float64(dst.Dy())/float64(dpiY)
	x, y := float64(src.Dx()), float64(src.Dy())
	if fill {
		scale := max(sx/x, sy/y)
		src = center(src, sx/scale, sy/scale)
	} else {
		scale := min(sx/x, sy/y)
		dst = center(dst, x*scale*float64(dpiX), y*scale*float64(dpiY))
	}
	return src, dst
}

func compositeOnWhite(src *image.RGBA) []byte {
	width, height := src.Rect.Dx(), src.Rect.Dy()
	out := make([]byte, width*height*4)
	rowBytes := width * 4
	for y := 0; y < height; y++ {
		sourceRow := src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+y):]
		targetRow := out[y*rowBytes : (y+1)*rowBytes]
		for x := 0; x < width; x++ {
			source := sourceRow[x*4 : x*4+4]
			target := targetRow[x*4 : x*4+4]
			// RGBA already contains premultiplied channels.
			white := 255 - source[3]
			target[0] = source[2] + white
			target[1] = source[1] + white
			target[2] = source[0] + white
			target[3] = 255
		}
	}
	return out
}

func stretchDIB(dc windows.Handle, bits []byte, sourceWidth, sourceHeight, left, top, targetWidth, targetHeight int) error {
	if len(bits) < sourceWidth*sourceHeight*4 {
		return fmt.Errorf("invalid raster size")
	}
	header := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(sourceWidth),
		Height:      -int32(sourceHeight),
		Planes:      1,
		BitCount:    32,
		Compression: biRGB,
		SizeImage:   uint32(len(bits)),
	}
	result, _, callErr := procStretchDIBits.Call(
		uintptr(dc),
		uintptr(left), uintptr(top), uintptr(targetWidth), uintptr(targetHeight),
		0, 0, uintptr(sourceWidth), uintptr(sourceHeight),
		uintptr(unsafe.Pointer(&bits[0])), uintptr(unsafe.Pointer(&header)), dibRGBA, sourceCopy,
	)
	if int32(result) <= 0 {
		return fmt.Errorf("StretchDIBits: %w", callErr)
	}
	return nil
}

func deviceCap(dc windows.Handle, index int) int {
	value, _, _ := procGetDeviceCaps.Call(uintptr(dc), uintptr(index))
	return int(int32(value))
}
