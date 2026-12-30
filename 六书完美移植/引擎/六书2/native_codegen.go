package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)


// ============================================================
// 代码生成
// ============================================================

type nativeGen struct {
	varIDs map[string]string
	tmp    int

	// 2.7 性能优化状态（见 native_opt.go）
	typedAll     map[string]*nTypedSig
	typedVisible map[string]*nTypedSig
	typedTopDef  map[*FuncDefStmt]*nTypedSig
	typedDefs    string
	topAssigned  map[string]bool

	// 2.8 对象/方法数值特化状态（见 object_opt.go）
	fastClasses     map[string]*nFastClass
	fastClassByStmt map[*ClassDefStmt]*nFastClass
	fastDispatch    map[string]string
	fastByKey       map[string][]nFastClassRef

	// 2.8 模块 AOT 状态（见 module_opt.go）
	aotPending     map[string]*nAotModule
	aotModules     map[string]*nAotModule
	aotAlias       map[string]*nAotModule
	aotAliasGlobal map[string]string

	// 2.8 顶层「始终指向某个数值类 Fast 对象」的纯变量（可直接 *Object 直调）
	fastObjVars map[string]*nFastClass
}

type nScope struct {
	pure       map[string]string
	envVar     string
	isTop      bool
	fnName     string
	retType    string
	isMethod   bool
	hasSuper   bool
	loopLabels []string
	localNames map[string]bool // 当前作用域自己绑定的名字（参数、局部变量、自我/父）
	outer      map[string]bool // 当前作用域内定义的嵌套函数能看到的更外层名字
	num        map[string]bool // 纯局部变量中可以确定始终是数字、可特化成 Go float64 的名字
}

func (g *nativeGen) nextTemp(prefix string) string {
	g.tmp++
	return fmt.Sprintf("_%s%d", prefix, g.tmp)
}

func (g *nativeGen) goVar(name string) string {
	if v, ok := g.varIDs[name]; ok {
		return v
	}
	v := "v_" + fmt.Sprintf("%x", []byte(name))
	g.varIDs[name] = v
	return v
}

// ---------- 变量分析 ----------

func collectAssignedBlock(b *Block, out map[string]bool) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectAssignedStmt(st, out)
	}
}

func collectAssignedStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *AssignStmt:
		for _, n := range assignNames(x) {
			out[n] = true
		}
	case *IfStmt:
		for _, arm := range x.Arms {
			collectAssignedBlock(arm.Body, out)
		}
		collectAssignedBlock(x.Else, out)
	case *WhileStmt:
		collectAssignedBlock(x.Body, out)
	case *ForInStmt:
		out[x.Name] = true
		collectAssignedBlock(x.Body, out)
	case *ForRangeStmt:
		out[x.Name] = true
		collectAssignedBlock(x.Body, out)
	case *TryStmt:
		collectAssignedBlock(x.Try, out)
		if x.CatchName != "" {
			out[x.CatchName] = true
		}
		collectAssignedBlock(x.Catch, out)
		collectAssignedBlock(x.Finally, out)
	case *MatchStmt:
		for _, mc := range x.Cases {
			collectAssignedBlock(mc.Body, out)
		}
		collectAssignedBlock(x.Default, out)
	case *Block:
		collectAssignedBlock(x, out)
	}
}

