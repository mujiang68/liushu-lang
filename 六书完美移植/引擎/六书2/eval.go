package main

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Value 是六书里所有运行时值的总称：
// nil（空）、bool（真/假）、float64（数）、string（文）、
// *List（列）、*Dict（典）、*UserFunc / *Builtin（法）。
type Value = any

// BoundMethod 是绑定到某个对象的成员函数（调用时自动带上「自我」）。
type BoundMethod struct {
	Obj *Object
	Fn  *UserFunc
}

// EnumDef 是一种枚举类型；EnumVal 是其中一个成员。
type EnumDef struct {
	Name    string
	Order   []string
	Members map[string]bool
	Vals    map[string]*EnumVal
}

type EnumVal struct {
	Def  *EnumDef
	Name string
}

// Thrown 是「抛出」带出来的值，可被「尝试 / 捕获」接住。
type Thrown struct {
	Val  Value
	Line int
}

type Builtin struct {
	Name string
	Fn   func(ev *Evaluator, args []Value) Value
}

// ---------- 环境（作用域） ----------

type Env struct {
	vars     map[string]Value
	consts   map[string]bool // 2.3：常量绑定，不允许被重新赋值
	parent   *Env
	readonly bool         // 内置函数所在的根环境，不允许被赋值覆盖
	mu       sync.RWMutex // 2.9：每个作用域独立加锁；局部环境归单线程所有，全局环境由多线程共享
}

func NewEnv(parent *Env) *Env {
	return &Env{vars: map[string]Value{}, parent: parent}
}

// has 判断名字在当前环境链里是否已定义（不抛错）。
func (e *Env) has(name string) bool {
	for x := e; x != nil; x = x.parent {
		x.mu.RLock()
		_, ok := x.vars[name]
		x.mu.RUnlock()
		if ok {
			return true
		}
	}
	return false
}

func (e *Env) get(name string, line int) Value {
	return e.getCall(name, line, false)
}

// getCall：callCtx=true 表示这个未定义名字紧接着被括号调用（函数调用上下文），
// 错误信息里额外提示「先定义法」。
func (e *Env) getCall(name string, line int, callCtx bool) Value {
	for x := e; x != nil; x = x.parent {
		x.mu.RLock()
		v, ok := x.vars[name]
		x.mu.RUnlock()
		if ok {
			return v
		}
	}
	errf(line, "%s", e.undefinedMsg(name, callCtx))
	return nil
}

// snapshotVars 复制当前环境的变量表（模块导出等需要遍历时使用，避免无锁直接读 map）。
func (e *Env) snapshotVars() map[string]Value {
	e.mu.RLock()
	out := make(map[string]Value, len(e.vars))
	for k, v := range e.vars {
		out[k] = v
	}
	e.mu.RUnlock()
	return out
}

// undefinedMsg 拼出未定义名字的中文报错，附 Levenshtein 就近建议（最多 3 个）。
func (e *Env) undefinedMsg(name string, callCtx bool) string {
	base := "没有定义过「" + name + "」这个变量"
	for _, w := range []string{"大于", "小于", "等于", "且", "或", "与", "非"} {
		if strings.Contains(name, w) {
			base += "（名字里出现了运算符的字，是不是忘了在运算符两边加空格？）"
			break
		}
	}
	if cand := e.suggestNames(name); len(cand) > 0 {
		base += "。你是不是想写「" + strings.Join(cand, "」「") + "」？"
	} else {
		base += "。第一次使用前要先写「设 名字 为 值」（或「令 名字 为 值」）；派生自内置函数时检查名字是否拼对（可看《内置函数速查》）"
	}
	if callCtx {
		base += "这看起来是一次函数调用：检查内置函数表，或先定义「法 " + name + "(…)」。"
	}
	return base
}

// suggestNames 在环境链名字 + 全部内置 + 关键字/同义词/英文别名里找编辑距离 ≤2 的候选。
func (e *Env) suggestNames(name string) []string {
	pool := map[string]bool{}
	for x := e; x != nil; x = x.parent {
		x.mu.RLock()
		for n := range x.vars {
			pool[n] = true
		}
		x.mu.RUnlock()
	}
	for n := range builtins {
		pool[n] = true
	}
	for n := range keywords {
		pool[n] = true
	}
	for _, c := range kwAlias {
		pool[c] = true
	}
	for c := range kwAlias {
		pool[c] = true
	}
	for en, c := range enAlias {
		pool[en] = true
		pool[c] = true
	}
	type cand struct {
		n string
		d int
	}
	var cs []cand
	target := []rune(name)
	for n := range pool {
		if n == "" || n == name {
			continue
		}
		d := levenshtein(target, []rune(n))
		if d <= 2 {
			cs = append(cs, cand{n, d})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].d != cs[j].d {
			return cs[i].d < cs[j].d
		}
		if len([]rune(cs[i].n)) != len([]rune(cs[j].n)) {
			return len([]rune(cs[i].n)) < len([]rune(cs[j].n))
		}
		return cs[i].n < cs[j].n
	})
	out := []string{}
	for i, c := range cs {
		if i >= 3 {
			break
		}
		out = append(out, c.n)
	}
	return out
}

// levenshtein 按字符（rune）计算编辑距离。
func levenshtein(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		copy(prev, cur)
	}
	return prev[lb]
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

// assign：最近的一层里已经有这个名字就改它，没有就在当前层新建。
// 内置函数根环境是只读的：给内置函数同名变量赋值时，会在当前作用域新建一个变量遮住它。
func (e *Env) assign(name string, v Value) {
	e.assignLine(name, v, 0)
}

// assignLine：与 assign 相同，但发现同名常量时报错（带行号）。
func (e *Env) assignLine(name string, v Value, line int) {
	for x := e; x != nil; x = x.parent {
		x.mu.RLock()
		_, exists := x.vars[name]
		x.mu.RUnlock()
		if exists {
			if x.readonly {
				break
			}
			x.mu.Lock()
			if x.consts[name] {
				x.mu.Unlock()
				errf(line, "常量「%s」不能重新赋值", name)
			}
			x.vars[name] = v
			x.mu.Unlock()
			return
		}
	}
	e.mu.Lock()
	e.vars[name] = v
	e.mu.Unlock()
}

func (e *Env) define(name string, v Value) {
	e.mu.Lock()
	e.vars[name] = v
	if e.consts != nil {
		delete(e.consts, name)
	}
	e.mu.Unlock()
}

// defineConst：在当前作用域绑定一个常量（2.3）。
func (e *Env) defineConst(name string, v Value) {
	e.mu.Lock()
	if e.consts == nil {
		e.consts = map[string]bool{}
	}
	e.vars[name] = v
	e.consts[name] = true
	e.mu.Unlock()
}

