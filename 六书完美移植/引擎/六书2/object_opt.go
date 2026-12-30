package main

// 六书 2.8 原生编译性能优化（对象/方法直调）：
//  - 对顶层无继承、字段默认值全是数字常量（≤8 个）的类，生成「数值对象」快速表示：
//    Object.Fast=true，字段存在 Object.Nums 固定槽位里，不分配 map、不装箱。
//  - 对构造/方法体做受限数值分析：只含数字参数/局部变量、自我.字段读写、算术/比较/条件/返回，
//    能证明每次调用都走数值语义时生成原生 Go 函数直接操作 self.Nums。
//  - 调用点（成员调用、接口方法调用）生成带运行时守卫的分派函数：接收者是该类的 Fast 对象
//    才直调 Go 函数；其他对象、非数字实参一律回退通用 ev.callValue/ev.getMember，保持动态语义。
//  - 若 Fast 对象被写入非数字或交给通用代码，setFieldValue/demoteFields 自动降级回普通 map。

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

type nFastMethod struct {
	Name       string
	IsCtor     bool
	Params     []Param
	RetType    string
	Body       *Block
	FnGo       string
	GoParams   []string
	LocalGo    map[string]string // 六书局部名 -> Go 局部名
	LocalOrder []string
	BodyGo     string
	Class      *nFastClass
}

type nFastClass struct {
	Name      string
	Stmt      *ClassDefStmt
	Fields    []string
	FieldIdx  map[string]int
	Defaults  []float64
	HasCtor   bool
	Ctor      *nFastMethod
	Methods   map[string]*nFastMethod
	MethodOrd []string
	GlobalVar string
	NewGo     string
	Direct    map[string]string
}

type nFastClassRef struct {
	Cls *nFastClass
	M   *nFastMethod
}

// constNumExpr 只接受数字字面量和一元正负号（字段默认值）。
func constNumExpr(e Expr) (float64, bool) {
	switch x := e.(type) {
	case *Literal:
		if f, ok := x.Val.(float64); ok {
			return f, true
		}
	case *UnaryOp:
		if x.Op == "-" || x.Op == "+" {
			f, ok := constNumExpr(x.X)
			if !ok {
				return 0, false
			}
			if x.Op == "-" {
				return -f, true
			}
			return f, true
		}
	}
	return 0, false
}

func fastParamTypeOK(t string) bool {
	return t == "" || t == "数" || t == "数字"
}

func fastReturnTypeOK(t string) bool {
	return t == "" || t == "数" || t == "数字"
}

