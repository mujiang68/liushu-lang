package main

import (
	"fmt"
	"strconv"
	"strings"
)

func (g *nativeGen) genStmt(st Stmt, sc *nScope, ind string) string {
	switch x := st.(type) {
	case *AssignStmt:
		names := assignNames(x)
		if len(names) == 1 && !x.Const && !x.Destructure {
			return g.genAssignExpr(names[0], x.Val, sc, ind, x.Line)
		}
		var b strings.Builder
		b.WriteString(ind + "{\n")
		if len(names) == 1 && !x.Destructure {
			b.WriteString(fmt.Sprintf("%s\t%s.defineConst(%q, %s)\n", ind, sc.envVar, names[0], g.expr(x.Val, sc)))
		} else {
			b.WriteString(fmt.Sprintf("%s\t_d := destructure(%s, %d, %d)\n", ind, g.expr(x.Val, sc), len(names), x.Line))
			for i, n := range names {
				if x.Const {
					b.WriteString(fmt.Sprintf("%s\t%s.defineConst(%q, _d[%d])\n", ind, sc.envVar, n, i))
				} else {
					b.WriteString(g.genAssignValue(n, fmt.Sprintf("_d[%d]", i), sc, ind+"\t", x.Line))
				}
			}
		}
		b.WriteString(ind + "}\n")
		return b.String()
	case *IndexAssignStmt:
		if code, ok := g.tryFastIndexAssign(x, sc, ind); ok {
			return code
		}
		return fmt.Sprintf("%snIndexSet(%s, %s, %s, %d)\n", ind, g.expr(x.Obj, sc), g.expr(x.Idx, sc), g.expr(x.Val, sc), x.Line)
	case *SetFieldStmt:
		return fmt.Sprintf("%snSetField(%s, %q, %s, %d)\n", ind, g.expr(x.Obj, sc), x.Field, g.expr(x.Val, sc), x.Line)
	case *SayStmt:
		if len(x.Items) == 0 {
			return ind + "lsPrintln()\n"
		}
		parts := make([]string, 0, len(x.Items))
		for _, it := range x.Items {
			parts = append(parts, "toText("+g.expr(it, sc)+", false)")
		}
		return fmt.Sprintf("%slsPrintln(%s)\n", ind, strings.Join(parts, ", "))
	case *ExprStmt:
		if code, ok := g.tryFastExprStmt(x, sc, ind); ok {
			return code
		}
		return fmt.Sprintf("%s_ = %s\n", ind, g.expr(x.X, sc))
	case *IfStmt:
		var sb strings.Builder
		for i, arm := range x.Arms {
			kw := "if"
			if i > 0 {
				kw = "} else if"
			}
			fmt.Fprintf(&sb, "%s%s %s {\n", ind, kw, g.cond(arm.Cond, sc))
			sb.WriteString(g.genStmts(arm.Body.Stmts, sc, ind+"\t"))
		}
		if x.Else != nil {
			fmt.Fprintf(&sb, "%s} else {\n", ind)
			sb.WriteString(g.genStmts(x.Else.Stmts, sc, ind+"\t"))
		}
		if len(x.Arms) > 0 || x.Else != nil {
			fmt.Fprintf(&sb, "%s}\n", ind)
		}
		return sb.String()
	case *WhileStmt:
		if code, ok := g.tryIntWhile(x, sc, ind); ok {
			return code
		}
		return g.genWhilePlain(x, sc, ind)
	case *ForInStmt:
		if code, ok := g.tryFastForIn(x, sc, ind); ok {
			return code
		}
		label := g.nextTemp("L")
		itName := g.nextTemp("it")
		valName := g.nextTemp("iv")
		inner := *sc
		inner.loopLabels = append(append([]string{}, sc.loopLabels...), label)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s%s := nIter(%s, %d)\n", ind, itName, g.expr(x.Iter, sc), x.Line)
		fmt.Fprintf(&sb, "%s%s: for _, %s := range %s {\n", ind, label, valName, itName)
		sb.WriteString(g.genAssign(x.Name, valName, &inner, ind+"\t"))
		sb.WriteString(g.genStmts(x.Body.Stmts, &inner, ind+"\t"))
		fmt.Fprintf(&sb, "%s\tif false { break %s }\n%s}\n", ind, label, ind)
		return sb.String()
	case *ForRangeStmt:
		label := g.nextTemp("L")
		stName := g.nextTemp("st")
		spName := g.nextTemp("sp")
		stepName := g.nextTemp("step")
		iName := g.nextTemp("i")
		inner := *sc
		inner.loopLabels = append(append([]string{}, sc.loopLabels...), label)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s%s := asInt(%s, %d, \"「从」后面的数\")\n", ind, stName, g.expr(x.Start, sc), x.Line)
		fmt.Fprintf(&sb, "%s%s := asInt(%s, %d, \"「到」后面的数\")\n", ind, spName, g.expr(x.Stop, sc), x.Line)
		if x.Step != nil {
			fmt.Fprintf(&sb, "%s%s := asInt(%s, %d, \"「步」后面的数\")\n", ind, stepName, g.expr(x.Step, sc), x.Line)
		} else {
			fmt.Fprintf(&sb, "%s%s := 1\n", ind, stepName)
		}
		fmt.Fprintf(&sb, "%sif %s == 0 {\n%s\terrf(%d, \"「步」不能是 0\")\n%s}\n", ind, stepName, ind, x.Line, ind)
		fmt.Fprintf(&sb, "%s%s: for %s := %s; (%s > 0 && %s <= %s) || (%s < 0 && %s >= %s); %s += %s {\n", ind, label, iName, stName, stepName, iName, spName, stepName, iName, spName, iName, stepName)
		sb.WriteString(g.genAssign(x.Name, "float64("+iName+")", &inner, ind+"\t"))
		sb.WriteString(g.genStmts(x.Body.Stmts, &inner, ind+"\t"))
		fmt.Fprintf(&sb, "%s\tif false { break %s }\n%s}\n", ind, label, ind)
		return sb.String()
	case *FuncDefStmt:
		fn := g.funcLiteral(x.Name, x.Params, x.ReturnType, x.Body, nil, sc.envVar, false, false, "", sc.outer, x.TypeParams)
		if sig := g.typedTopDef[x]; sig != nil {
			g.typedVisible[x.Name] = sig
			// 2.9：强类型纯数值函数被当值传递（例如交给「启动线程」、高阶函数）时，
			// 也走编译好的直调快路径；只有参数个数或类型不匹配时才退回通用实现，保持报错语义一致。
			var wb strings.Builder
			fmt.Fprintf(&wb, "%s{\n%s\tgenericFn%d := %s\n", ind, ind, x.Line, fn)
			fmt.Fprintf(&wb, "%s\tfastFn%d := %s\n", ind, x.Line, sig.fnGo)
			fmt.Fprintf(&wb, "%s\t%s.define(%q, &UserFunc{Name: %q, TypeParams: %s, Params: %s, ReturnType: %q, Native: func(ev *Evaluator, self *Object, args []Value, line int) Value {\n", ind, sc.envVar, x.Name, x.Name, nTypeParamsLiteral(x.TypeParams), nParamsLiteral(x.Params), x.ReturnType)
			fmt.Fprintf(&wb, "%s\t\tif len(args) == %d {\n", ind, len(sig.params))
			for i := range sig.params {
				fmt.Fprintf(&wb, "%s\t\t\tif x%d, ok := asNum(args[%d]); ok {\n", ind, i, i)
			}
			callArgs := make([]string, len(sig.params))
			for i := range sig.params {
				callArgs[i] = fmt.Sprintf("x%d", i)
			}
			fmt.Fprintf(&wb, "%s\t\t\t\treturn fastFn%d(%s)\n", ind, x.Line, strings.Join(callArgs, ", "))
			for range sig.params {
				fmt.Fprintf(&wb, "%s\t\t\t}\n", ind)
			}
			fmt.Fprintf(&wb, "%s\t\t}\n", ind)
			fmt.Fprintf(&wb, "%s\t\treturn genericFn%d(ev, self, args, line)\n", ind, x.Line)
			fmt.Fprintf(&wb, "%s\t}})\n%s}\n", ind, ind)
			return wb.String()
		}
		return fmt.Sprintf("%s%s.define(%q, &UserFunc{Name: %q, TypeParams: %s, Params: %s, ReturnType: %q, Native: %s})\n", ind, sc.envVar, x.Name, x.Name, nTypeParamsLiteral(x.TypeParams), nParamsLiteral(x.Params), x.ReturnType, fn)
	case *ClassDefStmt:
		if !sc.isTop {
			nativeErr(x.Line, "原生编译暂不支持在函数内部定义类「%s」", x.Name)
		}
		return g.genClassDef(x, sc, ind)
	case *InterfaceDefStmt:
		if !sc.isTop {
			nativeErr(x.Line, "原生编译暂不支持在函数内部定义接口「%s」", x.Name)
		}
		var ms []string
		for _, m := range x.Methods {
			var ps []string
			for _, p := range m.Params {
				ps = append(ps, fmt.Sprintf("{Name: %q, Type: %q}", p.Name, p.Type))
			}
			ms = append(ms, fmt.Sprintf("{Name: %q, Params: []Param{%s}, ReturnType: %q, Line: %d}", m.Name, strings.Join(ps, ", "), m.ReturnType, m.Line))
		}
		return fmt.Sprintf("%snDefineInterface(env, %q, []InterfaceMethod{%s}, %d)\n", ind, x.Name, strings.Join(ms, ", "), x.Line)
	case *EnumDefStmt:
		members := make([]string, len(x.Members))
		for i, m := range x.Members {
			members[i] = strconv.Quote(m)
		}
		return fmt.Sprintf("%snDefineEnum(env, %q, []string{%s}, %d)\n", ind, x.Name, strings.Join(members, ", "), x.Line)
	case *MatchStmt:
		return g.genMatch(x, sc, ind)
	case *TryStmt:
		if nativeStmtsEscape(x.Try, 0) || nativeStmtsEscape(x.Catch, 0) || nativeStmtsEscape(x.Finally, 0) {
			nativeErr(x.Line, "原生编译暂不支持在「尝试/捕获/最后」里使用会跳出外层的「返/跳出/跳过」（可先把结果存入变量，离开尝试块后再返回）")
		}
		return g.genTry(x, sc, ind)
	case *ThrowStmt:
		return fmt.Sprintf("%spanic(&Thrown{Val: %s, Line: %d})\n", ind, g.expr(x.Val, sc), x.Line)
	case *ReturnStmt:
		if sc.isTop {
			nativeErr(x.Line, "原生编译：最外层不能使用「返」")
		}
		val := "nil"
		if x.Val != nil {
			val = g.expr(x.Val, sc)
		}
		return fmt.Sprintf("%sreturn nRet(ev, %s, %q, %q, %d)\n", ind, val, sc.retType, sc.fnName, x.Line)
	case *BreakStmt:
		if len(sc.loopLabels) == 0 {
			nativeErr(x.Line, "「跳出」只能写在循环里面")
		}
		return fmt.Sprintf("%sbreak %s\n", ind, sc.loopLabels[len(sc.loopLabels)-1])
	case *ContinueStmt:
		if len(sc.loopLabels) == 0 {
			nativeErr(x.Line, "「跳过」只能写在循环里面")
		}
		return fmt.Sprintf("%scontinue %s\n", ind, sc.loopLabels[len(sc.loopLabels)-1])
	case *ImportStmt:
		if x.Alias == "" && !x.Self {
			nativeErr(x.Line, "原生编译内部错误：还有没展开的「引入」")
			return ""
		}
		v := g.nextTemp("nm")
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s%s := ev.loadModule(%q, %d)\n", ind, v, x.Resolved, x.Line)
		if x.Alias != "" {
			if g.aotAliasGlobal != nil {
				if gv := g.aotAliasGlobal[x.Alias]; gv != "" && x.Resolved != "" {
					if mod := g.aotPending[x.Resolved]; mod != nil {
						fmt.Fprintf(&sb, "%s%s = %s\n", ind, gv, v)
					}
				}
			}
			fmt.Fprintf(&sb, "%senv.define(%q, %s)\n", ind, x.Alias, v)
		}
		for _, n := range x.Names {
			fmt.Fprintf(&sb, "%sif vv, ok := %s.Exports[%q]; ok { env.define(%q, vv) } else { errf(%d, \"模块「%s」没有公开「%s」\") }\n", ind, v, n, n, x.Line, x.ResolvedName, n)
		}
		return sb.String()
	case *ExportStmt, *ModuleDeclStmt:
		// 导出名单与模块声明只服务于模块加载，原生生成时不产出代码
		return ""
	case *Block:
		return g.genStmts(x.Stmts, sc, ind)
	}
	nativeErr(0, "原生编译：不认识的语句 %T", st)
	return ""
}

