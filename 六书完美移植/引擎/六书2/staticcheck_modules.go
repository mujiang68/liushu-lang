package main

// ============================================================
// 六书 2.16：跨模块静态检查与模块符号表
//
// 支持三种模块引入方式：
//   引入 "路径.ls" 为 别名     → 别名.成员 走模块导出符号检查
//   自 "路径.ls" 引入 甲, 乙    → 选择性导入公开名字（函数/类/接口/枚举/变量）
//   引入 "路径.ls"             → 旧式文本包含，合并模块顶层全部名字
// 被引入模块也会递归检查，错误按文件归属分别报告。
// ============================================================

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type staticSymbol struct {
	Kind      string // func / class / interface / enum / var
	Func      *FuncDefStmt
	Ret       string
	Class     *ClassDefStmt
	Interface *InterfaceDefStmt
	Enum      *EnumDefStmt
	Var       *staticVar
	Typ       string
}

type staticUnit struct {
	abs         string
	dir         string
	prog        *Block
	headerErr   *LSErr
	parseErr    *LSErr
	loading     bool
	checked     bool
	imports     map[string]*staticUnit
	impUnits    map[*ImportStmt]*staticUnit
	importErrs  map[*ImportStmt]string
	checker     *staticChecker
	allSymbols  map[string]staticSymbol
	exports     map[string]staticSymbol
	checkIssues []staticIssue
}

type staticProject struct {
	units     map[string]*staticUnit
	loadOrder []*staticUnit
	root      *staticUnit
}

func staticModuleDisplayName(u *staticUnit) string {
	if u == nil {
		return "?"
	}
	if u.prog != nil {
		for _, st := range u.prog.Stmts {
			if m, ok := st.(*ModuleDeclStmt); ok && m.Name != "" {
				return m.Name
			}
		}
	}
	base := filepath.Base(u.abs)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (p *staticProject) loadUnit(abs string) *staticUnit {
	if u, ok := p.units[abs]; ok {
		return u
	}
	u := &staticUnit{
		abs:        abs,
		dir:        filepath.Dir(abs),
		imports:    map[string]*staticUnit{},
		impUnits:   map[*ImportStmt]*staticUnit{},
		importErrs: map[*ImportStmt]string{},
	}
	p.units[abs] = u

	data, err := os.ReadFile(abs)
	if err != nil {
		u.parseErr = &LSErr{Msg: fmt.Sprintf("找不到文件「%s」", abs), Line: 1}
		p.loadOrder = append(p.loadOrder, u)
		return u
	}
	src := string(data)
	if e := checkHeader(parseHeader(src)); e != nil {
		if e.Line == 0 {
			e.Line = 1
		}
		u.headerErr = e
		p.loadOrder = append(p.loadOrder, u)
		return u
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(*LSErr); ok {
					u.parseErr = e
				} else {
					u.parseErr = &LSErr{Msg: fmt.Sprintf("解析内部错误：%v", r)}
				}
			}
		}()
		toks := lex(src)
		u.prog = (&Parser{toks: toks}).parseProgram()
	}()
	if u.prog == nil && u.parseErr == nil {
		u.parseErr = &LSErr{Msg: "解析失败"}
	}
	if u.parseErr != nil {
		p.loadOrder = append(p.loadOrder, u)
		return u
	}

	// 递归加载顶层引入的模块；按后序（被引入者先）加入检查顺序。
	u.loading = true
	for _, st := range u.prog.Stmts {
		imp, ok := st.(*ImportStmt)
		if !ok {
			continue
		}
		res, lerr := resolveModulePath(imp.Path, u.dir)
		if lerr != nil {
			u.importErrs[imp] = lerr.Msg
			continue
		}
		if target, exists := p.units[res.Abs]; exists && target.loading {
			u.importErrs[imp] = fmt.Sprintf("模块循环引入：%s → %s", staticModuleDisplayName(u), staticModuleDisplayName(target))
			continue
		}
		target := p.loadUnit(res.Abs)
		u.impUnits[imp] = target
		u.imports[target.abs] = target
	}
	u.loading = false
	p.loadOrder = append(p.loadOrder, u)
	return u
}

