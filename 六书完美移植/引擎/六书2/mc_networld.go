package main

// 六书 2.0：把原版 26.1.2 服务端下发的区块数据包解码为六书世界模型（M2.0b）。
// 支持：客户端登录包、带光照的区块包、玩家位置包、区块缓存中心/视距包、区块批量完成包。

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ---------- 方块状态注册表（全局编号 → 方块名 + 属性） ----------

type stateRegistry struct {
	Names []string
	Props []map[string]string
}

var stateRegCache = map[string]*stateRegistry{}
var stateRegMu sync.Mutex

func loadStateRegistry(path string) (*stateRegistry, error) {
	stateRegMu.Lock()
	if r := stateRegCache[path]; r != nil {
		stateRegMu.Unlock()
		return r, nil
	}
	stateRegMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取方块状态注册表失败：%v", err)
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("方块状态注册表格式错误：%v", err)
	}
	reg := &stateRegistry{Names: make([]string, len(rows)), Props: make([]map[string]string, len(rows))}
	for i, row := range rows {
		if len(row) < 1 {
			continue
		}
		_ = json.Unmarshal(row[0], &reg.Names[i])
		if len(row) > 1 && len(row[1]) > 0 && string(row[1]) != "null" {
			m := map[string]string{}
			if err := json.Unmarshal(row[1], &m); err == nil {
				reg.Props[i] = m
			}
		}
	}
	stateRegMu.Lock()
	stateRegCache[path] = reg
	stateRegMu.Unlock()
	return reg, nil
}

// ---------- 字节游标 ----------

type byteCursor struct {
	d []byte
	i int
}

func (c *byteCursor) left() int { return len(c.d) - c.i }

func (c *byteCursor) u8() (uint8, error) {
	if c.i+1 > len(c.d) {
		return 0, fmt.Errorf("字节不足（需要 1，剩余 %d）", c.left())
	}
	v := c.d[c.i]
	c.i++
	return v, nil
}

func (c *byteCursor) i16() (int16, error) {
	if c.i+2 > len(c.d) {
		return 0, fmt.Errorf("字节不足（需要 2，剩余 %d）", c.left())
	}
	v := int16(binary.BigEndian.Uint16(c.d[c.i:]))
	c.i += 2
	return v, nil
}

func (c *byteCursor) i32() (int32, error) {
	if c.i+4 > len(c.d) {
		return 0, fmt.Errorf("字节不足（需要 4，剩余 %d）", c.left())
	}
	v := int32(binary.BigEndian.Uint32(c.d[c.i:]))
	c.i += 4
	return v, nil
}

func (c *byteCursor) i64() (int64, error) {
	if c.i+8 > len(c.d) {
		return 0, fmt.Errorf("字节不足（需要 8，剩余 %d）", c.left())
	}
	v := int64(binary.BigEndian.Uint64(c.d[c.i:]))
	c.i += 8
	return v, nil
}

func (c *byteCursor) f32() (float32, error) {
	v, err := c.i32()
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(uint32(v)), nil
}

func (c *byteCursor) f64() (float64, error) {
	v, err := c.i64()
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(uint64(v)), nil
}

func (c *byteCursor) varint() (int, error) {
	var res uint32
	var shift uint
	for n := 0; n < 5; n++ {
		b, err := c.u8()
		if err != nil {
			return 0, err
		}
		res |= uint32(b&0x7F) << shift
		if b&0x80 == 0 {
			return int(int32(res)), nil
		}
		shift += 7
	}
	return 0, fmt.Errorf("VarInt 超过 5 字节")
}

func (c *byteCursor) str() (string, error) {
	n, err := c.varint()
	if err != nil {
		return "", err
	}
	if n < 0 || c.i+n > len(c.d) {
		return "", fmt.Errorf("字符串越界：长度 %d，剩余 %d", n, c.left())
	}
	s := string(c.d[c.i : c.i+n])
	c.i += n
	return s, nil
}

func (c *byteCursor) boolean() (bool, error) {
	b, err := c.u8()
	return b != 0, err
}

