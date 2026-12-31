package main

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetsAndWorld(t *testing.T) {
	base := "/home/user/Doubao/chats/38462235180429826/六书完美移植/官方资源"
	start := time.Now()
	a, err := loadAssets(base + "/client.jar")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("资源库加载 %v：方块 %d，贴图层 %d（成功 %d 失败 %d），中文名 %d",
		time.Since(start), len(a.BlockNames), a.LayerCount, a.TexturesOK, a.TexturesFail, len(a.BlockZh))
	if len(a.BlockNames) < 1000 || a.TexturesOK < 1000 {
		t.Fatalf("资源不完整")
	}
	for _, n := range []string{"grass_block", "dirt", "stone", "spruce_log", "spruce_leaves", "water", "short_grass", "poppy", "oak_stairs", "oak_fence"} {
		id := a.BlockID[n]
		st := &BlockState{Name: n, Key: n, Props: map[string]string{}, ID: id}
		m := a.BakeState(st)
		fmt.Printf("方块 %-14s id=%-4d 面=%d 满方块=%v 不透明=%v 镂空=%v 半透明=%v 中文=%s\n",
			n, id, len(m.Quads), m.IsFullCube, m.IsFullOpaque, m.Cutout, m.Translucent, a.BlockZh[n])
	}
	start = time.Now()
	w, err := loadWorld(base+"/服务端/world", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("世界加载 %v：完整区块 %d，状态 %v，非空气方块 %d / 总格 %d，方块状态 %d",
		time.Since(start), len(w.Chunks), w.Statuses, w.NonAir, w.TotalCells, len(w.StateList))
	top := w.TopSolidY(0, 0)
	fmt.Printf("出生点 (0,0) 最高方块 Y=%d 状态=%s 中文=%s\n", top, w.StateAt(0, top, 0).Key, a.BlockZh[w.StateAt(0, top, 0).Name])
}