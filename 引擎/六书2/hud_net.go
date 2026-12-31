package main

// 六书 2.0：M2.2 多人联机 HUD 叠加层。
// 右上角玩家列表（名字、延迟、游戏模式，标出“你”）、左下角聊天记录、远端玩家头顶名字标签。

import (
	"fmt"
	"math"
	"sort"
)

func gameModeName(g int) string {
	switch g {
	case 0:
		return "生存"
	case 1:
		return "创造"
	case 2:
		return "冒险"
	case 3:
		return "旁观"
	}
	return fmt.Sprintf("模式%d", g)
}

func trimRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

// lineOfSight 从镜头到目标头部做一次简易体素遮挡检测，避免隔墙显示名字标签。
func (sc *Scene) lineOfSight(tx, ty, tz float64) bool {
	if sc.World == nil {
		return true
	}
	ex, ey, ez := sc.CamX, sc.CamY, sc.CamZ
	dx, dy, dz := tx-ex, ty-ey, tz-ez
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if dist < 0.5 {
		return true
	}
	if dist > 72 {
		return false
	}
	steps := int(dist / 0.45)
	for i := 1; i < steps-1; i++ {
		t := float64(i) / float64(steps)
		x := int(math.Floor(ex + dx*t))
		y := int(math.Floor(ey + dy*t))
		z := int(math.Floor(ez + dz*t))
		if y < sc.World.MinSecY*16 || y > (sc.World.MaxSecY+1)*16 {
			continue
		}
		if sc.World.IsSolid(x, y, z) {
			return false
		}
	}
	return true
}

func drawNetOverlay(buf []byte, W, H, ui int, sc *Scene) {
	ns := sc.Net
	if ns == nil {
		return
	}
	pad := 12 * ui
	infoScale := ui
	if infoScale < 1 {
		infoScale = 1
	}
	white := [4]uint8{255, 255, 255, 255}
	soft := [4]uint8{232, 240, 250, 255}
	dim := [4]uint8{170, 186, 208, 255}
	green := [4]uint8{140, 236, 160, 255}
	yellow := [4]uint8{255, 232, 130, 255}

	// ---------- 右上角玩家列表 ----------
	listed := make([]*RemotePlayer, 0, len(ns.Players))
	for _, p := range ns.Players {
		if p.Listed {
			listed = append(listed, p)
		}
	}
	sort.Slice(listed, func(i, j int) bool {
		si := listed[i].UUID == ns.SelfUUID
		sj := listed[j].UUID == ns.SelfUUID
		if si != sj {
			return si
		}
		return listed[i].Name < listed[j].Name
	})
	lineH := hudCellH*infoScale + 5*ui
	yTop := pad + hudCellH*infoScale + 16*ui + 8*ui
	if len(listed) > 0 {
		rows := listed
		if len(rows) > 12 {
			rows = rows[:12]
		}
		title := fmt.Sprintf("玩家列表（%d 人）", len(listed))
		panelW := hudTextWidth(title, infoScale)
		lines := make([]string, 0, len(rows))
		for _, p := range rows {
			mode := gameModeName(p.GameMode)
			ln := fmt.Sprintf("· %s  %s  %d毫秒", p.Name, mode, p.Latency)
			if p.UUID == ns.SelfUUID {
				ln = fmt.Sprintf("· %s（你）  %s  %d毫秒", p.Name, mode, p.Latency)
			}
			if w := hudTextWidth(ln, infoScale); w > panelW {
				panelW = w
			}
			lines = append(lines, ln)
		}
		extra := []string{}
		if ns.TabHeader != "" {
			extra = append(extra, trimRunes(ns.TabHeader, 24))
			if w := hudTextWidth(extra[0], infoScale); w > panelW {
				panelW = w
			}
		}
		if ns.TabFooter != "" {
			extra = append(extra, trimRunes(ns.TabFooter, 24))
			if w := hudTextWidth(extra[0], infoScale); w > panelW {
				panelW = w
			}
		}
		panelH := pad + lineH + len(lines)*lineH + len(extra)*lineH + pad - 4*ui
		px := W - pad - panelW - 2*pad
		fillRect(buf, W, H, px, yTop, panelW+2*pad, panelH, [4]uint8{8, 12, 18, 140})
		cy := yTop + 8*ui
		drawHudText(buf, W, H, px+pad, cy, title, infoScale, yellow, true)
		cy += lineH
		for i, ln := range lines {
			col := soft
			if listed[i].UUID == ns.SelfUUID {
				col = green
			}
			drawHudText(buf, W, H, px+pad, cy, ln, infoScale, col, true)
			cy += lineH
		}
		for _, ln := range extra {
			drawHudText(buf, W, H, px+pad, cy, ln, infoScale, dim, true)
			cy += lineH
		}
	}

	// ---------- 左下角聊天记录（最近 6 条，自动截断） ----------
	if len(ns.Chat) > 0 {
		lines := ns.Chat
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		scaled := make([]string, len(lines))
		maxW := 0
		for i, ln := range lines {
			s := trimRunes(ln, 44)
			scaled[i] = s
			if w := hudTextWidth(s, infoScale); w > maxW {
				maxW = w
			}
		}
		chatLineH := hudCellH*infoScale + 4*ui
		chatBottom := H - 104*ui
		cy := chatBottom - len(scaled)*chatLineH
		fillRect(buf, W, H, pad*2-6*ui, cy-4*ui, maxW+12*ui, len(scaled)*chatLineH+8*ui, [4]uint8{8, 12, 18, 128})
		for _, s := range scaled {
			drawHudText(buf, W, H, pad*2, cy, s, infoScale, white, true)
			cy += chatLineH
		}
	}

	// ---------- 远端玩家头顶名字标签 ----------
	if len(ns.ByEntity) == 0 {
		return
	}
	vp, fwd, _, _ := sc.viewProj()
	_ = fwd
	for _, p := range ns.ByEntity {
		if !p.HasEntity {
			continue
		}
		tx, ty, tz := p.X, p.Y+2.08, p.Z
		if !sc.lineOfSight(tx, ty, tz) {
			continue
		}
		x, y, z := float32(tx), float32(ty), float32(tz)
		cx := vp[0]*x + vp[4]*y + vp[8]*z + vp[12]
		cyy := vp[1]*x + vp[5]*y + vp[9]*z + vp[13]
		cw := vp[3]*x + vp[7]*y + vp[11]*z + vp[15]
		if cw <= 0.05 {
			continue
		}
		nx := cx / cw
		ny := cyy / cw
		if nx < -1.15 || nx > 1.15 || ny < -1.15 || ny > 1.15 {
			continue
		}
		sx := int((float64(nx)*0.5 + 0.5) * float64(W))
		sy := int((1.0 - (float64(ny)*0.5 + 0.5)) * float64(H))
		label := p.Name
		w := hudTextWidth(label, infoScale)
		fillRect(buf, W, H, sx-w/2-6*ui, sy-hudCellH*infoScale-2*ui, w+12*ui, hudCellH*infoScale+6*ui, [4]uint8{8, 12, 18, 150})
		drawHudTextCentered(buf, W, H, sx, sy-hudCellH*infoScale, label, infoScale, yellow, true)
	}
}