// prepareFastClasses：在 genTop 之前找出可特化的数值类，生成全局类指针、快构造、快方法和分派函数。
func (g *nativeGen) prepareFastClasses(b *Block) {
	if g.fastClasses == nil {
		g.fastClasses = map[string]*nFastClass{}
	}
	g.fastClassByStmt = map[*ClassDefStmt]*nFastClass{}
	g.fastDispatch = map[string]string{}
	if g.fastByKey == nil {
		g.fastByKey = map[string][]nFastClassRef{}
	}

	// 顶层名字计数（重复定义/普通赋值同名都跳过，避免动态改类名）
	topCount := map[string]int{}
	addTop := func(n string) {
		if n != "" {
			topCount[n]++
		}
	}
	assigned := map[string]bool{}
	collectAssignedBlock(b, assigned)
	for n := range assigned {
		addTop(n)
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			addTop(x.Name)
		case *ClassDefStmt:
			addTop(x.Name)
		case *EnumDefStmt:
			addTop(x.Name)
		case *InterfaceDefStmt:
			addTop(x.Name)
		case *ImportStmt:
			if x.Alias != "" {
				addTop(x.Alias)
			}
			for _, n := range x.Names {
				addTop(n)
			}
		}
	}

	var classes []*nFastClass
	for _, st := range b.Stmts {
		cd, ok := st.(*ClassDefStmt)
		if !ok || cd.Parent != "" {
			continue
		}
		if topCount[cd.Name] != 1 {
			continue
		}
		if len(cd.Fields) == 0 || len(cd.Fields) > nFastMaxFields {
			continue
		}
		fc := &nFastClass{Name: cd.Name, Stmt: cd, FieldIdx: map[string]int{}, Methods: map[string]*nFastMethod{}, Direct: map[string]string{}, GlobalVar: "nCls_" + hexID(cd.Name)}
		okFields := true
		for i, f := range cd.Fields {
			if _, dup := fc.FieldIdx[f.Name]; dup {
				okFields = false
				break
			}
			v, okv := constNumExpr(f.Default)
			if !okv {
				okFields = false
				break
			}
			fc.FieldIdx[f.Name] = i
			fc.Fields = append(fc.Fields, f.Name)
			fc.Defaults = append(fc.Defaults, v)
		}
		if !okFields {
			continue
		}
		// 方法分析
		for _, m := range cd.Methods {
			if m.Name == "构造" {
				if fc.HasCtor {
					continue
				}
				if rt := m.ReturnType; !(rt == "" || rt == "空") {
					continue
				}
				if fm := tryBuildFastMethod(g, fc, m, true); fm != nil {
					fc.HasCtor = true
					fc.Ctor = fm
				}
				continue
			}
			if !fastReturnTypeOK(m.ReturnType) {
				continue
			}
			if fm := tryBuildFastMethod(g, fc, m, false); fm != nil {
				fc.Methods[m.Name] = fm
				fc.MethodOrd = append(fc.MethodOrd, m.Name)
			}
		}
		if !fc.HasCtor {
			// 没有构造：仅当 0 个参数时可用快构造（默认值已全是数字）
		}
		fc.NewGo = "nNewF_" + hexID(fc.Name)
		classes = append(classes, fc)
		g.fastClasses[fc.Name] = fc
		g.fastClassByStmt[cd] = fc
	}
	if len(classes) == 0 {
		return
	}
	sort.Slice(classes, func(i, j int) bool { return classes[i].Name < classes[j].Name })

	var defs strings.Builder
	// 1. 全局类指针
	for _, fc := range classes {
		fmt.Fprintf(&defs, "var %s *Class\n", fc.GlobalVar)
	}
	// 2. 快构造
	for _, fc := range classes {
		defs.WriteString(emitFastNew(fc))
		defs.WriteString("\n")
	}
	// 3. 快方法本体
	for _, fc := range classes {
		if fc.Ctor != nil {
			defs.WriteString(emitFastMethodCode(fc.Ctor))
			defs.WriteString("\n")
		}
		for _, mn := range fc.MethodOrd {
			defs.WriteString(emitFastMethodCode(fc.Methods[mn]))
			defs.WriteString("\n")
		}
	}
	// 3.5 静态变量直调 helper（接收 *Object，不用接口装箱/类型断言）
	for _, fc := range classes {
		for _, mn := range fc.MethodOrd {
			fm := fc.Methods[mn]
			arity := len(fm.Params)
			helper := "nfo_" + hexID(fc.Name+"\x00"+mn)
			fc.Direct[mn] = helper
			pd := []string{"ev *Evaluator", "o *Object"}
			for i := 0; i < arity; i++ {
				pd = append(pd, fmt.Sprintf("a%d float64", i))
			}
			pd = append(pd, "line int")
			callArgs := []string{"o"}
			for i := 0; i < arity; i++ {
				callArgs = append(callArgs, fmt.Sprintf("a%d", i))
			}
			vals := make([]string, 0, arity)
			for i := 0; i < arity; i++ {
				vals = append(vals, fmt.Sprintf("a%d", i))
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "func %s(%s) float64 {\n", helper, strings.Join(pd, ", "))
			fmt.Fprintf(&sb, "\tif o != nil && o.Fast && o.Class == %s {\n\t\treturn %s(%s)\n\t}\n", fc.GlobalVar, fm.FnGo, strings.Join(callArgs, ", "))
			fmt.Fprintf(&sb, "\tvar recv Value\n\tif o != nil { recv = o }\n")
			fmt.Fprintf(&sb, "\treturn nMustNum(ev.callValue(ev.getMember(recv, %q, line), []Value{%s}, line), line)\n}\n\n", mn, strings.Join(vals, ", "))
			defs.WriteString(sb.String())
		}
	}
	// 4. 按 (方法名, 实参个数) 分组生成运行时守卫分派函数
	group := map[string][]nFastClassRef{}
	for _, fc := range classes {
		for _, mn := range fc.MethodOrd {
			fm := fc.Methods[mn]
			key := mn + "\x00" + strconv.Itoa(len(fm.Params))
			group[key] = append(group[key], nFastClassRef{Cls: fc, M: fm})
		}
	}
	var keys []string
	for k := range group {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		refs := group[key]
		name := strings.SplitN(key, "\x00", 2)[0]
		arity, _ := strconv.Atoi(strings.SplitN(key, "\x00", 2)[1])
		helper := "nfm_" + hexID(key)
		g.fastDispatch[key] = helper
		paramDecl := []string{"ev *Evaluator", "recv Value"}
		for i := 0; i < arity; i++ {
			paramDecl = append(paramDecl, fmt.Sprintf("a%d float64", i))
		}
		paramDecl = append(paramDecl, "line int")
		var sb strings.Builder
		fmt.Fprintf(&sb, "func %s(%s) float64 {\n", helper, strings.Join(paramDecl, ", "))
		fmt.Fprintf(&sb, "\tif o, ok := recv.(*Object); ok && o.Fast {\n")
		if len(refs) == 1 {
			ref := refs[0]
			callArgs := make([]string, 0, arity+1)
			callArgs = append(callArgs, "o")
			for i := 0; i < arity; i++ {
				callArgs = append(callArgs, fmt.Sprintf("a%d", i))
			}
			fmt.Fprintf(&sb, "\t\tif o.Class == %s {\n\t\t\treturn %s(%s)\n\t\t}\n", ref.Cls.GlobalVar, ref.M.FnGo, strings.Join(callArgs, ", "))
		} else {
			fmt.Fprintf(&sb, "\t\tswitch o.Class {\n")
			for _, ref := range refs {
				callArgs := make([]string, 0, arity+1)
				callArgs = append(callArgs, "o")
				for i := 0; i < arity; i++ {
					callArgs = append(callArgs, fmt.Sprintf("a%d", i))
				}
				fmt.Fprintf(&sb, "\t\tcase %s:\n\t\t\treturn %s(%s)\n", ref.Cls.GlobalVar, ref.M.FnGo, strings.Join(callArgs, ", "))
			}
			fmt.Fprintf(&sb, "\t\t}\n")
		}
		sb.WriteString("\t}\n")
		vals := make([]string, 0, arity)
		for i := 0; i < arity; i++ {
			vals = append(vals, fmt.Sprintf("a%d", i))
		}
		fmt.Fprintf(&sb, "\treturn nMustNum(ev.callValue(ev.getMember(recv, %q, line), []Value{%s}, line), line)\n}\n\n", name, strings.Join(vals, ", "))
		defs.WriteString(sb.String())
	}
	g.typedDefs += defs.String()
}

