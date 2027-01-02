package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const helpText = `六书 —— 用中文写程序的语言（附：六书比特 · 用 0 和 1 写的指令体系）

用法：
  六书 --原生3 [--目标 linux-x64] [--转储IR] 程序.ls [输出]  3.0 原生后端：自研 IR 直出 x86-64 机器码 + ELF（不经过 Go 编译器）
  六书 程序.ls          运行一个六书程序
  六书                   进入交互模式
  六书 -e "代码"         直接运行一段代码
  六书 --检查 程序.ls     只做版本检查和语法检查，不运行
  六书 --静态检查 程序.ls  做渐进式静态类型检查（泛型函数/泛型类/可空/推断/跨模块）
  六书 --测试 文件或目录   运行测试文件（目录下全部 .ls），断言失败会报错
  六书 --原生编译 [--目标 目标] 程序.ls [输出]  过渡后端：生成 Go 源码再调用 Go 编译器，产出独立原生可执行文件（支持 Windows 11 .exe）
  六书 程序.lsb          运行比特程序（纯 0/1，见「六书 比特 --帮助」）
  六书 比特 ...          六书比特：0/1 指令体系（运行 / 汇编 / 反汇编）
  六书 --版本            查看语言版本与引擎版本
  六书 --新建库 名字      在当前目录创建一个新库目录（六书包.json + 主.ls + 测试.ls）
  六书 --库路径          打印模块搜索路径及各目录是否存在
  六书 --帮助            显示这份帮助

模块语法（2.5）：引入 "路径" 为 别名；自 "路径" 引入 甲, 乙；导出 甲, 乙；模块 名字

六书 2.6 新特性：英文关键字别名（if/else/for/function/let 等）、增强赋值（+= -= *= /= %= //= **=）、
列表/字典推导式、更智能的报错建议；详见《六书2.6_新特性手册.md》。
包管理（2.6）：六书 --打包 库目录 [输出.lsu]；--安装 包.lsu [目标目录]；--包列表；--移除 包名；--依赖检查 [库目录]

六书 2.7 新特性：原生编译性能优化（默认开启，无需改代码）——
  · 整数/二进制小数计数循环特化：满足精确性守卫时生成 int64 闭式求和或 4 路展开循环，否则自动回退原 float64 循环；
  · 纯数值函数直调：顶层纯数值函数（递归/算术/条件）额外生成强类型 Go 函数，调用不再走 Value 装箱。
  详见《六书2.7_性能优化手册.md》与《六书2.7_性能对比报告.md》。

六书 2.8 新特性：综合速度冲刺（默认开启，无需改代码，旧语法全部兼容）——
  · 对象/接口方法调用：数值类对象字段布局改为固定槽位（不装箱、不查 map），构造与方法生成原生 Go 直调，调用点带类检查守卫（接口/多态调用同样命中），条件不符自动回退通用路径；
  · 列表/字典集合快路径：纯数值列表/字典使用专用连续存储与内联遍历、下标读写、追加快路径，混入非数字或通用读取时自动物化回原结构；
  · 模块原生 AOT：只含模块声明/导出/纯数值函数的静态模块编译成原生 Go 函数，顶层「别名.函数(数字…)」直调（模块加载/导出校验/动态引入语义不变）；
  · 数值累加器推导扩展：「累计 = 累计 + 对象.方法(号) / 模块.函数(号)」 等可判定为原生 float64 累加。
  详见《六书2.8_性能优化手册.md》与《六书2.8_性能对比报告.md》。

六书 2.9 新特性：底层多线程与并发（解释器与 --原生编译 都支持）——
  · 线程：启动线程(函数, 参数...)、等待线程(线程)、等待全部线程()、线程是否结束(线程)、线程编号(线程)；真实并发执行，共享全局变量与堆，独立调用栈，线程返回值/错误可传回；
  · 锁：新建锁() / 新建读写锁() / 加锁 / 解锁 / 尝试加锁 / 加读锁 / 解读锁 / 尝试加读锁；
  · 通道：新建通道(容量) / 通道发送 / 通道接收 / 尝试发送通道 / 尝试接收通道 / 关闭通道 / 通道已关闭 / 通道长度 / 通道容量（支持无缓冲 rendezvous 和有缓冲阻塞）；
  · 原子数：新建原子(初值) / 原子读 / 原子写 / 原子加 / 原子比较交换（按 float64 位模式 CAS）；
  · 并发控制：并发度() / 设置并发度(数) 控制并行 OS 线程数；主程序结束自动等待全部线程并传播线程错误。
  详见《六书2.9_新特性手册.md》与《六书2.9_多线程测试.ls》。

六书 2.10 新特性：逻辑核可扩展调度（解释器与 --原生编译 都支持）——
  · 不设固定线程池上限：1 个六书线程由 Go 调度器映射到可用逻辑核；并发度可设到 16 / 128 / 1024+（上限 max(1024, 逻辑核心数×2)）；
  · 新增 逻辑核心数()（操作系统可见逻辑 CPU 数）、自动并发度()（恢复为逻辑核心数，返回旧值）；
  · 线程注册表 64 分片，1024+ 线程并发启动/等待不抢同一把锁；解释器与原生仍共用 concurrency.go。
  详见《六书2.10_逻辑核扩展手册.md》与《六书2.10_逻辑核扩展测试.ls》。

六书 2.11 新特性：跨平台原生编译（Windows 11 / Linux / macOS）——
  · 六书 --原生编译 [--目标 目标] 程序.ls [输出]：支持 linux-x64、linux-arm64、windows-x64、windows-arm64、darwin-x64、darwin-arm64；
  · 同一份纯中文源码可直接产出 Windows 11 x64/ARM64 的 PE32+ .exe，默认自动加 .exe 后缀；产物二次校验格式与 CPU 架构；
  · Windows 可执行文件启用 UTF-8 控制台代码页；新增 系统名称() / 处理器架构()（解释器与原生一致）；
  · 原生产物不依赖 Go/VC++ 运行库，核心运行时与 2.1–2.10 功能保持一致；说明见《六书2.11_跨平台原生手册.md》。

六书 2.12 新特性：底层能力（固定宽度整数 / 线性内存与地址 / 打包结构体 / Win32 FFI）——
  · 整数8/16/32/64、无符号8/16/32/64 提供二补码回绕与固定位宽语义；
  · 内存重置/内存分配/地址加（指针加）、内存读写 8/16/32/64 与浮点32/64、内存写文/内存读文；
  · 结构大小/结构偏移/结构写/结构读：紧凑打包小端结构体布局（如 "整数32,整数32,浮点64"）；
  · Win32可用()/Win32消息框()/Win32系统目录()/Win32进程号()：Windows 目标直接调用系统 DLL，其他平台给出可捕获中文错误；
  · 解释器与 --原生编译 共用 lowlevel.go / win32_*.go；说明见《六书2.12_底层能力手册.md》。

六书 2.16 新特性：静态类型系统第二阶段（类型表达式 / 可空 / 返回值推断 / 跨模块）——
  · 类型标注支持 列<T>、典<K, V>、可空<T>（可嵌套），运行时对函数参数/返回值递归校验；
  · 非空(值) / 非空(值, 默认值)：可空类型收窄与默认值，运行时空值给中文错误；
  · --静态检查 自动推断未标注函数的返回值类型（含递归/互相递归），并检查内置函数签名；
  · --静态检查 递归检查引入的模块，支持别名模块成员、选择性引入与旧式引入；
  · 说明见《六书2.16_类型系统进阶手册.md》。

六书 2.17 新特性：静态类型第三阶段（用户自定义泛型函数 / 泛型类）——
  · 泛型函数：法 名字<T, U>(参数: 类型) -> 返回类型，调用时从实参推断类型参数；
  · 泛型类：类 名字<T>（属性可写「属性 值: T」），新建可用 新建 盒子<整数32>(...) 或省略由构造参数/期望类型推断；
  · 类型参数运行时擦除，静态检查按实参替换字段/方法/返回值类型；说明见《六书2.17_泛型手册.md》。

六书 3.0 原生后端（第一阶段）——
  · 六书 --原生3 [--目标 linux-x64] [--转储IR] 程序.ls [输出]：不经过 Go 编译器，自研 IR v1 直接生成
    x86-64 机器码并封装为 Linux ELF64 可执行文件（无外部汇编器/链接器/Go 运行时/libc，仅 Linux 系统调用）；
  · 第一阶段支持：整数/真假/文字/空、同类型列表（列<整数>/列<文>/列<真假>）、文字拼接/比较/长度/转换/下标/
    字符编码/包含/查找/反转/切片、位运算 & | ^ << >> ~、排序(整数/文字列表)、同类型列表 ==/!=、列表下标与遍历、
    变量/常量、若/否则若/否则、当、遍历区间（正负与动态步长）、跳出/跳过、顶层函数/递归（最多 6 参数）、
    全局变量、说 与文字插值、21 个内置函数、中文运行时错误；可 --转储IR；
  · 暂不支持：小数/SSE、位运算、字典/嵌套列表/类/异常/模块/泛型/并发/图形、输入等其余内置函数；编译器自身目前仍是 Go 引导实现（未自举）；
  · 说明见《六书3.0_自研后端手册.md》与《六书3.0_进展报告.md》。
`

