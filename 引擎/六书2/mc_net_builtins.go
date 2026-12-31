package main

// 六书 2.0：原版 26.1.2 联机内置函数（纯中文名）。
// 脚本只需要：场景 = 造物_联机进服(...)，每帧用 联机_收包(...) 推进网络状态。

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"time"
)

func bOnlineJoin(ev *Evaluator, args []Value) Value {
	argc("造物_联机进服", args, 7, 7)
	w := asInt(args[0], 0, "造物_联机进服() 的宽度")
	h := asInt(args[1], 0, "造物_联机进服() 的高度")
	title, ok := args[2].(string)
	if !ok {
		errf(0, "造物_联机进服() 的窗口标题要是一段文字")
	}
	jar, ok := args[3].(string)
	if !ok {
		errf(0, "造物_联机进服() 的客户端路径要是一段文字")
	}
	host, ok := args[4].(string)
	if !ok {
		errf(0, "造物_联机进服() 的主机地址要是一段文字")
	}
	port := asInt(args[5], 0, "造物_联机进服() 的端口")
	name, ok := args[6].(string)
	if !ok {
		errf(0, "造物_联机进服() 的用户名要是一段文字")
	}
	sc, err := newOnlineScene(w, h, title, jar, host, port, name)
	if err != nil {
		errf(0, "造物_联机进服() 失败：%v", err)
	}
	id := nextSceneID
	nextSceneID++
	sceneRegistry[id] = sc
	winInput = windowInputState{}
	glSetMouseCapture(true)
	return float64(id)
}

func netStatsList(sc *Scene, st netPumpStats) Value {
	ns := sc.Net
	done := st.Finished
	dim := st.Dim
	gm := st.Gamemode
	if ns != nil && ns.DimName != "" {
		dim = ns.DimName
		gm = ns.Gamemode
	}
	updates := 0
	players := 0
	remotes := 0
	if ns != nil {
		updates = ns.BlockUpdates
		players = len(ns.Players)
		remotes = len(ns.ByEntity)
	}
	return &List{Items: []Value{
		float64(st.Got), float64(st.ChunksAll), float64(st.Packets),
		st.X, st.Y, st.Z, st.Yaw, st.Pitch,
		float64(st.EntityID), float64(st.ViewDist), dim, float64(gm), done,
		float64(updates), float64(st.StateUpdates),
		float64(players), float64(remotes),
	}}
}

func bNetPump(ev *Evaluator, args []Value) Value {
	argc("联机_收包", args, 3, 3)
	sc := sceneArg(args[0], "联机_收包")
	maxPkts := asInt(args[1], 0, "联机_收包() 的最多包数")
	waitMS := asInt(args[2], 0, "联机_收包() 的等待毫秒")
	st := pumpNetScene(sc, maxPkts, waitMS)
	return netStatsList(sc, st)
}

func bNetStatus(ev *Evaluator, args []Value) Value {
	argc("联机_状态", args, 1, 1)
	sc := sceneArg(args[0], "联机_状态")
	ns := sc.Net
	st := netPumpStats{}
	if ns != nil {
		ns.mu.Lock()
		done := ns.done || ns.Disconnected
		ns.mu.Unlock()
		st = netPumpStats{
			ChunksAll: ns.ChunksRecv, Packets: ns.PktsRecv,
			X: ns.PlayerX, Y: ns.PlayerY, Z: ns.PlayerZ, Yaw: ns.Yaw, Pitch: ns.Pitch,
			EntityID: ns.PlayEntityID, ViewDist: ns.ChunkRadius, Dim: ns.DimName, Gamemode: ns.Gamemode, Finished: done,
		}
	} else {
		st.Finished = true
	}
	return netStatsList(sc, st)
}

