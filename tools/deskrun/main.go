//go:build windows

// Command deskrun runs a desktop test of FreeView on a private Windows
// desktop, so the test never takes the user's screen, focus, mouse or
// keyboard. It starts the program there, posts window messages to its
// main nsgo window as a script says and saves PrintWindow captures.
//
// Usage: go run ./tools/deskrun <script> <exe> [args...]
//
// Script lines:
//
//	sleep <ms>                       wait
//	post <msg> <wparam> <lparam>     PostMessage to the main window
//	opost <msg> <wparam> <lparam>    PostMessage to the other visible nsgo window
//	responsive main|other           fail if the window cannot answer within one second
//	other true|false                assert whether another nsgo window is visible
//	mouse <msg> <wparam> <x> <y>     a mouse message at client x, y (wheel messages get screen coordinates)
//	shot <file.png>                  capture the main window's client area
//	keypixel <vk> <x> <y> <rrggbb> <timeout-ms>  press a key and time until the client pixel has that color (tolerance 3)
//	shotall <prefix>                 capture every visible nsgo window of the process
//	list                             print the process's top-level windows, visible or not and topmost or not
//	topmost true|false               assert every visible nsgo window's topmost state
//	alive [true|false]               print, optionally assert, whether the process still runs
//	exited <timeout-ms>              wait for process exit and fail on timeout
//	mem                              print the process's working set, private bytes and CPU time so far
//	state                            print whether the window is topmost, its frame's height beyond the client area (0: no title bar) and its position
//	active true|false                assert the main window owns activation and keyboard focus on its desktop
//	omouse <msg> <wparam> <x> <y>    mouse, to the other visible nsgo window (such as the preferences)
//	oshot <file.png>                 shot, of the other visible nsgo window
//	frame main|other <x> <y> <w> <h>  move and size the main window, or another visible nsgo window, in screen pixels (SetWindowPos)
//	hit <x> <y>                      print WM_NCHITTEST at client x, y (2: HTCAPTION, drags the window)
//	launch <ms> [args...]            start the exe again with args, wait ms and print whether that run still runs (false: it handed its launch to the first)
//
// Posted messages bypass the system's input state: keys arrive without
// modifiers held, so shortcuts with Ctrl or Shift cannot be tested here.
package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	gdi32               = syscall.NewLazyDLL("gdi32.dll")
	kernel              = syscall.NewLazyDLL("kernel32.dll")
	pCreateDesktop      = user32.NewProc("CreateDesktopW")
	pCloseDesktop       = user32.NewProc("CloseDesktop")
	pSetThreadDesktop   = user32.NewProc("SetThreadDesktop")
	pGetThreadDesktop   = user32.NewProc("GetThreadDesktop")
	pEnumDesktopWindows = user32.NewProc("EnumDesktopWindows")
	pGetTid             = user32.NewProc("GetWindowThreadProcessId")
	pPost               = user32.NewProc("PostMessageW")
	pIsVisible          = user32.NewProc("IsWindowVisible")
	pGetClientRect      = user32.NewProc("GetClientRect")
	pGetDC              = user32.NewProc("GetDC")
	pReleaseDC          = user32.NewProc("ReleaseDC")
	pPrintWindow        = user32.NewProc("PrintWindow")
	pCreateCompatDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIB          = gdi32.NewProc("CreateDIBSection")
	pSelect             = gdi32.NewProc("SelectObject")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pDeleteObj          = gdi32.NewProc("DeleteObject")
	pCreateProcess      = kernel.NewProc("CreateProcessW")
	pTerminate          = kernel.NewProc("TerminateProcess")
	pGetClassName       = user32.NewProc("GetClassNameW")
	pClientToScreen     = user32.NewProc("ClientToScreen")
	pGetWindowRect      = user32.NewProc("GetWindowRect")
	pGetWindowLong      = user32.NewProc("GetWindowLongPtrW")
	pSend               = user32.NewProc("SendMessageW")
	pSendTimeout        = user32.NewProc("SendMessageTimeoutW")
	pSetWindowPos       = user32.NewProc("SetWindowPos")
	pGetGUIThreadInfo   = user32.NewProc("GetGUIThreadInfo")
)

type startupInfo struct {
	Cb                                              uint32
	_                                               *uint16
	Desktop                                         *uint16
	Title                                           *uint16
	X, Y, XSize, YSize, XCount, YCount, Fill, Flags uint32
	ShowWindow, _                                   uint16
	_                                               *byte
	StdIn, StdOut, StdErr                           syscall.Handle
}
type procInfo struct {
	Process, Thread syscall.Handle
	Pid, Tid        uint32
}

