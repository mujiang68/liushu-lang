//go:build !windows && !linux

package main

// 非 Windows 平台的空实现：窗口/绘图功能保留接口，调用时给中文提示。

func windowOpen(w, h int, title string, scale int) {
	errf(0, "窗口功能现在只支持 Windows（这个系统上用不了 开窗口()）")
}
func windowClose()                        {}
func windowClosed() bool                  { return true }
func windowFlush()                        {}
func windowSize() (int, int)              { return 0, 0 }
func windowClear(color uint32)            {}
func windowRect(x, y, w, h int, c uint32) {}
func windowPoint(x, y int, c uint32)      {}
func windowLine(x1, y1, x2, y2 int, c uint32) {}
func windowText(x, y int, s string, c uint32, scale int) {}
func windowTextWidth(s string, scale int) int { return len([]rune(s)) * 6 * scale }
func windowKeyDown(vk int) bool { return false }
func windowTakeKey() int        { return 0 }
func windowSleep(ms int)        {}

// 三维体素图形与鼠标视角：非 Windows 平台占位
func window3DClear(top, bottom uint32) {
	errf(0, "三维图形现在只支持 Windows（这个系统上用不了 三维清屏()）")
}
func window3DSetCamera(x, y, z, yaw, pitch float64) {}
func window3DSetFOV(deg float64)                      {}
func window3DSetFog(near, far float64)                {}
func window3DSetSun(x, y, z float64, color uint32)    {}
func window3DDrawBlock(x, y, z, half float64, mat, mask int) {}
func window3DDrawBatch(blocks []voxelBlock, maxDist float64) {}
func window3DDrawWire(x, y, z float64, color uint32) {}
func windowSetMouseCapture(on bool)                   {}
func windowMouseDelta() (int, int)                    { return 0, 0 }
func windowTakeMouseButton() int                      { return 0 }
func windowMouseDown(button int) bool                 { return false }
// 其他平台没有画面导出：占位
func windowSavePNG(path string) {
	errf(0, "存画面() 现在只支持 Windows 和 Linux 试验后端（这个系统上用不了）")
}
