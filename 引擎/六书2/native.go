package main

// ============================================================
// 六书 2.1 原生编译器（核心语言 AOT → Go 源码 → 原生二进制）
//
// 思路：
//   1. 解析 .ls、递归展开「引入」；
//   2. 把语法树翻译成 Go 源码（控制流、循环、函数、类方法都是真正的 Go 代码）；
//   3. 借用六书引擎的运行时（值、标准库、类/对象、枚举），生成一个独立的 ELF 可执行文件；
//   4. 被嵌套函数/匿名函数引用的变量仍走环境表，纯局部变量则直接编译成 Go 局部变量。
// ============================================================

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const nativeUsage = `用法：六书 --原生编译 程序.ls [输出文件]
  把六书程序 AOT 编译成独立原生可执行文件（默认输出到当前目录，文件名同程序名）。

原生编译当前支持：核心语法、函数/匿名函数/默认参数、类与单继承、枚举、
引入（编译期展开）、列表/字典/字符串/数字、常用标准库（映射/过滤/归约/排序按/摘要/Base64/正则/文件/结构化文本等）。
暂不支持：尝试/捕获/抛出、图形窗口/三维/鼠标、我的世界联机等运行时内置模块
（这些请继续用 六书 程序.ls 解释执行）。
`

func runNativeCompile(args []string) int {
	if len(args) < 1 || args[0] == "-h" || args[0] == "--帮助" {
		fmt.Print(nativeUsage)
		if len(args) < 1 {
			return 2
		}
		return 0
	}
	input := args[0]
	output := ""
	if len(args) >= 2 {
		output = args[1]
	} else {
		base := filepath.Base(input)
		output = strings.TrimSuffix(base, filepath.Ext(base))
		if output == "" || output == base {
			output += ".bin"
		}
	}
	output, _ = filepath.Abs(output)

	var lsErr *LSErr
	func() {
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(*LSErr); ok {
					lsErr = e
				} else {
					lsErr = &LSErr{Msg: fmt.Sprintf("原生编译内部错误：%v", r)}
				}
			}
		}()
		err := nativeCompileFile(input, output)
		if err != nil {
			if e, ok := err.(*LSErr); ok {
				lsErr = e
			} else {
				lsErr = &LSErr{Msg: err.Error()}
			}
		}
	}()
	if lsErr != nil {
		fmt.Fprintln(os.Stderr, formatErr(lsErr))
		return 1
	}
	fmt.Printf("原生编译成功：%s\n", output)
	return 0
}

// findEngineSourceDir 找到六书引擎的 Go 源码目录（原生编译需要把运行时源码和生成的 Go 代码一起编译）。
func findEngineSourceDir() (string, error) {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, ".."), dir)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "引擎", "六书2"),
			filepath.Join(wd, "..", "引擎", "六书2"),
			filepath.Join(wd, "六书完美移植", "引擎", "六书2"),
			filepath.Join(wd, "..", "六书完美移植", "引擎", "六书2"),
		)
	}
	for _, d := range candidates {
		if st, err := os.Stat(filepath.Join(d, "eval.go")); err == nil && !st.IsDir() {
			abs, _ := filepath.Abs(d)
			return abs, nil
		}
	}
	return "", fmt.Errorf("原生编译找不到六书引擎源码目录（需要 eval.go 所在目录）")
}

