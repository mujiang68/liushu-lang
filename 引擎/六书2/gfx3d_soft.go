//go:build windows || linux

package main

// 六书 1.5 三维体素软件渲染器（纯 Go + 现有 DIB 像素缓冲，零第三方依赖）
//
// 每帧由 三维清屏() 清空颜色和深度，三维设镜头() 摆好第一人称镜头，
// 再调用 三维画方块表() / 三维画方块() 把轴对齐的方块用程序生成的 16×16 像素材质贴上去。
// 所有像素写进 gfx.bits（0x00RRGGBB），最后照旧用 刷新() 放大贴到窗口。

import (
	"math"
)

type vec3 struct {
	x, y, z float64
}

type voxelMat struct {
	top    [16][16]uint32
	side   [16][16]uint32
	bottom [16][16]uint32
}

var voxelMats []voxelMat

type vtx3 struct {
	x, y, z float64
	u, v    float64
}

type camVtx struct {
	x, y, z float64 // 相机空间：x 右、y 上、z 深度
	u, v    float64
}

type scrVtx struct {
	x, y       float64
	invZ       float64
	uOverZ     float64
	vOverZ     float64
}

var v3 = struct {
	cam        vec3
	fwd        vec3
	right      vec3
	up         vec3
	fov        float64
	fogNear    float64
	fogFar     float64
	fogColor   uint32
	topColor   uint32
	lowColor   uint32
	initialized bool
	hasSun     bool
	sun        vec3
	sunColor   uint32
}{
	fov:      70,
	fogNear:  18,
	fogFar:   42,
	fogColor: 0x9fc4ee,
	topColor: 0x4a86d8,
	lowColor: 0x9fc4ee,
}

func init() {
	buildVoxelMats()
}

// ---------- 程序生成材质（16×16 像素，带噪点，像素方块） ----------

func vcolor(r, g, b uint32) uint32 { return (r << 16) | (g << 8) | b }

func vhash(x, y, seed uint32) uint32 {
	h := x*374761393 + y*668265263 + seed*2147483647
	h = (h ^ (h >> 13)) * 1274126177
	h = h ^ (h >> 16)
	return h
}

func vpick(pal []uint32, x, y, seed uint32) uint32 {
	return pal[vhash(x, y, seed)%uint32(len(pal))]
}

func vscale(c uint32, f float64) uint32 {
	r := uint32(float64((c>>16)&0xFF) * f)
	g := uint32(float64((c>>8)&0xFF) * f)
	b := uint32(float64(c&0xFF) * f)
	if r > 255 {
		r = 255
	}
	if g > 255 {
		g = 255
	}
	if b > 255 {
		b = 255
	}
	return (r << 16) | (g << 8) | b
}

