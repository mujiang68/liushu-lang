package main

// 六书 2.8 原生编译性能优化（二）：集合快路径、对象/方法特化、模块 AOT。
// 本文件只参与编译器自身构建（不进 nativeKeep / 原生产物运行时模板）。

import (
	"fmt"
	"sort"
	"strings"
)

// assignsNameBlock 判断一段语句（不进入嵌套函数/类）里是否有对 name 的赋值。
func assignsNameBlock(b *Block, name string) bool {
	if b == nil {
		return false
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *AssignStmt:
			for _, n := range assignNames(x) {
				if n == name {
					return true
				}
			}
		case *IfStmt:
			for _, arm := range x.Arms {
				if assignsNameBlock(arm.Body, name) {
					return true
				}
			}
			if assignsNameBlock(x.Else, name) {
				return true
			}
		case *WhileStmt:
			if assignsNameBlock(x.Body, name) {
				return true
			}
		case *ForInStmt:
			if x.Name == name || assignsNameBlock(x.Body, name) {
				return true
			}
		case *ForRangeStmt:
			if x.Name == name || assignsNameBlock(x.Body, name) {
				return true
			}
		case *TryStmt:
			if x.CatchName == name || assignsNameBlock(x.Try, name) || assignsNameBlock(x.Catch, name) || assignsNameBlock(x.Finally, name) {
				return true
			}
		case *MatchStmt:
			for _, mc := range x.Cases {
				if assignsNameBlock(mc.Body, name) {
					return true
				}
			}
			if assignsNameBlock(x.Default, name) {
				return true
			}
		case *Block:
			if assignsNameBlock(x, name) {
				return true
			}
		}
	}
	return false
}