func nativeCompileFile(input, output string) error {
	data, err := os.ReadFile(input)
	if err != nil {
		return &LSErr{Msg: fmt.Sprintf("原生编译找不到文件「%s」", input)}
	}
	src := string(data)
	if e := checkHeader(parseHeader(src)); e != nil {
		return e
	}
	absIn, _ := filepath.Abs(input)
	prog := (&Parser{toks: lex(src)}).parseProgram()
	expanded, err := nativeExpandImports(prog, filepath.Dir(absIn), map[string]bool{absIn: true})
	if err != nil {
		return err
	}

	g := &nativeGen{varIDs: map[string]string{}}
	topBody := g.genTop(expanded)
	var out bytes.Buffer
	out.WriteString("package main\n\n")
	out.WriteString("import (\n\t\"bufio\"\n\t\"fmt\"\n\t\"math\"\n\t\"os\"\n\t\"strings\"\n)\n\n")
	out.WriteString(nativeRuntime)
	out.WriteString("\n\nfunc nMain(ev *Evaluator, env *Env) {\n\t_, _ = ev, env\n")
	out.WriteString(topBody)
	out.WriteString("}\n\nfunc main() {\n\tsetConsoleUTF8()\n\tos.Exit(nRun())\n}\n")

	formatted, ferr := format.Source(out.Bytes())
	if ferr != nil {
		// 出错时把生成代码写到临时文件帮助排查（不展示给用户）
		debugPath := "/tmp/liushu_native_broken.go"
		_ = os.WriteFile(debugPath, out.Bytes(), 0644)
		return &LSErr{Msg: fmt.Sprintf("原生编译生成 Go 代码失败：%v（调试文件 %s）", ferr, debugPath)}
	}

	engineDir, err := findEngineSourceDir()
	if err != nil {
		return &LSErr{Msg: err.Error()}
	}
	tmp, err := os.MkdirTemp("", "liushu-native-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	entries, err := os.ReadDir(engineDir)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "main.go" {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join(engineDir, name))
		if rerr != nil {
			return rerr
		}
		if werr := os.WriteFile(filepath.Join(tmp, name), b, 0644); werr != nil {
			return werr
		}
	}
	if b, rerr := os.ReadFile(filepath.Join(engineDir, "go.mod")); rerr == nil {
		_ = os.WriteFile(filepath.Join(tmp, "go.mod"), b, 0644)
	}
	// hud.go 用 //go:embed 嵌入字库.bin，原生编译复制引擎源码时要一起带上
	if b, rerr := os.ReadFile(filepath.Join(engineDir, "字库.bin")); rerr == nil {
		_ = os.WriteFile(filepath.Join(tmp, "字库.bin"), b, 0644)
	}
	if werr := os.WriteFile(filepath.Join(tmp, "main.go"), formatted, 0644); werr != nil {
		return werr
	}

	goBin, lerr := exec.LookPath("go")
	if lerr != nil {
		if _, serr := os.Stat("/opt/go/bin/go"); serr == nil {
			goBin = "/opt/go/bin/go"
		} else {
			return &LSErr{Msg: "原生编译需要 Go 编译器（找不到 go 命令）"}
		}
	}
	cmd := exec.Command(goBin, "build", "-o", output, ".")
	cmd.Dir = tmp
	// 纯核心语言原生编译不依赖 X11/EGL：关闭 cgo，走纯 Go 图形占位后端，产出静态独立可执行文件
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	buildOut, berr := cmd.CombinedOutput()
	if berr != nil {
		msg := strings.TrimSpace(string(buildOut))
		if len(msg) > 1200 {
			msg = msg[:1200] + "…"
		}
		return &LSErr{Msg: "原生编译的 Go 编译器报错：\n" + msg}
	}
	if st, serr := os.Stat(output); serr != nil || st.Size() == 0 {
		return &LSErr{Msg: fmt.Sprintf("原生编译：Go 编译命令已结束，但没有找到输出文件「%s」（%v；编译器输出：%s）", output, serr, strings.TrimSpace(string(buildOut)))}
	}
	return nil
}