func emitFastNew(fc *nFastClass) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s(ev *Evaluator, env *Env, args []Value, line int) *Object {\n", fc.NewGo)
	fmt.Fprintf(&sb, "\tif %s == nil {\n\t\treturn nNewObj(ev, env, %q, args, line)\n\t}\n", fc.GlobalVar, fc.Name)
	paramCount := 0
	if fc.Ctor != nil {
		paramCount = len(fc.Ctor.Params)
	}
	fmt.Fprintf(&sb, "\tif len(args) != %d {\n\t\treturn nNewObj(ev, env, %q, args, line)\n\t}\n", paramCount, fc.Name)
	callArgs := make([]string, 0, paramCount+1)
	callArgs = append(callArgs, "o")
	for i := 0; i < paramCount; i++ {
		fmt.Fprintf(&sb, "\t_a%d, _ok%d := args[%d].(float64)\n\tif !_ok%d {\n\t\treturn nNewObj(ev, env, %q, args, line)\n\t}\n", i, i, i, i, fc.Name)
		callArgs = append(callArgs, fmt.Sprintf("_a%d", i))
	}
	numDefs := make([]string, len(fc.Fields))
	for i, v := range fc.Defaults {
		numDefs[i] = fmtNum(v)
	}
	fmt.Fprintf(&sb, "\to := &Object{Class: %s, Fast: true, Nums: [4]float64{%s}}\n", fc.GlobalVar, strings.Join(numDefs, ", "))
	if fc.Ctor != nil {
		fmt.Fprintf(&sb, "\t%s(%s)\n", fc.Ctor.FnGo, strings.Join(callArgs, ", "))
	}
	sb.WriteString("\treturn o\n}\n")
	return sb.String()
}

