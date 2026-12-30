package main

// 六书 2.8 原生编译性能优化（模块原生 AOT）：
//  - 对「只含 模块声明 / 导出声明 / 顶层纯数值函数」的静态模块，把这些函数用
//    native_opt.go 的类型化数值分析编译成原生 Go 函数（不再每次调用都进内嵌求值器）。
//  - 模块本身仍由 ev.loadModule 加载，保留原有导出校验、缓存、循环检测、动态/条件引入语义；
//    只有顶层无条件 `引入 "..." 为 别名` 之后、实参全部能确定是数字的 `别名.函数(...)`
//    才走带非空守卫的 AOT 直调；别名未加载/被遮蔽/实参动态时回退原通用调用。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type nAotFn struct {
	Name  string
	Sig   *nTypedSig
	Arity int
}

type nAotModule struct {
	Abs       string
	Key       string
	Funcs     []*FuncDefStmt
	Exports   map[string]bool
	ExportFn  map[string]*nAotFn
	Methods   []*nAotFn
	ExportOrd []string
}

// analyzeAotModule 检查模块顶层形态；只有 模块声明/导出/函数定义 且函数可解析时返回候选。
func analyzeAotModule(prog *Block, abs string, exports map[string]bool) *nAotModule {
	if prog == nil {
		return nil
	}
	mod := &nAotModule{Abs: abs, Key: hexID(abs), Exports: map[string]bool{}, ExportFn: map[string]*nAotFn{}}
	seenFn := map[string]bool{}
	for _, st := range prog.Stmts {
		switch x := st.(type) {
		case *ModuleDeclStmt, *ExportStmt:
			continue
		case *FuncDefStmt:
			if seenFn[x.Name] {
				return nil
			}
			seenFn[x.Name] = true
			mod.Funcs = append(mod.Funcs, x)
		default:
			return nil
		}
	}
	if len(mod.Funcs) == 0 {
		return nil
	}
	for n := range exports {
		mod.Exports[n] = true
	}
	// 显式导出里如果有不是本模块函数的公开名字，不启用 AOT（避免掩盖运行期导出错误）
	for n := range exports {
		if !seenFn[n] {
			return nil
		}
	}
	return mod
}

func countTopBindNames(b *Block) map[string]int {
	out := map[string]int{}
	add := func(n string) {
		if n != "" {
			out[n]++
		}
	}
	assigned := map[string]bool{}
	collectAssignedBlock(b, assigned)
	for n := range assigned {
		add(n)
	}
	for _, st := range b.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			add(x.Name)
		case *ClassDefStmt:
			add(x.Name)
		case *EnumDefStmt:
			add(x.Name)
		case *InterfaceDefStmt:
			add(x.Name)
		case *ImportStmt:
			if x.Alias != "" {
				add(x.Alias)
			}
			for _, n := range x.Names {
				add(n)
			}
		}
	}
	return out
}

