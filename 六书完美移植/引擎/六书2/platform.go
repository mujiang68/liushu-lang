package main

// ============================================================
// 六书 2.11 平台信息内置函数
//
// 系统名称()   → "Windows" / "Linux" / "macOS"（其他系统返回 GOOS 原名）
// 处理器架构() → "x64" / "ARM64" / "x86"（其他架构返回 GOARCH 原名）
// 解释器与 --原生编译 共用本文件。
// ============================================================

import "runtime"

func init() {
	builtins["系统名称"] = bSystemName
	builtins["处理器架构"] = bCPUArch
}

func bSystemName(ev *Evaluator, args []Value) Value {
	argc("系统名称", args, 0, 0)
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	default:
		return runtime.GOOS
	}
}

func bCPUArch(ev *Evaluator, args []Value) Value {
	argc("处理器架构", args, 0, 0)
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "ARM64"
	case "386":
		return "x86"
	default:
		return runtime.GOARCH
	}
}