// destructure：把列表按顺序拆给多个变量（2.3 解构声明）。
func destructure(v Value, n int, line int) []Value {
	lst, ok := v.(*List)
	if !ok {
		errf(line, "解构声明右边需要列表，得到的是 %s", valueTypeName(v))
	}
	vals := lst.Values()
	if len(vals) != n {
		errf(line, "解构声明左边有 %d 个变量，但右边列表有 %d 项", n, len(vals))
	}
	return vals
}

// ---------- 控制流信号 ----------

const (
	sigReturn   = 1
	sigBreak    = 2
	sigContinue = 3
)

type signal struct {
	kind int
	val  Value
}

// ---------- 求值器 ----------

// moduleStore 是同一求值器（含模块子求值器）共享的模块加载缓存与并发协调状态。
type moduleStore struct {
	mu       sync.Mutex
	modules  map[string]*Module
	loaded   map[string]bool
	inflight map[string]*moduleFlight
}

type moduleFlight struct {
	done chan struct{}
	mod  *Module
	err  any
}

type Evaluator struct {
	globals    *Env
	builtinEnv *Env
	callDepth  atomic.Int64
	baseDir    string
	store      *moduleStore
	// 2.5 模块系统（加载链是每个求值器自己的一条，支持多线程同时加载）
	loadingStack  []string
	curExports    []string // 当前正在执行的模块收集到的显式导出名
	curModuleName string   // 当前正在执行的模块声明名
	// 2.9 多线程：所有线程注册到同一个共享表，便于顶层自动等待
	threadReg *threadRegistry
}

func NewEvaluator(baseDir string) *Evaluator {
	builtinEnv := NewEnv(nil)
	builtinEnv.readonly = true
	for name, fn := range builtins {
		builtinEnv.define(name, &Builtin{Name: name, Fn: fn})
	}
	return &Evaluator{
		globals:    NewEnv(builtinEnv),
		builtinEnv: builtinEnv,
		baseDir:    baseDir,
		store: &moduleStore{
			modules:  map[string]*Module{},
			loaded:   map[string]bool{},
			inflight: map[string]*moduleFlight{},
		},
		threadReg: newThreadRegistry(),
	}
}

// childForDir 生成一个共享模块缓存/线程表的子求值器，用于并发安全地加载模块。
func (ev *Evaluator) childForDir(dir string, globals *Env, stack []string) *Evaluator {
	return &Evaluator{
		globals:      globals,
		builtinEnv:   ev.builtinEnv,
		baseDir:      dir,
		store:        ev.store,
		loadingStack: stack,
		threadReg:    ev.threadReg,
	}
}

// ---------- 执行语句 ----------

func (ev *Evaluator) execBlock(b *Block, env *Env) *signal {
	for _, s := range b.Stmts {
		if sig := ev.execStmt(s, env); sig != nil {
			return sig
		}
	}
	return nil
}

