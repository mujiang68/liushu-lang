package main

import (
	"fmt"
	"strconv"
	"strings"
)

func (g *nativeGen) tryTypedCall(x *CallExpr, sc *nScope) (string, bool) {
	v, ok := x.Fn.(*Var)
	if !ok || !sc.isTop {
		return "", false
	}
	if _, pureLocal := sc.pure[v.Name]; pureLocal {
		return "", false
	}
	sig := g.typedVisible[v.Name]
	if sig == nil || len(x.Args) != len(sig.params) {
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
	return fmt.Sprintf("%s(%s)", sig.fnGo, strings.Join(args, ", ")), true
}

func (g *nativeGen) expr(e Expr, sc *nScope) string {
	switch x := e.(type) {
	case *Literal:
		switch v := x.Val.(type) {
		case nil:
			return "nil"
		case bool:
			if v {
				return "true"
			}
			return "false"
		case float64:
			return "float64(" + fmtNum(v) + ")"
		case string:
			return strconv.Quote(v)
		}
		return "nil"
	case *InterpStr:
		parts := make([]string, 0, len(x.Parts))
		for _, p := range x.Parts {
			if p.E == nil {
				parts = append(parts, strconv.Quote(p.Lit))
			} else {
				parts = append(parts, "toText("+g.expr(p.E, sc)+", false)")
			}
		}
		if len(parts) == 0 {
			return `""`
		}
		return "strings.Join([]string{" + strings.Join(parts, ", ") + `}, "")`
	case *Var:
		nativeCheckUnsupported(x.Name, x.Line)
		if v, ok := sc.pure[x.Name]; ok {
			if sc.isTop && g.fastObjVars != nil && g.fastObjVars[x.Name] != nil {
				return "nObjValue(" + v + ")"
			}
			return v
		}
		return fmt.Sprintf("%s.get(%q, %d)", sc.envVar, x.Name, x.Line)
	case *UnaryOp:
		inner := g.expr(x.X, sc)
		switch x.Op {
		case "-":
			return fmt.Sprintf("nNeg(%s, %d)", inner, x.Line)
		case "+":
			return fmt.Sprintf("nPos(%s, %d)", inner, x.Line)
		case "!":
			return fmt.Sprintf("(!truthy(%s))", inner)
		case "~":
			return fmt.Sprintf("nBitNot(%s, %d)", inner, x.Line)
		}
	case *BinOp:
		switch x.Op {
		case "&&", "||":
			if b, ok := g.boolExpr(x, sc); ok {
				return b
			}
		case "==", "!=", "<", ">", "<=", ">=":
			if b, ok := g.boolExpr(x, sc); ok {
				return b
			}
		default:
			if n, ok := g.numExpr(x, sc); ok {
				return n
			}
		}
		l := g.expr(x.L, sc)
		r := g.expr(x.R, sc)
		switch x.Op {
		case "&&":
			return fmt.Sprintf("(truthy(%s) && truthy(%s))", l, r)
		case "||":
			return fmt.Sprintf("(truthy(%s) || truthy(%s))", l, r)
		case "+":
			return fmt.Sprintf("nAdd(%s, %s, %d)", l, r, x.Line)
		case "*":
			return fmt.Sprintf("nMul(%s, %s, %d)", l, r, x.Line)
		case "-", "/", "//", "%", "**":
			return fmt.Sprintf("nNumOp(%q, %s, %s, %d)", x.Op, l, r, x.Line)
		case "&", "|", "^", "<<", ">>":
			return fmt.Sprintf("nBitOp(%q, %s, %s, %d)", x.Op, l, r, x.Line)
		case "==":
			return fmt.Sprintf("equal(%s, %s)", l, r)
		case "!=":
			return fmt.Sprintf("(!equal(%s, %s))", l, r)
		case "<", ">", "<=", ">=":
			return fmt.Sprintf("nCmp(%q, %s, %s, %d)", x.Op, l, r, x.Line)
		}
	case *ListLit:
		if len(x.Items) == 0 {
			return "&List{NumOnly: true}"
		}
		items := make([]string, len(x.Items))
		for i, it := range x.Items {
			items[i] = g.expr(it, sc)
		}
		return "&List{Items: []Value{" + strings.Join(items, ", ") + "}}"
	case *DictLit:
		if len(x.Keys) == 0 {
			return "NewNumDict()"
		}
		args := make([]string, 0, len(x.Keys)*2+1)
		args = append(args, strconv.Itoa(x.Line))
		for i := range x.Keys {
			args = append(args, g.expr(x.Keys[i], sc), g.expr(x.Vals[i], sc))
		}
		return "nMakeDict(" + strings.Join(args, ", ") + ")"
	case *ListComp:
		return g.genListComp(x, sc)
	case *DictComp:
		return g.genDictComp(x, sc)
	case *IndexExpr:
		return fmt.Sprintf("ev.indexValue(%s, %s, %d)", g.expr(x.Obj, sc), g.expr(x.Idx, sc), x.Line)
	case *SliceExpr:
		start := "nil"
		stop := "nil"
		hasStart := "false"
		hasStop := "false"
		if x.Start != nil {
			start = g.expr(x.Start, sc)
			hasStart = "true"
		}
		if x.Stop != nil {
			stop = g.expr(x.Stop, sc)
			hasStop = "true"
		}
		return fmt.Sprintf("nSlice(%s, %s, %s, %s, %s, %d)", g.expr(x.Obj, sc), start, stop, hasStart, hasStop, x.Line)
	case *CallExpr:
		if s, ok := g.tryTypedCall(x, sc); ok {
			return s
		}
		if s, ok := g.tryFastModuleCall(x, sc); ok {
			return s
		}
		if s, ok := g.tryFastMethodCall(x, sc); ok {
			return s
		}
		var args []string
		for _, a := range x.Args {
			args = append(args, g.expr(a, sc))
		}
		fnExpr := g.expr(x.Fn, sc)
		if v, ok := x.Fn.(*Var); ok {
			nativeCheckUnsupported(v.Name, x.Line)
			// 2.6 修复：只有名字不在纯局部变量表里时，才走 getCall(callCtx=true) 取未定义提示；
			// 顶层/局部「纯变量」（如「设 平方 = 法(甲) -> 甲*甲」）直接用生成的 Go 变量，不能查 env。
			if _, pureLocal := sc.pure[v.Name]; !pureLocal {
				fnExpr = fmt.Sprintf("%s.getCall(%q, %d, true)", sc.envVar, v.Name, x.Line)
			}
		}
		return fmt.Sprintf("ev.callValue(%s, []Value{%s}, %d)", fnExpr, strings.Join(args, ", "), x.Line)
	case *MemberExpr:
		return fmt.Sprintf("ev.getMember(%s, %q, %d)", g.expr(x.Obj, sc), x.Name, x.Line)
	case *NewExpr:
		if s, ok := g.tryFastNew(x, sc); ok {
			return s
		}
		var args []string
		for _, a := range x.Args {
			args = append(args, g.expr(a, sc))
		}
		return fmt.Sprintf("nNew(ev, %s, %q, []Value{%s}, %d)", sc.envVar, x.Class, strings.Join(args, ", "), x.Line)
	case *LambdaExpr:
		fn := g.funcLiteral("匿名函数", x.Params, x.ReturnType, nil, x.Body, sc.envVar, false, false, "", sc.outer, nil)
		return fmt.Sprintf("func() Value { return &UserFunc{Name: \"匿名函数\", Native: %s} }()", fn)
	}
	nativeErr(0, "原生编译：不认识的表达式 %T", e)
	return "nil"
}

// genListComp 把列表推导式编译成「构造列表 + 循环追加」的闭包（与解释器同语义）。
// 推导变量写入闭包内的子环境，不泄漏到外层；元素/条件可读外部变量。
func (g *nativeGen) genListComp(x *ListComp, sc *nScope) string {
	res := g.nextTemp("lc")
	loc := g.nextTemp("loc")
	locSc := *sc
	locSc.envVar = loc
	lsc := &locSc
	var sb strings.Builder
	fmt.Fprintf(&sb, "(func() Value {\n\t%s := NewEnv(%s)\n\t%s := &List{}\n", loc, sc.envVar, res)
	if x.Range {
		st := g.nextTemp("st")
		sp := g.nextTemp("sp")
		step := g.nextTemp("step")
		i := g.nextTemp("i")
		fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「从」后面的数\")\n", st, g.expr(x.Start, sc), x.Line)
		fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「到」后面的数\")\n", sp, g.expr(x.End, sc), x.Line)
		if x.Step != nil {
			fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「步」后面的数\")\n", step, g.expr(x.Step, sc), x.Line)
		} else {
			fmt.Fprintf(&sb, "\t%s := 1\n", step)
		}
		fmt.Fprintf(&sb, "\tif %s == 0 { errf(%d, \"「步」不能是 0\") }\n", step, x.Line)
		fmt.Fprintf(&sb, "\tfor %s := %s; (%s > 0 && %s < %s) || (%s < 0 && %s > %s); %s += %s {\n", i, st, step, i, sp, step, i, sp, i, step)
		fmt.Fprintf(&sb, "\t\t%s.assign(%q, float64(%s))\n", locSc.envVar, x.Var, i)
	} else {
		it := g.nextTemp("it")
		iv := g.nextTemp("iv")
		fmt.Fprintf(&sb, "\t%s := nIter(%s, %d)\n", it, g.expr(x.Iter, sc), x.Line)
		fmt.Fprintf(&sb, "\tfor _, %s := range %s {\n", iv, it)
		fmt.Fprintf(&sb, "\t\t%s.assign(%q, %s)\n", locSc.envVar, x.Var, iv)
	}
	append := fmt.Sprintf("%s.Items = append(%s.Items, %s)", res, res, g.expr(x.Elm, lsc))
	if x.Cond != nil {
		fmt.Fprintf(&sb, "\t\tif truthy(%s) {\n\t\t\t%s\n\t\t}\n", g.expr(x.Cond, lsc), append)
	} else {
		fmt.Fprintf(&sb, "\t\t%s\n", append)
	}
	sb.WriteString("\t}\n")
	fmt.Fprintf(&sb, "\treturn %s\n})()", res)
	return sb.String()
}