var stdin = bufio.NewReaderSize(os.Stdin, 1<<16)

// readStdinLine 读一行（不带换行符）。第二个返回值：false 表示输入到头了。
func readStdinLine() (string, bool) {
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	return line, true
}

func main() {
	setConsoleUTF8()
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return repl()
	}
	// 2.6 包管理子命令（pkgcmd.go）：命中则直接分派，其余命令原样放行。
	if handled, code := pkgIntercept(args); handled {
		return code
	}
	switch args[0] {
	case "-v", "--version", "--版本", "版本":
		fmt.Printf("六书 %s ｜ 引擎 %s ｜ 比特格式 %d\n", LangVersion, EngineVersion, bitFormatVersion)
		return 0
	case "-h", "--help", "--帮助", "帮助":
		fmt.Print(helpText)
		return 0
	case "-e":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, `用法：六书 -e "代码"`)
			return 2
		}
		wd, _ := os.Getwd()
		ev := NewEvaluator(wd)
		if execSource(ev, args[1], false) {
			return 0
		}
		return 1
	case "--检查", "检查":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：六书 --检查 程序.ls")
			return 2
		}
		return checkFile(args[1])
	case "--静态检查", "静态检查":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：六书 --静态检查 程序.ls")
			return 2
		}
		return staticCheckFile(args[1])
	case "--测试", "测试":
		return runTests(args[1:])
	case "--原生编译", "原生编译":
		return runNativeCompile(args[1:])
	case "--原生3", "原生3", "--自研编译", "自研编译":
		return runNative3(args[1:])
	case "--新建库", "新建库":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：六书 --新建库 名字")
			return 2
		}
		return cmdNewLibrary(args[1])
	case "--库路径", "库路径":
		return cmdLibraryPaths()
	case "比特", "比特机", "fyb":
		return runBitCLI(args[1:])
	}
	return runFile(args[0])
}

