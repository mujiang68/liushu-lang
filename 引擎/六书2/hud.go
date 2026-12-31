package main

// 六书 2.0：可玩原型的二维 HUD 叠加层。
// 用「字库.bin」（思源黑体位图，18×18 灰度）在内存里把准星、九格物品栏、
// 方块贴图图标、选中方块名、坐标/帧率、操作提示和消息合成一张 RGBA 图，
// 再作为 OpenGL 纹理整屏叠加到场景上；文字与界面全部中文。

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

//go:embed 字库.bin
var hudFontBin []byte

const (
	hudCellW = 18
	hudCellH = 18
)

type hudGlyph struct {
	adv int
	pix [hudCellW * hudCellH]byte
}

var hudGlyphs map[rune]*hudGlyph

func initHudFont() {
	if hudGlyphs != nil {
		return
	}
	hudGlyphs = map[rune]*hudGlyph{}
	if len(hudFontBin) < 24 || string(hudFontBin[:8]) != "LSHUFONT" {
		return
	}
	// 文件头：魔数 8 字节 + 版本 + 字数 + 格宽 + 格高（各 4 字节小端），共 24 字节
	cnt := int(binary.LittleEndian.Uint32(hudFontBin[12:16]))
	cw := int(binary.LittleEndian.Uint32(hudFontBin[16:20]))
	ch := int(binary.LittleEndian.Uint32(hudFontBin[20:24]))
	if cw != hudCellW || ch != hudCellH {
		return
	}
	off := 24
	for i := 0; i < cnt; i++ {
		if off+5+hudCellW*hudCellH > len(hudFontBin) {
			break
		}
		r := rune(binary.LittleEndian.Uint32(hudFontBin[off : off+4]))
		g := &hudGlyph{adv: int(hudFontBin[off+4])}
		if g.adv < 1 {
			g.adv = 1
		}
		copy(g.pix[:], hudFontBin[off+5:off+5+hudCellW*hudCellH])
		hudGlyphs[r] = g
		off += 5 + hudCellW*hudCellH
	}
}

type HudState struct {
	Assets    *AssetLib
	Show      bool
	Hotbar    []int
	Selected  int
	Hint      string
	InfoSet   bool
	InfoX     float64
	InfoY     float64
	InfoZ     float64
	FPS       float64
	Toast     string
	ToastTill time.Time
	icons     map[int][]byte
	lastKey   string
	uploaded  bool
	Updates   int
}

func newHudState(a *AssetLib) *HudState {
	initHudFont()
	return &HudState{
		Assets: a,
		Show:   true,
		Hint:   "WASD 移动 · 空格 跳跃 · 鼠标 视角 · 左键 挖掉 · 右键 放置 · 1-9 选方块 · F2 截图 · Esc 退出",
		icons:  map[int][]byte{},
	}
}

func (h *HudState) SetHotbar(ids []int) {
	if len(ids) > 9 {
		ids = ids[:9]
	}
	h.Hotbar = append([]int(nil), ids...)
	if h.Selected < 0 || h.Selected >= len(h.Hotbar) {
		h.Selected = 0
	}
}

func (h *HudState) Select(i int) {
	if i >= 0 && i < len(h.Hotbar) {
		h.Selected = i
	}
}

func (h *HudState) ShowToast(msg string, dur time.Duration) {
	if dur <= 0 {
		dur = 2 * time.Second
	}
	h.Toast = msg
	h.ToastTill = time.Now().Add(dur)
}

func (h *HudState) CurrentBlockName() string {
	if h.Selected < 0 || h.Selected >= len(h.Hotbar) {
		return ""
	}
	id := h.Hotbar[h.Selected]
	if id >= 0 && id < len(h.Assets.BlockNames) {
		n := h.Assets.BlockNames[id]
		if zh := h.Assets.BlockZh[n]; zh != "" {
			return zh
		}
		return n
	}
	return ""
}

// ---------- 像素合成工具 ----------

