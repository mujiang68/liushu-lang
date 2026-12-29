package main

// 六书 2.0：M2.2 多人在线协议层。
// 解析原版 26.1.2（协议 775）的玩家列表更新/移除、实体生成/移动/传送/头部旋转/
// 移除/挥手动画、Tab 列表页眉页脚与系统聊天，并维护可渲染的远端玩家状态。

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

type netProfileProperty struct {
	Name      string
	Value     string
	Signature string
	Signed    bool
}

type RemotePlayer struct {
	UUID        [16]byte
	Name        string
	Listed      bool
	Latency     int
	GameMode    int
	DisplayName string
	SkinURL     string
	Slim        bool
	Properties  []netProfileProperty

	EntityID  int
	HasEntity bool
	X, Y, Z   float64
	Yaw       float64 // 身体偏航（度）
	Pitch     float64 // 俯仰（度，正为低头）
	HeadYaw   float64 // 头部偏航（度）
	OnGround  bool
	WalkPhase float64
	Moving    bool
	SwingAt   time.Time
	LastMove  time.Time
	Health    float32
}

type pendingEntitySpawn struct {
	ID       int
	UUID     [16]byte
	TypeID   int
	X, Y, Z  float64
	XRot     float64
	YRot     float64
	YHeadRot float64
}

func (ns *NetSession) ensureNetMaps() {
	if ns.Players == nil {
		ns.Players = map[[16]byte]*RemotePlayer{}
	}
	if ns.ByEntity == nil {
		ns.ByEntity = map[int]*RemotePlayer{}
	}
	if ns.PendingSpawns == nil {
		ns.PendingSpawns = map[[16]byte]*pendingEntitySpawn{}
	}
}

func (ns *NetSession) touchNet() { ns.NetVer++ }

func (ns *NetSession) addChatLine(line string) {
	line = strings.TrimSpace(strings.ReplaceAll(line, "\n", " "))
	if line == "" {
		return
	}
	ns.Chat = append(ns.Chat, line)
	if len(ns.Chat) > 60 {
		ns.Chat = ns.Chat[len(ns.Chat)-60:]
	}
	ns.touchNet()
}

// ---------- 字节游标补充 ----------

func (c *byteCursor) take(n int) ([]byte, error) {
	if n < 0 || c.i+n > len(c.d) {
		return nil, fmt.Errorf("字节不足（需要 %d，剩余 %d）", n, c.left())
	}
	b := c.d[c.i : c.i+n]
	c.i += n
	return b, nil
}

func (c *byteCursor) uuid() ([16]byte, error) {
	var u [16]byte
	b, err := c.take(16)
	if err != nil {
		return u, err
	}
	copy(u[:], b)
	return u, nil
}

// 网络 NBT：一个类型字节后直接跟负载（根复合标签没有名字）。
func (c *byteCursor) networkNBT() (any, error) {
	r := &nbtReader{b: c.d, p: c.i}
	t, err := r.u8()
	if err != nil {
		return nil, err
	}
	if t == 0 {
		c.i = r.p
		return nil, nil
	}
	v, err := r.payload(t)
	if err != nil {
		return nil, err
	}
	c.i = r.p
	return v, nil
}

// 文本组件（NBT）转可读文字。支持 text、extra、translate 常见结构。
func componentText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		var sb strings.Builder
		for _, e := range x {
			sb.WriteString(componentText(e))
		}
		return sb.String()
	case map[string]any:
		var sb strings.Builder
		if s, ok := x["text"].(string); ok {
			sb.WriteString(s)
		}
		if tr, ok := x["translate"].(string); ok {
			if fallback, ok2 := x["fallback"].(string); ok2 && fallback != "" {
				sb.WriteString(fallback)
			} else {
				sb.WriteString(translateChatKey(tr, x["with"]))
			}
		}
		if list, ok := x["extra"].([]any); ok {
			for _, e := range list {
				sb.WriteString(componentText(e))
			}
		}
		return sb.String()
	}
	return ""
}

