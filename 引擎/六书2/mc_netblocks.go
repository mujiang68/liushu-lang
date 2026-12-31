package main

// 六书 2.0：M2.1 原版服务端方块交互同步（协议 775 / 我的世界 26.1.2）。
// 上行：swing / player_action（挖）/ set_creative_mode_slot + set_carried_item + use_item_on（放）
// 下行：block_update / section_blocks_update / block_changed_ack

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

// ---------- 物品注册表（物品编号 → 名称） ----------

var itemRegCache = map[string][]string{}

func loadItemRegistry(path string) ([]string, map[string]int, error) {
	if names, ok := itemRegCache[path]; ok {
		ids := make(map[string]int, len(names))
		for i, n := range names {
			ids[n] = i
		}
		return names, ids, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("读取物品注册表失败：%v", err)
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return nil, nil, fmt.Errorf("物品注册表格式错误：%v", err)
	}
	itemRegCache[path] = names
	ids := make(map[string]int, len(names))
	for i, n := range names {
		ids[n] = i
	}
	return names, ids, nil
}

// ---------- 位打包坐标 ----------

func mcPackBlockPos(x, y, z int) int64 {
	ux := uint64(x) & 0x3FFFFFF
	uz := uint64(z) & 0x3FFFFFF
	uy := uint64(y) & 0xFFF
	return int64(ux<<38 | uz<<12 | uy)
}

func mcUnpackBlockPos(v int64) (int, int, int) {
	x := int(v >> 38)
	z := int((v << 26) >> 38)
	y := int((v << 52) >> 52)
	return x, y, z
}

func mcUnpackSectionPos(v int64) (int, int, int) {
	x := int(v >> 42)
	z := int((v << 22) >> 42)
	y := int((v << 44) >> 44)
	return x, y, z
}

// 法向向量 → 原版 Direction 枚举序号：下0 上1 北2 南3 西4 东5
func mcFaceFromNormal(nx, ny, nz int) (int, error) {
	switch {
	case nx == 0 && ny == -1 && nz == 0:
		return 0, nil
	case nx == 0 && ny == 1 && nz == 0:
		return 1, nil
	case nx == 0 && ny == 0 && nz == -1:
		return 2, nil
	case nx == 0 && ny == 0 && nz == 1:
		return 3, nil
	case nx == -1 && ny == 0 && nz == 0:
		return 4, nil
	case nx == 1 && ny == 0 && nz == 0:
		return 5, nil
	}
	return 0, fmt.Errorf("法向必须是六个轴向单位向量之一，现在是 (%d,%d,%d)", nx, ny, nz)
}

// ---------- 上行数据包 ----------

// 联机_挖方块：swing + player_action(开始挖 0、停止挖 2)，序号自增。
func (ns *NetSession) mcMineBlock(x, y, z, face int) error {
	ns.mu.Lock()
	ns.PlaceSeq++
	seq1 := ns.PlaceSeq
	ns.PlaceSeq++
	seq2 := ns.PlaceSeq
	ns.mu.Unlock()
	if err := ns.sendSwing(0); err != nil {
		return err
	}
	if err := ns.sendPlayerAction(0, x, y, z, face, seq1); err != nil {
		return err
	}
	return ns.sendPlayerAction(2, x, y, z, face, seq2)
}

func (ns *NetSession) sendSwing(hand int) error {
	var b bytes.Buffer
	netPutVarInt(&b, hand)
	return ns.sendPacket(63, b.Bytes())
}

func (ns *NetSession) sendPlayerAction(action, x, y, z, face, seq int) error {
	var b bytes.Buffer
	netPutVarInt(&b, action)
	binary.Write(&b, binary.BigEndian, mcPackBlockPos(x, y, z))
	b.WriteByte(byte(face))
	netPutVarInt(&b, seq)
	return ns.sendPacket(41, b.Bytes())
}

func (ns *NetSession) sendSetCarriedItem(slot int) error {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, int16(slot))
	return ns.sendPacket(53, b.Bytes())
}

// 创造模式物品栏槽位：slotNum 为背包菜单槽号（快捷栏 0..8 对应 36..44）。
// 物品栈编码（26.1.2 OPTIONAL_UNTRUSTED_STREAM_CODEC）：数量 VarInt、物品编号 VarInt、组件补丁两个 VarInt 0。
func (ns *NetSession) sendSetCreativeSlot(slot, itemID, count int) error {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, int16(slot))
	if count <= 0 {
		netPutVarInt(&b, 0)
	} else {
		netPutVarInt(&b, count)
		netPutVarInt(&b, itemID)
		netPutVarInt(&b, 0)
		netPutVarInt(&b, 0)
	}
	return ns.sendPacket(56, b.Bytes())
}