func (ev *Evaluator) execStmt(s Stmt, env *Env) *signal {
	switch st := s.(type) {
	case *AssignStmt:
		val := ev.eval(st.Val, env)
		names := assignNames(st)
		if len(names) == 1 && !st.Destructure {
			if st.Const {
				env.defineConst(names[0], val)
			} else {
				env.assignLine(names[0], val, st.Line)
			}
			return nil
		}
		vals := destructure(val, len(names), st.Line)
		for i, n := range names {
			if st.Const {
				env.defineConst(n, vals[i])
			} else {
				env.assignLine(n, vals[i], st.Line)
			}
		}
		return nil

	case *IndexAssignStmt:
		obj := ev.eval(st.Obj, env)
		idx := ev.eval(st.Idx, env)
		val := ev.eval(st.Val, env)
		switch o := obj.(type) {
		case *List:
			i := checkIndex(idx, o.Len(), st.Line)
			o.SetAt(i, val)
		case *Dict:
			if !isHashable(idx) {
				errf(st.Line, "列表和字典不能当字典的键")
			}
			o.set(idx, val)
		default:
			errf(st.Line, "只有列表和字典能用下标赋值")
		}
		return nil

	case *SetFieldStmt:
		obj := ev.eval(st.Obj, env)
		val := ev.eval(st.Val, env)
		if mod, ok := obj.(*Module); ok {
			errf(st.Line, "不能给模块「%s」的成员赋值", mod.Name)
		}
		o, ok := obj.(*Object)
		if !ok {
			errf(st.Line, "只有对象才能给属性「%s」赋值，得到的是 %s", st.Field, toText(obj, true))
		}
		if !o.hasDeclaredField(st.Field) {
			errf(st.Line, "类「%s」没有声明过属性「%s」", o.Class.Name, st.Field)
		}
		o.setFieldValue(st.Field, val)
		return nil

	case *SayStmt:
		parts := make([]string, len(st.Items))
		for i, it := range st.Items {
			parts[i] = toText(ev.eval(it, env), false)
		}
		lsPrintln(strings.Join(parts, " "))
		return nil

	case *ExprStmt:
		ev.eval(st.X, env)
		return nil

	case *IfStmt:
		for _, arm := range st.Arms {
			if truthy(ev.eval(arm.Cond, env)) {
				return ev.execBlock(arm.Body, env)
			}
		}
		if st.Else != nil {
			return ev.execBlock(st.Else, env)
		}
		return nil

	case *WhileStmt:
		for truthy(ev.eval(st.Cond, env)) {
			sig := ev.execBlock(st.Body, env)
			if sig != nil {
				if sig.kind == sigBreak {
					break
				}
				if sig.kind == sigContinue {
					continue
				}
				return sig
			}
		}
		return nil

	case *ForInStmt:
		seq := ev.eval(st.Iter, env)
		var items []Value
		switch x := seq.(type) {
		case *List:
			items = x.Values()
		case string:
			for _, r := range x {
				items = append(items, string(r))
			}
		case *Dict:
			items, _ = x.pairs()
		default:
			errf(st.Line, "「遍历 ... 在 ...」后面要跟列表、文字或字典，得到的是 %s", toText(seq, true))
		}
		for _, it := range items {
			env.assign(st.Name, it)
			sig := ev.execBlock(st.Body, env)
			if sig != nil {
				if sig.kind == sigBreak {
					break
				}
				if sig.kind == sigContinue {
					continue
				}
				return sig
			}
		}
		return nil

	case *ForRangeStmt:
		start := asInt(ev.eval(st.Start, env), st.Line, "「从」后面的数")
		stop := asInt(ev.eval(st.Stop, env), st.Line, "「到」后面的数")
		step := 1
		if st.Step != nil {
			step = asInt(ev.eval(st.Step, env), st.Line, "「步」后面的数")
		}
		if step == 0 {
			errf(st.Line, "「步」不能是 0")
		}
		for i := start; (step > 0 && i <= stop) || (step < 0 && i >= stop); i += step {
			env.assign(st.Name, float64(i))
			sig := ev.execBlock(st.Body, env)
			if sig != nil {
				if sig.kind == sigBreak {
					break
				}
				if sig.kind == sigContinue {
					continue
				}
				return sig
			}
		}
		return nil

	case *FuncDefStmt:
		env.define(st.Name, &UserFunc{Name: st.Name, TypeParams: append([]string{}, st.TypeParams...), Params: st.Params, ReturnType: st.ReturnType, Body: st.Body, Closure: env})
		return nil

	case *ClassDefStmt:
		var parent *Class
		if st.Parent != "" {
			pv := env.get(st.Parent, st.Line)
			pc, ok := pv.(*Class)
			if !ok {
				errf(st.Line, "「继承」后面必须是已经定义的类名，「%s」不是类", st.Parent)
			}
			// 防止继承环：沿着父类链走一圈
			for c := pc; c != nil; c = c.Parent {
				if c.Name == st.Name {
					errf(st.Line, "类「%s」继承「%s」形成了循环继承", st.Name, st.Parent)
				}
			}
			parent = pc
		}
		cls := &Class{Name: st.Name, Parent: parent, Defaults: map[string]Expr{}, Methods: map[string]*UserFunc{}, Closure: env}
		// 先继承父类的属性顺序与默认值（子类可以覆盖同名属性的默认值）
		ownFields := map[string]bool{}
		if parent != nil {
			for _, fn := range parent.FieldOrder {
				cls.FieldOrder = append(cls.FieldOrder, fn)
				cls.Defaults[fn] = parent.Defaults[fn]
			}
			for _, fn := range parent.FieldOrder {
				if _, isMethod := parent.Methods[fn]; isMethod {
					// 父类自己不会出现同名，这里防御性检查
					errf(st.Line, "父类「%s」里属性「%s」与方法重名", parent.Name, fn)
				}
			}
		}
		for _, f := range st.Fields {
			if ownFields[f.Name] {
				errf(f.Line, "类「%s」里重复声明了属性「%s」", st.Name, f.Name)
			}
			if parent != nil {
				if _, isMethod := parent.Methods[f.Name]; isMethod {
					errf(f.Line, "类「%s」的属性「%s」与父类「%s」的方法重名了", st.Name, f.Name, parent.Name)
				}
			}
			if _, exists := cls.Defaults[f.Name]; !exists {
				cls.FieldOrder = append(cls.FieldOrder, f.Name)
			}
			ownFields[f.Name] = true
			cls.Defaults[f.Name] = f.Default
		}
		// 再继承父类方法，然后放入本类方法（同名即重写）
		if parent != nil {
			for mn, mf := range parent.Methods {
				if _, isField := cls.Defaults[mn]; isField {
					errf(st.Line, "父类「%s」的方法「%s」与子类属性重名了", parent.Name, mn)
				}
				cls.Methods[mn] = mf
			}
		}
		ownMethods := map[string]bool{}
		for _, m := range st.Methods {
			if ownMethods[m.Name] {
				errf(m.Line, "类「%s」里重复定义了方法「%s」", st.Name, m.Name)
			}
			if _, isField := cls.Defaults[m.Name]; isField {
				errf(m.Line, "类「%s」里的属性和方法重名了：「%s」", st.Name, m.Name)
			}
			ownMethods[m.Name] = true
			cls.Methods[m.Name] = &UserFunc{Name: st.Name + "." + m.Name, TypeParams: append(append([]string{}, st.TypeParams...), m.TypeParams...), Params: m.Params, ReturnType: m.ReturnType, Body: m.Body, Closure: env, Owner: cls}
		}
		// 解析「实现 接口1, 接口2」，并做方法签名检查
		if len(st.Implements) > 0 || (parent != nil && len(parent.Interfaces) > 0) {
			eff := []*Interface{}
			if parent != nil {
				eff = append(eff, parent.Interfaces...)
			}
			for _, iname := range st.Implements {
				iv := env.get(iname, st.Line)
				iface, ok := iv.(*Interface)
				if !ok {
					errf(st.Line, "「实现」后面必须是已经定义的接口名，「%s」不是接口", iname)
				}
				dup := false
				for _, old := range eff {
					if old == iface {
						dup = true
						break
					}
				}
				if !dup {
					eff = append(eff, iface)
				}
			}
			for _, iface := range eff {
				for _, sig := range iface.Methods {
					m, has := cls.Methods[sig.Name]
					if !has {
						errf(st.Line, "类「%s」声明实现接口「%s」，但缺少方法「%s」", st.Name, iface.Name, sig.Name)
					}
					req, total := 0, len(m.Params)
					for _, mp := range m.Params {
						if mp.Default == nil {
							req++
						}
					}
					want := len(sig.Params)
					if want < req || want > total {
						errf(st.Line, "类「%s」的方法「%s」与接口「%s」的参数个数不符：接口要求 %d 个参数，方法接受 %d 到 %d 个", st.Name, sig.Name, iface.Name, want, req, total)
					}
					for i := 0; i < want; i++ {
						stType, mtType := sig.Params[i].Type, m.Params[i].Type
						if stType != "" && mtType != "" && stType != mtType {
							errf(st.Line, "类「%s」的方法「%s」第 %d 个参数类型「%s」与接口「%s」要求的「%s」不一致", st.Name, sig.Name, i+1, mtType, iface.Name, stType)
						}
					}
					if sig.ReturnType != "" && m.ReturnType != "" && sig.ReturnType != m.ReturnType {
						errf(st.Line, "类「%s」的方法「%s」返回类型「%s」与接口「%s」要求的「%s」不一致", st.Name, sig.Name, m.ReturnType, iface.Name, sig.ReturnType)
					}
				}
			}
			cls.Interfaces = eff
		}
		cls.FieldIdx = make(map[string]int, len(cls.FieldOrder))
		for i, fn := range cls.FieldOrder {
			cls.FieldIdx[fn] = i
		}
		env.define(st.Name, cls)
		return nil

	case *InterfaceDefStmt:
		iface := &Interface{Name: st.Name, Methods: st.Methods}
		env.define(st.Name, iface)
		return nil

	case *EnumDefStmt:
		def := &EnumDef{Name: st.Name, Members: map[string]bool{}, Vals: map[string]*EnumVal{}}
		for _, m := range st.Members {
			if def.Members[m] {
				errf(st.Line, "枚举「%s」里重复写了成员「%s」", st.Name, m)
			}
			def.Members[m] = true
			def.Order = append(def.Order, m)
		}
		env.define(st.Name, def)
		return nil

	case *TryStmt:
		return ev.execTry(st, env)

	case *ThrowStmt:
		v := ev.eval(st.Val, env)
		panic(&Thrown{Val: v, Line: st.Line})

	case *MatchStmt:
		subj := ev.eval(st.Subject, env)
		for _, mc := range st.Cases {
			for _, pat := range mc.Patterns {
				if equal(subj, ev.eval(pat, env)) {
					return ev.execBlock(mc.Body, env)
				}
			}
		}
		if st.Default != nil {
			return ev.execBlock(st.Default, env)
		}
		return nil

	case *ReturnStmt:
		var v Value
		if st.Val != nil {
			v = ev.eval(st.Val, env)
		}
		return &signal{kind: sigReturn, val: v}

	case *BreakStmt:
		return &signal{kind: sigBreak}

	case *ContinueStmt:
		return &signal{kind: sigContinue}

	case *ImportStmt:
		switch {
		case st.Self:
			mod := ev.loadModule(st.Path, st.Line)
			for _, n := range st.Names {
				v, ok := mod.Exports[n]
				if !ok {
					errf(st.Line, "模块「%s」没有公开「%s」", mod.Name, n)
				}
				env.define(n, v)
			}
		case st.Alias != "":
			mod := ev.loadModule(st.Path, st.Line)
			env.define(st.Alias, mod)
		default:
			ev.doImportLegacy(st.Path, st.Line)
		}
		return nil

	case *ExportStmt:
		ev.curExports = append(ev.curExports, st.Names...)
		return nil

	case *ModuleDeclStmt:
		ev.curModuleName = st.Name
		return nil

	case *Block:
		return ev.execBlock(st, env)
	}
	errf(0, "内部错误：不认识的语句 %T", s)
	return nil
}

