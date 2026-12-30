package main

// 六书 2.0 原生窗口/输入/HUD 内置函数（纯中文名）。
// 脚本通过 造物_创建窗口 得到可交互窗口，再在每帧调用 窗口_轮询() 读取键鼠状态。

import (
	"time"
)

type windowInputState struct {
	Valid      bool
	Keys       uint32
	PrevKeys   uint32
	Buttons    uint32
	PrevButton uint32
	PressedKeys uint32
	PressedButtons uint32
	DX, DY     int
	Wheel      int
	Closed     bool
}

var winInput windowInputState

var keyNameBit = map[string]uint32{
	"W": 1 << 0, "A": 1 << 1, "S": 1 << 2, "D": 1 << 3,
	"空格": 1 << 4, "左Shift": 1 << 5, "右Shift": 1 << 5, "Shift": 1 << 5,
	"左Ctrl": 1 << 6, "右Ctrl": 1 << 6, "Ctrl": 1 << 6,
	"Esc": 1 << 7, "F2": 1 << 8, "F3": 1 << 9,
	"1": 1 << 10, "2": 1 << 11, "3": 1 << 12, "4": 1 << 13, "5": 1 << 14,
	"6": 1 << 15, "7": 1 << 16, "8": 1 << 17, "9": 1 << 18,
	"E": 1 << 19, "Q": 1 << 20, "回车": 1 << 21, "R": 1 << 22, "F": 1 << 23, "Tab": 1 << 24,
}

var buttonNameBit = map[string]uint32{"左键": 1, "右键": 2, "中键": 4}

func bCreateWindowScene(ev *Evaluator, args []Value) Value {
	argc("造物_创建窗口", args, 5, 5)
	w := asInt(args[0], 0, "造物_创建窗口() 的宽度")
	h := asInt(args[1], 0, "造物_创建窗口() 的高度")
	title, ok := args[2].(string)
	if !ok {
		errf(0, "造物_创建窗口() 的窗口标题要是一段文字")
	}
	jar, ok := args[3].(string)
	if !ok {
		errf(0, "造物_创建窗口() 的客户端路径要是一段文字（例如 client.jar）")
	}
	world, ok := args[4].(string)
	if !ok {
		errf(0, "造物_创建窗口() 的存档路径要是一段文字")
	}
	sc, err := newWindowScene(w, h, title, jar, world)
	if err != nil {
		errf(0, "造物_创建窗口() 失败：%v", err)
	}
	id := nextSceneID
	nextSceneID++
	sceneRegistry[id] = sc
	winInput = windowInputState{}
	glSetMouseCapture(true)
	return float64(id)
}

func bWindowPoll(ev *Evaluator, args []Value) Value {
	argc("窗口_轮询", args, 0, 0)
	in := glPollInput()
	winInput.PrevKeys = winInput.Keys
	winInput.PrevButton = winInput.Buttons
	winInput.Keys = in.Keys
	winInput.Buttons = in.Buttons
	winInput.PressedKeys = in.PressedKeys
	winInput.PressedButtons = in.PressedButtons
	winInput.DX = in.DX
	winInput.DY = in.DY
	winInput.Wheel = in.Wheel
	winInput.Closed = in.Closed || glWindowShouldClose()
	winInput.Valid = true
	return &List{Items: []Value{
		float64(winInput.Keys), float64(winInput.DX), float64(winInput.DY),
		float64(winInput.Buttons), float64(winInput.Wheel), winInput.Closed,
	}}
}

func bWindowKey(ev *Evaluator, args []Value) Value {
	argc("窗口_按键", args, 1, 1)
	name, ok := args[0].(string)
	if !ok {
		errf(0, "窗口_按键() 的键名要是一段文字，例如 \"W\"、\"空格\"、\"F2\"")
	}
	bit, ok := keyNameBit[name]
	if !ok {
		errf(0, "窗口_按键() 不认识键名「%s」", name)
	}
	return winInput.Keys&bit != 0
}