func translateChatKey(key string, with any) string {
	switch key {
	case "multiplayer.player.joined":
		if arr, ok := with.([]any); ok && len(arr) >= 1 {
			return componentText(arr[0]) + "加入了游戏"
		}
		return "有玩家加入了游戏"
	case "multiplayer.player.left":
		if arr, ok := with.([]any); ok && len(arr) >= 1 {
			return componentText(arr[0]) + "离开了游戏"
		}
		return "有玩家离开了游戏"
	case "gameMode.changed":
		mode := "新模式"
		if arr, ok := with.([]any); ok && len(arr) >= 1 {
			raw := componentText(arr[0])
			switch strings.TrimPrefix(raw, "gameMode.") {
			case "survival":
				mode = "生存模式"
			case "creative":
				mode = "创造模式"
			case "adventure":
				mode = "冒险模式"
			case "spectator":
				mode = "旁观模式"
			default:
				mode = raw
			}
		}
		return "游戏模式已切换为" + mode
	case "chat.type.text":
		if arr, ok := with.([]any); ok && len(arr) >= 2 {
			return "<" + componentText(arr[0]) + "> " + componentText(arr[1])
		}
	case "chat.type.announcement":
		if arr, ok := with.([]any); ok && len(arr) >= 2 {
			return "[" + componentText(arr[0]) + "] " + componentText(arr[1])
		}
	}
	if arr, ok := with.([]any); ok && len(arr) > 0 {
		parts := make([]string, 0, len(arr))
		for _, a := range arr {
			parts = append(parts, componentText(a))
		}
		return key + "(" + strings.Join(parts, ", ") + ")"
	}
	return key
}

// ---------- 玩家列表（客户端下行 0x46 = 70 / 0x45 = 69） ----------

func decodeTextureProperty(p *RemotePlayer, props []netProfileProperty) {
	for _, pr := range props {
		if pr.Name != "textures" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(pr.Value)
		if err != nil {
			continue
		}
		var doc struct {
			Textures struct {
				Skin struct {
					URL      string `json:"url"`
					Metadata struct {
						Model string `json:"model"`
					} `json:"metadata"`
				} `json:"SKIN"`
			} `json:"textures"`
		}
		if json.Unmarshal(raw, &doc) == nil && doc.Textures.Skin.URL != "" {
			p.SkinURL = doc.Textures.Skin.URL
			p.Slim = doc.Textures.Skin.Metadata.Model == "slim"
		}
	}
}