func main() {
	// usage: deskrun <script> <exe> [args...]; script lines: sleep ms | shot file | post msg wparam lparam | key vk
	script, _ := os.ReadFile(os.Args[1])
	name, _ := syscall.UTF16PtrFromString(fmt.Sprintf("freeview-test-%d", os.Getpid()))
	hdesk, _, err := pCreateDesktop.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x10000000, 0)
	if hdesk == 0 {
		panic(err)
	}
	defer pCloseDesktop.Call(hdesk)
	// Read activation on the private desktop too. This binds only the
	// driver's thread; it never changes the user's input desktop.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tid, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
	previous, _, _ := pGetThreadDesktop.Call(tid)
	if ok, _, err := pSetThreadDesktop.Call(hdesk); ok == 0 {
		panic(err)
	}
	defer pSetThreadDesktop.Call(previous)
	var si startupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = name
	cmd := `"` + os.Args[2] + `"`
	for _, a := range os.Args[3:] {
		cmd += ` "` + a + `"`
	}
	cl, _ := syscall.UTF16PtrFromString(cmd)
	var pi procInfo
	started := time.Now()
	r, _, err := pCreateProcess.Call(0, uintptr(unsafe.Pointer(cl)), 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r == 0 {
		panic(err)
	}
	defer pTerminate.Call(uintptr(pi.Process), 0)
	var hwnd uintptr
	// One callback for the whole wait: Go never frees callbacks.
	find := syscall.NewCallback(func(h, _ uintptr) uintptr {
		var p uint32
		pGetTid.Call(h, uintptr(unsafe.Pointer(&p)))
		v, _, _ := pIsVisible.Call(h)
		var cn [64]uint16
		pGetClassName.Call(h, uintptr(unsafe.Pointer(&cn[0])), 64)
		if p == pi.Pid && v != 0 && syscall.UTF16ToString(cn[:]) == "NsgoWindow" {
			hwnd = h
			return 0
		}
		return 1
	})
	// Polled every 5 ms, so "visible after" measures the start: FreeView
	// shows its window once the image it opens with is on screen.
	for i := 0; i < 2000 && hwnd == 0; i++ {
		time.Sleep(5 * time.Millisecond)
		pEnumDesktopWindows.Call(hdesk, find, 0)
	}
	fmt.Println("hwnd", hwnd, "visible after", time.Since(started).Milliseconds(), "ms")
	for _, line := range strings.Split(string(script), "\n") {
		// other is the process's visible nsgo window besides the main one.
		other := func() (target uintptr) {
			cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
				var p uint32
				pGetTid.Call(h, uintptr(unsafe.Pointer(&p)))
				var cn [64]uint16
				pGetClassName.Call(h, uintptr(unsafe.Pointer(&cn[0])), 64)
				v, _, _ := pIsVisible.Call(h)
				if p == pi.Pid && v != 0 && h != hwnd && syscall.UTF16ToString(cn[:]) == "NsgoWindow" {
					target = h
					return 0
				}
				return 1
			})
			pEnumDesktopWindows.Call(hdesk, cb, 0)
			return target
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		n := func(i int) uintptr { v, _ := strconv.ParseInt(f[i], 0, 64); return uintptr(v) }
		switch f[0] {
		case "launch":
			cmd := `"` + os.Args[2] + `"`
			for _, a := range f[2:] {
				cmd += ` "` + a + `"`
			}
			cl, _ := syscall.UTF16PtrFromString(cmd)
			var pi2 procInfo
			if r, _, err := pCreateProcess.Call(0, uintptr(unsafe.Pointer(cl)), 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi2))); r == 0 {
				panic(err)
			}
			defer pTerminate.Call(uintptr(pi2.Process), 0)
			time.Sleep(time.Duration(n(1)) * time.Millisecond)
			r, _, _ := kernel.NewProc("WaitForSingleObject").Call(uintptr(pi2.Process), 0)
			fmt.Println("launch alive", r == 0x102)
		case "sleep":
			time.Sleep(time.Duration(n(1)) * time.Millisecond)
		case "active":
			// An inactive private desktop has no foreground window. Query
			// its native active window and keyboard focus without switching it.
			var info struct {
				size, flags                               uint32
				active, focus, capture, menu, move, caret uintptr
				rect                                      [4]int32
			}
			info.size = uint32(unsafe.Sizeof(info))
			tid, _, _ := pGetTid.Call(hwnd, 0)
			ok, _, err := pGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&info)))
			if hwnd == 0 || ok == 0 {
				panic(fmt.Sprintf("cannot read window activation: %v", err))
			}
			got := info.active == hwnd && info.focus == hwnd
			fmt.Printf("active %v (window=%d active=%d focus=%d)\n", got, hwnd, info.active, info.focus)
			if got != (f[1] == "true") {
				panic("unexpected window activation")
			}
		case "post", "opost":
			target := hwnd
			if f[0] == "opost" {
				target = other()
			}
			pPost.Call(target, n(1), n(2), n(3))
		case "responsive":
			target := hwnd
			if f[1] == "other" {
				target = other()
			}
			// WM_NULL with SMTO_BLOCK|SMTO_ABORTIFHUNG gives a bounded
			// failure before PrintWindow or SetWindowPos could hang.
			var result uintptr
			ok, _, _ := pSendTimeout.Call(target, 0, 0, 0, 0x3, 1000, uintptr(unsafe.Pointer(&result)))
			if target == 0 || ok == 0 {
				panic("unresponsive window: " + f[1])
			}
			fmt.Println("responsive", f[1], true)
		case "other":
			got := other() != 0
			if got != (f[1] == "true") {
				panic(fmt.Sprintf("other = %v, want %s", got, f[1]))
			}
			fmt.Println("other", got)
		case "mem":
			// PROCESS_MEMORY_COUNTERS_EX, through K32GetProcessMemoryInfo.
			var pmc struct {
				cb                                                          uint32
				faults                                                      uint32
				peakWorkingSet, workingSet, qpPeakPaged, qpPaged            uintptr
				qpPeakNonPaged, qpNonPaged, pagefile, peakPagefile, private uintptr
			}
			pmc.cb = uint32(unsafe.Sizeof(pmc))
			kernel.NewProc("K32GetProcessMemoryInfo").Call(uintptr(pi.Process), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
			var created, exited, kernelTime, userTime syscall.Filetime
			syscall.GetProcessTimes(syscall.Handle(pi.Process), &created, &exited, &kernelTime, &userTime)
			ticks := func(t syscall.Filetime) int64 { return int64(t.HighDateTime)<<32 | int64(t.LowDateTime) }
			cpu := time.Duration(ticks(kernelTime)+ticks(userTime)) * 100
			fmt.Printf("mem working=%.1fMB peak=%.1fMB private=%.1fMB cpu=%v\n", float64(pmc.workingSet)/(1<<20),
				float64(pmc.peakWorkingSet)/(1<<20), float64(pmc.private)/(1<<20), cpu)
		case "alive":
			r, _, _ := kernel.NewProc("WaitForSingleObject").Call(uintptr(pi.Process), 0)
			fmt.Println("alive", r == 0x102)
			if len(f) > 1 && (r == 0x102) != (f[1] == "true") {
				panic("unexpected process lifetime")
			}
		case "exited":
			r, _, _ := kernel.NewProc("WaitForSingleObject").Call(uintptr(pi.Process), n(1))
			if r != 0 {
				panic("process did not exit within the deadline")
			}
			fmt.Println("exited true")
		case "shotall":
			k := 0
			cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
				var p uint32
				pGetTid.Call(h, uintptr(unsafe.Pointer(&p)))
				var cn [64]uint16
				pGetClassName.Call(h, uintptr(unsafe.Pointer(&cn[0])), 64)
				v, _, _ := pIsVisible.Call(h)
				if p == pi.Pid && v != 0 && syscall.UTF16ToString(cn[:]) == "NsgoWindow" {
					shot(h, fmt.Sprintf("%s%d.png", f[1], k))
					k++
				}
				return 1
			})
			pEnumDesktopWindows.Call(hdesk, cb, 0)
		case "list":
			cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
				var p uint32
				pGetTid.Call(h, uintptr(unsafe.Pointer(&p)))
				var cn [64]uint16
				pGetClassName.Call(h, uintptr(unsafe.Pointer(&cn[0])), 64)
				v, _, _ := pIsVisible.Call(h)
				if p == pi.Pid {
					ex, _, _ := pGetWindowLong.Call(h, ^uintptr(19)) // GWL_EXSTYLE
					fmt.Println("win", h, syscall.UTF16ToString(cn[:]), v, "topmost", ex&0x8 != 0)
				}
				return 1
			})
			pEnumDesktopWindows.Call(hdesk, cb, 0)
		case "topmost":
			count := 0
			var mismatched []uintptr
			cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
				var pid uint32
				pGetTid.Call(h, uintptr(unsafe.Pointer(&pid)))
				var cn [64]uint16
				pGetClassName.Call(h, uintptr(unsafe.Pointer(&cn[0])), 64)
				visible, _, _ := pIsVisible.Call(h)
				if pid == pi.Pid && visible != 0 && syscall.UTF16ToString(cn[:]) == "NsgoWindow" {
					count++
					ex, _, _ := pGetWindowLong.Call(h, ^uintptr(19)) // GWL_EXSTYLE
					if (ex&0x8 != 0) != (f[1] == "true") {           // WS_EX_TOPMOST
						mismatched = append(mismatched, h)
					}
				}
				return 1
			})
			pEnumDesktopWindows.Call(hdesk, cb, 0)
			if count == 0 || len(mismatched) > 0 {
				panic(fmt.Sprintf("topmost: checked %d windows, mismatched %v, want %s", count, mismatched, f[1]))
			}
			fmt.Println("topmost", f[1], "windows", count)
		case "state":
			const gwlExStyle, wsExTopmost = ^uintptr(19), 0x8 // GWL_EXSTYLE is -20
			ex, _, _ := pGetWindowLong.Call(hwnd, gwlExStyle)
			var wr, cr [4]int32
			pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
			pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
			fmt.Println("state topmost", ex&wsExTopmost != 0, "frame", (wr[3]-wr[1])-cr[3], "at", wr[0], wr[1], "size", wr[2]-wr[0], wr[3]-wr[1])
		case "frame":
			target := hwnd
			if f[1] == "other" {
				target = other()
			}
			const swpNoZOrder, swpNoActivate = 0x4, 0x10
			r, _, _ := pSetWindowPos.Call(target, 0, n(2), n(3), n(4), n(5), swpNoZOrder|swpNoActivate)
			fmt.Println("frame", f[1], target, r)
		case "hit":
			pt := [2]int32{int32(n(1)), int32(n(2))}
			pClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			r, _, _ := pSend.Call(hwnd, 0x84, 0, uintptr(uint32(uint16(pt[0]))|uint32(uint16(pt[1]))<<16))
			fmt.Println("hit", f[1], f[2], r)
		case "shot":
			shot(hwnd, f[1])
		case "keypixel":
			color, err := strconv.ParseUint(f[4], 16, 24)
			if err != nil {
				panic(err)
			}
			started := time.Now()
			pPost.Call(hwnd, 0x100, n(1), 0)
			pPost.Call(hwnd, 0x101, n(1), 0)
			for {
				img := capture(hwnd)
				x, y := int(n(2)), int(n(3))
				if !image.Pt(x, y).In(img.Bounds()) {
					panic("keypixel: pixel is outside the client area")
				}
				got := img.RGBAAt(x, y)
				near := func(a uint8, b uint64) bool { d := int(a) - int(b); return d >= -3 && d <= 3 }
				if near(got.R, color>>16) && near(got.G, color>>8&255) && near(got.B, color&255) {
					fmt.Println("keypixel", f[1], f[4], time.Since(started).Microseconds(), "us")
					break
				}
				if time.Since(started) >= time.Duration(n(5))*time.Millisecond {
					panic(fmt.Sprintf("keypixel: timed out, got %02x%02x%02x, want %s", got.R, got.G, got.B, f[4]))
				}
				time.Sleep(5 * time.Millisecond)
			}
		case "mouse", "omouse": // mouse msg wparam x y (client coords; wheel messages get screen coords)
			target := hwnd
			if f[0] == "omouse" {
				target = other()
			}
			pt := [2]int32{int32(n(3)), int32(n(4))}
			if n(1) == 0x20A || n(1) == 0x20E {
				pClientToScreen.Call(target, uintptr(unsafe.Pointer(&pt)))
			}
			pPost.Call(target, n(1), n(2), uintptr(uint32(uint16(pt[0]))|uint32(uint16(pt[1]))<<16))
		case "oshot":
			shot(other(), f[1])
		}
	}
}