func runFile(path string) int {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".lsb", ".lsa":
		return runBitFile(path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到文件「%s」\n", path)
		return 2
	}
	abs, _ := filepath.Abs(path)
	ev := NewEvaluator(filepath.Dir(abs))
	if execSource(ev, string(data), false) {
		return 0
	}
	return 1
}

// checkFile 只做版本判定 + 语法检查，不执行。
func checkFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到文件「%s」\n", path)
		return 2
	}
	src := string(data)

	h := parseHeader(src)
	if !h.Has {
		fmt.Printf("版本检查：文件没有写版本头，按「六书 %s」处理 —— 通过。\n", LangVersion)
	} else if e := checkHeader(h); e != nil {
		fmt.Fprintln(os.Stderr, formatErr(e))
		return 1
	} else {
		fmt.Printf("版本检查：程序声明「六书 %d.%d」，引擎 %s 可以运行 —— 通过。\n", h.Major, h.Minor, EngineVersion)
	}

	ok := true
	func() {
		defer func() {
			if r := recover(); r != nil {
				ok = false
				if qe, is := r.(*LSErr); is {
					fmt.Fprintln(os.Stderr, formatErr(qe))
				} else {
					fmt.Fprintln(os.Stderr, "六书内部错误：", r)
				}
			}
		}()
		toks := lex(src)
		(&Parser{toks: toks}).parseProgram()
	}()
	if !ok {
		return 1
	}
	fmt.Println("语法检查：通过。")
	return 0
}

// execSource：解析并运行一段源码。echo=true 时（交互模式），单条表达式直接打印结果。
func execSource(ev *Evaluator, src string, echo bool) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if qe, is := r.(*LSErr); is {
				fmt.Fprintln(os.Stderr, formatErr(qe))
			} else if th, is := r.(*Thrown); is {
				fmt.Fprintf(os.Stderr, "六书错误（第 %d 行）：未捕获的抛出：%s\n", th.Line, toText(th.Val, true))
			} else {
				fmt.Fprintln(os.Stderr, "六书内部错误：", r)
			}
			ok = false
		}
	}()

	h := parseHeader(src)
	if e := checkHeader(h); e != nil {
		panic(e)
	}
	toks := lex(src)
	prog := (&Parser{toks: toks}).parseProgram()

	if echo && len(prog.Stmts) == 1 {
		if es, is := prog.Stmts[0].(*ExprStmt); is {
			v := ev.eval(es.X, ev.globals)
			if v != nil {
				lsPrintln(toText(v, false))
			}
			ev.waitAllThreads()
			return true
		}
	}

	sig := ev.execBlock(prog, ev.globals)
	if sig != nil {
		switch sig.kind {
		case sigBreak:
			fmt.Fprintln(os.Stderr, "六书错误：「跳出」只能写在循环里面")
		case sigContinue:
			fmt.Fprintln(os.Stderr, "六书错误：「跳过」只能写在循环里面")
		case sigReturn:
			fmt.Fprintln(os.Stderr, "六书错误：「返」只能写在法（函数）里面")
		}
		return false
	}
	ev.waitAllThreads()
	return true
}