type nFastGen struct {
	g       *nativeGen
	fc      *nFastClass
	fm      *nFastMethod
	sb      strings.Builder
	params  map[string]string
	locals  map[string]string
	localOk bool
}

func (fg *nFastGen) expr(e Expr, assigned map[string]bool) (string, bool) {
	switch x := e.(type) {
	case *Literal:
		if f, ok := x.Val.(float64); ok {
			return "float64(" + fmtNum(f) + ")", true
		}
	case *Var:
		if goName, ok := fg.params[x.Name]; ok {
			return goName, true
		}
		if goName, ok := fg.locals[x.Name]; ok && assigned[x.Name] {
			return goName, true
		}
	case *UnaryOp:
		if x.Op == "-" || x.Op == "+" {
			a, ok := fg.expr(x.X, assigned)
			if !ok {
				return "", false
			}
			if x.Op == "-" {
				return "(-" + a + ")", true
			}
			return "(+" + a + ")", true
		}
	case *BinOp:
		switch x.Op {
		case "+", "-", "*", "/", "//", "%", "**":
			a, oka := fg.expr(x.L, assigned)
			if !oka {
				return "", false
			}
			b, okb := fg.expr(x.R, assigned)
			if !okb {
				return "", false
			}
			switch x.Op {
			case "+":
				return "(" + a + " + " + b + ")", true
			case "-":
				return "(" + a + " - " + b + ")", true
			case "*":
				return "(" + a + " * " + b + ")", true
			case "/":
				return fmt.Sprintf("nDivNum(%s, %s, %d)", a, b, x.Line), true
			case "//":
				return fmt.Sprintf("nFloorDivNum(%s, %s, %d)", a, b, x.Line), true
			case "%":
				return fmt.Sprintf("nModNum(%s, %s, %d)", a, b, x.Line), true
			case "**":
				return "math.Pow(" + a + ", " + b + ")", true
			}
		}
	case *MemberExpr:
		if v, ok := x.Obj.(*Var); ok && v.Name == "自我" {
			if idx, ok := fg.fc.FieldIdx[x.Name]; ok {
				return fmt.Sprintf("self.Nums[%d]", idx), true
			}
		}
	}
	return "", false
}

func (fg *nFastGen) cond(e Expr, assigned map[string]bool) (string, bool) {
	switch x := e.(type) {
	case *Literal:
		if b, ok := x.Val.(bool); ok {
			if b {
				return "true", true
			}
			return "false", true
		}
	case *UnaryOp:
		if x.Op == "!" {
			a, ok := fg.cond(x.X, assigned)
			if ok {
				return "(!" + a + ")", true
			}
		}
	case *BinOp:
		switch x.Op {
		case "&&", "||":
			a, oka := fg.cond(x.L, assigned)
			if !oka {
				return "", false
			}
			b, okb := fg.cond(x.R, assigned)
			if !okb {
				return "", false
			}
			return "(" + a + " " + x.Op + " " + b + ")", true
		case "<", ">", "<=", ">=", "==", "!=":
			a, oka := fg.expr(x.L, assigned)
			if !oka {
				return "", false
			}
			b, okb := fg.expr(x.R, assigned)
			if !okb {
				return "", false
			}
			return "(" + a + " " + x.Op + " " + b + ")", true
		}
	}
	if a, ok := fg.expr(e, assigned); ok {
		return "(" + a + " != 0)", true
	}
	return "", false
}