func bWindowKeyPressed(ev *Evaluator, args []Value) Value {
	argc("窗口_按键刚按", args, 1, 1)
	name, ok := args[0].(string)
	if !ok {
		errf(0, "窗口_按键刚按() 的键名要是一段文字")
	}
	bit, ok := keyNameBit[name]
	if !ok {
		errf(0, "窗口_按键刚按() 不认识键名「%s」", name)
	}
	return winInput.PressedKeys&bit != 0 || (winInput.Keys&bit != 0 && winInput.PrevKeys&bit == 0)
}

func bWindowButton(ev *Evaluator, args []Value) Value {
	argc("窗口_鼠标键", args, 1, 1)
	name, ok := args[0].(string)
	if !ok {
		errf(0, "窗口_鼠标键() 的键名要是一段文字：\"左键\"、\"右键\" 或 \"中键\"")
	}
	bit, ok := buttonNameBit[name]
	if !ok {
		errf(0, "窗口_鼠标键() 不认识「%s」", name)
	}
	return winInput.Buttons&bit != 0
}

func bWindowButtonPressed(ev *Evaluator, args []Value) Value {
	argc("窗口_鼠标刚按", args, 1, 1)
	name, ok := args[0].(string)
	if !ok {
		errf(0, "窗口_鼠标刚按() 的键名要是一段文字：\"左键\"、\"右键\" 或 \"中键\"")
	}
	bit, ok := buttonNameBit[name]
	if !ok {
		errf(0, "窗口_鼠标刚按() 不认识「%s」", name)
	}
	return winInput.PressedButtons&bit != 0 || (winInput.Buttons&bit != 0 && winInput.PrevButton&bit == 0)
}

func bWindowMouseDX(ev *Evaluator, args []Value) Value {
	argc("窗口_鼠标横移", args, 0, 0)
	return float64(winInput.DX)
}
func bWindowMouseDY(ev *Evaluator, args []Value) Value {
	argc("窗口_鼠标纵移", args, 0, 0)
	return float64(winInput.DY)
}
func bWindowWheel(ev *Evaluator, args []Value) Value {
	argc("窗口_滚轮", args, 0, 0)
	return float64(winInput.Wheel)
}
func bWindowShouldClose(ev *Evaluator, args []Value) Value {
	argc("窗口_应关闭", args, 0, 0)
	return winInput.Closed || glWindowShouldClose()
}
func bWindowClose(ev *Evaluator, args []Value) Value {
	argc("窗口_关闭", args, 0, 0)
	glWindowClose()
	winInput.Closed = true
	return nil
}
func bWindowCapture(ev *Evaluator, args []Value) Value {
	argc("窗口_设捕获", args, 1, 1)
	glSetMouseCapture(truthy(args[0]))
	return nil
}
func bWindowTitle(ev *Evaluator, args []Value) Value {
	argc("窗口_设标题", args, 1, 1)
	s, ok := args[0].(string)
	if !ok {
		errf(0, "窗口_设标题() 需要一段文字")
	}
	glSetWindowTitle(s)
	return nil
}
func bWindowPresent(ev *Evaluator, args []Value) Value {
	argc("窗口_呈现", args, 0, 0)
	glPresent()
	return nil
}

// ---------- HUD 控制 ----------

func bSceneSetHotbar(ev *Evaluator, args []Value) Value {
	argc("造物_设物品栏", args, 2, 2)
	sc := sceneArg(args[0], "造物_设物品栏")
	items := needList(args[1], "造物_设物品栏() 的方块列表").Values()
	if len(items) > 9 {
		errf(0, "造物_设物品栏() 最多 9 个方块（对应数字键 1-9）")
	}
	ids := make([]int, 0, len(items))
	for i, it := range items {
		n, ok := asNum(it)
		if !ok {
			errf(0, "造物_设物品栏() 第 %d 项不是方块编号", i+1)
		}
		ids = append(ids, int(n))
	}
	sc.Hud.SetHotbar(ids)
	return true
}

func bSceneSelectHotbar(ev *Evaluator, args []Value) Value {
	argc("造物_选物品", args, 2, 2)
	sc := sceneArg(args[0], "造物_选物品")
	slot := asInt(args[1], 0, "造物_选物品() 的槽号")
	if slot < 1 || slot > len(sc.Hud.Hotbar) {
		return false
	}
	sc.Hud.Select(slot - 1)
	return true
}

