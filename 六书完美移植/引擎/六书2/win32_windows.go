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
	procMessageBoxW         = win32User32.NewProc("MessageBoxW")
	procGetSystemDirectoryW = win32Kernel32.NewProc("GetSystemDirectoryW")
	procGetCurrentProcessID = win32Kernel32.NewProc("GetCurrentProcessId")
)

func init() {
	builtins["Win32可用"] = func(ev *Evaluator, args []Value) Value {
		argc("Win32可用", args, 0, 0)
		return true
	}
	builtins["Win32消息框"] = bWin32MessageBox
	builtins["Win32系统目录"] = bWin32SystemDir
	builtins["Win32进程号"] = bWin32ProcessID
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