// nativeExpandImports 在编译期递归展开「引入」，把被引入文件的语句插到引入位置。
func nativeExpandImports(b *Block, baseDir string, seen map[string]bool) (*Block, error) {
	out := &Block{Line: b.Line}
	for _, st := range b.Stmts {
		imp, ok := st.(*ImportStmt)
		if !ok {
			if err := nativeCheckNestedImport(st); err != nil {
				return nil, err
			}
			out.Stmts = append(out.Stmts, st)
			continue
		}
		p := imp.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(baseDir, p)
		}
		if filepath.Ext(p) == "" {
			if _, err := os.Stat(p); err != nil {
				p += ".ls"
			}
		}
		abs, _ := filepath.Abs(p)
		if seen[abs] {
			continue
		}
		seen[abs] = true
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, &LSErr{Msg: fmt.Sprintf("引入不了「%s」：找不到这个文件", imp.Path), Line: imp.Line}
		}
		src := string(data)
		if e := checkHeader(parseHeader(src)); e != nil {
			e.Line = imp.Line
			return nil, e
		}
		sub := (&Parser{toks: lex(src)}).parseProgram()
		ex, e := nativeExpandImports(sub, filepath.Dir(abs), seen)
		if e != nil {
			return nil, e
		}
		out.Stmts = append(out.Stmts, ex.Stmts...)
	}
	return out, nil
}

func nativeCheckNestedImport(s Stmt) *LSErr {
	var walkBlock func(*Block) *LSErr
	var walkStmt func(Stmt) *LSErr
	walkBlock = func(b *Block) *LSErr {
		if b == nil {
			return nil
		}
		for _, st := range b.Stmts {
			if e := walkStmt(st); e != nil {
				return e
			}
		}
		return nil
	}
	walkStmt = func(st Stmt) *LSErr {
		switch x := st.(type) {
		case *ImportStmt:
			return &LSErr{Msg: "原生编译只支持在最外层使用「引入」", Line: x.Line}
		case *IfStmt:
			for _, arm := range x.Arms {
				if e := walkBlock(arm.Body); e != nil {
					return e
				}
			}
			return walkBlock(x.Else)
		case *WhileStmt:
			return walkBlock(x.Body)
		case *ForInStmt:
			return walkBlock(x.Body)
		case *ForRangeStmt:
			return walkBlock(x.Body)
		case *TryStmt:
			if e := walkBlock(x.Try); e != nil {
				return e
			}
			if e := walkBlock(x.Catch); e != nil {
				return e
			}
			return walkBlock(x.Finally)
		case *FuncDefStmt:
			return walkBlock(x.Body)
		case *ClassDefStmt:
			for _, m := range x.Methods {
				if e := walkBlock(m.Body); e != nil {
					return e
				}
			}
		case *Block:
			return walkBlock(x)
		}
		return nil
	}
	return walkStmt(s)
}

// ============================================================
// 原生运行时模板（和引擎同一包，直接复用引擎的值、标准库与报错系统）
// ============================================================

