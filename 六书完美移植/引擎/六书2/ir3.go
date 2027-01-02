package main

// 六书 3.0 自研原生后端：第一阶段 IR（六书自有中间表示）。
//
// 设计目标：
//   - 不生成 Go / C / Rust 源码，不调用它们的编译器；
//   - AST 先降为带类型的栈槽式三地址 IR（虚拟寄存器 + 基本块标签）；
//   - 由 x64_elf3.go 直接把 IR 编成 x86-64 机器码并封装为 Linux ELF64；
//   - 目前是 3.0 原生后端：支持核心整数/真假/文字子集，逐步扩展。
//
// 诚实边界：这个编译器本身目前仍是 Go 写的引导实现（bootstrap），
// 但生成的产物不含任何 Go 代码、Go 编译器产物或 Go 运行时。

import (
	"fmt"
	"math"
	"strings"
)

type ir3Type int

const (
	t3Unknown ir3Type = iota
	t3Void
	t3Int
	t3Bool
	t3Str
	t3Nil
	t3ListInt
	t3ListBool
	t3ListStr
)

func (t ir3Type) String() string {
	switch t {
	case t3Int:
		return "整数"
	case t3Bool:
		return "真假"
	case t3Str:
		return "文"
	case t3Nil:
		return "空"
	case t3Void:
		return "无返回"
	case t3ListInt:
		return "列<整数>"
	case t3ListBool:
		return "列<真假>"
	case t3ListStr:
		return "列<文>"
	}
	return "未知"
}

func ir3MakeListType(elem ir3Type) ir3Type {
	switch elem {
	case t3Int:
		return t3ListInt
	case t3Bool:
		return t3ListBool
	case t3Str:
		return t3ListStr
	}
	return t3Unknown
}

func ir3ListElem(t ir3Type) ir3Type {
	switch t {
	case t3ListInt:
		return t3Int
	case t3ListBool:
		return t3Bool
	case t3ListStr:
		return t3Str
	}
	return t3Unknown
}

func ir3IsList(t ir3Type) bool {
	return t == t3ListInt || t == t3ListBool || t == t3ListStr
}

// 列表打印/运行时元素标记：1 整数，2 真假，3 文字。
func ir3ListTag(t ir3Type) int64 {
	switch t {
	case t3ListInt:
		return 1
	case t3ListBool:
		return 2
	case t3ListStr:
		return 3
	}
	return 0
}

type ir3Op int

const (
	op3Const ir3Op = iota
	op3ConstStr
	op3LoadLocal
	op3StoreLocal
	op3LoadGlobal
	op3StoreGlobal
	op3Add
	op3Sub
	op3Mul
	op3Mod
	op3DivFloor
	op3Neg
	op3ToBool
	op3Not
	op3Eq
	op3Ne
	op3Lt
	op3Le
	op3Gt
	op3Ge
	op3Label
	op3Jump
	op3JumpIfZero
	op3JumpIfNotZero
	op3Call
	op3Ret
	op3PrintInt
	op3PrintBool
	op3PrintStr
	op3PrintStrPtr
	op3PrintNL
	op3Abs
	op3StrConcat
	op3StrCmp
	op3StrLen
	op3IntToStr
	op3BoolToStr
	op3StrToInt
	op3StrIndex
	op3StrFind
	op3StrReverse
	op3StrSlice
	op3Chr
	op3Ord
	op3CheckStep
	op3NewList
	op3ListAppend
	op3ListInsert
	op3ListDelete
	op3ListSlice
	op3ListGet
	op3ListSet
	op3ListLen
	op3ListPop
	op3ListSum
	op3ListMax
	op3ListMin
	op3ListFind
	op3ListReverse
	op3ListSort
	op3PrintList
	op3BitAnd
	op3BitOr
	op3BitXor
	op3Shl
	op3Shr
	op3BitNot
	op3ListSortStr
	op3ListEq
)

var ir3OpNames = map[ir3Op]string{
	op3Const: "常量", op3ConstStr: "文字地址", op3LoadLocal: "读局部", op3StoreLocal: "写局部",
	op3LoadGlobal: "读全局", op3StoreGlobal: "写全局", op3Add: "加", op3Sub: "减", op3Mul: "乘",
	op3Mod: "取余", op3DivFloor: "整除", op3Neg: "取负", op3ToBool: "转真假", op3Not: "非",
	op3Eq: "等于", op3Ne: "不等于", op3Lt: "小于", op3Le: "小于等于", op3Gt: "大于", op3Ge: "大于等于",
	op3Label: "标号", op3Jump: "跳", op3JumpIfZero: "零跳", op3JumpIfNotZero: "非零跳",
	op3Call: "调用", op3Ret: "返回", op3PrintInt: "印整数", op3PrintBool: "印真假",
	op3PrintStr: "印文字", op3PrintStrPtr: "印文字变量", op3PrintNL: "印换行",
	op3Abs: "绝对值", op3StrConcat: "拼文字", op3StrCmp: "比文字", op3StrLen: "文字字数",
	op3IntToStr: "整数转文", op3BoolToStr: "真假转文", op3StrToInt: "文转整数", op3StrIndex: "文字下标", op3StrFind: "文字查找", op3StrReverse: "文字反转", op3StrSlice: "文字切片", op3Chr: "字符", op3Ord: "编码", op3CheckStep: "检查步长",
	op3NewList: "新建列表", op3ListAppend: "列表附加", op3ListInsert: "列表插入", op3ListDelete: "列表删除", op3ListSlice: "列表切片", op3ListGet: "列表取值", op3ListSet: "列表赋值",
	op3ListLen: "列表长度", op3ListPop: "列表移出", op3ListSum: "列表求和", op3ListMax: "列表最大",
	op3ListMin: "列表最小", op3ListFind: "列表查找", op3ListReverse: "列表反转",
	op3ListSort: "列表排序", op3PrintList: "印列表",
	op3BitAnd: "位与", op3BitOr: "位或", op3BitXor: "位异或", op3Shl: "左移", op3Shr: "右移", op3BitNot: "位取反",
	op3ListSortStr: "文字列表排序", op3ListEq: "列表相等",
}

type ir3Instr struct {
	Op    ir3Op
	Dst   int // 目标虚拟寄存器；-1 表示没有
	A     int // 源虚拟寄存器，或局部槽号
	B     int // 第二源虚拟寄存器
	C     int // 第三源虚拟寄存器（列表下标赋值等）
	Imm   int64
	Label int
	Args  []int
	Func  string
	Sym   string
	Line  int
}

type ir3Param struct {
	Name string
	Typ  ir3Type
}

type ir3Func struct {
	Name       string
	Params     []ir3Param
	Ret        ir3Type
	LocalTypes []ir3Type
	Locals     map[string]int
	Consts     map[string]bool
	VTypes     []ir3Type
	Instrs     []ir3Instr
	LabelCount int
	IsMain     bool
}

func newIR3Func(name string, isMain bool) *ir3Func {
	return &ir3Func{Name: name, Locals: map[string]int{}, Consts: map[string]bool{}, IsMain: isMain}
}

func (f *ir3Func) newReg(t ir3Type) int {
	f.VTypes = append(f.VTypes, t)
	return len(f.VTypes) - 1
}

func (f *ir3Func) newLabel() int {
	f.LabelCount++
	return f.LabelCount - 1
}

func (f *ir3Func) emit(ins ir3Instr) {
	f.Instrs = append(f.Instrs, ins)
}

func (f *ir3Func) newLocal(name string, t ir3Type) int {
	slot := len(f.LocalTypes)
	f.LocalTypes = append(f.LocalTypes, t)
	f.Locals[name] = slot
	return slot
}

type ir3Global struct {
	Name string
	Typ  ir3Type
}

type ir3Module struct {
	Main         *ir3Func
	Funcs        []*ir3Func
	SigOrder     []string
	Sigs         map[string]*ir3Sig
	Globals      []ir3Global
	GlobalIx     map[string]int
	GlobalConsts map[string]bool
	UsesHeap     bool     // 是否使用堆（列表/文字拼接/转文等需要自研 bump 分配器）
	Helpers      []string // 保留给后续运行时符号
}

type ir3Sig struct {
	Name       string
	Def        *FuncDefStmt
	ParamNames []string
	ParamTypes []ir3Type
	Ret        ir3Type
	HasRetAnn  bool
}

type ir3Compiler struct {
	mod        *ir3Module
	sigs       map[string]*ir3Sig
	globalName map[string]int
	loopStack  []ir3Loop
}

type ir3Loop struct {
	Break    int
	Continue int
	Line     int
}

func ir3Err(line int, format string, args ...any) {
	panic(&LSErr{Msg: fmt.Sprintf(format, args...), Line: line})
}

func ir3MapTypeName(name string) ir3Type {
	s := strings.TrimSpace(name)
	switch s {
	case "", "任意":
		return t3Unknown
	case "数", "整数", "整数8", "整数16", "整数32", "整数64",
		"无符号8", "无符号16", "无符号32", "无符号64":
		return t3Int
	case "真假":
		return t3Bool
	case "文", "文字":
		return t3Str
	case "空":
		return t3Nil
	case "列", "列表":
		return t3ListInt
	}
	for _, pre := range []string{"列<", "列表<"} {
		if strings.HasPrefix(s, pre) && strings.HasSuffix(s, ">") {
			inner := strings.TrimSpace(s[len(pre) : len(s)-1])
			et := ir3MapTypeName(inner)
			if ir3IsList(et) || et == t3Unknown || et == t3Nil || et == t3Void {
				return t3Unknown
			}
			return ir3MakeListType(et)
		}
	}
	return t3Unknown
}

