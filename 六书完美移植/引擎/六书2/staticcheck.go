package main

// ============================================================
// 六书 2.16 --静态检查：渐进式静态类型检查器（二阶：泛型容器/可空/返回值推断/跨模块）
//
// 设计目标：
//   - 不改变已有动态语义：没有标注的变量/函数仍按运行时动态类型执行；
//   - 对带有类型标注的位置做编译期检查：变量初始化/赋值、函数实参、返回值、
//     固定宽度整数常量范围、类/接口继承关系；
//   - 无法确定的类型按「任意」处理，只报告能够静态确定的不兼容，避免误报；
//   - 2.16 新增：列<T>/典<K,V>/可空<T> 类型表达式、未标注函数返回值推断、
//     内置函数签名检查、跨模块检查（见 staticcheck_modules.go）；
//   - 固定宽度类型（整数8/16/32/64、无符号8/16/32/64）与参数化容器在运行时由
//     matchesType / llMatchesFixed 做递归校验；变量标注是静态契约，由
//     --静态检查 负责检查（解释器与原生后端不改变求值方式）。
// ============================================================

import (
	"fmt"
	"math"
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
	Mod      *staticUnit // 命名空间引入的模块（Typ 为「模块」时有效）
}

type staticChecker struct {
	funcs              map[string]*FuncDefStmt
	classes            map[string]*ClassDefStmt
	interfaces         map[string]*InterfaceDefStmt
	enums              map[string]*EnumDefStmt
	globalDecls        map[string]*staticVar
	fieldTypes         map[string]map[string]string // 类名 → 字段名 → 静态类型（由默认值或显式标注推断）
	explicitFieldTypes map[string]map[string]bool   // 类名 → 字段名 → 是否写了显式类型标注
	typeParamScopes    []map[string]bool            // 当前泛型函数/泛型类作用域里的类型参数

	envs        []map[string]*staticVar
	returnStack []string
	loopDepth   int

	issues      []staticIssue
	checked     int
	annotations int

	// 2.16：函数返回值类型推断与跨模块检查。
	inferred         map[*FuncDefStmt]string // 本文件未标注函数的推断返回类型
	funcReturns      map[*FuncDefStmt]string // 所有已知函数（含导入函数）的返回类型
	inferredCount    int
	modulesCount     int
	silent           bool
	collectReturn    bool
	returnAccum      map[*FuncDefStmt]string
	currentFunc      *FuncDefStmt
	project          *staticProject
	unit             *staticUnit
	processedImports map[*ImportStmt]bool
}