func buildVoxelMats() {
	dirtPal := []uint32{vcolor(107, 74, 47), vcolor(122, 86, 55), vcolor(93, 63, 40), vcolor(138, 100, 68), vcolor(115, 80, 50)}
	grassPal := []uint32{vcolor(76, 145, 58), vcolor(88, 160, 64), vcolor(66, 128, 50), vcolor(98, 172, 72), vcolor(72, 138, 55)}
	stonePal := []uint32{vcolor(127, 127, 127), vcolor(140, 140, 140), vcolor(114, 114, 114), vcolor(154, 154, 154), vcolor(102, 102, 102)}
	woodSidePal := []uint32{vcolor(104, 73, 43), vcolor(121, 85, 50), vcolor(92, 64, 38), vcolor(132, 95, 58)}
	woodTopPal := []uint32{vcolor(176, 140, 88), vcolor(152, 118, 72), vcolor(188, 152, 98)}
	leafPal := []uint32{vcolor(47, 107, 37), vcolor(58, 125, 44), vcolor(39, 90, 31), vcolor(74, 143, 53), vcolor(52, 112, 40)}
	sandPal := []uint32{vcolor(217, 204, 140), vcolor(230, 217, 154), vcolor(203, 189, 126), vcolor(239, 227, 173)}
	brickPal := []uint32{vcolor(155, 74, 58), vcolor(168, 85, 67), vcolor(138, 63, 49), vcolor(176, 94, 74)}
	cobblePal := []uint32{vcolor(128, 128, 128), vcolor(112, 112, 112), vcolor(146, 146, 146), vcolor(98, 98, 98)}
	snowPal := []uint32{vcolor(244, 248, 252), vcolor(228, 238, 248), vcolor(214, 228, 242)}
	lampPal := []uint32{vcolor(246, 205, 104), vcolor(255, 226, 128), vcolor(232, 178, 78), vcolor(255, 240, 172)}
	waterPal := []uint32{vcolor(47, 111, 208), vcolor(58, 127, 224), vcolor(42, 98, 186), vcolor(70, 140, 232)}

	mats := make([]voxelMat, 11)

	// 0 草方块：顶面草、侧面草皮盖泥土、底泥土
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			mats[0].top[y][x] = vpick(grassPal, uint32(x), uint32(y), 11)
			mats[0].bottom[y][x] = vpick(dirtPal, uint32(x), uint32(y+40), 12)
			fringe := vhash(uint32(x), 0, 77)%5
			if y < 3 || (y == 3 && vhash(uint32(x), uint32(y), 78)%2 == 0) || (y == 4 && int(vhash(uint32(x), 0, 79)%5) < int(fringe)) {
				mats[0].side[y][x] = vpick(grassPal, uint32(x), uint32(y+20), 13)
			} else {
				mats[0].side[y][x] = vpick(dirtPal, uint32(x), uint32(y), 14)
			}
		}
	}

	// 1 泥土
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(dirtPal, uint32(x), uint32(y), 21)
			if vhash(uint32(x), uint32(y), 22)%23 == 0 {
				c = vcolor(78, 53, 33)
			}
			mats[1].top[y][x] = c
			mats[1].side[y][x] = c
			mats[1].bottom[y][x] = c
		}
	}

	// 2 石头：噪点 + 偶尔的深色裂纹
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(stonePal, uint32(x), uint32(y), 31)
			if vhash(uint32(x), uint32(y), 32)%19 == 0 {
				c = vscale(c, 0.72)
			}
			if vhash(uint32(x), uint32(y), 33)%41 == 0 {
				c = vscale(c, 1.18)
			}
			mats[2].top[y][x] = c
			mats[2].side[y][x] = c
			mats[2].bottom[y][x] = c
		}
	}

	// 3 木头：侧面竖向树皮条纹，顶面年轮
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			idx := uint32((x/2)%4)
			if vhash(uint32(x), uint32(y), 41)%7 == 0 {
				idx = (idx + 1) % 4
			}
			mats[3].side[y][x] = woodSidePal[idx]
			dx := float64(x) - 7.5
			dy := float64(y) - 7.5
			ring := int(math.Sqrt(dx*dx+dy*dy)) % 3
			c := woodTopPal[ring]
			if vhash(uint32(x), uint32(y), 42)%11 == 0 {
				c = vscale(c, 0.9)
			}
			mats[3].top[y][x] = c
			mats[3].bottom[y][x] = c
		}
	}

	// 4 树叶
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(leafPal, uint32(x), uint32(y), 51)
			if vhash(uint32(x), uint32(y), 52)%13 == 0 {
				c = vscale(c, 0.72)
			}
			mats[4].top[y][x] = c
			mats[4].side[y][x] = c
			mats[4].bottom[y][x] = c
		}
	}

	// 5 沙子
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(sandPal, uint32(x), uint32(y), 61)
			if vhash(uint32(x), uint32(y), 62)%29 == 0 {
				c = vscale(c, 0.9)
			}
			mats[5].top[y][x] = c
			mats[5].side[y][x] = c
			mats[5].bottom[y][x] = c
		}
	}

	// 6 砖块：每 4 行一层砖，横缝错开
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			row := y / 4
			off := (row % 2) * 4
			if y%4 == 0 || (x+off)%8 == 0 {
				c := vcolor(168, 162, 152)
				if vhash(uint32(x), uint32(y), 71)%5 == 0 {
					c = vcolor(150, 144, 136)
				}
				mats[6].top[y][x] = c
				mats[6].side[y][x] = c
				mats[6].bottom[y][x] = c
			} else {
				c := vpick(brickPal, uint32(x/8), uint32(row), 72)
				if vhash(uint32(x), uint32(y), 73)%17 == 0 {
					c = vscale(c, 0.86)
				}
				mats[6].top[y][x] = c
				mats[6].side[y][x] = c
				mats[6].bottom[y][x] = c
			}
		}
	}

	// 7 圆石：大块石头 + 深色石缝
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(cobblePal, uint32(x/2), uint32(y/2), 81)
			if (x%8 == 0 && y%8 != 0) || (y%8 == 0 && x%8 != 0) || (x%8 == 4 && y%8 == 4) {
				c = vcolor(74, 74, 74)
			} else if vhash(uint32(x), uint32(y), 82)%9 == 0 {
				c = vscale(c, 1.15)
			}
			mats[7].top[y][x] = c
			mats[7].side[y][x] = c
			mats[7].bottom[y][x] = c
		}
	}

	// 8 雪
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(snowPal, uint32(x), uint32(y), 91)
			mats[8].top[y][x] = c
			mats[8].side[y][x] = c
			mats[8].bottom[y][x] = c
		}
	}

	// 9 灯（萤石）
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := vpick(lampPal, uint32(x), uint32(y), 101)
			if vhash(uint32(x), uint32(y), 102)%7 == 0 {
				c = vcolor(255, 250, 214)
			}
			mats[9].top[y][x] = c
			mats[9].side[y][x] = c
			mats[9].bottom[y][x] = c
		}
	}

	// 10 水：蓝色波纹
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			idx := uint32((x + (y/3)*2) % 4)
			if vhash(uint32(x), uint32(y), 111)%9 == 0 {
				idx = (idx + 1) % 4
			}
			mats[10].top[y][x] = waterPal[idx]
			mats[10].side[y][x] = waterPal[(idx+1)%4]
			mats[10].bottom[y][x] = waterPal[(idx+2)%4]
		}
	}

	voxelMats = mats
}