// 联机_放方块：先给当前快捷栏槽位塞入创造物品并选中，再对承托方块朝法向使用。
func (ns *NetSession) mcPlaceBlock(px, py, pz, nx, ny, nz, face, itemID int) error {
	slot := ns.HeldSlot
	if slot < 0 || slot > 8 {
		slot = 0
	}
	if err := ns.sendSetCreativeSlot(36+slot, itemID, 1); err != nil {
		return err
	}
	if err := ns.sendSetCarriedItem(slot); err != nil {
		return err
	}
	// 点击的是放置位置反方向一格（承托方块）
	sx, sy, sz := px-nx, py-ny, pz-nz
	cx := float32(0.5 + 0.5*float64(nx))
	cy := float32(0.5 + 0.5*float64(ny))
	cz := float32(0.5 + 0.5*float64(nz))
	return ns.sendUseItemOn(0, sx, sy, sz, face, cx, cy, cz, false, false)
}

func (ns *NetSession) sendUseItemOn(hand, x, y, z, face int, cx, cy, cz float32, inside, borderHit bool) error {
	ns.mu.Lock()
	ns.PlaceSeq++
	seq := ns.PlaceSeq
	ns.mu.Unlock()
	var b bytes.Buffer
	netPutVarInt(&b, hand)
	binary.Write(&b, binary.BigEndian, mcPackBlockPos(x, y, z))
	netPutVarInt(&b, face)
	binary.Write(&b, binary.BigEndian, math.Float32bits(cx))
	binary.Write(&b, binary.BigEndian, math.Float32bits(cy))
	binary.Write(&b, binary.BigEndian, math.Float32bits(cz))
	if inside {
		b.WriteByte(1)
	} else {
		b.WriteByte(0)
	}
	if borderHit {
		b.WriteByte(1)
	} else {
		b.WriteByte(0)
	}
	netPutVarInt(&b, seq)
	return ns.sendPacket(66, b.Bytes())
}

// ---------- 下行数据包解码 ----------

func (c *byteCursor) varlong() (int64, error) {
	var res uint64
	var shift uint
	for n := 0; n < 10; n++ {
		b, err := c.u8()
		if err != nil {
			return 0, err
		}
		res |= uint64(b&0x7F) << shift
		if b&0x80 == 0 {
			return int64(res), nil
		}
		shift += 7
	}
	return 0, fmt.Errorf("VarLong 超过 10 字节")
}

// 把服务端下发的全局方块状态编号应用进场景世界并标记区块重建。
func applyServerBlockState(sc *Scene, x, y, z, stateID int) bool {
	if sc == nil || sc.Net == nil || sc.World == nil || sc.Assets == nil {
		return false
	}
	ns := sc.Net
	w := sc.World
	cx, cz := floorDiv(x, 16), floorDiv(z, 16)
	if _, ok := w.Chunks[[2]int32{int32(cx), int32(cz)}]; !ok {
		return false
	}
	st := ns.netState(w, ns.StateReg, sc.Assets, stateID)
	if st == nil || st.ID < 0 || st.ID >= len(sc.Assets.BlockNames) {
		return false
	}
	old := w.StateAt(x, y, z)
	if old == st {
		return true
	}
	return sc.SetBlockState(x, y, z, st.ID, st.Props)
}

// 解析 block_update（id 8）：BlockPos 长整数 + 状态编号 VarInt。
func applyBlockUpdatePacket(sc *Scene, payload []byte) (bool, int, int, int, int, error) {
	c := &byteCursor{d: payload}
	pos, err := c.i64()
	if err != nil {
		return false, 0, 0, 0, 0, err
	}
	state, err := c.varint()
	if err != nil {
		return false, 0, 0, 0, 0, err
	}
	x, y, z := mcUnpackBlockPos(pos)
	ok := applyServerBlockState(sc, x, y, z, state)
	return ok, x, y, z, state, nil
}

// 解析 section_blocks_update（id 84）：区段坐标长整数 + 数量 VarInt + 若干 VarLong（状态<<12 | 区内短坐标）。
func applySectionBlocksUpdatePacket(sc *Scene, payload []byte) (int, error) {
	c := &byteCursor{d: payload}
	secPos, err := c.i64()
	if err != nil {
		return 0, err
	}
	n, err := c.varint()
	if err != nil {
		return 0, err
	}
	if n < 0 || n > 4096 {
		return 0, fmt.Errorf("区段方块更新数量异常：%d", n)
	}
	sx, sy, sz := mcUnpackSectionPos(secPos)
	applied := 0
	for k := 0; k < n; k++ {
		entry, err := c.varlong()
		if err != nil {
			return applied, err
		}
		stateID := int(entry >> 12)
		local := int(entry & 0xFFF)
		lx := local & 15
		lz := (local >> 4) & 15
		ly := (local >> 8) & 15
		x := sx*16 + lx
		y := sy*16 + ly
		z := sz*16 + lz
		if applyServerBlockState(sc, x, y, z, stateID) {
			applied++
		}
	}
	return applied, nil
}

// ---------- 物品名解析（中文方块名 / 英文路径 / minecraft: 前缀） ----------