func shot(hwnd uintptr, file string) {
	img := capture(hwnd)
	fo, err := os.Create(file)
	if err != nil {
		panic(err)
	}
	defer fo.Close()
	if err := png.Encode(fo, img); err != nil {
		panic(err)
	}
	fmt.Println("shot", file, img.Bounds().Dx(), img.Bounds().Dy())
}

// capture reads actual rendered pixels, so a changed title or a cache-hit
// counter cannot masquerade as the next picture being visible.
func capture(hwnd uintptr) *image.RGBA {
	var rc [4]int32
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := rc[2], rc[3]
	sdc, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, sdc)
	dc, _, _ := pCreateCompatDC.Call(sdc)
	defer pDeleteDC.Call(dc)
	type bih struct {
		Size          uint32
		W, H          int32
		Planes, Bits  uint16
		Comp, SizeImg uint32
		X, Y          int32
		Used, Imp     uint32
	}
	bi := bih{Size: 40, W: w, H: -h, Planes: 1, Bits: 32}
	var bits *byte // the DIB's pixels, which the system allocates
	bmp, _, _ := pCreateDIB.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer pDeleteObj.Call(bmp)
	old, _, _ := pSelect.Call(dc, bmp)
	defer pSelect.Call(dc, old)
	r, _, _ := pPrintWindow.Call(hwnd, dc, 3) // PW_CLIENTONLY|PW_RENDERFULLCONTENT
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	if r == 0 || bits == nil || w <= 0 || h <= 0 {
		panic("capture failed: no rendered window area")
	}
	src := unsafe.Slice(bits, int(w*h*4))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img
}