// collectAllNamesExpr / Block：把一段嵌套函数体里出现的所有变量名（读和写）都收集起来。
func collectAllNamesExpr(e Expr, out map[string]bool) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *Var:
		out[x.Name] = true
	case *InterpStr:
		for _, p := range x.Parts {
			collectAllNamesExpr(p.E, out)
		}
	case *BinOp:
		collectAllNamesExpr(x.L, out)
		collectAllNamesExpr(x.R, out)
	case *UnaryOp:
		collectAllNamesExpr(x.X, out)
	case *ListLit:
		for _, it := range x.Items {
			collectAllNamesExpr(it, out)
		}
	case *DictLit:
		for i := range x.Keys {
			collectAllNamesExpr(x.Keys[i], out)
			collectAllNamesExpr(x.Vals[i], out)
		}
	case *IndexExpr:
		collectAllNamesExpr(x.Obj, out)
		collectAllNamesExpr(x.Idx, out)
	case *SliceExpr:
		collectAllNamesExpr(x.Obj, out)
		collectAllNamesExpr(x.Start, out)
		collectAllNamesExpr(x.Stop, out)
	case *CallExpr:
		collectAllNamesExpr(x.Fn, out)
		for _, a := range x.Args {
			collectAllNamesExpr(a, out)
		}
	case *MemberExpr:
		collectAllNamesExpr(x.Obj, out)
	case *NewExpr:
		for _, a := range x.Args {
			collectAllNamesExpr(a, out)
		}
	case *LambdaExpr:
		for _, p := range x.Params {
			out[p.Name] = true
			collectAllNamesExpr(p.Default, out)
		}
		collectAllNamesExpr(x.Body, out)
	case *ListComp:
		out[x.Var] = true
		collectAllNamesExpr(x.Elm, out)
		collectAllNamesExpr(x.Iter, out)
		collectAllNamesExpr(x.Start, out)
		collectAllNamesExpr(x.End, out)
		collectAllNamesExpr(x.Step, out)
		collectAllNamesExpr(x.Cond, out)
	case *DictComp:
		out[x.Var] = true
		collectAllNamesExpr(x.Key, out)
		collectAllNamesExpr(x.Val, out)
		collectAllNamesExpr(x.Iter, out)
		collectAllNamesExpr(x.Start, out)
		collectAllNamesExpr(x.End, out)
		collectAllNamesExpr(x.Step, out)
		collectAllNamesExpr(x.Cond, out)
	}
}

func collectAllNamesStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *AssignStmt:
		for _, n := range assignNames(x) {
			out[n] = true
		}
		collectAllNamesExpr(x.Val, out)
	case *IndexAssignStmt:
		collectAllNamesExpr(x.Obj, out)
		collectAllNamesExpr(x.Idx, out)
		collectAllNamesExpr(x.Val, out)
	case *SetFieldStmt:
		collectAllNamesExpr(x.Obj, out)
		collectAllNamesExpr(x.Val, out)
	case *SayStmt:
		for _, it := range x.Items {
			collectAllNamesExpr(it, out)
		}
	case *ExprStmt:
		collectAllNamesExpr(x.X, out)
	case *IfStmt:
		for _, arm := range x.Arms {
			collectAllNamesExpr(arm.Cond, out)
			collectAllNamesBlock(arm.Body, out)
		}
		collectAllNamesBlock(x.Else, out)
	case *WhileStmt:
		collectAllNamesExpr(x.Cond, out)
		collectAllNamesBlock(x.Body, out)
	case *ForInStmt:
		out[x.Name] = true
		collectAllNamesExpr(x.Iter, out)
		collectAllNamesBlock(x.Body, out)
	case *ForRangeStmt:
		out[x.Name] = true
		collectAllNamesExpr(x.Start, out)
		collectAllNamesExpr(x.Stop, out)
		collectAllNamesExpr(x.Step, out)
		collectAllNamesBlock(x.Body, out)
	case *FuncDefStmt:
		out[x.Name] = true
		for _, p := range x.Params {
			out[p.Name] = true
			collectAllNamesExpr(p.Default, out)
		}
		collectAllNamesBlock(x.Body, out)
	case *ClassDefStmt:
		for _, f := range x.Fields {
			collectAllNamesExpr(f.Default, out)
		}
		for _, m := range x.Methods {
			collectAllNamesStmt(m, out)
		}
	case *EnumDefStmt:
		out[x.Name] = true
	case *TryStmt:
		collectAllNamesBlock(x.Try, out)
		if x.CatchName != "" {
			out[x.CatchName] = true
		}
		collectAllNamesBlock(x.Catch, out)
		collectAllNamesBlock(x.Finally, out)
	case *ThrowStmt:
		collectAllNamesExpr(x.Val, out)
	case *MatchStmt:
		collectAllNamesExpr(x.Subject, out)
		for _, mc := range x.Cases {
			for _, pat := range mc.Patterns {
				collectAllNamesExpr(pat, out)
			}
			collectAllNamesBlock(mc.Body, out)
		}
		collectAllNamesBlock(x.Default, out)
	case *ReturnStmt:
		collectAllNamesExpr(x.Val, out)
	case *Block:
		collectAllNamesBlock(x, out)
	}
}

