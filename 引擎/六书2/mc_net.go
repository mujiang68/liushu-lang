package main

// 六书 2.0：Minecraft Java 版 26.1.2 原生网络协议客户端（协议版本 775）。
// 纯六书运行时实现（Go 标准库 socket + zlib），不依赖任何 Minecraft 库或外部进程。
// 本文件先实现：TCP 连接 → 握手 → 登录 → 配置阶段 → 进入游戏阶段（play）。

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const mcProtocolVersion = 775

type NetSession struct {
	ID        int
	Addr      string
	Name      string
	Conn      net.Conn
	R         *bufio.Reader
	mu        sync.Mutex
	threshold int
	Phase     string // 握手 / 登录 / 配置 / 游戏
	closed    bool
	PktsRecv  int
	PlayPkts  int
	Log       []string
	// 配置阶段统计
	KnownPackCount int
	RegistryPkts   int
	RegistryBytes  int
	CodeOfConduct  string
	CompressionSet bool
	LoginName      string
	LoginUUID      string
	// 游戏阶段初步解析
	PlayLoginSeen bool
	EntityID      int32
	GameMode      string
	Dimension     string
	ViewDistance  int
	LastPlayIDs   []int
	// M2.0b 联机世界
	World         *World
	Scene         *Scene
	ChunksRecv    int
	PlayerX       float64
	PlayerY       float64
	PlayerZ       float64
	Yaw           float64
	Pitch         float64
	HasPos        bool
	PlayEntityID  int
	ChunkRadius   int
	DimName       string
	Gamemode      int
	Seed          int64
	SeaLevel      int
	Disconnected  bool
	DisconnectWhy string
	PlayerLoaded  bool
	StateReg      *stateRegistry
	bakeSeen      map[string]bool
	// M2.1 方块同步与物品栏
	ItemNames      []string
	ItemIDs        map[string]int
	BlockUpdates   int
	PlaceSeq       int
	LastSeqAck     int
	HeldSlot       int
	HeldItem       string
	LastTeleportID int
	// M2.2 多人在线：玩家列表、远端玩家实体、聊天与 Tab 页眉页脚
	SelfUUID      [16]byte
	Players       map[[16]byte]*RemotePlayer
	ByEntity      map[int]*RemotePlayer
	PendingSpawns map[[16]byte]*pendingEntitySpawn
	Chat          []string
	TabHeader     string
	TabFooter     string
	NetVer        int
	WorldTime     int64
	// 后台读包队列
	queue []netPacket
	cond  *sync.Cond
	done  bool
}

type netPacket struct {
	ID      int
	Payload []byte
	At      time.Time
}

var netSessions = map[int]*NetSession{}
var nextNetID = 1

func (ns *NetSession) logf(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	ns.Log = append(ns.Log, msg)
}

// ---------- 基础编码 ----------

func netPutVarInt(buf *bytes.Buffer, v int) {
	u := uint32(v)
	for {
		if u&^0x7F == 0 {
			buf.WriteByte(byte(u))
			return
		}
		buf.WriteByte(byte(u&0x7F | 0x80))
		u >>= 7
	}
}

func netPutString(buf *bytes.Buffer, s string) {
	netPutVarInt(buf, len(s))
	buf.WriteString(s)
}

func netReadVarIntFrom(r io.Reader) (int, error) {
	var res uint32
	var shift uint
	for i := 0; i < 5; i++ {
		var b [1]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		res |= uint32(b[0]&0x7F) << shift
		if b[0]&0x80 == 0 {
			return int(int32(res)), nil
		}
		shift += 7
	}
	return 0, fmt.Errorf("VarInt 超过 5 个字节")
}

func netReadVarInt(data []byte) (int, int, error) {
	r := bytes.NewReader(data)
	v, err := netReadVarIntFrom(r)
	if err != nil {
		return 0, 0, err
	}
	return v, len(data) - r.Len(), nil
}