// tryFastExprStmt：顶层 `附加(数值列表, 数字)` 语句直接操作数值 Nums（不装箱、不查内置表）。
func (g *nativeGen) tryFastExprStmt(x *ExprStmt, sc *nScope, ind string) (string, bool) {
	ce, ok := x.X.(*CallExpr)
	if !ok || len(ce.Args) != 2 || !sc.isTop {
		return "", false
	}
	v, ok := ce.Fn.(*Var)
	if !ok || v.Name != "附加" || g.topAssigned["附加"] {
		return "", false
	}
	val, ok := g.numExpr(ce.Args[1], sc)
	if !ok {
		return "", false
	}
	obj := g.expr(ce.Args[0], sc)
	oName := g.nextTemp("apO")
	vName := g.nextTemp("apV")
	lName := g.nextTemp("apL")
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s{\n", ind)
	fmt.Fprintf(&sb, "%s\tvar %s Value = %s\n", ind, oName, obj)
	fmt.Fprintf(&sb, "%s\t%s := %s\n", ind, vName, val)
	fmt.Fprintf(&sb, "%s\tif %s, _ok := %s.(*List); _ok && %s.NumOnly {\n", ind, lName, oName, lName)
	fmt.Fprintf(&sb, "%s\t\t%s.Nums = append(%s.Nums, %s)\n", ind, lName, lName, vName)
	fmt.Fprintf(&sb, "%s\t} else {\n", ind)
	fmt.Fprintf(&sb, "%s\t\t_ = nAppendFast(ev, %s, %s, %d)\n", ind, oName, vName, ce.Line)
	fmt.Fprintf(&sb, "%s\t}\n%s}\n", ind, ind)
	return sb.String(), true
}

// tryFastIndexAssign：`字典[数字] = 数字` / `列表[数字] = 数字` 的数值快路径。
func (g *nativeGen) tryFastIndexAssign(x *IndexAssignStmt, sc *nScope, ind string) (string, bool) {
	idx, ok := g.numExpr(x.Idx, sc)
	if !ok {
		return "", false
	}
	val, ok := g.numExpr(x.Val, sc)
	if !ok {
		return "", false
	}
	obj := g.expr(x.Obj, sc)
	oName := g.nextTemp("ixO")
	iName := g.nextTemp("ixI")
	vName := g.nextTemp("ixV")
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s{\n", ind)
	fmt.Fprintf(&sb, "%s\tvar %s Value = %s\n", ind, oName, obj)
	fmt.Fprintf(&sb, "%s\t%s := %s\n", ind, iName, idx)
	fmt.Fprintf(&sb, "%s\t%s := %s\n", ind, vName, val)
	fmt.Fprintf(&sb, "%s\tif _, _ok := %s.(*Dict); _ok {\n", ind, oName)
	fmt.Fprintf(&sb, "%s\t\tnIndexSetNum(%s, %s, %s, %d)\n", ind, oName, iName, vName, x.Line)
	fmt.Fprintf(&sb, "%s\t} else {\n", ind)
	fmt.Fprintf(&sb, "%s\t\tnIndexSetNum(%s, %s, %s, %d)\n", ind, oName, iName, vName, x.Line)
	fmt.Fprintf(&sb, "%s\t}\n%s}\n", ind, ind)
	return sb.String(), true
}

// tryFastForIn：顶层/函数内 `遍历 变量 在 序列`，若序列是数值列表（NumOnly）则直接遍历 []float64，
// 循环变量在快分支里是原生 float64；其他情况回退原通用遍历（Value）。
func (g *nativeGen) tryFastForIn(x *ForInStmt, sc *nScope, ind string) (string, bool) {
	if _, ok := sc.pure[x.Name]; !ok {
		return "", false
	}
	if sc.num[x.Name] {
		return "", false
	}
	if assignsNameBlock(x.Body, x.Name) {
		return "", false
	}
	seq := g.expr(x.Iter, sc)
	seqName := g.nextTemp("fiSeq")
	lName := g.nextTemp("fiL")
	nvName := g.nextTemp("fiN")
	label := g.nextTemp("L")

	fast := *sc
	fast.pure = copyNameMap(sc.pure)
	fast.pure[x.Name] = nvName
	fast.num = copyNameBool(sc.num)
	fast.num[x.Name] = true
	fast.loopLabels = append(append([]string{}, sc.loopLabels...), label)

	fallback := *sc
	fLabel := g.nextTemp("L")
	fallback.loopLabels = append(append([]string{}, sc.loopLabels...), fLabel)
	itName := g.nextTemp("it")
	valName := g.nextTemp("iv")

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s{\n", ind)
	fmt.Fprintf(&sb, "%s\tvar %s Value = %s\n", ind, seqName, seq)
	fmt.Fprintf(&sb, "%s\tif %s, _ok := %s.(*List); _ok && %s.NumOnly {\n", ind, lName, seqName, lName)
	fmt.Fprintf(&sb, "%s\t%s: for _, %s := range %s.Nums {\n", ind, label, nvName, lName)
	sb.WriteString(g.genStmts(x.Body.Stmts, &fast, ind+"\t\t"))
	fmt.Fprintf(&sb, "%s\t\tif false { break %s }\n%s\t}\n", ind, label, ind)
	fmt.Fprintf(&sb, "%s\t} else {\n", ind)
	fmt.Fprintf(&sb, "%s\t\t%s := nIter(%s, %d)\n", ind, itName, seqName, x.Line)
	fmt.Fprintf(&sb, "%s\t%s: for _, %s := range %s {\n", ind, fLabel, valName, itName)
	sb.WriteString(g.genAssign(x.Name, valName, &fallback, ind+"\t\t"))
	sb.WriteString(g.genStmts(x.Body.Stmts, &fallback, ind+"\t\t"))
	fmt.Fprintf(&sb, "%s\t\tif false { break %s }\n%s\t\t}\n", ind, fLabel, ind)
	fmt.Fprintf(&sb, "%s\t}\n%s}\n", ind, ind)
	return sb.String(), true
}

func copyNameMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyNameBool(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// 占位，防止 sort 未使用（后续对象/模块优化会用到）。
var _ = sort.Strings
