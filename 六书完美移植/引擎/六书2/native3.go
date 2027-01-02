package main

// 六书 3.0 自研原生后端（第一阶段）命令行入口。
//
// 用法：
//   六书 --原生3 [--目标 linux-x64] [--转储IR] 程序.ls [输出]

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type native3Options struct {
	src         string
	out         string
	target      string
	dumpIR      bool
	showVersion bool
}

func parseNative3Args(args []string) (native3Options, error) {
	opt := native3Options{target: "linux-x64"}
	pos := []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--目标" || a == "--target":
			if i+1 >= len(args) {
				return opt, fmt.Errorf("「%s」后面要跟目标名，例如 linux-x64", a)
			}
			i++
			opt.target = args[i]
		case strings.HasPrefix(a, "--目标="):
			opt.target = strings.TrimPrefix(a, "--目标=")
		case strings.HasPrefix(a, "--target="):
			opt.target = strings.TrimPrefix(a, "--target=")
		case a == "--转储IR" || a == "--dump-ir":
			opt.dumpIR = true
		case a == "--版本" || a == "--version":
			opt.showVersion = true
		case a == "--help" || a == "--帮助":
			return opt, fmt.Errorf("用法：六书 --原生3 [--目标 linux-x64] [--转储IR] 程序.ls [输出路径]")
		case strings.HasPrefix(a, "-") && a != "-":
			return opt, fmt.Errorf("不认识的选项「%s」", a)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		if opt.showVersion {
			return opt, nil
		}
		return opt, fmt.Errorf("用法：六书 --原生3 [--目标 linux-x64] [--转储IR] 程序.ls [输出路径]")
	}
	if len(pos) > 2 {
		return opt, fmt.Errorf("参数太多：只需要 程序.ls [输出路径]")
	}
	opt.src = pos[0]
	if len(pos) == 2 {
		opt.out = pos[1]
	}
	return opt, nil
}

func checkHeaderNative3(h Header) *LSErr {
	if !h.Has {
		return nil
	}
	// 3.0 原生后端接受 #六书 3.0（等价于 2.17 兼容语法），也接受 1.x/2.x 合法头。
	if h.Major == 3 && h.Minor <= 0 {
		return nil
	}
	if h.Major == 1 && h.Minor <= 5 {
		return nil
	}
	if h.Major == 2 && h.Minor <= 17 {
		return nil
	}
	return &LSErr{
		Msg:  fmt.Sprintf("3.0 原生后端暂不接受版本头「%s」（当前支持 #六书 3.0 及 1.0–2.17 兼容程序）", h.Raw),
		Line: 1,
	}
}

func runNative3(args []string) int {
	opt, err := parseNative3Args(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 2
	}
	if opt.src == "" && opt.showVersion {
		fmt.Printf("六书 3.0 原生后端（第一阶段）｜IR v1｜目标 linux-x64｜引导引擎 %s\n", EngineVersion)
		return 0
	}
	if opt.target != "linux-x64" && opt.target != "linux-amd64" {
		fmt.Fprintf(os.Stderr, "六书 3.0 原生后端第一阶段只支持 linux-x64 目标，收到「%s」\n", opt.target)
		return 2
	}
	data, err := os.ReadFile(opt.src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到文件「%s」\n", opt.src)
		return 2
	}
	src := string(data)

	mod, lerr := compileNative3Source(src)
	if lerr != nil {
		fmt.Fprintln(os.Stderr, formatErr(lerr))
		return 1
	}
	if opt.dumpIR {
		fmt.Print(mod.Disasm())
	}
	img, err := assembleNative3(mod)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书 3.0 机器码生成失败：%s\n", err.Error())
		return 1
	}
	if !(len(img.Bytes) >= 64 && img.Bytes[0] == 0x7F && img.Bytes[1] == 'E' && img.Bytes[2] == 'L' && img.Bytes[3] == 'F' && img.Bytes[4] == 2 && img.Bytes[5] == 1) {
		fmt.Fprintln(os.Stderr, "六书 3.0 内部错误：生成的 ELF 文件头校验失败")
		return 1
	}
	out := opt.out
	if out == "" {
		base := filepath.Base(opt.src)
		ext := filepath.Ext(base)
		out = strings.TrimSuffix(base, ext)
		if out == "" {
			out = "六书程序"
		}
	}
	if err := os.WriteFile(out, img.Bytes, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "六书 3.0：写输出文件失败（%s）\n", err.Error())
		return 1
	}
	if err := os.Chmod(out, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "六书 3.0：设置可执行权限失败（%s）\n", err.Error())
		return 1
	}
	fmt.Printf("六书 3.0 自研原生编译成功（linux-x64｜IR 指令 %d 条｜代码 %d 字节｜只读数据 %d 字节｜数据 %d 字节）：%s\n",
		img.InstrCount, img.CodeBytes, img.RODataSize, img.DataSize, out)
	return 0
}

func compileNative3Source(src string) (mod *ir3Module, lerr *LSErr) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*LSErr); ok {
				mod = nil
				lerr = e
				return
			}
			panic(r)
		}
	}()
	h := parseHeader(src)
	if e := checkHeaderNative3(h); e != nil {
		return nil, e
	}
	toks := lex(src)
	prog := (&Parser{toks: toks}).parseProgram()
	return compileIR3(prog)
}
