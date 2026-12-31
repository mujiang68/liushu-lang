package main

// 六书 2.0：M2.2 远端玩家皮肤与立体模型渲染。
// 皮肤取自 26.1.2 官方 client.jar 的 18 张默认皮肤；按原版 DefaultPlayerSkin 规则
// （UUID.hashCode 对 18 取模）选择。若玩家列表带有正版 textures 属性，也会尝试下载自定义皮肤。
// 模型按原版玩家比例（8×8 头、8×12 躯干、4×12 手臂/腿，整体 15/16 缩放）生成六个立方体网格。

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"net/http"
	"time"
)

var defaultSkinOrder = []string{
	"slim/alex", "slim/ari", "slim/efe", "slim/kai", "slim/makena", "slim/noor", "slim/steve", "slim/sunny", "slim/zuri",
	"wide/alex", "wide/ari", "wide/efe", "wide/kai", "wide/makena", "wide/noor", "wide/steve", "wide/sunny", "wide/zuri",
}

type SkinLibrary struct {
	JarPath string
	tex     map[string]int
	rgba    map[string][]byte
	failed  map[string]bool
	lastErr string
}

func newSkinLibrary(jarPath string) *SkinLibrary {
	return &SkinLibrary{
		JarPath: jarPath,
		tex:     map[string]int{},
		rgba:    map[string][]byte{},
		failed:  map[string]bool{},
	}
}

// 原版 DefaultPlayerSkin.get(UUID)：UUID.hashCode() 对 18 取模（floorMod）。
func defaultSkinForUUID(u [16]byte) (string, bool) {
	msb := int64(binary.BigEndian.Uint64(u[0:8]))
	lsb := int64(binary.BigEndian.Uint64(u[8:16]))
	h := uint64(msb ^ lsb)
	hc := int32(uint32(h) ^ uint32(h>>32))
	idx := int(hc) % len(defaultSkinOrder)
	if idx < 0 {
		idx += len(defaultSkinOrder)
	}
	entry := defaultSkinOrder[idx]
	if len(entry) >= 5 && entry[:5] == "slim/" {
		return entry[5:], true
	}
	return entry[5:], false
}

func imageToRGBA64(img image.Image) ([]byte, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst.Pix, w, h
}

func (sl *SkinLibrary) upload(key string, img image.Image) int {
	if id, ok := sl.tex[key]; ok {
		return id
	}
	if sl.failed[key] {
		return -1
	}
	rgba, w, h := imageToRGBA64(img)
	id := glSkinUpload(rgba, w, h)
	if id < 0 {
		sl.lastErr = fmt.Sprintf("皮肤纹理上传失败（%d×%d，像素 %d 字节，GL：%s）", w, h, len(rgba), glErrorText())
		sl.failed[key] = true
		return -1
	}
	sl.rgba[key] = rgba
	sl.tex[key] = id
	return id
}

func (sl *SkinLibrary) defaultSkinTex(name string, slim bool) int {
	kind := "wide"
	if slim {
		kind = "slim"
	}
	key := kind + "/" + name
	if id, ok := sl.tex[key]; ok {
		return id
	}
	if sl.failed[key] {
		return -1
	}
	zr, err := zip.OpenReader(sl.JarPath)
	if err != nil {
		sl.lastErr = "打开客户端包失败：" + err.Error()
		sl.failed[key] = true
		return -1
	}
	defer zr.Close()
	want := "assets/minecraft/textures/entity/player/" + key + ".png"
	var rc io.ReadCloser
	for _, f := range zr.File {
		if f.Name == want {
			rc, err = f.Open()
			break
		}
	}
	if err != nil || rc == nil {
		sl.lastErr = "客户端包缺少皮肤：" + want
		sl.failed[key] = true
		return -1
	}
	defer rc.Close()
	img, err := png.Decode(rc)
	if err != nil {
		sl.lastErr = "皮肤解码失败：" + err.Error()
		sl.failed[key] = true
		return -1
	}
	return sl.upload(key, img)
}

func (sl *SkinLibrary) urlSkinTex(url string) int {
	if url == "" {
		return -1
	}
	key := "url:" + url
	if id, ok := sl.tex[key]; ok {
		return id
	}
	if sl.failed[key] {
		return -1
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		sl.failed[key] = true
		return -1
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		sl.failed[key] = true
		return -1
	}
	img, err := png.Decode(resp.Body)
	if err != nil {
		sl.failed[key] = true
		return -1
	}
	b := img.Bounds()
	if b.Dx() != 64 || b.Dy() != 64 {
		sl.failed[key] = true
		return -1
	}
	return sl.upload(key, img)
}

// 给远端玩家选皮肤：优先正版 textures 属性（下载并缓存），否则按原版默认皮肤规则。
func (sc *Scene) skinIndexForPlayer(p *RemotePlayer) int {
	if sc.Skins == nil {
		return -1
	}
	if p.SkinURL != "" {
		if id := sc.Skins.urlSkinTex(p.SkinURL); id >= 0 {
			return id
		}
	}
	if sc.SkinChoice == nil {
		sc.SkinChoice = map[[16]byte]int{}
	}
	if id, ok := sc.SkinChoice[p.UUID]; ok {
		return id
	}
	name, slim := defaultSkinForUUID(p.UUID)
	if p.Slim {
		slim = true
	}
	id := sc.Skins.defaultSkinTex(name, slim)
	sc.SkinChoice[p.UUID] = id
	return id
}

