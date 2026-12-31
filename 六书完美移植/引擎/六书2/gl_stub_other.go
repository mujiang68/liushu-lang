//go:build !linux || !cgo

package main

import "fmt"

// 非 Linux/cgo 构建（例如交叉编译 Windows 版）下的图形占位。
// 六书 2.0 的 OpenGL 后端先接入Linux EGL/GLES3；Windows WGL 后端后续接入。

func glAvailable() bool { return false }
func glInit(w, h int) error {
	return fmt.Errorf("当前构建没有 EGL/OpenGL ES 后端（需要用 Linux cgo 构建，或等待 Windows WGL 后端接入）")
}
func glRenderer() string  { return "无" }
func glErrorText() string { return "无" }
func glUploadAtlas(data []byte, w, h, layers int) error {
	return glInit(0, 0)
}
func glMeshUpload(id int, verts []float32, idx []uint32) int { return -1 }
func glMeshFree(id int)                                      {}
func glBeginFrame()                                          {}
func glEndFrame()                                            {}
func glSceneBegin(vp []float32, cx, cy, cz, fr, fg, fb, fn, ff float32) {
}
func glDrawMesh(id int, alphaCut, alphaMul float32, blend bool) {}
func glDrawSky(top, hor, sunDir, sunColor, fwd, right, up [3]float32, tanHalf, aspect float32) {
}
func glSkinUpload(rgba []byte, w, h int) int                                                   { return -1 }
func glDrawSkinMesh(meshID, skinIdx int, vp []float32, cx, cy, cz, fr, fg, fb, fn, ff float32) {}
func glReadPixels() []byte                                                                     { return nil }
func glShutdown()                                                                              {}

// 以下为窗口/输入/HUD 在非 Linux/cgo 构建上的占位实现。
func glInitWindow(w, h int, title string) error { return glInit(w, h) }
func glPresent()                                {}
func glWindowClose()                            {}
func glWindowShouldClose() bool                 { return true }
func glSetWindowTitle(s string)                 {}
func glSetMouseCapture(on bool)                 {}

type GLInput struct {
	Keys           uint32
	DX, DY         int
	Buttons        uint32
	Wheel          int
	Closed         bool
	PressedKeys    uint32
	PressedButtons uint32
}

func glPollInput() GLInput                                               { return GLInput{Closed: true} }
func glDrawBox(vp []float32, x0, y0, z0, x1, y1, z1, r, g, b, a float32) {}
func glHudUpload(w, h int, rgba []byte) error                            { return nil }
func glDrawHud()                                                         {}
func glHudClear()                                                        {}
