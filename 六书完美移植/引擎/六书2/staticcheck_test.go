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

func TestStaticCheckerSecondStageFeatures(t *testing.T) {
	src := `#六书 2.16
法 可能数(旗: 真假)：
    如果 旗：
        返 整数32(5)
    返 空

法 取或(值: 可空<整数32>, 默认: 整数32) -> 整数32：
    返 非空(值, 默认)

法 收窄(值: 可空<整数32>) -> 整数32：
    如果 值 != 空：
        返 值
    否则：
        返 整数32(0)

法 偶数(数: 数)：
    如果 数 == 0：
        返 真
    返 奇数(数 - 1)

法 奇数(数: 数)：
    如果 数 == 0：
        返 假
    返 偶数(数 - 1)

法 深层(表: 列<典<文, 可空<整数32>>>) -> 数：
    返 长度(表)

设 甲: 可空<整数32> = 可能数(真)
设 乙: 整数32 = 取或(甲, 整数32(9))
设 丙: 整数32 = 收窄(甲)
设 丁: 真假 = 偶数(4)
设 表: 列<典<文, 可空<整数32>>> = [{"甲": 整数32(1), "乙": 空}]
设 戊: 数 = 深层(表)
`
	if iss := staticCheckSource(src); len(iss) != 0 {
		t.Fatalf("2.16 正例期望通过，却报错：%+v", iss)
	}
}

func TestStaticCheckerSecondStageNegatives(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"泛型列表元素", "#六书 2.16\n设 名单: 列<整数32> = [\"坏\"]\n", "第 1 个元素要求是「整数32」"},
		{"泛型字典值", "#六书 2.16\n设 表: 典<文, 整数32> = {\"甲\": \"坏\"}\n", "第 1 个值要求是「整数32」"},
		{"可空赋非空", "#六书 2.16\n法 可能(旗: 真假)：\n    如果 旗：\n        返 1\n    返 空\n设 数: 数 = 可能(真)\n", "可能为空"},
		{"可空算术", "#六书 2.16\n法 加一(值: 可空<数>) -> 数：\n    返 值 + 1\n", "左边可能为空"},
		{"返回值推断不符", "#六书 2.16\n法 取文()：\n    返 \"文\"\n设 数: 数 = 取文()\n", "要求是「数」"},
		{"内置参数类型", "#六书 2.16\n设 根: 数 = 平方根(\"坏\")\n", "调用内置函数「平方根」第 1 个参数"},
		{"非空默认值类型", "#六书 2.16\n法 取数(值: 可空<整数32>) -> 整数32：\n    返 非空(值, \"坏\")\n", "默认值要求是「整数32」"},
		{"泛型参数个数", "#六书 2.16\n设 表: 典<文> = {}\n", "不是已知类型"},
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

func TestTypeExpressionParsing(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"列表<整数32>", "列<整数32>"},
		{"典<文,可空<整数32>>", "典<文,可空<整数32>>"},
		{"列<典<文, 可空<整数32>>>", "列<典<文,可空<整数32>>>"},
		{"正则", "正则"},
	}
	for _, tc := range cases {
		if got := normTypeString(tc.in); got != tc.want {
			t.Errorf("normTypeString(%q)=%q，期望 %q", tc.in, got, tc.want)
		}
	}
	// 实际词法/语法：泛型闭合的「>>>」会被词法器切成「>>」+「>」，解析器必须拆开处理。
	src := "#六书 2.16\n法 f(表: 列<典<文, 可空<整数32>>>) -> 数：\n    返 长度(表)\n法 g(表: 列<整数32>=[]) -> 数：\n    返 长度(表)\n"
	prog := (&Parser{toks: lex(src)}).parseProgram()
	if len(prog.Stmts) != 2 {
		t.Fatalf("嵌套泛型解析后语句数=%d，期望 2", len(prog.Stmts))
	}
}