// ---------- 异常处理 ----------

func (ev *Evaluator) execTry(st *TryStmt, env *Env) (result *signal) {
	var caught any
	hasCaught := false

	func() {
		defer func() {
			if r := recover(); r != nil {
				switch r.(type) {
				case *LSErr, *Thrown:
					caught = r
					hasCaught = true
				default:
					panic(r)
				}
			}
		}()
		result = ev.execBlock(st.Try, env)
	}()

	if hasCaught && st.Catch != nil {
		var val Value
		switch e := caught.(type) {
		case *LSErr:
			val = e.Msg
		case *Thrown:
			val = e.Val
		}
		env.assign(st.CatchName, val)
		func() {
			defer func() {
				if r := recover(); r != nil {
					if st.Finally != nil {
						ev.execBlock(st.Finally, env)
					}
					panic(r)
				}
			}()
			result = ev.execBlock(st.Catch, env)
		}()
		hasCaught = false
		caught = nil
	}

	if st.Finally != nil {
		fsig := ev.execBlock(st.Finally, env)
		if fsig != nil {
			result = fsig
		}
	}
	if hasCaught {
		panic(caught)
	}
	return result
}

// ---------- 求值表达式 ----------

func (ev *Evaluator) eval(e Expr, env *Env) Value {
	switch x := e.(type) {
	case *Literal:
		return x.Val
	case *Var:
		return env.get(x.Name, x.Line)
	case *InterpStr:
		var b strings.Builder
		for _, part := range x.Parts {
			if part.E == nil {
				b.WriteString(part.Lit)
			} else {
				b.WriteString(toText(ev.eval(part.E, env), false))
			}
		}
		return b.String()
	case *UnaryOp:
		v := ev.eval(x.X, env)
		switch x.Op {
		case "-":
			if f, ok := asNum(v); ok {
				return -f
			}
			errf(x.Line, "「-」只能用在数字前面")
		case "+":
			if f, ok := asNum(v); ok {
				return f
			}
			errf(x.Line, "「+」只能用在数字前面")
		case "!":
			return !truthy(v)
		case "~":
			iv := toInt64(v, x.Line, "「位非」后面的数")
			return float64(^iv)
		}
	case *BinOp:
		return ev.binop(x, env)
	case *ListLit:
		items := make([]Value, len(x.Items))
		for i, it := range x.Items {
			items[i] = ev.eval(it, env)
		}
		return &List{Items: items}
	case *DictLit:
		d := NewDict()
		for i := range x.Keys {
			k := ev.eval(x.Keys[i], env)
			if !isHashable(k) {
				errf(x.Line, "列表和字典不能当字典的键")
			}
			d.set(k, ev.eval(x.Vals[i], env))
		}
		return d
	case *ListComp:
		return ev.evalListComp(x, env)
	case *DictComp:
		return ev.evalDictComp(x, env)
	case *IndexExpr:
		return ev.indexValue(ev.eval(x.Obj, env), ev.eval(x.Idx, env), x.Line)
	case *SliceExpr:
		return ev.sliceValue(x, env)
	case *CallExpr:
		return ev.callExpr(x, env)
	case *MemberExpr:
		return ev.getMember(ev.eval(x.Obj, env), x.Name, x.Line)
	case *NewExpr:
		return ev.newObject(x, env)
	case *LambdaExpr:
		body := &Block{Stmts: []Stmt{&ReturnStmt{Val: x.Body, Line: x.Line}}, Line: x.Line}
		return &UserFunc{Name: "匿名函数", Params: x.Params, ReturnType: x.ReturnType, Body: body, Closure: env}
	}
	errf(0, "内部错误：不认识的表达式 %T", e)
	return nil
}

// compItems 把推导式的遍历对象拆成逐项序列（与「遍历 ... 在 ...」同一套规则）。
func (ev *Evaluator) compItems(seq Value, line int) []Value {
	switch s := seq.(type) {
	case *List:
		return s.Values()
	case string:
		items := make([]Value, 0, len(s))
		for _, r := range s {
			items = append(items, string(r))
		}
		return items
	case *Dict:
		ks, _ := s.pairs()
		return ks
	default:
		errf(line, "推导式后面要跟列表、文字或字典，得到的是 %s", toText(seq, true))
		return nil
	}
}