func voxelMatIndex(m int) int {
	if m < 0 {
		m = 0
	}
	if len(voxelMats) == 0 {
		return 0
	}
	return m % len(voxelMats)
}

// ---------- 平台函数给六书内置用 ----------

func window3DClear(top, bottom uint32) {
	st := gfxEnsure()
	if st.closed || st.bits == nil {
		return
	}
	v3.topColor = top & 0xFFFFFF
	v3.lowColor = bottom & 0xFFFFFF
	v3.fogColor = bottom & 0xFFFFFF
	v3.initialized = true
	W, H := st.bufW, st.bufH
	tr, tg, tb := float64((top>>16)&0xFF), float64((top>>8)&0xFF), float64(top&0xFF)
	br, bg, bb := float64((bottom>>16)&0xFF), float64((bottom>>8)&0xFF), float64(bottom&0xFF)
	den := float64(H - 1)
	if den < 1 {
		den = 1
	}
	for y := 0; y < H; y++ {
		t := float64(y) / den
		r := uint32(tr + (br-tr)*t)
		g := uint32(tg + (bg-tg)*t)
		b := uint32(tb + (bb-tb)*t)
		c := (r << 16) | (g << 8) | b
		base := y * W
		for x := 0; x < W; x++ {
			st.bits[base+x] = c
			st.depth[base+x] = float32(math.Inf(1))
		}
	}
	// 画天空里的方形太阳：方向在无穷远，只写还没被后面方块覆盖的背景（此时全是天空）。
	// 调用顺序应为 三维设镜头() → 三维清屏()，这样太阳用的是当前帧镜头。
	if v3.hasSun {
		sx := v3.sun.x*v3.right.x + v3.sun.y*v3.right.y + v3.sun.z*v3.right.z
		sy := v3.sun.x*v3.up.x + v3.sun.y*v3.up.y + v3.sun.z*v3.up.z
		sz := v3.sun.x*v3.fwd.x + v3.sun.y*v3.fwd.y + v3.sun.z*v3.fwd.z
		if sz > 0.05 {
			focal := (float64(H) * 0.5) / math.Tan(v3.fov*math.Pi/360)
			scale := focal * 0.055 / math.Max(sz, 0.32)
			if scale > 46 {
				scale = 46
			}
			if scale < 3 {
				scale = 3
			}
			cx := float64(W)*0.5 + sx*focal/sz
			cy := float64(H)*0.5 - sy*focal/sz
			col := v3.sunColor & 0xFFFFFF
			r0 := uint32((col>>16)&0xFF) + (255-uint32((col>>16)&0xFF))*2/5
			g0 := uint32((col>>8)&0xFF) + (255-uint32((col>>8)&0xFF))*2/5
			b0 := uint32(col&0xFF) + (255-uint32(col&0xFF))*2/5
			inner := (r0 << 16) | (g0 << 8) | b0
			half := int(scale)
			ihalf := int(scale * 0.68)
			icx, icy := int(cx), int(cy)
			for py := icy - half; py <= icy+half; py++ {
				if py < 0 || py >= H {
					continue
				}
				for px := icx - half; px <= icx+half; px++ {
					if px < 0 || px >= W {
						continue
					}
					c := col
					if px >= icx-ihalf && px <= icx+ihalf && py >= icy-ihalf && py <= icy+ihalf {
						c = inner
					}
					st.bits[py*W+px] = c
				}
			}
		}
	}
}