func overPixel(dst []byte, w, x, y int, r, g, b, a uint8) {
	if x < 0 || y < 0 || x >= w || y >= len(dst)/(w*4) || a == 0 {
		return
	}
	i := (y*w + x) * 4
	sa := float64(a) / 255.0
	da := float64(dst[i+3]) / 255.0
	oa := sa + da*(1-sa)
	if oa <= 0 {
		return
	}
	dst[i+0] = uint8(math.Round((float64(r)*sa + float64(dst[i+0])*da*(1-sa)) / oa))
	dst[i+1] = uint8(math.Round((float64(g)*sa + float64(dst[i+1])*da*(1-sa)) / oa))
	dst[i+2] = uint8(math.Round((float64(b)*sa + float64(dst[i+2])*da*(1-sa)) / oa))
	dst[i+3] = uint8(math.Round(oa * 255))
}

func fillRect(buf []byte, W, H, x, y, w, h int, c [4]uint8) {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > W {
		w = W - x
	}
	if y+h > H {
		h = H - y
	}
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			overPixel(buf, W, xx, yy, c[0], c[1], c[2], c[3])
		}
	}
}

func strokeRect(buf []byte, W, H, x, y, w, h, t int, c [4]uint8) {
	fillRect(buf, W, H, x, y, w, t, c)
	fillRect(buf, W, H, x, y+h-t, w, t, c)
	fillRect(buf, W, H, x, y, t, h, c)
	fillRect(buf, W, H, x+w-t, y, t, h, c)
}

func hudTextWidth(text string, scale int) int {
	initHudFont()
	w := 0
	for _, r := range text {
		if g, ok := hudGlyphs[r]; ok {
			w += g.adv * scale
		} else {
			w += 9 * scale
		}
	}
	return w
}

// drawHudText 在 buf 上写一行字。shadow 为真时先在右下 1 像素画黑色阴影。
func drawHudText(buf []byte, W, H, x, y int, text string, scale int, col [4]uint8, shadow bool) int {
	initHudFont()
	if scale < 1 {
		scale = 1
	}
	drawOne := func(ox, oy int, c [4]uint8, rr rune, g *hudGlyph) {
		for py := 0; py < hudCellH; py++ {
			for px := 0; px < hudCellW; px++ {
				a := g.pix[py*hudCellW+px]
				if a == 0 {
					continue
				}
				aa := uint8(int(a) * int(c[3]) / 255)
				for sy := 0; sy < scale; sy++ {
					for sx := 0; sx < scale; sx++ {
						overPixel(buf, W, ox+px*scale+sx, oy+py*scale+sy, c[0], c[1], c[2], aa)
					}
				}
			}
		}
	}
	if shadow {
		cx := x
		step := scale
		if step < 1 {
			step = 1
		}
		for _, r := range text {
			g, ok := hudGlyphs[r]
			if !ok {
				cx += 9 * scale
				continue
			}
			drawOne(cx+step, y+step, [4]uint8{0, 0, 0, 190}, r, g)
			cx += g.adv * scale
		}
	}
	cx := x
	for _, r := range text {
		g, ok := hudGlyphs[r]
		if !ok {
			cx += 9 * scale
			continue
		}
		drawOne(cx, y, col, r, g)
		cx += g.adv * scale
	}
	return cx - x
}

func drawHudTextCentered(buf []byte, W, H, centerX, y int, text string, scale int, col [4]uint8, shadow bool) {
	w := hudTextWidth(text, scale)
	drawHudText(buf, W, H, centerX-w/2, y, text, scale, col, shadow)
}

// ---------- 官方贴图图标 ----------

