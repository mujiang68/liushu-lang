package main

import "strings"

// 六书 2.0 造物（Minecraft 26.1.2 移植）内置函数：用纯中文函数名暴露给六书脚本。

func sceneArg(v Value, name string) *Scene {
	id := asInt(v, 0, name+" 的场景编号")
	sc := sceneRegistry[id]
	if sc == nil {
		errf(0, "%s：场景编号 %d 不存在（先用 造物_创建 创建场景）", name, id)
	}
	return sc
}

func sceneNum(v Value, what string) float64 { return mustNum(v, what) }

func colorVec(v Value, what string) [3]float32 {
	c := colorArg(v, what)
	return [3]float32{float32((c >> 16) & 255) / 255.0, float32((c >> 8) & 255) / 255.0, float32(c & 255) / 255.0}
}

func bCreateScene(ev *Evaluator, args []Value) Value {
	argc("造物_创建", args, 4, 4)
	w := asInt(args[0], 0, "造物_创建() 的宽度")
	h := asInt(args[1], 0, "造物_创建() 的高度")
	jar, ok := args[2].(string)
	if !ok {
		errf(0, "造物_创建() 的客户端路径要是一段文字（例如 client.jar）")
	}
	world, ok := args[3].(string)
	if !ok {
		errf(0, "造物_创建() 的存档路径要是一段文字")
	}
	sc, err := newScene(w, h, jar, world)
	if err != nil {
		errf(0, "造物_创建() 失败：%v", err)
	}
	id := nextSceneID
	nextSceneID++
	sceneRegistry[id] = sc
	return float64(id)
}

func bCloseScene(ev *Evaluator, args []Value) Value {
	argc("造物_关闭", args, 1, 1)
	id := asInt(args[0], 0, "造物_关闭() 的场景编号")
	sc := sceneRegistry[id]
	if sc == nil {
		return nil
	}
	for _, ch := range sc.Chunks {
		if ch.OpaqueID >= 0 {
			glMeshFree(ch.OpaqueID)
		}
		if ch.TransID >= 0 {
			glMeshFree(ch.TransID)
		}
	}
	delete(sceneRegistry, id)
	return nil
}

func bSceneCamera(ev *Evaluator, args []Value) Value {
	argc("造物_设镜头", args, 6, 6)
	sc := sceneArg(args[0], "造物_设镜头")
	sc.CamX = sceneNum(args[1], "造物_设镜头() 的横坐标")
	sc.CamY = sceneNum(args[2], "造物_设镜头() 的纵坐标")
	sc.CamZ = sceneNum(args[3], "造物_设镜头() 的深坐标")
	sc.Yaw = sceneNum(args[4], "造物_设镜头() 的偏航角")
	sc.Pitch = sceneNum(args[5], "造物_设镜头() 的俯仰角")
	return nil
}

func bSceneFOV(ev *Evaluator, args []Value) Value {
	argc("造物_设视场", args, 2, 2)
	sc := sceneArg(args[0], "造物_设视场")
	fov := sceneNum(args[1], "造物_设视场() 的视场角")
	if fov < 20 || fov > 130 {
		errf(0, "造物_设视场() 的视场角要在 20~130 度之间")
	}
	sc.FOV = fov
	return nil
}

func bSceneRadius(ev *Evaluator, args []Value) Value {
	argc("造物_设视距", args, 2, 2)
	sc := sceneArg(args[0], "造物_设视距")
	r := asInt(args[1], 0, "造物_设视距() 的区块半径")
	if r < 1 || r > 12 {
		errf(0, "造物_设视距() 的区块半径要在 1~12 之间")
	}
	sc.Radius = r
	return nil
}

func bSceneSky(ev *Evaluator, args []Value) Value {
	argc("造物_设天空", args, 10, 10)
	sc := sceneArg(args[0], "造物_设天空")
	sc.TopColor = colorVec(args[1], "造物_设天空() 的顶部颜色")
	sc.Horizon = colorVec(args[2], "造物_设天空() 的地平线颜色")
	sx := float32(sceneNum(args[3], "造物_设天空() 的太阳横"))
	sy := float32(sceneNum(args[4], "造物_设天空() 的太阳纵"))
	sz := float32(sceneNum(args[5], "造物_设天空() 的太阳深"))
	sc.SunDir = normalize3([3]float32{sx, sy, sz})
	sc.SunColor = colorVec(args[6], "造物_设天空() 的太阳颜色")
	sc.FogColor = colorVec(args[7], "造物_设天空() 的雾颜色")
	sc.FogNear = sceneNum(args[8], "造物_设天空() 的雾起始")
	sc.FogFar = sceneNum(args[9], "造物_设天空() 的雾结束")
	if sc.FogFar <= sc.FogNear {
		errf(0, "造物_设天空() 的雾结束距离必须大于起始距离")
	}
	return nil
}

