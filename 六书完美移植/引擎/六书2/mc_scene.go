package main

// 六书 2.0：Minecraft 26.1.2 场景渲染器。
// 用官方贴图数组 + 官方方块模型烘焙网格，在 EGL/OpenGL ES 3.2 上离屏渲染，
// 六书脚本通过 造物_* 内置函数控制镜头、天空、视距并出图。

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type SceneChunk struct {
	OpaqueID int
	TransID  int
	Faces    int
	CenterX  float64
	CenterZ  float64
}

type Scene struct {
	W, H        int
	Assets      *AssetLib
	World       *World
	CamX, CamY  float64
	CamZ        float64
	Yaw, Pitch  float64
	FOV         float64
	TopColor    [3]float32
	Horizon     [3]float32
	SunDir      [3]float32
	SunColor    [3]float32
	FogColor    [3]float32
	FogNear     float64
	FogFar      float64
	Radius      int
	Chunks      map[[2]int32]*SceneChunk
	Dirty       map[[2]int32]bool
	MeshChunks  int
	MeshFaces   int
	MeshMS      int64
	FrameMS     int64
	LastFaces   int
	FrustumCull bool
	// 六书 2.0 原生窗口与可玩交互
	Windowed bool
	SelOn    bool
	SelX     int
	SelY     int
	SelZ     int
	Hud      *HudState
	// 联机模式（M2）：场景直接接收原版 26.1.2 服务端区块数据包
	Net     *NetSession
	NetAddr string
	// M2.2 多人联机：官方默认皮肤库、皮肤选择缓存与远端玩家网格
	Skins        *SkinLibrary
	SkinChoice   map[[16]byte]int
	PlayerMeshes map[int]int
}

var sceneRegistry = map[int]*Scene{}
var nextSceneID = 1
var currentGLSize = [2]int{0, 0}
var currentWindowed = false
var glInited bool

func closeAllScenes() {
	for _, sc := range sceneRegistry {
		for _, ch := range sc.Chunks {
			if ch.OpaqueID >= 0 {
				glMeshFree(ch.OpaqueID)
			}
			if ch.TransID >= 0 {
				glMeshFree(ch.TransID)
			}
		}
	}
	sceneRegistry = map[int]*Scene{}
	nextSceneID = 1
}

func newScene(w, h int, jarPath, worldRoot string) (*Scene, error) {
	return newSceneMode(w, h, jarPath, worldRoot, false, "")
}

// newWindowScene 创建带 X11 窗口 + EGL 表面的 2.0 场景（仅 Linux cgo 后端可用）。
func newWindowScene(w, h int, title, jarPath, worldRoot string) (*Scene, error) {
	return newSceneMode(w, h, jarPath, worldRoot, true, title)
}

func newSceneMode(w, h int, jarPath, worldRoot string, windowed bool, title string) (*Scene, error) {
	if w < 64 || h < 64 || w > 4096 || h > 4096 {
		return nil, fmt.Errorf("画面尺寸要在 64~4096 之间（现在 %d × %d）", w, h)
	}
	closeAllScenes()
	if glInited && (currentGLSize != [2]int{w, h} || currentWindowed != windowed) {
		glShutdown()
		glInited = false
	}
	if !glInited {
		var err error
		if windowed {
			err = glInitWindow(w, h, title)
		} else {
			err = glInit(w, h)
		}
		if err != nil {
			return nil, err
		}
		glInited = true
		currentGLSize = [2]int{w, h}
		currentWindowed = windowed
	}
	t0 := time.Now()
	a, err := loadAssets(jarPath)
	if err != nil {
		return nil, err
	}
	if err := glUploadAtlas(a.LayerData, a.LayerW, a.LayerH, a.LayerCount); err != nil {
		return nil, err
	}
	wld, err := loadWorld(worldRoot, 0)
	if err != nil {
		return nil, err
	}
	if wld.AirState != nil {
		wld.AirState.ID = a.BlockID["air"]
	}
	for _, st := range wld.StateList {
		if id, ok := a.BlockID[st.Name]; ok {
			st.ID = id
		} else {
			st.ID = -1
		}
		if m := a.BakeState(st); m != nil {
			st.Model = m
			st.IsFull = m.IsFullOpaque
		}
	}
	sc := &Scene{
		W: w, H: h, Assets: a, World: wld,
		FOV: 70, Radius: 6,
		TopColor: [3]float32{0.34, 0.52, 0.94},
		Horizon:  [3]float32{0.72, 0.84, 1.0},
		SunDir:   normalize3([3]float32{0.38, 0.72, 0.28}),
		SunColor: [3]float32{1.0, 0.95, 0.78},
		FogColor: [3]float32{0.72, 0.84, 1.0},
		Chunks:   map[[2]int32]*SceneChunk{},
		Dirty:    map[[2]int32]bool{},
		Windowed: windowed,
		Hud:      newHudState(a),
	}
	// 默认镜头放在出生点上方
	sc.CamX, sc.CamZ = 0.5, 0.5
	top := wld.TopSolidY(0, 0)
	sc.CamY = float64(top) + 8
	sc.Yaw, sc.Pitch = 20, -18
	sc.FogNear = 72
	sc.FogFar = 108
	_ = t0
	return sc, nil
}