// iconFor 从官方 16×16 贴图数组里按模型第一组大面的 UV 裁出 32×32 图标（RGBA，非预乘）。
func (h *HudState) iconFor(id int) []byte {
	if b, ok := h.icons[id]; ok {
		return b
	}
	out := make([]byte, 32*32*4)
	fill := func(r, g, b, a uint8) {
		for i := 0; i < 32*32; i++ {
			out[i*4+0] = r
			out[i*4+1] = g
			out[i*4+2] = b
			out[i*4+3] = a
		}
	}
	if id < 0 || id >= len(h.Assets.BlockNames) {
		fill(80, 80, 80, 255)
		h.icons[id] = out
		return out
	}
	name := h.Assets.BlockNames[id]
	bm := h.Assets.BakeState(&BlockState{Name: name, Key: "|hud图标"})
	if bm == nil || len(bm.Quads) == 0 || h.Assets.LayerData == nil {
		fill(110, 110, 110, 255)
		h.icons[id] = out
		return out
	}
	// 选面积最大的一面
	best := -1
	bestArea := -1.0
	for i, q := range bm.Quads {
		ax := float64(q.V1[0]-q.V0[0]) + float64(q.V2[0]-q.V1[0])
		// 用两组边向量叉积估算 3D 面积
		ux, uy, uz := float64(q.V1[0]-q.V0[0]), float64(q.V1[1]-q.V0[1]), float64(q.V1[2]-q.V0[2])
		vx, vy, vz := float64(q.V3[0]-q.V0[0]), float64(q.V3[1]-q.V0[1]), float64(q.V3[2]-q.V0[2])
		cx, cy, cz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		area := cx*cx + cy*cy + cz*cz
		if area > bestArea || (area == bestArea && best >= 0 && q.Dir == 1 && bm.Quads[best].Dir != 1) {
			_ = ax
			bestArea = area
			best = i
		}
	}
	if best < 0 {
		fill(110, 110, 110, 255)
		h.icons[id] = out
		return out
	}
	q := bm.Quads[best]
	// 草方块/树叶/水等优先用朝上的面，草方块顶面才带绿色
	for _, qq := range bm.Quads {
		if qq.Dir == 1 && qq.Layer >= 0 {
			q = qq
			break
		}
	}
	minU, maxU := float32(1), float32(0)
	minV, maxV := float32(1), float32(0)
	for _, uv := range [][2]float32{q.UV0, q.UV1, q.UV2, q.UV3} {
		if uv[0] < minU {
			minU = uv[0]
		}
		if uv[0] > maxU {
			maxU = uv[0]
		}
		if uv[1] < minV {
			minV = uv[1]
		}
		if uv[1] > maxV {
			maxV = uv[1]
		}
	}
	layer := q.Layer
	nLayers := len(h.Assets.LayerData) / (h.Assets.LayerW * h.Assets.LayerH * 4)
	if layer < 0 || layer >= nLayers {
		fill(110, 110, 110, 255)
		h.icons[id] = out
		return out
	}
	tint := tintColor(q.Tint, name)
	base := layer * h.Assets.LayerW * h.Assets.LayerH * 4
	for y := 0; y < 32; y++ {
		fy := minV + (maxV-minV)*(float32(y)+0.5)/32.0
		if fy < 0 {
			fy = 0
		}
		if fy > 0.9999 {
			fy = 0.9999
		}
		sy := int(fy * float32(h.Assets.LayerH))
		for x := 0; x < 32; x++ {
			fx := minU + (maxU-minU)*(float32(x)+0.5)/32.0
			if fx < 0 {
				fx = 0
			}
			if fx > 0.9999 {
				fx = 0.9999
			}
			sx := int(fx * float32(h.Assets.LayerW))
			si := base + (sy*h.Assets.LayerW+sx)*4
			di := (y*32 + x) * 4
			out[di+0] = uint8(clamp01(float32(h.Assets.LayerData[si+0]) * tint[0]))
			out[di+1] = uint8(clamp01(float32(h.Assets.LayerData[si+1]) * tint[1]))
			out[di+2] = uint8(clamp01(float32(h.Assets.LayerData[si+2]) * tint[2]))
			out[di+3] = h.Assets.LayerData[si+3]
		}
	}
	h.icons[id] = out
	return out
}

func clamp01(f float32) float32 {
	if f < 0 {
		return 0
	}
	if f > 255 {
		return 255
	}
	return f
}

func drawHudIcon(buf []byte, W, H, dx, dy, size int, icon []byte) {
	if len(icon) < 32*32*4 || size < 1 {
		return
	}
	for y := 0; y < size; y++ {
		sy := y * 32 / size
		for x := 0; x < size; x++ {
			sx := x * 32 / size
			si := (sy*32 + sx) * 4
			a := icon[si+3]
			if a == 0 {
				continue
			}
			overPixel(buf, W, dx+x, dy+y, icon[si], icon[si+1], icon[si+2], a)
		}
	}
}

// ---------- HUD 整体排版 ----------