func applyPlayerInfoUpdate(ns *NetSession, payload []byte) (int, error) {
	ns.ensureNetMaps()
	cc := &byteCursor{d: payload}
	mask, err := cc.u8()
	if err != nil {
		return 0, err
	}
	count, err := cc.varint()
	if err != nil {
		return 0, err
	}
	if count < 0 || count > 4096 {
		return 0, fmt.Errorf("玩家列表条目数量异常：%d", count)
	}
	added := 0
	for i := 0; i < count; i++ {
		u, err := cc.uuid()
		if err != nil {
			return added, err
		}
		p := ns.Players[u]
		if p == nil {
			p = &RemotePlayer{UUID: u, Name: "?"}
			ns.Players[u] = p
			added++
		}
		for act := 0; act < 8; act++ {
			if mask&(1<<uint(act)) == 0 {
				continue
			}
			switch act {
			case 0: // ADD_PLAYER：名字 + 皮肤属性
				name, err := cc.str()
				if err != nil {
					return added, err
				}
				p.Name = name
				nprops, err := cc.varint()
				if err != nil {
					return added, err
				}
				if nprops < 0 || nprops > 64 {
					return added, fmt.Errorf("玩家属性数量异常：%d", nprops)
				}
				props := make([]netProfileProperty, 0, nprops)
				for k := 0; k < nprops; k++ {
					pn, err := cc.str()
					if err != nil {
						return added, err
					}
					pv, err := cc.str()
					if err != nil {
						return added, err
					}
					 signed, err := cc.boolean()
					if err != nil {
						return added, err
					}
					var sig string
					if signed {
						sig, err = cc.str()
						if err != nil {
							return added, err
						}
					}
					props = append(props, netProfileProperty{Name: pn, Value: pv, Signature: sig, Signed: signed})
				}
				p.Properties = props
				decodeTextureProperty(p, props)
			case 1: // INITIALIZE_CHAT：可选聊天会话公钥数据
				has, err := cc.boolean()
				if err != nil {
					return added, err
				}
				if has {
					// sessionId(16) + expiresAt(8) + 公钥字节数组 + 签名字节数组
					if err := cc.skip(24); err != nil {
						return added, err
					}
					for k := 0; k < 2; k++ {
						n, err := cc.varint()
						if err != nil {
							return added, err
						}
						if err := cc.skip(n); err != nil {
							return added, err
						}
					}
				}
			case 2: // UPDATE_GAME_MODE
				gm, err := cc.varint()
				if err != nil {
					return added, err
				}
				p.GameMode = gm
			case 3: // UPDATE_LISTED
				listed, err := cc.boolean()
				if err != nil {
					return added, err
				}
				p.Listed = listed
			case 4: // UPDATE_LATENCY
				lat, err := cc.varint()
				if err != nil {
					return added, err
				}
				p.Latency = lat
			case 5: // UPDATE_DISPLAY_NAME：可空文本组件（网络 NBT）
				has, err := cc.boolean()
				if err != nil {
					return added, err
				}
				if has {
					v, err := cc.networkNBT()
					if err != nil {
						return added, err
					}
					p.DisplayName = componentText(v)
				} else {
					p.DisplayName = ""
				}
			case 6: // UPDATE_LIST_ORDER
				if _, err := cc.varint(); err != nil {
					return added, err
				}
			case 7: // UPDATE_HAT
				if _, err := cc.boolean(); err != nil {
					return added, err
				}
			}
		}
		// 如果实体生成包早于玩家列表到达，这里补挂
		if spawn := ns.PendingSpawns[u]; spawn != nil {
			ns.attachSpawnToPlayer(p, spawn)
			ns.logf("玩家列表到达后补挂实体：%s 实体编号=%d", p.Name, p.EntityID)
			delete(ns.PendingSpawns, u)
		}
	}
	if added > 0 {
		ns.logf("玩家列表更新：新增 %d 名玩家（当前 %d 条）", added, len(ns.Players))
	}
	ns.touchNet()
	return added, nil
}

func applyPlayerInfoRemove(ns *NetSession, payload []byte) error {
	ns.ensureNetMaps()
	cc := &byteCursor{d: payload}
	count, err := cc.varint()
	if err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		u, err := cc.uuid()
		if err != nil {
			return err
		}
		if p := ns.Players[u]; p != nil {
			if p.EntityID != 0 {
				delete(ns.ByEntity, p.EntityID)
			}
			delete(ns.Players, u)
		}
		delete(ns.PendingSpawns, u)
	}
	ns.touchNet()
	return nil
}

// ---------- 实体（0x01 = 1 生成 / 0x4D = 77 移除 / 移动 / 头部） ----------

func (ns *NetSession) attachSpawnToPlayer(p *RemotePlayer, sp *pendingEntitySpawn) {
	oldID := p.EntityID
	if oldID != 0 && oldID != sp.ID {
		delete(ns.ByEntity, oldID)
	}
	p.EntityID = sp.ID
	p.HasEntity = true
	p.X, p.Y, p.Z = sp.X, sp.Y, sp.Z
	p.Pitch = sp.XRot
	p.Yaw = sp.YRot
	p.HeadYaw = sp.YHeadRot
	p.OnGround = false
	p.LastMove = time.Now()
	ns.ByEntity[sp.ID] = p
}