func bSceneFog(ev *Evaluator, args []Value) Value {
	argc("造物_设雾", args, 3, 3)
	sc := sceneArg(args[0], "造物_设雾")
	sc.FogNear = sceneNum(args[1], "造物_设雾() 的起始距离")
	sc.FogFar = sceneNum(args[2], "造物_设雾() 的结束距离")
	if sc.FogFar <= sc.FogNear {
		errf(0, "造物_设雾() 的结束距离必须大于起始距离")
	}
	return nil
}

func bSceneBuild(ev *Evaluator, args []Value) Value {
	argc("造物_建网格", args, 1, 1)
	sc := sceneArg(args[0], "造物_建网格")
	sc.rebuildAroundCamera()
	return &List{Items: []Value{float64(sc.MeshChunks), float64(sc.MeshFaces), float64(sc.MeshMS)}}
}

func bSceneDraw(ev *Evaluator, args []Value) Value {
	argc("造物_绘制", args, 1, 1)
	sc := sceneArg(args[0], "造物_绘制")
	sc.rebuildAroundCamera()
	sc.draw()
	return true
}

func bSceneSave(ev *Evaluator, args []Value) Value {
	argc("造物_存图", args, 2, 2)
	sc := sceneArg(args[0], "造物_存图")
	path, ok := args[1].(string)
	if !ok {
		errf(0, "造物_存图() 的路径要是一段文字")
	}
	if err := sc.savePNG(path); err != nil {
		errf(0, "造物_存图() 失败：%v", err)
	}
	return nil
}

func bSceneShot(ev *Evaluator, args []Value) Value {
	argc("造物_出图", args, 2, 2)
	sc := sceneArg(args[0], "造物_出图")
	path, ok := args[1].(string)
	if !ok {
		errf(0, "造物_出图() 的路径要是一段文字")
	}
	sc.rebuildAroundCamera()
	sc.draw()
	if err := sc.savePNG(path); err != nil {
		errf(0, "造物_出图() 失败：%v", err)
	}
	return nil
}

func bSceneStatus(ev *Evaluator, args []Value) Value {
	argc("造物_状态", args, 1, 1)
	sc := sceneArg(args[0], "造物_状态")
	return &List{Items: []Value{
		float64(sc.W), float64(sc.H), float64(sc.MeshChunks), float64(sc.MeshFaces),
		float64(sc.MeshMS), float64(sc.FrameMS), glRenderer(),
	}}
}

func bSceneBlockAt(ev *Evaluator, args []Value) Value {
	argc("造物_世界方块", args, 4, 4)
	sc := sceneArg(args[0], "造物_世界方块")
	x := asInt(args[1], 0, "造物_世界方块() 的横坐标")
	y := asInt(args[2], 0, "造物_世界方块() 的纵坐标")
	z := asInt(args[3], 0, "造物_世界方块() 的深坐标")
	st := sc.World.StateAt(x, y, z)
	if st == nil {
		return float64(-1)
	}
	return float64(st.ID)
}

func bSceneTop(ev *Evaluator, args []Value) Value {
	argc("造物_最高", args, 3, 3)
	sc := sceneArg(args[0], "造物_最高")
	x := asInt(args[1], 0, "造物_最高() 的横坐标")
	z := asInt(args[2], 0, "造物_最高() 的深坐标")
	return float64(sc.World.TopSolidY(x, z))
}

func bSceneBlockName(ev *Evaluator, args []Value) Value {
	argc("造物_方块中文", args, 2, 2)
	sc := sceneArg(args[0], "造物_方块中文")
	id := asInt(args[1], 0, "造物_方块中文() 的方块编号")
	if id < 0 || id >= len(sc.Assets.BlockNames) {
		return "未知方块"
	}
	name := sc.Assets.BlockNames[id]
	if zh, ok := sc.Assets.BlockZh[name]; ok && zh != "" {
		return zh
	}
	return name
}

func bSceneBlockID(ev *Evaluator, args []Value) Value {
	argc("造物_方块编号", args, 2, 2)
	sc := sceneArg(args[0], "造物_方块编号")
	name, ok := args[1].(string)
	if !ok {
		errf(0, "造物_方块编号() 的参数要是一段文字（中文名或官方英文名）")
	}
	if id, ok := sc.Assets.BlockID[name]; ok {
		return float64(id)
	}
	for n, zh := range sc.Assets.BlockZh {
		if zh == name {
			return float64(sc.Assets.BlockID[n])
		}
	}
	return float64(-1)
}