func netReadString(data []byte) (string, int, error) {
	n, k, err := netReadVarInt(data)
	if err != nil {
		return "", 0, err
	}
	if n < 0 || k+n > len(data) {
		return "", 0, fmt.Errorf("字符串长度异常：%d（剩余 %d 字节）", n, len(data)-k)
	}
	return string(data[k : k+n]), k + n, nil
}

// ---------- 发送/接收帧 ----------

func (ns *NetSession) sendPacket(id int, payload []byte) error {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	var body bytes.Buffer
	netPutVarInt(&body, id)
	body.Write(payload)
	raw := body.Bytes()
	var frame bytes.Buffer
	if ns.threshold >= 0 {
		if len(raw) >= ns.threshold {
			var comp bytes.Buffer
			zw := zlib.NewWriter(&comp)
			if _, err := zw.Write(raw); err != nil {
				return err
			}
			if err := zw.Close(); err != nil {
				return err
			}
			netPutVarInt(&frame, len(raw))
			netPutVarInt(&frame, comp.Len())
			frame.Write(comp.Bytes())
		} else {
			netPutVarInt(&frame, 0)
			frame.Write(raw)
		}
	} else {
		frame.Write(raw)
	}
	var out bytes.Buffer
	netPutVarInt(&out, frame.Len())
	out.Write(frame.Bytes())
	ns.Conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	_, err := ns.Conn.Write(out.Bytes())
	return err
}

// readPacket 读一帧并解压（如果已经启用压缩），返回包编号和负载。
func (ns *NetSession) readPacket(timeout time.Duration) (int, []byte, error) {
	if timeout > 0 {
		ns.Conn.SetReadDeadline(time.Now().Add(timeout))
	} else {
		ns.Conn.SetReadDeadline(time.Time{})
	}
	length, err := netReadVarIntFrom(ns.R)
	if err != nil {
		return 0, nil, err
	}
	if length < 0 || length > 16*1024*1024 {
		return 0, nil, fmt.Errorf("数据包长度异常：%d", length)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(ns.R, data); err != nil {
		return 0, nil, err
	}
	ns.mu.Lock()
	th := ns.threshold
	ns.mu.Unlock()
	if th >= 0 {
		dataLen, k, err := netReadVarInt(data)
		if err != nil {
			return 0, nil, err
		}
		rest := data[k:]
		if dataLen > 0 {
			zr, err := zlib.NewReader(bytes.NewReader(rest))
			if err != nil {
				return 0, nil, fmt.Errorf("解压失败：%v", err)
			}
			raw, err := io.ReadAll(zr)
			zr.Close()
			if err != nil {
				return 0, nil, fmt.Errorf("解压读取出错：%v", err)
			}
			if len(raw) != dataLen {
				return 0, nil, fmt.Errorf("解压后长度不符：声明 %d，实际 %d", dataLen, len(raw))
			}
			data = raw
		} else {
			data = rest
		}
	}
	id, n, err := netReadVarInt(data)
	if err != nil {
		return 0, nil, err
	}
	payload := append([]byte(nil), data[n:]...)
	ns.PktsRecv++
	return id, payload, nil
}

func offlineUUID(name string) [16]byte {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0F) | 0x30
	sum[8] = (sum[8] & 0x3F) | 0x80
	return sum
}