func (c *byteCursor) skip(n int) error {
	if n < 0 || c.i+n > len(c.d) {
		return fmt.Errorf("跳过越界：%d，剩余 %d", n, c.left())
	}
	c.i += n
	return nil
}

func (c *byteCursor) u64array(count int) ([]uint64, error) {
	if count < 0 || c.i+count*8 > len(c.d) {
		return nil, fmt.Errorf("长整数组越界：%d 个，剩余 %d 字节", count, c.left())
	}
	out := make([]uint64, count)
	for k := 0; k < count; k++ {
		out[k] = binary.BigEndian.Uint64(c.d[c.i+k*8:])
	}
	c.i += count * 8
	return out, nil
}

// ---------- 客户端登录包（游戏阶段 0x31） ----------

type playLoginInfo struct {
	EntityID      int
	Hardcore      bool
	Levels        []string
	MaxPlayers    int
	ChunkRadius   int
	SimDistance   int
	DimensionType int
	Dimension     string
	Seed          int64
	Gamemode      int
	SeaLevel      int
	SecureChat    bool
}

func parsePlayLogin(payload []byte) (playLoginInfo, error) {
	var out playLoginInfo
	c := &byteCursor{d: payload}
	ent, err := c.i32()
	if err != nil {
		return out, err
	}
	out.EntityID = int(ent)
	out.Hardcore, _ = c.boolean()
	n, err := c.varint()
	if err != nil {
		return out, err
	}
	for k := 0; k < n; k++ {
		s, err := c.str()
		if err != nil {
			return out, err
		}
		out.Levels = append(out.Levels, s)
	}
	mp, _ := c.varint()
	out.MaxPlayers = mp
	cr, _ := c.varint()
	out.ChunkRadius = cr
	sd, _ := c.varint()
	out.SimDistance = sd
	_, _ = c.boolean() // 简化调试信息
	_, _ = c.boolean() // 显示死亡界面
	_, _ = c.boolean() // 限制合成
	dt, err := c.varint()
	if err != nil {
		return out, fmt.Errorf("登录包缺少维度类型：%v", err)
	}
	ew, err := c.str()
	if err != nil {
		return out, fmt.Errorf("登录包缺少维度名：%v", err)
	}
	out.DimensionType = dt
	out.Dimension = ew
	out.Seed, _ = c.i64()
	gm, _ := c.u8()
	out.Gamemode = int(gm)
	_, _ = c.u8() // 上一次游戏模式
	_, _ = c.boolean()
	_, _ = c.boolean()
	hasDeath, _ := c.boolean()
	if hasDeath {
		_, _ = c.str()
		_, _ = c.i64()
	}
	_, _ = c.varint() // 传送门冷却
	sl, _ := c.varint()
	out.SeaLevel = sl
	sc, _ := c.boolean()
	out.SecureChat = sc
	return out, nil
}

// ---------- 玩家位置包（0x48） ----------

type playerPosPacket struct {
	TeleportID int
	X, Y, Z    float64
	DX, DY, DZ float64
	Yaw, Pitch float64
	Flags      int32
}

func parsePlayerPosition(payload []byte) (playerPosPacket, error) {
	var out playerPosPacket
	c := &byteCursor{d: payload}
	tid, err := c.varint()
	if err != nil {
		return out, err
	}
	out.TeleportID = tid
	if out.X, err = c.f64(); err != nil {
		return out, err
	}
	if out.Y, err = c.f64(); err != nil {
		return out, err
	}
	if out.Z, err = c.f64(); err != nil {
		return out, err
	}
	if out.DX, err = c.f64(); err != nil {
		return out, err
	}
	if out.DY, err = c.f64(); err != nil {
		return out, err
	}
	if out.DZ, err = c.f64(); err != nil {
		return out, err
	}
	yaw, err := c.f32()
	if err != nil {
		return out, err
	}
	pitch, err := c.f32()
	if err != nil {
		return out, err
	}
	out.Yaw, out.Pitch = float64(yaw), float64(pitch)
	if c.left() >= 4 {
		out.Flags, _ = c.i32()
	}
	return out, nil
}

// ---------- 区块数据包（0x2D） ----------