func bSceneStats(ev *Evaluator, args []Value) Value {
	argc("造物_世界统计", args, 1, 1)
	sc := sceneArg(args[0], "造物_世界统计")
	return &List{Items: []Value{
		float64(len(sc.World.Chunks)),
		float64(len(sc.World.StateList)),
		float64(sc.World.NonAir),
		float64(sc.Assets.LayerCount),
		float64(len(sc.Assets.BlockNames)),
	}}
}

func bGLRenderer(ev *Evaluator, args []Value) Value {
	argc("造物_渲染器", args, 0, 0)
	return glRenderer()
}


func bSceneSetBlock(ev *Evaluator, args []Value) Value {
	argc("造物_设方块", args, 5, 5)
	sc := sceneArg(args[0], "造物_设方块")
	x := asInt(args[1], 0, "造物_设方块() 的横坐标")
	y := asInt(args[2], 0, "造物_设方块() 的纵坐标")
	z := asInt(args[3], 0, "造物_设方块() 的深坐标")
	id := asInt(args[4], 0, "造物_设方块() 的方块编号")
	if !sc.SetBlock(x, y, z, id) {
		errf(0, "造物_设方块() 失败：坐标 (%d,%d,%d) 不在已加载的完整区块内，或方块编号 %d 无效", x, y, z, id)
	}
	return true
}


func bSceneSetBlockState(ev *Evaluator, args []Value) Value {
	argc("造物_设方块态", args, 6, 6)
	sc := sceneArg(args[0], "造物_设方块态")
	x := asInt(args[1], 0, "造物_设方块态() 的横坐标")
	y := asInt(args[2], 0, "造物_设方块态() 的纵坐标")
	z := asInt(args[3], 0, "造物_设方块态() 的深坐标")
	id := asInt(args[4], 0, "造物_设方块态() 的方块编号")
	stateText, ok := args[5].(string)
	if !ok {
		errf(0, "造物_设方块态() 的状态文字要是一段文字，例如 facing=north,half=bottom,shape=straight")
	}
	props := map[string]string{}
	if stateText != "" {
		for _, part := range strings.Split(stateText, ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) == 2 && kv[0] != "" {
				props[kv[0]] = kv[1]
			}
		}
	}
	if !sc.SetBlockState(x, y, z, id, props) {
		errf(0, "造物_设方块态() 失败：坐标 (%d,%d,%d) 不在已加载区块内，或方块编号无效", x, y, z)
	}
	return true
}

func bSceneSolid(ev *Evaluator, args []Value) Value {
	argc("造物_固体", args, 4, 4)
	sc := sceneArg(args[0], "造物_固体")
	x := asInt(args[1], 0, "造物_固体() 的横坐标")
	y := asInt(args[2], 0, "造物_固体() 的纵坐标")
	z := asInt(args[3], 0, "造物_固体() 的深坐标")
	return sc.World.IsSolid(x, y, z)
}

func bSceneAim(ev *Evaluator, args []Value) Value {
	argc("造物_瞄准", args, 2, 2)
	sc := sceneArg(args[0], "造物_瞄准")
	dist := sceneNum(args[1], "造物_瞄准() 的最远距离")
	hit, x, y, z, nx, ny, nz, id := sc.PickBlock(dist)
	if !hit {
		return &List{Items: []Value{false, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, -1.0}}
	}
	return &List{Items: []Value{true, float64(x), float64(y), float64(z), float64(nx), float64(ny), float64(nz), float64(id)}}
}

var mcBuiltins = map[string]func(*Evaluator, []Value) Value{
	"造物_创建":  bCreateScene,
	"造物_关闭":  bCloseScene,
	"造物_设镜头": bSceneCamera,
	"造物_设视场": bSceneFOV,
	"造物_设视距": bSceneRadius,
	"造物_设天空": bSceneSky,
	"造物_设雾":  bSceneFog,
	"造物_建网格": bSceneBuild,
	"造物_绘制":  bSceneDraw,
	"造物_存图":  bSceneSave,
	"造物_出图":  bSceneShot,
	"造物_状态":  bSceneStatus,
	"造物_世界方块": bSceneBlockAt,
	"造物_最高":  bSceneTop,
	"造物_方块中文": bSceneBlockName,
	"造物_方块编号": bSceneBlockID,
	"造物_世界统计": bSceneStats,
	"造物_渲染器": bGLRenderer,
	"造物_设方块": bSceneSetBlock,
	"造物_设方块态": bSceneSetBlockState,
	"造物_固体":  bSceneSolid,
	"造物_瞄准":  bSceneAim,
}

func init() {
	for name, fn := range mcBuiltins {
		builtins[name] = fn
	}
}