const nativeRuntime = `
var stdin = bufio.NewReaderSize(os.Stdin, 1<<16)

func readStdinLine() (string, bool) {
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	return line, true
}

type nFieldDef struct {
	Name string
	Line int
	Fn   func(*Env) Value
}

type nMethodDef struct {
	Name  string
	Line  int
	Build func(*Class) *UserFunc
}

var nClassFields = map[*Class][]nFieldDef{}

func nDefineClass(env *Env, name, parentName string, fields []nFieldDef, methods []nMethodDef, line int) *Class {
	var parent *Class
	if parentName != "" {
		pv := env.get(parentName, line)
		pc, ok := pv.(*Class)
		if !ok {
			errf(line, "「继承」后面必须是已经定义的类名，「%s」不是类", parentName)
		}
		for c := pc; c != nil; c = c.Parent {
			if c.Name == name {
				errf(line, "类「%s」继承「%s」形成了循环继承", name, parentName)
			}
		}
		parent = pc
	}
	cls := &Class{Name: name, Parent: parent, Defaults: map[string]Expr{}, Methods: map[string]*UserFunc{}, Closure: env}
	var defs []nFieldDef
	if parent != nil {
		defs = append(defs, nClassFields[parent]...)
		for mn, mf := range parent.Methods {
			cls.Methods[mn] = mf
		}
	}
	seenField := map[string]bool{}
	for _, f := range fields {
		if seenField[f.Name] {
			errf(f.Line, "类「%s」里重复声明了属性「%s」", name, f.Name)
		}
		seenField[f.Name] = true
		if parent != nil {
			if _, isMethod := parent.Methods[f.Name]; isMethod {
				errf(f.Line, "类「%s」的属性「%s」与父类「%s」的方法重名了", name, f.Name, parent.Name)
			}
		}
		replaced := false
		for i := range defs {
			if defs[i].Name == f.Name {
				defs[i] = f
				replaced = true
				break
			}
		}
		if !replaced {
			defs = append(defs, f)
		}
	}
	for _, f := range defs {
		cls.FieldOrder = append(cls.FieldOrder, f.Name)
	}
	seenMethod := map[string]bool{}
	for _, md := range methods {
		if seenMethod[md.Name] {
			errf(md.Line, "类「%s」里重复定义了方法「%s」", name, md.Name)
		}
		seenMethod[md.Name] = true
		for _, f := range defs {
			if f.Name == md.Name {
				errf(md.Line, "类「%s」里的属性和方法重名了：「%s」", name, md.Name)
			}
		}
	}
	for _, md := range methods {
		cls.Methods[md.Name] = md.Build(cls)
	}
	nClassFields[cls] = defs
	env.define(name, cls)
	return cls
}

func nDefineEnum(env *Env, name string, members []string, line int) {
	def := &EnumDef{Name: name, Members: map[string]bool{}, Vals: map[string]*EnumVal{}}
	for _, m := range members {
		if def.Members[m] {
			errf(line, "枚举「%s」里重复写了成员「%s」", name, m)
		}
		def.Members[m] = true
		def.Order = append(def.Order, m)
	}
	env.define(name, def)
}

func nNew(ev *Evaluator, env *Env, className string, args []Value, line int) Value {
	cv := env.get(className, line)
	cls, ok := cv.(*Class)
	if !ok {
		errf(line, "「%s」不是一个类，不能用「新建」", className)
	}
	obj := &Object{Class: cls, Fields: map[string]Value{}}
	defEnv := NewEnv(cls.Closure)
	defEnv.define("自我", obj)
	for _, fd := range nClassFields[cls] {
		obj.Fields[fd.Name] = fd.Fn(defEnv)
	}
	if ctor, ok := cls.Methods["构造"]; ok {
		ev.callValue(&BoundMethod{Obj: obj, Fn: ctor}, args, line)
	} else if len(args) > 0 {
		errf(line, "类「%s」没有定义「构造」，不能给 %d 个参数", cls.Name, len(args))
	}
	return obj
}

func nSetField(obj Value, field string, val Value, line int) {
	o, ok := obj.(*Object)
	if !ok {
		errf(line, "只有对象才能给属性「%s」赋值，得到的是 %s", field, toText(obj, true))
	}
	if _, declared := o.Fields[field]; !declared {
		errf(line, "类「%s」没有声明过属性「%s」", o.Class.Name, field)
	}
	o.Fields[field] = val
}

func nIndexSet(obj, idx, val Value, line int) {
	switch o := obj.(type) {
	case *List:
		i := checkIndex(idx, len(o.Items), line)
		o.Items[i] = val
	case *Dict:
		if !isHashable(idx) {
			errf(line, "列表和字典不能当字典的键")
		}
		o.set(idx, val)
	default:
		errf(line, "只有列表和字典能用下标赋值")
	}
}

func nIter(seq Value, line int) []Value {
	switch x := seq.(type) {
	case *List:
		return x.Items
	case string:
		items := make([]Value, 0, len(x))
		for _, r := range x {
			items = append(items, string(r))
		}
		return items
	case *Dict:
		return x.keys
	}
	errf(line, "「遍历 ... 在 ...」后面要跟列表、文字或字典，得到的是 %s", toText(seq, true))
	return nil
}

func nSlice(obj, start, stop Value, hasStart, hasStop bool, line int) Value {
	bound := func(v Value, has bool, def, n int, what string) int {
		if !has {
			return def
		}
		f, ok := asNum(v)
		if !ok || f != math.Trunc(f) {
			errf(line, "%s必须是整数", what)
		}
		x := int(f)
		if x < 0 {
			x += n
		}
		if x < 0 {
			x = 0
		}
		if x > n {
			x = n
		}
		return x
	}
	switch x := obj.(type) {
	case *List:
		n := len(x.Items)
		a := bound(start, hasStart, 0, n, "切片起点")
		b := bound(stop, hasStop, n, n, "切片终点")
		if b < a {
			b = a
		}
		items := make([]Value, b-a)
		copy(items, x.Items[a:b])
		return &List{Items: items}
	case string:
		rs := []rune(x)
		n := len(rs)
		a := bound(start, hasStart, 0, n, "切片起点")
		b := bound(stop, hasStop, n, n, "切片终点")
		if b < a {
			b = a
		}
		return string(rs[a:b])
	}
	errf(line, "只有列表和文字才能切片（比如 列[1:3]）")
	return nil
}

func nAdd(a, b Value, line int) Value {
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
			items := make([]Value, 0, len(x.Items)+len(y.Items))
			items = append(items, x.Items...)
			items = append(items, y.Items...)
			return &List{Items: items}
		}
	}
	errf(line, "%s 和 %s 不能相加（文字和数字要先用 转文() 或 转数() 转一下）", toText(a, true), toText(b, true))
	return nil
}

func nMul(a, b Value, line int) Value {
	if x, ok := asNum(a); ok {
		if y, ok2 := asNum(b); ok2 {
			return x * y
		}
	}
	if s, ok := a.(string); ok {
		if n, ok2 := asNum(b); ok2 {
			return repeatStr(s, n, line)
		}
	}
	if s, ok := b.(string); ok {
		if n, ok2 := asNum(a); ok2 {
			return repeatStr(s, n, line)
		}
	}
	if l, ok := a.(*List); ok {
		if n, ok2 := asNum(b); ok2 {
			return repeatList(l, n, line)
		}
	}
	if l, ok := b.(*List); ok {
		if n, ok2 := asNum(a); ok2 {
			return repeatList(l, n, line)
		}
	}
	errf(line, "「*」两边必须是数字，得到的是 %s 和 %s", toText(a, true), toText(b, true))
	return nil
}

func nNumOp(op string, a, b Value, line int) Value {
	x, ok1 := asNum(a)
	y, ok2 := asNum(b)
	if !ok1 || !ok2 {
		errf(line, "「%s」两边必须是数字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
	}
	switch op {
	case "-":
		return x - y
	case "/":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return x / y
	case "//":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return math.Floor(x / y)
	case "%":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return math.Mod(x, y)
	case "**":
		return math.Pow(x, y)
	}
	errf(line, "内部错误：不认识的运算符 %s", op)
	return nil
}

func nBitOp(op string, a, b Value, line int) Value {
	x := toInt64(a, line, "「"+op+"」左边的数")
	y := toInt64(b, line, "「"+op+"」右边的数")
	switch op {
	case "&":
		return float64(x & y)
	case "|":
		return float64(x | y)
	case "^":
		return float64(x ^ y)
	case "<<":
		if y < 0 || y > 63 {
			errf(line, "左移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
		}
		return float64(x << uint(y))
	case ">>":
		if y < 0 || y > 63 {
			errf(line, "右移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
		}
		return float64(x >> uint(y))
	}
	errf(line, "内部错误：不认识的位运算符 %s", op)
	return nil
}

func nCmp(op string, a, b Value, line int) bool {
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
	errf(line, "「%s」两边要都是数字或都是文字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
	return false
}

func nNeg(v Value, line int) Value {
	if f, ok := asNum(v); ok {
		return -f
	}
	errf(line, "「-」只能用在数字前面")
	return nil
}

func nPos(v Value, line int) Value {
	if f, ok := asNum(v); ok {
		return f
	}
	errf(line, "「+」只能用在数字前面")
	return nil
}

func nBitNot(v Value, line int) Value {
	iv := toInt64(v, line, "「位非」后面的数")
	return float64(^iv)
}

func nMakeDict(line int, kv ...Value) Value {
	d := NewDict()
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i]
		if !isHashable(k) {
			errf(line, "列表和字典不能当字典的键")
		}
		d.set(k, kv[i+1])
	}
	return d
}

func nRet(ev *Evaluator, v Value, retType, name string, line int) Value {
	if retType != "" && !ev.matchesType(v, retType) {
		errf(line, "「%s」声明返回「%s」，实际返回的是「%s」", name, retType, valueTypeName(v))
	}
	return v
}

func nRun() (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 1
			switch e := r.(type) {
			case *LSErr:
				fmt.Fprintln(os.Stderr, formatErr(e))
			case *Thrown:
				fmt.Fprintf(os.Stderr, "六书错误（第 %d 行）：未捕获的抛出：%s\n", e.Line, toText(e.Val, true))
			default:
				fmt.Fprintln(os.Stderr, "六书内部错误：", r)
			}
		}
	}()
	wd, _ := os.Getwd()
	ev := NewEvaluator(wd)
	nClassFields = map[*Class][]nFieldDef{}
	nMain(ev, ev.globals)
	return 0
}
`

