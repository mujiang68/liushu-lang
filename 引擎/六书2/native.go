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

原生编译当前支持：核心语法、函数/匿名函数/默认参数、类与单继承、接口/实现、枚举、
尝试/捕获/抛出/最后、引入（编译期展开）、列表/字典/字符串/数字、常用标准库
（映射/过滤/归约/排序按/摘要/Base64/正则/文件/结构化文本等），并对数值局部变量做 float64 特化。
暂不支持：图形窗口/三维/鼠标、我的世界联机等运行时内置模块；函数内部定义类/接口；
「尝试/捕获/最后」里跳出外层的「返/跳出/跳过」（请先用变量接住结果，出了尝试块再返回）。
（图形/联机程序请继续用 六书 程序.ls 解释执行。）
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
	preamble, kept, err := nativePrepareModules(expanded, filepath.Dir(absIn))
	if err != nil {
		return err
	}

	g := &nativeGen{varIDs: map[string]string{}}
	topBody := preamble + g.genTop(kept)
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
	if os.Getenv("LIUSHU_NATIVE_KEEP") == "" {
		defer os.RemoveAll(tmp)
	}
	// 原生编译只带“核心运行时 + 纯计算标准库”源码，不带解释器 CLI、OpenGL/三维、我的世界联机模块，
	// 这样产出的是干净的原生核心程序，也不会把 MC/图形代码和资源打进二进制。
	nativeKeep := map[string]bool{
		"ast.go": true, "lexer.go": true, "parser.go": true, "eval.go": true,
		"value.go": true, "builtins.go": true, "stdlib.go": true, "errors.go": true, "version.go": true,
		"module.go": true, "ext.go": true,
		"console_other.go": true,
	}
	entries, err := os.ReadDir(engineDir)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || !nativeKeep[name] {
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
		// 2.5 模块引入（命名空间 / 选择性）留给 nativePrepareModules 处理，这里不做文本展开
		if imp.Alias != "" || imp.Self {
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

// ============================================================
// 2.5 模块系统：编译期解析模块、生成前导加载代码
//
// 策略：编译期递归解析每个模块（按绝对路径去重、检测循环引入、
// 核对导出名），生成在 nMain 开头通过内嵌求值器 ev.loadModule 加载模块的代码；
// 模块体与解释器一样在独立环境里只执行一次、共享同一命名空间对象。
// 导入者里的 别名.成员 走 ev.getMember（运行时已支持 *Module），
// 选择性引入的名字在环境表里绑定到模块导出项。
// ============================================================

type nModInfo struct {
	abs     string
	name    string
	exports map[string]bool
}

// nativePrepareModules 编译期递归解析模块引入（去重、循环检测、导出核对），
// 并把每个模块入口的绝对路径填到 ImportStmt.Resolved，供代码生成在语句处内联加载。
// 同时把这些模块（以及它们内部引入的模块/旧式引入文件）的源码收集进 preamble，
// 生成到 nMain 开头填进内嵌表 —— 原生产物运行时不依赖磁盘上的 .ls 文件。
// 不在此 hoist 模块：尝试/捕获块内的引入要按原位置执行，失败也要能被接住。
func nativePrepareModules(b *Block, baseDir string) (string, *Block, error) {
	embeddedSrc := map[string]string{}
	embeddedByAbs := map[string]resolvedModule{}
	embeddedResolved := map[string]resolvedModule{}
	infoByAbs := map[string]*nModInfo{}

	var collectModule func(path, dir string) *nModInfo
	var walkImportsBlock func(bb *Block, dir string)
	var walkImportsStmt func(st Stmt, dir string)
	walkImportsBlock = func(bb *Block, dir string) {
		if bb == nil {
			return
		}
		for _, st := range bb.Stmts {
			walkImportsStmt(st, dir)
		}
	}
	walkImportsStmt = func(st Stmt, dir string) {
		switch x := st.(type) {
		case *ImportStmt:
			// 模块内部的所有引入（模块式 + 旧式）都要递归内嵌，路径按该模块所在目录解析
			collectModule(x.Path, dir)
		case *IfStmt:
			for _, arm := range x.Arms {
				walkImportsBlock(arm.Body, dir)
			}
			walkImportsBlock(x.Else, dir)
		case *WhileStmt:
			walkImportsBlock(x.Body, dir)
		case *ForInStmt:
			walkImportsBlock(x.Body, dir)
		case *ForRangeStmt:
			walkImportsBlock(x.Body, dir)
		case *TryStmt:
			walkImportsBlock(x.Try, dir)
			walkImportsBlock(x.Catch, dir)
			walkImportsBlock(x.Finally, dir)
		case *MatchStmt:
			for _, mc := range x.Cases {
				walkImportsBlock(mc.Body, dir)
			}
			walkImportsBlock(x.Default, dir)
		case *FuncDefStmt:
			walkImportsBlock(x.Body, dir)
		case *ClassDefStmt:
			for _, m := range x.Methods {
				walkImportsBlock(m.Body, dir)
			}
		case *Block:
			walkImportsBlock(x, dir)
		}
	}

	collectModule = func(path, dir string) *nModInfo {
		res, lerr := resolveModulePath(path, dir)
		if lerr != nil {
			return &nModInfo{abs: path, name: path, exports: map[string]bool{}}
		}
		embeddedResolved[dir+"\x00"+path] = res
		embeddedByAbs[res.Abs] = res
		if info, ok := infoByAbs[res.Abs]; ok {
			return info
		}
		info := &nModInfo{abs: res.Abs, name: res.PkgName, exports: map[string]bool{}}
		infoByAbs[res.Abs] = info
		data, rerr := readModuleSource(res.Abs)
		if rerr != nil {
			return info
		}
		src := string(data)
		embeddedSrc[res.Abs] = src
		if e := checkHeader(parseHeader(src)); e != nil {
			return info
		}
		prog := (&Parser{toks: lex(src)}).parseProgram()
		// 递归内嵌模块内部用到的模块/旧式引入（解析失败留给运行期按原语义报错）
		walkImportsBlock(prog, filepath.Dir(res.Abs))

		explicit := moduleExportList(prog)
		if len(explicit) > 0 {
			// 显式导出里是否有未定义名字，留到运行期 ev.loadModule 报错（可能在 尝试 块内）
			for _, n := range explicit {
				info.exports[n] = true
			}
		} else {
			for _, n := range moduleTopNames(prog) {
				if !strings.HasPrefix(n, "_") {
					info.exports[n] = true
				}
			}
		}
		return info
	}

	var walkBlock func(*Block) error
	walkStmt := func(st Stmt) error {
		switch x := st.(type) {
		case *ImportStmt:
			if x.Alias == "" && !x.Self {
				return nil // 旧式引入已在 nativeExpandImports 展开
			}
			m := collectModule(x.Path, baseDir)
			x.Resolved = m.abs
			x.ResolvedName = m.name
		case *IfStmt:
			for _, arm := range x.Arms {
				if err := walkBlock(arm.Body); err != nil {
					return err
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
			if err := walkBlock(x.Try); err != nil {
				return err
			}
			if err := walkBlock(x.Catch); err != nil {
				return err
			}
			return walkBlock(x.Finally)
		case *MatchStmt:
			for _, mc := range x.Cases {
				if err := walkBlock(mc.Body); err != nil {
					return err
				}
			}
			return walkBlock(x.Default)
		case *FuncDefStmt:
			return walkBlock(x.Body)
		case *ClassDefStmt:
			for _, m := range x.Methods {
				if err := walkBlock(m.Body); err != nil {
					return err
				}
			}
		case *Block:
			return walkBlock(x)
		}
		return nil
	}
	walkBlock = func(bb *Block) error {
		if bb == nil {
			return nil
		}
		for _, st := range bb.Stmts {
			if err := walkStmt(st); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walkBlock(b); err != nil {
		return "", nil, err
	}

	// 把内嵌表生成到 nMain 开头（键排序保证生成结果稳定）
	var pre strings.Builder
	sortedKeys := func(m map[string]bool) []string {
		ks := make([]string, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		return ks
	}
	{
		m := map[string]bool{}
		for k := range embeddedSrc {
			m[k] = true
		}
		for _, abs := range sortedKeys(m) {
			fmt.Fprintf(&pre, "embeddedModuleSrc[%s] = %s\n", strconv.Quote(abs), strconv.Quote(embeddedSrc[abs]))
		}
	}
	{
		m := map[string]bool{}
		for k := range embeddedByAbs {
			m[k] = true
		}
		for _, abs := range sortedKeys(m) {
			r := embeddedByAbs[abs]
			fmt.Fprintf(&pre, "embeddedModuleByAbs[%s] = resolvedModule{Abs: %s, PkgName: %s}\n",
				strconv.Quote(abs), strconv.Quote(r.Abs), strconv.Quote(r.PkgName))
		}
	}
	{
		m := map[string]bool{}
		for k := range embeddedResolved {
			m[k] = true
		}
		for _, key := range sortedKeys(m) {
			r := embeddedResolved[key]
			fmt.Fprintf(&pre, "embeddedModuleResolved[%s] = resolvedModule{Abs: %s, PkgName: %s}\n",
				strconv.Quote(key), strconv.Quote(r.Abs), strconv.Quote(r.PkgName))
		}
	}
	return pre.String(), b, nil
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
			if x.Alias != "" || x.Self {
				return nil // 2.5 模块引入允许出现在尝试等块内（运行时按位置加载）
			}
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

func nDefineInterface(env *Env, name string, methods []InterfaceMethod, line int) {
	seen := map[string]bool{}
	for _, m := range methods {
		if seen[m.Name] {
			errf(line, "接口「%s」里重复声明了方法「%s」", name, m.Name)
		}
		seen[m.Name] = true
	}
	env.define(name, &Interface{Name: name, Methods: methods})
}

func nDefineClass(env *Env, name, parentName string, implements []string, fields []nFieldDef, methods []nMethodDef, line int) *Class {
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
	var eff []*Interface
	if parent != nil {
		eff = append(eff, parent.Interfaces...)
	}
	for _, iname := range implements {
		iv := env.get(iname, line)
		iface, ok := iv.(*Interface)
		if !ok {
			errf(line, "「实现」后面必须是已经定义的接口名，「%s」不是接口", iname)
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
				errf(line, "类「%s」声明实现接口「%s」，但缺少方法「%s」", name, iface.Name, sig.Name)
			}
			req, total := 0, len(m.Params)
			for _, mp := range m.Params {
				if mp.Default == nil {
					req++
				}
			}
			want := len(sig.Params)
			if want < req || want > total {
				errf(line, "类「%s」的方法「%s」与接口「%s」的参数个数不符：接口要求 %d 个参数，方法接受 %d 到 %d 个", name, sig.Name, iface.Name, want, req, total)
			}
			for i := 0; i < want; i++ {
				stType, mtType := sig.Params[i].Type, m.Params[i].Type
				if stType != "" && mtType != "" && stType != mtType {
					errf(line, "类「%s」的方法「%s」第 %d 个参数类型「%s」与接口「%s」要求的「%s」不一致", name, sig.Name, i+1, mtType, iface.Name, stType)
				}
			}
			if sig.ReturnType != "" && m.ReturnType != "" && sig.ReturnType != m.ReturnType {
				errf(line, "类「%s」的方法「%s」返回类型「%s」与接口「%s」要求的「%s」不一致", name, sig.Name, m.ReturnType, iface.Name, sig.ReturnType)
			}
		}
	}
	cls.Interfaces = eff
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
	if mod, ok := obj.(*Module); ok {
		errf(line, "不能给模块「%s」的成员赋值", mod.Name)
	}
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

var nRunEval *Evaluator // 原生运行时当前求值器（由 nRun 设置，供运算符重载调用方法）

func nAdd(a, b Value, line int) Value {
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload("+", a, b, line); ok {
			return v
		}
	}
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
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload("*", a, b, line); ok {
			return v
		}
	}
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
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload(op, a, b, line); ok {
			return v
		}
	}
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

func nMustNum(v Value, line int) float64 {
	f, ok := asNum(v)
	if !ok {
		errf(line, "这里需要数字，得到的是 %s", toText(v, true))
	}
	return f
}

func nDivNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return a / b
}

func nFloorDivNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return math.Floor(a / b)
}

func nModNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return math.Mod(a, b)
}

func nRet(ev *Evaluator, v Value, retType, name string, line int) Value {
	if retType != "" && !ev.matchesType(v, retType) {
		errf(line, "「%s」声明返回「%s」，实际返回的是「%s」", name, retType, valueTypeName(v))
	}
	return v
}

func nTryCaught(r any, caught *any, has *bool) {
	switch r.(type) {
	case *LSErr, *Thrown:
		*caught = r
		*has = true
	default:
		panic(r)
	}
}

func nCaughtValue(r any) Value {
	switch e := r.(type) {
	case *LSErr:
		return e.Msg
	case *Thrown:
		return e.Val
	}
	return nil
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
	nRunEval = ev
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
func computeNumeric(pure map[string]string, params []Param, body *Block, extras []string, bodyExpr Expr) map[string]bool {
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
	for {
		changed := false
		for n := range cand {
			vi := info[n]
			ok := true
			for _, e := range vi.exprs {
				if !exprIsNumeric(e, cand) {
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
	num := computeNumeric(pure, nil, b, nil, nil)
	sc := &nScope{pure: pure, envVar: "env", isTop: true, localNames: topNames, outer: topNames, num: num}
	var sb strings.Builder
	names := make([]string, 0, len(pure))
	for n := range pure {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := pure[n]
		if num[n] {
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
		label := g.nextTemp("L")
		inner := *sc
		inner.loopLabels = append(append([]string{}, sc.loopLabels...), label)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s%s: for %s {\n", ind, label, g.cond(x.Cond, sc))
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
		return fmt.Sprintf("%s%s.define(%q, &UserFunc{Name: %q, Params: %s, ReturnType: %q, Native: %s})\n", ind, sc.envVar, x.Name, x.Name, nParamsLiteral(x.Params), x.ReturnType, fn)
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
		fn := g.funcLiteral(full, m.Params, m.ReturnType, m.Body, nil, "env", true, x.Parent != "", "owner", sc.outer)
		paramsLit := nParamsLiteral(m.Params)
		fmt.Fprintf(&methods, "%s\t{Name: %q, Line: %d, Build: func(owner *Class) *UserFunc {\n%s\t\tfn := &UserFunc{Name: %q, Params: %s, ReturnType: %q, Native: %s}\n%s\t\tfn.Owner = owner\n%s\t\treturn fn\n%s\t}},\n", ind, m.Name, m.Line, ind, full, paramsLit, m.ReturnType, fn, ind, ind, ind)
	}
	var impls []string
	for _, in := range x.Implements {
		impls = append(impls, strconv.Quote(in))
	}
	return fmt.Sprintf("%snDefineClass(env, %q, %q, []string{%s}, []nFieldDef{\n%s%s}, []nMethodDef{\n%s%s}, %d)\n",
		ind, x.Name, x.Parent, strings.Join(impls, ", "), fields.String(), ind, methods.String(), ind, x.Line)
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
	num := computeNumeric(pure, params, body, extras, bodyExpr)
	// 嵌套函数/匿名函数能看到：外层名字 + 本层自己绑定的名字
	childOuter := unionNames(outerNames, localNames)
	sc := &nScope{pure: pure, envVar: "local", fnName: name, retType: retType, isMethod: isMethod, hasSuper: hasSuper, localNames: localNames, outer: childOuter, num: num}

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
		if p.Type != "" {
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
	case *CallExpr:
		if v, ok := x.Fn.(*Var); ok && nativeNumBuiltins[v.Name] {
			return fmt.Sprintf("nMustNum(%s, %d)", g.expr(x, sc), x.Line), true
		}
	}
	return "", false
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
