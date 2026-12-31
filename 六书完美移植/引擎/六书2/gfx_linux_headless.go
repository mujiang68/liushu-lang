//go:build linux

package main

// 六书 1.5 Linux 无窗口移植试验后端：Linux 无窗口内存帧缓冲。
// 不需要 X11 / OpenGL / 显示服务器；开窗口() 只在内存里分配颜色缓冲和深度缓冲，
// 所有 2D 绘制与 1.5 三维软件光栅化照常工作，配合同分支新增的 存画面(路径) 导出 PNG。
// 注意：这个试验后端不渲染中文字（没有 GDI），中文 HUD 文字需要 Windows 正式后端或后期叠加。

import (
	"time"
)

type gfxState struct {
	bits      []uint32
	bufW      int
	bufH      int
	scale     int
	depth     []float32
	opened    bool
	closed    bool
	keyQueue  []int
	mouseQueue []int
}

var gfx *gfxState

func gfxEnsure() *gfxState {
	if gfx == nil || !gfx.opened {
		errf(0, "还没开窗口呢：先调用 开窗口(宽, 高, \"标题\")")
	}
	return gfx
}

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
	g := &gfxState{
		bits:   make([]uint32, w*h),
		bufW:   w,
		bufH:   h,
		scale:  scale,
		depth:  make([]float32, w*h),
		opened: true,
	}
	gfx = g
}

func windowClose() {
	if gfx != nil {
		gfx.closed = true
		gfx.opened = false
	}
}

func windowClosed() bool {
	if gfx == nil {
		return true
	}
	return gfx.closed || !gfx.opened
}

func windowFlush() {}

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
	// 开发环境无窗口后端没有字体：中文文字不绘制，几何与三维画面正常。
}

func windowTextWidth(s string, scale int) int {
	if scale < 1 {
		scale = 1
	}
	return len([]rune(s)) * 6 * scale
}

func windowKeyDown(vk int) bool { return false }
func windowTakeKey() int        { return 0 }
func windowSleep(ms int) {
	if ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
}

// 三维体素图形实现与 Windows 共用 gfx3d_windows.go（windows || linux），这里只提供鼠标占位。
func windowSetMouseCapture(on bool) {}
func windowMouseDelta() (int, int)  { return 0, 0 }
func windowTakeMouseButton() int    { return 0 }
func windowMouseDown(button int) bool { return false }