// ============================================================
// 代码生成
// ============================================================

type nativeGen struct {
	varIDs map[string]string
	tmp    int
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
		out[x.Name] = true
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
	}
}

func collectAllNamesStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *AssignStmt:
		out[x.Name] = true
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
			collectNestedRefsExpr(p.Default, out)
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
		for _, a := range x.Args {
			collectNestedRefsExpr(a, out)
		}
	}
}

func collectNestedRefsStmt(st Stmt, out map[string]bool) {
	switch x := st.(type) {
	case *FuncDefStmt:
		for _, p := range x.Params {
			collectNestedRefsExpr(p.Default, out)
		}
		collectAllNamesBlock(x.Body, out)
	case *ClassDefStmt:
		for _, f := range x.Fields {
			collectNestedRefsExpr(f.Default, out)
		}
		for _, m := range x.Methods {
			for _, p := range m.Params {
				collectNestedRefsExpr(p.Default, out)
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
		}
	}
	return out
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
	pure := map[string]string{}
	for n := range localNames {
		if nested[n] {
			continue
		}
		if outerNames[n] && !fixed[n] {
			continue // 修改外层已有变量，必须走环境表
		}
		pure[n] = "v_" + fmt.Sprintf("%x", []byte(n))
	}
	return pure
}

// ---------- 顶层 ----------

func (g *nativeGen) genTop(b *Block) string {
	assigned := map[string]bool{}
	collectAssignedBlock(b, assigned)
	nested := map[string]bool{}
	collectNestedRefsBlock(b, nested)
	pure := map[string]string{}
	for n := range assigned {
		if !nested[n] {
			pure[n] = g.goVar(n)
		}
	}
	topNames := collectTopBindings(b)
	sc := &nScope{pure: pure, envVar: "env", isTop: true, localNames: topNames, outer: topNames}
	var sb strings.Builder
	names := make([]string, 0, len(pure))
	for n := range pure {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := pure[n]
		fmt.Fprintf(&sb, "\tvar %s Value\n\t_ = %s\n", v, v)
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

func (g *nativeGen) genStmt(st Stmt, sc *nScope, ind string) string {
	switch x := st.(type) {
	case *AssignStmt:
		return g.genAssign(x.Name, g.expr(x.Val, sc), sc, ind)
	case *IndexAssignStmt:
		return fmt.Sprintf("%snIndexSet(%s, %s, %s, %d)\n", ind, g.expr(x.Obj, sc), g.expr(x.Idx, sc), g.expr(x.Val, sc), x.Line)
	case *SetFieldStmt:
		return fmt.Sprintf("%snSetField(%s, %q, %s, %d)\n", ind, g.expr(x.Obj, sc), x.Field, g.expr(x.Val, sc), x.Line)
	case *SayStmt:
		if len(x.Items) == 0 {
			return ind + "fmt.Println()\n"
		}
		parts := make([]string, 0, len(x.Items))
		for _, it := range x.Items {
			parts = append(parts, "toText("+g.expr(it, sc)+", false)")
		}
		return fmt.Sprintf("%sfmt.Println(%s)\n", ind, strings.Join(parts, ", "))
	case *ExprStmt:
		return fmt.Sprintf("%s_ = %s\n", ind, g.expr(x.X, sc))
	case *IfStmt:
		var sb strings.Builder
		for i, arm := range x.Arms {
			kw := "if"
			if i > 0 {
				kw = "} else if"
			}
			fmt.Fprintf(&sb, "%s%s truthy(%s) {\n", ind, kw, g.expr(arm.Cond, sc))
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
		label := g.nextTemp("L")
		inner := *sc
		inner.loopLabels = append(append([]string{}, sc.loopLabels...), label)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s%s: for truthy(%s) {\n", ind, label, g.expr(x.Cond, sc))
		sb.WriteString(g.genStmts(x.Body.Stmts, &inner, ind+"\t"))
		fmt.Fprintf(&sb, "%s\tif false { break %s }\n%s}\n", ind, label, ind)
		return sb.String()
	case *ForInStmt:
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
		fn := g.funcLiteral(x.Name, x.Params, x.ReturnType, x.Body, nil, sc.envVar, false, false, "", sc.outer)
		return fmt.Sprintf("%s%s.define(%q, &UserFunc{Name: %q, Native: %s})\n", ind, sc.envVar, x.Name, x.Name, fn)
	case *ClassDefStmt:
		if !sc.isTop {
			nativeErr(x.Line, "原生编译暂不支持在函数内部定义类「%s」", x.Name)
		}
		return g.genClassDef(x, sc, ind)
	case *EnumDefStmt:
		members := make([]string, len(x.Members))
		for i, m := range x.Members {
			members[i] = strconv.Quote(m)
		}
		return fmt.Sprintf("%snDefineEnum(env, %q, []string{%s}, %d)\n", ind, x.Name, strings.Join(members, ", "), x.Line)
	case *TryStmt:
		nativeErr(x.Line, "原生编译暂不支持「尝试/捕获/抛出」，请先用解释器运行（或等原生编译下一阶段）")
		return ""
	case *ThrowStmt:
		nativeErr(x.Line, "原生编译暂不支持「抛出」，请先用解释器运行（或等原生编译下一阶段）")
		return ""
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
		nativeErr(x.Line, "原生编译内部错误：还有没展开的「引入」")
		return ""
	case *Block:
		return g.genStmts(x.Stmts, sc, ind)
	}
	nativeErr(0, "原生编译：不认识的语句 %T", st)
	return ""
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
		fn := g.funcLiteral(full, m.Params, m.ReturnType, m.Body, nil, "env", true, x.Parent != "", "owner", sc.outer)
		fmt.Fprintf(&methods, "%s\t{Name: %q, Line: %d, Build: func(owner *Class) *UserFunc {\n%s\t\tfn := &UserFunc{Name: %q, Native: %s}\n%s\t\tfn.Owner = owner\n%s\t\treturn fn\n%s\t}},\n", ind, m.Name, m.Line, ind, full, fn, ind, ind, ind)
	}
	return fmt.Sprintf("%snDefineClass(env, %q, %q, []nFieldDef{\n%s%s}, []nMethodDef{\n%s%s}, %d)\n",
		ind, x.Name, x.Parent, fields.String(), ind, methods.String(), ind, x.Line)
}

// funcLiteral 生成一个 &UserFunc{Native: ...} 的 Go 表达式（不含外层 &UserFunc{Name...}）。
func (g *nativeGen) funcLiteral(name string, params []Param, retType string, body *Block, bodyExpr Expr, closureExpr string, isMethod bool, hasSuper bool, ownerExpr string, outerNames map[string]bool) string {
	extras := []string{}
	if isMethod {
		extras = append(extras, "自我")
		if hasSuper {
			extras = append(extras, "父")
		}
	}
	localNames := map[string]bool{}
	pure := computePure(params, body, bodyExpr, extras, outerNames, localNames)
	// 嵌套函数/匿名函数能看到：外层名字 + 本层自己绑定的名字
	childOuter := unionNames(outerNames, localNames)
	sc := &nScope{pure: pure, envVar: "local", fnName: name, retType: retType, isMethod: isMethod, hasSuper: hasSuper, localNames: localNames, outer: childOuter}

	var pb strings.Builder
	// 纯局部变量声明
	names := make([]string, 0, len(pure))
	for n := range pure {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&pb, "var %s Value\n_ = %s\n", pure[n], pure[n])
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
		if p.Type != "" {
			fmt.Fprintf(&pb, "if !ev.matchesType(%s, %q) { errf(line, \"「%s」的参数「%s」要求是「%s」，得到的是「%%s」\", valueTypeName(%s)) }\n", av, p.Type, name, p.Name, p.Type, av)
		}
		if v, ok := pure[p.Name]; ok {
			fmt.Fprintf(&pb, "%s = %s\n", v, av)
		} else {
			fmt.Fprintf(&pb, "local.define(%q, %s)\n", p.Name, av)
		}
	}
	if bodyExpr != nil {
		fmt.Fprintf(&pb, "return nRet(ev, %s, %q, %q, line)\n", g.expr(bodyExpr, sc), retType, name)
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
		items := make([]string, len(x.Items))
		for i, it := range x.Items {
			items[i] = g.expr(it, sc)
		}
		if len(items) == 0 {
			return "&List{}"
		}
		return "&List{Items: []Value{" + strings.Join(items, ", ") + "}}"
	case *DictLit:
		args := make([]string, 0, len(x.Keys)*2+1)
		args = append(args, strconv.Itoa(x.Line))
		for i := range x.Keys {
			args = append(args, g.expr(x.Keys[i], sc), g.expr(x.Vals[i], sc))
		}
		return "nMakeDict(" + strings.Join(args, ", ") + ")"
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
		var args []string
		for _, a := range x.Args {
			args = append(args, g.expr(a, sc))
		}
		if v, ok := x.Fn.(*Var); ok {
			nativeCheckUnsupported(v.Name, x.Line)
		}
		return fmt.Sprintf("ev.callValue(%s, []Value{%s}, %d)", g.expr(x.Fn, sc), strings.Join(args, ", "), x.Line)
	case *MemberExpr:
		return fmt.Sprintf("ev.getMember(%s, %q, %d)", g.expr(x.Obj, sc), x.Name, x.Line)
	case *NewExpr:
		var args []string
		for _, a := range x.Args {
			args = append(args, g.expr(a, sc))
		}
		return fmt.Sprintf("nNew(ev, %s, %q, []Value{%s}, %d)", sc.envVar, x.Class, strings.Join(args, ", "), x.Line)
	case *LambdaExpr:
		fn := g.funcLiteral("匿名函数", x.Params, x.ReturnType, nil, x.Body, sc.envVar, false, false, "", sc.outer)
		return fmt.Sprintf("func() Value { return &UserFunc{Name: \"匿名函数\", Native: %s} }()", fn)
	}
	nativeErr(0, "原生编译：不认识的表达式 %T", e)
	return "nil"
}

func nativeErr(line int, format string, args ...any) {
	panic(&LSErr{Msg: fmt.Sprintf(format, args...), Line: line})
}
