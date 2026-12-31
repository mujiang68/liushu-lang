//go:build windows || linux

package main

// 存画面(路径)：把当前颜色缓冲（已经画好的 2D/3D 画面）保存成 PNG 文件。
// 这是六书 1.5 Linux 无窗口移植试验分支新增的内置函数，方便无窗口服务器与自动化验收直接出图。

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
)

func windowSavePNG(path string) {
	g := gfxEnsure()
	if g.closed || g.bits == nil {
		errf(0, "存画面()：窗口已经关了，没有画面可存")
	}
	img := image.NewNRGBA(image.Rect(0, 0, g.bufW, g.bufH))
	for y := 0; y < g.bufH; y++ {
		base := y * g.bufW
		for x := 0; x < g.bufW; x++ {
			c := g.bits[base+x]
			i := img.PixOffset(x, y)
			img.Pix[i+0] = uint8((c >> 16) & 0xFF)
			img.Pix[i+1] = uint8((c >> 8) & 0xFF)
			img.Pix[i+2] = uint8(c & 0xFF)
			img.Pix[i+3] = 255
		}
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		_ = os.MkdirAll(dir, 0755)
	}
	f, err := os.Create(path)
	if err != nil {
		errf(0, "存画面()：写不了文件「%s」：%v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		errf(0, "存画面()：保存 PNG 失败：%v", err)
	}
}
