package main

// ============================================================
// 六书 2.1 / 2.11 原生编译器（核心语言 AOT → 原生二进制）
//
// 思路：
//   1. 解析 .ls、递归展开「引入」；
//   2. 把语法树翻译成 Go 源码（控制流、循环、函数、类方法都是真正的 Go 代码）；
//   3. 借用六书引擎的运行时（值、标准库、类/对象、枚举），按指定平台目标编译成独立原生二进制；
//   4. 被嵌套函数/匿名函数引用的变量仍走环境表，纯局部变量则直接编译成 Go 局部变量。
// 2.11：支持 --目标 交叉产出 Linux ELF / Windows PE(.exe) / macOS Mach-O，并二次校验产物格式与架构。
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

const nativeUsage = `用法：六书 --原生编译 [--目标 目标] 程序.ls [输出文件]
  把六书程序 AOT 编译成独立原生可执行文件（默认输出到当前目录，文件名同程序名；Windows 目标默认加 .exe）。

  可用 --目标（不写时默认当前平台）：
    linux-x64       Linux x86-64（ELF64）
    linux-arm64     Linux ARM64（ELF64）
    windows-x64     Windows 11 x64（PE32+ .exe）
    windows-arm64   Windows 11 ARM64（PE32+ .exe）
    darwin-x64      macOS x86-64（Mach-O）
    darwin-arm64    macOS Apple Silicon（Mach-O）
  --目标 可写在程序路径前或后，也支持 --目标=windows-x64。
  产物生成后会二次校验文件格式与 CPU 架构，确认与目标一致。

原生编译当前支持：核心语法、函数/匿名函数/默认参数、类与单继承、接口/实现、枚举、
尝试/捕获/抛出/最后、引入（编译期展开）、列表/字典/字符串/数字、常用标准库
（映射/过滤/归约/排序按/摘要/Base64/正则/文件/结构化文本等），并对数值局部变量做 float64 特化。
2.9/2.10/2.11 的线程、锁、通道、原子数、逻辑核心数/自动并发度、系统名称/处理器架构在原生编译中同样支持；
2.12 的固定宽度整数、线性内存/地址、打包结构体、Win32 FFI（Windows 目标）也随原生编译编入产物；
Windows 目标启用 UTF-8 控制台代码页，中文输出不乱码。
暂不支持：图形窗口/三维/鼠标、我的世界联机等运行时内置模块；函数内部定义类/接口；
「尝试/捕获/最后」里跳出外层的「返/跳出/跳过」（请先用变量接住结果，出了尝试块再返回）。
（图形/联机程序请继续用 六书 程序.ls 解释执行。）
`

func runNativeCompile(args []string) int {
	if len(args) == 0 {
		fmt.Print(nativeUsage)
		return 2
	}
	for _, a := range args {
		if a == "-h" || a == "--帮助" || a == "--help" {
			fmt.Print(nativeUsage)
			return 0
		}
	}
	opts, perr := parseNativeCompileArgs(args)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "原生编译参数错误：%v\n", perr)
		return 2
	}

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
		err := nativeCompileFile(opts.input, opts.output, opts.target)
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
	fmt.Printf("原生编译成功（%s）：%s\n", opts.target.Name, opts.output)
	return 0
}

type nativeCompileOptions struct {
	input  string
	output string
	target nativeTarget
}