func (p *staticProject) checkAll() {
	for _, u := range p.loadOrder {
		if u.prog == nil {
			continue
		}
		c := newStaticChecker(u.prog)
		c.project = p
		c.unit = u
		c.run(u.prog)
		u.checker = c
		u.checked = true
		p.buildSymbols(u)
	}
}

func exportStmtLine(prog *Block, name string) int {
	line := 0
	for _, st := range prog.Stmts {
		ex, ok := st.(*ExportStmt)
		if !ok {
			continue
		}
		for _, n := range ex.Names {
			if n == name {
				line = ex.Line
				break
			}
		}
	}
	return line
}

func (p *staticProject) buildSymbols(u *staticUnit) {
	c := u.checker
	all := map[string]staticSymbol{}
	var topEnv map[string]*staticVar
	if len(c.envs) > 0 {
		topEnv = c.envs[0]
	}
	getVar := func(name string) *staticVar {
		if topEnv != nil {
			if v := topEnv[name]; v != nil {
				return v
			}
		}
		if v := c.globalDecls[name]; v != nil {
			return v
		}
		return nil
	}
	for _, st := range u.prog.Stmts {
		switch x := st.(type) {
		case *FuncDefStmt:
			all[x.Name] = staticSymbol{Kind: "func", Func: x, Ret: c.funcReturnType(x), Typ: "法"}
		case *ClassDefStmt:
			all[x.Name] = staticSymbol{Kind: "class", Class: x, Typ: "类"}
		case *InterfaceDefStmt:
			all[x.Name] = staticSymbol{Kind: "interface", Interface: x, Typ: "接口类型"}
		case *EnumDefStmt:
			all[x.Name] = staticSymbol{Kind: "enum", Enum: x, Typ: "枚举类型"}
		case *AssignStmt:
			for _, n := range assignNames(x) {
				if v := getVar(n); v != nil {
					cp := *v
					all[n] = staticSymbol{Kind: "var", Var: &cp, Typ: cp.Typ}
				}
			}
		case *ImportStmt:
			if x.Alias != "" {
				if v := getVar(x.Alias); v != nil {
					cp := *v
					all[x.Alias] = staticSymbol{Kind: "var", Var: &cp, Typ: cp.Typ}
				}
			}
			for _, n := range x.Names {
				if fn := c.funcs[n]; fn != nil {
					all[n] = staticSymbol{Kind: "func", Func: fn, Ret: c.funcReturnType(fn), Typ: "法"}
				} else if v := getVar(n); v != nil {
					cp := *v
					all[n] = staticSymbol{Kind: "var", Var: &cp, Typ: cp.Typ}
				}
			}
		}
	}
	u.allSymbols = all

	issues := append([]staticIssue{}, c.issues...)
	explicit := moduleExportList(u.prog)
	if len(explicit) > 0 {
		ex := map[string]staticSymbol{}
		for _, n := range explicit {
			if sym, ok := all[n]; ok {
				ex[n] = sym
			} else {
				line := exportStmtLine(u.prog, n)
				if line == 0 {
					line = 1
				}
				issues = append(issues, staticIssue{Line: line, Msg: fmt.Sprintf("模块「%s」导出了未定义的名字「%s」", staticModuleDisplayName(u), n)})
			}
		}
		u.exports = ex
	} else {
		ex := map[string]staticSymbol{}
		for n, sym := range all {
			if !strings.HasPrefix(n, "_") {
				ex[n] = sym
			}
		}
		u.exports = ex
	}
	sort.SliceStable(issues, func(i, j int) bool { return issues[i].Line < issues[j].Line })
	u.checkIssues = issues
}

// ---------- 在检查器里绑定模块 ----------

func (c *staticChecker) defineGlobal(name string, v *staticVar) {
	c.define(name, v)
	if c.globalDecls != nil {
		c.globalDecls[name] = v
	}
}

func (c *staticChecker) bindImports(prog *Block) {
	if c.processedImports == nil {
		c.processedImports = map[*ImportStmt]bool{}
	}
	for _, st := range prog.Stmts {
		if imp, ok := st.(*ImportStmt); ok {
			c.processImportStmt(imp)
		}
	}
}