func normalize3(v [3]float32) [3]float32 {
	l := float32(math.Sqrt(float64(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])))
	if l < 1e-6 {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{v[0] / l, v[1] / l, v[2] / l}
}

func (sc *Scene) camBasis() (fwd, right, up [3]float32) {
	yaw := float32(sc.Yaw * math.Pi / 180)
	pitch := float32(sc.Pitch * math.Pi / 180)
	cp := float32(math.Cos(float64(pitch)))
	fwd = normalize3([3]float32{float32(math.Sin(float64(yaw))) * cp, float32(math.Sin(float64(pitch))), float32(math.Cos(float64(yaw))) * cp})
	// right = normalize(cross(f, (0,1,0))) = (-f.z, 0, f.x)
	right = normalize3([3]float32{-fwd[2], 0, fwd[0]})
	up = normalize3([3]float32{right[1]*fwd[2] - right[2]*fwd[1], right[2]*fwd[0] - right[0]*fwd[2], right[0]*fwd[1] - right[1]*fwd[0]})
	return
}

func matMul4(a, b []float32) []float32 {
	out := make([]float32, 16)
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			var s float32
			for k := 0; k < 4; k++ {
				s += a[k*4+r] * b[c*4+k]
			}
			out[c*4+r] = s
		}
	}
	return out
}

func (sc *Scene) viewProj() ([]float32, [3]float32, [3]float32, [3]float32) {
	fwd, right, up := sc.camBasis()
	eye := [3]float32{float32(sc.CamX), float32(sc.CamY), float32(sc.CamZ)}
	view := make([]float32, 16)
	view[0], view[1], view[2] = right[0], up[0], -fwd[0]
	view[4], view[5], view[6] = right[1], up[1], -fwd[1]
	view[8], view[9], view[10] = right[2], up[2], -fwd[2]
	view[12] = -(right[0]*eye[0] + right[1]*eye[1] + right[2]*eye[2])
	view[13] = -(up[0]*eye[0] + up[1]*eye[1] + up[2]*eye[2])
	view[14] = fwd[0]*eye[0] + fwd[1]*eye[1] + fwd[2]*eye[2]
	view[15] = 1
	aspect := float32(sc.W) / float32(sc.H)
	near, far := float32(0.08), float32(1400)
	f := float32(1.0 / math.Tan(sc.FOV*math.Pi/360))
	proj := make([]float32, 16)
	proj[0] = f / aspect
	proj[5] = f
	proj[10] = (far + near) / (near - far)
	proj[11] = -1
	proj[14] = 2 * far * near / (near - far)
	return matMul4(proj, view), fwd, right, up
}

func tintColor(kind uint8, block string) [3]float32 {
	switch kind {
	case 1: // 草与植物
		return [3]float32{0.58, 0.76, 0.36}
	case 2: // 树叶
		if len(block) >= 6 && containsSub(block, "spruce") {
			return [3]float32{0.36, 0.59, 0.37}
		}
		return [3]float32{0.48, 0.69, 0.22}
	case 3: // 水
		return [3]float32{0.36, 0.56, 1.0}
	}
	return [3]float32{1, 1, 1}
}

func containsSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func dirShade(d int8) float32 {
	switch d {
	case 1:
		return 1.0
	case 2, 3:
		return 0.84
	case 4, 5:
		return 0.70
	case 0:
		return 0.55
	}
	return 0.9
}

var aoFactor = [4]float32{1.0, 0.82, 0.68, 0.55}

func isOccluding(st *BlockState) bool {
	return st != nil && !st.IsAir && st.Model != nil && st.Model.IsFullOpaque
}

func (w *World) occludes(x, y, z int) bool {
	st := w.StateAt(x, y, z)
	return isOccluding(st)
}

// 计算一个面四个顶点的 AO 系数。
func (w *World) faceAO(bx, by, bz int, q BakedFace) [4]float32 {
	res := [4]float32{1, 1, 1, 1}
	if q.Dir < 0 || q.Dir > 5 {
		return res
	}
	n := dirVec(q.Dir)
	// 面法向轴与两个切向轴
	nAxis := 0
	if n[1] != 0 {
		nAxis = 1
	} else if n[2] != 0 {
		nAxis = 2
	}
	t1 := (nAxis + 1) % 3
	t2 := (nAxis + 2) % 3
	verts := [4][3]float32{q.V0, q.V1, q.V2, q.V3}
	for i, v := range verts {
		p := [3]float64{float64(v[0]), float64(v[1]), float64(v[2])}
		ox, oy, oz := bx+int(n[0]), by+int(n[1]), bz+int(n[2])
		var d1, d2 [3]int
		s1 := 2*int(math.Round(p[t1])) - 1
		s2 := 2*int(math.Round(p[t2])) - 1
		if s1 == 0 {
			s1 = -1
		}
		if s2 == 0 {
			s2 = -1
		}
		if t1 == 0 {
			d1[0] = s1
		} else if t1 == 1 {
			d1[1] = s1
		} else {
			d1[2] = s1
		}
		if t2 == 0 {
			d2[0] = s2
		} else if t2 == 1 {
			d2[1] = s2
		} else {
			d2[2] = s2
		}
		side1 := w.occludes(ox+d1[0], oy+d1[1], oz+d1[2])
		side2 := w.occludes(ox+d2[0], oy+d2[1], oz+d2[2])
		corner := w.occludes(ox+d1[0]+d2[0], oy+d1[1]+d2[1], oz+d1[2]+d2[2])
		if side1 && side2 {
			res[i] = aoFactor[0] * 0.55
		} else {
			cnt := 0
			if side1 {
				cnt++
			}
			if side2 {
				cnt++
			}
			if corner {
				cnt++
			}
			res[i] = aoFactor[cnt]
		}
	}
	return res
}

func wouldCull(w *World, bx, by, bz int, self *BlockState, q BakedFace) bool {
	if q.CullDir < 0 {
		return false
	}
	d := dirVec(q.CullDir)
	nb := w.StateAt(bx+int(d[0]), by+int(d[1]), bz+int(d[2]))
	if nb == nil || nb.IsAir || nb.Model == nil {
		return false
	}
	nm := nb.Model
	if nm.IsFullOpaque {
		return true
	}
	if nb.Name == self.Name {
		if self.Model != nil && (self.Model.Cutout || self.Model.Translucent || self.Model.Liquid) {
			return true
		}
	}
	return false
}

