package main

// 六书 1.5 三维体素图形内置函数（平台无关的参数解析部分）。
// 实际的软件光栅化在 gfx3d_windows.go，其他平台在 gfx3d_stub.go 里给中文提示。
//
// 坐标约定：横（X）向右、纵（Y）向上、深（Z）向前。镜头偏航 0 度看向 +深，偏航增大向右转。
// 方块都是轴对齐立方体，中心在 (横, 纵, 深)，单位方块边长 1。

type voxelBlock struct {
	x, y, z float64
	half    float64
	mat     int
	mask    int
}

func b3DClear(ev *Evaluator, args []Value) Value {
	argc("三维清屏", args, 1, 2)
	top := colorArg(args[0], "三维清屏() 的天空色")
	bottom := top
	if len(args) == 2 {
		bottom = colorArg(args[1], "三维清屏() 的地平线色")
	}
	window3DClear(top, bottom)
	return nil
}

func b3DSetCamera(ev *Evaluator, args []Value) Value {
	argc("三维设镜头", args, 5, 5)
	x := mustNum(args[0], "三维设镜头() 的横坐标")
	y := mustNum(args[1], "三维设镜头() 的纵坐标")
	z := mustNum(args[2], "三维设镜头() 的深坐标")
	yaw := mustNum(args[3], "三维设镜头() 的偏航角")
	pitch := mustNum(args[4], "三维设镜头() 的俯仰角")
	window3DSetCamera(x, y, z, yaw, pitch)
	return nil
}

func b3DSetFOV(ev *Evaluator, args []Value) Value {
	argc("三维设视场", args, 1, 1)
	deg := mustNum(args[0], "三维设视场() 的角度")
	if deg < 20 || deg > 150 {
		errf(0, "三维设视场() 的角度要在 20~150 度之间（现在是 %s）", toText(args[0], true))
	}
	window3DSetFOV(deg)
	return nil
}

func b3DSetFog(ev *Evaluator, args []Value) Value {
	argc("三维设雾", args, 2, 2)
	near := mustNum(args[0], "三维设雾() 的起始距离")
	far := mustNum(args[1], "三维设雾() 的结束距离")
	if near < 0 {
		near = 0
	}
	if far <= near {
		errf(0, "三维设雾() 的结束距离必须大于起始距离（现在 %s 到 %s）", toText(args[0], true), toText(args[1], true))
	}
	window3DSetFog(near, far)
	return nil
}

func voxelMatArg(v Value, what string) int {
	n, ok := asNum(v)
	if !ok {
		errf(0, "%s 必须是材质编号（整数，0 是草方块）", what)
	}
	m := int(n)
	if m < 0 {
		m = 0
	}
	return m
}

func voxelMaskArg(v Value, what string) int {
	n, ok := asNum(v)
	if !ok {
		errf(0, "%s 必须是面遮罩（整数，-1 或 63 表示六个面全画）", what)
	}
	m := int(n)
	if m < 0 {
		m = 63
	}
	return m & 63
}

func b3DDrawBlock(ev *Evaluator, args []Value) Value {
	argc("三维画方块", args, 5, 5)
	x := mustNum(args[0], "三维画方块() 的横坐标")
	y := mustNum(args[1], "三维画方块() 的纵坐标")
	z := mustNum(args[2], "三维画方块() 的深坐标")
	mat := voxelMatArg(args[3], "三维画方块() 的材质")
	mask := voxelMaskArg(args[4], "三维画方块() 的面遮罩")
	window3DDrawBlock(x, y, z, 0.5, mat, mask)
	return nil
}

func b3DDrawBlockSized(ev *Evaluator, args []Value) Value {
	argc("三维画方块大", args, 6, 6)
	x := mustNum(args[0], "三维画方块大() 的横坐标")
	y := mustNum(args[1], "三维画方块大() 的纵坐标")
	z := mustNum(args[2], "三维画方块大() 的深坐标")
	size := mustNum(args[3], "三维画方块大() 的边长")
	if size <= 0 {
		errf(0, "三维画方块大() 的边长必须大于 0")
	}
	mat := voxelMatArg(args[4], "三维画方块大() 的材质")
	mask := voxelMaskArg(args[5], "三维画方块大() 的面遮罩")
	window3DDrawBlock(x, y, z, size/2, mat, mask)
	return nil
}