func ir3ConstLiteral(e Expr) (int64, bool) {
	if u, ok := e.(*UnaryOp); ok {
		v, ok := ir3ConstLiteral(u.X)
		if !ok {
			return 0, false
		}
		switch u.Op {
		case "-":
			return -v, true
		case "+":
			return v, true
		}
		return 0, false
	}
	lit, ok := e.(*Literal)
	if !ok {
		return 0, false
	}
	f, ok := lit.Val.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return 0, false
	}
	if f < -9007199254740992 || f > 9007199254740992 {
		return 0, false
	}
	return int64(f), true
}

// compileIR3 把已解析的顶层语句块降为 3.0 自研 IR。
// 失败时以 *LSErr panic，由调用方统一格式化。
func compileIR3(prog *Block) (mod *ir3Module, lerr *LSErr) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*LSErr); ok {
				mod = nil
				lerr = e
				return
			}
			panic(r)
		}
	}()

	c := &ir3Compiler{
		mod: &ir3Module{
			Sigs:         map[string]*ir3Sig{},
			GlobalIx:     map[string]int{},
			GlobalConsts: map[string]bool{},
		},
		sigs:       map[string]*ir3Sig{},
		globalName: map[string]int{},
	}

	// 1. 收集顶层函数签名（函数可前向引用、可递归）。
	for _, st := range prog.Stmts {
		fd, ok := st.(*FuncDefStmt)
		if !ok {
			continue
		}
		if len(fd.TypeParams) > 0 {
			ir3Err(fd.Line, "3.0 自研后端第一阶段暂不支持泛型函数「%s」", fd.Name)
		}
		if _, dup := c.sigs[fd.Name]; dup {
			ir3Err(fd.Line, "函数「%s」重复定义", fd.Name)
		}
		if len(fd.Params) > 6 {
			ir3Err(fd.Line, "3.0 自研后端第一阶段函数最多支持 6 个参数（函数「%s」有 %d 个）", fd.Name, len(fd.Params))
		}
		sig := &ir3Sig{Name: fd.Name, Def: fd}
		for _, p := range fd.Params {
			if p.Default != nil {
				ir3Err(fd.Line, "3.0 自研后端第一阶段暂不支持默认参数（函数「%s」的参数「%s」）", fd.Name, p.Name)
			}
			pt := t3Int
			if strings.TrimSpace(p.Type) != "" {
				pt = ir3MapTypeName(p.Type)
				if pt == t3Unknown || pt == t3Void || pt == t3Nil {
					ir3Err(fd.Line, "3.0 自研后端第一阶段不支持参数「%s」的类型「%s」（可用：整数64/整数32/文/真假/列<整数>/列<文>/列<真假>）", p.Name, p.Type)
				}
			}
			sig.ParamNames = append(sig.ParamNames, p.Name)
			sig.ParamTypes = append(sig.ParamTypes, pt)
		}
		if strings.TrimSpace(fd.ReturnType) != "" {
			rt := ir3MapTypeName(fd.ReturnType)
			if rt == t3Unknown || rt == t3Nil {
				ir3Err(fd.Line, "3.0 自研后端第一阶段不支持返回类型「%s」（函数「%s」）", fd.ReturnType, fd.Name)
			}
			sig.Ret = rt
			sig.HasRetAnn = true
		} else {
			sig.Ret = t3Unknown
		}
		c.sigs[fd.Name] = sig
		c.mod.Sigs[fd.Name] = sig
		c.mod.SigOrder = append(c.mod.SigOrder, fd.Name)
	}

	// 2. 粗略推断未标注返回值：只从函数体里的「返」表达式看明显类型，
	//    推不出来或互相递归时默认整数（与六书数字为主的用法一致）。
	quickGlobals := map[string]ir3Type{}
	for pass := 0; pass < 3; pass++ {
		for _, name := range c.mod.SigOrder {
			sig := c.sigs[name]
			if sig.HasRetAnn {
				continue
			}
			env := map[string]ir3Type{}
			for k, v := range quickGlobals {
				env[k] = v
			}
			for i, pn := range sig.ParamNames {
				env[pn] = sig.ParamTypes[i]
			}
			hasValueRet := false
			retT := t3Unknown
			c.quickInferBlock(sig.Def.Body, env, func(e Expr) {
				t := c.quickExprType(e, env)
				if t == t3Unknown {
					return
				}
				hasValueRet = true
				if e == nil {
					return
				}
				retT = t
			})
			if retT != t3Unknown {
				sig.Ret = retT
			} else if hasValueRet {
				sig.Ret = t3Int
			} else {
				sig.Ret = t3Void
			}
			// 把顶层的简单赋值类型也记下来，供后面的函数推断使用。
			for _, st := range prog.Stmts {
				if as, ok := st.(*AssignStmt); ok && len(assignNames(as)) == 1 && !as.Destructure {
					if _, seen := quickGlobals[as.Name]; !seen {
						t := c.quickExprType(as.Val, quickGlobals)
						if t != t3Unknown && t != t3Void && t != t3Nil {
							quickGlobals[as.Name] = t
						}
					}
				}
			}
		}
	}
	for _, name := range c.mod.SigOrder {
		if c.sigs[name].Ret == t3Unknown {
			c.sigs[name].Ret = t3Int
		}
	}

	// 3. 顶层作为 _start 主体；顶层变量放进全局数据区（8 字节槽）。
	c.mod.Main = newIR3Func("_start", true)
	c.lowerTopLevel(prog, c.mod.Main)

	// 4. 再降每个函数体（此时顶层全局变量表已收集完整）。
	for _, name := range c.mod.SigOrder {
		sig := c.sigs[name]
		fn := newIR3Func(name, false)
		fn.Ret = sig.Ret
		for i, pn := range sig.ParamNames {
			fn.Params = append(fn.Params, ir3Param{Name: pn, Typ: sig.ParamTypes[i]})
			fn.newLocal(pn, sig.ParamTypes[i])
		}
		c.lowerBlock(fn, sig.Def.Body)
		if fn.Ret != t3Void {
			// 容错：极少数函数所有分支都只抛错/无返回，补一个 0/空值返回避免掉进后续函数。
			if len(fn.Instrs) == 0 || fn.Instrs[len(fn.Instrs)-1].Op != op3Ret {
				reg := fn.newReg(fn.Ret)
				fn.emit(ir3Instr{Op: op3Const, Dst: reg, Imm: 0, Line: sig.Def.Line})
				fn.emit(ir3Instr{Op: op3Ret, A: reg, Line: sig.Def.Line})
			}
		}
		c.mod.Funcs = append(c.mod.Funcs, fn)
	}
	return c.mod, nil
}

func (c *ir3Compiler) quickInferBlock(b *Block, env map[string]ir3Type, onRet func(Expr)) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *AssignStmt:
			t := c.quickExprType(x.Val, env)
			for _, n := range assignNames(x) {
				if t != t3Unknown {
					env[n] = t
				}
			}
		case *ReturnStmt:
			if x.Val != nil {
				onRet(x.Val)
			}
		case *IfStmt:
			for _, arm := range x.Arms {
				c.quickInferBlock(arm.Body, env, onRet)
			}
			if x.Else != nil {
				c.quickInferBlock(x.Else, env, onRet)
			}
		case *WhileStmt:
			c.quickInferBlock(x.Body, env, onRet)
		case *ForRangeStmt:
			env[x.Name] = t3Int
			c.quickInferBlock(x.Body, env, onRet)
		case *ForInStmt:
			if et := ir3ListElem(c.quickExprType(x.Iter, env)); et != t3Unknown {
				env[x.Name] = et
			}
			c.quickInferBlock(x.Body, env, onRet)
		case *Block:
			c.quickInferBlock(x, env, onRet)
		}
	}
}

func (c *ir3Compiler) quickExprType(e Expr, env map[string]ir3Type) ir3Type {
	switch x := e.(type) {
	case *Literal:
		switch x.Val.(type) {
		case float64:
			return t3Int
		case string:
			return t3Str
		case bool:
			return t3Bool
		case nil:
			return t3Nil
		}
	case *Var:
		if t, ok := env[x.Name]; ok {
			return t
		}
		if t, ok := c.quickGlobalType(x.Name); ok {
			return t
		}
		return t3Unknown
	case *BinOp:
		switch x.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return t3Bool
		case "+":
			lt, rt := c.quickExprType(x.L, env), c.quickExprType(x.R, env)
			if lt == t3Str || rt == t3Str {
				return t3Str
			}
			return t3Int
		case "-", "*", "//", "%", "/":
			return t3Int
		}
	case *UnaryOp:
		if x.Op == "!" {
			return t3Bool
		}
		return t3Int
	case *CallExpr:
		if v, ok := x.Fn.(*Var); ok {
			if sig, ok := c.sigs[v.Name]; ok {
				return sig.Ret
			}
			switch v.Name {
			case "长度", "转数", "绝对", "取整", "求和", "最大", "最小", "查找":
				return t3Int
			case "包含":
				return t3Bool
			case "反转", "排序":
				if len(x.Args) > 0 {
					return c.quickExprType(x.Args[0], env)
				}
			case "转文", "类型", "字符":
				return t3Str
			case "编码":
				return t3Int
			case "范围":
				return t3ListInt
			case "附加", "插入", "删除", "切片":
				if len(x.Args) > 0 {
					return c.quickExprType(x.Args[0], env)
				}
			case "移出":
				if len(x.Args) > 0 {
					return ir3ListElem(c.quickExprType(x.Args[0], env))
				}
			}
		}
		return t3Int
	case *InterpStr:
		return t3Str
	case *ListLit:
		if len(x.Items) == 0 {
			return t3ListInt
		}
		et := c.quickExprType(x.Items[0], env)
		return ir3MakeListType(et)
	case *IndexExpr:
		ot := c.quickExprType(x.Obj, env)
		return ir3ListElem(ot)
	}
	return t3Unknown
}