func (h *HudState) stateKey(sc *Scene) string {
	toast := ""
	if h.Toast != "" && time.Now().Before(h.ToastTill) {
		toast = h.Toast
	}
	ids := ""
	for _, id := range h.Hotbar {
		ids += fmt.Sprintf("%d,", id)
	}
	base := ""
	if h.InfoSet {
		base = fmt.Sprintf("%v|%d|%s|%s|%d,%d,%d|%d|%s|%d|%s", h.Show, h.Selected, ids, h.Hint,
			int(math.Floor(h.InfoX)), int(math.Floor(h.InfoY)), int(math.Floor(h.InfoZ)), int(math.Round(h.FPS)), toast, 0, "")
	} else {
		base = fmt.Sprintf("%v|%d|%s|%s|无|%d|%s", h.Show, h.Selected, ids, h.Hint, int(math.Round(h.FPS)), toast)
	}
	// 联机时：玩家列表/聊天/实体变化或镜头移动都会改变名字标签位置，需要重建 HUD。
	if sc != nil && sc.Net != nil {
		ns := sc.Net
		base += fmt.Sprintf("|净%d|镜%.2f,%.2f,%.2f,%.1f,%.1f|聊%d|人%d|远%d", ns.NetVer,
			sc.CamX, sc.CamY, sc.CamZ, sc.Yaw, sc.Pitch, len(ns.Chat), len(ns.Players), len(ns.ByEntity))
	}
	return base
}

