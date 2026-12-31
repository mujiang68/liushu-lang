package main

// ============================================================
// 六书 2.11 原生编译跨平台目标
//
// 同一份六书源码可以指定不同目标产出原生二进制：
//   linux-x64 / linux-arm64       → ELF64
//   windows-x64 / windows-arm64   → PE32+（.exe，Windows 11 x64/ARM64）
//   darwin-x64 / darwin-arm64     → Mach-O（macOS）
//
// 产出后会读取二进制头与 Go 构建信息二次校验，确认目标架构确实匹配。
// ============================================================

import (
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"runtime"
	"strings"
)

type nativeTarget struct {
	Name   string
	GOOS   string
	GOARCH string
	Ext    string
	Desc   string
}

var nativeTargetList = []nativeTarget{
	{Name: "linux-x64", GOOS: "linux", GOARCH: "amd64", Ext: "", Desc: "Linux x86-64（ELF64）"},
	{Name: "linux-arm64", GOOS: "linux", GOARCH: "arm64", Ext: "", Desc: "Linux ARM64（ELF64）"},
	{Name: "windows-x64", GOOS: "windows", GOARCH: "amd64", Ext: ".exe", Desc: "Windows 11 x64（PE32+ .exe）"},
	{Name: "windows-arm64", GOOS: "windows", GOARCH: "arm64", Ext: ".exe", Desc: "Windows 11 ARM64（PE32+ .exe）"},
	{Name: "darwin-x64", GOOS: "darwin", GOARCH: "amd64", Ext: "", Desc: "macOS x86-64（Mach-O）"},
	{Name: "darwin-arm64", GOOS: "darwin", GOARCH: "arm64", Ext: "", Desc: "macOS Apple Silicon（Mach-O）"},
}

var nativeTargetAliases = map[string]string{
	"linux-amd64":     "linux-x64",
	"linux-aarch64":   "linux-arm64",
	"windows-amd64":   "windows-x64",
	"win-x64":         "windows-x64",
	"win64":           "windows-x64",
	"windows-aarch64": "windows-arm64",
	"win-arm64":       "windows-arm64",
	"darwin-amd64":    "darwin-x64",
	"macos-x64":       "darwin-x64",
	"macos-arm64":     "darwin-arm64",
	"macos-aarch64":   "darwin-arm64",
}

func nativeTargetNames() string {
	names := make([]string, 0, len(nativeTargetList))
	for _, t := range nativeTargetList {
		names = append(names, t.Name)
	}
	return strings.Join(names, "、")
}

func defaultNativeTarget() (nativeTarget, error) {
	for _, t := range nativeTargetList {
		if t.GOOS == runtime.GOOS && t.GOARCH == runtime.GOARCH {
			return t, nil
		}
	}
	return nativeTarget{}, fmt.Errorf("当前运行平台 %s/%s 不在原生编译目标列表中；请用 --目标 指定，可用目标：%s", runtime.GOOS, runtime.GOARCH, nativeTargetNames())
}

func resolveNativeTarget(name string) (nativeTarget, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return defaultNativeTarget()
	}
	if real, ok := nativeTargetAliases[name]; ok {
		name = real
	}
	for _, t := range nativeTargetList {
		if t.Name == name {
			return t, nil
		}
	}
	return nativeTarget{}, fmt.Errorf("不支持的原生编译目标「%s」；可用目标：%s", name, nativeTargetNames())
}

// verifyNativeBinary 校验编译产物：文件格式、CPU 架构、以及 Go 构建信息里的 GOOS/GOARCH。
func verifyNativeBinary(path string, t nativeTarget) error {
	bi, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("原生编译产物校验失败：读取构建信息出错：%v", err)
	}
	gotOS, gotArch := "", ""
	for _, s := range bi.Settings {
		switch s.Key {
		case "GOOS":
			gotOS = s.Value
		case "GOARCH":
			gotArch = s.Value
		}
	}
	if gotOS != t.GOOS || gotArch != t.GOARCH {
		return fmt.Errorf("原生编译产物校验失败：期望目标 %s（%s/%s），实际构建信息是 %s/%s", t.Name, t.GOOS, t.GOARCH, gotOS, gotArch)
	}

	switch t.GOOS {
	case "windows":
		f, err := pe.Open(path)
		if err != nil {
			return fmt.Errorf("原生编译产物校验失败：不是合法的 Windows PE 文件：%v", err)
		}
		defer f.Close()
		if _, ok := f.OptionalHeader.(*pe.OptionalHeader64); !ok {
			return fmt.Errorf("原生编译产物校验失败：Windows 目标应为 PE32+（64 位），实际不是")
		}
		want := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
		if t.GOARCH == "arm64" {
			want = pe.IMAGE_FILE_MACHINE_ARM64
		}
		if f.FileHeader.Machine != want {
			return fmt.Errorf("原生编译产物校验失败：Windows PE 架构不匹配（期望机器码 0x%x，实际 0x%x）", want, f.FileHeader.Machine)
		}
	case "linux":
		f, err := elf.Open(path)
		if err != nil {
			return fmt.Errorf("原生编译产物校验失败：不是合法的 Linux ELF 文件：%v", err)
		}
		defer f.Close()
		if f.Class != elf.ELFCLASS64 {
			return fmt.Errorf("原生编译产物校验失败：Linux 目标应为 64 位 ELF")
		}
		want := elf.EM_X86_64
		if t.GOARCH == "arm64" {
			want = elf.EM_AARCH64
		}
		if f.Machine != want {
			return fmt.Errorf("原生编译产物校验失败：Linux ELF 架构不匹配（期望 %v，实际 %v）", want, f.Machine)
		}
	case "darwin":
		f, err := macho.Open(path)
		if err != nil {
			return fmt.Errorf("原生编译产物校验失败：不是合法的 macOS Mach-O 文件：%v", err)
		}
		defer f.Close()
		want := macho.CpuAmd64
		if t.GOARCH == "arm64" {
			want = macho.CpuArm64
		}
		if f.Cpu != want {
			return fmt.Errorf("原生编译产物校验失败：macOS Mach-O 架构不匹配（期望 %v，实际 %v）", want, f.Cpu)
		}
	}
	return nil
}