func (c *staticChecker) bindSymbol(name string, sym staticSymbol, target *staticUnit) {
	switch sym.Kind {
	case "func":
		c.funcs[name] = sym.Func
		if sym.Ret != "" {
			c.funcReturns[sym.Func] = scNormType(sym.Ret)
		}
	case "class":
		c.classes[name] = sym.Class
		// 把模块里推断好的字段类型带过来，方便调用其方法/属性。
		if target != nil && target.checker != nil {
			for k, v := range target.checker.fieldTypes[sym.Class.Name] {
				if c.fieldTypes[sym.Class.Name] == nil {
					c.fieldTypes[sym.Class.Name] = map[string]string{}
				}
				c.fieldTypes[sym.Class.Name][k] = v
			}
		}
	case "interface":
		c.interfaces[name] = sym.Interface
	case "enum":
		c.enums[name] = sym.Enum
	case "var":
		if sym.Var != nil {
			cp := *sym.Var
			c.defineGlobal(name, &cp)
		} else {
			c.defineGlobal(name, &staticVar{Typ: sym.Typ})
		}
	}
}

func (c *staticChecker) processImportStmt(imp *ImportStmt) {
	if c.processedImports == nil {
		c.processedImports = map[*ImportStmt]bool{}
	}
	if c.processedImports[imp] {
		return
	}
	c.processedImports[imp] = true
	if c.unit == nil {
		return
	}
	if msg, bad := c.unit.importErrs[imp]; bad {
		c.issue(imp.Line, "%s", msg)
		return
	}
	target := c.unit.impUnits[imp]
	if target == nil {
		c.issue(imp.Line, "引入不了「%s」：找不到这个文件", imp.Path)
		return
	}
	if target.headerErr != nil {
		c.issue(imp.Line, "引入的模块「%s」版本不兼容：%s", filepath.Base(target.abs), target.headerErr.Msg)
		return
	}
	if target.parseErr != nil {
		c.issue(imp.Line, "引入的模块「%s」解析失败：%s", filepath.Base(target.abs), target.parseErr.Msg)
		return
	}
	if !target.checked {
		c.issue(imp.Line, "模块「%s」未能完成静态检查", staticModuleDisplayName(target))
		return
	}
	switch {
	case imp.Self:
		for _, n := range imp.Names {
			sym, ok := target.exports[n]
			if !ok {
				c.issue(imp.Line, "模块「%s」没有公开「%s」", staticModuleDisplayName(target), n)
				continue
			}
			c.bindSymbol(n, sym, target)
		}
	case imp.Alias != "":
		c.defineGlobal(imp.Alias, &staticVar{Typ: "模块", Mod: target})
	default:
		// 旧式文本引入：把模块顶层全部名字并入当前文件。
		for n, sym := range target.allSymbols {
			c.bindSymbol(n, sym, target)
		}
	}
}

func (c *staticChecker) moduleRef(m *MemberExpr) (*staticUnit, bool) {
	v, ok := m.Obj.(*Var)
	if !ok {
		return nil, false
	}
	sv := c.lookup(v.Name)
	if sv == nil || sv.Mod == nil {
		return nil, false
	}
	return sv.Mod, true
}

func (c *staticChecker) inferModuleMember(m *MemberExpr) (staticInfo, bool) {
	mod, ok := c.moduleRef(m)
	if !ok {
		return staticInfo{}, false
	}
	sym, ok := mod.exports[m.Name]
	if !ok {
		c.issue(m.Line, "模块「%s」没有公开「%s」", staticModuleDisplayName(mod), m.Name)
		return staticInfo{Typ: "任意"}, true
	}
	switch sym.Kind {
	case "func":
		return staticInfo{Typ: "法"}, true
	case "class":
		return staticInfo{Typ: "类"}, true
	case "enum":
		return staticInfo{Typ: "枚举类型"}, true
	case "var":
		if sym.Var != nil {
			return staticInfo{Typ: sym.Var.Typ, HasNum: sym.Var.HasNum && sym.Var.IsConst, Num: sym.Var.Num}, true
		}
		return staticInfo{Typ: sym.Typ}, true
	default:
		return staticInfo{Typ: "任意"}, true
	}
}