// stmts 返回 (新的确定赋值集合, 本块是否所有路径都已返回, 是否成功)。生成到 fg.sb。
func (fg *nFastGen) stmts(stmts []Stmt, assigned map[string]bool, ind string) (map[string]bool, bool, bool) {
	cur := map[string]bool{}
	for k, v := range assigned {
		cur[k] = v
	}
	for _, st := range stmts {
		switch x := st.(type) {
		case *AssignStmt:
			if x.Const || x.Destructure || len(x.Names) > 0 {
				return nil, false, false
			}
			name := x.Name
			if name == "自我" || name == "父" {
				return nil, false, false
			}
			val, ok := fg.expr(x.Val, cur)
			if !ok {
				return nil, false, false
			}
			if gn, isParam := fg.params[name]; isParam {
				fmt.Fprintf(&fg.sb, "%s%s = %s\n", ind, gn, val)
				cur[name] = true
				continue
			}
			gn, exists := fg.locals[name]
			if !exists {
				gn = "_l_" + hexID(name)
				fg.locals[name] = gn
				fg.localOk = true
			}
			fmt.Fprintf(&fg.sb, "%s%s = %s\n", ind, gn, val)
			cur[name] = true
		case *SetFieldStmt:
			v, ok := x.Obj.(*Var)
			if !ok || v.Name != "自我" {
				return nil, false, false
			}
			idx, ok := fg.fc.FieldIdx[x.Field]
			if !ok {
				return nil, false, false
			}
			val, ok := fg.expr(x.Val, cur)
			if !ok {
				return nil, false, false
			}
			fmt.Fprintf(&fg.sb, "%sself.Nums[%d] = %s\n", ind, idx, val)
		case *ReturnStmt:
			if fg.fm.IsCtor {
				if x.Val != nil {
					return nil, false, false
				}
				fmt.Fprintf(&fg.sb, "%sreturn\n", ind)
				return cur, true, true
			}
			if x.Val == nil {
				return nil, false, false
			}
			val, ok := fg.expr(x.Val, cur)
			if !ok {
				return nil, false, false
			}
			fmt.Fprintf(&fg.sb, "%sreturn %s\n", ind, val)
			return cur, true, true
		case *IfStmt:
			if len(x.Arms) == 0 {
				return nil, false, false
			}
			var armOut []map[string]bool
			allTerm := true
			first := true
			for _, arm := range x.Arms {
				cond, ok := fg.cond(arm.Cond, cur)
				if !ok {
					return nil, false, false
				}
				if first {
					fmt.Fprintf(&fg.sb, "%sif %s {\n", ind, cond)
					first = false
				} else {
					fmt.Fprintf(&fg.sb, "%s} else if %s {\n", ind, cond)
				}
				sub := map[string]bool{}
				for k, v := range cur {
					sub[k] = v
				}
				out, term, ok := fg.stmts(arm.Body.Stmts, sub, ind+"\t")
				if !ok {
					return nil, false, false
				}
				armOut = append(armOut, out)
				if !term {
					allTerm = false
				}
			}
			if x.Else != nil {
				fmt.Fprintf(&fg.sb, "%s} else {\n", ind)
				sub := map[string]bool{}
				for k, v := range cur {
					sub[k] = v
				}
				out, term, ok := fg.stmts(x.Else.Stmts, sub, ind+"\t")
				if !ok {
					return nil, false, false
				}
				armOut = append(armOut, out)
				if !term {
					allTerm = false
				}
				fmt.Fprintf(&fg.sb, "%s}\n", ind)
			} else {
				armOut = append(armOut, cur)
				allTerm = false
				fmt.Fprintf(&fg.sb, "%s}\n", ind)
			}
			// 交集
			merged := map[string]bool{}
			for i, out := range armOut {
				for k, v := range out {
					if !v {
						continue
					}
					if i == 0 {
						merged[k] = true
					} else if !merged[k] {
						continue
					}
				}
			}
			for k := range merged {
				okAll := true
				for _, out := range armOut {
					if !out[k] {
						okAll = false
						break
					}
				}
				if !okAll {
					delete(merged, k)
				}
			}
			cur = merged
			if allTerm {
				return cur, true, true
			}
		default:
				return nil, false, false
		}
	}
	return cur, false, true
}