// quickGlobalType 是从顶层赋值语句里临时记录的类型（用 c.mod.GlobalIx 不足以存类型，这里走全局表）。
func (c *ir3Compiler) quickGlobalType(name string) (ir3Type, bool) {
	idx, ok := c.mod.GlobalIx[name]
	if !ok {
		return t3Unknown, false
	}
	return c.mod.Globals[idx].Typ, true
}

func (c *ir3Compiler) lowerTopLevel(prog *Block, main *ir3Func) {
	for _, st := range prog.Stmts {
		switch st.(type) {
		case *FuncDefStmt:
			continue
		case *ExportStmt, *ModuleDeclStmt:
			continue
		default:
			c.lowerStmt(main, st)
		}
	}
	main.emit(ir3Instr{Op: op3Ret, A: -1, Line: 0})
}

func (c *ir3Compiler) lowerBlock(fn *ir3Func, b *Block) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		c.lowerStmt(fn, st)
	}
}

func (c *ir3Compiler) lowerStmt(fn *ir3Func, st Stmt) {
	switch x := st.(type) {
	case *AssignStmt:
		if len(assignNames(x)) != 1 || x.Destructure {
			ir3Err(x.Line, "3.0 自研后端第一阶段暂不支持多变量解构声明")
		}
		want := t3Unknown
		if strings.TrimSpace(x.Type) != "" {
			want = ir3MapTypeName(x.Type)
			if want == t3Unknown {
				ir3Err(x.Line, "3.0 自研后端第一阶段不认识类型标注「%s」", x.Type)
			}
		}
		v := c.lowerExprExpected(fn, x.Val, want)
		if want != t3Unknown && v.Typ != want {
			ir3Err(x.Line, "变量「%s」的类型标注是「%s」，但赋值表达式是「%s」", x.Name, want, v.Typ)
		}
		c.storeVar(fn, x.Name, v.Reg, v.Typ, x.Const, x.Line)
	case *SayStmt:
		c.lowerSay(fn, x)
	case *ExprStmt:
		c.lowerExpr(fn, x.X)
	case *IfStmt:
		endLbl := fn.newLabel()
		for _, arm := range x.Arms {
			cond := c.lowerExpr(fn, arm.Cond)
			next := fn.newLabel()
			fn.emit(ir3Instr{Op: op3JumpIfZero, A: cond.Reg, Label: next, Line: exprLine(arm.Cond)})
			c.lowerBlock(fn, arm.Body)
			fn.emit(ir3Instr{Op: op3Jump, Label: endLbl, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Label, Label: next, Line: x.Line})
		}
		if x.Else != nil {
			c.lowerBlock(fn, x.Else)
		}
		fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
	case *WhileStmt:
		condLbl := fn.newLabel()
		endLbl := fn.newLabel()
		fn.emit(ir3Instr{Op: op3Label, Label: condLbl, Line: x.Line})
		cond := c.lowerExpr(fn, x.Cond)
		fn.emit(ir3Instr{Op: op3JumpIfZero, A: cond.Reg, Label: endLbl, Line: x.Line})
		c.loopStack = append(c.loopStack, ir3Loop{Break: endLbl, Continue: condLbl, Line: x.Line})
		c.lowerBlock(fn, x.Body)
		c.loopStack = c.loopStack[:len(c.loopStack)-1]
		fn.emit(ir3Instr{Op: op3Jump, Label: condLbl, Line: x.Line})
		fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
	case *ForRangeStmt:
		c.lowerForRange(fn, x)
	case *ForInStmt:
		c.lowerForIn(fn, x)
	case *IndexAssignStmt:
		c.lowerIndexAssign(fn, x)
	case *ReturnStmt:
		if fn.IsMain {
			ir3Err(x.Line, "顶层代码不能写「返」（3.0 自研后端第一阶段）")
		}
		if x.Val == nil {
			if fn.Ret != t3Void {
				ir3Err(x.Line, "函数「%s」声明要返回「%s」，不能空返回", fn.Name, fn.Ret)
			}
			fn.emit(ir3Instr{Op: op3Ret, A: -1, Line: x.Line})
			return
		}
		v := c.lowerExprExpected(fn, x.Val, fn.Ret)
		if fn.Ret == t3Void {
			ir3Err(x.Line, "函数「%s」没有返回值，却写了「返 %s」", fn.Name, ir3TypeExprName(v.Typ))
		}
		if v.Typ != fn.Ret {
			ir3Err(x.Line, "函数「%s」要求返回「%s」，这里却是「%s」", fn.Name, fn.Ret, ir3TypeExprName(v.Typ))
		}
		fn.emit(ir3Instr{Op: op3Ret, A: v.Reg, Line: x.Line})
	case *BreakStmt:
		if len(c.loopStack) == 0 {
			ir3Err(x.Line, "「跳出」只能写在循环里面")
		}
		fn.emit(ir3Instr{Op: op3Jump, Label: c.loopStack[len(c.loopStack)-1].Break, Line: x.Line})
	case *ContinueStmt:
		if len(c.loopStack) == 0 {
			ir3Err(x.Line, "「跳过」只能写在循环里面")
		}
		fn.emit(ir3Instr{Op: op3Jump, Label: c.loopStack[len(c.loopStack)-1].Continue, Line: x.Line})
	case *Block:
		c.lowerBlock(fn, x)
	case *ExportStmt, *ModuleDeclStmt:
		// 单文件编译时模块声明/导出无运行时语义，按空操作处理。
	case *FuncDefStmt:
		if fn.IsMain {
			// 顶层函数已经单独降过，跳过。
			return
		}
		ir3Err(x.Line, "3.0 自研后端第一阶段暂不支持函数内部再定义函数")
	case *ClassDefStmt, *InterfaceDefStmt, *EnumDefStmt, *TryStmt, *ThrowStmt, *MatchStmt, *ImportStmt, *SetFieldStmt:
		ir3Err(stmtLine3(st), "3.0 自研后端第一阶段暂不支持语句「%s」", stmtName3(st))
	default:
		ir3Err(stmtLine3(st), "3.0 自研后端第一阶段暂不支持语句「%T」", st)
	}
}

func stmtLine3(s Stmt) int {
	switch x := s.(type) {
	case *ClassDefStmt:
		return x.Line
	case *InterfaceDefStmt:
		return x.Line
	case *EnumDefStmt:
		return x.Line
	case *TryStmt:
		return x.Line
	case *ThrowStmt:
		return x.Line
	case *MatchStmt:
		return x.Line
	case *ImportStmt:
		return x.Line
	case *ForInStmt:
		return x.Line
	case *IndexAssignStmt:
		return x.Line
	case *SetFieldStmt:
		return x.Line
	}
	return 0
}

func stmtName3(s Stmt) string {
	switch s.(type) {
	case *ClassDefStmt:
		return "类"
	case *InterfaceDefStmt:
		return "接口"
	case *EnumDefStmt:
		return "枚举"
	case *TryStmt:
		return "尝试/捕获"
	case *ThrowStmt:
		return "抛出"
	case *MatchStmt:
		return "匹配"
	case *ImportStmt:
		return "引入模块"
	case *ForInStmt:
		return "遍历列表/文字"
	case *IndexAssignStmt:
		return "下标赋值"
	case *SetFieldStmt:
		return "属性赋值"
	}
	return "?"
}