// 26.1.2 区块段里的调色板容器：
//   - 方块状态：bits=0 单值；1..8 带显式调色板；>8 直接全局编号（不写调色板）
//   - 生物群系：bits=0 单值；1..3 带显式调色板；>=4 直接全局编号
//   - 位存储按 SimpleBitStorage 布局：每个 long 存 floor(64/bits) 个值，不跨 long
func palettedLongCount(entries, bits int) int {
	if bits <= 0 {
		return 0
	}
	perLong := 64 / bits
	if perLong < 1 {
		return entries
	}
	return (entries + perLong - 1) / perLong
}

func readNetPalettedStateSection(c *byteCursor, w *World, reg *stateRegistry, assets *AssetLib, ns *NetSession) (*Section, error) {
	bits := int(c.d[c.i])
	c.i++
	sec := &Section{Pal: []*BlockState{}, Data: make([]uint16, 4096)}
	var palIDs []int
	if bits == 0 {
		id, err := c.varint()
		if err != nil {
			return nil, err
		}
		st := ns.netState(w, reg, assets, id)
		sec.Pal = append(sec.Pal, st)
		return sec, nil
	}
	if bits <= 8 {
		n, err := c.varint()
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 65536 {
			return nil, fmt.Errorf("方块调色板长度异常：%d", n)
		}
		for k := 0; k < n; k++ {
			id, err := c.varint()
			if err != nil {
				return nil, err
			}
			palIDs = append(palIDs, id)
		}
	}
	raw, err := c.u64array(palettedLongCount(4096, bits))
	if err != nil {
		return nil, err
	}
	mask := uint64(1)<<uint(bits) - 1
	perLong := 64 / bits
	local := make([]uint16, 65536)
	for i := range local {
		local[i] = 0xFFFF
	}
	for idx := 0; idx < 4096; idx++ {
		v := (raw[idx/perLong] >> uint((idx%perLong)*bits)) & mask
		var gid int
		if bits <= 8 {
			if int(v) >= len(palIDs) {
				return nil, fmt.Errorf("调色板下标越界：%d（调色板 %d 项）", v, len(palIDs))
			}
			gid = palIDs[int(v)]
		} else {
			gid = int(v)
		}
		li := local[gid]
		if li == 0xFFFF {
			st := ns.netState(w, reg, assets, gid)
			li = uint16(len(sec.Pal))
			sec.Pal = append(sec.Pal, st)
			local[gid] = li
		}
		sec.Data[idx] = li
	}
	return sec, nil
}

func skipNetBiomeSection(c *byteCursor) error {
	if c.left() < 1 {
		return fmt.Errorf("生物群系容器缺失")
	}
	bits := int(c.d[c.i])
	c.i++
	if bits == 0 {
		_, err := c.varint()
		return err
	}
	if bits <= 3 {
		n, err := c.varint()
		if err != nil {
			return err
		}
		for k := 0; k < n; k++ {
			if _, err := c.varint(); err != nil {
				return err
			}
		}
	}
	ln := palettedLongCount(64, bits)
	return c.skip(ln * 8)
}

// ns.netState 把全局方块状态编号转为六书 BlockState，并绑定资源编号。
func (ns *NetSession) netState(w *World, reg *stateRegistry, assets *AssetLib, id int) *BlockState {
	name := "minecraft:air"
	var props map[string]string
	if reg != nil && id >= 0 && id < len(reg.Names) && reg.Names[id] != "" {
		name = reg.Names[id]
		props = reg.Props[id]
	}
	st := w.internState(name, props)
	if st.ID < 0 && assets != nil {
		if bid, ok := assets.BlockID[st.Name]; ok {
			st.ID = bid
			if !ns.bakeSeen[st.Key] {
				ns.bakeSeen[st.Key] = true
				if m := assets.BakeState(st); m != nil {
					st.Model = m
					st.IsFull = m.IsFullOpaque
				}
			}
		}
	}
	return st
}