func collectAllNamesBlock(b *Block, out map[string]bool) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectAllNamesStmt(st, out)
	}
}

// collectNestedRefsBlock：收集 block 里“嵌套函数/匿名函数/类方法”引用到的名字（不包含当前层普通语句）。
func collectNestedRefsBlock(b *Block, out map[string]bool) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectNestedRefsStmt(st, out)
	}
}

func collectNestedRefsExpr(e Expr, out map[string]bool) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *LambdaExpr:
		for _, p := range x.Params {
			out[p.Name] = true
			collectAllNamesExpr(p.Default, out)
		}
		collectAllNamesExpr(x.Body, out)
	case *InterpStr:
		for _, p := range x.Parts {
			collectNestedRefsExpr(p.E, out)
		}
	case *BinOp:
		collectNestedRefsExpr(x.L, out)
		collectNestedRefsExpr(x.R, out)
	case *UnaryOp:
		collectNestedRefsExpr(x.X, out)
	case *ListLit:
		for _, it := range x.Items {
			collectNestedRefsExpr(it, out)
		}
	case *DictLit:
		for i := range x.Keys {
			collectNestedRefsExpr(x.Keys[i], out)
			collectNestedRefsExpr(x.Vals[i], out)
		}
	case *IndexExpr:
		collectNestedRefsExpr(x.Obj, out)
		collectNestedRefsExpr(x.Idx, out)
	case *SliceExpr:
		collectNestedRefsExpr(x.Obj, out)
		collectNestedRefsExpr(x.Start, out)
		collectNestedRefsExpr(x.Stop, out)
	case *CallExpr:
		collectNestedRefsExpr(x.Fn, out)
		for _, a := range x.Args {
			collectNestedRefsExpr(a, out)
		}
	case *MemberExpr:
		collectNestedRefsExpr(x.Obj, out)
	case *NewExpr:
		out[x.Class] = true // 类名按名字从环境表解析，不能被纯局部变量优化出去
		for _, a := range x.Args {
			collectNestedRefsExpr(a, out)
		}
	}
}

func collectNestedRefsStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *FuncDefStmt:
		for _, p := range x.Params {
			collectAllNamesExpr(p.Default, out)
		}
		collectAllNamesBlock(x.Body, out)
	case *ClassDefStmt:
		for _, f := range x.Fields {
			collectAllNamesExpr(f.Default, out)
		}
		for _, m := range x.Methods {
			for _, p := range m.Params {
				collectAllNamesExpr(p.Default, out)
			}
			collectAllNamesBlock(m.Body, out)
		}
	case *AssignStmt:
		collectNestedRefsExpr(x.Val, out)
	case *IndexAssignStmt:
		collectNestedRefsExpr(x.Obj, out)
		collectNestedRefsExpr(x.Idx, out)
		collectNestedRefsExpr(x.Val, out)
	case *SetFieldStmt:
		collectNestedRefsExpr(x.Obj, out)
		collectNestedRefsExpr(x.Val, out)
	case *SayStmt:
		for _, it := range x.Items {
			collectNestedRefsExpr(it, out)
		}
	case *ExprStmt:
		collectNestedRefsExpr(x.X, out)
	case *IfStmt:
		for _, arm := range x.Arms {
			collectNestedRefsExpr(arm.Cond, out)
			collectNestedRefsBlock(arm.Body, out)
		}
		collectNestedRefsBlock(x.Else, out)
	case *WhileStmt:
		collectNestedRefsExpr(x.Cond, out)
		collectNestedRefsBlock(x.Body, out)
	case *ForInStmt:
		collectNestedRefsExpr(x.Iter, out)
		collectNestedRefsBlock(x.Body, out)
	case *ForRangeStmt:
		collectNestedRefsExpr(x.Start, out)
		collectNestedRefsExpr(x.Stop, out)
		collectNestedRefsExpr(x.Step, out)
		collectNestedRefsBlock(x.Body, out)
	case *TryStmt:
		collectNestedRefsBlock(x.Try, out)
		collectNestedRefsBlock(x.Catch, out)
		collectNestedRefsBlock(x.Finally, out)
	case *ThrowStmt:
		collectNestedRefsExpr(x.Val, out)
	case *MatchStmt:
		collectNestedRefsExpr(x.Subject, out)
		for _, mc := range x.Cases {
			for _, pat := range mc.Patterns {
				collectNestedRefsExpr(pat, out)
			}
			collectNestedRefsBlock(mc.Body, out)
		}
		collectNestedRefsBlock(x.Default, out)
	case *ReturnStmt:
		collectNestedRefsExpr(x.Val, out)
	case *Block:
		collectNestedRefsBlock(x, out)
	}
}

