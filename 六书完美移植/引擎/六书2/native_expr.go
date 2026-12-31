package main

import (
	"fmt"
	"sort"
	"strings"
)

func (g *nativeGen) funcLiteral(name string, params []Param, retType string, body *Block, bodyExpr Expr, closureExpr string, isMethod bool, hasSuper bool, ownerExpr string, outerNames map[string]bool, typeParams []string) string {
	extras := []string{}
	if isMethod {
		extras = append(extras, "自我")
		if hasSuper {
			extras = append(extras, "父")
		}
	}
	localNames := map[string]bool{}
	pure := computePure(params, body, bodyExpr, extras, outerNames, localNames)
	num := g.computeNumeric(pure, params, body, extras, bodyExpr)
	// 嵌套函数/匿名函数能看到：外层名字 + 本层自己绑定的名字
	childOuter := unionNames(outerNames, localNames)
	checkRetType := retType
	if typeUsesAnyTypeParam(checkRetType, typeParams) {
		checkRetType = ""
	}
	sc := &nScope{pure: pure, envVar: "local", fnName: name, retType: checkRetType, isMethod: isMethod, hasSuper: hasSuper, localNames: localNames, outer: childOuter, num: num}

	var pb strings.Builder
	// 纯局部变量声明
	names := make([]string, 0, len(pure))
	for n := range pure {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if num[n] {
			fmt.Fprintf(&pb, "var %s float64\n_ = %s\n", pure[n], pure[n])
		} else {
			fmt.Fprintf(&pb, "var %s Value\n_ = %s\n", pure[n], pure[n])
		}
	}
	fmt.Fprintf(&pb, "local := NewEnv(%s)\n_ = local\n_ = self\n_ = line\n_ = ev\n", closureExpr)
	if isMethod {
		if v, ok := pure["自我"]; ok {
			fmt.Fprintf(&pb, "%s = self\n", v)
		} else {
			pb.WriteString("local.define(\"自我\", self)\n")
		}
		if hasSuper {
			sup := fmt.Sprintf("&SuperProxy{Obj: self, Start: %s.Parent}", ownerExpr)
			if v, ok := pure["父"]; ok {
				fmt.Fprintf(&pb, "%s = %s\n", v, sup)
			} else {
				fmt.Fprintf(&pb, "local.define(\"父\", %s)\n", sup)
			}
		}
	}
	// 参数绑定
	required := 0
	for _, p := range params {
		if p.Default == nil {
			required++
		}
	}
	total := len(params)
	fmt.Fprintf(&pb, "if len(args) < %d || len(args) > %d {\n", required, total)
	if required == total {
		fmt.Fprintf(&pb, "\terrf(line, \"「%s」需要 %d 个参数，却给了 %%d 个\", len(args))\n", name, total)
	} else {
		fmt.Fprintf(&pb, "\terrf(line, \"「%s」需要 %d 到 %d 个参数，却给了 %%d 个\", len(args))\n", name, required, total)
	}
	pb.WriteString("}\n")
	for i, p := range params {
		av := g.nextTemp("a")
		fmt.Fprintf(&pb, "var %s Value\n", av)
		if p.Default == nil {
			fmt.Fprintf(&pb, "%s = args[%d]\n", av, i)
		} else {
			fmt.Fprintf(&pb, "if len(args) > %d {\n\t%s = args[%d]\n} else {\n\t%s = %s\n}\n", i, av, i, av, g.expr(p.Default, sc))
		}
		if p.Type != "" && !typeUsesAnyTypeParam(p.Type, typeParams) {
			fmt.Fprintf(&pb, "if !ev.matchesType(%s, %q) { errf(line, \"「%s」的参数「%s」要求是「%s」，得到的是「%%s」\", valueTypeName(%s)) }\n", av, p.Type, name, p.Name, p.Type, av)
		}
		if v, ok := pure[p.Name]; ok {
			if num[p.Name] {
				fmt.Fprintf(&pb, "%s = nMustNum(%s, line)\n", v, av)
			} else {
				fmt.Fprintf(&pb, "%s = %s\n", v, av)
			}
		} else {
			fmt.Fprintf(&pb, "local.define(%q, %s)\n", p.Name, av)
		}
	}
	if bodyExpr != nil {
		fmt.Fprintf(&pb, "return nRet(ev, %s, %q, %q, line)\n", g.expr(bodyExpr, sc), checkRetType, name)
	} else {
		pb.WriteString(g.genStmts(body.Stmts, sc, ""))
		if retType != "" && retType != "空" && retType != "任意" {
			fmt.Fprintf(&pb, "errf(line, \"「%s」声明返回「%s」，但函数跑完了没有返回值\")\n", name, retType)
		}
		pb.WriteString("return nil\n")
	}
	return fmt.Sprintf("func(ev *Evaluator, self *Object, args []Value, line int) Value {\n%s}", pb.String())
}

