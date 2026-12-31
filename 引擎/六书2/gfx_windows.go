//go:build windows

package main

// 2D 窗口 / 绘图 / 键盘 —— 直接用 Windows 的 user32 + gdi32（纯 syscall，零第三方依赖）
//
// 思路：内存里开一块 32 位像素缓冲区（CreateDIBSection，每个 uint32 是 0x00RRGGBB），
// 六书程序用 清屏/画矩形/画线/写文字 往缓冲区里画，刷新() 时用 StretchBlt 放大贴到窗口上。
// 消息循环用 PeekMessage 非阻塞地抽，窗口关掉后 窗口已关() 变真。

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	gfxUser32   = syscall.NewLazyDLL("user32.dll")
	gfxGdi32    = syscall.NewLazyDLL("gdi32.dll")
	gfxKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW = gfxUser32.NewProc("RegisterClassExW")
	procCreateWindowExW  = gfxUser32.NewProc("CreateWindowExW")
	procDefWindowProcW   = gfxUser32.NewProc("DefWindowProcW")
	procShowWindow       = gfxUser32.NewProc("ShowWindow")
	procUpdateWindow     = gfxUser32.NewProc("UpdateWindow")
	procPeekMessageW     = gfxUser32.NewProc("PeekMessageW")
	procTranslateMessage = gfxUser32.NewProc("TranslateMessage")
	procDispatchMessageW = gfxUser32.NewProc("DispatchMessageW")
	procPostQuitMessage  = gfxUser32.NewProc("PostQuitMessage")
	procDestroyWindow    = gfxUser32.NewProc("DestroyWindow")
	procBeginPaint       = gfxUser32.NewProc("BeginPaint")
	procEndPaint         = gfxUser32.NewProc("EndPaint")
	procGetDC            = gfxUser32.NewProc("GetDC")
	procReleaseDC        = gfxUser32.NewProc("ReleaseDC")
	procGetClientRect    = gfxUser32.NewProc("GetClientRect")
	procAdjustWindowRect = gfxUser32.NewProc("AdjustWindowRect")
	procLoadCursorW      = gfxUser32.NewProc("LoadCursorW")
	// 三维体素游戏需要鼠标视角：捕获鼠标、隐藏光标、把光标拉回窗口中心
	procClientToScreen = gfxUser32.NewProc("ClientToScreen")
	procSetCursorPos   = gfxUser32.NewProc("SetCursorPos")
	procSetCapture     = gfxUser32.NewProc("SetCapture")
	procReleaseCapture = gfxUser32.NewProc("ReleaseCapture")
	procShowCursor     = gfxUser32.NewProc("ShowCursor")

	procGetModuleHandleW = gfxKernel32.NewProc("GetModuleHandleW")

	// 把系统定时器精度调到 1ms，否则 Windows 的 Sleep(16) 会被凑整到 ~31ms（帧率直接减半）
	gfxWinmm            = syscall.NewLazyDLL("winmm.dll")
	procTimeBeginPeriod = gfxWinmm.NewProc("timeBeginPeriod")
	procTimeEndPeriod   = gfxWinmm.NewProc("timeEndPeriod")

	procCreateCompatibleDC = gfxGdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = gfxGdi32.NewProc("CreateDIBSection")
	procSelectObject       = gfxGdi32.NewProc("SelectObject")
	procDeleteObject       = gfxGdi32.NewProc("DeleteObject")
	procDeleteDC           = gfxGdi32.NewProc("DeleteDC")
	procStretchBlt         = gfxGdi32.NewProc("StretchBlt")
	procSetStretchBltMode  = gfxGdi32.NewProc("SetStretchBltMode")
	// 中文文字：用 GDI 的宋体点阵字渲染到同一块 DIB 缓冲区（5×7 点阵只覆盖半角 ASCII）
	procCreateFontW          = gfxGdi32.NewProc("CreateFontW")
	procSetTextColor         = gfxGdi32.NewProc("SetTextColor")
	procSetBkMode            = gfxGdi32.NewProc("SetBkMode")
	procTextOutW             = gfxGdi32.NewProc("TextOutW")
	procGetTextExtentPoint32 = gfxGdi32.NewProc("GetTextExtentPoint32W")
	procGdiFlush             = gfxGdi32.NewProc("GdiFlush")
)

type gfxWndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type gfxMsg struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	ptX      int32
	ptY      int32
	lPrivate uint32
}

type gfxRect struct {
	left, top, right, bottom int32
}

type gfxPaintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     gfxRect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type gfxBitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type gfxBitmapInfo struct {
	header gfxBitmapInfoHeader
	colors [1]uint32
}

type gfxSize struct {
	cx, cy int32
}

type gfxState struct {
	hwnd      uintptr
	memDC     uintptr
	hBitmap   uintptr
	oldBitmap uintptr
	bits      []uint32
	bufW      int
	bufH      int
	scale     int
	winW      int
	winH      int
	keys      [256]bool
	keyQueue  []int
	fonts     map[int]uintptr
	oldFont   uintptr
	closed    bool
	opened    bool

	// 三维体素渲染的深度缓冲（和颜色缓冲同样大小，存相机空间深度）
	depth []float32

	// 鼠标视角 / 鼠标按键
	mouseCaptured bool
	mouseDeltaX   int
	mouseDeltaY   int
	mouseQueue    []int
	mouseHeld     [4]bool
	mouseCenterX  int
	mouseCenterY  int
	mouseCenterSX int
	mouseCenterSY int
}

var gfx *gfxState
var gfxProc uintptr
var gfxClassPtr *uint16
var gfxClassRegistered bool

func gfxWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	g := gfx
	switch uint32(msg) {
	case 0x0002: // WM_DESTROY
		if g != nil {
			g.closed = true
		}
		procPostQuitMessage.Call(0)
		return 0
	case 0x000F: // WM_PAINT
		var ps gfxPaintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if g != nil {
			g.blitTo(hdc)
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case 0x0014: // WM_ERASEBKGND：别擦，自己画
		return 1
	case 0x0100: // WM_KEYDOWN
		if g != nil {
			k := int(wParam & 0xFF)
			g.keys[k] = true
			// bit 30 = 之前已经按下（按住不放的自动重复），自动重复不进队列
			if lParam&0x40000000 == 0 && len(g.keyQueue) < 64 {
				g.keyQueue = append(g.keyQueue, k)
			}
		}
		return 0
	case 0x0101: // WM_KEYUP
		if g != nil {
			g.keys[int(wParam&0xFF)] = false
		}
		return 0
	case 0x0008: // WM_KILLFOCUS：切到别的窗口时松开所有按键，避免按键卡住一直走
		if g != nil {
			for i := range g.keys {
				g.keys[i] = false
			}
		}
		return 0
	case 0x0200: // WM_MOUSEMOVE
		if g != nil && g.mouseCaptured {
			x := int(int16(uint16(lParam & 0xFFFF)))
			y := int(int16(uint16((lParam >> 16) & 0xFFFF)))
			dx := x - g.mouseCenterX
			dy := y - g.mouseCenterY
			if dx != 0 || dy != 0 {
				g.mouseDeltaX += dx
				g.mouseDeltaY += dy
				procSetCursorPos.Call(uintptr(g.mouseCenterSX), uintptr(g.mouseCenterSY))
			}
		}
		return 0
	case 0x0201: // WM_LBUTTONDOWN
		if g != nil {
			g.mouseHeld[1] = true
			if len(g.mouseQueue) < 32 {
				g.mouseQueue = append(g.mouseQueue, 1)
			}
		}
		return 0
	case 0x0202: // WM_LBUTTONUP
		if g != nil {
			g.mouseHeld[1] = false
		}
		return 0
	case 0x0204: // WM_RBUTTONDOWN
		if g != nil {
			g.mouseHeld[2] = true
			if len(g.mouseQueue) < 32 {
				g.mouseQueue = append(g.mouseQueue, 2)
			}
		}
		return 0
	case 0x0205: // WM_RBUTTONUP
		if g != nil {
			g.mouseHeld[2] = false
		}
		return 0
	case 0x0207: // WM_MBUTTONDOWN
		if g != nil {
			g.mouseHeld[3] = true
			if len(g.mouseQueue) < 32 {
				g.mouseQueue = append(g.mouseQueue, 3)
			}
		}
		return 0
	case 0x0208: // WM_MBUTTONUP
		if g != nil {
			g.mouseHeld[3] = false
		}
		return 0
	case 0x0010: // WM_CLOSE
		procDestroyWindow.Call(hwnd)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func (g *gfxState) pump() {
	var m gfxMsg
	for {
		r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1 /*PM_REMOVE*/)
		if r == 0 {
			break
		}
		if m.message == 0x0012 { // WM_QUIT
			g.closed = true
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (g *gfxState) blitTo(hdc uintptr) {
	if g.memDC == 0 || g.bits == nil {
		return
	}
	var rc gfxRect
	procGetClientRect.Call(g.hwnd, uintptr(unsafe.Pointer(&rc)))
	cw, ch := int(rc.right-rc.left), int(rc.bottom-rc.top)
	if cw <= 0 || ch <= 0 {
		return
	}
	if g.hwnd == 0 {
		return
	}
	procSetStretchBltMode.Call(hdc, 3) // COLORONCOLOR：最近邻放大，像素不糊
	procStretchBlt.Call(hdc, 0, 0, uintptr(cw), uintptr(ch), g.memDC, 0, 0, uintptr(g.bufW), uintptr(g.bufH), 0x00CC0020 /*SRCCOPY*/)
}

func gfxEnsure() *gfxState {
	if gfx == nil || !gfx.opened {
		errf(0, "还没开窗口呢：先调用 开窗口(宽, 高, \"标题\")")
	}
	return gfx
}

// ---------- 给六书用的底层函数 ----------

func windowOpen(w, h int, title string, scale int) {
	if w < 16 || h < 16 || w > 4096 || h > 4096 {
		errf(0, "开窗口() 的宽高要在 16~4096 之间（现在 %d × %d）", w, h)
	}
	if scale < 1 || scale > 8 {
		errf(0, "开窗口() 的缩放倍数要在 1~8 之间（现在是 %d）", scale)
	}
	if gfx != nil && gfx.opened {
		errf(0, "窗口已经开着呢，先 关窗口() 再开新的")
	}
	runtime.LockOSThread()

	if gfxProc == 0 {
		gfxProc = syscall.NewCallback(gfxWndProc)
	}

	clsName := "LiushuGfxWindow"
	if gfxClassPtr == nil {
		gfxClassPtr, _ = syscall.UTF16PtrFromString(clsName)
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)

	if !gfxClassRegistered {
		cursor, _, _ := procLoadCursorW.Call(0, uintptr(32512)) // IDC_ARROW
		var wc gfxWndClassEx
		wc.cbSize = uint32(unsafe.Sizeof(wc))
		wc.style = 0x0002 | 0x0001 // CS_HREDRAW | CS_VREDRAW
		wc.lpfnWndProc = gfxProc
		wc.hInstance = hInst
		wc.hCursor = cursor
		wc.hbrBackground = 0
		wc.lpszClassName = gfxClassPtr
		atom, _, lastErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			if e, ok := lastErr.(syscall.Errno); !ok || e != 1410 { // 1410 = ERROR_CLASS_ALREADY_EXISTS
				errf(0, "开窗口失败：注册窗口类没成功（错误 %v）", lastErr)
			}
		}
		gfxClassRegistered = true
	}

	// 先建内存位图（32 位，顶行在前）
	screenDC, _, _ := procGetDC.Call(0)
	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		errf(0, "开窗口失败：CreateCompatibleDC 没成功")
	}
	var bi gfxBitmapInfo
	bi.header.biSize = uint32(unsafe.Sizeof(gfxBitmapInfoHeader{}))
	bi.header.biWidth = int32(w)
	bi.header.biHeight = -int32(h) // 负高度 = 顶行在前
	bi.header.biPlanes = 1
	bi.header.biBitCount = 32
	bi.header.biCompression = 0 // BI_RGB
	var bitsPtr unsafe.Pointer
	hbm, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hbm == 0 {
		procDeleteDC.Call(memDC)
		procReleaseDC.Call(0, screenDC)
		errf(0, "开窗口失败：CreateDIBSection 没成功")
	}
	oldBmp, _, _ := procSelectObject.Call(memDC, hbm)
	procReleaseDC.Call(0, screenDC)

	g := &gfxState{
		memDC:     memDC,
		hBitmap:   hbm,
		oldBitmap: oldBmp,
		bits:      unsafe.Slice((*uint32)(bitsPtr), w*h),
		bufW:      w,
		bufH:      h,
		scale:     scale,
		winW:      w * scale,
		winH:      h * scale,
		depth:     make([]float32, w*h),
		opened:    true,
	}
	// 先放好 gfx，窗口创建过程里的消息进 wndProc 时能拿到状态
	gfx = g

	const wsOverlappedWindow = 0x00CF0000
	const wsVisible = 0x10000000
	rc := gfxRect{0, 0, int32(g.winW), int32(g.winH)}
	// 注意：AdjustWindowRect 的参数顺序是 (矩形, 窗口样式, 是否有菜单)，
	// 以前把样式和菜单标志写反了，导致客户区比 宽×缩放 少一圈（如 1200×720 只剩 1184×701）。
	procAdjustWindowRect.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0)
	outW := int(rc.right - rc.left)
	outH := int(rc.bottom - rc.top)

	titlePtr, _ := syscall.UTF16PtrFromString(title)
	hwnd, _, lastErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(gfxClassPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsOverlappedWindow|wsVisible),
		80, 60,
		uintptr(outW), uintptr(outH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		// 回滚
		procSelectObject.Call(memDC, oldBmp)
		procDeleteObject.Call(hbm)
		procDeleteDC.Call(memDC)
		gfx = nil
		errf(0, "开窗口失败：CreateWindowExW 没成功（错误 %v）", lastErr)
	}
	g.hwnd = hwnd
	procShowWindow.Call(hwnd, 5) // SW_SHOW
	procUpdateWindow.Call(hwnd)
	g.pump()
	procTimeBeginPeriod.Call(1)
}

func windowClose() {
	g := gfx
	if g == nil || !g.opened {
		return
	}
	if g.mouseCaptured {
		windowSetMouseCapture(false)
	}
	if !g.closed {
		procDestroyWindow.Call(g.hwnd)
		g.pump()
	}
	g.closed = true
	if g.memDC != 0 && g.oldFont != 0 {
		procSelectObject.Call(g.memDC, g.oldFont)
		g.oldFont = 0
	}
	for _, f := range g.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
		}
	}
	g.fonts = nil
	if g.memDC != 0 && g.hBitmap != 0 {
		procSelectObject.Call(g.memDC, g.oldBitmap)
		procDeleteObject.Call(g.hBitmap)
		procDeleteDC.Call(g.memDC)
	}
	g.hBitmap = 0
	g.memDC = 0
	g.bits = nil
	g.depth = nil
	g.opened = false
	procTimeEndPeriod.Call(1)
}