// genDictComp 把字典推导式编译成「构造字典 + 循环写入」的闭包（重复键后者覆盖）。
// 推导变量写入闭包内的子环境，不泄漏到外层；键/值/条件可读外部变量。
func (g *nativeGen) genDictComp(x *DictComp, sc *nScope) string {
	res := g.nextTemp("dc")
	loc := g.nextTemp("loc")
	locSc := *sc
	locSc.envVar = loc
	lsc := &locSc
	var sb strings.Builder
	fmt.Fprintf(&sb, "(func() Value {\n\t%s := NewEnv(%s)\n\t%s := nMakeDict(%d).(*Dict)\n", loc, sc.envVar, res, x.Line)
	if x.Range {
		st := g.nextTemp("st")
		sp := g.nextTemp("sp")
		step := g.nextTemp("step")
		i := g.nextTemp("i")
		fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「从」后面的数\")\n", st, g.expr(x.Start, sc), x.Line)
		fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「到」后面的数\")\n", sp, g.expr(x.End, sc), x.Line)
		if x.Step != nil {
			fmt.Fprintf(&sb, "\t%s := asInt(%s, %d, \"「步」后面的数\")\n", step, g.expr(x.Step, sc), x.Line)
		} else {
			fmt.Fprintf(&sb, "\t%s := 1\n", step)
		}
		fmt.Fprintf(&sb, "\tif %s == 0 { errf(%d, \"「步」不能是 0\") }\n", step, x.Line)
		fmt.Fprintf(&sb, "\tfor %s := %s; (%s > 0 && %s < %s) || (%s < 0 && %s > %s); %s += %s {\n", i, st, step, i, sp, step, i, sp, i, step)
		fmt.Fprintf(&sb, "\t\t%s.assign(%q, float64(%s))\n", locSc.envVar, x.Var, i)
	} else {
		it := g.nextTemp("it")
		iv := g.nextTemp("iv")
		fmt.Fprintf(&sb, "\t%s := nIter(%s, %d)\n", it, g.expr(x.Iter, sc), x.Line)
		fmt.Fprintf(&sb, "\tfor _, %s := range %s {\n", iv, it)
		fmt.Fprintf(&sb, "\t\t%s.assign(%q, %s)\n", locSc.envVar, x.Var, iv)
	}
	body := fmt.Sprintf("%s.set(%s, %s)", res, g.expr(x.Key, lsc), g.expr(x.Val, lsc))
	if x.Cond != nil {
		fmt.Fprintf(&sb, "\t\tif truthy(%s) {\n\t\t\t%s\n\t\t}\n", g.expr(x.Cond, lsc), body)
	} else {
		fmt.Fprintf(&sb, "\t\t%s\n", body)
	}
	sb.WriteString("\t}\n")
	fmt.Fprintf(&sb, "\treturn %s\n})()", res)
	return sb.String()
}

func nativeErr(line int, format string, args ...any) {
	panic(&LSErr{Msg: fmt.Sprintf(format, args...), Line: line})
}