// 原版 LpVec3（低精度向量）：AddEntity 的速度字段使用这种变长编码。
func (c *byteCursor) lpVec3() (float64, float64, float64, error) {
	low, err := c.u8()
	if err != nil {
		return 0, 0, 0, err
	}
	if low == 0 {
		return 0, 0, 0, nil
	}
	mid, err := c.u8()
	if err != nil {
		return 0, 0, 0, err
	}
	hi32, err := c.i32()
	if err != nil {
		return 0, 0, 0, err
	}
	buf := uint64(uint32(hi32))<<16 | uint64(mid)<<8 | uint64(low)
	scale := uint64(low & 3)
	if low&4 != 0 {
		extra, err := c.varint()
		if err != nil {
			return 0, 0, 0, err
		}
		scale |= uint64(uint32(extra)) << 2
	}
	unpack := func(v uint64) float64 {
		v &= 32767
		if v > 32766 {
			v = 32766
		}
		return float64(v)*2.0/32766.0 - 1.0
	}
	return unpack(buf>>3) * float64(scale), unpack(buf>>18) * float64(scale), unpack(buf>>33) * float64(scale), nil
}

func applyAddEntity(ns *NetSession, payload []byte) error {
	ns.ensureNetMaps()
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	u, err := cc.uuid()
	if err != nil {
		return err
	}
	typeID, err := cc.varint()
	if err != nil {
		return err
	}
	x, err := cc.f64()
	if err != nil {
		return err
	}
	y, err := cc.f64()
	if err != nil {
		return err
	}
	z, err := cc.f64()
	if err != nil {
		return err
	}
	if _, _, _, err := cc.lpVec3(); err != nil { // 速度向量（LpVec3）
		return err
	}
	xr, err := cc.u8()
	if err != nil {
		return err
	}
	yr, err := cc.u8()
	if err != nil {
		return err
	}
	yh, err := cc.u8()
	if err != nil {
		return err
	}
	if _, err := cc.varint(); err != nil { // data
		return err
	}
	if u == ns.SelfUUID || u == [16]byte{} {
		return nil
	}
	sp := &pendingEntitySpawn{
		ID: id, UUID: u, TypeID: typeID, X: x, Y: y, Z: z,
		XRot:     float64(int8(xr)) * 360.0 / 256.0,
		YRot:     float64(int8(yr)) * 360.0 / 256.0,
		YHeadRot: float64(int8(yh)) * 360.0 / 256.0,
	}
	if p := ns.Players[u]; p != nil {
		ns.attachSpawnToPlayer(p, sp)
		ns.logf("远端玩家生成：%s 实体编号=%d 位置=(%.2f, %.2f, %.2f)", p.Name, p.EntityID, p.X, p.Y, p.Z)
	} else {
		ns.PendingSpawns[u] = sp
	}
	ns.touchNet()
	return nil
}

func applyRemoveEntities(ns *NetSession, payload []byte) error {
	ns.ensureNetMaps()
	cc := &byteCursor{d: payload}
	count, err := cc.varint()
	if err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		id, err := cc.varint()
		if err != nil {
			return err
		}
		if p := ns.ByEntity[id]; p != nil {
			p.HasEntity = false
			p.EntityID = 0
			delete(ns.ByEntity, id)
		}
	}
	ns.touchNet()
	return nil
}

func wrapDeg(d float64) float64 {
	for d > 180 {
		d -= 360
	}
	for d < -180 {
		d += 360
	}
	return d
}