func uuidText(u []byte) string {
	if len(u) != 16 {
		return "?"
	}
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// ---------- 连接主流程 ----------

// netDialOfficial 连接原版 26.1.2 服务端并推进到游戏阶段（play）。
// 返回的会话已进入 play，可直接调用 netStartReader 开始后台收包。
func netDialOfficial(host string, port int, name string) (*NetSession, error) {
	if name == "" {
		name = "Liushu"
	}
	if len(name) > 16 {
		name = name[:16]
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	conn, err := net.DialTimeout("tcp", addr, 6*time.Second)
	if err != nil {
		return nil, fmt.Errorf("连接 %s 失败：%v", addr, err)
	}
	ns := &NetSession{Addr: addr, Name: name, Conn: conn, R: bufio.NewReaderSize(conn, 1<<16), threshold: -1, Phase: "握手"}
	ns.cond = sync.NewCond(&ns.mu)

	// 1. 握手：intention（默认协议 775，下一阶段=登录 2；可用环境变量 LIUSHU_MC_PROTOCOL 临时指定其他协议探测）
	proto := mcProtocolVersion
	if env := strings.TrimSpace(os.Getenv("LIUSHU_MC_PROTOCOL")); env != "" {
		if n, e := strconv.Atoi(env); e == nil && n > 0 {
			proto = n
		}
	}
	var hs bytes.Buffer
	netPutVarInt(&hs, proto)
	netPutString(&hs, host)
	binary.Write(&hs, binary.BigEndian, uint16(port))
	netPutVarInt(&hs, 2)
	if err := ns.sendPacket(0x00, hs.Bytes()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("发送握手包失败：%v", err)
	}
	ns.logf("已发送握手：协议 %d → %s（登录阶段）", proto, addr)

	// 2. 登录开始：ServerboundHelloPacket(name, UUID)
	uuid := offlineUUID(name)
	ns.SelfUUID = uuid
	ns.ensureNetMaps()
	var hello bytes.Buffer
	netPutString(&hello, name)
	hello.Write(uuid[:])
	if err := ns.sendPacket(0x00, hello.Bytes()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("发送登录开始包失败：%v", err)
	}
	ns.Phase = "登录"
	ns.logf("已发送登录开始：用户名 %s，离线 UUID %s", name, uuidText(uuid[:]))

	// 3. 登录阶段循环
	loggedIn := false
	for !loggedIn {
		id, payload, err := ns.readPacket(10 * time.Second)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("登录阶段读取失败：%v", err)
		}
		switch id {
		case 0: // login_disconnect
			conn.Close()
			return nil, fmt.Errorf("服务器在登录阶段断开：%s", payloadText(payload))
		case 1: // hello（正版验证加密请求）
			conn.Close()
			return nil, fmt.Errorf("服务器要求正版验证加密（online-mode=true），六书 2.0 暂未接入正版会话认证")
		case 2: // login_finished
			if len(payload) < 16 {
				conn.Close()
				return nil, fmt.Errorf("登录完成包太短：%d 字节", len(payload))
			}
			ns.LoginUUID = uuidText(payload[:16])
			rest := payload[16:]
			pname, n, err := netReadString(rest)
			if err == nil {
				ns.LoginName = pname
				_ = n
			}
			ns.logf("登录成功：UUID=%s，用户名=%s（负载 %d 字节）", ns.LoginUUID, ns.LoginName, len(payload))
			loggedIn = true
		case 3: // login_compression
			th, _, err := netReadVarInt(payload)
			if err != nil {
				conn.Close()
				return nil, fmt.Errorf("登录压缩包解析失败：%v", err)
			}
			ns.mu.Lock()
			ns.threshold = th
			ns.mu.Unlock()
			ns.CompressionSet = true
			ns.logf("服务器启用压缩：阈值 %d 字节", th)
		case 4: // custom_query
			ns.logf("收到登录自定义查询（%d 字节），暂不处理", len(payload))
		case 5: // cookie_request
			ns.logf("收到登录 Cookie 请求（%d 字节），暂不处理", len(payload))
		default:
			ns.logf("登录阶段未知包 0x%02x（%d 字节）", id, len(payload))
		}
	}
	// 4. 发送 login_acknowledged（id 3），进入配置阶段
	if err := ns.sendPacket(0x03, nil); err != nil {
		conn.Close()
		return nil, fmt.Errorf("发送登录确认失败：%v", err)
	}
	ns.Phase = "配置"
	ns.logf("已发送登录确认 → 配置阶段")

	// 5. 配置阶段：先发 ClientInformation 与品牌
	var ci bytes.Buffer
	netPutString(&ci, "zh_cn")
	ci.WriteByte(8)      // 视距 8 区块
	netPutVarInt(&ci, 0) // 聊天显示：全部
	ci.WriteByte(1)      // 聊天颜色：开
	ci.WriteByte(0)      // 皮肤显示层
	netPutVarInt(&ci, 1) // 主手：右手
	ci.WriteByte(0)      // 文本过滤：关
	ci.WriteByte(1)      // 允许服务器列表展示
	netPutVarInt(&ci, 0) // 粒子状态：全部
	if err := ns.sendPacket(0x00, ci.Bytes()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("发送客户端信息失败：%v", err)
	}
	var brand bytes.Buffer
	netPutString(&brand, "minecraft:brand")
	netPutString(&brand, "liushu") // 字节数组 = VarInt 长度 + UTF-8 字节
	if err := ns.sendPacket(0x02, brand.Bytes()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("发送客户端品牌失败：%v", err)
	}
	ns.logf("已发送客户端信息（zh_cn，视距 8）与品牌 liushu")

	// 6. 配置阶段循环
	finished := false
	for !finished {
		id, payload, err := ns.readPacket(20 * time.Second)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("配置阶段读取失败：%v", err)
		}
		switch id {
		case 0: // cookie_request
			ns.logf("配置阶段：忽略 Cookie 请求（%d 字节）", len(payload))
		case 1: // custom_payload
			ch, _, _ := netReadString(payload)
			ns.logf("配置阶段：服务端品牌/自定义负载 %s（%d 字节）", ch, len(payload))
		case 2: // disconnect
			conn.Close()
			return nil, fmt.Errorf("服务器在配置阶段断开：%s", payloadText(payload))
		case 3: // finish_configuration
			if err := ns.sendPacket(0x03, nil); err != nil {
				conn.Close()
				return nil, fmt.Errorf("发送配置完成确认失败：%v", err)
			}
			finished = true
			ns.Phase = "游戏"
			ns.logf("收到配置完成并回确认 → 进入游戏阶段")
		case 4: // keep_alive
			if len(payload) >= 8 {
				if err := ns.sendPacket(0x04, payload[:8]); err != nil {
					return nil, err
				}
			}
			ns.logf("配置阶段：回应 KeepAlive")
		case 5: // ping
			if err := ns.sendPacket(0x05, payload); err != nil {
				return nil, err
			}
			ns.logf("配置阶段：回应 Ping（%d 字节）", len(payload))
		case 6: // reset_chat
		case 7: // registry_data
			ns.RegistryPkts++
			ns.RegistryBytes += len(payload)
			if ns.RegistryPkts <= 4 {
				reg, _, _ := netReadString(payload)
				ns.logf("配置阶段：注册表数据 %s（%d 字节，累计 %d 包 %d 字节）", reg, len(payload), ns.RegistryPkts, ns.RegistryBytes)
			}
		case 8, 9: // resource_pack_pop / push
			ns.logf("配置阶段：资源包包 0x%02x（%d 字节），暂不处理", id, len(payload))
		case 10, 11, 12:
		case 13: // update_tags
			ns.logf("配置阶段：更新标签（%d 字节）", len(payload))
		case 14: // select_known_packs
			cnt, k, _ := netReadVarInt(payload)
			ns.KnownPackCount = cnt
			rest := payload[k:]
			var names []string
			for i := 0; i < cnt && i < 6; i++ {
				ns0, n0, e0 := netReadString(rest)
				if e0 != nil {
					break
				}
				id0, n1, e1 := netReadString(rest[n0:])
				if e1 != nil {
					break
				}
				ver, n2, e2 := netReadString(rest[n0+n1:])
				if e2 != nil {
					break
				}
				rest = rest[n0+n1+n2:]
				names = append(names, ns0+":"+id0+"@"+ver)
			}
			ns.logf("配置阶段：服务端已知数据包 %d 个（%s）", cnt, strings.Join(names, "，"))
			// 回应空列表：不声称自己拥有原版数据包，让服务端完整下发注册表数据（我们存档与资源可离线读取）
			var sel bytes.Buffer
			netPutVarInt(&sel, 0)
			if err := ns.sendPacket(0x07, sel.Bytes()); err != nil {
				return nil, err
			}
		case 15, 16, 17, 18:
		case 19: // code_of_conduct
			s, _, _ := netReadString(payload)
			ns.CodeOfConduct = s
			ns.logf("配置阶段：收到行为准则（%d 字），回应接受", len([]rune(s)))
			if err := ns.sendPacket(0x09, nil); err != nil {
				return nil, err
			}
		case 20:
		default:
			ns.logf("配置阶段：未处理包 0x%02x（%d 字节）", id, len(payload))
		}
	}
	return ns, nil
}