func (g *nativeGen) genMatch(x *MatchStmt, sc *nScope, ind string) string {
	subj := g.nextTemp("m")
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s{\n%s\tvar %s Value = %s\n", ind, ind, subj, g.expr(x.Subject, sc))
	if len(x.Cases) == 0 {
		fmt.Fprintf(&sb, "%s\t_ = %s\n", ind, subj)
	}
	first := true
	for _, mc := range x.Cases {
		var conds []string
		for _, p := range mc.Patterns {
			conds = append(conds, fmt.Sprintf("equal(%s, %s)", subj, g.expr(p, sc)))
		}
		kw := "if"
		if !first {
			kw = "} else if"
		}
		fmt.Fprintf(&sb, "%s\t%s %s {\n", ind, kw, strings.Join(conds, " || "))
		sb.WriteString(g.genStmts(mc.Body.Stmts, sc, ind+"\t\t"))
		first = false
	}
	if x.Default != nil {
		if first {
			fmt.Fprintf(&sb, "%s\t{\n", ind)
		} else {
			fmt.Fprintf(&sb, "%s\t} else {\n", ind)
		}
		sb.WriteString(g.genStmts(x.Default.Stmts, sc, ind+"\t\t"))
		fmt.Fprintf(&sb, "%s\t}\n", ind)
	} else if !first {
		fmt.Fprintf(&sb, "%s\t}\n", ind)
	}
	fmt.Fprintf(&sb, "%s}\n", ind)
	return sb.String()
}

// nativeStmtsEscape 判断一段语句里是否有会跳出“尝试块”的控制流（返，或不在本段循环内的跳出/跳过）。
func nativeStmtsEscape(b *Block, loopDepth int) bool {
	if b == nil {
		return false
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *ReturnStmt:
			return true
		case *BreakStmt, *ContinueStmt:
			if loopDepth == 0 {
				return true
			}
		case *IfStmt:
			for _, arm := range x.Arms {
				if nativeStmtsEscape(arm.Body, loopDepth) {
					return true
				}
			}
			if nativeStmtsEscape(x.Else, loopDepth) {
				return true
			}
		case *WhileStmt:
			if nativeStmtsEscape(x.Body, loopDepth+1) {
				return true
			}
		case *ForInStmt:
			if nativeStmtsEscape(x.Body, loopDepth+1) {
				return true
			}
		case *ForRangeStmt:
			if nativeStmtsEscape(x.Body, loopDepth+1) {
				return true
			}
		case *TryStmt:
			if nativeStmtsEscape(x.Try, loopDepth) || nativeStmtsEscape(x.Catch, loopDepth) || nativeStmtsEscape(x.Finally, loopDepth) {
				return true
			}
		case *MatchStmt:
			for _, mc := range x.Cases {
				if nativeStmtsEscape(mc.Body, loopDepth) {
					return true
				}
			}
			if nativeStmtsEscape(x.Default, loopDepth) {
				return true
			}
		case *Block:
			if nativeStmtsEscape(x, loopDepth) {
				return true
			}
		}
	}
	return false
}