func applyMoveEntity(ns *NetSession, kind int, payload []byte) error {
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	p := ns.ByEntity[id]
	if p == nil {
		return nil
	}
	if kind == 53 || kind == 54 { // Pos / PosRot
		dx, err := cc.i16()
		if err != nil {
			return err
		}
		dy, err := cc.i16()
		if err != nil {
			return err
		}
		dz, err := cc.i16()
		if err != nil {
			return err
		}
		nx, ny, nz := p.X+float64(dx)/4096.0, p.Y+float64(dy)/4096.0, p.Z+float64(dz)/4096.0
		p.WalkPhase += math.Hypot(nx-p.X, nz-p.Z) * 3.2
		p.Moving = true
		p.LastMove = time.Now()
		p.X, p.Y, p.Z = nx, ny, nz
	}
	if kind == 54 || kind == 56 { // PosRot / Rot
		yr, err := cc.u8()
		if err != nil {
			return err
		}
		xr, err := cc.u8()
		if err != nil {
			return err
		}
		p.Yaw = float64(int8(yr)) * 360.0 / 256.0
		p.Pitch = float64(int8(xr)) * 360.0 / 256.0
		p.HeadYaw = p.Yaw
	}
	if _, err := cc.boolean(); err != nil { // onGround
		return err
	}
	ns.touchNet()
	return nil
}

func applyEntityPositionSync(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	p := ns.ByEntity[id]
	if p == nil {
		return nil
	}
	x, e1 := cc.f64()
	y, e2 := cc.f64()
	z, e3 := cc.f64()
	if e1 != nil || e2 != nil || e3 != nil {
		return fmt.Errorf("位置同步坐标不完整")
	}
	if err := cc.skip(24); err != nil { // 速度
		return err
	}
	yr, e4 := cc.f32()
	xr, e5 := cc.f32()
	if e4 != nil || e5 != nil {
		return fmt.Errorf("位置同步朝向不完整")
	}
	ng, e6 := cc.boolean()
	if e6 != nil {
		return e6
	}
	p.WalkPhase += math.Hypot(x-p.X, z-p.Z) * 3.2
	p.Moving = true
	p.LastMove = time.Now()
	p.X, p.Y, p.Z = x, y, z
	p.Yaw, p.Pitch = float64(yr), float64(xr)
	p.HeadYaw = p.Yaw
	p.OnGround = ng
	ns.touchNet()
	return nil
}

func applyTeleportEntity(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	p := ns.ByEntity[id]
	if p == nil {
		return nil
	}
	x, e1 := cc.f64()
	y, e2 := cc.f64()
	z, e3 := cc.f64()
	if e1 != nil || e2 != nil || e3 != nil {
		return fmt.Errorf("实体传送坐标不完整")
	}
	if err := cc.skip(24); err != nil { // 速度
		return err
	}
	yr, e4 := cc.f32()
	xr, e5 := cc.f32()
	rel, e6 := cc.i32()
	ng, e7 := cc.boolean()
	if e4 != nil || e5 != nil || e6 != nil || e7 != nil {
		return fmt.Errorf("实体传送附加字段不完整")
	}
	mask := uint32(rel)
	if mask&1 != 0 {
		p.X += x
	} else {
		p.X = x
	}
	if mask&2 != 0 {
		p.Y += y
	} else {
		p.Y = y
	}
	if mask&4 != 0 {
		p.Z += z
	} else {
		p.Z = z
	}
	if mask&8 != 0 {
		p.Yaw = wrapDeg(p.Yaw + float64(yr))
	} else {
		p.Yaw = float64(yr)
	}
	if mask&16 != 0 {
		p.Pitch = math.Max(-90, math.Min(90, p.Pitch+float64(xr)))
	} else {
		p.Pitch = float64(xr)
	}
	p.HeadYaw = p.Yaw
	p.OnGround = ng
	p.Moving = false
	p.LastMove = time.Now()
	ns.touchNet()
	return nil
}

func applyRotateHead(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	yr, err := cc.u8()
	if err != nil {
		return err
	}
	if p := ns.ByEntity[id]; p != nil {
		p.HeadYaw = float64(int8(yr)) * 360.0 / 256.0
		ns.touchNet()
	}
	return nil
}

func applyAnimate(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	id, err := cc.varint()
	if err != nil {
		return err
	}
	anim, err := cc.u8()
	if err != nil {
		return err
	}
	if p := ns.ByEntity[id]; p != nil && anim == 0 {
		p.SwingAt = time.Now()
		ns.touchNet()
	}
	return nil
}