func TestGenericNullableRuntimeMatching(t *testing.T) {
	ev := &Evaluator{}
	numList := &List{Items: []Value{float64(300), float64(2)}}
	nested := &List{Items: []Value{numList}}
	d := NewDict()
	d.set("甲", float64(300))
	cases := []struct {
		typ string
		val Value
		ok  bool
	}{
		{"列<整数32>", numList, true},
		{"列<整数8>", numList, false},
		{"列<列<整数32>>", nested, true},
		{"列<列<整数8>>", nested, false},
		{"典<文,整数32>", d, true},
		{"典<文,整数8>", d, false},
		{"可空<整数32>", nil, true},
		{"可空<整数32>", float64(7), true},
		{"可空<整数32>", "坏", false},
		{"可空<列<整数32>>", nil, true},
		{"可空<列<整数32>>", numList, true},
		{"可空<列<整数8>>", numList, false},
	}
	for _, tc := range cases {
		if got := ev.matchesType(tc.val, tc.typ); got != tc.ok {
			t.Errorf("matchesType(%v, %q)=%v，期望 %v", tc.val, tc.typ, got, tc.ok)
		}
	}
}

func TestNonNullBuiltinRuntime(t *testing.T) {
	if got := builtins["非空"](nil, []Value{float64(5)}); got != float64(5) {
		t.Fatalf("非空(5)=%v，期望 5", got)
	}
	if got := builtins["非空"](nil, []Value{nil, float64(9)}); got != float64(9) {
		t.Fatalf("非空(空, 9)=%v，期望 9", got)
	}
	func() {
		defer func() {
			r := recover()
			if r == nil {
				t.Fatalf("非空(空) 应该报错")
			}
			msg := ""
			if e, ok := r.(*LSErr); ok {
				msg = e.Msg
			}
			if !strings.Contains(msg, "空值") {
				t.Fatalf("非空(空) 错误信息=%q，期望包含「空值」", msg)
			}
		}()
		builtins["非空"](nil, []Value{nil})
	}()
}

func TestStaticCheckerGenericsFunctionsAndClasses(t *testing.T) {
	src := `#六书 2.17
法 取首<T>(列表: 列<T>) -> T：
    返 列表[0]

法 交换<T, U>(甲: T, 乙: U) -> 列<U>：
    返 [乙]

法 同<T>(甲: T, 乙: T) -> T：
    返 甲

类 盒子<T>：
    属性 值: T
    法 构造(值: T)：
        自我.值 = 值
    法 取() -> T：
        返 自我.值
    法 设值(新值: T)：
        自我.值 = 新值
    法 包装<U>(额外: U) -> 列<U>：
        返 [额外]

法 空包装<T>(值: T) -> 盒子<T>：
    返 新建 盒子<T>(值)

设 列: 列<整数32> = [整数32(1), 整数32(2)]
设 首: 整数32 = 取首(列)
设 文列: 列<文> = 交换(1, "六书")
设 盒: 盒子<整数32> = 新建 盒子(整数32(7))
设 盒2: 盒子<文> = 新建 盒子<文>("字")
设 期望盒: 盒子<数> = 新建 盒子(3.5)
设 推断盒 = 新建 盒子(整数32(13))
设 值: 整数32 = 盒.取()
盒.设值(整数32(9))
设 包装列: 列<文> = 盒.包装("盒")
设 包盒: 盒子<整数32> = 空包装(整数32(11))
设 值13: 整数32 = 推断盒.取()
`
	if iss := staticCheckSource(src); len(iss) != 0 {
		t.Fatalf("2.17 泛型正例期望通过，却报错：%+v", iss)
	}
}