func unionNames(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// collectTopBindings 收集最外层会绑定到全局环境的名字（变量、函数、类、枚举）。
func collectTopBindings(b *Block) map[string]bool {
	out := map[string]bool{}
	collectAssignedBlock(b, out)
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			out[x.Name] = true
		case *ClassDefStmt:
			out[x.Name] = true
		case *EnumDefStmt:
			out[x.Name] = true
		case *InterfaceDefStmt:
			out[x.Name] = true
		}
	}
	return out
}

// collectConstNamesStmt/Block：收集用「常量」声明的名字，它们不能编译成普通 Go 局部变量（要留在环境表里做不可变检查）。
func collectConstNamesBlock(b *Block, out map[string]bool) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectConstNamesStmt(st, out)
	}
}

func collectConstNamesStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *AssignStmt:
		if x.Const {
			for _, n := range assignNames(x) {
				out[n] = true
			}
		}
	case *IfStmt:
		for _, arm := range x.Arms {
			collectConstNamesBlock(arm.Body, out)
		}
		collectConstNamesBlock(x.Else, out)
	case *WhileStmt:
		collectConstNamesBlock(x.Body, out)
	case *ForInStmt:
		collectConstNamesBlock(x.Body, out)
	case *ForRangeStmt:
		collectConstNamesBlock(x.Body, out)
	case *TryStmt:
		collectConstNamesBlock(x.Try, out)
		collectConstNamesBlock(x.Catch, out)
		collectConstNamesBlock(x.Finally, out)
	case *MatchStmt:
		for _, mc := range x.Cases {
			collectConstNamesBlock(mc.Body, out)
		}
		collectConstNamesBlock(x.Default, out)
	}
}

// computePure：算出可以安全编译成 Go 局部变量的名字。
// 被嵌套函数引用、或与更外层已有绑定同名（因为六书赋值会“就近修改外层”）的名字，保留在环境表里。
func computePure(params []Param, body *Block, bodyExpr Expr, extras []string, outerNames map[string]bool, localNames map[string]bool) map[string]string {
	fixed := map[string]bool{} // 参数、自我、父：属于本层新绑定，可以和外层同名
	for _, p := range params {
		localNames[p.Name] = true
		fixed[p.Name] = true
	}
	for _, e := range extras {
		localNames[e] = true
		fixed[e] = true
	}
	assigned := map[string]bool{}
	if body != nil {
		collectAssignedBlock(body, assigned)
	}
	for n := range assigned {
		localNames[n] = true
	}
	nested := map[string]bool{}
	if body != nil {
		collectNestedRefsBlock(body, nested)
	}
	if bodyExpr != nil {
		collectAllNamesExpr(bodyExpr, nested)
	}
	for _, p := range params {
		collectNestedRefsExpr(p.Default, nested)
	}
	constNames := map[string]bool{}
	if body != nil {
		collectConstNamesBlock(body, constNames)
	}
	pure := map[string]string{}
	for n := range localNames {
		if nested[n] || constNames[n] {
			continue
		}
		if outerNames[n] && !fixed[n] {
			continue // 修改外层已有变量，必须走环境表
		}
		pure[n] = "v_" + fmt.Sprintf("%x", []byte(n))
	}
	return pure
}

// ---------- 数值特化分析 ----------

var nativeNumBuiltins = map[string]bool{
	"长度": true, "转数": true, "整数": true, "绝对": true, "取整": true, "平方根": true,
	"随机": true, "时间": true, "时间戳": true,
	"正弦": true, "余弦": true, "正切": true, "反正弦": true, "反余弦": true, "反正切": true,
	"对数": true, "指数": true, "幂": true, "四舍五入": true, "向下取整": true, "向上取整": true,
	"圆周率": true, "随机小数": true, "求和": true,
}