func resolveItemID(sc *Scene, name string) (int, string, error) {
	if sc == nil || sc.Net == nil {
		return 0, "", fmt.Errorf("场景没有联机会话")
	}
	ns := sc.Net
	if ns.ItemIDs == nil {
		return 0, "", fmt.Errorf("物品注册表尚未加载")
	}
	path := ""
	if v, ok := sc.Assets.BlockID[name]; ok {
		path = name
		_ = v
	}
	if path == "" {
		for n, zh := range sc.Assets.BlockZh {
			if zh == name {
				path = n
				break
			}
		}
	}
	if path == "" {
		path = name
		if len(path) >= 10 && path[:10] == "minecraft:" {
			path = path[10:]
		}
	}
	key := "minecraft:" + path
	if id, ok := ns.ItemIDs[key]; ok {
		return id, key, nil
	}
	return 0, key, fmt.Errorf("物品注册表里没有「%s」（%s）", name, key)
}

// ---------- 给六书脚本用的内置函数入口 ----------

func bNetMineBlock(ev *Evaluator, args []Value) Value {
	argc("联机_挖方块", args, 7, 7)
	sc := sceneArg(args[0], "联机_挖方块")
	if sc.Net == nil {
		return false
	}
	x := asInt(args[1], 0, "联机_挖方块() 的横坐标")
	y := asInt(args[2], 0, "联机_挖方块() 的纵坐标")
	z := asInt(args[3], 0, "联机_挖方块() 的深坐标")
	nx := asInt(args[4], 0, "联机_挖方块() 的法向横分量")
	ny := asInt(args[5], 0, "联机_挖方块() 的法向纵分量")
	nz := asInt(args[6], 0, "联机_挖方块() 的法向深分量")
	face, err := mcFaceFromNormal(nx, ny, nz)
	if err != nil {
		errf(0, "联机_挖方块() 的%s", err.Error())
	}
	if err := sc.Net.mcMineBlock(x, y, z, face); err != nil {
		errf(0, "联机_挖方块() 发送失败：%v", err)
	}
	return true
}

func bNetPlaceBlock(ev *Evaluator, args []Value) Value {
	argc("联机_放方块", args, 8, 8)
	sc := sceneArg(args[0], "联机_放方块")
	if sc.Net == nil {
		return false
	}
	x := asInt(args[1], 0, "联机_放方块() 的放置横坐标")
	y := asInt(args[2], 0, "联机_放方块() 的放置纵坐标")
	z := asInt(args[3], 0, "联机_放方块() 的放置深坐标")
	nx := asInt(args[4], 0, "联机_放方块() 的法向横分量")
	ny := asInt(args[5], 0, "联机_放方块() 的法向纵分量")
	nz := asInt(args[6], 0, "联机_放方块() 的法向深分量")
	itemName, ok := args[7].(string)
	if !ok {
		errf(0, "联机_放方块() 的物品名要是一段文字")
	}
	face, err := mcFaceFromNormal(nx, ny, nz)
	if err != nil {
		errf(0, "联机_放方块() 的%s", err.Error())
	}
	itemID, itemKey, err := resolveItemID(sc, itemName)
	if err != nil {
		errf(0, "联机_放方块() 失败：%v", err)
	}
	if err := sc.Net.mcPlaceBlock(x, y, z, nx, ny, nz, face, itemID); err != nil {
		errf(0, "联机_放方块() 发送失败：%v", err)
	}
	sc.Net.HeldItem = itemKey
	return true
}

func bNetSelectSlot(ev *Evaluator, args []Value) Value {
	argc("联机_选槽", args, 2, 2)
	sc := sceneArg(args[0], "联机_选槽")
	if sc.Net == nil {
		return false
	}
	slot := asInt(args[1], 0, "联机_选槽() 的槽号")
	if slot < 1 || slot > 9 {
		errf(0, "联机_选槽() 的槽号要在 1~9 之间（现在是 %d）", slot)
	}
	sc.Net.HeldSlot = slot - 1
	if err := sc.Net.sendSetCarriedItem(slot - 1); err != nil {
		errf(0, "联机_选槽() 发送失败：%v", err)
	}
	return true
}

func bNetBlockUpdates(ev *Evaluator, args []Value) Value {
	argc("联机_方块更新数", args, 1, 1)
	sc := sceneArg(args[0], "联机_方块更新数")
	if sc.Net == nil {
		return float64(0)
	}
	return float64(sc.Net.BlockUpdates)
}

// 联机_传送号：服务端最近一次玩家位置/传送包的传送编号；变化时脚本应把本地玩家同步到服务端位置与视角。
func bNetTeleportID(ev *Evaluator, args []Value) Value {
	argc("联机_传送号", args, 1, 1)
	sc := sceneArg(args[0], "联机_传送号")
	if sc.Net == nil {
		return float64(0)
	}
	return float64(sc.Net.LastTeleportID)
}

// 在联机场景初始化时挂上物品注册表（newOnlineScene 调用）。
func attachItemRegistry(ns *NetSession, regPath string) {
	itemPath := filepath.Join(filepath.Dir(regPath), "物品注册表.json")
	if names, ids, err := loadItemRegistry(itemPath); err == nil {
		ns.ItemNames = names
		ns.ItemIDs = ids
	}
}
