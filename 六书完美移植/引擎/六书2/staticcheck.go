package main

// ============================================================
// 六书 2.15 --静态检查：渐进式静态类型检查器
//
// 设计目标：
//   - 不改变已有动态语义：没有标注的变量/函数仍按运行时动态类型执行；
//   - 对带有类型标注的位置做编译期检查：变量初始化/赋值、函数实参、返回值、
//     固定宽度整数常量范围、类/接口继承关系；
//   - 无法确定的类型按「任意」处理，只报告能够静态确定的不兼容，避免误报；
//   - 固定宽度类型（整数8/16/32/64、无符号8/16/32/64）在运行时由
//     matchesType / llMatchesFixed 做范围校验；变量标注是静态契约，由
//     --静态检查 负责检查（解释器与原生后端不改变求值方式）。
// ============================================================

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

type staticIssue struct {
	Line int
	Msg  string
}

type staticInfo struct {
	Typ    string
	HasNum bool
	Num    float64
}

type staticVar struct {
	Typ      string
	Declared bool // 是否带有显式类型标注（或函数参数类型）：带标注才强制赋值检查
	IsConst  bool
	HasNum   bool
	Num      float64
}

type staticChecker struct {
	funcs       map[string]*FuncDefStmt
	classes     map[string]*ClassDefStmt
	interfaces  map[string]*InterfaceDefStmt
	enums       map[string]*EnumDefStmt
	globalDecls map[string]*staticVar

	envs        []map[string]*staticVar
	returnStack []string
	loopDepth   int

	issues      []staticIssue
	checked     int
	annotations int
}

func newStaticChecker(prog *Block) *staticChecker {
	c := &staticChecker{
		funcs:       map[string]*FuncDefStmt{},
		classes:     map[string]*ClassDefStmt{},
		interfaces:  map[string]*InterfaceDefStmt{},
		enums:       map[string]*EnumDefStmt{},
		globalDecls: map[string]*staticVar{},
	}
	c.collectDefs(prog)
	// 预先登记顶层显式标注/常量，方便函数体引用定义在后面的全局变量。
	for _, st := range prog.Stmts {
		if a, ok := st.(*AssignStmt); ok {
			names := assignNames(a)
			if len(names) == 1 && !a.Destructure {
				if a.Type != "" {
					c.globalDecls[names[0]] = &staticVar{Typ: scNormType(a.Type), Declared: true, IsConst: a.Const}
				} else if a.Const {
					it := c.infer(a.Val)
					c.globalDecls[names[0]] = &staticVar{Typ: scNormType(it.Typ), Declared: false, IsConst: true, HasNum: it.HasNum, Num: it.Num}
				}
			}
		}
	}
	return c
}

func (c *staticChecker) collectDefs(prog *Block) {
	for _, st := range prog.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			c.funcs[x.Name] = x
		case *ClassDefStmt:
			c.classes[x.Name] = x
		case *InterfaceDefStmt:
			c.interfaces[x.Name] = x
		case *EnumDefStmt:
			c.enums[x.Name] = x
		}
	}
}