// evalListComp 列表推导式：变量只在推导式内部生效，不泄漏到外层。
func (ev *Evaluator) evalListComp(x *ListComp, env *Env) Value {
	child := NewEnv(env)
	out := &List{}
	include := func() bool {
		return x.Cond == nil || truthy(ev.eval(x.Cond, child))
	}
	if x.Range {
		start := asInt(ev.eval(x.Start, env), x.Line, "「从」后面的数")
		stop := asInt(ev.eval(x.End, env), x.Line, "「到」后面的数")
		step := 1
		if x.Step != nil {
			step = asInt(ev.eval(x.Step, env), x.Line, "「步」后面的数")
		}
		if step == 0 {
			errf(x.Line, "「步」不能是 0")
		}
		for i := start; (step > 0 && i < stop) || (step < 0 && i > stop); i += step {
			child.assign(x.Var, float64(i))
			if include() {
				out.Items = append(out.Items, ev.eval(x.Elm, child))
			}
		}
	} else {
		for _, it := range ev.compItems(ev.eval(x.Iter, env), x.Line) {
			child.assign(x.Var, it)
			if include() {
				out.Items = append(out.Items, ev.eval(x.Elm, child))
			}
		}
	}
	return out
}

// evalDictComp 字典推导式：重复键沿用现有字典语义，后者覆盖前者。
func (ev *Evaluator) evalDictComp(x *DictComp, env *Env) Value {
	child := NewEnv(env)
	d := NewDict()
	include := func() bool {
		return x.Cond == nil || truthy(ev.eval(x.Cond, child))
	}
	add := func() {
		k := ev.eval(x.Key, child)
		if !isHashable(k) {
			errf(x.Line, "列表和字典不能当字典的键")
		}
		d.set(k, ev.eval(x.Val, child))
	}
	if x.Range {
		start := asInt(ev.eval(x.Start, env), x.Line, "「从」后面的数")
		stop := asInt(ev.eval(x.End, env), x.Line, "「到」后面的数")
		step := 1
		if x.Step != nil {
			step = asInt(ev.eval(x.Step, env), x.Line, "「步」后面的数")
		}
		if step == 0 {
			errf(x.Line, "「步」不能是 0")
		}
		for i := start; (step > 0 && i < stop) || (step < 0 && i > stop); i += step {
			child.assign(x.Var, float64(i))
			if include() {
				add()
			}
		}
	} else {
		for _, it := range ev.compItems(ev.eval(x.Iter, env), x.Line) {
			child.assign(x.Var, it)
			if include() {
				add()
			}
		}
	}
	return d
}

// opMethodName 把算术运算符映射到六书方法名（2.4 运算符重载）。
func opMethodName(op string) string {
	switch op {
	case "+":
		return "加"
	case "-":
		return "减"
	case "*":
		return "乘"
	case "/":
		return "除"
	case "%":
		return "取余"
	case "//":
		return "整除"
	case "**":
		return "幂"
	}
	return ""
}

// tryOverload：左操作数是对象、且对象的类里有对应运算符方法时，调用它并把右操作数作为唯一参数。
func (ev *Evaluator) tryOverload(op string, a, b Value, line int) (Value, bool) {
	o, ok := a.(*Object)
	if !ok {
		return nil, false
	}
	name := opMethodName(op)
	if name == "" {
		return nil, false
	}
	fn, ok := o.Class.Methods[name]
	if !ok {
		return nil, false
	}
	return ev.callValue(&BoundMethod{Obj: o, Fn: fn}, []Value{b}, line), true
}

