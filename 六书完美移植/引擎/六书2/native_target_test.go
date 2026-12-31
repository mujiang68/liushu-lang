package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveNativeTargets(t *testing.T) {
	cases := []struct {
		in     string
		goos   string
		goarch string
		ext    string
	}{
		{"windows-x64", "windows", "amd64", ".exe"},
		{"windows-amd64", "windows", "amd64", ".exe"},
		{"windows-arm64", "windows", "arm64", ".exe"},
		{"linux-x64", "linux", "amd64", ""},
		{"linux-arm64", "linux", "arm64", ""},
		{"darwin-arm64", "darwin", "arm64", ""},
	}
	for _, c := range cases {
		got, err := resolveNativeTarget(c.in)
		if err != nil {
			t.Fatalf("resolveNativeTarget(%q) 出错：%v", c.in, err)
		}
		if got.GOOS != c.goos || got.GOARCH != c.goarch || got.Ext != c.ext {
			t.Fatalf("resolveNativeTarget(%q) = %+v，期望 %s/%s 扩展名 %q", c.in, got, c.goos, c.goarch, c.ext)
		}
	}
	if _, err := resolveNativeTarget("plan9-mips"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("未知目标应当报中文错误，得到 %v", err)
	}
}

func TestParseNativeCompileArgs(t *testing.T) {
	opts, err := parseNativeCompileArgs([]string{"--目标", "windows-x64", "你好.ls"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.input != "你好.ls" || opts.target.Name != "windows-x64" || !strings.HasSuffix(opts.output, "你好.exe") {
		t.Fatalf("默认 Windows 输出不正确：%+v", opts)
	}

	opts, err = parseNativeCompileArgs([]string{"你好.ls", "--目标=windows-arm64", "输出.exe"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.target.Name != "windows-arm64" || filepath.Base(opts.output) != "输出.exe" {
		t.Fatalf("显式输出解析不正确：%+v", opts)
	}

	if _, err := parseNativeCompileArgs([]string{"--目标"}); err == nil || !strings.Contains(err.Error(), "缺少目标名") {
		t.Fatalf("缺少目标名应报错，得到 %v", err)
	}
	if _, err := parseNativeCompileArgs([]string{"--目标", "qnx-x64", "程序.ls"}); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("未知目标应报错，得到 %v", err)
	}
	if _, err := parseNativeCompileArgs([]string{"a.ls", "b", "c"}); err == nil || !strings.Contains(err.Error(), "参数太多") {
		t.Fatalf("参数过多应报错，得到 %v", err)
	}
}