func window3DSetSun(x, y, z float64, color uint32) {
	l := math.Sqrt(x*x + y*y + z*z)
	if l < 1e-9 {
		v3.hasSun = false
		return
	}
	v3.sun = vec3{x / l, y / l, z / l}
	v3.sunColor = color & 0xFFFFFF
	v3.hasSun = true
}

func window3DSetCamera(x, y, z, yaw, pitch float64) {
	ya := yaw * math.Pi / 180
	pa := pitch * math.Pi / 180
	cp := math.Cos(pa)
	v3.cam = vec3{x, y, z}
	v3.fwd = vec3{math.Sin(ya) * cp, math.Sin(pa), math.Cos(ya) * cp}
	v3.right = vec3{math.Cos(ya), 0, -math.Sin(ya)}
	v3.up = vec3{
		v3.fwd.y*v3.right.z - v3.fwd.z*v3.right.y,
		v3.fwd.z*v3.right.x - v3.fwd.x*v3.right.z,
		v3.fwd.x*v3.right.y - v3.fwd.y*v3.right.x,
	}
}

func window3DSetFOV(deg float64) {
	v3.fov = deg
}

func window3DSetFog(near, far float64) {
	v3.fogNear = near
	v3.fogFar = far
}

func window3DDrawBlock(x, y, z, half float64, mat, mask int) {
	st := gfxEnsure()
	if st.closed || st.bits == nil || st.depth == nil {
		return
	}
	focal := (float64(st.bufH) * 0.5) / math.Tan(v3.fov*math.Pi/360)
	drawCubeAt(st, voxelBlock{x: x, y: y, z: z, half: half, mat: mat, mask: mask}, focal)
}

func window3DDrawBatch(blocks []voxelBlock, maxDist float64) {
	st := gfxEnsure()
	if st.closed || st.bits == nil || st.depth == nil {
		return
	}
	focal := (float64(st.bufH) * 0.5) / math.Tan(v3.fov*math.Pi/360)
	maxSq := maxDist * maxDist
	cam := v3.cam
	fwd := v3.fwd
	right := v3.right
	up := v3.up
	tanV := math.Tan(v3.fov * math.Pi / 360)
	tanH := tanV * float64(st.bufW) / float64(st.bufH)
	const radius = 1.05 // 方块半边长 0.5，外接球半径 0.866，再加一点余量
	for _, b := range blocks {
		dx, dy, dz := b.x-cam.x, b.y-cam.y, b.z-cam.z
		if dx*dx+dy*dy+dz*dz > maxSq {
			continue
		}
		// 先用视锥把画面外的方块整块剔掉，再进入逐面光栅化。
		// 方块的包围球直径很小，画面里只看得到一小部分方块，这一刀能省掉一半以上的光栅化工作。
		cx := dx*right.x + dy*right.y + dz*right.z
		cy := dx*up.x + dy*up.y + dz*up.z
		cz := dx*fwd.x + dy*fwd.y + dz*fwd.z
		if cz < -radius {
			continue
		}
		if cz > radius {
			limY := cz*tanV + radius
			if cy > limY || cy < -limY {
				continue
			}
			limX := cz*tanH + radius
			if cx > limX || cx < -limX {
				continue
			}
		}
		drawCubeAt(st, b, focal)
	}
}