type nVarNumInfo struct {
	exprs       []Expr
	hasRange    bool
	nonNumeric  bool
	typedNumber bool
}

func numInfoOf(info map[string]*nVarNumInfo, name string) *nVarNumInfo {
	x := info[name]
	if x == nil {
		x = &nVarNumInfo{}
		info[name] = x
	}
	return x
}

// collectNumInfoBlock 收集当前作用域里对每个变量的赋值（不进入嵌套函数/类）。
func collectNumInfoBlock(b *Block, info map[string]*nVarNumInfo) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectNumInfoStmt(st, info)
	}
}

func collectNumInfoStmt(st Stmt, info map[string]*nVarNumInfo) {
	switch x := st.(type) {
	case *AssignStmt:
		names := assignNames(x)
		if x.Const || len(names) > 1 {
			for _, n := range names {
				numInfoOf(info, n).nonNumeric = true
			}
		} else {
			vi := numInfoOf(info, names[0])
			vi.exprs = append(vi.exprs, x.Val)
		}
	case *IfStmt:
		for _, arm := range x.Arms {
			collectNumInfoBlock(arm.Body, info)
		}
		collectNumInfoBlock(x.Else, info)
	case *WhileStmt:
		collectNumInfoBlock(x.Body, info)
	case *ForInStmt:
		numInfoOf(info, x.Name).nonNumeric = true
		collectNumInfoBlock(x.Body, info)
	case *ForRangeStmt:
		numInfoOf(info, x.Name).hasRange = true
		collectNumInfoBlock(x.Body, info)
	case *TryStmt:
		if x.CatchName != "" {
			numInfoOf(info, x.CatchName).nonNumeric = true
		}
		collectNumInfoBlock(x.Try, info)
		collectNumInfoBlock(x.Catch, info)
		collectNumInfoBlock(x.Finally, info)
	case *MatchStmt:
		for _, mc := range x.Cases {
			collectNumInfoBlock(mc.Body, info)
		}
		collectNumInfoBlock(x.Default, info)
	case *Block:
		collectNumInfoBlock(x, info)
	}
}

func typeIsNumericName(t string) bool {
	return t == "数" || t == "数字" || t == "整数"
}

func exprIsNumeric(e Expr, num map[string]bool) bool {
	switch x := e.(type) {
	case *Literal:
		_, ok := x.Val.(float64)
		return ok
	case *Var:
		return num[x.Name]
	case *UnaryOp:
		return (x.Op == "-" || x.Op == "+") && exprIsNumeric(x.X, num)
	case *BinOp:
		switch x.Op {
		case "+", "-", "*", "/", "//", "%", "**":
			return exprIsNumeric(x.L, num) && exprIsNumeric(x.R, num)
		}
	case *CallExpr:
		if v, ok := x.Fn.(*Var); ok && nativeNumBuiltins[v.Name] {
			return true
		}
	}
	return false
}

// computeNumeric 在纯局部变量里挑出“所有赋值都一定是数字”的变量，编译为 Go float64。
// collectForInVarsBlock 收集当前作用域里的「遍历 变量 在 ...」循环变量（不进入嵌套函数/类）。
func collectForInVarsBlock(b *Block, out map[string]bool) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *ForInStmt:
			out[x.Name] = true
			collectForInVarsBlock(x.Body, out)
		case *IfStmt:
			for _, arm := range x.Arms {
				collectForInVarsBlock(arm.Body, out)
			}
			collectForInVarsBlock(x.Else, out)
		case *WhileStmt:
			collectForInVarsBlock(x.Body, out)
		case *ForRangeStmt:
			collectForInVarsBlock(x.Body, out)
		case *TryStmt:
			collectForInVarsBlock(x.Try, out)
			collectForInVarsBlock(x.Catch, out)
			collectForInVarsBlock(x.Finally, out)
		case *MatchStmt:
			for _, mc := range x.Cases {
				collectForInVarsBlock(mc.Body, out)
			}
			collectForInVarsBlock(x.Default, out)
		case *Block:
			collectForInVarsBlock(x, out)
		}
	}
}

