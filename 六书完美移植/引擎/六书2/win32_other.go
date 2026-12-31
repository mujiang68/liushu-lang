//go:build !windows

package main

// ============================================================
// 六书 2.12 Win32 FFI（非 Windows 目标占位）
//
// Win32可用() 返回 假；其余 Win32 内置函数给出可被「尝试/捕获」接住的中文错误。
// 这样同一份六书程序在 Linux/macOS 上可以解释/原生运行，也能交叉编译到 Windows。
// ============================================================

import "runtime"

func init() {
	builtins["Win32可用"] = func(ev *Evaluator, args []Value) Value {
		argc("Win32可用", args, 0, 0)
		return false
	}
	builtins["Win32消息框"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32消息框") }
	builtins["Win32系统目录"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32系统目录") }
	builtins["Win32进程号"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32进程号") }
	builtins["Win32临时目录"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32临时目录") }
	builtins["Win32用户名"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32用户名") }
	builtins["Win32计算机名"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32计算机名") }
	builtins["Win32环境变量"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32环境变量") }
	builtins["Win32调用"] = func(ev *Evaluator, args []Value) Value { return win32Unavailable("Win32调用") }
}

func win32Unavailable(name string) Value {
	errf(0, "%s() 只在 Windows 目标可用（当前系统：%s）", name, runtime.GOOS)
	return nil
}