func drawCubeAt(st *gfxState, b voxelBlock, focal float64) {
	h := b.half
	x, y, z := b.x, b.y, b.z
	x0, x1 := x-h, x+h
	y0, y1 := y-h, y+h
	z0, z1 := z-h, z+h
	cam := v3.cam
	mat := voxelMatIndex(b.mat)
	m := &voxelMats[mat]
	mask := b.mask
	if mask == 0 {
		return
	}

	if mask&4 != 0 && cam.y > y1 { // 顶面 +Y
		drawFace(st,
			[4]vtx3{{x0, y1, z0, 0, 0}, {x1, y1, z0, 16, 0}, {x1, y1, z1, 16, 16}, {x0, y1, z1, 0, 16}},
			&m.top, 1.0, focal)
	}
	if mask&8 != 0 && cam.y < y0 { // 底面 -Y
		drawFace(st,
			[4]vtx3{{x0, y0, z1, 0, 0}, {x1, y0, z1, 16, 0}, {x1, y0, z0, 16, 16}, {x0, y0, z0, 0, 16}},
			&m.bottom, 0.55, focal)
	}
	if mask&1 != 0 && cam.x > x1 { // +X
		drawFace(st,
			[4]vtx3{{x1, y1, z0, 0, 0}, {x1, y1, z1, 16, 0}, {x1, y0, z1, 16, 16}, {x1, y0, z0, 0, 16}},
			&m.side, 0.86, focal)
	}
	if mask&2 != 0 && cam.x < x0 { // -X
		drawFace(st,
			[4]vtx3{{x0, y1, z1, 0, 0}, {x0, y1, z0, 16, 0}, {x0, y0, z0, 16, 16}, {x0, y0, z1, 0, 16}},
			&m.side, 0.74, focal)
	}
	if mask&16 != 0 && cam.z > z1 { // +Z
		drawFace(st,
			[4]vtx3{{x0, y1, z1, 0, 0}, {x1, y1, z1, 16, 0}, {x1, y0, z1, 16, 16}, {x0, y0, z1, 0, 16}},
			&m.side, 0.92, focal)
	}
	if mask&32 != 0 && cam.z < z0 { // -Z
		drawFace(st,
			[4]vtx3{{x1, y1, z0, 0, 0}, {x0, y1, z0, 16, 0}, {x0, y0, z0, 16, 16}, {x1, y0, z0, 0, 16}},
			&m.side, 0.82, focal)
	}
}

func drawFace(st *gfxState, quad [4]vtx3, tex *[16][16]uint32, shade, focal float64) {
	var camPoly [4]camVtx
	for i := 0; i < 4; i++ {
		p := quad[i]
		dx, dy, dz := p.x-v3.cam.x, p.y-v3.cam.y, p.z-v3.cam.z
		camPoly[i] = camVtx{
			x: dx*v3.right.x + dy*v3.right.y + dz*v3.right.z,
			y: dx*v3.up.x + dy*v3.up.y + dz*v3.up.z,
			z: dx*v3.fwd.x + dy*v3.fwd.y + dz*v3.fwd.z,
			u: p.u,
			v: p.v,
		}
	}
	const nearZ = 0.06
	var clippedBuf [8]camVtx
	n := clipNear(camPoly[:], clippedBuf[:], nearZ)
	if n < 3 {
		return
	}
	var scr [8]scrVtx
	for i := 0; i < n; i++ {
		c := clippedBuf[i]
		z := c.z
		if z < nearZ {
			z = nearZ
		}
		invZ := 1.0 / z
		scr[i] = scrVtx{
			x:       float64(st.bufW)*0.5 + c.x*focal*invZ,
			y:       float64(st.bufH)*0.5 - c.y*focal*invZ,
			invZ:    invZ,
			uOverZ:  c.u * invZ,
			vOverZ:  c.v * invZ,
		}
	}
	for i := 1; i+1 < n; i++ {
		rasterTri(st, scr[0], scr[i], scr[i+1], tex, shade)
	}
}