func isLoopVarExpr(e Expr, loopVars map[string]bool) bool {
	switch x := e.(type) {
	case *Var:
		return loopVars[x.Name]
	case *UnaryOp:
		return (x.Op == "-" || x.Op == "+") && isLoopVarExpr(x.X, loopVars)
	}
	return false
}

func exprPotentialNumAdd(e Expr, loopVars map[string]bool) bool {
	switch x := e.(type) {
	case *Var:
		return loopVars[x.Name]
	case *IndexExpr:
		return true
	case *UnaryOp:
		return (x.Op == "-" || x.Op == "+") && exprPotentialNumAdd(x.X, loopVars)
	}
	return false
}

// exprIsNumericAcc 与 exprIsNumeric 相同，但对「数累加器 + 遍历变量/下标取值」这类
// 在 + / - 中必然产生数字或报类型错的写法放宽：允许把累加器判定为数字。
// 这样快速遍历数值列表/字典时，累加器是原生 float64；通用回退路径用 nMustNum 保持语义。
func (g *nativeGen) exprIsNumericAcc(e Expr, num map[string]bool, loopVars map[string]bool) bool {
	switch x := e.(type) {
	case *Literal:
		_, ok := x.Val.(float64)
		return ok
	case *Var:
		return num[x.Name]
	case *UnaryOp:
		return (x.Op == "-" || x.Op == "+") && g.exprIsNumericAcc(x.X, num, loopVars)
	case *BinOp:
		switch x.Op {
		case "+", "-":
			ln := g.exprIsNumericAcc(x.L, num, loopVars)
			rn := g.exprIsNumericAcc(x.R, num, loopVars)
			if ln && rn {
				return true
			}
			return (ln && exprPotentialNumAdd(x.R, loopVars)) || (rn && exprPotentialNumAdd(x.L, loopVars))
		case "*", "/", "//", "%", "**":
			return g.exprIsNumericAcc(x.L, num, loopVars) && g.exprIsNumericAcc(x.R, num, loopVars)
		}
	case *CallExpr:
		if v, ok := x.Fn.(*Var); ok && nativeNumBuiltins[v.Name] {
			return true
		}
		if me, ok := x.Fn.(*MemberExpr); ok {
			allNum := true
			for _, a := range x.Args {
				if !g.exprIsNumericAcc(a, num, loopVars) {
					allNum = false
					break
				}
			}
			if allNum {
				key := me.Name + "\x00" + strconv.Itoa(len(x.Args))
				if g.fastDispatch != nil && g.fastDispatch[key] != "" {
					return true
				}
				if av, ok := me.Obj.(*Var); ok && g.aotAlias != nil {
					if mod := g.aotAlias[av.Name]; mod != nil {
						if fn := mod.ExportFn[me.Name]; fn != nil && fn.Arity == len(x.Args) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func (g *nativeGen) computeNumeric(pure map[string]string, params []Param, body *Block, extras []string, bodyExpr Expr) map[string]bool {
	info := map[string]*nVarNumInfo{}
	for _, p := range params {
		if _, ok := pure[p.Name]; !ok {
			continue
		}
		vi := numInfoOf(info, p.Name)
		if typeIsNumericName(p.Type) {
			vi.typedNumber = true
		} else {
			vi.nonNumeric = true
		}
		if p.Default != nil {
			vi.exprs = append(vi.exprs, p.Default)
		}
	}
	for _, e := range extras {
		if _, ok := pure[e]; ok {
			numInfoOf(info, e).nonNumeric = true
		}
	}
	if body != nil {
		collectNumInfoBlock(body, info)
	}
	_ = bodyExpr // lambda 的表达式体里没有赋值语句
	cand := map[string]bool{}
	for n := range pure {
		vi := info[n]
		if vi == nil || vi.nonNumeric {
			continue
		}
		if vi.typedNumber || vi.hasRange || len(vi.exprs) > 0 {
			cand[n] = true
		}
	}
	loopVars := map[string]bool{}
	if body != nil {
		collectForInVarsBlock(body, loopVars)
	}
	for {
		changed := false
		for n := range cand {
			vi := info[n]
			ok := true
			for _, e := range vi.exprs {
				if !g.exprIsNumericAcc(e, cand, loopVars) {
					ok = false
					break
				}
			}
			if !ok {
				delete(cand, n)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return cand
}

// ---------- 顶层 ----------

func (g *nativeGen) genTop(b *Block) string {
	assigned := map[string]bool{}
	collectAssignedBlock(b, assigned)
	g.topAssigned = collectTopBindings(b)
	_ = assigned
	nested := map[string]bool{}
	collectNestedRefsBlock(b, nested)
	constNames := map[string]bool{}
	collectConstNamesBlock(b, constNames)
	pure := map[string]string{}
	for n := range assigned {
		if !nested[n] && !constNames[n] {
			pure[n] = g.goVar(n)
		}
	}
	topNames := collectTopBindings(b)
	num := g.computeNumeric(pure, nil, b, nil, nil)
	g.fastObjVars = g.analyzeFastObjVars(b, pure)
	sc := &nScope{pure: pure, envVar: "env", isTop: true, localNames: topNames, outer: topNames, num: num}
	var sb strings.Builder
	names := make([]string, 0, len(pure))
	for n := range pure {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := pure[n]
		if fc := g.fastObjVars[n]; fc != nil {
			fmt.Fprintf(&sb, "\tvar %s *Object\n\t_ = %s\n", v, v)
		} else if num[n] {
			fmt.Fprintf(&sb, "\tvar %s float64\n\t_ = %s\n", v, v)
		} else {
			fmt.Fprintf(&sb, "\tvar %s Value\n\t_ = %s\n", v, v)
		}
	}
	sb.WriteString(g.genStmts(b.Stmts, sc, "\t"))
	return sb.String()
}

func (g *nativeGen) genStmts(stmts []Stmt, sc *nScope, ind string) string {
	var sb strings.Builder
	for _, st := range stmts {
		sb.WriteString(g.genStmt(st, sc, ind))
	}
	return sb.String()
}

func (g *nativeGen) genAssign(name string, valExpr string, sc *nScope, ind string) string {
	if v, ok := sc.pure[name]; ok {
		return fmt.Sprintf("%s%s = %s\n", ind, v, valExpr)
	}
	return fmt.Sprintf("%s%s.assign(%q, %s)\n", ind, sc.envVar, name, valExpr)
}

func (g *nativeGen) genAssignExpr(name string, val Expr, sc *nScope, ind string, line int) string {
	if v, ok := sc.pure[name]; ok {
		if sc.num[name] {
			if s, ok2 := g.numExpr(val, sc); ok2 {
				return fmt.Sprintf("%s%s = %s\n", ind, v, s)
			}
			return fmt.Sprintf("%s%s = nMustNum(%s, %d)\n", ind, v, g.expr(val, sc), line)
		}
		return fmt.Sprintf("%s%s = %s\n", ind, v, g.expr(val, sc))
	}
	return fmt.Sprintf("%s%s.assignLine(%q, %s, %d)\n", ind, sc.envVar, name, g.expr(val, sc), line)
}

// genAssignValue：把一个已经算好的 Go 表达式（字符串）赋给六书变量（解构声明复用）。
func (g *nativeGen) genAssignValue(name, valCode string, sc *nScope, ind string, line int) string {
	if v, ok := sc.pure[name]; ok {
		if sc.num[name] {
			return fmt.Sprintf("%s%s = nMustNum(%s, %d)\n", ind, v, valCode, line)
		}
		return fmt.Sprintf("%s%s = %s\n", ind, v, valCode)
	}
	return fmt.Sprintf("%s%s.assignLine(%q, %s, %d)\n", ind, sc.envVar, name, valCode, line)
}

func (g *nativeGen) genWhilePlain(x *WhileStmt, sc *nScope, ind string) string {
	label := g.nextTemp("L")
	inner := *sc
	inner.loopLabels = append(append([]string{}, sc.loopLabels...), label)
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s%s: for %s {\n", ind, label, g.cond(x.Cond, sc))
	sb.WriteString(g.genStmts(x.Body.Stmts, &inner, ind+"\t"))
	fmt.Fprintf(&sb, "%s\tif false { break %s }\n%s}\n", ind, label, ind)
	return sb.String()
}