func tryBuildFastMethod(g *nativeGen, fc *nFastClass, m *FuncDefStmt, isCtor bool) *nFastMethod {
	fm := &nFastMethod{Name: m.Name, IsCtor: isCtor, Params: m.Params, RetType: m.ReturnType, Body: m.Body, Class: fc}
	fm.LocalGo = map[string]string{}
	fm.FnGo = "nm_" + hexID(fc.Name) + "_" + hexID(m.Name)
	if isCtor {
		fm.FnGo = "nc_" + hexID(fc.Name)
	}
	fg := &nFastGen{g: g, fc: fc, fm: fm, params: map[string]string{}, locals: map[string]string{}}
	for i, p := range m.Params {
		if p.Default != nil || !fastParamTypeOK(p.Type) {
			return nil
		}
		if _, dup := fg.params[p.Name]; dup {
			return nil
		}
		gn := fmt.Sprintf("_p%d", i)
		fg.params[p.Name] = gn
		fm.GoParams = append(fm.GoParams, gn)
	}
	assigned := map[string]bool{}
	for n := range fg.params {
		assigned[n] = true
	}
	outAssigned, term, ok := fg.stmts(m.Body.Stmts, assigned, "\t")
	_ = outAssigned
	if !ok {
		return nil
	}
	if !isCtor && !term {
		return nil
	}
	_ = assigned
	// 整理局部变量顺序
	var lnames []string
	for n := range fg.locals {
		lnames = append(lnames, n)
	}
	sort.Strings(lnames)
	fm.LocalGo = fg.locals
	fm.LocalOrder = lnames
	// 暂存生成体（包含语句）；emitFastMethodCode 会重新拼函数头
	fm.BodyGo = fg.sb.String()
	return fm
}

func emitFastMethodCode(fm *nFastMethod) string {
	var sb strings.Builder
	args := []string{"self *Object"}
	for _, gp := range fm.GoParams {
		args = append(args, gp+" float64")
	}
	if fm.IsCtor {
		fmt.Fprintf(&sb, "func %s(%s) {\n", fm.FnGo, strings.Join(args, ", "))
	} else {
		fmt.Fprintf(&sb, "func %s(%s) float64 {\n", fm.FnGo, strings.Join(args, ", "))
	}
	for _, n := range fm.LocalOrder {
		fmt.Fprintf(&sb, "\tvar %s float64\n", fm.LocalGo[n])
	}
	sb.WriteString(fm.BodyGo)
	sb.WriteString("}\n")
	return sb.String()
}

// tryFastNew 在 NewExpr 代码生成时尝试数值对象快构造。
func (g *nativeGen) tryFastNew(x *NewExpr, sc *nScope) (string, bool) {
	if len(g.fastClasses) == 0 {
		return "", false
	}
	fc := g.fastClasses[x.Class]
	if fc == nil || fc.NewGo == "" {
		return "", false
	}
	if !sc.isTop {
		return "", false
	}
	if _, shadow := sc.pure[x.Class]; shadow {
		return "", false
	}
	var args []string
	for _, a := range x.Args {
		args = append(args, g.expr(a, sc))
	}
	return fmt.Sprintf("%s(ev, %s, []Value{%s}, %d)", fc.NewGo, sc.envVar, strings.Join(args, ", "), x.Line), true
}