func (c *staticChecker) issue(line int, format string, args ...any) {
	c.issues = append(c.issues, staticIssue{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (c *staticChecker) curEnv() map[string]*staticVar {
	if len(c.envs) == 0 {
		return map[string]*staticVar{}
	}
	return c.envs[len(c.envs)-1]
}

func (c *staticChecker) lookup(name string) *staticVar {
	for i := len(c.envs) - 1; i >= 0; i-- {
		if v, ok := c.envs[i][name]; ok {
			return v
		}
	}
	// 函数体里可以看见顶层显式标注/常量；顶层执行时用自己当前的 env。
	if len(c.envs) > 1 {
		if v, ok := c.globalDecls[name]; ok {
			return v
		}
	}
	return nil
}

func (c *staticChecker) define(name string, v *staticVar) {
	c.curEnv()[name] = v
}

// ---------- 类型名与兼容性 ----------

func scNormType(t string) string {
	t = strings.TrimSpace(t)
	switch t {
	case "数字":
		return "数"
	case "文字":
		return "文"
	case "逻辑":
		return "真假"
	case "列表":
		return "列"
	case "字典":
		return "典"
	case "函数":
		return "法"
	case "互斥锁":
		return "锁"
	case "原子数":
		return "原子"
	}
	return t
}

var scBuiltinTypes = map[string]bool{
	"数": true, "整数": true, "文": true, "真假": true, "列": true, "典": true,
	"空": true, "法": true, "对象": true, "模块": true, "类": true, "枚举类型": true,
	"线程": true, "锁": true, "读写锁": true, "通道": true, "原子": true,
	"整数8": true, "整数16": true, "整数32": true, "整数64": true,
	"无符号8": true, "无符号16": true, "无符号32": true, "无符号64": true,
}

func (c *staticChecker) knownTypeName(t string) bool {
	t = scNormType(t)
	if t == "" || t == "任意" {
		return true
	}
	if scBuiltinTypes[t] {
		return true
	}
	if c.classes[t] != nil || c.interfaces[t] != nil || c.enums[t] != nil {
		return true
	}
	return false
}

func scIsNumeric(t string) bool {
	switch scNormType(t) {
	case "数", "整数", "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
		return true
	}
	return false
}

func scIsFixed(t string) bool {
	switch scNormType(t) {
	case "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
		return true
	}
	return false
}

type scRange struct {
	Lo, HiEx float64
	Label    string
}

func scFixedRange(t string) (scRange, bool) {
	switch scNormType(t) {
	case "整数8":
		return scRange{-128, 128, "-128～127"}, true
	case "整数16":
		return scRange{-32768, 32768, "-32768～32767"}, true
	case "整数32":
		return scRange{-2147483648, 2147483648, "-2147483648～2147483647"}, true
	case "整数64":
		return scRange{-9223372036854775808.0, 9223372036854775808.0, "-9223372036854775808～9223372036854775807"}, true
	case "无符号8":
		return scRange{0, 256, "0～255"}, true
	case "无符号16":
		return scRange{0, 65536, "0～65535"}, true
	case "无符号32":
		return scRange{0, 4294967296, "0～4294967295"}, true
	case "无符号64":
		return scRange{0, 18446744073709551616.0, "0～18446744073709551615"}, true
	}
	return scRange{}, false
}

func (c *staticChecker) classIsA(child, parent string) bool {
	seen := map[string]bool{}
	for cur := child; cur != "" && !seen[cur]; {
		seen[cur] = true
		cls := c.classes[cur]
		if cls == nil {
			return false
		}
		if cur == parent {
			return true
		}
		for _, iface := range cls.Implements {
			if iface == parent {
				return true
			}
		}
		cur = cls.Parent
	}
	return false
}

func (c *staticChecker) assignable(dst, src string) bool {
	dst, src = scNormType(dst), scNormType(src)
	if dst == "" || dst == "任意" || src == "" || src == "任意" {
		return true
	}
	if dst == src {
		return true
	}
	if dst == "数" && scIsNumeric(src) {
		return true
	}
	if dst == "整数" && scIsNumeric(src) {
		// 普通「数」赋给「整数」在运行时会校验，静态只对常量做取整检查。
		return true
	}
	if scIsFixed(dst) {
		if scIsFixed(src) {
			dr, _ := scFixedRange(dst)
			sr, _ := scFixedRange(src)
			return dr.Lo <= sr.Lo && sr.HiEx <= dr.HiEx
		}
		return false // 普通数/未知数要显式用 整数32(...) 之类的转换
	}
	if dst == "对象" && (c.classes[src] != nil || c.interfaces[src] != nil) {
		return true
	}
	if c.classes[dst] != nil && c.classes[src] != nil {
		return c.classIsA(src, dst)
	}
	if c.interfaces[dst] != nil && c.classes[src] != nil {
		return c.classIsA(src, dst)
	}
	return false
}

func (c *staticChecker) valueHasNumFits(t string, info staticInfo) (bool, bool) {
	// 返回 (有常量数值, 是否落在范围/整数要求内)
	if !info.HasNum {
		return false, true
	}
	if r, ok := scFixedRange(t); ok {
		if math.IsNaN(info.Num) || math.IsInf(info.Num, 0) || info.Num != math.Trunc(info.Num) {
			return true, false
		}
		return true, info.Num >= r.Lo && info.Num < r.HiEx
	}
	if scNormType(t) == "整数" {
		return true, !math.IsNaN(info.Num) && !math.IsInf(info.Num, 0) && info.Num == math.Trunc(info.Num)
	}
	return false, true
}

// checkValue 检查表达式是否符合期望类型；context 是给用户看的位置描述。
func (c *staticChecker) checkValue(expr Expr, expected string, line int, context string) {
	expected = scNormType(expected)
	if expected == "" || expected == "任意" {
		c.infer(expr)
		return
	}
	info := c.infer(expr)
	if info.Typ == "" || scNormType(info.Typ) == "任意" {
		return
	}
	if scIsFixed(expected) {
		if hasNum, ok := c.valueHasNumFits(expected, info); hasNum {
			if ok {
				return
			}
			r, _ := scFixedRange(expected)
			c.issue(line, "%s要求是「%s」，常量 %s 不满足范围 %s 或不是整数", context, expected, scNumText(info.Num), r.Label)
			return
		}
	}
	if scNormType(expected) == "整数" {
		if hasNum, ok := c.valueHasNumFits("整数", info); hasNum && !ok {
			c.issue(line, "%s要求是「整数」，常量 %s 不是整数", context, scNumText(info.Num))
			return
		}
	}
	if !c.assignable(expected, info.Typ) {
		c.issue(line, "%s要求是「%s」，得到的是「%s」", context, expected, scTypeDisplay(info.Typ))
	}
}

func scNumText(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e18 {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func scTypeDisplay(t string) string {
	if t == "" {
		return "任意"
	}
	return scNormType(t)
}

// ---------- 检查入口 ----------

func (c *staticChecker) run(prog *Block) {
	c.envs = append(c.envs, map[string]*staticVar{})
	for _, st := range prog.Stmts {
		c.stmt(st)
	}
}

func (c *staticChecker) pushEnv() {
	c.envs = append(c.envs, map[string]*staticVar{})
}

func (c *staticChecker) popEnv() {
	if len(c.envs) > 0 {
		c.envs = c.envs[:len(c.envs)-1]
	}
}

func (c *staticChecker) checkFunc(f *FuncDefStmt, className string) {
	c.checked++
	c.pushEnv()
	if className != "" {
		c.define("自我", &staticVar{Typ: className})
	}
	prevLoop := c.loopDepth
	c.loopDepth = 0
	for _, p := range f.Params {
		if p.Type != "" {
			c.annotations++
			t := scNormType(p.Type)
			if !c.knownTypeName(t) {
				c.issue(f.Line, "函数「%s」的参数「%s」使用了未知类型「%s」", f.Name, p.Name, p.Type)
			}
			c.define(p.Name, &staticVar{Typ: t, Declared: true})
		} else {
			c.define(p.Name, &staticVar{Typ: "任意"})
		}
		if p.Default != nil {
			if p.Type != "" {
				c.checkValue(p.Default, p.Type, f.Line, fmt.Sprintf("函数「%s」的参数「%s」默认值", f.Name, p.Name))
			} else {
				c.infer(p.Default)
			}
		}
	}
	ret := ""
	if f.ReturnType != "" {
		c.annotations++
		ret = scNormType(f.ReturnType)
		if !c.knownTypeName(ret) {
			c.issue(f.Line, "函数「%s」使用了未知的返回类型「%s」", f.Name, f.ReturnType)
		}
	}
	c.returnStack = append(c.returnStack, ret)
	if f.Body != nil {
		for _, st := range f.Body.Stmts {
			c.stmt(st)
		}
	}
	c.returnStack = c.returnStack[:len(c.returnStack)-1]
	c.loopDepth = prevLoop
	c.popEnv()
}

func (c *staticChecker) stmt(st Stmt) {
	switch x := st.(type) {
	case *AssignStmt:
		c.stmtAssign(x)
	case *IndexAssignStmt:
		c.infer(x.Obj)
		c.infer(x.Idx)
		c.infer(x.Val)
	case *SetFieldStmt:
		objInfo := c.infer(x.Obj)
		c.infer(x.Val)
		if cls := c.classByName(objInfo.Typ); cls != nil {
			if !c.classHasMember(cls.Name, x.Field) {
				c.issue(x.Line, "类「%s」没有声明过属性或方法「%s」", cls.Name, x.Field)
			}
		}
	case *SayStmt:
		for _, it := range x.Items {
			c.infer(it)
		}
	case *ExprStmt:
		c.infer(x.X)
	case *IfStmt:
		for _, arm := range x.Arms {
			c.infer(arm.Cond)
			if arm.Body != nil {
				for _, s := range arm.Body.Stmts {
					c.stmt(s)
				}
			}
		}
		if x.Else != nil {
			for _, s := range x.Else.Stmts {
				c.stmt(s)
			}
		}
	case *WhileStmt:
		c.infer(x.Cond)
		c.loopDepth++
		if x.Body != nil {
			for _, s := range x.Body.Stmts {
				c.stmt(s)
			}
		}
		c.loopDepth--
	case *ForInStmt:
		it := c.infer(x.Iter)
		elem := "任意"
		if scNormType(it.Typ) == "文" {
			elem = "文"
		}
		c.define(x.Name, &staticVar{Typ: elem})
		c.loopDepth++
		if x.Body != nil {
			for _, s := range x.Body.Stmts {
				c.stmt(s)
			}
		}
		c.loopDepth--
	case *ForRangeStmt:
		c.infer(x.Start)
		c.infer(x.Stop)
		if x.Step != nil {
			c.infer(x.Step)
		}
		c.define(x.Name, &staticVar{Typ: "数"})
		c.loopDepth++
		if x.Body != nil {
			for _, s := range x.Body.Stmts {
				c.stmt(s)
			}
		}
		c.loopDepth--
	case *FuncDefStmt:
		c.checkFunc(x, "")
	case *ClassDefStmt:
		c.checkClass(x)
	case *InterfaceDefStmt, *EnumDefStmt, *ImportStmt, *ExportStmt, *ModuleDeclStmt:
		// 这些声明在收集阶段登记；模块导入在当前单文件检查里按「任意」处理。
	case *TryStmt:
		if x.Try != nil {
			for _, s := range x.Try.Stmts {
				c.stmt(s)
			}
		}
		if x.Catch != nil {
			c.define(x.CatchName, &staticVar{Typ: "任意"})
			for _, s := range x.Catch.Stmts {
				c.stmt(s)
			}
		}
		if x.Finally != nil {
			for _, s := range x.Finally.Stmts {
				c.stmt(s)
			}
		}
	case *ThrowStmt:
		c.infer(x.Val)
	case *MatchStmt:
		c.infer(x.Subject)
		for _, cs := range x.Cases {
			for _, p := range cs.Patterns {
				c.infer(p)
			}
			if cs.Body != nil {
				for _, s := range cs.Body.Stmts {
					c.stmt(s)
				}
			}
		}
		if x.Default != nil {
			for _, s := range x.Default.Stmts {
				c.stmt(s)
			}
		}
	case *ReturnStmt:
		if len(c.returnStack) == 0 {
			c.issue(x.Line, "「返」只能写在法（函数）里面")
			if x.Val != nil {
				c.infer(x.Val)
			}
			return
		}
		ret := c.returnStack[len(c.returnStack)-1]
		if x.Val == nil {
			if ret != "" && ret != "任意" && ret != "空" {
				c.issue(x.Line, "函数声明返回「%s」，但这里没有返回值", ret)
			}
			return
		}
		if ret != "" && ret != "任意" {
			c.checkValue(x.Val, ret, x.Line, "返回值")
		} else {
			c.infer(x.Val)
		}
	case *BreakStmt:
		if c.loopDepth == 0 {
			c.issue(x.Line, "「跳出」只能写在循环里面")
		}
	case *ContinueStmt:
		if c.loopDepth == 0 {
			c.issue(x.Line, "「跳过」只能写在循环里面")
		}
	}
}

func (c *staticChecker) stmtAssign(a *AssignStmt) {
	names := assignNames(a)
	info := c.infer(a.Val)

	if len(names) == 1 && !a.Destructure {
		name := names[0]
		if a.Type != "" {
			c.annotations++
			t := scNormType(a.Type)
			if !c.knownTypeName(t) {
				c.issue(a.Line, "变量「%s」的类型标注「%s」不是已知类型", name, a.Type)
			}
			if old := c.lookup(name); old != nil && old.IsConst && !a.Const {
				c.issue(a.Line, "常量「%s」不能重新赋值", name)
			}
			c.checkValue(a.Val, t, a.Line, fmt.Sprintf("变量「%s」初始化", name))
			nv := &staticVar{Typ: t, Declared: true, IsConst: a.Const}
			if a.Const && info.HasNum {
				nv.HasNum, nv.Num = true, info.Num
			}
			c.define(name, nv)
			return
		}

		old := c.lookup(name)
		if old != nil {
			if old.IsConst {
				c.issue(a.Line, "常量「%s」不能重新赋值", name)
				return
			}
			if old.Declared {
				c.checkValue(a.Val, old.Typ, a.Line, fmt.Sprintf("给变量「%s」赋值", name))
				return
			}
			// 未标注的动态变量：允许换类型，但更新静态推断。
			if info.Typ != "" {
				old.Typ = info.Typ
			}
			if info.HasNum && old.IsConst {
				old.HasNum, old.Num = true, info.Num
			}
			return
		}
		t := info.Typ
		if t == "" {
			t = "任意"
		}
		nv := &staticVar{Typ: t, IsConst: a.Const}
		if a.Const && info.HasNum {
			nv.HasNum, nv.Num = true, info.Num
		}
		c.define(name, nv)
		return
	}

	// 多变量解构声明：只登记名字，元素类型暂按「任意」。
	for _, n := range names {
		if old := c.lookup(n); old != nil && old.IsConst && !a.Const {
			c.issue(a.Line, "常量「%s」不能重新赋值", n)
			continue
		}
		c.define(n, &staticVar{Typ: "任意", IsConst: a.Const})
	}
}

func (c *staticChecker) checkClass(cls *ClassDefStmt) {
	c.pushEnv()
	c.define("自我", &staticVar{Typ: cls.Name})
	for _, f := range cls.Fields {
		if f.Default != nil {
			c.infer(f.Default)
		}
	}
	for _, m := range cls.Methods {
		c.checkFunc(m, cls.Name)
	}
	c.popEnv()
}

// ---------- 表达式类型推断 ----------

func (c *staticChecker) classByName(t string) *ClassDefStmt {
	t = scNormType(t)
	return c.classes[t]
}

func (c *staticChecker) classHasMember(className, member string) bool {
	for cur := className; cur != ""; {
		cls := c.classes[cur]
		if cls == nil {
			return false
		}
		for _, f := range cls.Fields {
			if f.Name == member {
				return true
			}
		}
		for _, m := range cls.Methods {
			if m.Name == member {
				return true
			}
		}
		cur = cls.Parent
	}
	return false
}

func (c *staticChecker) findMethod(className, meth string) *FuncDefStmt {
	for cur := className; cur != ""; {
		cls := c.classes[cur]
		if cls == nil {
			return nil
		}
		for _, m := range cls.Methods {
			if m.Name == meth {
				return m
			}
		}
		cur = cls.Parent
	}
	return nil
}

func (c *staticChecker) checkCallArgs(fnName string, params []Param, args []Expr, line int, contextPrefix string) {
	minArgs, maxArgs := 0, len(params)
	for _, p := range params {
		if p.Default == nil {
			minArgs++
		}
	}
	if len(args) < minArgs {
		c.issue(line, "%s至少需要 %d 个参数，给了 %d 个", contextPrefix, minArgs, len(args))
	}
	if len(args) > maxArgs {
		c.issue(line, "%s最多接受 %d 个参数，给了 %d 个", contextPrefix, maxArgs, len(args))
	}
	for i, arg := range args {
		if i < len(params) {
			p := params[i]
			if p.Type != "" {
				c.checkValue(arg, p.Type, line, fmt.Sprintf("%s第 %d 个参数「%s」", contextPrefix, i+1, p.Name))
				continue
			}
		}
		c.infer(arg)
	}
}

func (c *staticChecker) infer(e Expr) staticInfo {
	switch x := e.(type) {
	case *Literal:
		switch v := x.Val.(type) {
		case float64:
			return staticInfo{Typ: "数", HasNum: true, Num: v}
		case string:
			return staticInfo{Typ: "文"}
		case bool:
			return staticInfo{Typ: "真假"}
		case nil:
			return staticInfo{Typ: "空"}
		default:
			return staticInfo{Typ: "任意"}
		}
	case *InterpStr:
		for _, part := range x.Parts {
			if part.E != nil {
				c.infer(part.E)
			}
		}
		return staticInfo{Typ: "文"}
	case *Var:
		if v := c.lookup(x.Name); v != nil {
			return staticInfo{Typ: v.Typ, HasNum: v.HasNum && v.IsConst, Num: v.Num}
		}
		if c.funcs[x.Name] != nil {
			return staticInfo{Typ: "法"}
		}
		if c.enums[x.Name] != nil {
			return staticInfo{Typ: "枚举类型"}
		}
		if c.classes[x.Name] != nil {
			return staticInfo{Typ: "类"}
		}
		if _, ok := builtins[x.Name]; ok {
			return staticInfo{Typ: "法"}
		}
		return staticInfo{Typ: "任意"}
	case *BinOp:
		l := c.infer(x.L)
		r := c.infer(x.R)
		return c.inferBinOp(x, l, r)
	case *UnaryOp:
		it := c.infer(x.X)
		switch x.Op {
		case "!", "非":
			return staticInfo{Typ: "真假"}
		case "-", "+", "~":
			if scNormType(it.Typ) != "" && scNormType(it.Typ) != "任意" && !scIsNumeric(it.Typ) {
				if c.classes[scNormType(it.Typ)] == nil && c.interfaces[scNormType(it.Typ)] == nil {
					c.issue(x.Line, "一元运算「%s」需要数字，得到的是「%s」", x.Op, scTypeDisplay(it.Typ))
				}
			}
			return staticInfo{Typ: "数"}
		}
		return staticInfo{Typ: "任意"}
	case *ListLit:
		for _, it := range x.Items {
			c.infer(it)
		}
		return staticInfo{Typ: "列"}
	case *DictLit:
		for i := range x.Keys {
			c.infer(x.Keys[i])
			c.infer(x.Vals[i])
		}
		return staticInfo{Typ: "典"}
	case *IndexExpr:
		obj := c.infer(x.Obj)
		c.infer(x.Idx)
		switch scNormType(obj.Typ) {
		case "文":
			return staticInfo{Typ: "文"}
		case "列":
			return staticInfo{Typ: "任意"}
		case "典":
			return staticInfo{Typ: "任意"}
		case "数", "真假", "空", "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
			c.issue(x.Line, "类型「%s」不能用下标取值", scTypeDisplay(obj.Typ))
		}
		return staticInfo{Typ: "任意"}
	case *SliceExpr:
		obj := c.infer(x.Obj)
		if x.Start != nil {
			c.infer(x.Start)
		}
		if x.Stop != nil {
			c.infer(x.Stop)
		}
		switch scNormType(obj.Typ) {
		case "文":
			return staticInfo{Typ: "文"}
		case "列":
			return staticInfo{Typ: "列"}
		}
		return staticInfo{Typ: "任意"}
	case *CallExpr:
		return c.inferCall(x)
	case *MemberExpr:
		return c.inferMember(x)
	case *NewExpr:
		cls := c.classes[x.Class]
		if cls == nil {
			for _, a := range x.Args {
				c.infer(a)
			}
			return staticInfo{Typ: "任意"}
		}
		if ctor := c.findMethod(x.Class, "构造"); ctor != nil {
			c.checkCallArgs(x.Class, ctor.Params, x.Args, x.Line, fmt.Sprintf("新建「%s」的构造参数", x.Class))
		} else {
			if len(x.Args) > 0 {
				c.issue(x.Line, "类「%s」没有定义「构造」，不能给 %d 个参数", x.Class, len(x.Args))
			}
			for _, a := range x.Args {
				c.infer(a)
			}
		}
		return staticInfo{Typ: x.Class}
	case *LambdaExpr:
		c.checked++
		c.pushEnv()
		for _, p := range x.Params {
			if p.Type != "" {
				c.annotations++
				c.define(p.Name, &staticVar{Typ: scNormType(p.Type), Declared: true})
			} else {
				c.define(p.Name, &staticVar{Typ: "任意"})
			}
		}
		prevLoop := c.loopDepth
		c.loopDepth = 0
		ret := ""
		if x.ReturnType != "" {
			c.annotations++
			ret = scNormType(x.ReturnType)
		}
		c.returnStack = append(c.returnStack, ret)
		if ret != "" && ret != "任意" {
			c.checkValue(x.Body, ret, x.Line, "匿名函数返回值")
		} else {
			c.infer(x.Body)
		}
		c.returnStack = c.returnStack[:len(c.returnStack)-1]
		c.loopDepth = prevLoop
		c.popEnv()
		return staticInfo{Typ: "法"}
	case *ListComp:
		if x.Range {
			c.infer(x.Start)
			c.infer(x.End)
			if x.Step != nil {
				c.infer(x.Step)
			}
			c.define(x.Var, &staticVar{Typ: "数"})
		} else {
			it := c.infer(x.Iter)
			et := "任意"
			if scNormType(it.Typ) == "文" {
				et = "文"
			}
			c.define(x.Var, &staticVar{Typ: et})
		}
		c.infer(x.Elm)
		if x.Cond != nil {
			c.infer(x.Cond)
		}
		return staticInfo{Typ: "列"}
	case *DictComp:
		if x.Range {
			c.infer(x.Start)
			c.infer(x.End)
			if x.Step != nil {
				c.infer(x.Step)
			}
			c.define(x.Var, &staticVar{Typ: "数"})
		} else {
			it := c.infer(x.Iter)
			et := "任意"
			if scNormType(it.Typ) == "文" {
				et = "文"
			}
			c.define(x.Var, &staticVar{Typ: et})
		}
		c.infer(x.Key)
		c.infer(x.Val)
		if x.Cond != nil {
			c.infer(x.Cond)
		}
		return staticInfo{Typ: "典"}
	}
	return staticInfo{Typ: "任意"}
}

func (c *staticChecker) inferBinOp(x *BinOp, l, r staticInfo) staticInfo {
	lt, rt := scNormType(l.Typ), scNormType(r.Typ)
	known := func(t string) bool { return t != "" && t != "任意" }
	isObj := func(t string) bool { return c.classes[t] != nil || c.interfaces[t] != nil }
	switch x.Op {
	case "+":
		if !known(lt) || !known(rt) || isObj(lt) || isObj(rt) {
			return staticInfo{Typ: "任意"}
		}
		if scIsNumeric(lt) && scIsNumeric(rt) {
			return staticInfo{Typ: "数"}
		}
		if lt == "文" && rt == "文" {
			return staticInfo{Typ: "文"}
		}
		if lt == "列" && rt == "列" {
			return staticInfo{Typ: "列"}
		}
		c.issue(x.Line, "「+」左右两边类型不兼容：%s 和 %s", scTypeDisplay(lt), scTypeDisplay(rt))
		return staticInfo{Typ: "任意"}
	case "-", "*", "/", "%", "//", "**", "&", "|", "^", "<<", ">>":
		if known(lt) && known(rt) {
			if isObj(lt) || isObj(rt) {
				return staticInfo{Typ: "任意"}
			}
			if !scIsNumeric(lt) {
				c.issue(x.Line, "运算「%s」需要数字，左边是「%s」", x.Op, scTypeDisplay(lt))
				return staticInfo{Typ: "任意"}
			}
			if !scIsNumeric(rt) {
				c.issue(x.Line, "运算「%s」需要数字，右边是「%s」", x.Op, scTypeDisplay(rt))
				return staticInfo{Typ: "任意"}
			}
		}
		return staticInfo{Typ: "数"}
	case "==", "!=", "<", "<=", ">", ">=", "且", "并且", "或", "或者":
		return staticInfo{Typ: "真假"}
	}
	return staticInfo{Typ: "任意"}
}

func (c *staticChecker) inferCall(x *CallExpr) staticInfo {
	// 直接调用已知用户函数：检查参数数量与参数标注。
	if v, ok := x.Fn.(*Var); ok {
		if fn := c.funcs[v.Name]; fn != nil {
			c.checkCallArgs(fn.Name, fn.Params, x.Args, x.Line, fmt.Sprintf("调用函数「%s」", fn.Name))
			ret := scNormType(fn.ReturnType)
			if ret == "" {
				ret = "任意"
			}
			return staticInfo{Typ: ret}
		}
		if bt, ok := scBuiltinReturn(v.Name); ok {
			for _, a := range x.Args {
				c.infer(a)
			}
			return staticInfo{Typ: bt}
		}
		// 变量里存函数：不深入检查参数，仍然检查实参表达式。
		for _, a := range x.Args {
			c.infer(a)
		}
		return staticInfo{Typ: "任意"}
	}

	// 方法调用：对象类型已知是类/接口时检查方法签名。
	if m, ok := x.Fn.(*MemberExpr); ok {
		obj := c.infer(m.Obj)
		ot := scNormType(obj.Typ)
		if cls := c.classes[ot]; cls != nil {
			if meth := c.findMethod(cls.Name, m.Name); meth != nil {
				c.checkCallArgs(cls.Name+"."+m.Name, meth.Params, x.Args, x.Line, fmt.Sprintf("调用方法「%s.%s」", cls.Name, m.Name))
				ret := scNormType(meth.ReturnType)
				if ret == "" {
					ret = "任意"
				}
				return staticInfo{Typ: ret}
			}
			if c.classHasMember(cls.Name, m.Name) {
				for _, a := range x.Args {
					c.infer(a)
				}
				return staticInfo{Typ: "任意"}
			}
			c.issue(x.Line, "类「%s」没有方法「%s」", cls.Name, m.Name)
		} else if iface := c.interfaces[ot]; iface != nil {
			for _, im := range iface.Methods {
				if im.Name == m.Name {
					c.checkCallArgs(ot+"."+m.Name, im.Params, x.Args, x.Line, fmt.Sprintf("调用接口方法「%s.%s」", ot, m.Name))
					ret := scNormType(im.ReturnType)
					if ret == "" {
						ret = "任意"
					}
					return staticInfo{Typ: ret}
				}
			}
			c.issue(x.Line, "接口「%s」没有方法「%s」", ot, m.Name)
		}
		for _, a := range x.Args {
			c.infer(a)
		}
		return staticInfo{Typ: "任意"}
	}

	c.infer(x.Fn)
	for _, a := range x.Args {
		c.infer(a)
	}
	return staticInfo{Typ: "任意"}
}

func (c *staticChecker) inferMember(x *MemberExpr) staticInfo {
	// 枚举成员：Color.红
	if v, ok := x.Obj.(*Var); ok {
		if ed := c.enums[v.Name]; ed != nil {
			for _, m := range ed.Members {
				if m == x.Name {
					return staticInfo{Typ: v.Name}
				}
			}
			c.issue(x.Line, "枚举「%s」没有成员「%s」", v.Name, x.Name)
			return staticInfo{Typ: "任意"}
		}
	}
	obj := c.infer(x.Obj)
	ot := scNormType(obj.Typ)
	if cls := c.classes[ot]; cls != nil {
		if c.classHasMember(cls.Name, x.Name) {
			if c.findMethod(cls.Name, x.Name) != nil {
				return staticInfo{Typ: "法"}
			}
			return staticInfo{Typ: "任意"}
		}
		c.issue(x.Line, "类「%s」没有成员「%s」", cls.Name, x.Name)
		return staticInfo{Typ: "任意"}
	}
	if iface := c.interfaces[ot]; iface != nil {
		for _, im := range iface.Methods {
			if im.Name == x.Name {
				return staticInfo{Typ: "法"}
			}
		}
		c.issue(x.Line, "接口「%s」没有成员「%s」", ot, x.Name)
	}
	return staticInfo{Typ: "任意"}
}

// scBuiltinReturn 是常用内置函数的返回类型；未列出的按「任意」处理。
func scBuiltinReturn(name string) (string, bool) {
	switch name {
	case "转文", "类型名", "系统名称", "处理器架构", "内存读文", "字节交换16", "字节交换32", "字节交换64":
		if strings.HasPrefix(name, "字节交换") {
			return "数", true
		}
		return "文", true
	case "转数", "长度", "浮点位32", "浮点位64", "位转浮点32", "位转浮点64",
		"内存读8", "内存读16", "内存读32", "内存读64", "内存读无符号8", "内存读无符号16", "内存读无符号32",
		"内存读浮点32", "内存读浮点64", "内存分配", "地址加", "指针加", "结构大小", "结构偏移", "对齐结构大小", "对齐结构偏移",
		"Win32进程号", "系统调用":
		if name == "内存读浮点32" || name == "内存读浮点64" || name == "位转浮点32" || name == "位转浮点64" {
			return "数", true
		}
		return "数", true
	case "转真假", "Win32可用":
		return "真假", true
	case "转列":
		return "列", true
	case "转典":
		return "典", true
	case "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
		return name, true
	}
	return "", false
}

// ---------- CLI ----------

func staticCheckFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到文件「%s」\n", path)
		return 2
	}
	src := string(data)
	h := parseHeader(src)
	if h.Has {
		if e := checkHeader(h); e != nil {
			fmt.Fprintln(os.Stderr, formatErr(e))
			return 1
		}
	}

	var prog *Block
	var perr *LSErr
	func() {
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(*LSErr); ok {
					perr = e
				} else {
					perr = &LSErr{Msg: fmt.Sprintf("静态检查内部错误：%v", r)}
				}
			}
		}()
		toks := lex(src)
		prog = (&Parser{toks: toks}).parseProgram()
	}()
	if perr != nil {
		fmt.Fprintln(os.Stderr, formatErr(perr))
		return 1
	}

	c := newStaticChecker(prog)
	c.run(prog)
	if len(c.issues) > 0 {
		// 按行号稳定排序，同一行保持发现顺序。
		sort.SliceStable(c.issues, func(i, j int) bool { return c.issues[i].Line < c.issues[j].Line })
		for _, is := range c.issues {
			if is.Line > 0 {
				fmt.Fprintf(os.Stderr, "第 %d 行：%s\n", is.Line, is.Msg)
			} else {
				fmt.Fprintln(os.Stderr, is.Msg)
			}
		}
		fmt.Fprintf(os.Stderr, "静态检查：未通过（%d 个错误）。\n", len(c.issues))
		return 1
	}
	fmt.Printf("静态检查：通过（函数 %d 个，类型标注 %d 处）。\n", c.checked, c.annotations)
	return 0
}