// ---------- 表达式 ----------

func nativeCheckUnsupported(name string, line int) {
	badPrefixes := []string{"造物_", "联机_", "窗口_", "三维", "鼠标", "锁定鼠标", "开窗口", "关窗口", "清屏", "刷新", "取按键", "按键", "延时"}
	for _, p := range badPrefixes {
		if name == p || strings.HasPrefix(name, p) {
			nativeErr(line, "原生编译暂不支持图形/窗口/联机内置函数「%s」（请用解释器运行这类程序）", name)
		}
	}
}

func (g *nativeGen) cond(e Expr, sc *nScope) string {
	if b, ok := g.boolExpr(e, sc); ok {
		return b
	}
	return "truthy(" + g.expr(e, sc) + ")"
}

func (g *nativeGen) boolExpr(e Expr, sc *nScope) (string, bool) {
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
			if b, ok := g.boolExpr(x.X, sc); ok {
				return "(!" + b + ")", true
			}
		}
	case *BinOp:
		switch x.Op {
		case "&&", "||":
			a, oka := g.boolExpr(x.L, sc)
			if !oka {
				return "", false
			}
			b, okb := g.boolExpr(x.R, sc)
			if !okb {
				return "", false
			}
			return "(" + a + " " + x.Op + " " + b + ")", true
		case "==", "!=", "<", ">", "<=", ">=":
			a, oka := g.numExpr(x.L, sc)
			if !oka {
				return "", false
			}
			b, okb := g.numExpr(x.R, sc)
			if !okb {
				return "", false
			}
			return "(" + a + " " + x.Op + " " + b + ")", true
		}
	}
	return "", false
}

// numExpr 在“操作数都能确定是数字”时生成直接使用 Go float64 的表达式（原生编译提速的关键）。
func (g *nativeGen) numExpr(e Expr, sc *nScope) (string, bool) {
	switch x := e.(type) {
	case *Literal:
		if f, ok := x.Val.(float64); ok {
			return fmt.Sprintf("float64(%s)", fmtNum(f)), true
		}
	case *Var:
		if sc.num[x.Name] {
			if v, ok := sc.pure[x.Name]; ok {
				return v, true
			}
		}
	case *UnaryOp:
		if x.Op == "-" || x.Op == "+" {
			if a, ok := g.numExpr(x.X, sc); ok {
				if x.Op == "-" {
					return "(-" + a + ")", true
				}
				return "(+" + a + ")", true
			}
		}
	case *BinOp:
		switch x.Op {
		case "+", "-", "*", "/", "//", "%", "**":
			a, oka := g.numExpr(x.L, sc)
			if !oka {
				return "", false
			}
			b, okb := g.numExpr(x.R, sc)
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
	case *IndexExpr:
		if idx, ok := g.numExpr(x.Idx, sc); ok {
			return fmt.Sprintf("nNumIndex(ev, %s, %s, %d)", g.expr(x.Obj, sc), idx, x.Line), true
		}
	case *CallExpr:
		if s, ok := g.tryTypedCall(x, sc); ok {
			return s, true
		}
		if s, ok := g.tryFastModuleCall(x, sc); ok {
			return s, true
		}
		if s, ok := g.tryFastMethodCall(x, sc); ok {
			return s, true
		}
		if v, ok := x.Fn.(*Var); ok && nativeNumBuiltins[v.Name] {
			return fmt.Sprintf("nMustNum(%s, %d)", g.expr(x, sc), x.Line), true
		}
	}
	return "", false
}

// tryTypedCall：顶层语句里、目标函数已经定义过（typedVisible）、实参都能数值化时，
// 直接调用强类型纯数值函数（返回 float64，可直接当 Value 用）。