// windowSetMouseCapture 打开/关闭鼠标捕获：捕获时隐藏光标、锁定在窗口中心，
// 鼠标移动通过 windowMouseDelta() 以相对位移交给六书程序（第一人称视角用）。
func windowSetMouseCapture(on bool) {
	g := gfxEnsure()
	if on {
		if g.closed {
			return
		}
		if g.mouseCaptured {
			g.mouseDeltaX, g.mouseDeltaY = 0, 0
			return
		}
		var rc gfxRect
		procGetClientRect.Call(g.hwnd, uintptr(unsafe.Pointer(&rc)))
		g.mouseCenterX = int(rc.right-rc.left) / 2
		g.mouseCenterY = int(rc.bottom-rc.top) / 2
		pt := gfxRect{int32(g.mouseCenterX), int32(g.mouseCenterY), 0, 0}
		procClientToScreen.Call(g.hwnd, uintptr(unsafe.Pointer(&pt)))
		g.mouseCenterSX = int(pt.left)
		g.mouseCenterSY = int(pt.top)
		procSetCapture.Call(g.hwnd)
		procShowCursor.Call(0) // 隐藏光标（引用计数 -1）
		procSetCursorPos.Call(uintptr(g.mouseCenterSX), uintptr(g.mouseCenterSY))
		g.mouseDeltaX, g.mouseDeltaY = 0, 0
		g.mouseCaptured = true
		return
	}
	// 关闭捕获：即使窗口已经被关掉（比如用 Alt+F4），也要把光标显示恢复，
	// 否则会出现“窗口没了系统光标也消失了”的怪问题。
	was := g.mouseCaptured
	g.mouseCaptured = false
	g.mouseDeltaX, g.mouseDeltaY = 0, 0
	if was {
		procReleaseCapture.Call()
		procShowCursor.Call(1)
	}
}