func (h *HudState) build(sc *Scene) []byte {
	W, H := sc.W, sc.H
	buf := make([]byte, W*H*4)
	ui := H / 720
	if ui < 1 {
		ui = 1
	}
	white := [4]uint8{255, 255, 255, 255}
	soft := [4]uint8{235, 240, 248, 255}
	yellow := [4]uint8{255, 232, 130, 255}

	// 左上角信息板
	title := "六书 2.0 · 我的世界 26.1.2"
	infoScale := ui * 1
	if infoScale < 1 {
		infoScale = 1
	}
	// 720p 下标题用 2 倍字（32px 高），1080p 用 2 倍，1440p 用 4 倍
	titleScale := ui * 2
	info2 := ""
	if h.InfoSet {
		info2 = fmt.Sprintf("坐标 (%d, %d, %d) · 帧率 %d 帧/秒", int(math.Floor(h.InfoX)), int(math.Floor(h.InfoY)), int(math.Floor(h.InfoZ)), int(math.Round(h.FPS)))
		if sc.Net != nil {
			info2 += fmt.Sprintf(" · 在线 %d 人", len(sc.Net.ByEntity)+1)
		}
	}
	hint := h.Hint
	pad := 12 * ui
	panelW := hudTextWidth(title, titleScale)
	if w2 := hudTextWidth(info2, titleScale); w2 > panelW {
		panelW = w2
	}
	if ww := hudTextWidth(hint, infoScale); ww > panelW {
		panelW = ww
	}
	lineH := hudCellH*titleScale + 4*ui
	panelH := pad + lineH
	if info2 != "" {
		panelH += lineH
	}
	if hint != "" {
		panelH += hudCellH*infoScale + 6*ui
	}
	panelH += pad - 4*ui
	fillRect(buf, W, H, pad, pad, panelW+2*pad, panelH, [4]uint8{8, 12, 18, 128})
	cy := pad + 8*ui
	if w := drawHudText(buf, W, H, pad*2, cy, title, titleScale, white, true); w == 0 {
		_ = w
	}
	cy += lineH
	if info2 != "" {
		drawHudText(buf, W, H, pad*2, cy, info2, titleScale, soft, true)
		cy += lineH
	}
	if hint != "" {
		drawHudText(buf, W, H, pad*2, cy, hint, infoScale, [4]uint8{210, 220, 232, 255}, true)
	}

	// 右上角小标：显示模式
	mode := "实机原型"
	if !sc.Windowed {
		mode = "离屏出图"
	}
	mw := hudTextWidth(mode, infoScale)
	fillRect(buf, W, H, W-pad-mw-2*pad, pad, mw+2*pad, hudCellH*infoScale+16*ui, [4]uint8{8, 12, 18, 128})
	drawHudText(buf, W, H, W-pad-mw-pad, pad+8*ui, mode, infoScale, yellow, true)

	// 中央准星：先黑描边，再白芯
	cx, cyMid := W/2, H/2
	arm := 10 * ui
	th := 2 * ui
	fillRect(buf, W, H, cx-arm-th, cyMid-th, (arm+th)*2, th*2, [4]uint8{0, 0, 0, 160})
	fillRect(buf, W, H, cx-th, cyMid-arm-th, th*2, (arm+th)*2, [4]uint8{0, 0, 0, 160})
	fillRect(buf, W, H, cx-arm, cyMid-th/2, arm*2, th, [4]uint8{255, 255, 255, 235})
	fillRect(buf, W, H, cx-th/2, cyMid-arm, th, arm*2, [4]uint8{255, 255, 255, 235})

	// 底部九格物品栏
	if len(h.Hotbar) > 0 {
		slot := 46 * ui
		gap := 4 * ui
		selPad := 4 * ui
		n := len(h.Hotbar)
		total := n*slot + (n-1)*gap
		x0 := (W - total) / 2
		y0 := H - slot - 18*ui
		fillRect(buf, W, H, x0-8*ui, y0-8*ui, total+16*ui, slot+16*ui, [4]uint8{8, 12, 18, 120})
		for i, id := range h.Hotbar {
			x := x0 + i*(slot+gap)
			fillRect(buf, W, H, x, y0, slot, slot, [4]uint8{32, 36, 44, 175})
			strokeRect(buf, W, H, x, y0, slot, slot, ui, [4]uint8{105, 112, 125, 220})
			iconSize := slot - 12*ui
			icon := h.iconFor(id)
			// 槽底先垫一层深色方块底，避免透明图标看不清
			fillRect(buf, W, H, x+5*ui, y0+5*ui, iconSize+2*ui, iconSize+2*ui, [4]uint8{12, 14, 18, 160})
			drawHudIcon(buf, W, H, x+6*ui, y0+6*ui, iconSize, icon)
			num := fmt.Sprintf("%d", i+1)
			drawHudText(buf, W, H, x+4*ui, y0+2*ui, num, infoScale, [4]uint8{230, 230, 230, 220}, true)
			if i == h.Selected {
				strokeRect(buf, W, H, x-selPad/2, y0-selPad/2, slot+selPad, slot+selPad, 2*ui, [4]uint8{255, 255, 255, 255})
			}
		}
		// 选中方块名（物品栏正上方居中）
		name := h.CurrentBlockName()
		if name != "" {
			nameScale := ui * 2
			nw := hudTextWidth(name, nameScale)
			ny := y0 - hudCellH*nameScale - 14*ui
			fillRect(buf, W, H, W/2-nw/2-10*ui, ny-2*ui, nw+20*ui, hudCellH*nameScale+6*ui, [4]uint8{8, 12, 18, 150})
			drawHudTextCentered(buf, W, H, W/2, ny, name, nameScale, white, true)
		}
	}
	// 消息条（截图成功、挖放提示等）
	if h.Toast != "" && time.Now().Before(h.ToastTill) {
		ts := ui * 2
		tw := hudTextWidth(h.Toast, ts)
		ty := H/2 - 80*ui
		fillRect(buf, W, H, W/2-tw/2-12*ui, ty-4*ui, tw+24*ui, hudCellH*ts+8*ui, [4]uint8{8, 12, 18, 160})
		drawHudTextCentered(buf, W, H, W/2, ty, h.Toast, ts, yellow, true)
	}
	// 联机叠加层：玩家列表、聊天记录、远端玩家名字标签
	drawNetOverlay(buf, W, H, ui, sc)
	return buf
}

func (sc *Scene) drawHUD() {
	h := sc.Hud
	if h == nil || !h.Show {
		glHudClear()
		return
	}
	key := h.stateKey(sc)
	if !h.uploaded || key != h.lastKey {
		buf := h.build(sc)
		if err := glHudUpload(sc.W, sc.H, buf); err == nil {
			h.uploaded = true
			h.lastKey = key
			h.Updates++
		}
	}
	glDrawHud()
}