func (ev *Evaluator) binop(e *BinOp, env *Env) Value {
	op := e.Op
	if op == "&&" {
		if !truthy(ev.eval(e.L, env)) {
			return false
		}
		return truthy(ev.eval(e.R, env))
	}
	if op == "||" {
		if truthy(ev.eval(e.L, env)) {
			return true
		}
		return truthy(ev.eval(e.R, env))
	}

	a := ev.eval(e.L, env)
	b := ev.eval(e.R, env)

	// 2.4：算术运算符重载（左操作数是对象且它的类定义了同名方法 加/减/乘/除/取余）
	if v, ok := ev.tryOverload(op, a, b, e.Line); ok {
		return v
	}

	switch op {
	case "+":
		switch x := a.(type) {
		case float64:
			if y, ok := b.(float64); ok {
				return x + y
			}
		case string:
			if y, ok := b.(string); ok {
				return x + y
			}
		case *List:
			if y, ok := b.(*List); ok {
				xs, ys := x.Values(), y.Values()
				items := make([]Value, 0, len(xs)+len(ys))
				items = append(items, xs...)
				items = append(items, ys...)
				return &List{Items: items}
			}
		}
		errf(e.Line, "%s 和 %s 不能相加（文字和数字要先用 转文() 或 转数() 转一下）", toText(a, true), toText(b, true))

	case "*":
		if x, ok := asNum(a); ok {
			if y, ok2 := asNum(b); ok2 {
				return x * y
			}
		}
		if s, ok := a.(string); ok {
			if n, ok2 := asNum(b); ok2 {
				return repeatStr(s, n, e.Line)
			}
		}
		if s, ok := b.(string); ok {
			if n, ok2 := asNum(a); ok2 {
				return repeatStr(s, n, e.Line)
			}
		}
		if l, ok := a.(*List); ok {
			if n, ok2 := asNum(b); ok2 {
				return repeatList(l, n, e.Line)
			}
		}
		if l, ok := b.(*List); ok {
			if n, ok2 := asNum(a); ok2 {
				return repeatList(l, n, e.Line)
			}
		}
		errf(e.Line, "「*」两边必须是数字，得到的是 %s 和 %s", toText(a, true), toText(b, true))

	case "-", "/", "//", "%", "**":
		x, ok1 := asNum(a)
		y, ok2 := asNum(b)
		if !ok1 || !ok2 {
			errf(e.Line, "「%s」两边必须是数字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
		}
		switch op {
		case "-":
			return x - y
		case "/":
			if y == 0 {
				errf(e.Line, "除数不能是 0")
			}
			return x / y
		case "//":
			if y == 0 {
				errf(e.Line, "除数不能是 0")
			}
			return math.Floor(x / y)
		case "%":
			if y == 0 {
				errf(e.Line, "除数不能是 0")
			}
			return math.Mod(x, y)
		case "**":
			return math.Pow(x, y)
		}

	case "&", "|", "^", "<<", ">>":
		x := toInt64(a, e.Line, "「"+op+"」左边的数")
		y := toInt64(b, e.Line, "「"+op+"」右边的数")
		switch op {
		case "&":
			return float64(x & y)
		case "|":
			return float64(x | y)
		case "^":
			return float64(x ^ y)
		case "<<":
			if y < 0 || y > 63 {
				errf(e.Line, "左移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
			}
			return float64(x << uint(y))
		case ">>":
			if y < 0 || y > 63 {
				errf(e.Line, "右移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
			}
			return float64(x >> uint(y))
		}

	case "==":
		return equal(a, b)
	case "!=":
		return !equal(a, b)

	case "<", ">", "<=", ">=":
		if x, ok := asNum(a); ok {
			if y, ok2 := asNum(b); ok2 {
				switch op {
				case "<":
					return x < y
				case ">":
					return x > y
				case "<=":
					return x <= y
				default:
					return x >= y
				}
			}
		}
		if x, ok := a.(string); ok {
			if y, ok2 := b.(string); ok2 {
				switch op {
				case "<":
					return x < y
				case ">":
					return x > y
				case "<=":
					return x <= y
				default:
					return x >= y
				}
			}
		}
		errf(e.Line, "「%s」两边要都是数字或都是文字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
	}
	errf(e.Line, "内部错误：不认识的运算符 %s", op)
	return nil
}

func repeatStr(s string, n float64, line int) string {
	if n <= 0 {
		return ""
	}
	if n > 10000000 {
		errf(line, "重复次数太大了（%s）", fmtNum(n))
	}
	return strings.Repeat(s, int(n))
}

func repeatList(l *List, n float64, line int) Value {
	if n <= 0 {
		return &List{}
	}
	if n > 10000000 {
		errf(line, "重复次数太大了（%s）", fmtNum(n))
	}
	cnt := int(n)
	vals := l.Values()
	items := make([]Value, 0, len(vals)*cnt)
	for i := 0; i < cnt; i++ {
		items = append(items, vals...)
	}
	return &List{Items: items}
}

// ---------- 下标 / 切片 / 调用 ----------

func (ev *Evaluator) indexValue(obj, idx Value, line int) Value {
	switch x := obj.(type) {
	case *List:
		i := checkIndex(idx, x.Len(), line)
		return x.Pick(i)
	case string:
		rs := []rune(x)
		i := checkIndex(idx, len(rs), line)
		return string(rs[i])
	case *Dict:
		if !isHashable(idx) {
			errf(line, "列表和字典不能当字典的键")
		}
		v, ok := x.get(idx)
		if !ok {
			errf(line, "字典里没有 %s 这个键", toText(idx, true))
		}
		return v
	}
	errf(line, "%s 不能用下标取东西", toText(obj, true))
	return nil
}

func checkIndex(idx Value, n int, line int) int {
	f, ok := asNum(idx)
	if !ok || f != math.Trunc(f) {
		errf(line, "下标必须是整数，得到的是 %s", toText(idx, true))
	}
	i := int(f)
	if i < 0 {
		i += n
	}
	if i < 0 || i >= n {
		errf(line, "下标越界：一共 %d 项，写的是 %s（下标从 0 开始）", n, fmtNum(f))
	}
	return i
}

func (ev *Evaluator) sliceValue(e *SliceExpr, env *Env) Value {
	obj := ev.eval(e.Obj, env)

	bound := func(ex Expr, def int, n int, what string) int {
		if ex == nil {
			return def
		}
		f, ok := asNum(ev.eval(ex, env))
		if !ok || f != math.Trunc(f) {
			errf(e.Line, "%s必须是整数", what)
		}
		v := int(f)
		if v < 0 {
			v += n
		}
		if v < 0 {
			v = 0
		}
		if v > n {
			v = n
		}
		return v
	}

	switch x := obj.(type) {
	case *List:
		n := x.Len()
		a := bound(e.Start, 0, n, "切片起点")
		b := bound(e.Stop, n, n, "切片终点")
		if b < a {
			b = a
		}
		items := make([]Value, b-a)
		for i := 0; i < b-a; i++ {
			items[i] = x.Pick(a + i)
		}
		return &List{Items: items}
	case string:
		rs := []rune(x)
		n := len(rs)
		a := bound(e.Start, 0, n, "切片起点")
		b := bound(e.Stop, n, n, "切片终点")
		if b < a {
			b = a
		}
		return string(rs[a:b])
	}
	errf(e.Line, "只有列表和文字才能切片（比如 列[1:3]）")
	return nil
}

func (ev *Evaluator) callExpr(e *CallExpr, env *Env) Value {
	// 函数调用上下文：被调对象是一个未定义的名字时，报错额外提示「先定义法」。
	if fnVar, isVar := e.Fn.(*Var); isVar && !env.has(fnVar.Name) {
		env.getCall(fnVar.Name, e.Line, true)
	}
	fn := ev.eval(e.Fn, env)
	args := make([]Value, len(e.Args))
	for i, a := range e.Args {
		args[i] = ev.eval(a, env)
	}
	return ev.callValue(fn, args, e.Line)
}

func (ev *Evaluator) callValue(fn Value, args []Value, line int) Value {
	switch f := fn.(type) {
	case *UserFunc:
		return ev.callUser(f, args, line)
	case *BoundMethod:
		return ev.invokeUser(f.Fn, args, line, f.Obj)
	case *Builtin:
		return ev.callBuiltin(f, args, line)
	}
	errf(line, "%s 不是函数，不能用括号调用", toText(fn, true))
	return nil
}

func (ev *Evaluator) callBuiltin(f *Builtin, args []Value, line int) (res Value) {
	defer func() {
		if r := recover(); r != nil {
			if qe, ok := r.(*LSErr); ok {
				if qe.Line == 0 {
					qe.Line = line
				}
				panic(qe)
			}
			if th, ok := r.(*Thrown); ok {
				panic(th)
			}
			panic(&LSErr{Msg: fmt.Sprintf("调用「%s」时参数不对：%v", f.Name, r), Line: line})
		}
	}()
	return f.Fn(ev, args)
}

func (ev *Evaluator) callUser(f *UserFunc, args []Value, line int) Value {
	return ev.invokeUser(f, args, line, nil)
}

func (ev *Evaluator) invokeUser(f *UserFunc, args []Value, line int, self *Object) Value {
	if f.Native != nil {
		return f.Native(ev, self, args, line)
	}
	required := 0
	for _, p := range f.Params {
		if p.Default == nil {
			required++
		}
	}
	if len(args) < required || len(args) > len(f.Params) {
		if required == len(f.Params) {
			errf(line, "「%s」需要 %d 个参数，却给了 %d 个", f.Name, len(f.Params), len(args))
		}
		errf(line, "「%s」需要 %d 到 %d 个参数，却给了 %d 个", f.Name, required, len(f.Params), len(args))
	}
	ev.callDepth.Add(1)
	if ev.callDepth.Load() > 2000 {
		ev.callDepth.Add(-1)
		errf(line, "函数一层套一层太深了（超过 2000 层），可能是忘了写结束条件")
	}
	defer ev.callDepth.Add(-1)

	local := NewEnv(f.Closure)
	if self != nil {
		local.define("自我", self)
		if f.Owner != nil && f.Owner.Parent != nil {
			local.define("父", &SuperProxy{Obj: self, Start: f.Owner.Parent})
		}
	}
	for i, p := range f.Params {
		var val Value
		if i < len(args) {
			val = args[i]
		} else {
			// 默认值在调用时、在已经绑定了前面参数的局部环境里求值
			val = ev.eval(p.Default, local)
		}
		if p.Type != "" && !typeUsesAnyTypeParam(p.Type, f.TypeParams) && !ev.matchesType(val, p.Type) {
			errf(line, "「%s」的参数「%s」要求是「%s」，得到的是「%s」", f.Name, p.Name, p.Type, valueTypeName(val))
		}
		local.define(p.Name, val)
	}
	sig := ev.execBlock(f.Body, local)
	if sig != nil {
		if sig.kind == sigReturn {
			if f.ReturnType != "" && !typeUsesAnyTypeParam(f.ReturnType, f.TypeParams) && !ev.matchesType(sig.val, f.ReturnType) {
				errf(line, "「%s」声明返回「%s」，实际返回的是「%s」", f.Name, f.ReturnType, valueTypeName(sig.val))
			}
			return sig.val
		}
		errf(line, "「跳出」「跳过」只能写在循环里面")
	}
	if f.ReturnType != "" && f.ReturnType != "空" && f.ReturnType != "任意" {
		errf(line, "「%s」声明返回「%s」，但函数跑完了没有返回值", f.Name, f.ReturnType)
	}
	return nil
}

// matchesType 判断值是否符合类型标注；类型名留空或「任意」表示不检查。
func (ev *Evaluator) matchesType(v Value, t string) bool {
	lt, ok := parseLSType(t)
	if !ok {
		// 解析不了的旧式类型串按未知类型处理，保持「不匹配」的保守行为。
		return strings.TrimSpace(t) == "" || strings.TrimSpace(t) == "任意"
	}
	return ev.matchesLSType(v, lt)
}

// matchesLSType 递归校验类型表达式：基础类型、列<T>、典<K,V>、可空<T>。
func (ev *Evaluator) matchesLSType(v Value, lt lsType) bool {
	switch lt.Name {
	case "", "任意":
		return true
	case "可空":
		if len(lt.Args) != 1 {
			return false
		}
		if v == nil {
			return true
		}
		return ev.matchesLSType(v, lt.Args[0])
	case "列":
		l, ok := v.(*List)
		if !ok {
			return false
		}
		if len(lt.Args) == 0 {
			return true
		}
		if len(lt.Args) != 1 {
			return false
		}
		for _, it := range l.Values() {
			if !ev.matchesLSType(it, lt.Args[0]) {
				return false
			}
		}
		return true
	case "典":
		d, ok := v.(*Dict)
		if !ok {
			return false
		}
		if len(lt.Args) == 0 {
			return true
		}
		if len(lt.Args) != 2 {
			return false
		}
		ks, vs := d.pairs()
		for i := range ks {
			if !ev.matchesLSType(ks[i], lt.Args[0]) || !ev.matchesLSType(vs[i], lt.Args[1]) {
				return false
			}
		}
		return true
	case "数":
		_, ok := v.(float64)
		return ok
	case "整数":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "整数8":
		return llMatchesFixed(v, 8, true)
	case "整数16":
		return llMatchesFixed(v, 16, true)
	case "整数32":
		return llMatchesFixed(v, 32, true)
	case "整数64":
		return llMatchesFixed(v, 64, true)
	case "无符号8":
		return llMatchesFixed(v, 8, false)
	case "无符号16":
		return llMatchesFixed(v, 16, false)
	case "无符号32":
		return llMatchesFixed(v, 32, false)
	case "无符号64":
		return llMatchesFixed(v, 64, false)
	case "文":
		_, ok := v.(string)
		return ok
	case "真假":
		_, ok := v.(bool)
		return ok
	case "空":
		return v == nil
	case "法":
		switch v.(type) {
		case *Builtin, *UserFunc, *BoundMethod:
			return true
		}
		return false
	case "对象":
		_, ok := v.(*Object)
		return ok
	case "模块":
		_, ok := v.(*Module)
		return ok
	case "线程":
		_, ok := v.(*LSThread)
		return ok
	case "锁", "读写锁":
		switch v.(type) {
		case *LSMutex, *LSRWMutex:
			return true
		}
		return false
	case "通道":
		_, ok := v.(*LSChannel)
		return ok
	case "原子":
		_, ok := v.(*LSAtomic)
		return ok
	default:
		switch x := v.(type) {
		case *Object:
			for c := x.Class; c != nil; c = c.Parent {
				if c.Name == lt.Name {
					return true
				}
				for _, iface := range c.Interfaces {
					if iface.Name == lt.Name {
						return true
					}
				}
			}
			return false
		case *EnumVal:
			return x.Def.Name == lt.Name
		}
		return false
	}
}

func valueTypeName(v Value) string {
	switch x := v.(type) {
	case nil:
		return "空"
	case bool:
		return "真假"
	case float64:
		return "数"
	case string:
		return "文"
	case *List:
		return "列"
	case *Dict:
		return "典"
	case *Builtin, *UserFunc, *BoundMethod:
		return "法"
	case *Class:
		return "类"
	case *Object:
		return x.Class.Name
	case *EnumDef:
		return "枚举类型"
	case *EnumVal:
		return x.Def.Name
	case *SuperProxy:
		return "父"
	case *Interface:
		return "接口类型"
	case *Module:
		return "模块"
	case *LSThread:
		return "线程"
	case *LSMutex:
		return "锁"
	case *LSRWMutex:
		return "读写锁"
	case *LSChannel:
		return "通道"
	case *LSAtomic:
		return "原子"
	}
	return "未知"
}

// getMember 取对象的属性/方法，或枚举的成员。
func (ev *Evaluator) getMember(obj Value, name string, line int) Value {
	switch o := obj.(type) {
	case *Module:
		if v, ok := o.Exports[name]; ok {
			return v
		}
		errf(line, "模块「%s」没有公开「%s」", o.Name, name)
	case *Object:
		if v, ok := o.getField(name); ok {
			return v
		}
		if fn, ok := o.Class.Methods[name]; ok {
			return &BoundMethod{Obj: o, Fn: fn}
		}
		errf(line, "类「%s」的对象没有属性或方法「%s」", o.Class.Name, name)
	case *SuperProxy:
		if fn, ok := o.Start.Methods[name]; ok {
			return &BoundMethod{Obj: o.Obj, Fn: fn}
		}
		errf(line, "父类「%s」没有方法「%s」（「父」只能调用父类的方法，不能读属性）", o.Start.Name, name)
	case *EnumDef:
		if !o.Members[name] {
			errf(line, "枚举「%s」里没有成员「%s」", o.Name, name)
		}
		if v, ok := o.Vals[name]; ok {
			return v
		}
		v := &EnumVal{Def: o, Name: name}
		o.Vals[name] = v
		return v
	case *Class:
		errf(line, "不能直接读取类「%s」的成员「%s」，请先用「新建」创建对象", o.Name, name)
	}
	errf(line, "%s 没有「%s」这个成员", toText(obj, true), name)
	return nil
}

func (ev *Evaluator) newObject(x *NewExpr, env *Env) Value {
	clsVal := env.get(x.Class, x.Line)
	cls, ok := clsVal.(*Class)
	if !ok {
		errf(x.Line, "「%s」不是一个类，不能用「新建」", x.Class)
	}
	args := make([]Value, len(x.Args))
	for i, a := range x.Args {
		args[i] = ev.eval(a, env)
	}
	obj := &Object{Class: cls, Fields: map[string]Value{}}
	defEnv := NewEnv(cls.Closure)
	defEnv.define("自我", obj)
	for _, name := range cls.FieldOrder {
		var val Value
		if def := cls.Defaults[name]; def != nil {
			val = ev.eval(def, defEnv)
		}
		obj.Fields[name] = val
	}
	if ctor, ok := cls.Methods["构造"]; ok {
		ev.invokeUser(ctor, args, x.Line, obj)
	} else if len(args) > 0 {
		errf(x.Line, "类「%s」没有定义「构造」，不能给 %d 个参数", cls.Name, len(args))
	}
	return obj
}

// ---------- 旧式文本包含引入（旧 `引入 "x.ls"` 语义，完全兼容） ----------

func (ev *Evaluator) doImportLegacy(path string, line int) {
	res, lerr := resolveModulePath(path, ev.baseDir)
	if lerr != nil {
		errf(line, "引入不了「%s」：找不到这个文件", path)
	}
	abs := res.Abs
	ev.store.mu.Lock()
	if ev.store.loaded[abs] {
		ev.store.mu.Unlock()
		return
	}
	ev.store.mu.Unlock()
	data, rerr := readModuleSource(abs)
	if rerr != nil {
		errf(line, "引入不了「%s」：找不到这个文件", path)
	}
	src := string(data)
	h := parseHeader(src)
	if e := checkHeader(h); e != nil {
		e.Line = line
		panic(e)
	}
	ev.store.mu.Lock()
	if ev.store.loaded[abs] {
		ev.store.mu.Unlock()
		return
	}
	ev.store.loaded[abs] = true
	ev.store.mu.Unlock()

	child := ev.childForDir(filepath.Dir(abs), ev.globals, ev.loadingStack)
	toks := lex(src)
	prog := (&Parser{toks: toks}).parseProgram()
	sig := child.execBlock(prog, ev.globals)
	if sig != nil {
		errf(line, "被引入的「%s」里出现了不该出现在最外层的「返 / 跳出 / 跳过」", path)
	}
}

// ---------- 2.5 模块加载 ----------

// loadModule 按绝对路径缓存加载模块：独立环境、只执行一次、循环引入检测。
// 2.9：多个线程同时加载同一模块时，后到者等待先到者完成，不会重复执行或写坏缓存。
func (ev *Evaluator) loadModule(path string, line int) *Module {
	res, lerr := resolveModulePath(path, ev.baseDir)
	if lerr != nil {
		lerr.Line = line
		panic(lerr)
	}
	abs := res.Abs
	for _, c := range ev.loadingStack {
		if c == abs {
			chain := append(append([]string{}, ev.loadingStack...), abs)
			names := make([]string, len(chain))
			for i, c := range chain {
				names[i] = filepath.Base(c)
			}
			errf(line, "模块循环引入：%s", strings.Join(names, " → "))
		}
	}
	ev.store.mu.Lock()
	if m, ok := ev.store.modules[abs]; ok {
		ev.store.mu.Unlock()
		return m
	}
	if fl, ok := ev.store.inflight[abs]; ok {
		ev.store.mu.Unlock()
		<-fl.done
		if fl.err != nil {
			panic(fl.err)
		}
		return fl.mod
	}
	fl := &moduleFlight{done: make(chan struct{})}
	ev.store.inflight[abs] = fl
	ev.store.mu.Unlock()

	func() {
		defer func() {
			if r := recover(); r != nil {
				fl.err = r
			}
		}()
		fl.mod = ev.loadModuleBody(res, abs, path, line)
	}()

	ev.store.mu.Lock()
	if fl.err == nil {
		ev.store.modules[abs] = fl.mod
	}
	delete(ev.store.inflight, abs)
	close(fl.done)
	ev.store.mu.Unlock()
	if fl.err != nil {
		panic(fl.err)
	}
	return fl.mod
}

func (ev *Evaluator) loadModuleBody(res resolvedModule, abs, path string, line int) *Module {
	data, rerr := readModuleSource(abs)
	if rerr != nil {
		errf(line, "引入不了「%s」：找不到这个文件", path)
	}
	src := string(data)
	if e := checkHeader(parseHeader(src)); e != nil {
		e.Line = line
		panic(e)
	}
	prog := (&Parser{toks: lex(src)}).parseProgram()

	// 模块独立环境：父节点是内置根环境，看不到引入者的全局变量
	modEnv := NewEnv(ev.builtinEnv)
	stack := append(append([]string{}, ev.loadingStack...), abs)
	child := ev.childForDir(filepath.Dir(abs), modEnv, stack)
	sig := child.execBlock(prog, modEnv)
	if sig != nil {
		errf(line, "被引入的模块「%s」里出现了不该出现在最外层的「返 / 跳出 / 跳过」", path)
	}

	modName := child.curModuleName
	if modName == "" {
		modName = res.PkgName
	}

	vars := modEnv.snapshotVars()
	exports := map[string]Value{}
	var order []string
	if len(child.curExports) > 0 {
		for _, n := range child.curExports {
			v, ok := vars[n]
			if !ok {
				errf(line, "模块「%s」导出了未定义的名字「%s」", modName, n)
			}
			exports[n] = v
			order = append(order, n)
		}
	} else {
		// 没有显式导出：默认导出全部顶层名字（不含 _ 开头、不含内置函数）
		for n, v := range vars {
			if strings.HasPrefix(n, "_") {
				continue
			}
			exports[n] = v
			order = append(order, n)
		}
		sort.Strings(order)
	}
	return &Module{Name: modName, Path: abs, Exports: exports, Order: order}
}