// cmdNewLibrary 在当前目录脚手架一个新库目录。
func cmdNewLibrary(name string) int {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		fmt.Fprintln(os.Stderr, "用法：六书 --新建库 名字（名字不能为空）")
		return 2
	}
	if strings.ContainsAny(name, `/\:`) {
		fmt.Fprintln(os.Stderr, "库名字里不能包含路径分隔符 / \\ :")
		return 2
	}
	cwd, _ := os.Getwd()
	dir := filepath.Join(cwd, name)
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			fmt.Fprintf(os.Stderr, "已存在同名文件：%s\n", dir)
			return 1
		}
		fmt.Fprintf(os.Stderr, "目录已存在：%s\n", dir)
		return 1
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "创建目录失败：%v\n", err)
		return 1
	}

	manifest := fmt.Sprintf(`{"名称":%q,"版本":"0.1.0","入口":"主.ls","说明":"","六书":"2.6"}`+"\n", name)
	mainLs := fmt.Sprintf("#六书 2.6\n模块 %s\n法 打招呼(名字 = \"世界\") -> 文：返 \"你好，\" + 名字\n导出 打招呼\n", name)
	testLs := fmt.Sprintf("#六书 2.6\n引入 \"主.ls\" 为 库\n断言等于(库.打招呼(\"六书\"), \"你好，六书\")\n说 \"测试通过\"\n")

	files := map[string]string{
		"六书包.json": manifest,
		"主.ls":     mainLs,
		"测试.ls":    testLs,
	}
	for fname, content := range files {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "写文件失败：%s\n", err)
			return 1
		}
	}

	fmt.Printf("已创建库「%s」：\n", name)
	for fname := range files {
		fmt.Printf("  %s\n", filepath.Join(dir, fname))
	}
	fmt.Println("下一步：")
	fmt.Printf("  在程序里用 引入 \"%s\" 为 库  引入；运行 六书 %s/测试.ls 跑测试。\n", name, dir)
	return 0
}

// cmdLibraryPaths 打印模块搜索路径及各目录是否存在。
func cmdLibraryPaths() int {
	cwd, _ := os.Getwd()
	type labeled struct {
		label string
		path  string
	}
	var list []labeled
	list = append(list, labeled{"当前目录", cwd})
	if env := os.Getenv("六书路径"); env != "" {
		for _, seg := range filepath.SplitList(env) {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			if !filepath.IsAbs(seg) {
				seg = filepath.Join(cwd, seg)
			}
			list = append(list, labeled{"六书路径 环境变量", seg})
		}
	}
	list = append(list, labeled{"六书库", filepath.Join(cwd, "六书库")})
	list = append(list, labeled{"标准库（当前目录）", filepath.Join(cwd, "标准库")})
	if exe, err := os.Executable(); err == nil {
		list = append(list, labeled{"标准库（可执行文件旁）", filepath.Join(filepath.Dir(exe), "..", "标准库")})
	}

	fmt.Println("模块搜索路径（按顺序）：")
	for _, item := range list {
		info, err := os.Stat(item.path)
		exists := err == nil && info.IsDir()
		mark := "不存在"
		if exists {
			mark = "存在"
		}
		fmt.Printf("  [%s] %s：%s\n", item.label, item.path, mark)
	}
	return 0
}

func repl() int {
	wd, _ := os.Getwd()
	ev := NewEvaluator(wd)
	fmt.Printf("六书 %s（引擎 %s）—— 用中文写程序\n", LangVersion, EngineVersion)
	fmt.Println("直接输入代码回车运行；以「：」结尾的代码块，空一行执行。输入「离开」退出。")
	fmt.Println()

	var buf []string
	for {
		prompt := "六书> "
		if len(buf) > 0 {
			prompt = "   ...  "
		}
		fmt.Print(prompt)
		line, ok := readStdinLine()
		if !ok {
			fmt.Println()
			break
		}
		if len(buf) == 0 {
			s := strings.TrimSpace(line)
			if s == "" {
				continue
			}
			if s == "离开" || s == "退出" || s == "exit" || s == "quit" {
				break
			}
			if strings.HasSuffix(s, "：") || strings.HasSuffix(s, ":") {
				buf = append(buf, line)
				continue
			}
			execSource(ev, line, true)
		} else {
			if strings.TrimSpace(line) == "" {
				src := strings.Join(buf, "\n")
				buf = nil
				execSource(ev, src, true)
			} else {
				buf = append(buf, line)
			}
		}
	}
	return 0
}
