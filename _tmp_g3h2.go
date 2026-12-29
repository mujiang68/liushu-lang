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