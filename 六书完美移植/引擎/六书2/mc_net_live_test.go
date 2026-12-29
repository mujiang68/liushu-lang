package main

import (
	"fmt"
	"math"
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"time"
)

// 联机实测需要本机已启动官方 26.1.2 离线模式服务端，并设置环境变量：
//   LIUSHU_LIVE_MC=127.0.0.1:25565 go test -run TestLiveOfficialServer -v
func TestLiveOfficialServer(t *testing.T) {
	addr := os.Getenv("LIUSHU_LIVE_MC")
	if addr == "" {
		t.Skip("未设置 LIUSHU_LIVE_MC，跳过官方服务端联机实测")
	}
	host, portStr, ok := splitHostPortLoose(addr)
	if !ok {
		t.Fatalf("地址格式不对：%s", addr)
	}
	ns, err := netDialOfficial(host, portStr, "Liushu")
	if err != nil {
		for _, l := range nsLogOrNil(nil) {
			t.Log(l)
		}
		t.Fatalf("连接失败：%v", err)
	}
	defer ns.Conn.Close()
	t.Logf("阶段=%s 已收包=%d 压缩=%v 登录=%s(%s)", ns.Phase, ns.PktsRecv, ns.CompressionSet, ns.LoginName, ns.LoginUUID)
	t.Logf("注册表包=%d（%d 字节） 已知数据包=%d 行为准则=%d 字", ns.RegistryPkts, ns.RegistryBytes, ns.KnownPackCount, len([]rune(ns.CodeOfConduct)))
	for _, l := range ns.Log {
		t.Log("  " + l)
	}
	ns.netStartReader()
	counts := map[int]int{}
	deadline := time.Now().Add(4 * time.Second)
	total := 0
	for time.Now().Before(deadline) {
		p := ns.netNextPacket(300 * time.Millisecond)
		if p == nil {
			if ns.done {
				break
			}
			continue
		}
		counts[p.ID]++
		total++
		if total <= 8 {
			t.Logf("play 包 #%d：id=0x%02x 长度=%d 前 32 字节=%x", total, p.ID, len(p.Payload), p.Payload[:minInt(len(p.Payload), 32)])
		}
		if p.ID == 49 {
			_ = os.WriteFile("/tmp/liushu_play_login.bin", p.Payload, 0644)
		}
		if p.ID == 11 {
			var resp bytes.Buffer
			binary.Write(&resp, binary.BigEndian, float32(8.0))
			if err := ns.sendPacket(11, resp.Bytes()); err != nil { t.Logf("回应区块批量失败：%v", err) }
		}
		if p.ID == 72 {
			_ = os.WriteFile("/tmp/liushu_play_pos.bin", p.Payload, 0644)
			if len(p.Payload) > 0 {
				hdr := p.Payload
				tid, k, e := netReadVarInt(hdr)
				if e == nil {
					_ = tid
					var a, b, c float64
					if len(hdr) >= k+24 {
						a = mathFloat64(hdr[k:]); b = mathFloat64(hdr[k+8:]); c = mathFloat64(hdr[k+16:])
					}
					t.Logf("玩家位置包：传送号=%d 位置=(%.3f, %.3f, %.3f) 负载=%d字节 %x", tid, a, b, c, len(hdr), hdr[:minInt(len(hdr), 64)])
					var r2 bytes.Buffer
					netPutVarInt(&r2, tid)
					_ = ns.sendPacket(0, r2.Bytes())
				}
			}
		}
		if p.ID == 45 && counts[p.ID] <= 3 {
			_ = os.WriteFile(fmt.Sprintf("/tmp/liushu_play_chunk_%d.bin", counts[p.ID]), p.Payload, 0644)
		}
	}
	t.Logf("4 秒内共收到游戏包 %d 个；编号统计=%v；最近编号=%v", total, counts, ns.LastPlayIDs)
	if ns.Phase != "游戏" {
		t.Fatalf("没有进入游戏阶段：%s", ns.Phase)
	}
}

func mathFloat64(b []byte) float64 {
	if len(b) < 8 { return 0 }
	return math.Float64frombits(binary.BigEndian.Uint64(b[:8]))
}

func nsLogOrNil(ns *NetSession) []string {
	if ns == nil {
		return nil
	}
	return ns.Log
}

func splitHostPortLoose(s string) (string, int, bool) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			p := 0
			for _, c := range s[i+1:] {
				if c < '0' || c > '9' {
					return "", 0, false
				}
				p = p*10 + int(c-'0')
			}
			return s[:i], p, true
		}
	}
	return "", 0, false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}