// 把一个区块的方块烘焙成顶点/索引缓冲。
func (sc *Scene) buildChunkMesh(cx, cz int32) (overV []float32, overI []uint32, transV []float32, transI []uint32, faces int) {
	w := sc.World
	ch, ok := w.Chunks[[2]int32{cx, cz}]
	if !ok {
		return nil, nil, nil, nil, 0
	}
	for sy := w.MinSecY; sy <= w.MaxSecY; sy++ {
		sec := ch.Secs[sy]
		if sec == nil {
			continue
		}
		byBase := sy * 16
		for i := 0; i < 4096; i++ {
			pi := sec.Data[i]
			if int(pi) >= len(sec.Pal) {
				continue
			}
			st := sec.Pal[pi]
			if st.IsAir {
				continue
			}
			if st.Name == "light" || st.Name == "barrier" || st.Name == "structure_void" {
				continue
			}
			m := st.Model
			if m == nil {
				m = sc.Assets.BakeState(st)
			}
			if m == nil || len(m.Quads) == 0 {
				continue
			}
			lx := i & 15
			lz := (i >> 4) & 15
			ly := i >> 8
			bx, by, bz := int(cx)*16+lx, byBase+ly, int(cz)*16+lz
			for _, q := range m.Quads {
				if wouldCull(w, bx, by, bz, st, q) {
					continue
				}
				tc := tintColor(q.Tint, st.Name)
				ds := float32(1.0)
				if q.Shade && q.Dir >= 0 {
					ds = dirShade(q.Dir)
				}
				ao := [4]float32{1, 1, 1, 1}
				if m.IsFullCube && q.Shade && q.Tint != 3 {
					ao = w.faceAO(bx, by, bz, q)
				}
				verts := [4][3]float32{q.V0, q.V1, q.V2, q.V3}
				uvs := [4][2]float32{q.UV0, q.UV1, q.UV2, q.UV3}
				isTrans := m.Translucent
				var baseIdx int
				if isTrans {
					baseIdx = len(transV) / 9
				} else {
					baseIdx = len(overV) / 9
				}
				for k := 0; k < 4; k++ {
					x := float32(bx) + verts[k][0]
					y := float32(by) + verts[k][1]
					z := float32(bz) + verts[k][2]
					lit := ds * ao[k] * 0.99
					r := tc[0] * lit
					g := tc[1] * lit
					b := tc[2] * lit
					if r > 1 {
						r = 1
					}
					if g > 1 {
						g = 1
					}
					if b > 1 {
						b = 1
					}
					vtx := [9]float32{x, y, z, uvs[k][0], uvs[k][1], float32(q.Layer), r, g, b}
					if isTrans {
						transV = append(transV, vtx[:]...)
					} else {
						overV = append(overV, vtx[:]...)
					}
				}
				idx := [6]uint32{uint32(baseIdx), uint32(baseIdx + 1), uint32(baseIdx + 2), uint32(baseIdx), uint32(baseIdx + 2), uint32(baseIdx + 3)}
				if isTrans {
					transI = append(transI, idx[:]...)
				} else {
					overI = append(overI, idx[:]...)
				}
				faces++
			}
		}
	}
	return
}

func (sc *Scene) rebuildAroundCamera() {
	t0 := time.Now()
	ccx := int32(floorDiv(int(math.Floor(sc.CamX)), 16))
	ccz := int32(floorDiv(int(math.Floor(sc.CamZ)), 16))
	R := sc.Radius
	if R < 1 {
		R = 1
	}
	if R > 12 {
		R = 12
	}
	needed := map[[2]int32]bool{}
	for dx := -R; dx <= R; dx++ {
		for dz := -R; dz <= R; dz++ {
			if dx*dx+dz*dz > (R+1)*(R+1) {
				continue
			}
			key := [2]int32{ccx + int32(dx), ccz + int32(dz)}
			if _, ok := sc.World.Chunks[key]; !ok {
				continue
			}
			needed[key] = true
		}
	}
	// 释放不再需要的区块网格（保持内存有界）
	for key, ch := range sc.Chunks {
		if !needed[key] {
			if ch.OpaqueID >= 0 {
				glMeshFree(ch.OpaqueID)
			}
			if ch.TransID >= 0 {
				glMeshFree(ch.TransID)
			}
			delete(sc.Chunks, key)
		}
	}
	totalFaces := 0
	for key := range needed {
		if old, ok := sc.Chunks[key]; ok && !sc.Dirty[key] {
			totalFaces += old.Faces
			continue
		}
		if old, ok := sc.Chunks[key]; ok {
			if old.OpaqueID >= 0 {
				glMeshFree(old.OpaqueID)
			}
			if old.TransID >= 0 {
				glMeshFree(old.TransID)
			}
			delete(sc.Chunks, key)
		}
		ov, oiF, tv, tiF, faces := sc.buildChunkMesh(key[0], key[1])
		ch := &SceneChunk{OpaqueID: -1, TransID: -1, Faces: faces,
			CenterX: float64(key[0])*16 + 8, CenterZ: float64(key[1])*16 + 8}
		if len(ov) > 0 && len(oiF) > 0 {
			ch.OpaqueID = glMeshUpload(-1, ov, oiF)
		}
		if len(tv) > 0 && len(tiF) > 0 {
			ch.TransID = glMeshUpload(-1, tv, tiF)
		}
		sc.Chunks[key] = ch
		delete(sc.Dirty, key)
		totalFaces += faces
	}
	sc.MeshChunks = len(needed)
	sc.MeshFaces = totalFaces
	sc.MeshMS = time.Since(t0).Milliseconds()
}

