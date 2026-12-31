package main

import (
	"strings"
	"testing"
)

func staticCheckSource(src string) []staticIssue {
	toks := lex(src)
	prog := (&Parser{toks: toks}).parseProgram()
	c := newStaticChecker(prog)
	c.run(prog)
	return c.issues
}

func TestStaticCheckerAcceptsAnnotatedProgram(t *testing.T) {
	src := `#六书 2.15
接口 会叫：
    法 叫声() -> 文
类 动物：
    属性 名字 为 "未知"
    法 构造(名字: 文)：
        自我.名字 = 名字
    法 叫声() -> 文：
        返 自我.名字
类 狗 继承 动物 实现 会叫：
    法 叫声() -> 文：
        返 自我.名字 + "汪"
法 让叫(东西: 会叫) -> 文：
    返 东西.叫声()
设 小: 整数8 = 127
设 回绕: 整数8 = 整数8(300)
设 宽: 整数32 = 小
设 狗1: 狗 = 新建 狗("旺财")
让叫(狗1)
`
	if iss := staticCheckSource(src); len(iss) != 0 {
		t.Fatalf("期望静态检查通过，却报错：%+v", iss)
	}
}

func TestStaticCheckerReportsMismatches(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"变量初始化", "#六书 2.15\n设 甲: 数 = \"文\"\n", "变量「甲」初始化"},
		{"赋值", "#六书 2.15\n设 甲: 数 = 1\n甲 = \"文\"\n", "给变量「甲」赋值"},
		{"函数参数", "#六书 2.15\n法 f(甲: 数) -> 数：\n    返 甲\nf(\"文\")\n", "调用函数「f」第 1 个参数"},
		{"返回值", "#六书 2.15\n法 f() -> 数：\n    返 \"文\"\n", "返回值要求是「数」"},
		{"固定宽度越界", "#六书 2.15\n设 甲: 整数8 = 300\n", "不满足范围 -128～127"},
		{"窄化", "#六书 2.15\n设 甲: 整数16 = 300\n设 乙: 整数8 = 甲\n", "变量「乙」初始化要求是「整数8」"},
		{"常量重赋值", "#六书 2.15\n常量 甲 = 1\n甲 = 2\n", "常量「甲」不能重新赋值"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			iss := staticCheckSource(tc.src)
			if len(iss) == 0 {
				t.Fatalf("期望报错「%s」，但没有问题", tc.want)
			}
			found := false
			for _, is := range iss {
				if strings.Contains(is.Msg, tc.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("期望包含「%s」，实际：%+v", tc.want, iss)
			}
		})
	}
}

func TestFixedWidthTypeAnnotationsRuntime(t *testing.T) {
	cases := []struct {
		typ string
		val float64
		ok  bool
	}{
		{"整数8", 127, true}, {"整数8", 128, false}, {"整数8", -128, true}, {"整数8", -129, false},
		{"无符号8", 0, true}, {"无符号8", 255, true}, {"无符号8", 256, false}, {"无符号8", -1, false},
		{"整数32", 2147483647, true}, {"整数32", 2147483648, false},
		{"无符号64", 18446744073709551615.0, false}, // float64 已舍入到 2^64，按越界处理
		{"整数32", 1.5, false},
	}
	ev := &Evaluator{}
	for _, tc := range cases {
		if got := ev.matchesType(tc.val, tc.typ); got != tc.ok {
			t.Errorf("matchesType(%v, %q)=%v，期望 %v", tc.val, tc.typ, got, tc.ok)
		}
	}
}
