package main

// 六书 2.7 原生编译性能优化（编译器侧，不进入原生产物运行时）：
//
//  1. 强类型纯数值函数特化（typed numeric function specialization）
//     ——把顶层「只做数字运算/比较/条件/返回/递归调用」的函数额外生成一个
//     直接接收 float64 参数的 Go 函数，函数内部的递归/调用都是 Go 直接调用，
//     不再走 ev.callValue + []Value 装箱、NewEnv 分配、nMustNum 拆箱。
//     原 env 里的 UserFunc 包装体保持不变，动态调用（当作值传递、非数值实参等）
//     仍走原路径；只有能静态证明“调用时目标函数已定义且实参都是数字”的地方
//     （强类型函数内部调用自己/更早定义的可特化函数；顶层语句中函数已定义后
//     且实参可数值化的直接调用）才走直调。
//
//  2. 整数计数循环特化（integer counting-loop specialization）
//     ——识别「当 变 量 <= 界：累加器 += 变量的整数系数多项式；变量 += 整数常数」
//     这类循环：先用运行时守卫检查变量/界/累加器初值都是绝对值 ≤ 2^52 的整数、
//     且循环全程所有 float64 中间值都 ≤ 2^52（此时 float64 的整数加减乘严格
//     精确、可结合），满足则走 int64 快速路径：
//        - 一次式（关于循环变量次数 ≤ 1）：直接用等差数列闭式整数求和（O(1)）；
//        - 二次式：int64 + 4 路独立累加器展开循环。
//     不满足守卫（非整数初值、超界、溢出精度范围等）时原样回退 float64 循环，
//     语义与优化前严格一致。

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ============================================================
// 1. 强类型纯数值函数
// ============================================================

type nTypedSig struct {
	name   string
	fnGo   string
	params []string
}

func hexID(s string) string {
	return fmt.Sprintf("%x", []byte(s))
}

// countDefsBlock 递归统计程序里所有“绑定名字”的定义，用于排除重名/重定义。
func countDefsBlock(b *Block, out map[string]int) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			out[x.Name]++
			countDefsBlock(x.Body, out)
		case *ClassDefStmt:
			out[x.Name]++
			for _, m := range x.Methods {
				countDefsBlock(m.Body, out)
			}
		case *IfStmt:
			for _, arm := range x.Arms {
				countDefsBlock(arm.Body, out)
			}
			countDefsBlock(x.Else, out)
		case *WhileStmt:
			countDefsBlock(x.Body, out)
		case *ForInStmt:
			countDefsBlock(x.Body, out)
		case *ForRangeStmt:
			countDefsBlock(x.Body, out)
		case *TryStmt:
			countDefsBlock(x.Try, out)
			countDefsBlock(x.Catch, out)
			countDefsBlock(x.Finally, out)
		case *MatchStmt:
			for _, mc := range x.Cases {
				countDefsBlock(mc.Body, out)
			}
			countDefsBlock(x.Default, out)
		case *Block:
			countDefsBlock(x, out)
		}
	}
}

// prepareTyped 在 genTop 之前调用：找出所有可特化的顶层数值函数并生成直调版本。
func (g *nativeGen) prepareTyped(b *Block) {
	if g.typedAll == nil {
		g.typedAll = map[string]*nTypedSig{}
	}
	if g.typedVisible == nil {
		g.typedVisible = map[string]*nTypedSig{}
	}
	if g.typedTopDef == nil {
		g.typedTopDef = map[*FuncDefStmt]*nTypedSig{}
	}
	assignedAll := map[string]bool{}
	collectAssignedBlock(b, assignedAll)
	constAll := map[string]bool{}
	collectConstNamesBlock(b, constAll)
	defCount := map[string]int{}
	countDefsBlock(b, defCount)

	prior := map[string]*nTypedSig{}
	var defs strings.Builder
	for _, st := range b.Stmts {
		fd, ok := st.(*FuncDefStmt)
		if !ok {
			continue
		}
		if defCount[fd.Name] != 1 || assignedAll[fd.Name] || constAll[fd.Name] {
			continue
		}
		callees := map[string]*nTypedSig{}
		for k, v := range prior {
			callees[k] = v
		}
		sig := &nTypedSig{name: fd.Name, fnGo: "nf_" + hexID(fd.Name)}
		for _, p := range fd.Params {
			sig.params = append(sig.params, p.Name)
		}
		callees[fd.Name] = sig // 允许递归调用自己
		if !validateTypedFn(fd, sig, callees) {
			continue
		}
		defs.WriteString(g.emitTypedFn(fd, sig, callees))
		defs.WriteString("\n")
		g.typedAll[fd.Name] = sig
		g.typedTopDef[fd] = sig
		prior[fd.Name] = sig
	}
	g.typedDefs = defs.String()
}