// ---------- 玩家立体模型 ----------

type p3 struct{ x, y, z float32 }

func rotXAt(p p3, py, deg float32) p3 {
	r := deg * math.Pi / 180
	c, s := float32(math.Cos(float64(r))), float32(math.Sin(float64(r)))
	y := p.y - py
	return p3{p.x, y*c - p.z*s + py, y*s + p.z*c}
}

func rotYAt(p p3, deg float32) p3 {
	r := deg * math.Pi / 180
	c, s := float32(math.Cos(float64(r))), float32(math.Sin(float64(r)))
	return p3{p.x*c + p.z*s, p.y, -p.x*s + p.z*c}
}

type playerFace struct {
	pts [4]p3
	uvs [4][2]float32
	sh  float32
}

func skinCubeFaces(x0, y0, z0, x1, y1, z1, u0, v0, w, h, d float32) []playerFace {
	const inv = 1.0 / 64.0
	uv := func(px, py float32) [2]float32 { return [2]float32{px * inv, py * inv} }
	faces := make([]playerFace, 0, 6)
	// 正面 +Z（u0+d, v0+d, w, h）
	fu := u0 + d
	faces = append(faces, playerFace{
		pts: [4]p3{{x0, y1, z1}, {x1, y1, z1}, {x1, y0, z1}, {x0, y0, z1}},
		uvs: [4][2]float32{uv(fu, v0+d), uv(fu+w, v0+d), uv(fu+w, v0+d+h), uv(fu, v0+d+h)},
		sh:  0.88,
	})
	// 背面 -Z（u0+d+w+d, v0+d, w, h）
	bu := u0 + d + w + d
	faces = append(faces, playerFace{
		pts: [4]p3{{x1, y1, z0}, {x0, y1, z0}, {x0, y0, z0}, {x1, y0, z0}},
		uvs: [4][2]float32{uv(bu, v0+d), uv(bu+w, v0+d), uv(bu+w, v0+d+h), uv(bu, v0+d+h)},
		sh:  0.68,
	})
	// 角色右侧 -X（u0, v0+d, d, h）
	faces = append(faces, playerFace{
		pts: [4]p3{{x0, y1, z0}, {x0, y1, z1}, {x0, y0, z1}, {x0, y0, z0}},
		uvs: [4][2]float32{uv(u0, v0+d), uv(u0+d, v0+d), uv(u0+d, v0+d+h), uv(u0, v0+d+h)},
		sh:  0.76,
	})
	// 角色左侧 +X（u0+d+w, v0+d, d, h）
	lu := u0 + d + w
	faces = append(faces, playerFace{
		pts: [4]p3{{x1, y1, z1}, {x1, y1, z0}, {x1, y0, z0}, {x1, y0, z1}},
		uvs: [4][2]float32{uv(lu, v0+d), uv(lu+d, v0+d), uv(lu+d, v0+d+h), uv(lu, v0+d+h)},
		sh:  0.78,
	})
	// 顶面 +Y（u0+d, v0, w, d）
	tu := u0 + d
	faces = append(faces, playerFace{
		pts: [4]p3{{x0, y1, z0}, {x1, y1, z0}, {x1, y1, z1}, {x0, y1, z1}},
		uvs: [4][2]float32{uv(tu, v0), uv(tu+w, v0), uv(tu+w, v0+d), uv(tu, v0+d)},
		sh:  1.0,
	})
	// 底面 -Y（u0+d+w, v0, w, d）
	bu2 := u0 + d + w
	faces = append(faces, playerFace{
		pts: [4]p3{{x0, y0, z0}, {x1, y0, z0}, {x1, y0, z1}, {x0, y0, z1}},
		uvs: [4][2]float32{uv(bu2, v0), uv(bu2+w, v0), uv(bu2+w, v0+d), uv(bu2, v0+d)},
		sh:  0.55,
	})
	return faces
}