// windowMouseDelta 返回上次调用以来捕获鼠标的相对位移，并把累计值清零。
func windowMouseDelta() (int, int) {
	g := gfxEnsure()
	g.pump()
	dx, dy := g.mouseDeltaX, g.mouseDeltaY
	g.mouseDeltaX, g.mouseDeltaY = 0, 0
	return dx, dy
}

// windowTakeMouseButton 取一个鼠标按键事件：1 左键、2 右键、3 中键；没有返回 0。
func windowTakeMouseButton() int {
	g := gfxEnsure()
	g.pump()
	if len(g.mouseQueue) == 0 {
		return 0
	}
	b := g.mouseQueue[0]
	g.mouseQueue = g.mouseQueue[1:]
	return b
}

func windowMouseDown(button int) bool {
	g := gfxEnsure()
	if button < 0 || button > 3 {
		return false
	}
	g.pump()
	return g.mouseHeld[button]
}

func windowClosed() bool {
	if gfx == nil || !gfx.opened {
		return true
	}
	gfx.pump()
	return gfx.closed
}

func windowFlush() {
	g := gfxEnsure()
	g.pump()
	if g.closed {
		return
	}
	hdc, _, _ := procGetDC.Call(g.hwnd)
	if hdc != 0 {
		g.blitTo(hdc)
		procReleaseDC.Call(g.hwnd, hdc)
	}
}

func windowSize() (int, int) {
	g := gfxEnsure()
	return g.bufW, g.bufH
}

func windowClear(color uint32) {
	g := gfxEnsure()
	if g.closed || g.bits == nil {
		return
	}
	c := color & 0xFFFFFF
	for i := range g.bits {
		g.bits[i] = c
	}
}