func newStaticChecker(prog *Block) *staticChecker {
	c := &staticChecker{
		funcs:              map[string]*FuncDefStmt{},
		classes:            map[string]*ClassDefStmt{},
		interfaces:         map[string]*InterfaceDefStmt{},
		enums:              map[string]*EnumDefStmt{},
		globalDecls:        map[string]*staticVar{},
		fieldTypes:         map[string]map[string]string{},
		explicitFieldTypes: map[string]map[string]bool{},
		inferred:           map[*FuncDefStmt]string{},
		funcReturns:        map[*FuncDefStmt]string{},
		processedImports:   map[*ImportStmt]bool{},
	}
	c.collectDefs(prog)
	// 预收集字段默认值的静态类型，供 methods 与返回值推断使用。
	for _, cls := range c.classes {
		c.fieldTypes[cls.Name] = map[string]string{}
		c.explicitFieldTypes[cls.Name] = map[string]bool{}
		for _, f := range cls.Fields {
			if f.Type != "" {
				c.fieldTypes[cls.Name][f.Name] = scNormType(f.Type)
				c.explicitFieldTypes[cls.Name][f.Name] = true
				continue
			}
			if f.Default == nil {
				continue
			}
			if it := c.infer(f.Default); it.Typ != "" && it.Typ != "任意" {
				c.fieldTypes[cls.Name][f.Name] = scNormType(it.Typ)
			}
		}
	}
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
	if c.silent {
		return
	}
	msg := fmt.Sprintf(format, args...)
	// 同一个表达式可能被 checkValue 与类型推断各访问一次，避免重复报同一条错误。
	for _, old := range c.issues {
		if old.Line == line && old.Msg == msg {
			return
		}
	}
	c.issues = append(c.issues, staticIssue{Line: line, Msg: msg})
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

// ---------- 2.17 泛型类型参数与替换 ----------

func (c *staticChecker) isTypeParam(name string) bool {
	for i := len(c.typeParamScopes) - 1; i >= 0; i-- {
		if c.typeParamScopes[i][name] {
			return true
		}
	}
	return false
}

func (c *staticChecker) pushTypeParams(names []string) {
	scope := map[string]bool{}
	for _, n := range names {
		scope[n] = true
	}
	c.typeParamScopes = append(c.typeParamScopes, scope)
}

func (c *staticChecker) popTypeParams() {
	if len(c.typeParamScopes) > 0 {
		c.typeParamScopes = c.typeParamScopes[:len(c.typeParamScopes)-1]
	}
}

func scContainsParam(params []string, name string) bool {
	for _, p := range params {
		if p == name {
			return true
		}
	}
	return false
}

func scMergeParamLists(lists ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range lists {
		for _, n := range list {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// scSubstType 用绑定表替换类型表达式中的类型参数；mapUnbound=true 时把仍未绑定的
// 本层类型参数替换成「任意」（调用点没有推断出来的参数按动态类型处理）。
func scSubstType(t string, binds map[string]string, typeParams []string, mapUnbound bool) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return ""
	}
	lt, ok := parseLSType(t)
	if !ok {
		return t
	}
	var replace func(lsType) lsType
	replace = func(x lsType) lsType {
		if len(x.Args) == 0 {
			if b, ok := binds[x.Name]; ok && strings.TrimSpace(b) != "" {
				if bt, ok2 := parseLSType(b); ok2 {
					return bt
				}
				return lsType{Name: b}
			}
			if mapUnbound && scContainsParam(typeParams, x.Name) {
				return lsType{Name: "任意"}
			}
			return x
		}
		args := make([]lsType, len(x.Args))
		for i, a := range x.Args {
			args[i] = replace(a)
		}
		return lsType{Name: x.Name, Args: args}
	}
	return replace(lt).String()
}

func (c *staticChecker) substituteParams(params []Param, typeParams []string, binds map[string]string) []Param {
	out := make([]Param, len(params))
	for i, p := range params {
		out[i] = p
		if p.Type != "" {
			out[i].Type = scSubstType(p.Type, binds, typeParams, true)
		}
	}
	return out
}

// scUnifyTypePattern 把形参类型 pattern 与实参类型 actual 对齐，收集类型参数绑定。
func (c *staticChecker) scUnifyTypePattern(display, pattern, actual string, tp map[string]bool, binds map[string]string, mapUnbound bool, line int) {
	actual = scNormType(actual)
	if actual == "" || actual == "任意" {
		return
	}
	pat, ok := parseLSType(pattern)
	if !ok {
		return
	}
	act, aok := parseLSType(actual)
	if len(pat.Args) == 0 && tp[pat.Name] {
		if old, exists := binds[pat.Name]; exists && old != "" {
			oldN := scNormType(old)
			if oldN == actual || oldN == "任意" || actual == "任意" {
				return
			}
			c.issue(line, "%s的类型参数「%s」推断不一致：「%s」与「%s」", display, pat.Name, scTypeDisplay(oldN), scTypeDisplay(actual))
			binds[pat.Name] = "任意"
			return
		}
		binds[pat.Name] = actual
		return
	}
	if !aok {
		return
	}
	if pat.Name == "可空" && len(pat.Args) == 1 {
		if act.Name == "可空" && len(act.Args) == 1 {
			c.scUnifyTypePattern(display, pat.Args[0].String(), act.Args[0].String(), tp, binds, mapUnbound, line)
			return
		}
		if act.Name == "空" {
			return
		}
		c.scUnifyTypePattern(display, pat.Args[0].String(), actual, tp, binds, mapUnbound, line)
		return
	}
	if pat.Name == act.Name && len(pat.Args) > 0 && len(pat.Args) == len(act.Args) {
		for i := range pat.Args {
			c.scUnifyTypePattern(display, pat.Args[i].String(), act.Args[i].String(), tp, binds, mapUnbound, line)
		}
	}
}

// inferGenericBindings 根据实参表达式推断泛型函数/构造函数的类型实参。
func (c *staticChecker) inferGenericBindings(display string, typeParams []string, params []Param, args []Expr, line int) map[string]string {
	binds := map[string]string{}
	if len(typeParams) == 0 {
		return binds
	}
	tp := map[string]bool{}
	for _, n := range typeParams {
		tp[n] = true
	}
	for i, arg := range args {
		if i >= len(params) || params[i].Type == "" {
			continue
		}
		info := c.infer(arg)
		c.scUnifyTypePattern(display, params[i].Type, info.Typ, tp, binds, true, line)
	}
	return binds
}

// classBaseInfo 解析类实例类型（含泛型实参）并给出类定义、类型实参和类型参数绑定表。
func (c *staticChecker) classBaseInfo(t string) (*ClassDefStmt, []string, map[string]string, bool) {
	lt, ok := parseLSType(t)
	if !ok {
		return nil, nil, nil, false
	}
	cls := c.classes[lt.Name]
	if cls == nil {
		return nil, nil, nil, false
	}
	args := make([]string, len(lt.Args))
	for i, a := range lt.Args {
		args[i] = a.String()
	}
	binds := map[string]string{}
	for i, p := range cls.TypeParams {
		if i < len(args) {
			binds[p] = args[i]
		} else {
			binds[p] = "任意"
		}
	}
	return cls, args, binds, true
}

func (c *staticChecker) classTypeString(cls *ClassDefStmt, typeArgs []string) string {
	if cls == nil || len(cls.TypeParams) == 0 {
		if cls != nil {
			return cls.Name
		}
		return ""
	}
	if len(typeArgs) != len(cls.TypeParams) {
		args := make([]string, len(cls.TypeParams))
		for i := range args {
			args[i] = "任意"
		}
		return cls.Name + "<" + strings.Join(args, ",") + ">"
	}
	return cls.Name + "<" + strings.Join(typeArgs, ",") + ">"
}

// ---------- 类型名与兼容性 ----------

func scNormType(t string) string {
	return normTypeString(t)
}

var scBuiltinTypes = map[string]bool{
	"数": true, "整数": true, "文": true, "真假": true, "列": true, "典": true,
	"空": true, "法": true, "对象": true, "模块": true, "类": true, "枚举类型": true,
	"线程": true, "锁": true, "读写锁": true, "通道": true, "原子": true,
	"整数8": true, "整数16": true, "整数32": true, "整数64": true,
	"无符号8": true, "无符号16": true, "无符号32": true, "无符号64": true,
}

func (c *staticChecker) knownTypeName(t string) bool {
	lt, ok := parseLSType(t)
	if !ok {
		return false
	}
	return c.knownParsedType(lt)
}

func (c *staticChecker) knownParsedType(lt lsType) bool {
	if len(lt.Args) == 0 && c.isTypeParam(lt.Name) {
		return true
	}
	switch lt.Name {
	case "", "任意":
		return len(lt.Args) == 0
	case "可空":
		return len(lt.Args) == 1 && c.knownParsedType(lt.Args[0])
	case "列":
		if len(lt.Args) == 0 {
			return true
		}
		return len(lt.Args) == 1 && c.knownParsedType(lt.Args[0])
	case "典":
		if len(lt.Args) == 0 {
			return true
		}
		return len(lt.Args) == 2 && c.knownParsedType(lt.Args[0]) && c.knownParsedType(lt.Args[1])
	}
	if cls := c.classes[lt.Name]; cls != nil {
		if len(lt.Args) == 0 {
			return true // 裸泛型类名按「盒子<任意...>」使用
		}
		if len(lt.Args) != len(cls.TypeParams) {
			return false
		}
		for _, a := range lt.Args {
			if !c.knownParsedType(a) {
				return false
			}
		}
		return true
	}
	if len(lt.Args) != 0 {
		return false
	}
	if scBuiltinTypes[lt.Name] {
		return true
	}
	return c.interfaces[lt.Name] != nil || c.enums[lt.Name] != nil
}

func scIsNumeric(t string) bool {
	lt, ok := parseLSType(t)
	if !ok || len(lt.Args) != 0 {
		return false
	}
	switch lt.Name {
	case "数", "整数", "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
		return true
	}
	return false
}

func scIsFixed(t string) bool {
	lt, ok := parseLSType(t)
	if !ok || len(lt.Args) != 0 {
		return false
	}
	switch lt.Name {
	case "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
		return true
	}
	return false
}

func scNullableInner(t string) (string, bool) {
	lt, ok := parseLSType(t)
	if !ok || lt.Name != "可空" || len(lt.Args) != 1 {
		return "", false
	}
	return lt.Args[0].String(), true
}

func scIterElem(t string) string {
	lt, ok := parseLSType(t)
	if !ok {
		return "任意"
	}
	switch lt.Name {
	case "文":
		return "文"
	case "列":
		if len(lt.Args) == 1 {
			return lt.Args[0].String()
		}
	case "典":
		if len(lt.Args) == 2 {
			return lt.Args[0].String()
		}
	}
	return "任意"
}

// scUnknownType 只在返回值推断的迭代过程中表示「还没算出来」。
const scUnknownType = "未知"

// scMergeTypes 合并多个分支/返回值的静态类型；冲突时退回「任意」。
func scMergeTypes(a, b string) string {
	a, b = scNormType(a), scNormType(b)
	if a == "" || a == scUnknownType {
		if b == "" {
			return a
		}
		return b
	}
	if b == "" || b == scUnknownType {
		return a
	}
	if a == "任意" || b == "任意" {
		return "任意"
	}
	if a == b {
		return a
	}
	// 可空合并：可空<T> + T → 可空<T>；可空<T> + 可空<U> → 可空<合并(T,U)>
	ai, an := scNullableInner(a)
	bi, bn := scNullableInner(b)
	if an || bn {
		if !an {
			ai = a
		}
		if !bn {
			bi = b
		}
		inner := scMergeTypes(ai, bi)
		if inner == "任意" {
			return "任意"
		}
		return "可空<" + inner + ">"
	}
	if a == "空" {
		return "可空<" + b + ">"
	}
	if b == "空" {
		return "可空<" + a + ">"
	}
	// 参数化容器逐元素合并。
	at, aok := parseLSType(a)
	bt, bok := parseLSType(b)
	if aok && bok && at.Name == bt.Name {
		if at.Name == "列" && len(at.Args) == 1 && len(bt.Args) == 1 {
			inner := scMergeTypes(at.Args[0].String(), bt.Args[0].String())
			if inner == "任意" {
				return "列<任意>"
			}
			return "列<" + inner + ">"
		}
		if at.Name == "典" && len(at.Args) == 2 && len(bt.Args) == 2 {
			k := scMergeTypes(at.Args[0].String(), bt.Args[0].String())
			v := scMergeTypes(at.Args[1].String(), bt.Args[1].String())
			if k == "任意" || v == "任意" {
				return "典<任意,任意>"
			}
			return "典<" + k + "," + v + ">"
		}
	}
	if scIsNumeric(a) && scIsNumeric(b) {
		return "数"
	}
	return "任意"
}

type scRange struct {
	Lo, HiEx float64
	Label    string
}

func scFixedRange(t string) (scRange, bool) {
	lt, ok := parseLSType(t)
	if !ok || len(lt.Args) != 0 {
		return scRange{}, false
	}
	switch lt.Name {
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
	dt, dok := parseLSType(dst)
	st, sok := parseLSType(src)
	if !dok || !sok {
		return false
	}
	// 可空：可空<T> 接受 空 或 T；可空<T> 不能直接当 T 用。
	if dt.Name == "可空" {
		if len(dt.Args) != 1 {
			return false
		}
		if st.Name == "空" {
			return true
		}
		if st.Name == "可空" && len(st.Args) == 1 {
			return c.assignable(dt.Args[0].String(), st.Args[0].String())
		}
		return c.assignable(dt.Args[0].String(), src)
	}
	if st.Name == "可空" {
		return false
	}
	// 参数化列表：裸「列」表示任意元素；列<T> 协变兼容（只读视角）。
	if dt.Name == "列" {
		if st.Name != "列" || len(dt.Args) > 1 || len(st.Args) > 1 {
			return false
		}
		if len(dt.Args) == 0 || (len(dt.Args) == 1 && scNormType(dt.Args[0].String()) == "任意") {
			return true
		}
		if len(st.Args) == 0 {
			return false
		}
		return c.assignable(dt.Args[0].String(), st.Args[0].String())
	}
	if st.Name == "列" {
		return false
	}
	// 参数化字典：键和值都要兼容。
	if dt.Name == "典" {
		if st.Name != "典" || (len(dt.Args) != 0 && len(dt.Args) != 2) || (len(st.Args) != 0 && len(st.Args) != 2) {
			return false
		}
		if len(dt.Args) == 0 ||
			(scNormType(dt.Args[0].String()) == "任意" && scNormType(dt.Args[1].String()) == "任意") {
			return true
		}
		if len(st.Args) == 0 {
			return false
		}
		return c.assignable(dt.Args[0].String(), st.Args[0].String()) &&
			c.assignable(dt.Args[1].String(), st.Args[1].String())
	}
	if st.Name == "典" {
		return false
	}
	// 2.17：用户泛型类（如 盒子<整数32>）；裸类名按任意实参接受，参数化类逐实参兼容。
	if dt.Name == st.Name && c.classes[dt.Name] != nil {
		cls := c.classes[dt.Name]
		if len(cls.TypeParams) == 0 {
			return len(dt.Args) == 0 && len(st.Args) == 0
		}
		if len(dt.Args) == 0 {
			return true
		}
		if len(st.Args) == 0 || len(dt.Args) != len(st.Args) {
			return false
		}
		for i := range dt.Args {
			if !c.assignable(dt.Args[i].String(), st.Args[i].String()) {
				return false
			}
		}
		return true
	}
	// 其它类型不允许带参数（例如 可空<整数32><...>、数<文> 等）。
	if len(dt.Args) != 0 || len(st.Args) != 0 {
		return false
	}
	dn, sn := dt.Name, st.Name
	if dn == "数" && scIsNumeric(sn) {
		return true
	}
	if dn == "整数" && scIsNumeric(sn) {
		// 普通「数」赋给「整数」在运行时会校验，静态只对常量做取整检查。
		return true
	}
	if scIsFixed(dn) {
		if scIsFixed(sn) {
			dr, _ := scFixedRange(dn)
			sr, _ := scFixedRange(sn)
			return dr.Lo <= sr.Lo && sr.HiEx <= dr.HiEx
		}
		return false // 普通数/未知数要显式用 整数32(...) 之类的转换
	}
	if dn == "对象" && (c.classes[sn] != nil || c.interfaces[sn] != nil) {
		return true
	}
	if c.classes[dn] != nil && c.classes[sn] != nil {
		return c.classIsA(sn, dn)
	}
	if c.interfaces[dn] != nil && c.classes[sn] != nil {
		return c.classIsA(sn, dn)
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
	lt, ok := parseLSType(t)
	if ok && lt.Name == "整数" && len(lt.Args) == 0 {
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
	et, eok := parseLSType(expected)
	if eok {
		// 2.17：期望类型是泛型类且表达式省略了类型实参时，用期望类型补齐构造推断。
		if len(et.Args) > 0 {
			if cls := c.classes[et.Name]; cls != nil && len(cls.TypeParams) == len(et.Args) {
				if ne, ok := expr.(*NewExpr); ok && ne.Class == et.Name && len(ne.TypeArgs) == 0 {
					expArgs := make([]string, len(et.Args))
					for i, a := range et.Args {
						expArgs[i] = a.String()
					}
					info := c.inferNewExpr(ne, expArgs)
					if c.assignable(expected, info.Typ) || scNormType(info.Typ) == expected {
						return
					}
					c.issue(line, "%s要求是「%s」，得到的是「%s」", context, expected, scTypeDisplay(info.Typ))
					return
				}
			}
		}
		// 可空<T>：空字面量直接通过；T 与 可空<U> 按兼容性判断；数值/容器常量再按内层 T 细查。
		if et.Name == "可空" && len(et.Args) == 1 {
			if lit, ok := expr.(*Literal); ok && lit.Val == nil {
				return
			}
			info := c.infer(expr)
			if info.Typ == "" || scNormType(info.Typ) == "任意" {
				return
			}
			if c.assignable(expected, info.Typ) || scNormType(info.Typ) == "空" {
				return
			}
			_, isList := expr.(*ListLit)
			_, isDict := expr.(*DictLit)
			if info.HasNum || isList || isDict {
				c.checkValue(expr, et.Args[0].String(), line, context)
				return
			}
			if _, ok := scNullableInner(info.Typ); ok {
				c.issue(line, "%s要求是「%s」，得到的是「%s」（可能为空，且内层类型不兼容）", context, expected, scTypeDisplay(info.Typ))
				return
			}
			c.issue(line, "%s要求是「%s」，得到的是「%s」", context, expected, scTypeDisplay(info.Typ))
			return
		}
		// 列<T> 字面量：逐元素检查，报错信息能精确到第几个元素。
		if et.Name == "列" && len(et.Args) == 1 {
			if lit, ok := expr.(*ListLit); ok {
				for i, it := range lit.Items {
					c.checkValue(it, et.Args[0].String(), line, fmt.Sprintf("%s的第 %d 个元素", context, i+1))
				}
				return
			}
		}
		// 典<K,V> 字面量：逐键值检查。
		if et.Name == "典" && len(et.Args) == 2 {
			if lit, ok := expr.(*DictLit); ok {
				for i := range lit.Keys {
					c.checkValue(lit.Keys[i], et.Args[0].String(), line, fmt.Sprintf("%s的第 %d 个键", context, i+1))
					c.checkValue(lit.Vals[i], et.Args[1].String(), line, fmt.Sprintf("%s的第 %d 个值", context, i+1))
				}
				return
			}
		}
		// 嵌套可空/容器与非字面量表达式：先推断再比较。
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
	if expected == "整数" {
		if hasNum, ok := c.valueHasNumFits("整数", info); hasNum && !ok {
			c.issue(line, "%s要求是「整数」，常量 %s 不是整数", context, scNumText(info.Num))
			return
		}
	}
	// 可空类型赋给非可空类型时给专门提示，避免用户只看到两个类型名。
	if inner, ok := scNullableInner(info.Typ); ok {
		if expLT, ok2 := parseLSType(expected); !ok2 || expLT.Name != "可空" {
			c.issue(line, "%s要求是「%s」，得到的是「%s」（可能为空，请先判空或用 非空(...)）", context, expected, scTypeDisplay(info.Typ))
			_ = inner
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

type staticFuncEntry struct {
	fn    *FuncDefStmt
	class string
}

func (c *staticChecker) localUnannotatedFuncs(prog *Block) []staticFuncEntry {
	var out []staticFuncEntry
	for _, st := range prog.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			if x.ReturnType == "" {
				out = append(out, staticFuncEntry{fn: x})
			}
		case *ClassDefStmt:
			for _, m := range x.Methods {
				if m.ReturnType == "" {
					out = append(out, staticFuncEntry{fn: m, class: x.Name})
				}
			}
		}
	}
	return out
}

// funcReturnType 返回函数的静态返回类型：显式标注优先，其次查返回值推断。
func (c *staticChecker) funcReturnType(f *FuncDefStmt) string {
	if f == nil {
		return "任意"
	}
	if f.ReturnType != "" {
		return scNormType(f.ReturnType)
	}
	if c.funcReturns != nil {
		if t, ok := c.funcReturns[f]; ok && t != "" {
			return t
		}
	}
	if c.inferred != nil {
		if t, ok := c.inferred[f]; ok && t != "" {
			return t
		}
	}
	return "任意"
}

// inferFunctionReturns 对未标注返回类型的函数做迭代推断：
//   - 先在函数体里收集每个「返」表达式的类型并合并；
//   - 调用另一个未标注函数时用上一轮的推断结果，最多迭代 10 轮直到稳定；
//   - 互相递归且有基准返回值的函数也能收敛；无法确定的最终按「任意」处理。
func (c *staticChecker) inferFunctionReturns(prog *Block) {
	local := c.localUnannotatedFuncs(prog)
	if len(local) == 0 {
		return
	}
	hints := make(map[*FuncDefStmt]string, len(local))
	for _, e := range local {
		hints[e.fn] = scUnknownType
	}
	for iter := 0; iter < 10; iter++ {
		baseReturns := make(map[*FuncDefStmt]string)
		for k, v := range c.funcReturns {
			baseReturns[k] = v
		}
		for _, e := range local {
			baseReturns[e.fn] = hints[e.fn]
		}
		dry := &staticChecker{
			funcs:            c.funcs,
			classes:          c.classes,
			interfaces:       c.interfaces,
			enums:            c.enums,
			globalDecls:      c.globalDecls,
			fieldTypes:       c.fieldTypes,
			inferred:         hints,
			funcReturns:      baseReturns,
			silent:           true,
			collectReturn:    true,
			returnAccum:      map[*FuncDefStmt]string{},
			project:          c.project,
			unit:             c.unit,
			processedImports: c.processedImports,
		}
		// 放一层外层环境，让 lookup 能看到 globalDecls（与正常运行时的环境层数一致）。
		dry.envs = []map[string]*staticVar{{}}
		for _, e := range local {
			dry.currentFunc = e.fn
			dry.checkFunc(e.fn, e.class)
			dry.currentFunc = nil
		}
		changed := false
		for _, e := range local {
			got := dry.returnAccum[e.fn]
			if got == "" {
				got = "空"
			}
			if got != hints[e.fn] {
				hints[e.fn] = got
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for _, e := range local {
		t := hints[e.fn]
		if t == "" || t == scUnknownType {
			t = "任意"
		}
		c.funcReturns[e.fn] = t
		c.inferred[e.fn] = t
		c.inferredCount++
	}
}

// narrowingsFor 从条件表达式提取类型收窄：真分支处理「x != 空」/「非空(x)」，
// 假分支处理「x == 空」。返回变量名 → 收窄后的非空类型。
func (c *staticChecker) narrowingsFor(cond Expr, truth bool) map[string]string {
	out := map[string]string{}
	add := func(name, t string) {
		if inner, ok := scNullableInner(t); ok {
			out[name] = inner
		}
	}
	switch x := cond.(type) {
	case *BinOp:
		eq := x.Op == "==" || x.Op == "等于"
		ne := x.Op == "!=" || x.Op == "不等于"
		if !eq && !ne {
			return out
		}
		var v *Var
		if lv, ok := x.L.(*Var); ok {
			if lit, ok2 := x.R.(*Literal); ok2 && lit.Val == nil {
				v = lv
			}
		}
		if rv, ok := x.R.(*Var); ok {
			if lit, ok2 := x.L.(*Literal); ok2 && lit.Val == nil {
				v = rv
			}
		}
		if v == nil {
			return out
		}
		nonNilBranch := (ne && truth) || (eq && !truth)
		if nonNilBranch {
			if sv := c.lookup(v.Name); sv != nil {
				add(v.Name, sv.Typ)
			}
		}
	case *CallExpr:
		if truth {
			if fv, ok := x.Fn.(*Var); ok && fv.Name == "非空" && len(x.Args) == 1 {
				if av, ok2 := x.Args[0].(*Var); ok2 {
					if sv := c.lookup(av.Name); sv != nil {
						add(av.Name, sv.Typ)
					}
				}
			}
		}
	}
	return out
}

func (c *staticChecker) stmtBlockNarrowed(block *Block, narrow map[string]string) {
	if block == nil {
		return
	}
	c.pushEnv()
	for name, typ := range narrow {
		c.define(name, &staticVar{Typ: typ})
	}
	for _, s := range block.Stmts {
		c.stmt(s)
	}
	c.popEnv()
}

func (c *staticChecker) run(prog *Block) {
	c.envs = append(c.envs, map[string]*staticVar{})
	if c.project != nil && c.unit != nil {
		c.bindImports(prog)
	}
	c.inferFunctionReturns(prog)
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
	// 泛型作用域：类类型参数（方法可用）+ 函数自己的类型参数。
	classParams := []string{}
	if className != "" {
		if cls := c.classes[className]; cls != nil {
			classParams = cls.TypeParams
		}
	}
	if len(classParams) > 0 {
		c.pushTypeParams(classParams)
		defer c.popTypeParams()
	}
	if len(f.TypeParams) > 0 {
		c.pushTypeParams(f.TypeParams)
		defer c.popTypeParams()
	}
	c.pushEnv()
	if className != "" {
		selfTyp := className
		if cls := c.classes[className]; cls != nil && len(cls.TypeParams) > 0 {
			selfTyp = c.classTypeString(cls, cls.TypeParams)
		}
		c.define("自我", &staticVar{Typ: selfTyp})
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
		if cls, args, binds, ok := c.classBaseInfo(objInfo.Typ); ok {
			if !c.classHasMember(cls.Name, x.Field) {
				c.issue(x.Line, "类「%s」没有声明过属性或方法「%s」", cls.Name, x.Field)
			} else if c.explicitFieldTypes[cls.Name] != nil && c.explicitFieldTypes[cls.Name][x.Field] {
				raw := c.fieldTypeOf(cls.Name, x.Field)
				exp := scSubstType(raw, binds, cls.TypeParams, false)
				_ = args
				c.checkValue(x.Val, exp, x.Line, fmt.Sprintf("类「%s」的属性「%s」", cls.Name, x.Field))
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
			narrow := c.narrowingsFor(arm.Cond, true)
			c.stmtBlockNarrowed(arm.Body, narrow)
		}
		if x.Else != nil {
			narrow := map[string]string{}
			if len(x.Arms) == 1 {
				narrow = c.narrowingsFor(x.Arms[0].Cond, false)
			}
			c.stmtBlockNarrowed(x.Else, narrow)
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
		if _, ok := scNullableInner(it.Typ); ok {
			c.issue(x.Line, "「遍历」的对象可能为空（%s），请先用 非空(...) 或判空", scTypeDisplay(it.Typ))
		}
		c.define(x.Name, &staticVar{Typ: scIterElem(it.Typ)})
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
	case *InterfaceDefStmt, *EnumDefStmt, *ExportStmt, *ModuleDeclStmt:
		// 这些声明在收集阶段登记；导出名单在跨模块检查时统一核对。
	case *ImportStmt:
		if c.project != nil && c.unit != nil {
			c.processImportStmt(x)
		}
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
		if c.collectReturn && c.currentFunc != nil {
			typ := "空"
			if x.Val != nil {
				typ = scNormType(c.infer(x.Val).Typ)
				if typ == "" {
					typ = "任意"
				}
			}
			if old := c.returnAccum[c.currentFunc]; old == "" {
				c.returnAccum[c.currentFunc] = typ
			} else {
				c.returnAccum[c.currentFunc] = scMergeTypes(old, typ)
			}
			return
		}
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
		t := scNormType(info.Typ)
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

	// 多变量解构声明：从已知容器推断元素类型，否则按「任意」。
	elem := scIterElem(info.Typ)
	for _, n := range names {
		if old := c.lookup(n); old != nil && old.IsConst && !a.Const {
			c.issue(a.Line, "常量「%s」不能重新赋值", n)
			continue
		}
		c.define(n, &staticVar{Typ: elem, IsConst: a.Const})
	}
}

func (c *staticChecker) checkClass(cls *ClassDefStmt) {
	if len(cls.TypeParams) > 0 {
		c.pushTypeParams(cls.TypeParams)
		defer c.popTypeParams()
	}
	c.pushEnv()
	defer c.popEnv()
	selfTyp := cls.Name
	if len(cls.TypeParams) > 0 {
		selfTyp = c.classTypeString(cls, cls.TypeParams)
	}
	c.define("自我", &staticVar{Typ: selfTyp})
	if c.fieldTypes[cls.Name] == nil {
		c.fieldTypes[cls.Name] = map[string]string{}
	}
	if c.explicitFieldTypes[cls.Name] == nil {
		c.explicitFieldTypes[cls.Name] = map[string]bool{}
	}
	for _, f := range cls.Fields {
		if f.Type != "" {
			c.annotations++
			ft := scNormType(f.Type)
			if !c.knownTypeName(ft) {
				c.issue(f.Line, "类「%s」的属性「%s」使用了未知类型「%s」", cls.Name, f.Name, f.Type)
			}
			c.fieldTypes[cls.Name][f.Name] = ft
			c.explicitFieldTypes[cls.Name][f.Name] = true
			if f.Default != nil {
				c.checkValue(f.Default, ft, f.Line, fmt.Sprintf("类「%s」的属性「%s」默认值", cls.Name, f.Name))
			}
		} else if f.Default != nil {
			it := c.infer(f.Default)
			if t := scNormType(it.Typ); t != "" && t != "任意" {
				c.fieldTypes[cls.Name][f.Name] = t
			}
		}
	}
	for _, m := range cls.Methods {
		c.checkFunc(m, cls.Name)
	}
}

// fieldTypeOf 查类（含父类）字段的静态类型；查不到返回「任意」。
func (c *staticChecker) fieldTypeOf(className, field string) string {
	for cur := className; cur != ""; {
		if m := c.fieldTypes[cur]; m != nil {
			if t, ok := m[field]; ok {
				return t
			}
		}
		cls := c.classes[cur]
		if cls == nil {
			break
		}
		cur = cls.Parent
	}
	return "任意"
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
			if it.HasNum && (x.Op == "-" || x.Op == "+") {
				num := it.Num
				if x.Op == "-" {
					num = -num
				}
				return staticInfo{Typ: "数", HasNum: true, Num: num}
			}
			return staticInfo{Typ: "数"}
		}
		return staticInfo{Typ: "任意"}
	case *ListLit:
		elem := ""
		for _, it := range x.Items {
			info := c.infer(it)
			elem = scMergeTypes(elem, info.Typ)
		}
		if elem == "" {
			elem = "任意"
		}
		return staticInfo{Typ: "列<" + elem + ">"}
	case *DictLit:
		kt, vt := "", ""
		for i := range x.Keys {
			ki := c.infer(x.Keys[i])
			vi := c.infer(x.Vals[i])
			kt = scMergeTypes(kt, ki.Typ)
			vt = scMergeTypes(vt, vi.Typ)
		}
		if kt == "" {
			kt = "任意"
		}
		if vt == "" {
			vt = "任意"
		}
		return staticInfo{Typ: "典<" + kt + "," + vt + ">"}
	case *IndexExpr:
		obj := c.infer(x.Obj)
		c.infer(x.Idx)
		if _, ok := scNullableInner(obj.Typ); ok {
			c.issue(x.Line, "类型「%s」可能为空，不能直接下标取值", scTypeDisplay(obj.Typ))
			return staticInfo{Typ: "任意"}
		}
		lt, ok := parseLSType(obj.Typ)
		if ok {
			switch lt.Name {
			case "文":
				return staticInfo{Typ: "文"}
			case "列":
				if len(lt.Args) == 1 {
					return staticInfo{Typ: lt.Args[0].String()}
				}
				return staticInfo{Typ: "任意"}
			case "典":
				if len(lt.Args) == 2 {
					return staticInfo{Typ: lt.Args[1].String()}
				}
				return staticInfo{Typ: "任意"}
			case "数", "真假", "空", "整数8", "整数16", "整数32", "整数64", "无符号8", "无符号16", "无符号32", "无符号64":
				c.issue(x.Line, "类型「%s」不能用下标取值", scTypeDisplay(obj.Typ))
			}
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
		if _, ok := scNullableInner(obj.Typ); ok {
			c.issue(x.Line, "类型「%s」可能为空，不能直接切片", scTypeDisplay(obj.Typ))
			return staticInfo{Typ: "任意"}
		}
		if lt, ok := parseLSType(obj.Typ); ok {
			switch lt.Name {
			case "文":
				return staticInfo{Typ: "文"}
			case "列":
				if len(lt.Args) == 1 {
					return staticInfo{Typ: "列<" + lt.Args[0].String() + ">"}
				}
				return staticInfo{Typ: "列"}
			}
		}
		return staticInfo{Typ: "任意"}
	case *CallExpr:
		return c.inferCall(x)
	case *MemberExpr:
		return c.inferMember(x)
	case *NewExpr:
		return c.inferNewExpr(x, nil)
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
			c.define(x.Var, &staticVar{Typ: scIterElem(it.Typ)})
		}
		ei := c.infer(x.Elm)
		if x.Cond != nil {
			c.infer(x.Cond)
		}
		et := scNormType(ei.Typ)
		if et == "" {
			et = "任意"
		}
		return staticInfo{Typ: "列<" + et + ">"}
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
			c.define(x.Var, &staticVar{Typ: scIterElem(it.Typ)})
		}
		ki := c.infer(x.Key)
		vi := c.infer(x.Val)
		if x.Cond != nil {
			c.infer(x.Cond)
		}
		kt, vt := scNormType(ki.Typ), scNormType(vi.Typ)
		if kt == "" {
			kt = "任意"
		}
		if vt == "" {
			vt = "任意"
		}
		return staticInfo{Typ: "典<" + kt + "," + vt + ">"}
	}
	return staticInfo{Typ: "任意"}
}

func (c *staticChecker) inferBinOp(x *BinOp, l, r staticInfo) staticInfo {
	lt, rt := scNormType(l.Typ), scNormType(r.Typ)
	known := func(t string) bool { return t != "" && t != "任意" }
	isObj := func(t string) bool { return c.classes[t] != nil || c.interfaces[t] != nil }
	skipNullCheck := x.Op == "==" || x.Op == "!=" || x.Op == "&&" || x.Op == "||" || x.Op == "且" || x.Op == "或"
	if !skipNullCheck {
		if _, ok := scNullableInner(lt); ok {
			c.issue(x.Line, "运算「%s」的左边可能为空（%s），请先判空或用 非空(...)", x.Op, scTypeDisplay(lt))
			return staticInfo{Typ: "任意"}
		}
		if _, ok := scNullableInner(rt); ok {
			c.issue(x.Line, "运算「%s」的右边可能为空（%s），请先判空或用 非空(...)", x.Op, scTypeDisplay(rt))
			return staticInfo{Typ: "任意"}
		}
	}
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
			if len(fn.TypeParams) > 0 {
				display := fmt.Sprintf("调用函数「%s」", fn.Name)
				binds := c.inferGenericBindings(display, fn.TypeParams, fn.Params, x.Args, x.Line)
				callParams := c.substituteParams(fn.Params, fn.TypeParams, binds)
				c.checkCallArgs(fn.Name, callParams, x.Args, x.Line, display)
				ret := scSubstType(c.funcReturnType(fn), binds, fn.TypeParams, true)
				return staticInfo{Typ: ret}
			}
			c.checkCallArgs(fn.Name, fn.Params, x.Args, x.Line, fmt.Sprintf("调用函数「%s」", fn.Name))
			return staticInfo{Typ: c.funcReturnType(fn)}
		}
		if bt, handled := c.inferBuiltinCall(v.Name, x.Args, x.Line); handled {
			return bt
		}
		// 变量里存函数：不深入检查参数，仍然检查实参表达式。
		for _, a := range x.Args {
			c.infer(a)
		}
		return staticInfo{Typ: "任意"}
	}

	// 方法调用：对象类型已知是类/接口/模块时检查签名。
	if m, ok := x.Fn.(*MemberExpr); ok {
		if mi, handled := c.inferModuleCall(m, x.Args, x.Line); handled {
			return mi
		}
		obj := c.infer(m.Obj)
		ot := scNormType(obj.Typ)
		if _, isNull := scNullableInner(ot); isNull {
			c.issue(x.Line, "类型「%s」可能为空，不能直接调用方法「%s」", scTypeDisplay(ot), m.Name)
			for _, a := range x.Args {
				c.infer(a)
			}
			return staticInfo{Typ: "任意"}
		}
		lt, ltOK := parseLSType(ot)
		var cls *ClassDefStmt
		if ltOK {
			cls = c.classes[lt.Name]
		}
		if cls != nil {
			if meth := c.findMethod(cls.Name, m.Name); meth != nil {
				classBinds := map[string]string{}
				for i, tp := range cls.TypeParams {
					if i < len(lt.Args) {
						classBinds[tp] = lt.Args[i].String()
					} else {
						classBinds[tp] = "任意"
					}
				}
				preParams := c.substituteParams(meth.Params, cls.TypeParams, classBinds)
				retRaw := c.funcReturnType(meth)
				binds := map[string]string{}
				for k, v := range classBinds {
					binds[k] = v
				}
				allTP := cls.TypeParams
				if len(meth.TypeParams) > 0 {
					mb := c.inferGenericBindings(fmt.Sprintf("调用方法「%s.%s」", cls.Name, m.Name), meth.TypeParams, preParams, x.Args, x.Line)
					for k, v := range mb {
						binds[k] = v
					}
					allTP = scMergeParamLists(cls.TypeParams, meth.TypeParams)
				}
				callParams := c.substituteParams(meth.Params, allTP, binds)
				c.checkCallArgs(cls.Name+"."+m.Name, callParams, x.Args, x.Line, fmt.Sprintf("调用方法「%s.%s」", cls.Name, m.Name))
				ret := scSubstType(retRaw, binds, allTP, true)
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

// inferNewExpr 推断「新建 类(...)」的类型，支持 2.17 泛型类：
//   - 显式类型实参：新建 盒子<整数32>(...)
//   - 省略时从构造参数推断；赋值/传参场景还会从期望类型补齐（expectedArgs）。
func (c *staticChecker) inferNewExpr(x *NewExpr, expectedArgs []string) staticInfo {
	cls := c.classes[x.Class]
	if cls == nil {
		if len(x.TypeArgs) > 0 {
			c.issue(x.Line, "类「%s」不存在，不能写类型实参", x.Class)
		}
		for _, a := range x.Args {
			c.infer(a)
		}
		return staticInfo{Typ: "任意"}
	}
	if len(cls.TypeParams) == 0 {
		if len(x.TypeArgs) > 0 {
			c.issue(x.Line, "类「%s」不是泛型类，不能写类型实参", x.Class)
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
	}

	typeArgs := []string{}
	if len(x.TypeArgs) > 0 {
		if len(x.TypeArgs) != len(cls.TypeParams) {
			c.issue(x.Line, "泛型类「%s」需要 %d 个类型实参，给了 %d 个", cls.Name, len(cls.TypeParams), len(x.TypeArgs))
		}
		for i, ta := range x.TypeArgs {
			t := scNormType(ta)
			if !c.knownTypeName(t) {
				c.issue(x.Line, "泛型类「%s」的第 %d 个类型实参「%s」不是已知类型", cls.Name, i+1, ta)
			}
			if i < len(cls.TypeParams) {
				typeArgs = append(typeArgs, t)
			}
		}
		for len(typeArgs) < len(cls.TypeParams) {
			typeArgs = append(typeArgs, "任意")
		}
	} else if len(expectedArgs) == len(cls.TypeParams) {
		for _, ta := range expectedArgs {
			typeArgs = append(typeArgs, scNormType(ta))
		}
	} else {
		ctor := c.findMethod(cls.Name, "构造")
		if ctor != nil {
			binds := c.inferGenericBindings(fmt.Sprintf("新建「%s」", cls.Name), cls.TypeParams, ctor.Params, x.Args, x.Line)
			for _, tp := range cls.TypeParams {
				if b := binds[tp]; b != "" {
					typeArgs = append(typeArgs, b)
				} else {
					typeArgs = append(typeArgs, "任意")
				}
			}
		} else {
			for range cls.TypeParams {
				typeArgs = append(typeArgs, "任意")
			}
		}
	}
	binds := map[string]string{}
	for i, tp := range cls.TypeParams {
		binds[tp] = typeArgs[i]
	}
	if ctor := c.findMethod(cls.Name, "构造"); ctor != nil {
		callParams := c.substituteParams(ctor.Params, cls.TypeParams, binds)
		if len(ctor.TypeParams) > 0 {
			// 构造函数自身也声明了类型参数：在类类型实参已代入的参数上继续推断。
			pre := c.inferGenericBindings(fmt.Sprintf("新建「%s」的构造", cls.Name), ctor.TypeParams, callParams, x.Args, x.Line)
			for k, v := range pre {
				binds[k] = v
			}
			allTP := scMergeParamLists(cls.TypeParams, ctor.TypeParams)
			callParams = c.substituteParams(ctor.Params, allTP, binds)
		}
		c.checkCallArgs(cls.Name, callParams, x.Args, x.Line, fmt.Sprintf("新建「%s」的构造参数", cls.Name))
	} else {
		if len(x.Args) > 0 {
			c.issue(x.Line, "类「%s」没有定义「构造」，不能给 %d 个参数", x.Class, len(x.Args))
		}
		for _, a := range x.Args {
			c.infer(a)
		}
	}
	return staticInfo{Typ: c.classTypeString(cls, typeArgs)}
}

func (c *staticChecker) inferMember(x *MemberExpr) staticInfo {
	if mi, handled := c.inferModuleMember(x); handled {
		return mi
	}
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
	if _, isNull := scNullableInner(ot); isNull {
		c.issue(x.Line, "类型「%s」可能为空，不能直接访问成员「%s」", scTypeDisplay(ot), x.Name)
		return staticInfo{Typ: "任意"}
	}
	if cls, _, binds, ok := c.classBaseInfo(ot); ok {
		if c.classHasMember(cls.Name, x.Name) {
			if c.findMethod(cls.Name, x.Name) != nil {
				return staticInfo{Typ: "法"}
			}
			ft := c.fieldTypeOf(cls.Name, x.Name)
			ft = scSubstType(ft, binds, cls.TypeParams, true)
			return staticInfo{Typ: ft}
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

type scBuiltinSig struct {
	Min, Max int
	Params   []string // 对应位置的参数期望类型；空串/「任意」只推断不强制
	Ret      string
}

var scBuiltinSigs = map[string]scBuiltinSig{
	"长度":       {1, 1, []string{""}, "数"},
	"转数":       {1, 1, []string{""}, "数"},
	"转文":       {1, 1, []string{""}, "文"},
	"范围":       {1, 3, []string{"数", "数", "数"}, "列<数>"},
	"绝对":       {1, 1, []string{"数"}, "数"},
	"取整":       {1, 1, []string{"数"}, "数"},
	"平方根":      {1, 1, []string{"数"}, "数"},
	"随机":       {2, 2, []string{"数", "数"}, "数"},
	"时间":       {0, 0, nil, "数"},
	"类型":       {1, 1, []string{""}, "文"},
	"字符":       {1, 1, []string{"数"}, "文"},
	"编码":       {1, 1, []string{"文"}, "数"},
	"读文":       {1, 1, []string{"文"}, "文"},
	"写文":       {2, 2, []string{"文", "任意"}, "空"},
	"版本":       {0, 0, nil, "文"},
	"引擎版本":     {0, 0, nil, "文"},
	"版本比较":     {2, 2, []string{"文", "文"}, "数"},
	"系统名称":     {0, 0, nil, "文"},
	"处理器架构":    {0, 0, nil, "文"},
	"Win32可用":  {0, 0, nil, "真假"},
	"Win32进程号": {0, 0, nil, "数"},
	"包含":       {2, 2, nil, "真假"},
	"查找":       {2, 2, nil, "数"},
	"切片":       {2, 3, nil, "任意"},
	"排序":       {1, 1, []string{""}, "列"},
	"反转":       {1, 1, []string{""}, "任意"},
	"附加":       {2, 2, nil, "列"},
	"插入":       {3, 3, nil, "列"},
	"删除":       {1, 2, nil, "任意"},
	"移出":       {1, 1, []string{""}, "任意"},
	"求和":       {1, 1, []string{""}, "数"},
	"最大":       {1, 1, []string{""}, "任意"},
	"最小":       {1, 1, []string{""}, "任意"},
	"整数8":      {1, 1, []string{"数"}, "整数8"},
	"整数16":     {1, 1, []string{"数"}, "整数16"},
	"整数32":     {1, 1, []string{"数"}, "整数32"},
	"整数64":     {1, 1, []string{"数"}, "整数64"},
	"无符号8":     {1, 1, []string{"数"}, "无符号8"},
	"无符号16":    {1, 1, []string{"数"}, "无符号16"},
	"无符号32":    {1, 1, []string{"数"}, "无符号32"},
	"无符号64":    {1, 1, []string{"数"}, "无符号64"},
}

// inferBuiltinCall 检查内置函数调用：已知签名检查参数个数/类型并返回静态类型。
// 第二个返回值表示名字是否是「已登记返回类型」的内置函数；未知名字返回 false，
// 由调用方按动态函数继续处理。
func (c *staticChecker) inferBuiltinCall(name string, args []Expr, line int) (staticInfo, bool) {
	if name == "非空" {
		if len(args) < 1 || len(args) > 2 {
			c.issue(line, "内置函数「非空」需要 1 到 2 个参数，给了 %d 个", len(args))
			for _, a := range args {
				c.infer(a)
			}
			return staticInfo{Typ: "任意"}, true
		}
		a0 := c.infer(args[0])
		var a1 staticInfo
		if len(args) == 2 {
			a1 = c.infer(args[1])
		}
		t0 := scNormType(a0.Typ)
		if inner, ok := scNullableInner(t0); ok {
			if len(args) == 2 {
				c.checkValue(args[1], inner, line, "调用内置函数「非空」的默认值")
			}
			return staticInfo{Typ: inner}, true
		}
		if t0 == "空" {
			if len(args) == 2 {
				return staticInfo{Typ: scNormType(a1.Typ)}, true
			}
			return staticInfo{Typ: "任意"}, true
		}
		return staticInfo{Typ: t0}, true
	}
	if sig, ok := scBuiltinSigs[name]; ok {
		if len(args) < sig.Min {
			c.issue(line, "调用内置函数「%s」至少需要 %d 个参数，给了 %d 个", name, sig.Min, len(args))
		}
		if len(args) > sig.Max {
			c.issue(line, "调用内置函数「%s」最多接受 %d 个参数，给了 %d 个", name, sig.Max, len(args))
		}
		for i, a := range args {
			if i < len(sig.Params) && sig.Params[i] != "" && sig.Params[i] != "任意" {
				c.checkValue(a, sig.Params[i], line, fmt.Sprintf("调用内置函数「%s」第 %d 个参数", name, i+1))
			} else {
				c.infer(a)
			}
		}
		return staticInfo{Typ: sig.Ret}, true
	}
	if bt, ok := scBuiltinReturn(name); ok {
		for _, a := range args {
			c.infer(a)
		}
		return staticInfo{Typ: bt}, true
	}
	return staticInfo{}, false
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