func (c *ir3Compiler) lowerForRange(fn *ir3Func, x *ForRangeStmt) {
	start := c.lowerExpr(fn, x.Start)
	stop := c.lowerExpr(fn, x.Stop)
	if start.Typ != t3Int || stop.Typ != t3Int {
		ir3Err(x.Line, "「遍历 ... 从 ... 到 ...」的起止值必须是整数")
	}
	stepReg := fn.newReg(t3Int)
	if x.Step == nil {
		fn.emit(ir3Instr{Op: op3Const, Dst: stepReg, Imm: 1, Line: x.Line})
	} else {
		sv := c.lowerExpr(fn, x.Step)
		if sv.Typ != t3Int {
			ir3Err(x.Line, "「遍历 ... 步 ...」的步长必须是整数")
		}
		if lit, ok := ir3ConstLiteral(x.Step); ok && lit == 0 {
			ir3Err(x.Line, "「步」不能是 0")
		}
		stepReg = sv.Reg
		fn.emit(ir3Instr{Op: op3CheckStep, A: stepReg, Line: x.Line})
	}
	// 起止表达式只求值一次；循环变量仍沿用普通变量绑定规则（顶层全局/函数局部）。
	c.storeLoopVar(fn, x.Name, start.Reg, t3Int, x.Line)
	// 预先算好步长方向：正步长用 cur <= stop，负步长用 cur >= stop。
	zeroReg := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Const, Dst: zeroReg, Imm: 0, Line: x.Line})
	posReg := fn.newReg(t3Bool)
	fn.emit(ir3Instr{Op: op3Gt, Dst: posReg, A: stepReg, B: zeroReg, Line: x.Line})
	condLbl := fn.newLabel()
	negCmpLbl := fn.newLabel()
	condCheckLbl := fn.newLabel()
	stepLbl := fn.newLabel()
	endLbl := fn.newLabel()
	fn.emit(ir3Instr{Op: op3Label, Label: condLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3JumpIfZero, A: posReg, Label: negCmpLbl, Line: x.Line})
	cur := c.loadVar(fn, x.Name, x.Line)
	cmpReg := fn.newReg(t3Bool)
	fn.emit(ir3Instr{Op: op3Le, Dst: cmpReg, A: cur.Reg, B: stop.Reg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Jump, Label: condCheckLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: negCmpLbl, Line: x.Line})
	curNeg := c.loadVar(fn, x.Name, x.Line)
	fn.emit(ir3Instr{Op: op3Ge, Dst: cmpReg, A: curNeg.Reg, B: stop.Reg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: condCheckLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3JumpIfZero, A: cmpReg, Label: endLbl, Line: x.Line})
	c.loopStack = append(c.loopStack, ir3Loop{Break: endLbl, Continue: stepLbl, Line: x.Line})
	c.lowerBlock(fn, x.Body)
	c.loopStack = c.loopStack[:len(c.loopStack)-1]
	fn.emit(ir3Instr{Op: op3Label, Label: stepLbl, Line: x.Line})
	cur2 := c.loadVar(fn, x.Name, x.Line)
	nextReg := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Add, Dst: nextReg, A: cur2.Reg, B: stepReg, Line: x.Line})
	c.storeLoopVar(fn, x.Name, nextReg, t3Int, x.Line)
	fn.emit(ir3Instr{Op: op3Jump, Label: condLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
}

func (c *ir3Compiler) lowerSay(fn *ir3Func, st *SayStmt) {
	for i, it := range st.Items {
		if i > 0 {
			fn.emit(ir3Instr{Op: op3PrintStr, Sym: " ", Line: st.Line})
		}
		if is, ok := it.(*InterpStr); ok {
			for _, part := range is.Parts {
				if part.E != nil {
					v := c.lowerExpr(fn, part.E)
					c.emitPrintValue(fn, v, st.Line)
				} else if part.Lit != "" {
					fn.emit(ir3Instr{Op: op3PrintStr, Sym: part.Lit, Line: st.Line})
				}
			}
			continue
		}
		if lit, ok := it.(*Literal); ok {
			if s, ok := lit.Val.(string); ok {
				fn.emit(ir3Instr{Op: op3PrintStr, Sym: s, Line: st.Line})
				continue
			}
		}
		v := c.lowerExpr(fn, it)
		c.emitPrintValue(fn, v, st.Line)
	}
	fn.emit(ir3Instr{Op: op3PrintNL, Line: st.Line})
}

func (c *ir3Compiler) emitPrintValue(fn *ir3Func, v ir3Val, line int) {
	switch v.Typ {
	case t3Int:
		fn.emit(ir3Instr{Op: op3PrintInt, A: v.Reg, Line: line})
	case t3Bool:
		fn.emit(ir3Instr{Op: op3PrintBool, A: v.Reg, Line: line})
	case t3Str:
		fn.emit(ir3Instr{Op: op3PrintStrPtr, A: v.Reg, Line: line})
	case t3Nil:
		fn.emit(ir3Instr{Op: op3PrintStr, Sym: "空", Line: line})
	case t3ListInt, t3ListBool, t3ListStr:
		fn.emit(ir3Instr{Op: op3PrintList, A: v.Reg, Imm: ir3ListTag(v.Typ), Line: line})
	default:
		ir3Err(line, "3.0 自研后端第一阶段不能打印「%s」类型的值", v.Typ)
	}
}

type ir3Val struct {
	Reg int
	Typ ir3Type
}

func (c *ir3Compiler) setGlobalType(name string, t ir3Type, line int) {
	if idx, ok := c.mod.GlobalIx[name]; ok {
		if c.mod.Globals[idx].Typ != t {
			ir3Err(line, "全局变量「%s」原来是「%s」，现在赋成了「%s」（3.0 第一阶段变量类型固定）", name, c.mod.Globals[idx].Typ, t)
		}
		return
	}
	idx := len(c.mod.Globals)
	c.mod.Globals = append(c.mod.Globals, ir3Global{Name: name, Typ: t})
	c.mod.GlobalIx[name] = idx
	c.globalName[name] = idx
}

// storeLoopVar 绑定「遍历」循环变量：顶层仍是全局变量；函数内是新的局部变量（可遮蔽同名全局）。
func (c *ir3Compiler) storeLoopVar(fn *ir3Func, name string, reg int, typ ir3Type, line int) {
	if fn.IsMain {
		c.storeVar(fn, name, reg, typ, false, line)
		return
	}
	if slot, ok := fn.Locals[name]; ok {
		if fn.Consts[name] {
			ir3Err(line, "常量「%s」不能重新赋值", name)
		}
		if fn.LocalTypes[slot] != typ {
			ir3Err(line, "循环变量「%s」原来是「%s」，现在遍历得到「%s」", name, fn.LocalTypes[slot], typ)
		}
		fn.emit(ir3Instr{Op: op3StoreLocal, A: slot, B: reg, Line: line})
		return
	}
	slot := fn.newLocal(name, typ)
	fn.emit(ir3Instr{Op: op3StoreLocal, A: slot, B: reg, Line: line})
}

func (c *ir3Compiler) storeVar(fn *ir3Func, name string, reg int, typ ir3Type, isConst bool, line int) {
	if typ == t3Unknown || typ == t3Void {
		ir3Err(line, "变量「%s」的值类型无法确定（3.0 第一阶段需要整数、文字或真假）", name)
	}
	if fn.IsMain {
		if _, existed := c.mod.GlobalIx[name]; existed && !isConst && c.mod.GlobalConsts[name] {
			ir3Err(line, "常量「%s」不能重新赋值", name)
		}
		c.setGlobalType(name, typ, line)
		if isConst {
			if c.mod.GlobalConsts[name] {
				// 同一个常量名重复用「常量」绑定也按重新赋值处理。
				ir3Err(line, "常量「%s」不能重新赋值", name)
			}
			c.mod.GlobalConsts[name] = true
		}
		fn.emit(ir3Instr{Op: op3StoreGlobal, A: reg, Sym: name, Line: line})
		return
	}
	// 函数内「常量」按解释器语义绑定在当前函数作用域（defineConst），可遮蔽同名全局。
	if isConst {
		if _, exists := fn.Locals[name]; exists {
			ir3Err(line, "常量「%s」不能重新赋值", name)
		}
		slot := fn.newLocal(name, typ)
		fn.Consts[name] = true
		fn.emit(ir3Instr{Op: op3StoreLocal, A: slot, B: reg, Line: line})
		return
	}
	if slot, ok := fn.Locals[name]; ok {
		if fn.Consts[name] {
			ir3Err(line, "常量「%s」不能重新赋值", name)
		}
		if fn.LocalTypes[slot] != typ {
			ir3Err(line, "局部变量「%s」原来是「%s」，现在赋成了「%s」（3.0 第一阶段变量类型固定）", name, fn.LocalTypes[slot], typ)
		}
		fn.emit(ir3Instr{Op: op3StoreLocal, A: slot, B: reg, Line: line})
		return
	}
	if idx, ok := c.mod.GlobalIx[name]; ok {
		if c.mod.GlobalConsts[name] {
			ir3Err(line, "常量「%s」不能重新赋值", name)
		}
		if c.mod.Globals[idx].Typ != typ {
			ir3Err(line, "全局变量「%s」原来是「%s」，现在赋成了「%s」", name, c.mod.Globals[idx].Typ, typ)
		}
		fn.emit(ir3Instr{Op: op3StoreGlobal, A: reg, Sym: name, Line: line})
		return
	}
	slot := fn.newLocal(name, typ)
	fn.emit(ir3Instr{Op: op3StoreLocal, A: slot, B: reg, Line: line})
}

func (c *ir3Compiler) loadVar(fn *ir3Func, name string, line int) ir3Val {
	if !fn.IsMain {
		if slot, ok := fn.Locals[name]; ok {
			r := fn.newReg(fn.LocalTypes[slot])
			fn.emit(ir3Instr{Op: op3LoadLocal, Dst: r, A: slot, Line: line})
			return ir3Val{Reg: r, Typ: fn.LocalTypes[slot]}
		}
	}
	if idx, ok := c.mod.GlobalIx[name]; ok {
		typ := c.mod.Globals[idx].Typ
		r := fn.newReg(typ)
		fn.emit(ir3Instr{Op: op3LoadGlobal, Dst: r, Sym: name, Line: line})
		return ir3Val{Reg: r, Typ: typ}
	}
	ir3Err(line, "没有定义过「%s」这个变量（3.0 自研后端第一阶段）", name)
	return ir3Val{}
}

func (c *ir3Compiler) lowerExpr(fn *ir3Func, e Expr) ir3Val {
	switch x := e.(type) {
	case *Literal:
		switch v := x.Val.(type) {
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
				ir3Err(x.Line, "3.0 自研后端第一阶段只支持整数运算，暂不支持小数「%s」", fmtNum(v))
			}
			if v < -9007199254740992 || v > 9007199254740992 {
				ir3Err(x.Line, "3.0 第一阶段整数字面量需在 ±2^53 安全整数范围内")
			}
			r := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Const, Dst: r, Imm: int64(v), Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}
		case string:
			r := fn.newReg(t3Str)
			fn.emit(ir3Instr{Op: op3ConstStr, Dst: r, Sym: v, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Str}
		case bool:
			r := fn.newReg(t3Bool)
			imm := int64(0)
			if v {
				imm = 1
			}
			fn.emit(ir3Instr{Op: op3Const, Dst: r, Imm: imm, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Bool}
		case nil:
			r := fn.newReg(t3Nil)
			fn.emit(ir3Instr{Op: op3Const, Dst: r, Imm: 0, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Nil}
		}
		ir3Err(x.Line, "3.0 自研后端第一阶段不支持这种字面量")
	case *Var:
		return c.loadVar(fn, x.Name, x.Line)
	case *BinOp:
		return c.lowerBinOp(fn, x)
	case *UnaryOp:
		v := c.lowerExpr(fn, x.X)
		switch x.Op {
		case "+":
			if v.Typ != t3Int {
				ir3Err(x.Line, "一元「+」只支持整数")
			}
			return v
		case "-":
			if v.Typ != t3Int {
				ir3Err(x.Line, "一元「-」只支持整数")
			}
			r := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Neg, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}
		case "!":
			if v.Typ != t3Int && v.Typ != t3Bool && v.Typ != t3Str {
				ir3Err(x.Line, "「非」不能用于「%s」类型", v.Typ)
			}
			r := fn.newReg(t3Bool)
			fn.emit(ir3Instr{Op: op3Not, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Bool}
		case "~":
			if v.Typ != t3Int {
				ir3Err(x.Line, "「~」只能用在整数前面（这里是「%s」）", v.Typ)
			}
			r := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3BitNot, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}
		}
		ir3Err(x.Line, "3.0 自研后端第一阶段暂不支持一元运算「%s」", x.Op)
	case *CallExpr:
		return c.lowerCall(fn, x)
	case *InterpStr:
		return c.lowerInterpStr(fn, x)
	case *ListLit:
		return c.lowerListLit(fn, x, t3Unknown)
	case *IndexExpr:
		return c.lowerIndexExpr(fn, x)
	case *DictLit, *SliceExpr, *MemberExpr, *NewExpr, *LambdaExpr, *ListComp, *DictComp:
		ir3Err(exprLine3(e), "3.0 自研后端第一阶段暂不支持这种表达式（%s）", exprName3(e))
	default:
		ir3Err(exprLine3(e), "3.0 自研后端第一阶段暂不支持这种表达式（%T）", e)
	}
	return ir3Val{}
}

func exprLine3(e Expr) int {
	switch x := e.(type) {
	case *ListLit:
		return x.Line
	case *DictLit:
		return x.Line
	case *IndexExpr:
		return x.Line
	case *SliceExpr:
		return x.Line
	case *MemberExpr:
		return x.Line
	case *NewExpr:
		return x.Line
	case *LambdaExpr:
		return x.Line
	case *ListComp:
		return x.Line
	case *DictComp:
		return x.Line
	}
	return 0
}

func exprName3(e Expr) string {
	switch e.(type) {
	case *ListLit, *ListComp:
		return "列表"
	case *DictLit, *DictComp:
		return "字典"
	case *IndexExpr, *SliceExpr:
		return "下标/切片"
	case *MemberExpr:
		return "属性/成员"
	case *NewExpr:
		return "新建对象"
	case *LambdaExpr:
		return "匿名函数"
	}
	return "?"
}

func exprLine(e Expr) int {
	switch x := e.(type) {
	case *Literal:
		return x.Line
	case *InterpStr:
		return x.Line
	case *Var:
		return x.Line
	case *BinOp:
		return x.Line
	case *UnaryOp:
		return x.Line
	case *CallExpr:
		return x.Line
	}
	return exprLine3(e)
}

// Line 兼容：IfArm 条件表达式行号直接用 exprLine。
func ir3ExprLine(e Expr) int { return exprLine(e) }

func (c *ir3Compiler) lowerBinOp(fn *ir3Func, x *BinOp) ir3Val {
	// 逻辑运算短路。
	if x.Op == "&&" || x.Op == "||" {
		l := c.lowerExpr(fn, x.L)
		if l.Typ != t3Bool && l.Typ != t3Int && l.Typ != t3Str {
			ir3Err(x.Line, "「%s」左边必须是真假、整数或文字", x.Op)
		}
		res := fn.newReg(t3Bool)
		endLbl := fn.newLabel()
		shortLbl := fn.newLabel()
		if x.Op == "&&" {
			fn.emit(ir3Instr{Op: op3JumpIfZero, A: l.Reg, Label: shortLbl, Line: x.Line})
			r := c.lowerExpr(fn, x.R)
			if r.Typ != t3Bool && r.Typ != t3Int && r.Typ != t3Str {
				ir3Err(x.Line, "「&&」右边必须是真假、整数或文字")
			}
			fn.emit(ir3Instr{Op: op3ToBool, Dst: res, A: r.Reg, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Jump, Label: endLbl, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Label, Label: shortLbl, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Const, Dst: res, Imm: 0, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
		} else {
			fn.emit(ir3Instr{Op: op3JumpIfNotZero, A: l.Reg, Label: shortLbl, Line: x.Line})
			r := c.lowerExpr(fn, x.R)
			if r.Typ != t3Bool && r.Typ != t3Int && r.Typ != t3Str {
				ir3Err(x.Line, "「||」右边必须是真假、整数或文字")
			}
			fn.emit(ir3Instr{Op: op3ToBool, Dst: res, A: r.Reg, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Jump, Label: endLbl, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Label, Label: shortLbl, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Const, Dst: res, Imm: 1, Line: x.Line})
			fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
		}
		return ir3Val{Reg: res, Typ: t3Bool}
	}

	l := c.lowerExpr(fn, x.L)
	r := c.lowerExpr(fn, x.R)

	switch x.Op {
	case "+", "-", "*", "//", "%":
		if x.Op == "+" && l.Typ == t3Str && r.Typ == t3Str {
			c.mod.UsesHeap = true
			dst := fn.newReg(t3Str)
			fn.emit(ir3Instr{Op: op3StrConcat, Dst: dst, A: l.Reg, B: r.Reg, Line: x.Line})
			return ir3Val{Reg: dst, Typ: t3Str}
		}
		if l.Typ != t3Int || r.Typ != t3Int {
			ir3Err(x.Line, "「%s」两边必须是整数（这里左边是 %s，右边是 %s）", x.Op, l.Typ, r.Typ)
		}
		op := op3Add
		switch x.Op {
		case "-":
			op = op3Sub
		case "*":
			op = op3Mul
		case "//":
			op = op3DivFloor
		case "%":
			op = op3Mod
		}
		dst := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op, Dst: dst, A: l.Reg, B: r.Reg, Line: x.Line})
		return ir3Val{Reg: dst, Typ: t3Int}
	case "/":
		ir3Err(x.Line, "3.0 第一阶段暂不支持小数除法「/」；整数请用「//」或「%%」")
	case "**":
		ir3Err(x.Line, "3.0 第一阶段暂不支持幂运算「**」")
	case "&", "|", "^", "<<", ">>":
		if l.Typ != t3Int || r.Typ != t3Int {
			ir3Err(x.Line, "「%s」两边必须是整数（这里左边是 %s，右边是 %s）", x.Op, l.Typ, r.Typ)
		}
		op := op3BitAnd
		switch x.Op {
		case "|":
			op = op3BitOr
		case "^":
			op = op3BitXor
		case "<<":
			op = op3Shl
		case ">>":
			op = op3Shr
		}
		dst := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op, Dst: dst, A: l.Reg, B: r.Reg, Line: x.Line})
		return ir3Val{Reg: dst, Typ: t3Int}
	case "==", "!=", "<", "<=", ">", ">=":
		if l.Typ == t3Str || r.Typ == t3Str {
			if l.Typ != t3Str || r.Typ != t3Str {
				ir3Err(x.Line, "比较「%s」两边类型不同：%s 和 %s", x.Op, l.Typ, r.Typ)
			}
			cmpVal := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3StrCmp, Dst: cmpVal, A: l.Reg, B: r.Reg, Line: x.Line})
			zero := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Const, Dst: zero, Imm: 0, Line: x.Line})
			op := op3Eq
			switch x.Op {
			case "!=":
				op = op3Ne
			case "<":
				op = op3Lt
			case "<=":
				op = op3Le
			case ">":
				op = op3Gt
			case ">=":
				op = op3Ge
			}
			dst := fn.newReg(t3Bool)
			fn.emit(ir3Instr{Op: op, Dst: dst, A: cmpVal, B: zero, Line: x.Line})
			return ir3Val{Reg: dst, Typ: t3Bool}
		}
		if ir3IsList(l.Typ) || ir3IsList(r.Typ) {
			if (x.Op == "==" || x.Op == "!=") && l.Typ == r.Typ && ir3IsList(l.Typ) {
				eq := fn.newReg(t3Bool)
				fn.emit(ir3Instr{Op: op3ListEq, Dst: eq, A: l.Reg, B: r.Reg, Imm: ir3ListTag(l.Typ), Line: x.Line})
				if x.Op == "==" {
					return ir3Val{Reg: eq, Typ: t3Bool}
				}
				ne := fn.newReg(t3Bool)
				fn.emit(ir3Instr{Op: op3Not, Dst: ne, A: eq, Line: x.Line})
				return ir3Val{Reg: ne, Typ: t3Bool}
			}
			ir3Err(x.Line, "比较「%s」暂不支持列表类型（%s 和 %s）", x.Op, l.Typ, r.Typ)
		}
		if l.Typ == t3Nil || r.Typ == t3Nil {
			if x.Op != "==" && x.Op != "!=" {
				ir3Err(x.Line, "「空」只能比较相等/不等")
			}
		} else if l.Typ != r.Typ {
			ir3Err(x.Line, "比较「%s」两边类型不同：%s 和 %s", x.Op, l.Typ, r.Typ)
		}
		if l.Typ == t3Bool && r.Typ == t3Bool {
			// 真假按 0/1 比较，顺序比较也按 0<1。
		}
		op := op3Eq
		switch x.Op {
		case "!=":
			op = op3Ne
		case "<":
			op = op3Lt
		case "<=":
			op = op3Le
		case ">":
			op = op3Gt
		case ">=":
			op = op3Ge
		}
		dst := fn.newReg(t3Bool)
		fn.emit(ir3Instr{Op: op, Dst: dst, A: l.Reg, B: r.Reg, Line: x.Line})
		return ir3Val{Reg: dst, Typ: t3Bool}
	}
	ir3Err(x.Line, "3.0 自研后端第一阶段暂不支持运算符「%s」", x.Op)
	return ir3Val{}
}