// payloadText 把可能是聊天组件（JSON 或 NBT 文本）的断开原因提取成可读文字。
func payloadText(b []byte) string {
	if len(b) == 0 {
		return "（空）"
	}
	// 1.20.2+ 网络聊天组件用 NBT（根是字符串或复合标签）；先尝试从字节里抽取可打印片段
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c < 0x7f {
			sb.WriteByte(c)
		} else if c >= 0x80 {
			sb.WriteRune(rune(c))
		}
	}
	s := strings.TrimSpace(sb.String())
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	if s == "" {
		return fmt.Sprintf("二进制 %x", b)
	}
	return s + fmt.Sprintf("（原始 %d 字节：%x）", len(b), b)
}

// ---------- 游戏阶段（初始探测：读包、保活、统计） ----------

// netStartReader 启动后台读协程，把数据包放进队列；遇到 keep_alive/ping 自动回应。
func (ns *NetSession) netStartReader() {
	go func() {
		for {
			id, payload, err := ns.readPacket(0)
			if err != nil {
				ns.mu.Lock()
				ns.done = true
				if !ns.closed {
					ns.logf("后台收包结束：%v", err)
				}
				ns.cond.Broadcast()
				ns.mu.Unlock()
				return
			}
			ns.mu.Lock()
			ns.PlayPkts++
			if len(ns.LastPlayIDs) >= 24 {
				ns.LastPlayIDs = ns.LastPlayIDs[1:]
			}
			ns.LastPlayIDs = append(ns.LastPlayIDs, id)
			ns.mu.Unlock()
			// 游戏阶段保活/Ping 自动回应
			switch id {
			case 44: // keep_alive
				if len(payload) >= 8 {
					_ = ns.sendPacket(28, payload[:8])
				}
				continue
			case 61: // ping
				_ = ns.sendPacket(45, payload)
				continue
			}
			ns.mu.Lock()
			ns.queue = append(ns.queue, netPacket{ID: id, Payload: payload, At: time.Now()})
			ns.cond.Broadcast()
			ns.mu.Unlock()
		}
	}()
}

// netNextPacket 从队列取一个包；超时返回 nil。
func (ns *NetSession) netNextPacket(timeout time.Duration) *netPacket {
	deadline := time.Now().Add(timeout)
	go func() {
		time.Sleep(timeout + 20*time.Millisecond)
		ns.mu.Lock()
		ns.cond.Broadcast()
		ns.mu.Unlock()
	}()
	ns.mu.Lock()
	defer ns.mu.Unlock()
	for len(ns.queue) == 0 && !ns.done && time.Now().Before(deadline) {
		ns.cond.Wait()
	}
	if len(ns.queue) == 0 {
		return nil
	}
	p := ns.queue[0]
	ns.queue = ns.queue[1:]
	return &p
}

// 占位读取避免 net 包未使用（后续 M2 扩展会用）
var _ = net.IPv4len