func windowRect(x, y, w, h int, color uint32) {
	g := gfxEnsure()
	if g.closed || g.bits == nil || w <= 0 || h <= 0 {
		return
	}
	x0, y0, x1, y1 := x, y, x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > g.bufW {
		x1 = g.bufW
	}
	if y1 > g.bufH {
		y1 = g.bufH
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	c := color & 0xFFFFFF
	for yy := y0; yy < y1; yy++ {
		base := yy * g.bufW
		for xx := x0; xx < x1; xx++ {
			g.bits[base+xx] = c
		}
	}
}

func windowPoint(x, y int, color uint32) {
	g := gfxEnsure()
	if g.closed || g.bits == nil {
		return
	}
	if x < 0 || x >= g.bufW || y < 0 || y >= g.bufH {
		return
	}
	g.bits[y*g.bufW+x] = color & 0xFFFFFF
}

func windowLine(x1, y1, x2, y2 int, color uint32) {
	g := gfxEnsure()
	if g.closed || g.bits == nil {
		return
	}
	c := color & 0xFFFFFF
	dx := x2 - x1
	if dx < 0 {
		dx = -dx
	}
	dy := y2 - y1
	if dy < 0 {
		dy = -dy
	}
	sx := 1
	if x1 > x2 {
		sx = -1
	}
	sy := 1
	if y1 > y2 {
		sy = -1
	}
	err := dx - dy
	for {
		if x1 >= 0 && x1 < g.bufW && y1 >= 0 && y1 < g.bufH {
			g.bits[y1*g.bufW+x1] = c
		}
		if x1 == x2 && y1 == y2 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x1 += sx
		}
		if e2 < dx {
			err += dx
			y1 += sy
		}
	}
}

func windowText(x, y int, s string, color uint32, scale int) {
	g := gfxEnsure()
	if g.closed || g.bits == nil {
		return
	}
	if scale < 1 {
		scale = 1
	}
	c := color & 0xFFFFFF
	if !gfxCanPixelText(s) {
		windowTextGDI(g, x, y, s, c, scale)
		return
	}
	cx := x
	for _, r := range s {
		glyph := gfxGlyph(r)
		for row := 0; row < 7; row++ {
			line := glyph[row]
			for col := 0; col < 5; col++ {
				if line[col] != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						px := cx + col*scale + dx
						py := y + row*scale + dy
						if px >= 0 && px < g.bufW && py >= 0 && py < g.bufH {
							g.bits[py*g.bufW+px] = c
						}
					}
				}
			}
		}
		cx += 6 * scale
	}
}

// gfxCanPixelText 判断整段文字是否都能用自带 5×7 点阵字库画（只覆盖半角大写字母、数字和少量符号）。
func gfxCanPixelText(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
		if r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		}
		if _, ok := gfxFont[r]; !ok {
			return false
		}
	}
	return true
}

// gfxFontFor 按放大倍数缓存 GDI 宋体字体（12px × 放大倍数，关闭抗锯齿，保持像素颗粒感）。
func gfxFontFor(g *gfxState, scale int) uintptr {
	if scale < 1 {
		scale = 1
	}
	if g.fonts == nil {
		g.fonts = map[int]uintptr{}
	}
	if f, ok := g.fonts[scale]; ok {
		return f
	}
	face, _ := syscall.UTF16PtrFromString("宋体")
	f, _, _ := procCreateFontW.Call(
		uintptr(int32(-12*scale)), // 字高（负数 = 字符高度，不是行高）
		0, 0, 0,
		400, // FW_NORMAL
		0, 0, 0,
		134, // GB2312_CHARSET
		0, 0,
		3, // NONANTIALIASED_QUALITY：不抗锯齿，像点阵
		1, // FIXED_PITCH
		uintptr(unsafe.Pointer(face)),
	)
	if f == 0 {
		return 0
	}
	if g.oldFont == 0 {
		old, _, _ := procSelectObject.Call(g.memDC, f)
		g.oldFont = old
	}
	g.fonts[scale] = f
	return f
}