// applyNetChunk 解码一个原版区块数据包并写入世界；返回区块坐标与区块段数量。
func applyNetChunk(ns *NetSession, w *World, reg *stateRegistry, assets *AssetLib, payload []byte) (int32, int32, int, error) {
	c := &byteCursor{d: payload}
	cx, err := c.i32()
	if err != nil {
		return 0, 0, 0, err
	}
	cz, err := c.i32()
	if err != nil {
		return 0, 0, 0, err
	}
	hn, err := c.varint()
	if err != nil {
		return 0, 0, 0, err
	}
	for k := 0; k < hn; k++ {
		if _, err := c.varint(); err != nil {
			return 0, 0, 0, err
		}
		ln, err := c.varint()
		if err != nil {
			return 0, 0, 0, err
		}
		if err := c.skip(ln * 8); err != nil {
			return 0, 0, 0, err
		}
	}
	dataSize, err := c.varint()
	if err != nil {
		return 0, 0, 0, err
	}
	if dataSize < 0 || c.i+dataSize > len(c.d) {
		return 0, 0, 0, fmt.Errorf("区块数据段越界：声明 %d，剩余 %d", dataSize, c.left())
	}
	sc := &byteCursor{d: c.d[c.i : c.i+dataSize]}
	c.i += dataSize

	ch := &Chunk{CX: cx, CZ: cz, Status: "net", Secs: map[int]*Section{}}
	const minSecY = -4
	secCount := 24
	parsed := 0
	for si := 0; si < secCount; si++ {
		if sc.left() == 0 {
			break
		}
		if _, err := sc.i16(); err != nil { // nonEmptyBlockCount
			return cx, cz, 0, fmt.Errorf("第 %d 段方块计数：%v", si, err)
		}
		if _, err := sc.i16(); err != nil { // fluidCount
			return cx, cz, 0, fmt.Errorf("第 %d 段流体计数：%v", si, err)
		}
		if sc.left() < 1 {
			return cx, cz, 0, fmt.Errorf("第 %d 段缺少方块状态容器", si)
		}
		sec, err := readNetPalettedStateSection(sc, w, reg, assets, ns)
		if err != nil {
			return cx, cz, 0, fmt.Errorf("第 %d 段方块状态：%v", si, err)
		}
		if err := skipNetBiomeSection(sc); err != nil {
			return cx, cz, 0, fmt.Errorf("第 %d 段生物群系：%v", si, err)
		}
		sec.Y = minSecY + si
		ch.Secs[sec.Y] = sec
		parsed++
	}
	w.Chunks[[2]int32{cx, cz}] = ch
	// 重新统计（数据量小，几十万格很快；便于造物_统计和 HUD 准确）
	if w.MinSecY != minSecY || w.MaxSecY != minSecY+secCount-1 {
		w.MinSecY, w.MaxSecY = minSecY, minSecY+secCount-1
	}
	return cx, cz, parsed, nil
}

// ---------- 联机世界与场景 ----------

func newNetWorld(assets *AssetLib) *World {
	w := &World{Root: "原版服务端", Chunks: map[[2]int32]*Chunk{}, States: map[string]*BlockState{}, Statuses: map[string]int{}, MinSecY: -4, MaxSecY: 19}
	w.AirState = w.internState("minecraft:air", nil)
	if assets != nil {
		if id, ok := assets.BlockID["air"]; ok {
			w.AirState.ID = id
		}
	}
	return w
}