func (g *nativeGen) genTry(x *TryStmt, sc *nScope, ind string) string {
	eName := g.nextTemp("tryE")
	hasName := g.nextTemp("tryHas")
	var sb strings.Builder
	fmt.Fprintf(&sb, "%svar %s any\n%s%s := false\n", ind, eName, ind, hasName)
	// 尝试块：在匿名函数里执行并 recover 六书错误/主动抛出
	fmt.Fprintf(&sb, "%sfunc() {\n%s\tdefer func() {\n%s\t\tif r := recover(); r != nil {\n%s\t\t\tnTryCaught(r, &%s, &%s)\n%s\t\t}\n%s\t}()\n", ind, ind, ind, ind, eName, hasName, ind, ind)
	sb.WriteString(g.genStmts(x.Try.Stmts, sc, ind+"\t"))
	fmt.Fprintf(&sb, "%s}()\n", ind)
	if x.Catch != nil {
		fmt.Fprintf(&sb, "%sif %s {\n", ind, hasName)
		sb.WriteString(g.genAssign(x.CatchName, "nCaughtValue("+eName+")", sc, ind+"\t"))
		fmt.Fprintf(&sb, "%s\tfunc() {\n%s\t\tdefer func() {\n%s\t\t\tif r := recover(); r != nil {\n", ind, ind, ind)
		if x.Finally != nil {
			sb.WriteString(g.genStmts(x.Finally.Stmts, sc, ind+"\t\t\t\t"))
		}
		fmt.Fprintf(&sb, "%s\t\t\t\tpanic(r)\n%s\t\t\t}\n%s\t\t}()\n", ind, ind, ind)
		sb.WriteString(g.genStmts(x.Catch.Stmts, sc, ind+"\t\t"))
		fmt.Fprintf(&sb, "%s\t}()\n%s\t%s = false\n%s\t%s = nil\n%s}\n", ind, ind, hasName, ind, eName, ind)
	}
	if x.Finally != nil {
		sb.WriteString(g.genStmts(x.Finally.Stmts, sc, ind))
	}
	fmt.Fprintf(&sb, "%sif %s {\n%s\tpanic(%s)\n%s}\n", ind, hasName, ind, eName, ind)
	return sb.String()
}

