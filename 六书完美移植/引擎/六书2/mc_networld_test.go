package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 用官方解码器同款方式抓到的真实区块包（本地已启动原版 26.1.2 服务端时生成）做逐格对拍。
// 找不到样本或官方存档时自动跳过。
func TestNetChunkMatchesOfficialWorld(t *testing.T) {
	root := ".."
	jar := filepath.Join(root, "..", "官方资源", "client.jar")
	regPath := filepath.Join(root, "..", "官方资源", "方块状态注册表.json")
	sample := "/tmp/liushu_play_chunk_1.bin"
	if _, err := os.Stat(sample); err != nil {
		t.Skipf("缺少网络区块样本 %s，跳过", sample)
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skipf("缺少客户端资源 %s", jar)
	}
	reg, err := loadStateRegistry(regPath)
	if err != nil {
		t.Fatalf("加载注册表失败：%v", err)
	}
	assets, err := loadAssets(jar)
	if err != nil {
		t.Fatalf("加载资源失败：%v", err)
	}
	w := newNetWorld(assets)
	ns := &NetSession{bakeSeen: map[string]bool{}}
	payload, _ := os.ReadFile(sample)
	cx, cz, nsec, err := applyNetChunk(ns, w, reg, assets, payload)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	t.Logf("网络区块 (%d,%d) 解析出 %d 段，调色板状态数=%d", cx, cz, nsec, len(w.StateList))
	if nsec != 24 {
		t.Fatalf("应为 24 段，实际 %d", nsec)
	}
	if b := w.StateAt(int(cx)*16, -64, int(cz)*16); b.Name != "bedrock" {
		t.Fatalf("底层方块应为基岩，实际 %s (%s)", b.Name, b.Key)
	}
	local, err := loadWorld(filepath.Join(root, "..", "官方资源", "服务端", "world"), 0)
	if err != nil {
		t.Skipf("加载官方存档失败，跳过逐格对拍：%v", err)
	}
	diff := 0
	shown := 0
	for y := -64; y < 320; y++ {
		for z := 0; z < 16; z++ {
			for x := -16; x < 0; x++ {
				a := w.StateAt(x, y, z)
				b := local.StateAt(x, y, z)
				if a.Key != b.Key {
					diff++
					if shown < 12 {
						t.Logf("差异 (%d,%d,%d)：网络=%s 官方存档=%s", x, y, z, a.Key, b.Key)
						shown++
					}
				}
			}
		}
	}
	if diff > 0 {
		t.Fatalf("与官方存档逐格对拍失败：%d / %d 格不同", diff, 24*4096)
	}
	t.Logf("与官方存档区块 (%d,%d) 逐格对拍一致：24576 格全部相同", cx, cz)
}