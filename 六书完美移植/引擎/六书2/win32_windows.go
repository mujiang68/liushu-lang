//go:build windows

package main

// ============================================================
// 六书 2.12 Win32 FFI（Windows 目标）
//
// 直接通过 syscall 调用 user32.dll / kernel32.dll：
//   Win32可用()      → 真
//   Win32消息框(内容[, 标题]) → 弹出原生 MessageBoxW，返回点击结果
//   Win32系统目录()  → GetSystemDirectoryW 返回的系统目录
//   Win32进程号()    → GetCurrentProcessId
// 解释器与 --原生编译 共用本文件；非 Windows 构建由 win32_other.go 提供报错桩。
// ============================================================

import (
	"syscall"
	"unsafe"
)

var (
	win32User32             = syscall.NewLazyDLL("user32.dll")
	win32Kernel32           = syscall.NewLazyDLL("kernel32.dll")
	win32Advapi32           = syscall.NewLazyDLL("advapi32.dll")
	procMessageBoxW         = win32User32.NewProc("MessageBoxW")
	procGetSystemDirectoryW = win32Kernel32.NewProc("GetSystemDirectoryW")
	procGetCurrentProcessID = win32Kernel32.NewProc("GetCurrentProcessId")
	procGetTempPathW        = win32Kernel32.NewProc("GetTempPathW")
	procGetUserNameW        = win32Advapi32.NewProc("GetUserNameW")
	procGetComputerNameW    = win32Kernel32.NewProc("GetComputerNameW")
	procGetEnvironmentVarW  = win32Kernel32.NewProc("GetEnvironmentVariableW")
)

func init() {
	builtins["Win32可用"] = func(ev *Evaluator, args []Value) Value {
		argc("Win32可用", args, 0, 0)
		return true
	}
	builtins["Win32消息框"] = bWin32MessageBox
	builtins["Win32系统目录"] = bWin32SystemDir
	builtins["Win32进程号"] = bWin32ProcessID
	builtins["Win32临时目录"] = bWin32TempDir
	builtins["Win32用户名"] = bWin32UserName
	builtins["Win32计算机名"] = bWin32ComputerName
	builtins["Win32环境变量"] = bWin32EnvVar
	builtins["Win32调用"] = bWin32Call
}

func bWin32MessageBox(ev *Evaluator, args []Value) Value {
	argc("Win32消息框", args, 1, 2)
	text, ok := args[0].(string)
	if !ok {
		text = toText(args[0], false)
	}
	caption := "六书"
	if len(args) == 2 {
		if s, ok := args[1].(string); ok {
			caption = s
		} else {
			caption = toText(args[1], false)
		}
	}
	tp, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		errf(0, "Win32消息框() 的正文包含无法转换的字符")
	}
	cp, err := syscall.UTF16PtrFromString(caption)
	if err != nil {
		errf(0, "Win32消息框() 的标题包含无法转换的字符")
	}
	// MB_OK | MB_ICONINFORMATION | MB_TOPMOST
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(tp)), uintptr(unsafe.Pointer(cp)), uintptr(0x00000040|0x00040000))
	return float64(int(r))
}

func bWin32SystemDir(ev *Evaluator, args []Value) Value {
	argc("Win32系统目录", args, 0, 0)
	var buf [520]uint16
	r, _, _ := procGetSystemDirectoryW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	n := int(r)
	if n <= 0 || n >= len(buf) {
		errf(0, "Win32系统目录() 调用 GetSystemDirectoryW 失败")
	}
	return syscall.UTF16ToString(buf[:n])
}

func bWin32ProcessID(ev *Evaluator, args []Value) Value {
	argc("Win32进程号", args, 0, 0)
	r, _, _ := procGetCurrentProcessID.Call()
	return float64(uint32(r))
}

func bWin32TempDir(ev *Evaluator, args []Value) Value {
	argc("Win32临时目录", args, 0, 0)
	var buf [520]uint16
	r, _, _ := procGetTempPathW.Call(uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	n := int(r)
	if n <= 0 || n >= len(buf) {
		errf(0, "Win32临时目录() 调用 GetTempPathW 失败")
	}
	return syscall.UTF16ToString(buf[:n])
}

func bWin32UserName(ev *Evaluator, args []Value) Value {
	argc("Win32用户名", args, 0, 0)
	var buf [520]uint16
	sz := uint32(len(buf))
	r, _, _ := procGetUserNameW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if r == 0 || sz <= 1 {
		errf(0, "Win32用户名() 调用 GetUserNameW 失败")
	}
	return syscall.UTF16ToString(buf[:sz-1])
}

func bWin32ComputerName(ev *Evaluator, args []Value) Value {
	argc("Win32计算机名", args, 0, 0)
	var buf [520]uint16
	sz := uint32(len(buf))
	r, _, _ := procGetComputerNameW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if r == 0 || sz == 0 || sz >= uint32(len(buf)) {
		errf(0, "Win32计算机名() 调用 GetComputerNameW 失败")
	}
	return syscall.UTF16ToString(buf[:sz])
}

func bWin32EnvVar(ev *Evaluator, args []Value) Value {
	argc("Win32环境变量", args, 1, 1)
	name, ok := args[0].(string)
	if !ok {
		errf(0, "Win32环境变量() 的变量名必须是文字")
	}
	np, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		errf(0, "Win32环境变量() 的变量名包含无法转换的字符")
	}
	var buf [4096]uint16
	r, _, _ := procGetEnvironmentVarW.Call(uintptr(unsafe.Pointer(np)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	n := int(r)
	if n == 0 || n >= len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// Win32调用(库名, 函数名, 参数列表) → 数字
// 支持数字/布尔/文字参数（文字按 UTF-16 传入，适合 *W 系列 API）；返回值按整数位返回。
func bWin32Call(ev *Evaluator, args []Value) Value {
	argc("Win32调用", args, 3, 3)
	dllName, ok := args[0].(string)
	if !ok || dllName == "" {
		errf(0, "Win32调用() 的库名必须是非空文字，如 \"kernel32.dll\"")
	}
	procName, ok := args[1].(string)
	if !ok || procName == "" {
		errf(0, "Win32调用() 的函数名必须是非空文字，如 \"GetTickCount64\"")
	}
	argList, ok := args[2].(*List)
	if !ok {
		errf(0, "Win32调用() 的参数必须是列表")
	}
	dll := syscall.NewLazyDLL(dllName)
	proc := dll.NewProc(procName)
	if err := proc.Find(); err != nil {
		errf(0, "Win32调用() 在 %s 中找不到函数「%s」", dllName, procName)
	}
	callArgs := make([]uintptr, 0, argList.Len())
	keep := make([]*uint16, 0)
	for i := 0; i < argList.Len(); i++ {
		v := argList.Pick(i)
		switch x := v.(type) {
		case float64:
			callArgs = append(callArgs, uintptr(int64(x)))
		case bool:
			if x {
				callArgs = append(callArgs, 1)
			} else {
				callArgs = append(callArgs, 0)
			}
		case string:
			p, err := syscall.UTF16PtrFromString(x)
			if err != nil {
				errf(0, "Win32调用() 第 %d 个文字参数包含无法转换的字符", i+1)
			}
			keep = append(keep, p)
			callArgs = append(callArgs, uintptr(unsafe.Pointer(p)))
		default:
			callArgs = append(callArgs, 0)
		}
	}
	r, _, _ := proc.Call(callArgs...)
	_ = keep
	return float64(uint64(r))
}