func nTypeParamsLiteral(params []string) string {
	if len(params) == 0 {
		return "nil"
	}
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = fmt.Sprintf("%q", p)
	}
	return "[]string{" + strings.Join(parts, ", ") + "}"
}

func nParamsLiteral(params []Param) string {
	var ps []string
	for _, p := range params {
		def := ""
		if p.Default != nil {
			def = ", Default: &Literal{Val: nil}"
		}
		ps = append(ps, fmt.Sprintf("{Name: %q, Type: %q%s}", p.Name, p.Type, def))
	}
	return "[]Param{" + strings.Join(ps, ", ") + "}"
}

func (g *nativeGen) genClassDef(x *ClassDefStmt, sc *nScope, ind string) string {
	var fields strings.Builder
	for _, f := range x.Fields {
		defScope := &nScope{pure: map[string]string{}, envVar: "defEnv", localNames: map[string]bool{}, outer: sc.outer}
		defExpr := "nil"
		if f.Default != nil {
			defExpr = g.expr(f.Default, defScope)
		}
		fmt.Fprintf(&fields, "%s\t{Name: %q, Line: %d, Fn: func(defEnv *Env) Value { return %s }},\n", ind, f.Name, f.Line, defExpr)
	}
	var methods strings.Builder
	for _, m := range x.Methods {
		full := x.Name + "." + m.Name
		fn := g.funcLiteral(full, m.Params, m.ReturnType, m.Body, nil, "env", true, x.Parent != "", "owner", sc.outer, append(append([]string{}, x.TypeParams...), m.TypeParams...))
		paramsLit := nParamsLiteral(m.Params)
		fmt.Fprintf(&methods, "%s\t{Name: %q, Line: %d, Build: func(owner *Class) *UserFunc {\n%s\t\tfn := &UserFunc{Name: %q, TypeParams: %s, Params: %s, ReturnType: %q, Native: %s}\n%s\t\tfn.Owner = owner\n%s\t\treturn fn\n%s\t}},\n", ind, m.Name, m.Line, ind, full, nTypeParamsLiteral(append(append([]string{}, x.TypeParams...), m.TypeParams...)), paramsLit, m.ReturnType, fn, ind, ind, ind)
	}
	var impls []string
	for _, in := range x.Implements {
		impls = append(impls, strconv.Quote(in))
	}
	call := fmt.Sprintf("nDefineClass(env, %q, %q, []string{%s}, []nFieldDef{\n%s%s}, []nMethodDef{\n%s%s}, %d)",
		x.Name, x.Parent, strings.Join(impls, ", "), fields.String(), ind, methods.String(), ind, x.Line)
	if g.fastClassByStmt != nil {
		if fc := g.fastClassByStmt[x]; fc != nil {
			return fmt.Sprintf("%s%s = %s\n", ind, fc.GlobalVar, call)
		}
	}
	return ind + call + "\n"
}

// funcLiteral 生成一个 &UserFunc{Native: ...} 的 Go 表达式（不含外层 &UserFunc{Name...}）。