// windowTextGDI 用 Windows 系统宋体把含中文的整段文字画进 DIB 缓冲区。
func windowTextGDI(g *gfxState, x, y int, s string, color uint32, scale int) {
	font := gfxFontFor(g, scale)
	if font == 0 {
		return
	}
	ptr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return
	}
	n := len(syscall.StringToUTF16(s)) - 1
	// COLORREF 是 0x00BBGGRR，这里把 0x00RRGGBB 交换红蓝
	bgr := ((color & 0xFF) << 16) | (color & 0xFF00) | ((color >> 16) & 0xFF)
	procGdiFlush.Call()
	procSelectObject.Call(g.memDC, font)
	procSetBkMode.Call(g.memDC, 1) // TRANSPARENT
	procSetTextColor.Call(g.memDC, uintptr(bgr))
	procTextOutW.Call(g.memDC, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(ptr)), uintptr(n))
	procGdiFlush.Call()
}

// windowTextWidth 返回一段文字按当前字体画出来占多少像素宽（给居中排版用）。
func windowTextWidth(s string, scale int) int {
	g := gfxEnsure()
	if scale < 1 {
		scale = 1
	}
	if gfxCanPixelText(s) {
		return len([]rune(s)) * 6 * scale
	}
	font := gfxFontFor(g, scale)
	if font == 0 {
		return len([]rune(s)) * 12 * scale
	}
	ptr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return 0
	}
	n := len(syscall.StringToUTF16(s)) - 1
	var sz gfxSize
	procSelectObject.Call(g.memDC, font)
	procGetTextExtentPoint32.Call(g.memDC, uintptr(unsafe.Pointer(ptr)), uintptr(n), uintptr(unsafe.Pointer(&sz)))
	return int(sz.cx)
}

func windowKeyDown(vk int) bool {
	g := gfxEnsure()
	if vk < 0 || vk > 255 {
		return false
	}
	g.pump()
	return g.keys[vk]
}

func windowTakeKey() int {
	g := gfxEnsure()
	g.pump()
	if len(g.keyQueue) == 0 {
		return 0
	}
	k := g.keyQueue[0]
	g.keyQueue = g.keyQueue[1:]
	return k
}

func windowSleep(ms int) {
	if ms < 0 {
		ms = 0
	}
	if gfx != nil && gfx.opened && !gfx.closed {
		gfx.pump()
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
}

// ---------- 5×7 点阵字库（半角，大写；小写自动转大写） ----------

var gfxFont = map[rune][7]string{
	' ': {"00000", "00000", "00000", "00000", "00000", "00000", "00000"},
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11111", "00010", "00100", "00010", "00001", "10001", "01110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01110", "10001", "10000", "10000", "10000", "10001", "01110"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01110", "10001", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I': {"01110", "00100", "00100", "00100", "00100", "00100", "01110"},
	'J': {"00111", "00010", "00010", "00010", "00010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "11011", "10001"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	':': {"00000", "00100", "00100", "00000", "00100", "00100", "00000"},
	'!': {"00100", "00100", "00100", "00100", "00100", "00000", "00100"},
	'-': {"00000", "00000", "00000", "11111", "00000", "00000", "00000"},
	'.': {"00000", "00000", "00000", "00000", "00000", "00100", "00000"},
	'?': {"01110", "10001", "00001", "00010", "00100", "00000", "00100"},
	'/': {"00001", "00010", "00010", "00100", "01000", "01000", "10000"},
	'+': {"00000", "00100", "00100", "11111", "00100", "00100", "00000"},
	',': {"00000", "00000", "00000", "00000", "00100", "00100", "01000"},
	'=': {"00000", "00000", "11111", "00000", "11111", "00000", "00000"},
	'(': {"00010", "00100", "01000", "01000", "01000", "00100", "00010"},
	')': {"01000", "00100", "00010", "00010", "00010", "00100", "01000"},
	'%': {"11001", "11010", "00010", "00100", "01000", "01011", "10011"},
}

func gfxGlyph(r rune) [7]string {
	if r >= 'a' && r <= 'z' {
		r = r - 'a' + 'A'
	}
	if gl, ok := gfxFont[r]; ok {
		return gl
	}
	return gfxFont['?']
}