func validateTypedFn(fd *FuncDefStmt, sig *nTypedSig, callees map[string]*nTypedSig) bool {
	if !(fd.ReturnType == "" || fd.ReturnType == "数" || fd.ReturnType == "数字") {
		return false
	}
	vars := map[string]bool{}
	for _, p := range fd.Params {
		if p.Default != nil {
			return false
		}
		if !(p.Type == "" || p.Type == "数" || p.Type == "数字") {
			return false
		}
		vars[p.Name] = true
	}
	if fd.Body == nil || len(fd.Body.Stmts) == 0 {
		return false
	}
	if !alwaysReturnsTyped(fd.Body.Stmts) {
		return false
	}
	return checkTypedStmts(fd.Body.Stmts, vars, callees)
}

// alwaysReturnsTyped：所有执行路径都必然以「返」结束（避免原函数隐式返回空值的语义差异）。
func alwaysReturnsTyped(stmts []Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	last := stmts[len(stmts)-1]
	switch x := last.(type) {
	case *ReturnStmt:
		return x.Val != nil
	case *Block:
		return alwaysReturnsTyped(x.Stmts)
	case *IfStmt:
		if len(x.Arms) == 0 || x.Else == nil {
			return false
		}
		for _, arm := range x.Arms {
			if !alwaysReturnsTyped(arm.Body.Stmts) {
				return false
			}
		}
		return alwaysReturnsTyped(x.Else.Stmts)
	}
	return false
}

// 类型种类：1 = 数，2 = 真假，0 = 不支持
func typedExprKind(e Expr, vars map[string]bool, callees map[string]*nTypedSig) int {
	switch x := e.(type) {
	case *Literal:
		switch x.Val.(type) {
		case float64:
			return 1
		case bool:
			return 2
		}
	case *Var:
		if vars[x.Name] {
			return 1
		}
	case *UnaryOp:
		switch x.Op {
		case "-", "+":
			if typedExprKind(x.X, vars, callees) == 1 {
				return 1
			}
		case "!":
			if typedExprKind(x.X, vars, callees) == 2 {
				return 2
			}
		}
	case *BinOp:
		kl := typedExprKind(x.L, vars, callees)
		kr := typedExprKind(x.R, vars, callees)
		switch x.Op {
		case "+", "-", "*", "/", "//", "%", "**":
			if kl == 1 && kr == 1 {
				return 1
			}
		case "<", "<=", ">", ">=":
			if kl == 1 && kr == 1 {
				return 2
			}
		case "==", "!=":
			if kl == 1 && kr == 1 {
				return 2
			}
		case "&&", "||":
			if kl == 2 && kr == 2 {
				return 2
			}
		}
	case *CallExpr:
		v, ok := x.Fn.(*Var)
		if !ok || vars[v.Name] {
			return 0
		}
		sig := callees[v.Name]
		if sig == nil || len(x.Args) != len(sig.params) {
			return 0
		}
		for _, a := range x.Args {
			if typedExprKind(a, vars, callees) != 1 {
				return 0
			}
		}
		return 1
	}
	return 0
}

