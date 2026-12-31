//go:build linux && cgo

package main

import (
	"fmt"
	"testing"
)

func TestSceneDebug(t *testing.T) {
	base := "/home/user/Doubao/chats/38462235180429826/六书完美移植/官方资源"
	sc, err := newScene(640, 360, base+"/client.jar", base+"/服务端/world")
	if err != nil { t.Fatal(err) }
	sc.Radius = 2
	sc.CamX, sc.CamY, sc.CamZ = 8.5, 92, 14.5
	sc.Yaw, sc.Pitch = 25, -12
	vp, fwd, right, up := sc.viewProj()
	fmt.Println("fwd", fwd, "right", right, "up", up)
	fmt.Println("vp", vp)
	// project point in front of camera and a block center
	project := func(x, y, z float64) (float64, float64, float64) {
		v := [4]float64{x, y, z, 1}
		var cx, cy, cz, cw float64
		cx = float64(vp[0])*v[0]+float64(vp[4])*v[1]+float64(vp[8])*v[2]+float64(vp[12])
		cy = float64(vp[1])*v[0]+float64(vp[5])*v[1]+float64(vp[9])*v[2]+float64(vp[13])
		cz = float64(vp[2])*v[0]+float64(vp[6])*v[1]+float64(vp[10])*v[2]+float64(vp[14])
		cw = float64(vp[3])*v[0]+float64(vp[7])*v[1]+float64(vp[11])*v[2]+float64(vp[15])
		return cx / cw, cy / cw, cz / cw
	}
	a,b,c := project(8.5+float64(fwd[0])*5, 92+float64(fwd[1])*5, 14.5+float64(fwd[2])*5); fmt.Println("eye+fwd5", a,b,c)
	a,b,c = project(0.5, 70, 0.5); fmt.Println("block(0,70,0)", a,b,c)
	a,b,c = project(8.5, 80, 14.5); fmt.Println("block(8,80,14)", a,b,c)
	sc.rebuildAroundCamera()
	fmt.Println("chunks", len(sc.Chunks), "faces", sc.MeshFaces)
	n := 0
	for k, ch := range sc.Chunks {
		if n < 5 { fmt.Println(k, "opaque", ch.OpaqueID, "trans", ch.TransID, "faces", ch.Faces) }
		n++
	}
	sc.draw()
	// read pixels not exposed except savePNG
	if err := sc.savePNG("/tmp/scene_debug.png"); err != nil { t.Fatal(err) }
}
