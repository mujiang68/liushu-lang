//go:build linux && cgo

package main

import (
	"image"
	"image/png"
	"os"
	"testing"
)

func TestGLSmoke(t *testing.T) {
	if err := glInit(320, 180); err != nil {
		t.Fatal(err)
	}
	defer glShutdown()
	t.Log(glRenderer())
	// 1x1 白色贴图 1 层
	atlas := []byte{255, 255, 255, 255}
	if err := glUploadAtlas(atlas, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	// 一个大三角形：NDC 坐标直接当顶点，uVP 用单位阵
	verts := []float32{
		-0.8, -0.7, 0, 0, 0, 0, 1, 0.2, 0.2,
		0.8, -0.7, 0, 1, 0, 0, 0.2, 1, 0.2,
		0.0, 0.8, 0, 0.5, 1, 0, 0.2, 0.2, 1,
	}
	idx := []uint32{0, 1, 2}
	id := glMeshUpload(-1, verts, idx)
	if id < 0 {
		t.Fatal("mesh upload failed")
	}
	glBeginFrame()
	// 这里不用天空，清屏后直接画三角形；单位 VP 矩阵（列主序）
	identity := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	glSceneBegin(identity, 0, 0, 0, 0, 0, 0, 100, 200)
	glDrawMesh(id, 0.01, 1, false)
	glEndFrame()
	pix := glReadPixels()
	if len(pix) != 320*180*4 {
		t.Fatalf("pixels len %d", len(pix))
	}
	img := image.NewNRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			src := ((179 - y) * 320 + x) * 4
			d := img.PixOffset(x, y)
			img.Pix[d] = pix[src]
			img.Pix[d+1] = pix[src+1]
			img.Pix[d+2] = pix[src+2]
			img.Pix[d+3] = 255
		}
	}
	// 中心像素应为绿色三角形内部
	c := img.NRGBAAt(160, 90)
	if c.G < 100 {
		t.Fatalf("center pixel not drawn: %+v", c)
	}
	f, _ := os.Create("/tmp/gl_smoke.png")
	png.Encode(f, img)
	f.Close()
}