// tryFastMethodCall 生成带运行时类检查的对象/接口方法直调（仅当实参都能确定是数字）。
func (g *nativeGen) tryFastMethodCall(x *CallExpr, sc *nScope) (string, bool) {
	if len(g.fastDispatch) == 0 {
		return "", false
	}
	me, ok := x.Fn.(*MemberExpr)
	if !ok {
		return "", false
	}
	key := me.Name + "\x00" + strconv.Itoa(len(x.Args))
	helper := g.fastDispatch[key]
	if helper == "" {
		return "", false
	}
	args := make([]string, 0, len(x.Args))
	for _, a := range x.Args {
		sa, ok := g.numExpr(a, sc)
		if !ok {
			return "", false
		}
		args = append(args, sa)
	}
	// 静态数值对象变量：直接 *Object 调用（仍带 Fast/类守卫）
	if sc.isTop && g.fastObjVars != nil {
		if av, ok := me.Obj.(*Var); ok {
			if fc := g.fastObjVars[av.Name]; fc != nil {
				if fm := fc.Methods[me.Name]; fm != nil && len(fm.Params) == len(args) {
					if direct := fc.Direct[me.Name]; direct != "" {
						raw := sc.pure[av.Name]
						if len(args) == 0 {
							return fmt.Sprintf("%s(ev, %s, %d)", direct, raw, x.Line), true
						}
						return fmt.Sprintf("%s(ev, %s, %s, %d)", direct, raw, strings.Join(args, ", "), x.Line), true
					}
				}
			}
		}
	}
	recv := g.expr(me.Obj, sc)
	if len(args) == 0 {
		return fmt.Sprintf("%s(ev, %s, %d)", helper, recv, x.Line), true
	}
	return fmt.Sprintf("%s(ev, %s, %s, %d)", helper, recv, strings.Join(args, ", "), x.Line), true
}

// 占位避免 math 未使用（对象方法生成里用 math.Pow/NaN，实际在字符串里，因此这里引用一下）。
var _ = math.Abs


// analyzeFastObjVars：找出顶层纯变量里「每次赋值都是同一个数值类的 新建」的变量，
// 允许用静态 *Object 声明并直调该类的快方法（仍保留运行时 Fast/类检查，不符回退通用调用）。
func (g *nativeGen) analyzeFastObjVars(b *Block, pure map[string]string) map[string]*nFastClass {
	out := map[string]*nFastClass{}
	if len(g.fastClasses) == 0 || b == nil {
		return out
	}
	bad := map[string]bool{}
	cand := map[string]*nFastClass{}
	var walkBlock func(*Block)
	var walkStmt func(Stmt)
	walkBlock = func(bb *Block) {
		if bb == nil {
			return
		}
		for _, st := range bb.Stmts {
			walkStmt(st)
		}
	}
	walkStmt = func(st Stmt) {
		switch x := st.(type) {
		case *AssignStmt:
			names := assignNames(x)
			ne, isNew := x.Val.(*NewExpr)
			var fc *nFastClass
			if isNew && !x.Const && !x.Destructure && len(names) == 1 {
				fc = g.fastClasses[ne.Class]
				if fc == nil || fc.NewGo == "" {
					fc = nil
				}
			}
			for _, n := range names {
				if fc == nil {
					bad[n] = true
				} else if cand[n] != nil && cand[n] != fc {
					bad[n] = true
				} else {
					cand[n] = fc
				}
			}
		case *IfStmt:
			for _, arm := range x.Arms {
				walkBlock(arm.Body)
			}
			walkBlock(x.Else)
		case *WhileStmt:
			walkBlock(x.Body)
		case *ForInStmt:
			bad[x.Name] = true
			walkBlock(x.Body)
		case *ForRangeStmt:
			bad[x.Name] = true
			walkBlock(x.Body)
		case *TryStmt:
			if x.CatchName != "" {
				bad[x.CatchName] = true
			}
			walkBlock(x.Try)
			walkBlock(x.Catch)
			walkBlock(x.Finally)
		case *MatchStmt:
			for _, mc := range x.Cases {
				walkBlock(mc.Body)
			}
			walkBlock(x.Default)
		case *Block:
			walkBlock(x)
		}
	}
	walkBlock(b)
	for n := range pure {
		if bad[n] {
			continue
		}
		if fc := cand[n]; fc != nil {
			out[n] = fc
		}
	}
	return out
}