// newOnlineScene 创建空世界窗口场景并直接连入原版 26.1.2 服务端。
func newOnlineScene(w, h int, title, jarPath, host string, port int, name string) (*Scene, error) {
	if w < 64 || h < 64 || w > 4096 || h > 4096 {
		return nil, fmt.Errorf("画面尺寸要在 64~4096 之间（现在 %d × %d）", w, h)
	}
	closeAllScenes()
	if glInited && (currentGLSize != [2]int{w, h} || !currentWindowed) {
		glShutdown()
		glInited = false
	}
	if !glInited {
		if err := glInitWindow(w, h, title); err != nil {
			return nil, err
		}
		glInited = true
		currentGLSize = [2]int{w, h}
		currentWindowed = true
	}
	a, err := loadAssets(jarPath)
	if err != nil {
		return nil, err
	}
	if err := glUploadAtlas(a.LayerData, a.LayerW, a.LayerH, a.LayerCount); err != nil {
		return nil, err
	}
	regPath := filepath.Join(filepath.Dir(jarPath), "方块状态注册表.json")
	reg, err := loadStateRegistry(regPath)
	if err != nil {
		return nil, err
	}
	wld := newNetWorld(a)
	sc := &Scene{
		W: w, H: h, Assets: a, World: wld,
		FOV: 70, Radius: 6,
		TopColor:     [3]float32{0.34, 0.52, 0.94},
		Horizon:      [3]float32{0.72, 0.84, 1.0},
		SunDir:       normalize3([3]float32{0.38, 0.72, 0.28}),
		SunColor:     [3]float32{1.0, 0.95, 0.78},
		FogColor:     [3]float32{0.72, 0.84, 1.0},
		Chunks:       map[[2]int32]*SceneChunk{},
		Dirty:        map[[2]int32]bool{},
		Windowed:     true,
		Hud:          newHudState(a),
		NetAddr:      fmt.Sprintf("%s:%d", host, port),
		Skins:        newSkinLibrary(jarPath),
		SkinChoice:   map[[16]byte]int{},
		PlayerMeshes: map[int]int{},
		FogNear:      72,
		FogFar:       108,
	}
	ns, err := netDialOfficial(host, port, name)
	if err != nil {
		return nil, err
	}
	ns.World = wld
	ns.Scene = sc
	ns.StateReg = reg
	ns.bakeSeen = map[string]bool{}
	attachItemRegistry(ns, regPath)
	sc.Net = ns
	ns.netStartReader()
	return sc, nil
}

type netPumpStats struct {
	Got          int
	ChunksNew    int
	ChunksAll    int
	Packets      int
	X, Y, Z      float64
	Yaw, Pitch   float64
	EntityID     int
	ViewDist     int
	Dim          string
	Gamemode     int
	Finished     bool
	StateUpdates int
	Players      int
	Remotes      int
}