func bNetSendPos(ev *Evaluator, args []Value) Value {
	argc("联机_发位置", args, 7, 7)
	sc := sceneArg(args[0], "联机_发位置")
	if sc.Net == nil {
		return false
	}
	x := mustNum(args[1], "横")
	y := mustNum(args[2], "纵")
	z := mustNum(args[3], "深")
	yaw := mustNum(args[4], "偏航")
	pitch := mustNum(args[5], "俯仰")
	onGround := truthy(args[6])
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, x)
	binary.Write(&b, binary.BigEndian, y)
	binary.Write(&b, binary.BigEndian, z)
	binary.Write(&b, binary.BigEndian, float32(yaw))
	binary.Write(&b, binary.BigEndian, float32(pitch))
	var flags byte
	if onGround {
		flags |= 1
	}
	b.WriteByte(flags)
	if err := sc.Net.sendPacket(31, b.Bytes()); err != nil {
		errf(0, "联机_发位置() 发送失败：%v", err)
	}
	// 同步本地会话位置，便于 HUD/验收脚本读取
	sc.Net.PlayerX, sc.Net.PlayerY, sc.Net.PlayerZ = x, y, z
	sc.Net.Yaw, sc.Net.Pitch = yaw, pitch
	sc.Net.HasPos = true
	return true
}

// 联机_发聊天：发送原版聊天消息（serverbound chat 0x09，不带签名，离线/普通服务器可用）
func bNetSendChat(ev *Evaluator, args []Value) Value {
	argc("联机_发聊天", args, 2, 2)
	sc := sceneArg(args[0], "联机_发聊天")
	if sc.Net == nil {
		return false
	}
	msg, ok := args[1].(string)
	if !ok {
		errf(0, "联机_发聊天() 的消息要是一段文字")
	}
	if len(msg) > 256 {
		errf(0, "联机_发聊天() 的消息太长（最多 256 字节）")
	}
	var b bytes.Buffer
	putStr := func(s string) {
		var tmp [5]byte
		n := 0
		u := uint32(len(s))
		for {
			if u&^0x7F == 0 {
				tmp[n] = byte(u)
				n++
				break
			}
			tmp[n] = byte(u&0x7F | 0x80)
			n++
			u >>= 7
		}
		b.Write(tmp[:n])
		b.WriteString(s)
	}
	putStr(msg)
	// 时间戳（毫秒）
	binary.Write(&b, binary.BigEndian, time.Now().UnixMilli())
	// 盐值
	binary.Write(&b, binary.BigEndian, int64(0))
	// 可选签名：无（布尔假）
	b.WriteByte(0)
	// 已见消息更新：偏移 VarInt 0 + 20 位固定位集（3 字节）+ 校验和 1 字节
	b.Write([]byte{0, 0, 0, 0, 0})
	if err := sc.Net.sendPacket(9, b.Bytes()); err != nil {
		errf(0, "联机_发聊天() 发送失败：%v", err)
	}
	return true
}