func b3DDrawBatch(ev *Evaluator, args []Value) Value {
	argc("三维画方块表", args, 1, 2)
	l, ok := args[0].(*List)
	if !ok {
		errf(0, "三维画方块表() 的第一个参数必须是列表，每项是 [横, 纵, 深, 材质, 遮罩]")
	}
	maxDist := 64.0
	if len(args) == 2 {
		maxDist = mustNum(args[1], "三维画方块表() 的最远距离")
	}
	lv := l.Values()
	blocks := make([]voxelBlock, 0, len(lv))
	for i, it := range lv {
		row, ok := it.(*List)
		rv := []Value(nil)
		if ok {
			rv = row.Values()
		}
		if !ok || len(rv) < 5 {
			errf(0, "三维画方块表() 的第 %d 项格式不对，应该是一个 5 元列表 [横, 纵, 深, 材质, 遮罩]", i+1)
		}
		x, ok1 := asNum(rv[0])
		y, ok2 := asNum(rv[1])
		z, ok3 := asNum(rv[2])
		m, ok4 := asNum(rv[3])
		f, ok5 := asNum(rv[4])
		if !(ok1 && ok2 && ok3 && ok4 && ok5) {
			errf(0, "三维画方块表() 的第 %d 项里有不是数字的值", i+1)
		}
		blocks = append(blocks, voxelBlock{x: x, y: y, z: z, half: 0.5, mat: int(m), mask: int(f) & 63})
	}
	window3DDrawBatch(blocks, maxDist)
	return nil
}

func b3DDrawWire(ev *Evaluator, args []Value) Value {
	argc("三维画框", args, 4, 4)
	x := mustNum(args[0], "三维画框() 的横坐标")
	y := mustNum(args[1], "三维画框() 的纵坐标")
	z := mustNum(args[2], "三维画框() 的深坐标")
	color := colorArg(args[3], "三维画框() 的颜色")
	window3DDrawWire(x, y, z, color)
	return nil
}

func b3DSetSun(ev *Evaluator, args []Value) Value {
	argc("三维太阳", args, 4, 4)
	x := mustNum(args[0], "三维太阳() 的方向横")
	y := mustNum(args[1], "三维太阳() 的方向纵")
	z := mustNum(args[2], "三维太阳() 的方向深")
	color := colorArg(args[3], "三维太阳() 的颜色")
	window3DSetSun(x, y, z, color)
	return nil
}

func bLockMouse(ev *Evaluator, args []Value) Value {
	argc("锁定鼠标", args, 1, 1)
	on := truthy(args[0])
	windowSetMouseCapture(on)
	return nil
}

func bMouseDelta(ev *Evaluator, args []Value) Value {
	argc("取鼠标移动", args, 0, 0)
	dx, dy := windowMouseDelta()
	return &List{Items: []Value{float64(dx), float64(dy)}}
}

func bTakeMouseButton(ev *Evaluator, args []Value) Value {
	argc("取鼠标键", args, 0, 0)
	return float64(windowTakeMouseButton())
}

func bMouseDown(ev *Evaluator, args []Value) Value {
	argc("鼠标按下", args, 1, 1)
	btn := asInt(args[0], 0, "鼠标按下() 的键号")
	return windowMouseDown(btn)
}

var gfx3DBuiltins = map[string]func(*Evaluator, []Value) Value{
	"三维清屏":   b3DClear,
	"三维设镜头": b3DSetCamera,
	"三维设视场": b3DSetFOV,
	"三维设雾":  b3DSetFog,
	"三维太阳":  b3DSetSun,
	"三维画方块": b3DDrawBlock,
	"三维画方块大": b3DDrawBlockSized,
	"三维画方块表": b3DDrawBatch,
	"三维画框":  b3DDrawWire,
	"锁定鼠标":  bLockMouse,
	"取鼠标移动": bMouseDelta,
	"取鼠标键":  bTakeMouseButton,
	"鼠标按下":  bMouseDown,
}

func init() {
	for name, fn := range gfx3DBuiltins {
		builtins[name] = fn
	}
}