func (sc *Scene) draw() {
	t0 := time.Now()
	vp, fwd, right, up := sc.viewProj()
	glBeginFrame()
	tanHalf := float32(math.Tan(sc.FOV * math.Pi / 360))
	aspect := float32(sc.W) / float32(sc.H)
	glDrawSky(sc.TopColor, sc.Horizon, sc.SunDir, sc.SunColor, fwd, right, up, tanHalf, aspect)
	glSceneBegin(vp, float32(sc.CamX), float32(sc.CamY), float32(sc.CamZ),
		sc.FogColor[0], sc.FogColor[1], sc.FogColor[2], float32(sc.FogNear), float32(sc.FogFar))
	// 收集并排序区块（不透明近到远，半透明远到近）
	type item struct {
		ch   *SceneChunk
		dist float32
	}
	items := make([]item, 0, len(sc.Chunks))
	cx, cz := float32(sc.CamX), float32(sc.CamZ)
	for _, ch := range sc.Chunks {
		dx := float32(ch.CenterX) - cx
		dz := float32(ch.CenterZ) - cz
		items = append(items, item{ch, dx*dx + dz*dz})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].dist < items[j].dist })
	glSceneBegin(vp, float32(sc.CamX), float32(sc.CamY), float32(sc.CamZ),
		sc.FogColor[0], sc.FogColor[1], sc.FogColor[2], float32(sc.FogNear), float32(sc.FogFar))
	for _, it := range items {
		if it.ch.OpaqueID >= 0 {
			glDrawMesh(it.ch.OpaqueID, 0.08, 1.0, false)
		}
	}
	// 远端玩家（M2.2）：在不透明方块之后、半透明水面之前绘制，保证被地形遮挡、被水覆盖
	sc.drawRemotePlayers(vp)
	sort.Slice(items, func(i, j int) bool { return items[i].dist > items[j].dist })
	for _, it := range items {
		if it.ch.TransID >= 0 {
			glDrawMesh(it.ch.TransID, 0.02, 0.78, true)
		}
	}
	// 准星瞄准的方块：黑色线框（略透明），在雾/半透明之后画，仍然参与深度测试
	if sc.SelOn {
		glDrawBox(vp, float32(sc.SelX), float32(sc.SelY), float32(sc.SelZ),
			float32(sc.SelX+1), float32(sc.SelY+1), float32(sc.SelZ+1), 0.02, 0.02, 0.02, 0.92)
	}
	// 二维 HUD 叠加层（准星、九格物品栏、方块名、坐标、提示）
	sc.drawHUD()
	glEndFrame()
	if sc.Windowed {
		glPresent()
	}
	sc.LastFaces = sc.MeshFaces
	sc.FrameMS = time.Since(t0).Milliseconds()
}

// SetBlock 修改一个方块并标记所在区块（及跨区块边界的邻居）需要重新建网格。
func (sc *Scene) SetBlock(x, y, z, id int) bool {
	return sc.SetBlockState(x, y, z, id, nil)
}