func bNetPlayerList(ev *Evaluator, args []Value) Value {
	argc("联机_玩家列表", args, 1, 1)
	sc := sceneArg(args[0], "联机_玩家列表")
	items := []Value{}
	if sc.Net == nil {
		return &List{Items: items}
	}
	names := make([]string, 0, len(sc.Net.Players))
	for _, p := range sc.Net.Players {
		if p.Listed {
			names = append(names, p.Name)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		items = append(items, n)
	}
	return &List{Items: items}
}

func bNetPlayerInfo(ev *Evaluator, args []Value) Value {
	argc("联机_玩家信息", args, 2, 2)
	sc := sceneArg(args[0], "联机_玩家信息")
	name, ok := args[1].(string)
	if !ok {
		errf(0, "联机_玩家信息() 的玩家名要是一段文字")
	}
	if sc.Net == nil {
		return &List{}
	}
	var found *RemotePlayer
	for _, p := range sc.Net.Players {
		if p.Name == name {
			found = p
			break
		}
	}
	if found == nil {
		return &List{}
	}
	has := 0.0
	if found.HasEntity {
		has = 1
	}
	return &List{Items: []Value{
		found.X, found.Y, found.Z, found.Yaw, found.Pitch, found.HeadYaw,
		float64(found.Latency), float64(found.GameMode), float64(found.EntityID), has,
	}}
}

func bNetRemoteCount(ev *Evaluator, args []Value) Value {
	argc("联机_远端玩家数", args, 1, 1)
	sc := sceneArg(args[0], "联机_远端玩家数")
	if sc.Net == nil {
		return float64(0)
	}
	return float64(len(sc.Net.ByEntity))
}

func bNetChatLog(ev *Evaluator, args []Value) Value {
	argc("联机_聊天记录", args, 1, 1)
	sc := sceneArg(args[0], "联机_聊天记录")
	items := []Value{}
	if sc.Net == nil {
		return &List{Items: items}
	}
	lines := sc.Net.Chat
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	for _, s := range lines {
		items = append(items, s)
	}
	return &List{Items: items}
}

func bNetLastChat(ev *Evaluator, args []Value) Value {
	argc("联机_最近聊天", args, 1, 1)
	sc := sceneArg(args[0], "联机_最近聊天")
	if sc.Net == nil || len(sc.Net.Chat) == 0 {
		return ""
	}
	return sc.Net.Chat[len(sc.Net.Chat)-1]
}

func bNetDebugLog(ev *Evaluator, args []Value) Value {
	argc("联机_调试日志", args, 1, 1)
	sc := sceneArg(args[0], "联机_调试日志")
	if sc.Net == nil {
		return ""
	}
	lines := sc.Net.Log
	if len(lines) > 80 {
		lines = lines[len(lines)-80:]
	}
	out := ""
	for _, ln := range lines {
		out += ln + "\n"
	}
	return out
}

func bNetRecentIDs(ev *Evaluator, args []Value) Value {
	argc("联机_最近包", args, 1, 1)
	sc := sceneArg(args[0], "联机_最近包")
	if sc.Net == nil {
		return &List{}
	}
	items := []Value{}
	for _, id := range sc.Net.LastPlayIDs {
		items = append(items, float64(id))
	}
	return &List{Items: items}
}

// 联机_挥手臂：发送原版 swing 包（C→S 63），服务端会向周围玩家广播挥手动画。
func bNetSwingArm(ev *Evaluator, args []Value) Value {
	argc("联机_挥手臂", args, 1, 1)
	sc := sceneArg(args[0], "联机_挥手臂")
	if sc.Net == nil {
		return false
	}
	if err := sc.Net.sendPacket(63, []byte{0}); err != nil {
		errf(0, "联机_挥手臂() 发送失败：%v", err)
	}
	return true
}

func init() {
	extra := map[string]func(*Evaluator, []Value) Value{
		"造物_联机进服":  bOnlineJoin,
		"联机_收包":    bNetPump,
		"联机_状态":    bNetStatus,
		"联机_发位置":   bNetSendPos,
		"联机_发聊天":   bNetSendChat,
		"联机_挖方块":   bNetMineBlock,
		"联机_放方块":   bNetPlaceBlock,
		"联机_选槽":    bNetSelectSlot,
		"联机_方块更新数": bNetBlockUpdates,
		"联机_传送号":   bNetTeleportID,
		"联机_玩家列表":  bNetPlayerList,
		"联机_玩家信息":  bNetPlayerInfo,
		"联机_远端玩家数": bNetRemoteCount,
		"联机_聊天记录":  bNetChatLog,
		"联机_最近聊天":  bNetLastChat,
		"联机_挥手臂":   bNetSwingArm,
		"联机_调试日志":  bNetDebugLog,
		"联机_最近包":   bNetRecentIDs,
	}
	for name, fn := range extra {
		builtins[name] = fn
	}
}

var _ = math.Pi
var _ = fmt.Sprintf