func TestStaticCheckerGenericsNegatives(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"类型参数冲突", "#六书 2.17\n法 同<T>(甲: T, 乙: T) -> T：\n    返 甲\n设 甲: 数 = 同(1, \"文\")\n", "类型参数「T」推断不一致"},
		{"泛型返回不符", "#六书 2.17\n法 坏<T>(甲: T) -> T：\n    返 [甲]\n", "返回值要求是「T」"},
		{"泛型构造参数", "#六书 2.17\n类 盒子<T>：\n    属性 值: T\n    法 构造(值: T)：\n        自我.值 = 值\n设 盒: 盒子<整数32> = 新建 盒子(\"坏\")\n", "构造参数第 1 个参数「值」要求是「整数32」"},
		{"泛型方法参数", "#六书 2.17\n类 盒子<T>：\n    属性 值: T\n    法 构造(值: T)：\n        自我.值 = 值\n    法 设值(新值: T)：\n        自我.值 = 新值\n设 盒: 盒子<整数32> = 新建 盒子(整数32(1))\n盒.设值(\"坏\")\n", "调用方法「盒子.设值」第 1 个参数「新值」要求是「整数32」"},
		{"泛型字段赋值", "#六书 2.17\n类 盒子<T>：\n    属性 值: T\n    法 构造(值: T)：\n        自我.值 = 值\n设 盒: 盒子<整数32> = 新建 盒子(整数32(1))\n盒.值 = \"坏\"\n", "类「盒子」的属性「值」要求是「整数32」"},
		{"泛型类型实参个数", "#六书 2.17\n类 盒子<T>：\n    属性 值: T\n设 盒: 盒子<整数32, 文> = 新建 盒子()\n", "不是已知类型"},
		{"未知类型参数", "#六书 2.17\n法 f(x: T) -> T：\n    返 x\n", "使用了未知类型「T」"},
		{"非泛型类写类型实参", "#六书 2.17\n类 人：\n    属性 名 为 \"甲\"\n设 甲: 人 = 新建 人<数>()\n", "不是泛型类"},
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

func TestGenericASTParsing(t *testing.T) {
	src := `#六书 2.17
法 取首<T, U>(甲: 列<T>, 乙: U) -> T：
    返 甲[0]
类 盒子<T>：
    属性 值: T
    法 构造(值: T)：
        自我.值 = 值
设 盒 = 新建 盒子<列<整数32>>([])
`
	prog := (&Parser{toks: lex(src)}).parseProgram()
	if len(prog.Stmts) != 3 {
		t.Fatalf("语句数=%d，期望 3", len(prog.Stmts))
	}
	fn, ok := prog.Stmts[0].(*FuncDefStmt)
	if !ok || len(fn.TypeParams) != 2 || fn.TypeParams[0] != "T" || fn.TypeParams[1] != "U" {
		t.Fatalf("泛型函数类型参数解析不对：%+v", prog.Stmts[0])
	}
	cls, ok := prog.Stmts[1].(*ClassDefStmt)
	if !ok || len(cls.TypeParams) != 1 || cls.Fields[0].Type != "T" {
		t.Fatalf("泛型类/字段类型解析不对：%+v", prog.Stmts[1])
	}
	as, ok := prog.Stmts[2].(*AssignStmt)
	if !ok {
		t.Fatalf("第 3 条不是赋值语句：%+v", prog.Stmts[2])
	}
	ne, ok := as.Val.(*NewExpr)
	if !ok || len(ne.TypeArgs) != 1 || ne.TypeArgs[0] != "列<整数32>" {
		t.Fatalf("泛型类新建类型实参解析不对：%+v", as.Val)
	}
}

func TestGenericTypeSubstitution(t *testing.T) {
	binds := map[string]string{"T": "整数32", "U": "列<文>"}
	if got := scSubstType("列<T>", binds, []string{"T"}, true); got != "列<整数32>" {
		t.Fatalf("scSubstType 列<T> = %q", got)
	}
	if got := scSubstType("典<T, 可空<U>>", binds, []string{"T", "U"}, true); got != "典<整数32,可空<列<文>>>" {
		t.Fatalf("scSubstType 嵌套 = %q", got)
	}
	if got := scSubstType("T", nil, []string{"T"}, true); got != "任意" {
		t.Fatalf("未绑定类型参数应替换为任意，得到 %q", got)
	}
}

func TestTypeUsesAnyTypeParam(t *testing.T) {
	cases := []struct {
		t    string
		p    []string
		want bool
	}{
		{"T", []string{"T"}, true},
		{"列<T>", []string{"T"}, true},
		{"典<T, 可空<U>>", []string{"U"}, true},
		{"列<整数32>", []string{"T"}, false},
		{"可空<T>", nil, false},
		{"文字", []string{"T"}, false}, // 不能按子串误判
	}
	for _, tc := range cases {
		if got := typeUsesAnyTypeParam(tc.t, tc.p); got != tc.want {
			t.Errorf("typeUsesAnyTypeParam(%q, %v)=%v，期望 %v", tc.t, tc.p, got, tc.want)
		}
	}
}