func checkTypedStmts(stmts []Stmt, vars map[string]bool, callees map[string]*nTypedSig) bool {
	for _, st := range stmts {
		switch x := st.(type) {
		case *AssignStmt:
			if x.Const || x.Destructure {
				return false
			}
			names := assignNames(x)
			if len(names) != 1 {
				return false
			}
			if typedExprKind(x.Val, vars, callees) != 1 {
				return false
			}
			vars[names[0]] = true
		case *IfStmt:
			if len(x.Arms) == 0 {
				return false
			}
			var isect map[string]bool
			for i, arm := range x.Arms {
				if typedExprKind(arm.Cond, vars, callees) != 2 {
					return false
				}
				br := copyNameSet(vars)
				if !checkTypedStmts(arm.Body.Stmts, br, callees) {
					return false
				}
				if i == 0 {
					isect = br
				} else {
					isect = intersectNameSets(isect, br)
				}
			}
			if x.Else != nil {
				br := copyNameSet(vars)
				if !checkTypedStmts(x.Else.Stmts, br, callees) {
					return false
				}
				isect = intersectNameSets(isect, br)
			} else {
				isect = intersectNameSets(isect, vars)
			}
			for k := range vars {
				if !isect[k] {
					delete(vars, k)
				}
			}
		case *WhileStmt:
			if typedExprKind(x.Cond, vars, callees) != 2 {
				return false
			}
			before := copyNameSet(vars)
			bodyVars := copyNameSet(vars)
			if !checkTypedStmts(x.Body.Stmts, bodyVars, callees) {
				return false
			}
			for k := range vars {
				if !before[k] {
					delete(vars, k)
				}
			}
		case *ReturnStmt:
			if x.Val == nil || typedExprKind(x.Val, vars, callees) != 1 {
				return false
			}
		case *Block:
			if !checkTypedStmts(x.Stmts, vars, callees) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func copyNameSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func intersectNameSets(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		if b[k] {
			out[k] = true
		}
	}
	return out
}

func (g *nativeGen) emitTypedFn(fd *FuncDefStmt, sig *nTypedSig, callees map[string]*nTypedSig) string {
	// 收集所有被赋值的局部名（纯局部变量），参数不重复声明
	assigned := map[string]bool{}
	collectAssignedBlock(fd.Body, assigned)
	isParam := map[string]bool{}
	for _, p := range fd.Params {
		isParam[p.Name] = true
	}
	var paramsGo []string
	for _, p := range fd.Params {
		paramsGo = append(paramsGo, g.goVar(p.Name)+" float64")
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s(%s) float64 {\n", sig.fnGo, strings.Join(paramsGo, ", "))
	var locals []string
	for n := range assigned {
		if !isParam[n] {
			locals = append(locals, n)
		}
	}
	sort.Strings(locals)
	for _, n := range locals {
		fmt.Fprintf(&sb, "\tvar %s float64\n\t_ = %s\n", g.goVar(n), g.goVar(n))
	}
	vars := map[string]bool{}
	for _, p := range fd.Params {
		vars[p.Name] = true
	}
	sb.WriteString(g.emitTypedStmts(fd.Body.Stmts, vars, callees, "\t"))
	sb.WriteString("}\n")
	return sb.String()
}

func (g *nativeGen) emitTypedStmts(stmts []Stmt, vars map[string]bool, callees map[string]*nTypedSig, ind string) string {
	var sb strings.Builder
	for _, st := range stmts {
		switch x := st.(type) {
		case *AssignStmt:
			name := assignNames(x)[0]
			fmt.Fprintf(&sb, "%s%s = %s\n", ind, g.goVar(name), g.emitTypedNum(x.Val, callees))
			vars[name] = true
		case *ReturnStmt:
			fmt.Fprintf(&sb, "%sreturn %s\n", ind, g.emitTypedNum(x.Val, callees))
		case *IfStmt:
			for i, arm := range x.Arms {
				kw := "if"
				if i > 0 {
					kw = "} else if"
				}
				fmt.Fprintf(&sb, "%s%s %s {\n", ind, kw, g.emitTypedBool(arm.Cond, vars, callees))
				sb.WriteString(g.emitTypedStmts(arm.Body.Stmts, vars, callees, ind+"\t"))
			}
			if x.Else != nil {
				fmt.Fprintf(&sb, "%s} else {\n", ind)
				sb.WriteString(g.emitTypedStmts(x.Else.Stmts, vars, callees, ind+"\t"))
			}
			fmt.Fprintf(&sb, "%s}\n", ind)
		case *WhileStmt:
			fmt.Fprintf(&sb, "%sfor %s {\n", ind, g.emitTypedBool(x.Cond, vars, callees))
			sb.WriteString(g.emitTypedStmts(x.Body.Stmts, vars, callees, ind+"\t"))
			fmt.Fprintf(&sb, "%s}\n", ind)
		case *Block:
			sb.WriteString(g.emitTypedStmts(x.Stmts, vars, callees, ind))
		}
	}
	return sb.String()
}

func (g *nativeGen) emitTypedNum(e Expr, callees map[string]*nTypedSig) string {
	switch x := e.(type) {
	case *Literal:
		if f, ok := x.Val.(float64); ok {
			return "float64(" + fmtNum(f) + ")"
		}
	case *Var:
		return g.goVar(x.Name)
	case *UnaryOp:
		if x.Op == "-" {
			return "(-" + g.emitTypedNum(x.X, callees) + ")"
		}
		return "(+" + g.emitTypedNum(x.X, callees) + ")"
	case *BinOp:
		a := g.emitTypedNum(x.L, callees)
		b := g.emitTypedNum(x.R, callees)
		switch x.Op {
		case "+":
			return "(" + a + " + " + b + ")"
		case "-":
			return "(" + a + " - " + b + ")"
		case "*":
			return "(" + a + " * " + b + ")"
		case "/":
			return fmt.Sprintf("nDivNum(%s, %s, %d)", a, b, x.Line)
		case "//":
			return fmt.Sprintf("nFloorDivNum(%s, %s, %d)", a, b, x.Line)
		case "%":
			return fmt.Sprintf("nModNum(%s, %s, %d)", a, b, x.Line)
		case "**":
			return "math.Pow(" + a + ", " + b + ")"
		}
	case *CallExpr:
		v := x.Fn.(*Var)
		sig := callees[v.Name]
		args := make([]string, 0, len(x.Args))
		for _, a := range x.Args {
			args = append(args, g.emitTypedNum(a, callees))
		}
		return fmt.Sprintf("%s(%s)", sig.fnGo, strings.Join(args, ", "))
	}
	return "0"
}

func (g *nativeGen) emitTypedBool(e Expr, vars map[string]bool, callees map[string]*nTypedSig) string {
	switch x := e.(type) {
	case *Literal:
		if b, ok := x.Val.(bool); ok {
			if b {
				return "true"
			}
			return "false"
		}
	case *UnaryOp:
		if x.Op == "!" {
			return "(!" + g.emitTypedBool(x.X, vars, callees) + ")"
		}
	case *BinOp:
		switch x.Op {
		case "&&", "||":
			return "(" + g.emitTypedBool(x.L, vars, callees) + " " + x.Op + " " + g.emitTypedBool(x.R, vars, callees) + ")"
		case "==", "!=", "<", "<=", ">", ">=":
			if (x.Op == "==" || x.Op == "!=") && typedExprKind(x.L, vars, callees) == 2 {
				return "(" + g.emitTypedBool(x.L, vars, callees) + " " + x.Op + " " + g.emitTypedBool(x.R, vars, callees) + ")"
			}
			return "(" + g.emitTypedNum(x.L, callees) + " " + x.Op + " " + g.emitTypedNum(x.R, callees) + ")"
		}
	}
	return "false"
}

// ============================================================
// 2. 整数计数循环特化（含 2 的幂分母小数 / dyadic 精确扩展）
// ============================================================

func flipCmpOp(op string) string {
	switch op {
	case "<":
		return ">"
	case "<=":
		return ">="
	case ">":
		return "<"
	case ">=":
		return "<="
	}
	return ""
}

// exprIsPureNum：表达式只由数值字面量、允许的变量、一元正负和算术运算组成（无函数调用/下标/成员等）。
func exprIsPureNum(e Expr, allowed map[string]bool) bool {
	switch x := e.(type) {
	case *Literal:
		_, ok := x.Val.(float64)
		return ok
	case *Var:
		return allowed[x.Name]
	case *UnaryOp:
		return (x.Op == "-" || x.Op == "+") && exprIsPureNum(x.X, allowed)
	case *BinOp:
		switch x.Op {
		case "+", "-", "*", "/", "//", "%", "**":
			return exprIsPureNum(x.L, allowed) && exprIsPureNum(x.R, allowed)
		}
	}
	return false
}

func collectExprVarNames(e Expr, out map[string]bool) {
	switch x := e.(type) {
	case *Literal:
	case *Var:
		out[x.Name] = true
	case *UnaryOp:
		collectExprVarNames(x.X, out)
	case *BinOp:
		collectExprVarNames(x.L, out)
		collectExprVarNames(x.R, out)
	case *CallExpr:
		collectExprVarNames(x.Fn, out)
		for _, a := range x.Args {
			collectExprVarNames(a, out)
		}
	case *InterpStr:
		for _, p := range x.Parts {
			if p.E != nil {
				collectExprVarNames(p.E, out)
			}
		}
	case *ListLit:
		for _, it := range x.Items {
			collectExprVarNames(it, out)
		}
	case *DictLit:
		for _, k := range x.Keys {
			collectExprVarNames(k, out)
		}
		for _, v := range x.Vals {
			collectExprVarNames(v, out)
		}
	case *IndexExpr:
		collectExprVarNames(x.Obj, out)
		collectExprVarNames(x.Idx, out)
	case *SliceExpr:
		collectExprVarNames(x.Obj, out)
		if x.Start != nil {
			collectExprVarNames(x.Start, out)
		}
		if x.Stop != nil {
			collectExprVarNames(x.Stop, out)
		}
	case *MemberExpr:
		collectExprVarNames(x.Obj, out)
	case *NewExpr:
		for _, a := range x.Args {
			collectExprVarNames(a, out)
		}
	default:
		out["\x00unknown"] = true
	}
}

// 多项式：c0 + c1*x + c2*x^2，系数为二进制可精确表示的小数（2 的幂分母）
type nPoly [3]float64

const maxDyadP = 24

// dyadExponent：x 是 2^-p 整数倍（p ≤ maxDyadP，|x*2^p| ≤ 2^40）时返回最小 p。
func dyadExponent(x float64) (int, bool) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 1e9 {
		return 0, false
	}
	for p := 0; p <= maxDyadP; p++ {
		y := x * float64(int64(1)<<p)
		if y == math.Trunc(y) && math.Abs(y) <= float64(int64(1)<<40) {
			return p, true
		}
	}
	return 0, false
}

func polyIsDyadic(p nPoly) (int, bool) {
	maxP := 0
	for _, c := range p {
		q, ok := dyadExponent(c)
		if !ok {
			return 0, false
		}
		if q > maxP {
			maxP = q
		}
	}
	return maxP, true
}

func polyAdd(a, b nPoly, sub bool) (nPoly, bool) {
	var r nPoly
	for i := 0; i < 3; i++ {
		v := a[i]
		if sub {
			v -= b[i]
		} else {
			v += b[i]
		}
		if math.Abs(v) > 1e9 {
			return r, false
		}
		r[i] = v
	}
	return r, true
}

func polyMul(a, b nPoly) (nPoly, bool) {
	var r nPoly
	for i := 0; i < 3; i++ {
		if a[i] == 0 {
			continue
		}
		for j := 0; j < 3; j++ {
			if b[j] == 0 {
				continue
			}
			if i+j > 2 {
				return r, false
			}
			r[i+j] += a[i] * b[j]
			if math.Abs(r[i+j]) > 1e9 {
				return r, false
			}
		}
	}
	if _, ok := polyIsDyadic(r); !ok {
		return r, false
	}
	return r, true
}

func parsePoly(e Expr) (nPoly, bool) {
	var zero nPoly
	switch x := e.(type) {
	case *Literal:
		if f, ok := x.Val.(float64); ok {
			if _, ok := dyadExponent(f); ok {
				p := zero
				p[0] = f
				return p, true
			}
		}
	case *Var:
		p := zero
		p[1] = 1
		return p, true
	case *UnaryOp:
		switch x.Op {
		case "+":
			return parsePoly(x.X)
		case "-":
			p, ok := parsePoly(x.X)
			if !ok {
				return zero, false
			}
			for i := range p {
				p[i] = -p[i]
			}
			return p, true
		}
	case *BinOp:
		if x.Op == "/" {
			// 除以字面常数（且倒数是 2 的幂分母小数，如 /2、/4）
			if lit, ok := x.R.(*Literal); ok {
				if f, ok := lit.Val.(float64); ok && f != 0 {
					inv := 1 / f
					if _, ok := dyadExponent(inv); ok {
						a, oka := parsePoly(x.L)
						if !oka {
							return zero, false
						}
						one := zero
						one[0] = inv
						return polyMul(a, one)
					}
				}
			}
			return zero, false
		}
		a, oka := parsePoly(x.L)
		if !oka {
			return zero, false
		}
		b, okb := parsePoly(x.R)
		if !okb {
			return zero, false
		}
		switch x.Op {
		case "+":
			return polyAdd(a, b, false)
		case "-":
			return polyAdd(a, b, true)
		case "*":
			return polyMul(a, b)
		}
	}
	return zero, false
}

type nAccUpdate struct {
	name     string
	goV      string
	sign     int64
	poly     nPoly
	scaled   [3]int64 // 放大 2^p 后的整数系数
	initExpr string
}

// tryIntWhile 尝试把整数计数循环编译成带守卫的 int64 快速路径；不匹配返回 false。
func (g *nativeGen) tryIntWhile(x *WhileStmt, sc *nScope, ind string) (string, bool) {
	// ---- 条件：iv <op> 界 或 界 <op> iv ----
	bin, ok := x.Cond.(*BinOp)
	if !ok {
		return "", false
	}
	op := bin.Op
	switch op {
	case "<", "<=", ">", ">=":
	default:
		return "", false
	}
	var ivName string
	var boundExpr Expr
	if lv, ok := bin.L.(*Var); ok && sc.num[lv.Name] {
		ivName, boundExpr = lv.Name, bin.R
	} else if rv, ok := bin.R.(*Var); ok && sc.num[rv.Name] {
		ivName, boundExpr = rv.Name, bin.L
		op = flipCmpOp(op)
	} else {
		return "", false
	}
	if _, ok := sc.pure[ivName]; !ok {
		return "", false
	}
	// 循环体修改的变量集合
	modified := map[string]bool{}
	collectAssignedBlock(x.Body, modified)
	if len(x.Body.Stmts) < 1 {
		return "", false
	}
	// 界必须是纯数值表达式：只能引用未被循环修改的纯数值局部变量（不能含函数调用等，否则不能提升到循环外只算一次）
	boundVars := map[string]bool{}
	collectExprVarNames(boundExpr, boundVars)
	for n := range boundVars {
		if modified[n] || n == ivName {
			return "", false
		}
		if _, ok := sc.pure[n]; !ok {
			return "", false
		}
		if !sc.num[n] {
			return "", false
		}
	}
	allowedBound := map[string]bool{}
	for n := range boundVars {
		allowedBound[n] = true
	}
	if !exprIsPureNum(boundExpr, allowedBound) {
		return "", false
	}

	// ---- 循环变量更新（必须是最后一条语句）----
	lastSt, ok := x.Body.Stmts[len(x.Body.Stmts)-1].(*AssignStmt)
	if !ok || lastSt.Const || lastSt.Destructure {
		return "", false
	}
	if len(assignNames(lastSt)) != 1 || assignNames(lastSt)[0] != ivName {
		return "", false
	}
	delta, ok := parseIVDelta(lastSt.Val, ivName)
	if !ok || delta == 0 || delta > 1<<20 || delta < -(1<<20) {
		return "", false
	}

	// ---- 其余语句：累加器更新 ----
	var accs []nAccUpdate
	seenAcc := map[string]bool{}
	for _, st := range x.Body.Stmts[:len(x.Body.Stmts)-1] {
		as, ok := st.(*AssignStmt)
		if !ok || as.Const || as.Destructure || len(assignNames(as)) != 1 {
			return "", false
		}
		accName := assignNames(as)[0]
		if accName == ivName || seenAcc[accName] {
			return "", false
		}
		if _, ok := sc.pure[accName]; !ok || !sc.num[accName] {
			return "", false
		}
		ab, ok := as.Val.(*BinOp)
		if !ok {
			return "", false
		}
		var term Expr
		var sign int64
		switch ab.Op {
		case "+":
			if lv, ok := ab.L.(*Var); ok && lv.Name == accName {
				term, sign = ab.R, 1
			} else if rv, ok := ab.R.(*Var); ok && rv.Name == accName {
				term, sign = ab.L, 1
			} else {
				return "", false
			}
		case "-":
			if lv, ok := ab.L.(*Var); ok && lv.Name == accName {
				term, sign = ab.R, -1
			} else {
				return "", false
			}
		default:
			return "", false
		}
		poly, ok := parsePoly(term)
		if !ok {
			return "", false
		}
		if _, ok := polyIsDyadic(poly); !ok {
			return "", false
		}
		seenAcc[accName] = true
		accs = append(accs, nAccUpdate{name: accName, goV: sc.pure[accName], sign: sign, poly: poly})
	}
	// 循环体里被修改的变量必须恰好是 iv + 各累加器（没有隐藏修改）
	if len(modified) != len(accs)+1 {
		return "", false
	}

	// ---- 方向检查：delta>0 只支持 <= / <；delta<0 只支持 >= / > ----
	if delta > 0 {
		if op != "<=" && op != "<" {
			return "", false
		}
	} else {
		if op != ">=" && op != ">" {
			return "", false
		}
	}

	boundCode, ok := g.numExpr(boundExpr, sc)
	if !ok {
		return "", false
	}

	// 统一放大倍数 2^p（所有累加器系数、初值都是 2^-p 的整数倍时才能走快速路径）
	commonP := 0
	for _, a := range accs {
		q, ok := polyIsDyadic(a.poly)
		if !ok {
			return "", false
		}
		if q > commonP {
			commonP = q
		}
	}
	scaleInt := int64(1) << commonP
	scaleF := math.Ldexp(1, commonP)
	scaleStr := fmt.Sprintf("%d", scaleInt)
	for i := range accs {
		a := &accs[i]
		for d := 0; d < 3; d++ {
			v := a.poly[d] * scaleF
			if v != math.Trunc(v) || math.Abs(v) > float64(int64(1)<<40) {
				return "", false
			}
			a.scaled[d] = int64(v)
		}
	}

	// 闭式求和只用于一次式（所有累加器次数 ≤ 1）；二次式走 int64 展开循环
	linear := true
	for _, a := range accs {
		if a.scaled[2] != 0 {
			linear = false
		}
	}

	const maxExact = "4503599627370496" // 2^52（放大后的整数幅度上限，保证 float64 全程精确）

	ivGo := sc.pure[ivName]
	var sb strings.Builder
	iv0 := g.nextTemp("iv0")
	bName := g.nextTemp("b")
	i0 := g.nextTemp("i0")
	bi := g.nextTemp("bi")
	nName := g.nextTemp("n")
	okName := g.nextTemp("ok")
	scaledInit := make([]string, len(accs))
	for i := range accs {
		scaledInit[i] = g.nextTemp("as")
	}

	// 守卫 1：iv/界是 |x| <= 2^52 的整数；累加器初值放大 2^p 后是 |.| <= 2^52 的整数
	var guards []string
	guards = append(guards, fmt.Sprintf("(%s == math.Trunc(%s) && math.Abs(%s) <= %s)", iv0, iv0, iv0, maxExact))
	guards = append(guards, fmt.Sprintf("(%s == math.Trunc(%s) && math.Abs(%s) <= %s)", bName, bName, bName, maxExact))
	for _, a := range accs {
		guards = append(guards, fmt.Sprintf("(%s*%s == math.Trunc(%s*%s) && math.Abs(%s*%s) <= %s)", a.goV, scaleStr, a.goV, scaleStr, a.goV, scaleStr, maxExact))
	}

	fmt.Fprintf(&sb, "%s{\n", ind)
	fmt.Fprintf(&sb, "%s\t%s := %s\n", ind, iv0, ivGo)
	fmt.Fprintf(&sb, "%s\t%s := %s\n", ind, bName, boundCode)
	fmt.Fprintf(&sb, "%s\tvar %s, %s, %s int64\n", ind, i0, bi, nName)
	fmt.Fprintf(&sb, "%s\tvar %s int64\n", ind, strings.Join(scaledInit, ", "))
	fmt.Fprintf(&sb, "%s\t%s := false\n", ind, okName)
	fmt.Fprintf(&sb, "%s\tif %s {\n", ind, strings.Join(guards, " &&\n\t\t"))
	fmt.Fprintf(&sb, "%s\t\t%s = int64(%s)\n", ind, i0, iv0)
	fmt.Fprintf(&sb, "%s\t\t%s = int64(%s)\n", ind, bi, bName)
	for i, a := range accs {
		fmt.Fprintf(&sb, "%s\t\t%s = int64(%s*%s)\n", ind, scaledInit[i], a.goV, scaleStr)
	}
	sb.WriteString(buildNCalc(op, delta, i0, bi, nName, ind+"\t\t"))
	maxN := int64(1) << 40
	if linear {
		maxN = 2000000000
	}
	fmt.Fprintf(&sb, "%s\t\tif %s >= 0 && %s <= %d {\n", ind, nName, nName, maxN)

	// 守卫 2：循环变量最大值与累加器总幅度（放大后）都在 2^52 内
	mx := g.nextTemp("mx")
	ie := g.nextTemp("ie")
	aie := g.nextTemp("aie")
	fmt.Fprintf(&sb, "%s\t\t\t%s := math.Abs(float64(%s))\n", ind, mx, i0)
	fmt.Fprintf(&sb, "%s\t\t\tif %s > 0 {\n", ind, nName)
	fmt.Fprintf(&sb, "%s\t\t\t\t%s := %s + (%s-1)*%d\n", ind, ie, i0, nName, delta)
	fmt.Fprintf(&sb, "%s\t\t\t\t%s := math.Abs(float64(%s))\n", ind, aie, ie)
	fmt.Fprintf(&sb, "%s\t\t\t\tif %s > %s {\n%s\t\t\t\t\t%s = %s\n%s\t\t\t\t}\n", ind, aie, mx, ind, mx, aie, ind)
	fmt.Fprintf(&sb, "%s\t\t\t}\n", ind)

	var boundChecks []string
	for i, a := range accs {
		tb := polyBoundExpr(a.scaled, mx)
		boundChecks = append(boundChecks, fmt.Sprintf("math.Abs(float64(%s))+float64(%s)*(%s) <= %s", scaledInit[i], nName, tb, maxExact))
	}
	if len(boundChecks) == 0 {
		boundChecks = append(boundChecks, "true")
	}
	fmt.Fprintf(&sb, "%s\t\t\tif %s {\n", ind, strings.Join(boundChecks, " &&\n\t\t\t\t"))
	fmt.Fprintf(&sb, "%s\t\t\t\t%s = true\n", ind, okName)
	fmt.Fprintf(&sb, "%s\t\t\t}\n", ind)
	fmt.Fprintf(&sb, "%s\t\t}\n", ind)
	fmt.Fprintf(&sb, "%s\t}\n", ind)

	// 快速路径
	fmt.Fprintf(&sb, "%s\tif %s {\n", ind, okName)
	if linear {
		for i, a := range accs {
			c0, c1 := a.scaled[0], a.scaled[1]
			part := fmt.Sprintf("((%d)*%s + (%d))*%s", c1, i0, c0, nName)
			if c1 != 0 && delta != 0 {
				part += fmt.Sprintf(" + (%d)*(%s*(%s-1)/2)", c1*delta, nName, nName)
			}
			if a.sign > 0 {
				fmt.Fprintf(&sb, "%s\t\t%s = float64(%s+((%s))) / %s\n", ind, a.goV, scaledInit[i], part, scaleStr)
			} else {
				fmt.Fprintf(&sb, "%s\t\t%s = float64(%s-((%s))) / %s\n", ind, a.goV, scaledInit[i], part, scaleStr)
			}
		}
		fmt.Fprintf(&sb, "%s\t\t%s = float64(%s + %s*%d)\n", ind, ivGo, i0, nName, delta)
	} else {
		// 二次式：int64 + 4 路独立累加器展开循环
		aVar := g.nextTemp("ai")
		cnt := g.nextTemp("cnt")
		fmt.Fprintf(&sb, "%s\t\t%s := %s\n", ind, aVar, i0)
		fmt.Fprintf(&sb, "%s\t\t%s := %s\n", ind, cnt, nName)
		type laneNames struct{ s [4]string }
		lanes := make([]laneNames, len(accs))
		for i := range accs {
			lanes[i].s[0] = g.nextTemp("a")
			fmt.Fprintf(&sb, "%s\t\t%s := %s\n", ind, lanes[i].s[0], scaledInit[i])
			for j := 1; j < 4; j++ {
				lanes[i].s[j] = g.nextTemp("a")
				fmt.Fprintf(&sb, "%s\t\t%s := int64(0)\n", ind, lanes[i].s[j])
			}
		}
		fmt.Fprintf(&sb, "%s\t\tfor %s >= 4 {\n", ind, cnt)
		for i, a := range accs {
			opStr := "+="
			if a.sign < 0 {
				opStr = "-="
			}
			for j := 0; j < 4; j++ {
				term := polyAtExpr(a.scaled, aVar, int64(j)*delta)
				fmt.Fprintf(&sb, "%s\t\t\t%s %s %s\n", ind, lanes[i].s[j], opStr, term)
			}
		}
		fmt.Fprintf(&sb, "%s\t\t\t%s += %d\n", ind, aVar, 4*delta)
		fmt.Fprintf(&sb, "%s\t\t\t%s -= 4\n", ind, cnt)
		fmt.Fprintf(&sb, "%s\t\t}\n", ind)
		fmt.Fprintf(&sb, "%s\t\tfor %s > 0 {\n", ind, cnt)
		for i, a := range accs {
			opStr := "+="
			if a.sign < 0 {
				opStr = "-="
			}
			term := polyAtExpr(a.scaled, aVar, 0)
			fmt.Fprintf(&sb, "%s\t\t\t%s %s %s\n", ind, lanes[i].s[0], opStr, term)
		}
		fmt.Fprintf(&sb, "%s\t\t\t%s += %d\n", ind, aVar, delta)
		fmt.Fprintf(&sb, "%s\t\t\t%s--\n", ind, cnt)
		fmt.Fprintf(&sb, "%s\t\t}\n", ind)
		fmt.Fprintf(&sb, "%s\t\t%s = float64(%s)\n", ind, ivGo, aVar)
		for i, a := range accs {
			fmt.Fprintf(&sb, "%s\t\t%s = float64(%s + %s + %s + %s) / %s\n", ind, a.goV, lanes[i].s[0], lanes[i].s[1], lanes[i].s[2], lanes[i].s[3], scaleStr)
		}
	}
	// 回退：原 float64 循环
	fmt.Fprintf(&sb, "%s\t} else {\n", ind)
	sb.WriteString(g.genWhilePlain(x, sc, ind+"\t\t"))
	fmt.Fprintf(&sb, "%s\t}\n", ind)
	fmt.Fprintf(&sb, "%s}\n", ind)
	return sb.String(), true
}

// buildNCalc 生成迭代次数 n 的 int64 计算（iv、b 都是整数且 |.|≤2^52，n≥0 不会溢出）。
func buildNCalc(op string, delta int64, i0, bi, nName, ind string) string {
	if delta > 0 {
		switch op {
		case "<=":
			return fmt.Sprintf("%sif %s <= %s {\n%s\t%s = (%s-%s)/%d + 1\n%s} else {\n%s\t%s = 0\n%s}\n",
				ind, i0, bi, ind, nName, bi, i0, delta, ind, ind, nName, ind)
		case "<":
			return fmt.Sprintf("%sif %s < %s {\n%s\t%s = (%s-%s+%d)/%d\n%s} else {\n%s\t%s = 0\n%s}\n",
				ind, i0, bi, ind, nName, bi, i0, delta-1, delta, ind, ind, nName, ind)
		}
	} else {
		k2 := -delta
		switch op {
		case ">=":
			return fmt.Sprintf("%sif %s >= %s {\n%s\t%s = (%s-%s)/%d + 1\n%s} else {\n%s\t%s = 0\n%s}\n",
				ind, i0, bi, ind, nName, i0, bi, k2, ind, ind, nName, ind)
		case ">":
			return fmt.Sprintf("%sif %s > %s {\n%s\t%s = (%s-%s+%d)/%d\n%s} else {\n%s\t%s = 0\n%s}\n",
				ind, i0, bi, ind, nName, i0, bi, k2-1, k2, ind, ind, nName, ind)
		}
	}
	return ind + nName + " = 0\n"
}

// polyBoundExpr 生成 |c0| + |c1|*mx + |c2|*mx*mx 的 Go 表达式（放大后的整数系数）。
func polyBoundExpr(p [3]int64, mx string) string {
	var parts []string
	if p[0] != 0 {
		parts = append(parts, fmt.Sprintf("%d", abs64(p[0])))
	}
	if p[1] != 0 {
		parts = append(parts, fmt.Sprintf("%d*%s", abs64(p[1]), mx))
	}
	if p[2] != 0 {
		parts = append(parts, fmt.Sprintf("%d*%s*%s", abs64(p[2]), mx, mx))
	}
	if len(parts) == 0 {
		return "0"
	}
	return strings.Join(parts, " + ")
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// polyAtExpr 生成 P(A + d) 关于当前变量 A 的 int64 多项式表达式（d 为常数偏移）。
func polyAtExpr(p [3]int64, aVar string, d int64) string {
	c2, c1, c0 := p[2], p[1], p[0]
	b1 := 2*c2*d + c1
	b0 := c2*d*d + c1*d + c0
	var parts []string
	if c2 != 0 {
		parts = append(parts, fmt.Sprintf("(%d)*%s*%s", c2, aVar, aVar))
	}
	if b1 != 0 {
		parts = append(parts, fmt.Sprintf("(%d)*%s", b1, aVar))
	}
	if b0 != 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("(%d)", b0))
	}
	return strings.Join(parts, " + ")
}

// parseIVDelta 从 `iv = iv + K` / `iv = iv - K` / `iv = K + iv` 中提取整数步长 K。
func parseIVDelta(val Expr, ivName string) (int64, bool) {
	bin, ok := val.(*BinOp)
	if !ok {
		return 0, false
	}
	litOf := func(e Expr) (int64, bool) {
		lit, ok := e.(*Literal)
		if !ok {
			return 0, false
		}
		f, ok := lit.Val.(float64)
		if !ok || f != math.Trunc(f) || math.Abs(f) > 1e12 {
			return 0, false
		}
		return int64(f), true
	}
	switch bin.Op {
	case "+":
		if lv, ok := bin.L.(*Var); ok && lv.Name == ivName {
			if k, ok := litOf(bin.R); ok {
				return k, true
			}
		}
		if rv, ok := bin.R.(*Var); ok && rv.Name == ivName {
			if k, ok := litOf(bin.L); ok {
				return k, true
			}
		}
	case "-":
		if lv, ok := bin.L.(*Var); ok && lv.Name == ivName {
			if k, ok := litOf(bin.R); ok {
				return -k, true
			}
		}
	}
	return 0, false
}