// prepareAotModules：校验静态模块的纯数值函数，生成原生 Go 函数与别名全局变量。
func (g *nativeGen) prepareAotModules(b *Block) {
	g.aotModules = map[string]*nAotModule{}
	g.aotAlias = map[string]*nAotModule{}
	g.aotAliasGlobal = map[string]string{}
	if len(g.aotPending) == 0 || b == nil {
		return
	}
	topCount := countTopBindNames(b)
	usedMod := map[string]*nAotModule{}
	// 只登记顶层直接出现、别名唯一的引入语句
	for _, st := range b.Stmts {
		imp, ok := st.(*ImportStmt)
		if !ok || imp.Alias == "" || imp.Resolved == "" {
			continue
		}
		cand := g.aotPending[imp.Resolved]
		if cand == nil {
			continue
		}
		if topCount[imp.Alias] != 1 {
			continue
		}
		if _, dup := g.aotAlias[imp.Alias]; dup {
			continue
		}
		g.aotAlias[imp.Alias] = cand
		g.aotAliasGlobal[imp.Alias] = "nModA_" + hexID(imp.Alias)
		usedMod[cand.Abs] = cand
	}
	if len(g.aotAlias) == 0 {
		g.aotAlias = map[string]*nAotModule{}
		g.aotAliasGlobal = map[string]string{}
		return
	}
	// 排序保证输出确定
	var keys []string
	for k := range usedMod {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var defs strings.Builder
	// 别名全局变量
	var aliases []string
	for a := range g.aotAliasGlobal {
		aliases = append(aliases, a)
	}
	sort.Strings(aliases)
	for _, a := range aliases {
		fmt.Fprintf(&defs, "var %s *Module\n", g.aotAliasGlobal[a])
	}

	for _, abs := range keys {
		mod := usedMod[abs]
		// 候选函数签名
		cand := map[string]*nTypedSig{}
		byName := map[string]*FuncDefStmt{}
		for _, fd := range mod.Funcs {
			ok := fd.ReturnType == "" || fd.ReturnType == "数" || fd.ReturnType == "数字"
			if !ok || fd.Body == nil || len(fd.Body.Stmts) == 0 {
				continue
			}
			sig := &nTypedSig{name: fd.Name, fnGo: "nma_" + mod.Key + "_" + hexID(fd.Name)}
			okp := true
			for _, p := range fd.Params {
				if p.Default != nil || !(p.Type == "" || p.Type == "数" || p.Type == "数字") {
					okp = false
					break
				}
				sig.params = append(sig.params, p.Name)
			}
			if !okp {
				continue
			}
			cand[fd.Name] = sig
			byName[fd.Name] = fd
		}
		// 固定点过滤：调用了不在候选里/校验失败的一律去掉
		changed := true
		for changed {
			changed = false
			for name, sig := range cand {
				fd := byName[name]
				if !validateTypedFn(fd, sig, cand) {
					delete(cand, name)
					changed = true
				}
			}
		}
		if len(cand) == 0 {
			g.aotModules[abs] = mod
			mod.ExportFn = map[string]*nAotFn{}
			continue
		}
		// 生成函数代码（名字排序确定）
		var fnames []string
		for n := range cand {
			fnames = append(fnames, n)
		}
		sort.Strings(fnames)
		for _, n := range fnames {
			fd := byName[n]
			sig := cand[n]
			defs.WriteString(g.emitTypedFn(fd, sig, cand))
			defs.WriteString("\n")
			if mod.Exports[n] {
				mod.ExportFn[n] = &nAotFn{Name: n, Sig: sig, Arity: len(sig.params)}
			}
		}
		if mod.ExportFn == nil {
			mod.ExportFn = map[string]*nAotFn{}
		}
		g.aotModules[abs] = mod
	}
	g.typedDefs += defs.String()
}

// tryFastModuleCall：顶层 `别名.导出函数(数值实参...)` 走 AOT 直调（运行时守卫别名模块非空）。
func (g *nativeGen) tryFastModuleCall(x *CallExpr, sc *nScope) (string, bool) {
	if len(g.aotAlias) == 0 || !sc.isTop {
		return "", false
	}
	me, ok := x.Fn.(*MemberExpr)
	if !ok {
		return "", false
	}
	av, ok := me.Obj.(*Var)
	if !ok {
		return "", false
	}
	mod := g.aotAlias[av.Name]
	if mod == nil {
		return "", false
	}
	if _, shadow := sc.pure[av.Name]; shadow {
		return "", false
	}
	fn := mod.ExportFn[me.Name]
	if fn == nil || fn.Arity != len(x.Args) {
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
	gv := g.aotAliasGlobal[av.Name]
	joinArgs := strings.Join(args, ", ")
	var sb strings.Builder
	sb.WriteString("(func() float64 {\n")
	fmt.Fprintf(&sb, "\tif %s != nil { return %s(%s) }\n", gv, fn.Sig.fnGo, joinArgs)
	vals := ""
	if len(args) > 0 {
		vals = joinArgs
	}
	fmt.Fprintf(&sb, "\treturn nMustNum(ev.callValue(ev.getMember(env.get(%s, %d), %s, %d), []Value{%s}, %d), %d)\n", strconv.Quote(av.Name), x.Line, strconv.Quote(me.Name), x.Line, vals, x.Line, x.Line)
	sb.WriteString("})()")
	return sb.String(), true
}
