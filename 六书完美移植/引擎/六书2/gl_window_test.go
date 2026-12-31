//go:build linux && cgo

package main

import (
	"testing"
)

// 需要有 X11 显示（无显示服务器上用 xvfb-run 跑）：验证 X11+EGL 窗口可以创建、出帧、收输入事件并正常关闭。
func TestWindowSmoke(t *testing.T) {
	if err := glInitWindow(480, 270, "六书窗口冒烟测试"); err != nil {
		t.Fatalf("开窗失败：%v", err)
	}
	defer func() {
		if glInited {
			glShutdown()
			glInited = false
		}
	}()
	runtimeLocked := glRenderer()
	t.Logf("窗口渲染器：%s", runtimeLocked)
	glBeginFrame()
	glDrawSky([3]float32{0.2, 0.4, 0.9}, [3]float32{0.7, 0.85, 1.0},
		[3]float32{0.3, 0.7, 0.4}, [3]float32{1, 0.95, 0.8},
		[3]float32{0, 0, 1}, [3]float32{1, 0, 0}, [3]float32{0, 1, 0}, 0.7, 480.0/270.0)
	glEndFrame()
	glPresent()
	in := glPollInput()
	if in.Closed {
		t.Fatalf("窗口刚打开就报告关闭")
	}
	pix := glReadPixels()
	if len(pix) == 0 {
		t.Fatalf("读不到像素")
	}
	glWindowClose()
	if !glWindowShouldClose() {
		t.Fatalf("窗口关闭标志没有生效")
	}
}