func (c *ir3Compiler) lowerCall(fn *ir3Func, x *CallExpr) ir3Val {
	name := ""
	if v, ok := x.Fn.(*Var); ok {
		name = v.Name
	} else {
		ir3Err(x.Line, "3.0 自研后端第一阶段只支持直接按名字调用函数")
	}
	if sig, ok := c.sigs[name]; ok {
		if len(x.Args) > 6 {
			ir3Err(x.Line, "调用函数「%s」参数超过 6 个，3.0 第一阶段暂不支持", name)
		}
		if len(x.Args) != len(sig.ParamTypes) {
			ir3Err(x.Line, "函数「%s」需要 %d 个参数，却给了 %d 个（3.0 第一阶段不支持默认参数）", name, len(sig.ParamTypes), len(x.Args))
		}
		args := make([]int, len(x.Args))
		for i, a := range x.Args {
			want := sig.ParamTypes[i]
			v := c.lowerExprExpected(fn, a, want)
			if v.Typ != want {
				ir3Err(x.Line, "调用函数「%s」第 %d 个参数「%s」要求「%s」，给的是「%s」", name, i+1, sig.ParamNames[i], want, v.Typ)
			}
			args[i] = v.Reg
		}
		dst := -1
		if sig.Ret != t3Void {
			dst = fn.newReg(sig.Ret)
		}
		fn.emit(ir3Instr{Op: op3Call, Dst: dst, Args: args, Func: name, Line: x.Line})
		return ir3Val{Reg: dst, Typ: sig.Ret}
	}
	if v, ok := c.lowerBuiltinCall(fn, name, x); ok {
		return v
	}
	ir3Err(x.Line, "没有定义过「%s」这个函数（3.0 第一阶段可用的内置函数：长度、转文、转数、绝对、取整、类型、字符、编码、附加、插入、删除、切片、移出、范围、求和、最大、最小、包含、查找、反转、排序）", name)
	return ir3Val{}
}