// ---------- Tab 列表与聊天（0x7A = 122 / 0x79 = 121 / 0x21 = 33） ----------

func applyTabList(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	h, err := cc.networkNBT()
	if err != nil {
		return err
	}
	f, err := cc.networkNBT()
	if err != nil {
		return err
	}
	ns.TabHeader = componentText(h)
	ns.TabFooter = componentText(f)
	ns.touchNet()
	return nil
}

func applySystemChat(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	v, err := cc.networkNBT()
	if err != nil {
		return err
	}
	overlay, _ := cc.boolean()
	txt := componentText(v)
	if strings.TrimSpace(txt) != "" {
		ns.addChatLine(txt)
		ns.logf("收到系统聊天%s：%s", map[bool]string{true: "（动作栏）", false: ""}[overlay], txt)
	}
	return nil
}

// 玩家聊天（C→S 9 的广播：下行 0x41 = 65 ClientboundPlayerChatPacket）。
// 只解析到正文与可选无签名内容即可，后续过滤掩码/聊天类型不需要。
func applyPlayerChat(ns *NetSession, payload []byte) error {
	ns.ensureNetMaps()
	cc := &byteCursor{d: payload}
	if _, err := cc.varint(); err != nil { // globalIndex
		return err
	}
	u, err := cc.uuid()
	if err != nil {
		return err
	}
	if _, err := cc.varint(); err != nil { // index
		return err
	}
	hasSig, err := cc.boolean()
	if err != nil {
		return err
	}
	if hasSig {
		if err := cc.skip(256); err != nil {
			return err
		}
	}
	content, err := cc.str()
	if err != nil {
		return err
	}
	if err := cc.skip(16); err != nil { // 时间戳 8 + 盐 8
		return err
	}
	seenN, err := cc.varint()
	if err != nil {
		return err
	}
	if seenN < 0 || seenN > 20 {
		return fmt.Errorf("玩家聊天已见消息数量异常：%d", seenN)
	}
	for i := 0; i < seenN; i++ {
		id, err := cc.varint()
		if err != nil {
			return err
		}
		if id == 0 {
			if err := cc.skip(256); err != nil {
				return err
			}
		}
	}
	unsignedTxt := ""
	hasUnsigned, err := cc.boolean()
	if err != nil {
		return err
	}
	if hasUnsigned {
		v, err := cc.networkNBT()
		if err != nil {
			return err
		}
		unsignedTxt = componentText(v)
	}
	text := content
	if unsignedTxt != "" {
		text = unsignedTxt
	}
	name := uuidText(u[:])
	if p := ns.Players[u]; p != nil && p.Name != "" {
		name = p.Name
	}
	if strings.TrimSpace(text) != "" {
		line := "<" + name + "> " + text
		ns.addChatLine(line)
		ns.logf("收到玩家聊天：%s", line)
	}
	return nil
}

func applyDisguisedChat(ns *NetSession, payload []byte) error {
	cc := &byteCursor{d: payload}
	v, err := cc.networkNBT()
	if err != nil {
		return err
	}
	txt := componentText(v)
	// 后面还有 ChatType.Bound（注册表编号 + 名字组件 + 可选目标名），这里不需要继续解析
	if strings.TrimSpace(txt) != "" {
		ns.addChatLine(txt)
		ns.logf("收到伪装聊天：%s", txt)
	}
	return nil
}

// decodeNetAddEntityType 仅用于日志/测试：把 AddEntity 包里的实体类型编号取出。
func decodeNetAddEntityType(payload []byte) (int, error) {
	cc := &byteCursor{d: payload}
	if _, err := cc.varint(); err != nil {
		return 0, err
	}
	if _, err := cc.uuid(); err != nil {
		return 0, err
	}
	return cc.varint()
}

var _ = binary.BigEndian