func clipNear(src []camVtx, dst []camVtx, near float64) int {
	n := len(src)
	out := 0
	for i := 0; i < n; i++ {
		a := src[i]
		b := src[(i+1)%n]
		ain := a.z >= near
		bin := b.z >= near
		if ain {
			if out < len(dst) {
				dst[out] = a
				out++
			}
		}
		if ain != bin {
			t := (near - a.z) / (b.z - a.z)
			if out < len(dst) {
				dst[out] = camVtx{
					x: a.x + (b.x-a.x)*t,
					y: a.y + (b.y-a.y)*t,
					z: near,
					u: a.u + (b.u-a.u)*t,
					v: a.v + (b.v-a.v)*t,
				}
				out++
			}
		}
	}
	return out
}

func rasterTri(st *gfxState, a, b, c scrVtx, tex *[16][16]uint32, shade float64) {
	den := (b.y-c.y)*(a.x-c.x) + (c.x-b.x)*(a.y-c.y)
	if den > -1e-9 && den < 1e-9 {
		return
	}
	W, H := st.bufW, st.bufH
	minX := int(math.Floor(math.Min(a.x, math.Min(b.x, c.x))))
	maxX := int(math.Ceil(math.Max(a.x, math.Max(b.x, c.x))))
	minY := int(math.Floor(math.Min(a.y, math.Min(b.y, c.y))))
	maxY := int(math.Ceil(math.Max(a.y, math.Max(b.y, c.y))))
	if minX < 0 {
		minX = 0
	}
	if minY < 0 {
		minY = 0
	}
	if maxX > W-1 {
		maxX = W - 1
	}
	if maxY > H-1 {
		maxY = H - 1
	}
	if minX > maxX || minY > maxY {
		return
	}
	invDen := 1.0 / den
	// 重心坐标在屏幕上都是 x、y 的一次函数：算出每行起点和每像素增量，内层循环
	// 只做加减，把乘法和平凡的重复计算都移出像素循环。
	A := (b.y - c.y) * invDen
	B := (c.x - b.x) * invDen
	C := (c.y - a.y) * invDen
	D := (a.x - c.x) * invDen
	invZ0, invZ1, invZ2 := a.invZ, b.invZ, c.invZ
	iz02, iz12 := invZ0-invZ2, invZ1-invZ2
	u0, u1, u2 := a.uOverZ, b.uOverZ, c.uOverZ
	v0, v1, v2 := a.vOverZ, b.vOverZ, c.vOverZ
	u02, u12 := u0-u2, u1-u2
	v02, v12 := v0-v2, v1-v2
	fogR := float64((v3.fogColor >> 16) & 0xFF)
	fogG := float64((v3.fogColor >> 8) & 0xFF)
	fogB := float64(v3.fogColor & 0xFF)
	fogNear, fogFar := v3.fogNear, v3.fogFar
	fogSpan := fogFar - fogNear
	baseX := float64(minX) + 0.5 - c.x
	for py := minY; py <= maxY; py++ {
		yy := float64(py) + 0.5
		row := py * W
		dy := yy - c.y
		w0 := A*baseX + B*dy
		w1 := C*baseX + D*dy
		for px := minX; px <= maxX; px++ {
			w2 := 1.0 - w0 - w1
			if w0 >= -1e-6 && w1 >= -1e-6 && w2 >= -1e-6 {
				invz := invZ2 + w0*iz02 + w1*iz12
				if invz > 0 {
					z := 1.0 / invz
					idx := row + px
					if z < float64(st.depth[idx]) {
						u := (u2 + w0*u02 + w1*u12) * z
						v := (v2 + w0*v02 + w1*v12) * z
						tx := int(u)
						ty := int(v)
						if tx < 0 {
							tx = 0
						} else if tx > 15 {
							tx = 15
						}
						if ty < 0 {
							ty = 0
						} else if ty > 15 {
							ty = 15
						}
						col := tex[ty][tx]
						rr := float64((col>>16)&0xFF) * shade
						gg := float64((col>>8)&0xFF) * shade
						bb := float64(col&0xFF) * shade
						if fogSpan > 0 && z > fogNear {
							ft := (z - fogNear) / fogSpan
							if ft > 1 {
								ft = 1
							}
							rr += (fogR - rr) * ft
							gg += (fogG - gg) * ft
							bb += (fogB - bb) * ft
						}
						ir, ig, ib := uint32(rr), uint32(gg), uint32(bb)
						if ir > 255 {
							ir = 255
						}
						if ig > 255 {
							ig = 255
						}
						if ib > 255 {
							ib = 255
						}
						st.depth[idx] = float32(z)
						st.bits[idx] = (ir << 16) | (ig << 8) | ib
					}
				}
			}
			w0 += A
			w1 += C
		}
	}
}