func bSceneSetHint(ev *Evaluator, args []Value) Value {
	argc("造物_设提示", args, 2, 2)
	sc := sceneArg(args[0], "造物_设提示")
	s, ok := args[1].(string)
	if !ok {
		errf(0, "造物_设提示() 的提示要是一段文字")
	}
	sc.Hud.Hint = s
	return nil
}

func bSceneToast(ev *Evaluator, args []Value) Value {
	argc("造物_显示消息", args, 2, 3)
	sc := sceneArg(args[0], "造物_显示消息")
	s, ok := args[0+1].(string)
	if !ok {
		errf(0, "造物_显示消息() 的消息要是一段文字")
	}
	dur := 2.0
	if len(args) >= 3 {
		dur = sceneNum(args[2], "造物_显示消息() 的秒数")
	}
	sc.Hud.ShowToast(s, time.Duration(dur*float64(time.Second)))
	return nil
}

func bScenePlayerInfo(ev *Evaluator, args []Value) Value {
	argc("造物_设玩家", args, 5, 5)
	sc := sceneArg(args[0], "造物_设玩家")
	sc.Hud.InfoSet = true
	sc.Hud.InfoX = sceneNum(args[1], "造物_设玩家() 的横坐标")
	sc.Hud.InfoY = sceneNum(args[2], "造物_设玩家() 的纵坐标")
	sc.Hud.InfoZ = sceneNum(args[3], "造物_设玩家() 的深坐标")
	sc.Hud.FPS = sceneNum(args[4], "造物_设玩家() 的帧率")
	return nil
}

func bSceneOutline(ev *Evaluator, args []Value) Value {
	argc("造物_设描边", args, 5, 5)
	sc := sceneArg(args[0], "造物_设描边")
	sc.SelOn = truthy(args[1])
	if sc.SelOn {
		sc.SelX = asInt(args[2], 0, "造物_设描边() 的横坐标")
		sc.SelY = asInt(args[3], 0, "造物_设描边() 的纵坐标")
		sc.SelZ = asInt(args[4], 0, "造物_设描边() 的深坐标")
	}
	return nil
}

func bSceneHudShow(ev *Evaluator, args []Value) Value {
	argc("造物_设界面显示", args, 2, 2)
	sc := sceneArg(args[0], "造物_设界面显示")
	sc.Hud.Show = truthy(args[1])
	return nil
}

func bSceneCurrentItem(ev *Evaluator, args []Value) Value {
	argc("造物_当前物品", args, 1, 1)
	sc := sceneArg(args[0], "造物_当前物品")
	if sc.Hud.Selected < 0 || sc.Hud.Selected >= len(sc.Hud.Hotbar) {
		return -1.0
	}
	return float64(sc.Hud.Hotbar[sc.Hud.Selected])
}

func init() {
	windowBuiltins := map[string]func(*Evaluator, []Value) Value{
		"造物_创建窗口": bCreateWindowScene,
		"窗口_轮询":   bWindowPoll,
		"窗口_按键":   bWindowKey,
		"窗口_按键刚按": bWindowKeyPressed,
		"窗口_鼠标键":  bWindowButton,
		"窗口_鼠标刚按": bWindowButtonPressed,
		"窗口_鼠标横移": bWindowMouseDX,
		"窗口_鼠标纵移": bWindowMouseDY,
		"窗口_滚轮":   bWindowWheel,
		"窗口_应关闭":  bWindowShouldClose,
		"窗口_关闭":   bWindowClose,
		"窗口_设捕获":  bWindowCapture,
		"窗口_设标题":  bWindowTitle,
		"窗口_呈现":   bWindowPresent,
		"造物_设物品栏": bSceneSetHotbar,
		"造物_选物品":  bSceneSelectHotbar,
		"造物_设提示":  bSceneSetHint,
		"造物_显示消息": bSceneToast,
		"造物_设玩家":  bScenePlayerInfo,
		"造物_设描边":  bSceneOutline,
		"造物_设界面显示": bSceneHudShow,
		"造物_当前物品": bSceneCurrentItem,
	}
	for name, fn := range windowBuiltins {
		builtins[name] = fn
	}
}