func (c *ir3Compiler) lowerExprExpected(fn *ir3Func, e Expr, want ir3Type) ir3Val {
	if ll, ok := e.(*ListLit); ok && len(ll.Items) == 0 && ir3IsList(want) {
		return c.lowerListLit(fn, ll, want)
	}
	return c.lowerExpr(fn, e)
}

func (c *ir3Compiler) lowerInterpStr(fn *ir3Func, x *InterpStr) ir3Val {
	if len(x.Parts) == 0 {
		r := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3ConstStr, Dst: r, Sym: "", Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Str}
	}
	var acc ir3Val
	has := false
	for _, part := range x.Parts {
		var sv ir3Val
		if part.E != nil {
			v := c.lowerExpr(fn, part.E)
			sv = c.valueToStr(fn, v, x.Line)
		} else {
			r := fn.newReg(t3Str)
			fn.emit(ir3Instr{Op: op3ConstStr, Dst: r, Sym: part.Lit, Line: x.Line})
			sv = ir3Val{Reg: r, Typ: t3Str}
		}
		if !has {
			acc = sv
			has = true
			continue
		}
		c.mod.UsesHeap = true
		dst := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3StrConcat, Dst: dst, A: acc.Reg, B: sv.Reg, Line: x.Line})
		acc = ir3Val{Reg: dst, Typ: t3Str}
	}
	return acc
}

func (c *ir3Compiler) valueToStr(fn *ir3Func, v ir3Val, line int) ir3Val {
	switch v.Typ {
	case t3Str:
		return v
	case t3Int:
		c.mod.UsesHeap = true
		dst := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3IntToStr, Dst: dst, A: v.Reg, Line: line})
		return ir3Val{Reg: dst, Typ: t3Str}
	case t3Bool:
		c.mod.UsesHeap = true
		dst := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3BoolToStr, Dst: dst, A: v.Reg, Line: line})
		return ir3Val{Reg: dst, Typ: t3Str}
	case t3Nil:
		dst := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3ConstStr, Dst: dst, Sym: "空", Line: line})
		return ir3Val{Reg: dst, Typ: t3Str}
	}
	ir3Err(line, "3.0 第一阶段暂不支持把「%s」转成文字", v.Typ)
	return ir3Val{}
}

func (c *ir3Compiler) lowerListLit(fn *ir3Func, x *ListLit, expected ir3Type) ir3Val {
	if len(x.Items) == 0 {
		lt := expected
		if !ir3IsList(lt) {
			lt = t3ListInt
		}
		c.mod.UsesHeap = true
		r := fn.newReg(lt)
		fn.emit(ir3Instr{Op: op3NewList, Dst: r, Imm: 0, Line: x.Line})
		return ir3Val{Reg: r, Typ: lt}
	}
	first := c.lowerExpr(fn, x.Items[0])
	et := first.Typ
	if et != t3Int && et != t3Bool && et != t3Str {
		ir3Err(x.Line, "3.0 第一阶段列表元素只支持 整数/文字/真假（这里是「%s」）", et)
	}
	lt := ir3MakeListType(et)
	if expected != t3Unknown && expected != lt {
		ir3Err(x.Line, "列表元素类型和期望的「%s」不一致（实际是「%s」）", expected, lt)
	}
	c.mod.UsesHeap = true
	r := fn.newReg(lt)
	fn.emit(ir3Instr{Op: op3NewList, Dst: r, Imm: int64(len(x.Items)), Line: x.Line})
	fn.emit(ir3Instr{Op: op3ListAppend, A: r, B: first.Reg, Line: x.Line})
	for i := 1; i < len(x.Items); i++ {
		v := c.lowerExpr(fn, x.Items[i])
		if v.Typ != et {
			ir3Err(x.Line, "列表元素类型必须一致：第 1 个是「%s」，第 %d 个是「%s」（3.0 第一阶段列表要求同类型元素）", et, i+1, v.Typ)
		}
		fn.emit(ir3Instr{Op: op3ListAppend, A: r, B: v.Reg, Line: x.Line})
	}
	return ir3Val{Reg: r, Typ: lt}
}

func (c *ir3Compiler) lowerIndexExpr(fn *ir3Func, x *IndexExpr) ir3Val {
	obj := c.lowerExpr(fn, x.Obj)
	if obj.Typ == t3Str {
		idx := c.lowerExpr(fn, x.Idx)
		if idx.Typ != t3Int {
			ir3Err(x.Line, "文字下标必须是整数（这里是「%s」）", idx.Typ)
		}
		c.mod.UsesHeap = true
		dst := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3StrIndex, Dst: dst, A: obj.Reg, B: idx.Reg, Line: x.Line})
		return ir3Val{Reg: dst, Typ: t3Str}
	}
	if !ir3IsList(obj.Typ) {
		ir3Err(x.Line, "3.0 第一阶段下标运算暂只支持列表或文字（这里的对象是「%s」）", obj.Typ)
	}
	idx := c.lowerExpr(fn, x.Idx)
	if idx.Typ != t3Int {
		ir3Err(x.Line, "列表下标必须是整数（这里是「%s」）", idx.Typ)
	}
	et := ir3ListElem(obj.Typ)
	dst := fn.newReg(et)
	fn.emit(ir3Instr{Op: op3ListGet, Dst: dst, A: obj.Reg, B: idx.Reg, Line: x.Line})
	return ir3Val{Reg: dst, Typ: et}
}

func (c *ir3Compiler) lowerIndexAssign(fn *ir3Func, x *IndexAssignStmt) {
	obj := c.lowerExpr(fn, x.Obj)
	if !ir3IsList(obj.Typ) {
		ir3Err(x.Line, "3.0 第一阶段下标赋值暂只支持列表（这里的对象是「%s」）", obj.Typ)
	}
	idx := c.lowerExpr(fn, x.Idx)
	if idx.Typ != t3Int {
		ir3Err(x.Line, "列表下标必须是整数（这里是「%s」）", idx.Typ)
	}
	et := ir3ListElem(obj.Typ)
	val := c.lowerExprExpected(fn, x.Val, et)
	if val.Typ != et {
		ir3Err(x.Line, "列表元素类型是「%s」，赋值表达式却是「%s」", et, val.Typ)
	}
	fn.emit(ir3Instr{Op: op3ListSet, A: obj.Reg, B: idx.Reg, C: val.Reg, Line: x.Line})
}