func pumpNetScene(sc *Scene, maxPackets int, waitMS int) netPumpStats {
	var st netPumpStats
	ns := sc.Net
	if ns == nil {
		st.Finished = true
		return st
	}
	if maxPackets <= 0 {
		maxPackets = 200
	}
	deadline := waitMS
	for got := 0; got < maxPackets; got++ {
		wait := 0
		if got == 0 {
			wait = deadline
		}
		p := ns.netNextPacket(time.Duration(wait) * time.Millisecond)
		if p == nil {
			break
		}
		st.Got++
		ns.mu.Lock()
		ns.PlayPkts++
		ns.mu.Unlock()
		switch p.ID {
		case 4: // block_changed_ack：服务端确认我方方块操作序号
			cc := &byteCursor{d: p.Payload}
			if seq, err := cc.varint(); err == nil {
				ns.LastSeqAck = seq
			}
		case 8: // block_update：单个方块变化
			ok, bx, by, bz, sid, err := applyBlockUpdatePacket(sc, p.Payload)
			if err != nil {
				ns.logf("解析方块更新失败：%v", err)
			} else {
				ns.BlockUpdates++
				st.StateUpdates++
				if ok {
					ns.logf("服务端方块更新：(%d,%d,%d) → 状态 %d", bx, by, bz, sid)
				}
			}
		case 84: // section_blocks_update：区段批量方块变化
			n, err := applySectionBlocksUpdatePacket(sc, p.Payload)
			if err != nil {
				ns.logf("解析区段方块更新失败：%v", err)
			} else {
				ns.BlockUpdates++
				st.StateUpdates++
				ns.logf("服务端区段方块更新：应用 %d 块", n)
			}
		case 70: // player_info_update：玩家列表（新增/更新）
			if _, err := applyPlayerInfoUpdate(ns, p.Payload); err != nil {
				ns.logf("解析玩家列表更新失败：%v", err)
			}
		case 69: // player_info_remove：玩家列表移除
			if err := applyPlayerInfoRemove(ns, p.Payload); err != nil {
				ns.logf("解析玩家列表移除失败：%v", err)
			}
		case 1: // add_entity：生成远端实体（含其他玩家）
			if err := applyAddEntity(ns, p.Payload); err != nil {
				ns.logf("解析实体生成失败：%v", err)
			}
		case 77: // remove_entities：移除远端实体
			if err := applyRemoveEntities(ns, p.Payload); err != nil {
				ns.logf("解析实体移除失败：%v", err)
			}
		case 53, 54, 56: // move_entity_pos / pos_rot / rot
			if err := applyMoveEntity(ns, p.ID, p.Payload); err != nil {
				ns.logf("解析实体移动失败：%v", err)
			}
		case 35: // entity_position_sync
			if err := applyEntityPositionSync(ns, p.Payload); err != nil {
				ns.logf("解析实体位置同步失败：%v", err)
			}
		case 125: // teleport_entity
			if err := applyTeleportEntity(ns, p.Payload); err != nil {
				ns.logf("解析实体传送失败：%v", err)
			}
		case 83: // rotate_head
			if err := applyRotateHead(ns, p.Payload); err != nil {
				ns.logf("解析头部旋转失败：%v", err)
			}
		case 2: // animate：挥手等动作
			if err := applyAnimate(ns, p.Payload); err != nil {
				ns.logf("解析实体动画失败：%v", err)
			}
		case 121: // system_chat
			if err := applySystemChat(ns, p.Payload); err != nil {
				ns.logf("解析系统聊天失败：%v", err)
			}
		case 33: // disguised_chat
			if err := applyDisguisedChat(ns, p.Payload); err != nil {
				ns.logf("解析伪装聊天失败：%v", err)
			}
		case 65: // player_chat：其他玩家的聊天广播
			if err := applyPlayerChat(ns, p.Payload); err != nil {
				ns.logf("解析玩家聊天失败：%v", err)
			}
		case 122: // tab_list：页眉页脚
			if err := applyTabList(ns, p.Payload); err != nil {
				ns.logf("解析 Tab 列表失败：%v", err)
			}
		case 49: // login
			info, err := parsePlayLogin(p.Payload)
			if err != nil {
				ns.logf("解析登录包失败：%v", err)
				break
			}
			ns.PlayEntityID = info.EntityID
			ns.ChunkRadius = info.ChunkRadius
			ns.DimName = info.Dimension
			ns.Gamemode = info.Gamemode
			ns.Seed = info.Seed
			ns.SeaLevel = info.SeaLevel
			ns.logf("收到游戏登录包：实体编号=%d 维度=%s 种子=%d 模式=%d 视距=%d 海平面=%d", info.EntityID, info.Dimension, info.Seed, info.Gamemode, info.ChunkRadius, info.SeaLevel)
		case 45: // level chunk with light
			if ns.World != nil {
				cx, cz, nsec, err := applyNetChunk(ns, ns.World, ns.StateReg, sc.Assets, p.Payload)
				if err != nil {
					ns.logf("解码区块失败：%v", err)
				} else {
					ns.ChunksRecv++
					st.ChunksNew++
					sc.Dirty[[2]int32{cx, cz}] = true
					if nsec < 24 {
						ns.logf("区块 (%d,%d) 只解析出 %d 段", cx, cz, nsec)
					}
				}
			}
		case 72: // player position
			pp, err := parsePlayerPosition(p.Payload)
			if err == nil {
				ns.PlayerX, ns.PlayerY, ns.PlayerZ = pp.X, pp.Y, pp.Z
				ns.Yaw, ns.Pitch = pp.Yaw, pp.Pitch
				ns.HasPos = true
				ns.LastTeleportID = pp.TeleportID
				sc.CamX, sc.CamY, sc.CamZ = pp.X, pp.Y, pp.Z
				sc.Yaw, sc.Pitch = pp.Yaw, pp.Pitch
				var resp []byte
				var b []byte
				// 回应接受传送（配置阶段 id 0 的 VarInt 传送号）
				b = appendVarInt(nil, pp.TeleportID)
				resp = b
				if err := ns.sendPacket(0x00, resp); err != nil {
					ns.logf("回应接受传送失败：%v", err)
				}
				ns.logf("服务端传送：传送号=%d 位置=(%.3f, %.3f, %.3f) 朝向=(%.2f, %.2f) 标记=%d", pp.TeleportID, pp.X, pp.Y, pp.Z, pp.Yaw, pp.Pitch, pp.Flags)
			} else {
				ns.logf("解析玩家位置包失败：%v", err)
			}
		case 11: // chunk batch finished：告诉服务端继续发包（每刻 8 个区块）
			var fl bytes4float
			fl.put(8.0)
			if err := ns.sendPacket(11, fl[:]); err != nil {
				ns.logf("回应区块批量失败：%v", err)
			}
			if !ns.PlayerLoaded {
				ns.PlayerLoaded = true
					_ = ns.sendPacket(44, nil) // 客户端报告地形已加载
			}
		case 12: // chunk batch start：无需处理
		case 94: // set chunk cache center
			cc := &byteCursor{d: p.Payload}
			x, e1 := cc.varint()
			z, e2 := cc.varint()
			if e1 == nil && e2 == nil {
				ns.logf("服务端设置区块缓存中心：(%d, %d)", x, z)
			}
		case 95: // set chunk cache radius
			cc := &byteCursor{d: p.Payload}
			r, e1 := cc.varint()
			if e1 == nil {
				ns.ChunkRadius = r
				if r > 2 {
					if r > 8 {
						sc.Radius = 8
					} else {
						sc.Radius = r
					}
				}
				ns.logf("服务端设置视距：%d 区块（渲染半径 %d）", r, sc.Radius)
			}
		case 97: // set default spawn position
			cc := &byteCursor{d: p.Payload}
			// 位置编码为 long（按位打包的 BlockPos），只读取，不改镜头
			if _, err := cc.i64(); err == nil {
				cc.varint()
				cc.f32()
			}
		case 104: // set health
			cc := &byteCursor{d: p.Payload}
			if hp, err := cc.f32(); err == nil {
				ns.logf("生命值更新：%.1f", hp)
			}
		case 32: // disconnect（游戏阶段）
			// 原版 26.1.2 断开原因可能是 NBT 文本，这里保留可读片段
			txt := payloadText(p.Payload)
			ns.DisconnectWhy = txt
			ns.Disconnected = true
			ns.logf("服务端断开：%s", txt)
			st.Finished = true
		case 38: // game event（事件类型 + float）
			cc := &byteCursor{d: p.Payload}
			if ev, err := cc.u8(); err == nil {
				if val, err2 := cc.f32(); err2 == nil {
					if ev == 3 { // 改变游戏模式
						ns.Gamemode = int(val)
					}
				}
			}
		}
		if p.ID != 11 && p.ID != 72 && p.ID != 12 {
			// 其余游戏包先忽略，但记录最近编号用于诊断
		}
	}
	st.ChunksAll = ns.ChunksRecv
	st.Packets = ns.PktsRecv
	st.X, st.Y, st.Z = ns.PlayerX, ns.PlayerY, ns.PlayerZ
	st.Yaw, st.Pitch = ns.Yaw, ns.Pitch
	st.EntityID = ns.PlayEntityID
	st.ViewDist = ns.ChunkRadius
	st.Dim = ns.DimName
	st.Gamemode = ns.Gamemode
	st.Players = len(ns.Players)
	st.Remotes = len(ns.ByEntity)
	ns.mu.Lock()
	st.Finished = ns.done || ns.Disconnected
	ns.mu.Unlock()
	return st
}

// bytes4float 辅助：写入大端 float32
type bytes4float [4]byte

func (b *bytes4float) put(v float32) {
	u := math.Float32bits(v)
	b[0] = byte(u >> 24)
	b[1] = byte(u >> 16)
	b[2] = byte(u >> 8)
	b[3] = byte(u)
}

func appendVarInt(dst []byte, v int) []byte {
	u := uint32(v)
	for {
		if u&^0x7F == 0 {
			return append(dst, byte(u))
		}
		dst = append(dst, byte(u&0x7F|0x80))
		u >>= 7
	}
}