// buildPlayerMesh 生成某名远端玩家的完整网格（世界坐标，9 个浮点每顶点）。
func (sc *Scene) buildPlayerMesh(p *RemotePlayer, slim bool) ([]float32, []uint32) {
	now := time.Now()
	moving := p.Moving && now.Sub(p.LastMove) < 350*time.Millisecond
	walk := float64(0)
	if moving {
		walk = math.Sin(p.WalkPhase)
	} else {
		// 站立时四肢回到自然位置
	}
	swing := 0.0
	if !p.SwingAt.IsZero() {
		age := now.Sub(p.SwingAt).Seconds()
		if age >= 0 && age < 0.32 {
			swing = -math.Sin(age/0.32*math.Pi) * 1.35
		}
	}
	armW := float32(4)
	if slim {
		armW = 3
	}
	// 各部件在模型像素坐标中的立方体 + 旋转函数
	type part struct {
		x0, y0, z0, x1, y1, z1 float32
		u, v                   float32
		rot                    func(p3) p3
	}
	bodyRot := func(q p3) p3 { return q }
	legSwingR := float32(-walk * 0.72)
	legSwingL := float32(walk * 0.72)
	armSwingR := float32(walk*0.55) + float32(swing)
	armSwingL := float32(-walk * 0.55)
	parts := []part{
		// 头：UV(0,0)，底面 y=24
		{-4, 24, -4, 4, 32, 4, 0, 0, func(q p3) p3 {
			q = rotXAt(q, 24, float32(p.Pitch))
			relYaw := float32(wrapDeg(p.HeadYaw - p.Yaw))
			return rotYAt(q, relYaw)
		}},
		// 躯干：UV(16,16)，y 12..24
		{-4, 12, -2, 4, 24, 2, 16, 16, bodyRot},
		// 角色右臂 -X：UV(40,16)，肩部枢轴 y=22
		{-4 - armW, 12, -2, -4, 24, 2, 40, 16, func(q p3) p3 { return rotXAt(q, 22, armSwingR) }},
		// 角色左臂 +X：UV(32,48)
		{4, 12, -2, 4 + armW, 24, 2, 32, 48, func(q p3) p3 { return rotXAt(q, 22, armSwingL) }},
		// 角色右腿 -X：UV(0,16)，枢轴 y=12
		{-4, 0, -2, 0, 12, 2, 0, 16, func(q p3) p3 { return rotXAt(q, 12, legSwingR) }},
		// 角色左腿 +X：UV(16,48)
		{0, 0, -2, 4, 12, 2, 16, 48, func(q p3) p3 { return rotXAt(q, 12, legSwingL) }},
	}
	verts := make([]float32, 0, 6*6*4*9)
	idx := make([]uint32, 0, 6*6*6)
	scale := float32(0.9375 / 16.0)
	yaw := float32(p.Yaw)
	for _, pt := range parts {
		faces := skinCubeFaces(pt.x0, pt.y0, pt.z0, pt.x1, pt.y1, pt.z1, pt.u, pt.v, pt.x1-pt.x0, pt.y1-pt.y0, pt.z1-pt.z0)
		for _, f := range faces {
			base := uint32(len(verts) / 9)
			for k := 0; k < 4; k++ {
				q := f.pts[k]
				if pt.rot != nil {
					q = pt.rot(q)
				}
				q = rotYAt(q, yaw)
				wx := float64(q.x * scale)
				wy := float64(q.y * scale)
				wz := float64(q.z * scale)
				sh := f.sh * 0.98
				verts = append(verts, float32(wx+p.X), float32(wy+p.Y), float32(wz+p.Z),
					f.uvs[k][0], f.uvs[k][1], 0, sh, sh, sh)
			}
			idx = append(idx, base, base+1, base+2, base, base+2, base+3)
		}
	}
	return verts, idx
}

// drawRemotePlayers 在区块之后绘制所有远端玩家。
func (sc *Scene) drawRemotePlayers(vp []float32) {
	ns := sc.Net
	if ns == nil || len(ns.ByEntity) == 0 {
		return
	}
	if sc.PlayerMeshes == nil {
		sc.PlayerMeshes = map[int]int{}
	}
	seenv := map[int]bool{}
	for id, p := range ns.ByEntity {
		if !p.HasEntity {
			continue
		}
		seenv[id] = true
		skinIdx := sc.skinIndexForPlayer(p)
		if skinIdx < 0 {
			ns.logf("远端玩家皮肤加载失败：%s（%s）", p.Name, sc.Skins.lastErr)
			continue
		}
		_, slim := defaultSkinForUUID(p.UUID)
		if p.Slim {
			slim = true
		}
		verts, idx := sc.buildPlayerMesh(p, slim)
		meshID := sc.PlayerMeshes[id]
		if meshID == 0 {
			meshID = glMeshUpload(-1, verts, idx)
			if meshID < 0 {
				ns.logf("远端玩家网格上传失败：%s", p.Name)
				continue
			}
			sc.PlayerMeshes[id] = meshID
			ns.logf("远端玩家网格已上传：%s 皮肤号=%d 网格=%d 顶点=%d 索引=%d 位置=(%.2f,%.2f,%.2f) 偏航=%.1f", p.Name, skinIdx, meshID, len(verts)/9, len(idx), p.X, p.Y, p.Z, p.Yaw)
		} else {
			glMeshUpload(meshID, verts, idx)
		}
		glDrawSkinMesh(meshID, skinIdx, vp,
			float32(sc.CamX), float32(sc.CamY), float32(sc.CamZ),
			sc.FogColor[0], sc.FogColor[1], sc.FogColor[2], float32(sc.FogNear), float32(sc.FogFar))
	}
	// 移除已下线玩家的网格
	for id, meshID := range sc.PlayerMeshes {
		if !seenv[id] {
			glMeshFree(meshID)
			delete(sc.PlayerMeshes, id)
		}
	}
}

var _ = bytes.NewReader
var _ = fmt.Sprintf