type lineVtx struct {
	x, y, invZ float64
}

// window3DDrawWire 给选中的方块描一个亮色线框（带深度测试，稍微往里偏一点避免被方块本身遮住）。
func window3DDrawWire(x, y, z float64, color uint32) {
	st := gfxEnsure()
	if st.closed || st.bits == nil || st.depth == nil {
		return
	}
	focal := (float64(st.bufH) * 0.5) / math.Tan(v3.fov*math.Pi/360)
	const h = 0.505
	corners := [8]vec3{
		{x - h, y - h, z - h}, {x + h, y - h, z - h}, {x + h, y + h, z - h}, {x - h, y + h, z - h},
		{x - h, y - h, z + h}, {x + h, y - h, z + h}, {x + h, y + h, z + h}, {x - h, y + h, z + h},
	}
	edges := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	const nearZ = 0.06
	c := color & 0xFFFFFF
	for _, e := range edges {
		a := corners[e[0]]
		b := corners[e[1]]
		da := vec3{a.x - v3.cam.x, a.y - v3.cam.y, a.z - v3.cam.z}
		db := vec3{b.x - v3.cam.x, b.y - v3.cam.y, b.z - v3.cam.z}
		ca := camVtx{
			x: da.x*v3.right.x + da.y*v3.right.y + da.z*v3.right.z,
			y: da.x*v3.up.x + da.y*v3.up.y + da.z*v3.up.z,
			z: da.x*v3.fwd.x + da.y*v3.fwd.y + da.z*v3.fwd.z,
		}
		cb := camVtx{
			x: db.x*v3.right.x + db.y*v3.right.y + db.z*v3.right.z,
			y: db.x*v3.up.x + db.y*v3.up.y + db.z*v3.up.z,
			z: db.x*v3.fwd.x + db.y*v3.fwd.y + db.z*v3.fwd.z,
		}
		if ca.z < nearZ && cb.z < nearZ {
			continue
		}
		if ca.z < nearZ {
			t := (nearZ - ca.z) / (cb.z - ca.z)
			ca = camVtx{ca.x + (cb.x-ca.x)*t, ca.y + (cb.y-ca.y)*t, nearZ, 0, 0}
		} else if cb.z < nearZ {
			t := (nearZ - cb.z) / (ca.z - cb.z)
			cb = camVtx{cb.x + (ca.x-cb.x)*t, cb.y + (ca.y-cb.y)*t, nearZ, 0, 0}
		}
		ia := 1.0 / ca.z
		ib := 1.0 / cb.z
		la := lineVtx{float64(st.bufW)*0.5 + ca.x*focal*ia, float64(st.bufH)*0.5 - ca.y*focal*ia, ia}
		lb := lineVtx{float64(st.bufW)*0.5 + cb.x*focal*ib, float64(st.bufH)*0.5 - cb.y*focal*ib, ib}
		plotDepthLine(st, la, lb, c)
	}
}

func plotDepthLine(st *gfxState, a, b lineVtx, color uint32) {
	dx := b.x - a.x
	dy := b.y - a.y
	steps := int(math.Max(math.Abs(dx), math.Abs(dy)))
	if steps <= 0 {
		steps = 1
	}
	if steps > 4000 {
		steps = 4000
	}
	W, H := st.bufW, st.bufH
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		px := int(a.x + dx*t)
		py := int(a.y + dy*t)
		if px < 0 || px >= W || py < 0 || py >= H {
			continue
		}
		invz := a.invZ + (b.invZ-a.invZ)*t
		if invz <= 0 {
			continue
		}
		z := 1.0 / invz
		for oy := 0; oy <= 1; oy++ {
			for ox := 0; ox <= 1; ox++ {
				qx, qy := px+ox, py+oy
				if qx < 0 || qx >= W || qy < 0 || qy >= H {
					continue
				}
				idx := qy*W + qx
				if z < float64(st.depth[idx])+0.06 {
					st.bits[idx] = color
				}
			}
		}
	}
}