func (c *ir3Compiler) lowerForIn(fn *ir3Func, x *ForInStmt) {
	iter := c.lowerExpr(fn, x.Iter)
	isStrIter := iter.Typ == t3Str
	if !isStrIter && !ir3IsList(iter.Typ) {
		ir3Err(x.Line, "3.0 第一阶段「遍历 ... 在 ...」暂只支持列表或文字（这里是「%s」）", iter.Typ)
	}
	et := t3Str
	if !isStrIter {
		et = ir3ListElem(iter.Typ)
	}
	hidden := fmt.Sprintf("$forin3_%d", len(fn.LocalTypes))
	idxSlot := fn.newLocal(hidden, t3Int)
	zero := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Const, Dst: zero, Imm: 0, Line: x.Line})
	fn.emit(ir3Instr{Op: op3StoreLocal, A: idxSlot, B: zero, Line: x.Line})
	condLbl := fn.newLabel()
	stepLbl := fn.newLabel()
	endLbl := fn.newLabel()
	fn.emit(ir3Instr{Op: op3Label, Label: condLbl, Line: x.Line})
	idx := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3LoadLocal, Dst: idx, A: idxSlot, Line: x.Line})
	lenReg := fn.newReg(t3Int)
	if isStrIter {
		fn.emit(ir3Instr{Op: op3StrLen, Dst: lenReg, A: iter.Reg, Line: x.Line})
	} else {
		fn.emit(ir3Instr{Op: op3ListLen, Dst: lenReg, A: iter.Reg, Line: x.Line})
	}
	cmpReg := fn.newReg(t3Bool)
	fn.emit(ir3Instr{Op: op3Lt, Dst: cmpReg, A: idx, B: lenReg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3JumpIfZero, A: cmpReg, Label: endLbl, Line: x.Line})
	elem := fn.newReg(et)
	if isStrIter {
		fn.emit(ir3Instr{Op: op3StrIndex, Dst: elem, A: iter.Reg, B: idx, Line: x.Line})
	} else {
		fn.emit(ir3Instr{Op: op3ListGet, Dst: elem, A: iter.Reg, B: idx, Line: x.Line})
	}
	c.storeLoopVar(fn, x.Name, elem, et, x.Line)
	c.loopStack = append(c.loopStack, ir3Loop{Break: endLbl, Continue: stepLbl, Line: x.Line})
	c.lowerBlock(fn, x.Body)
	c.loopStack = c.loopStack[:len(c.loopStack)-1]
	fn.emit(ir3Instr{Op: op3Label, Label: stepLbl, Line: x.Line})
	idx2 := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3LoadLocal, Dst: idx2, A: idxSlot, Line: x.Line})
	one := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Const, Dst: one, Imm: 1, Line: x.Line})
	next := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Add, Dst: next, A: idx2, B: one, Line: x.Line})
	fn.emit(ir3Instr{Op: op3StoreLocal, A: idxSlot, B: next, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Jump, Label: condLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
}

func (c *ir3Compiler) lowerBuiltinCall(fn *ir3Func, name string, x *CallExpr) (ir3Val, bool) {
	needArgs := func(min, max int) {
		n := len(x.Args)
		if n < min || n > max {
			if min == max {
				ir3Err(x.Line, "内置函数「%s」需要 %d 个参数，却给了 %d 个", name, min, n)
			}
			ir3Err(x.Line, "内置函数「%s」需要 %d 到 %d 个参数，却给了 %d 个", name, min, max, n)
		}
	}
	switch name {
	case "长度":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		r := fn.newReg(t3Int)
		if v.Typ == t3Str {
			fn.emit(ir3Instr{Op: op3StrLen, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}, true
		}
		if ir3IsList(v.Typ) {
			fn.emit(ir3Instr{Op: op3ListLen, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}, true
		}
		ir3Err(x.Line, "「长度」只能量列表或文字（这里是「%s」）", v.Typ)
	case "转文":
		needArgs(1, 1)
		return c.valueToStr(fn, c.lowerExpr(fn, x.Args[0]), x.Line), true
	case "转数":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		if v.Typ == t3Int {
			return v, true
		}
		if v.Typ == t3Bool {
			zero := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Const, Dst: zero, Imm: 0, Line: x.Line})
			r := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Add, Dst: r, A: v.Reg, B: zero, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}, true
		}
		if v.Typ == t3Str {
			r := fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3StrToInt, Dst: r, A: v.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Int}, true
		}
		ir3Err(x.Line, "「转数」暂只支持整数、真假与整数字串（这里是「%s」）", v.Typ)
	case "绝对":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		if v.Typ != t3Int {
			ir3Err(x.Line, "「绝对」的参数必须是整数（这里是「%s」）", v.Typ)
		}
		r := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op3Abs, Dst: r, A: v.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Int}, true
	case "取整":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		if v.Typ != t3Int {
			ir3Err(x.Line, "「取整」暂只支持整数（这里是「%s」）", v.Typ)
		}
		return v, true
	case "类型":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		name := ""
		switch v.Typ {
		case t3Int:
			name = "数"
		case t3Bool:
			name = "真假"
		case t3Str:
			name = "文"
		case t3Nil:
			name = "空"
		case t3ListInt, t3ListBool, t3ListStr:
			name = "列"
		default:
			name = "未知"
		}
		r := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3ConstStr, Dst: r, Sym: name, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Str}, true
	case "附加":
		needArgs(2, 2)
		l := c.lowerExpr(fn, x.Args[0])
		if !ir3IsList(l.Typ) {
			ir3Err(x.Line, "「附加」的第一个参数必须是列表（这里是「%s」）", l.Typ)
		}
		et := ir3ListElem(l.Typ)
		v := c.lowerExprExpected(fn, x.Args[1], et)
		if v.Typ != et {
			ir3Err(x.Line, "「附加」的列表元素类型是「%s」，给的值却是「%s」", et, v.Typ)
		}
		c.mod.UsesHeap = true
		fn.emit(ir3Instr{Op: op3ListAppend, A: l.Reg, B: v.Reg, Line: x.Line})
		return l, true
	case "插入":
		needArgs(3, 3)
		l := c.lowerExpr(fn, x.Args[0])
		if !ir3IsList(l.Typ) {
			ir3Err(x.Line, "「插入」的第一个参数必须是列表（这里是「%s」）", l.Typ)
		}
		idx := c.lowerExpr(fn, x.Args[1])
		if idx.Typ != t3Int {
			ir3Err(x.Line, "「插入」的位置必须是整数（这里是「%s」）", idx.Typ)
		}
		et := ir3ListElem(l.Typ)
		v := c.lowerExprExpected(fn, x.Args[2], et)
		if v.Typ != et {
			ir3Err(x.Line, "「插入」的列表元素类型是「%s」，给的值却是「%s」", et, v.Typ)
		}
		c.mod.UsesHeap = true
		r := fn.newReg(l.Typ)
		fn.emit(ir3Instr{Op: op3ListInsert, Dst: r, A: l.Reg, B: idx.Reg, C: v.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: l.Typ}, true
	case "删除":
		needArgs(1, 2)
		l := c.lowerExpr(fn, x.Args[0])
		if !ir3IsList(l.Typ) {
			ir3Err(x.Line, "「删除」的参数必须是列表（这里是「%s」）", l.Typ)
		}
		hasIdx := int64(0)
		var idxReg int
		if len(x.Args) == 2 {
			idx := c.lowerExpr(fn, x.Args[1])
			if idx.Typ != t3Int {
				ir3Err(x.Line, "「删除」的位置必须是整数（这里是「%s」）", idx.Typ)
			}
			idxReg = idx.Reg
			hasIdx = 1
		} else {
			idxReg = fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Const, Dst: idxReg, Imm: -1, Line: x.Line})
		}
		c.mod.UsesHeap = true
		r := fn.newReg(l.Typ)
		fn.emit(ir3Instr{Op: op3ListDelete, Dst: r, A: l.Reg, B: idxReg, Imm: hasIdx, Line: x.Line})
		return ir3Val{Reg: r, Typ: l.Typ}, true
	case "切片":
		needArgs(2, 3)
		l := c.lowerExpr(fn, x.Args[0])
		if !ir3IsList(l.Typ) && l.Typ != t3Str {
			ir3Err(x.Line, "「切片」只能用在列表或文字上（这里是「%s」）", l.Typ)
		}
		start := c.lowerExpr(fn, x.Args[1])
		if start.Typ != t3Int {
			ir3Err(x.Line, "「切片」的起点必须是整数（这里是「%s」）", start.Typ)
		}
		hasStop := int64(0)
		var stopReg int
		if len(x.Args) == 3 {
			stop := c.lowerExpr(fn, x.Args[2])
			if stop.Typ != t3Int {
				ir3Err(x.Line, "「切片」的终点必须是整数（这里是「%s」）", stop.Typ)
			}
			stopReg = stop.Reg
			hasStop = 1
		} else {
			stopReg = fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3Const, Dst: stopReg, Imm: 0, Line: x.Line})
		}
		c.mod.UsesHeap = true
		r := fn.newReg(l.Typ)
		if l.Typ == t3Str {
			fn.emit(ir3Instr{Op: op3StrSlice, Dst: r, A: l.Reg, B: start.Reg, C: stopReg, Imm: hasStop, Line: x.Line})
		} else {
			fn.emit(ir3Instr{Op: op3ListSlice, Dst: r, A: l.Reg, B: start.Reg, C: stopReg, Imm: hasStop, Line: x.Line})
		}
		return ir3Val{Reg: r, Typ: l.Typ}, true
	case "移出":
		needArgs(1, 1)
		l := c.lowerExpr(fn, x.Args[0])
		if !ir3IsList(l.Typ) {
			ir3Err(x.Line, "「移出」的参数必须是列表（这里是「%s」）", l.Typ)
		}
		c.mod.UsesHeap = true
		r := fn.newReg(ir3ListElem(l.Typ))
		fn.emit(ir3Instr{Op: op3ListPop, Dst: r, A: l.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: ir3ListElem(l.Typ)}, true
	case "求和":
		needArgs(1, 1)
		l := c.lowerExpr(fn, x.Args[0])
		if l.Typ != t3ListInt {
			ir3Err(x.Line, "「求和」需要一个整数列表（这里是「%s」）", l.Typ)
		}
		r := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op3ListSum, Dst: r, A: l.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Int}, true
	case "最大", "最小":
		needArgs(1, 1)
		l := c.lowerExpr(fn, x.Args[0])
		if l.Typ != t3ListInt {
			ir3Err(x.Line, "「%s」需要一个整数列表（这里是「%s」）", name, l.Typ)
		}
		r := fn.newReg(t3Int)
		op := op3ListMax
		if name == "最小" {
			op = op3ListMin
		}
		fn.emit(ir3Instr{Op: op, Dst: r, A: l.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Int}, true
	case "字符":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		if v.Typ != t3Int {
			ir3Err(x.Line, "「字符」的参数必须是整数（这里是「%s」）", v.Typ)
		}
		c.mod.UsesHeap = true
		r := fn.newReg(t3Str)
		fn.emit(ir3Instr{Op: op3Chr, Dst: r, A: v.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Str}, true
	case "编码":
		needArgs(1, 1)
		v := c.lowerExpr(fn, x.Args[0])
		if v.Typ != t3Str {
			ir3Err(x.Line, "「编码」的参数必须是文字（这里是「%s」）", v.Typ)
		}
		c.mod.UsesHeap = true
		r := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op3Ord, Dst: r, A: v.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: t3Int}, true
	case "包含", "查找":
		needArgs(2, 2)
		l := c.lowerExpr(fn, x.Args[0])
		var idx int
		if l.Typ == t3Str {
			v := c.lowerExpr(fn, x.Args[1])
			if v.Typ != t3Str {
				ir3Err(x.Line, "在文字里「%s」时，要找的也必须是文字（这里是「%s」）", name, v.Typ)
			}
			c.mod.UsesHeap = true
			idx = fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3StrFind, Dst: idx, A: l.Reg, B: v.Reg, Line: x.Line})
		} else if ir3IsList(l.Typ) {
			et := ir3ListElem(l.Typ)
			v := c.lowerExprExpected(fn, x.Args[1], et)
			if v.Typ != et {
				ir3Err(x.Line, "「%s」的列表元素类型是「%s」，给的值却是「%s」", name, et, v.Typ)
			}
			idx = fn.newReg(t3Int)
			fn.emit(ir3Instr{Op: op3ListFind, Dst: idx, A: l.Reg, B: v.Reg, Imm: ir3ListTag(l.Typ), Line: x.Line})
		} else {
			ir3Err(x.Line, "「%s」只能用在列表或文字上（这里是「%s」）", name, l.Typ)
		}
		if name == "查找" {
			return ir3Val{Reg: idx, Typ: t3Int}, true
		}
		minusOne := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op3Const, Dst: minusOne, Imm: -1, Line: x.Line})
		b := fn.newReg(t3Bool)
		fn.emit(ir3Instr{Op: op3Ne, Dst: b, A: idx, B: minusOne, Line: x.Line})
		return ir3Val{Reg: b, Typ: t3Bool}, true
	case "反转":
		needArgs(1, 1)
		l := c.lowerExpr(fn, x.Args[0])
		if l.Typ == t3Str {
			c.mod.UsesHeap = true
			r := fn.newReg(t3Str)
			fn.emit(ir3Instr{Op: op3StrReverse, Dst: r, A: l.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3Str}, true
		}
		if !ir3IsList(l.Typ) {
			ir3Err(x.Line, "「反转」只能用在列表或文字上（这里是「%s」）", l.Typ)
		}
		r := fn.newReg(l.Typ)
		fn.emit(ir3Instr{Op: op3ListReverse, Dst: r, A: l.Reg, Line: x.Line})
		return ir3Val{Reg: r, Typ: l.Typ}, true
	case "排序":
		needArgs(1, 1)
		l := c.lowerExpr(fn, x.Args[0])
		if l.Typ == t3ListInt {
			r := fn.newReg(t3ListInt)
			fn.emit(ir3Instr{Op: op3ListSort, Dst: r, A: l.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3ListInt}, true
		}
		if l.Typ == t3ListStr {
			r := fn.newReg(t3ListStr)
			fn.emit(ir3Instr{Op: op3ListSortStr, Dst: r, A: l.Reg, Line: x.Line})
			return ir3Val{Reg: r, Typ: t3ListStr}, true
		}
		ir3Err(x.Line, "「排序」只支持整数列表或文字列表（这里是「%s」）", l.Typ)
	case "范围":
		needArgs(1, 3)
		return c.lowerRangeBuiltin(fn, x), true
	}
	return ir3Val{}, false
}