// SetBlockState 带方块状态属性（如 facing=north,half=bottom,shape=straight）修改方块。
func (sc *Scene) SetBlockState(x, y, z, id int, props map[string]string) bool {
	if id < 0 || id >= len(sc.Assets.BlockNames) {
		return false
	}
	name := sc.Assets.BlockNames[id]
	w := sc.World
	st := w.internState("minecraft:"+name, props)
	st.ID = id
	if st.Model == nil {
		st.Model = sc.Assets.BakeState(st)
	}
	st.IsFull = st.Model != nil && st.Model.IsFullOpaque
	if !w.SetBlock(x, y, z, st) {
		return false
	}
	cx, cz := floorDiv(x, 16), floorDiv(z, 16)
	sc.Dirty[[2]int32{int32(cx), int32(cz)}] = true
	lx, lz := floorMod(x, 16), floorMod(z, 16)
	if lx == 0 {
		sc.Dirty[[2]int32{int32(cx - 1), int32(cz)}] = true
	}
	if lx == 15 {
		sc.Dirty[[2]int32{int32(cx + 1), int32(cz)}] = true
	}
	if lz == 0 {
		sc.Dirty[[2]int32{int32(cx), int32(cz - 1)}] = true
	}
	if lz == 15 {
		sc.Dirty[[2]int32{int32(cx), int32(cz + 1)}] = true
	}
	return true
}

// PickBlock 从镜头沿视线步进，返回命中的第一个非空气非液体方块与命中面法向。
func (sc *Scene) PickBlock(maxDist float64) (hit bool, bx, by, bz, nx, ny, nz, id int) {
	fwd, _, _ := sc.camBasis()
	ox, oy, oz := sc.CamX, sc.CamY, sc.CamZ
	lastX, lastY, lastZ := floorDiv(int(math.Floor(ox)), 1), floorDiv(int(math.Floor(oy)), 1), floorDiv(int(math.Floor(oz)), 1)
	step := 0.04
	for t := 0.0; t <= maxDist; t += step {
		x := int(math.Floor(ox + float64(fwd[0])*t))
		y := int(math.Floor(oy + float64(fwd[1])*t))
		z := int(math.Floor(oz + float64(fwd[2])*t))
		if x == lastX && y == lastY && z == lastZ {
			continue
		}
		st := sc.World.StateAt(x, y, z)
		if st != nil && !st.IsAir && st.Name != "water" && st.Name != "lava" {
			// 4 格步进在斜向射线里可能一帧跨两个轴：选「最近跨过」的那个轴作为命中面，保证法向是轴对齐单位向量
			best := math.Inf(-1)
			nx, ny, nz := 0, 0, 0
			if x != lastX && fwd[0] != 0 {
				bound := float64(x)
				if fwd[0] < 0 {
					bound = float64(lastX)
				}
				if tt := (bound - ox) / float64(fwd[0]); tt > best {
					best = tt
					nx, ny, nz = lastX-x, 0, 0
				}
			}
			if y != lastY && fwd[1] != 0 {
				bound := float64(y)
				if fwd[1] < 0 {
					bound = float64(lastY)
				}
				if tt := (bound - oy) / float64(fwd[1]); tt > best {
					best = tt
					nx, ny, nz = 0, lastY-y, 0
				}
			}
			if z != lastZ && fwd[2] != 0 {
				bound := float64(z)
				if fwd[2] < 0 {
					bound = float64(lastZ)
				}
				if tt := (bound - oz) / float64(fwd[2]); tt > best {
					best = tt
					nx, ny, nz = 0, 0, lastZ-z
				}
			}
			return true, x, y, z, nx, ny, nz, st.ID
		}
		lastX, lastY, lastZ = x, y, z
	}
	return false, 0, 0, 0, 0, 0, 0, -1
}

func (sc *Scene) savePNG(path string) error {
	pix := glReadPixels()
	if len(pix) != sc.W*sc.H*4 {
		return fmt.Errorf("读取帧缓冲失败（得到 %d 字节）", len(pix))
	}
	img := image.NewNRGBA(image.Rect(0, 0, sc.W, sc.H))
	for y := 0; y < sc.H; y++ {
		srcRow := (sc.H - 1 - y) * sc.W * 4
		dstRow := y * sc.W * 4
		for x := 0; x < sc.W; x++ {
			s := srcRow + x*4
			d := dstRow + x*4
			img.Pix[d] = pix[s]
			img.Pix[d+1] = pix[s+1]
			img.Pix[d+2] = pix[s+2]
			img.Pix[d+3] = 255
		}
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		_ = os.MkdirAll(dir, 0755)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