func parseNativeCompileArgs(args []string) (nativeCompileOptions, error) {
	var opts nativeCompileOptions
	var pos []string
	targetName := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--目标" || a == "-目标" {
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--目标 后面缺少目标名；可用目标：%s", nativeTargetNames())
			}
			targetName = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(a, "--目标=") {
			targetName = strings.TrimPrefix(a, "--目标=")
			if targetName == "" {
				return opts, fmt.Errorf("--目标= 后面缺少目标名；可用目标：%s", nativeTargetNames())
			}
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			return opts, fmt.Errorf("未知选项「%s」；可用目标：%s", a, nativeTargetNames())
		}
		pos = append(pos, a)
	}
	if len(pos) == 0 {
		return opts, fmt.Errorf("缺少六书源文件路径")
	}
	if len(pos) > 2 {
		return opts, fmt.Errorf("参数太多：只接受 程序.ls [输出文件]")
	}
	t, err := resolveNativeTarget(targetName)
	if err != nil {
		return opts, err
	}
	opts.target = t
	opts.input = pos[0]
	if len(pos) == 2 {
		opts.output = pos[1]
	} else {
		base := filepath.Base(opts.input)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		if stem == "" || stem == base {
			stem = base + ".bin"
		}
		opts.output = stem + t.Ext
	}
	opts.output, _ = filepath.Abs(opts.output)
	return opts, nil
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

func nativeCompileFile(input, output string, target nativeTarget) error {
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
	g := &nativeGen{varIDs: map[string]string{}, aotPending: map[string]*nAotModule{}}
	preamble, kept, err := nativePrepareModules(expanded, filepath.Dir(absIn), g)
	if err != nil {
		return err
	}

	g.prepareTyped(kept)
	g.prepareFastClasses(kept)
	g.prepareAotModules(kept)
	topBody := preamble + g.genTop(kept)
	var out bytes.Buffer
	out.WriteString("package main\n\n")
	out.WriteString("import (\n\t\"bufio\"\n\t\"fmt\"\n\t\"math\"\n\t\"os\"\n\t\"strings\"\n)\n\n")
	out.WriteString(nativeRuntime)
	out.WriteString("\n\nfunc nMain(ev *Evaluator, env *Env) {\n\t_, _ = ev, env\n")
	out.WriteString(topBody)
	out.WriteString("}\n\n")
	out.WriteString(g.typedDefs)
	out.WriteString("\nfunc main() {\n\tsetConsoleUTF8()\n\tos.Exit(nRun())\n}\n")

	formatted, ferr := format.Source(out.Bytes())
	if ferr != nil {
		// 出错时把生成代码写到临时文件帮助排查（不展示给用户）
		debugPath := filepath.Join(os.TempDir(), "liushu_native_broken.go")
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
		"ast.go": true, "lexer.go": true, "parser.go": true, "eval.go": true, "eval_data.go": true,
		"value.go": true, "builtins.go": true, "stdlib.go": true, "errors.go": true, "version.go": true,
		"module.go": true, "ext.go": true,
		"typeexpr.go":        true,
		"concurrency.go":     true,
		"platform.go":        true,
		"lowlevel.go":        true,
		"win32_windows.go":   true,
		"win32_other.go":     true,
		"console_other.go":   true,
		"console_windows.go": true,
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
	// 纯核心语言原生编译不依赖 X11/EGL：关闭 cgo；按目标设置 GOOS/GOARCH，
	// 平台控制台文件由 Go 构建约束自动选择（Windows 用 console_windows.go，其余用 console_other.go）。
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target.GOOS, "GOARCH="+target.GOARCH)
	buildOut, berr := cmd.CombinedOutput()
	if berr != nil {
		msg := strings.TrimSpace(string(buildOut))
		if len(msg) > 1200 {
			msg = msg[:1200] + "…"
		}
		return &LSErr{Msg: fmt.Sprintf("原生编译（目标 %s）的 Go 编译器报错：\n%s", target.Name, msg)}
	}
	if st, serr := os.Stat(output); serr != nil || st.Size() == 0 {
		return &LSErr{Msg: fmt.Sprintf("原生编译：Go 编译命令已结束，但没有找到输出文件「%s」（%v；编译器输出：%s）", output, serr, strings.TrimSpace(string(buildOut)))}
	}
	if verr := verifyNativeBinary(output, target); verr != nil {
		return &LSErr{Msg: verr.Error()}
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
func nativePrepareModules(b *Block, baseDir string, g *nativeGen) (string, *Block, error) {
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
		if g != nil && g.aotPending != nil {
			if spec := analyzeAotModule(prog, res.Abs, info.exports); spec != nil {
				g.aotPending[res.Abs] = spec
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