func (c *ir3Compiler) lowerRangeBuiltin(fn *ir3Func, x *CallExpr) ir3Val {
	var startVal, stopVal ir3Val
	if len(x.Args) == 1 {
		r := fn.newReg(t3Int)
		fn.emit(ir3Instr{Op: op3Const, Dst: r, Imm: 0, Line: x.Line})
		startVal = ir3Val{Reg: r, Typ: t3Int}
		stopVal = c.lowerExpr(fn, x.Args[0])
	} else {
		startVal = c.lowerExpr(fn, x.Args[0])
		stopVal = c.lowerExpr(fn, x.Args[1])
	}
	if startVal.Typ != t3Int || stopVal.Typ != t3Int {
		ir3Err(x.Line, "「范围」的起止值必须是整数")
	}
	stepReg := fn.newReg(t3Int)
	if len(x.Args) < 3 {
		fn.emit(ir3Instr{Op: op3Const, Dst: stepReg, Imm: 1, Line: x.Line})
	} else {
		sv := c.lowerExpr(fn, x.Args[2])
		if sv.Typ != t3Int {
			ir3Err(x.Line, "「范围」的步长必须是整数")
		}
		if lit, ok := ir3ConstLiteral(x.Args[2]); ok && lit == 0 {
			ir3Err(x.Line, "「范围」的步长不能是 0")
		}
		stepReg = sv.Reg
		fn.emit(ir3Instr{Op: op3CheckStep, A: stepReg, Line: x.Line})
	}
	c.mod.UsesHeap = true
	listReg := fn.newReg(t3ListInt)
	fn.emit(ir3Instr{Op: op3NewList, Dst: listReg, Imm: 0, Line: x.Line})
	// 用 startVal.Reg 兼作当前值（只在这里使用），step 为负时从大到小。
	curReg := startVal.Reg
	zero := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Const, Dst: zero, Imm: 0, Line: x.Line})
	posReg := fn.newReg(t3Bool)
	fn.emit(ir3Instr{Op: op3Gt, Dst: posReg, A: stepReg, B: zero, Line: x.Line})
	condLbl := fn.newLabel()
	negLbl := fn.newLabel()
	checkLbl := fn.newLabel()
	stepLbl := fn.newLabel()
	endLbl := fn.newLabel()
	fn.emit(ir3Instr{Op: op3Label, Label: condLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3JumpIfZero, A: posReg, Label: negLbl, Line: x.Line})
	cmpReg := fn.newReg(t3Bool)
	fn.emit(ir3Instr{Op: op3Le, Dst: cmpReg, A: curReg, B: stopVal.Reg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Jump, Label: checkLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: negLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Ge, Dst: cmpReg, A: curReg, B: stopVal.Reg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: checkLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3JumpIfZero, A: cmpReg, Label: endLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3ListAppend, A: listReg, B: curReg, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: stepLbl, Line: x.Line})
	next := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Add, Dst: next, A: curReg, B: stepReg, Line: x.Line})
	// 把 next 写回 curReg：用自身加 0 的方式拷贝（保持虚拟寄存器不变）。
	zero2 := fn.newReg(t3Int)
	fn.emit(ir3Instr{Op: op3Const, Dst: zero2, Imm: 0, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Add, Dst: curReg, A: next, B: zero2, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Jump, Label: condLbl, Line: x.Line})
	fn.emit(ir3Instr{Op: op3Label, Label: endLbl, Line: x.Line})
	return ir3Val{Reg: listReg, Typ: t3ListInt}
}

func ir3TypeExprName(t ir3Type) string {
	if t == t3Unknown {
		return "未知"
	}
	return t.String()
}

// Disasm 输出可读的 IR 文本，用于调试/验收（--原生3 --转储IR）。
func (m *ir3Module) Disasm() string {
	var b strings.Builder
	fmt.Fprintf(&b, "六书 3.0 自研后端 IR v1｜全局槽 %d 个｜函数 %d 个\n", len(m.Globals), len(m.Funcs))
	for i, g := range m.Globals {
		fmt.Fprintf(&b, "全局[%d] %s: %s\n", i, g.Name, g.Typ)
	}
	writeFn := func(f *ir3Func) {
		fmt.Fprintf(&b, "\n函数 %s（参数 %d，局部槽 %d，虚拟寄存器 %d，返回 %s）：\n", f.Name, len(f.Params), len(f.LocalTypes), len(f.VTypes), f.Ret)
		for i, ins := range f.Instrs {
			fmt.Fprintf(&b, "  %3d  %-8s", i, ir3OpNames[ins.Op])
			if ins.Dst >= 0 {
				fmt.Fprintf(&b, " r%d", ins.Dst)
			}
			switch ins.Op {
			case op3Const:
				fmt.Fprintf(&b, " #%d", ins.Imm)
			case op3ConstStr, op3PrintStr:
				fmt.Fprintf(&b, " %q", ins.Sym)
			case op3LoadLocal, op3StoreLocal:
				if ins.Op == op3StoreLocal {
					fmt.Fprintf(&b, " 槽%d r%d", ins.A, ins.B)
				} else {
					fmt.Fprintf(&b, " 槽%d", ins.A)
				}
			case op3LoadGlobal, op3StoreGlobal:
				fmt.Fprintf(&b, " %s", ins.Sym)
			case op3Jump, op3JumpIfZero, op3JumpIfNotZero, op3Label:
				fmt.Fprintf(&b, " L%d", ins.Label)
				if ins.A >= 0 && ins.Op != op3Jump && ins.Op != op3Label {
					fmt.Fprintf(&b, " r%d", ins.A)
				}
			case op3Call:
				fmt.Fprintf(&b, " %s(", ins.Func)
				for j, a := range ins.Args {
					if j > 0 {
						b.WriteString(", ")
					}
					fmt.Fprintf(&b, "r%d", a)
				}
				b.WriteString(")")
			default:
				if ins.A >= 0 && ins.Op != op3PrintNL {
					fmt.Fprintf(&b, " r%d", ins.A)
				}
				if ins.B >= 0 && (ins.Op == op3Add || ins.Op == op3Sub || ins.Op == op3Mul || ins.Op == op3Mod || ins.Op == op3DivFloor || ins.Op == op3Eq || ins.Op == op3Ne || ins.Op == op3Lt || ins.Op == op3Le || ins.Op == op3Gt || ins.Op == op3Ge) {
					fmt.Fprintf(&b, ", r%d", ins.B)
				}
			}
			b.WriteByte('\n')
		}
	}
	writeFn(m.Main)
	for _, f := range m.Funcs {
		writeFn(f)
	}
	return b.String()
}