func (c *staticChecker) inferModuleCall(m *MemberExpr, args []Expr, line int) (staticInfo, bool) {
	mod, ok := c.moduleRef(m)
	if !ok {
		return staticInfo{}, false
	}
	sym, ok := mod.exports[m.Name]
	if !ok {
		c.issue(line, "模块「%s」没有公开「%s」", staticModuleDisplayName(mod), m.Name)
		for _, a := range args {
			c.infer(a)
		}
		return staticInfo{Typ: "任意"}, true
	}
	if sym.Kind == "func" && sym.Func != nil {
		display := fmt.Sprintf("调用模块「%s」的函数「%s」", staticModuleDisplayName(mod), m.Name)
		if len(sym.Func.TypeParams) > 0 {
			binds := c.inferGenericBindings(display, sym.Func.TypeParams, sym.Func.Params, args, line)
			callParams := c.substituteParams(sym.Func.Params, sym.Func.TypeParams, binds)
			c.checkCallArgs(staticModuleDisplayName(mod)+"."+m.Name, callParams, args, line, display)
			ret := scSubstType(sym.Ret, binds, sym.Func.TypeParams, true)
			if ret == "" {
				ret = "任意"
			}
			return staticInfo{Typ: ret}, true
		}
		c.checkCallArgs(staticModuleDisplayName(mod)+"."+m.Name, sym.Func.Params, args, line, display)
		ret := scNormType(sym.Ret)
		if ret == "" {
			ret = "任意"
		}
		return staticInfo{Typ: ret}, true
	}
	for _, a := range args {
		c.infer(a)
	}
	return staticInfo{Typ: "任意"}, true
}

// ---------- CLI ----------

type staticFileIssue struct {
	unit *staticUnit
	line int
	msg  string
}

func staticCheckFile(path string) int {
	abs, aerr := filepath.Abs(path)
	if aerr != nil {
		abs = path
	}
	if _, err := os.Stat(abs); err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到文件「%s」\n", path)
		return 2
	}
	p := &staticProject{units: map[string]*staticUnit{}}
	root := p.loadUnit(abs)
	p.root = root
	p.checkAll()

	var all []staticFileIssue
	addUnit := func(u *staticUnit) {
		if u.headerErr != nil {
			line := u.headerErr.Line
			if line == 0 {
				line = 1
			}
			all = append(all, staticFileIssue{unit: u, line: line, msg: u.headerErr.Msg})
			return
		}
		if u.parseErr != nil {
			line := u.parseErr.Line
			if line == 0 {
				line = 1
			}
			all = append(all, staticFileIssue{unit: u, line: line, msg: u.parseErr.Msg})
			return
		}
		for _, is := range u.checkIssues {
			all = append(all, staticFileIssue{unit: u, line: is.Line, msg: is.Msg})
		}
	}
	addUnit(root)
	for _, u := range p.loadOrder {
		if u != root {
			addUnit(u)
		}
	}
	if len(all) > 0 {
		for _, it := range all {
			if it.unit == root {
				if it.line > 0 {
					fmt.Fprintf(os.Stderr, "第 %d 行：%s\n", it.line, it.msg)
				} else {
					fmt.Fprintln(os.Stderr, it.msg)
				}
			} else {
				label := filepath.Base(it.unit.abs)
				if it.line > 0 {
					fmt.Fprintf(os.Stderr, "模块「%s」第 %d 行：%s\n", label, it.line, it.msg)
				} else {
					fmt.Fprintf(os.Stderr, "模块「%s」：%s\n", label, it.msg)
				}
			}
		}
		fmt.Fprintf(os.Stderr, "静态检查：未通过（%d 个错误）。\n", len(all))
		return 1
	}

	rc := root.checker
	if rc == nil {
		fmt.Fprintf(os.Stderr, "静态检查：未通过（内部错误：根文件没有完成检查）。\n")
		return 1
	}
	fmt.Printf("静态检查：通过（函数 %d 个，类型标注 %d 处）。\n", rc.checked, rc.annotations)
	totalInferred := 0
	for _, u := range p.loadOrder {
		if u.checker != nil {
			totalInferred += u.checker.inferredCount
		}
	}
	mods := len(p.units) - 1
	if totalInferred > 0 || mods > 0 {
		fmt.Printf("静态类型：推断 %d 个函数返回类型，跨模块 %d 个。\n", totalInferred, mods)
	}
	return 0
}
