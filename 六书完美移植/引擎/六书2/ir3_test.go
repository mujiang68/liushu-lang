package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func mustCompileNative3(t *testing.T, src string) *ir3ELFImage {
	t.Helper()
	mod, lerr := compileNative3Source(src)
	if lerr != nil {
		t.Fatalf("3.0 编译失败：%+v", lerr)
	}
	img, err := assembleNative3(mod)
	if err != nil {
		t.Fatalf("3.0 机器码生成失败：%v", err)
	}
	return img
}

func runNative3Image(t *testing.T, img *ir3ELFImage) (string, int) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("3.0 机器码运行测试只在 linux/amd64 上执行")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "prog3")
	if err := os.WriteFile(path, img.Bytes, 0o755); err != nil {
		t.Fatalf("写临时 3.0 程序失败：%v", err)
	}
	cmd := exec.Command(path)
	// 在一个空目录里运行，确认产物不依赖任何 .ls / 引擎 / Go。
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/nonexistent"}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("运行 3.0 程序失败：%v", err)
		}
	}
	return out.String(), code
}

func TestNative3CorePrograms(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "算术与打印",
			src:  "#六书 3.0\n说 \"你好\"\n说 1 + 2 * 3\n说 (10 - 3) * 2\n",
			want: "你好\n7\n14\n",
		},
		{
			name: "函数递归全局与循环",
			src: `#六书 3.0
设 全局 = 10
法 相加(甲, 乙):
    返 甲 + 乙
法 阶乘(n):
    若 n <= 1：
        返 1
    返 n * 阶乘(n - 1)
法 加全局(n):
    全局 += n
    返 全局
设 和 = 0
遍历 i 从 1 到 10：
    若 i == 3：
        跳过
    若 i == 8：
        跳出
    和 += i
说 "和=", 和
说 "阶乘6=", 阶乘(6)
说 "相加=", 相加(20, 22)
说 "全局=", 加全局(5), 全局
`,
			want: "和= 25\n阶乘6= 720\n相加= 42\n全局= 15 15\n",
		},
		{
			name: "除余负数与负步长",
			src: `#六书 3.0
说 (0 - 7) // 2, (0 - 7) % 2
说 7 // (0 - 2), 7 % (0 - 2)
说 (0 - 7) // (0 - 2), (0 - 7) % (0 - 2)
遍历 k 从 3 到 1 步 -1：
    说 "倒序 ", k
`,
			want: "-4 -1\n-4 1\n3 -1\n倒序  3\n倒序  2\n倒序  1\n",
		},
		{
			name: "真假文字插值空与六参数",
			src: `#六书 3.0
法 六参(甲, 乙, 丙, 丁, 戊, 己):
    返 甲 + 乙 + 丙 + 丁 + 戊 + 己
法 是偶数(n):
    返 n % 2 == 0
法 问候(名: 文) -> 文:
    返 名
法 说两遍(内容: 文)：
    说 内容
    说 内容
设 名 = "六书"
说 六参(1, 2, 3, 4, 5, 6)
说 是偶数(4), 是偶数(5), 非 0, 非 1, 1 且 5, 0 或 2
说 "插值={名}-{2 < 3}-{是偶数(6)}"
说 空
说 问候("朋友")
说两遍("机器码")
`,
			want: "21\n真 假 真 假 真 真\n插值=六书-真-真\n空\n朋友\n机器码\n机器码\n",
		},
		{
			name: "当循环跳过跳出",
			src: `#六书 3.0
设 甲 = 1
设 轮 = 0
当 甲 <= 5：
    甲 += 1
    若 甲 == 3：
        跳过
    若 甲 == 6：
        跳出
    轮 += 1
说 轮, 甲
`,
			want: "3 6\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img := mustCompileNative3(t, c.src)
			out, code := runNative3Image(t, img)
			if code != 0 {
				t.Fatalf("退出码=%d，期望 0；输出=%q", code, out)
			}
			if out != c.want {
				t.Fatalf("输出不符：\n得到 %q\n期望 %q", out, c.want)
			}
		})
	}
}

func TestNative3ELFHeaderAndNoGoRuntime(t *testing.T) {
	img := mustCompileNative3(t, "#六书 3.0\n说 \"你好\"\n说 40 + 2\n")
	b := img.Bytes
	if len(b) < 64 {
		t.Fatalf("ELF 太短：%d", len(b))
	}
	if !(b[0] == 0x7F && b[1] == 'E' && b[2] == 'L' && b[3] == 'F') {
		t.Fatalf("ELF 魔数错误")
	}
	if b[4] != 2 || b[5] != 1 {
		t.Fatalf("ELF 类别/字节序错误：%d/%d", b[4], b[5])
	}
	// e_type=ET_EXEC, e_machine=EM_X86_64。
	if le16 := uint16(b[16]) | uint16(b[17])<<8; le16 != 2 {
		t.Fatalf("e_type=%d，期望 ET_EXEC=2", le16)
	}
	if m := uint16(b[18]) | uint16(b[19])<<8; m != 0x3E {
		t.Fatalf("e_machine=0x%x，期望 x86-64=0x3e", m)
	}
	if len(b) > 64*1024 {
		t.Fatalf("第一阶段小产物不该超过 64KB，实际 %d 字节", len(b))
	}
	for _, marker := range [][]byte{[]byte("go.buildid"), []byte("runtime.main"), []byte("Go build"), []byte("libc.so")} {
		if bytes.Contains(b, marker) {
			t.Fatalf("3.0 产物里不应出现宿主/Go/libc 标记 %q", marker)
		}
	}
	if img.DataSize != 0 {
		t.Fatalf("本程序没有全局变量，DataSize 应为 0，实际 %d", img.DataSize)
	}
}

func TestNative3IRStructure(t *testing.T) {
	src := `#六书 3.0
设 全局 = 10
法 加倍(甲):
    返 甲 * 2
说 加倍(全局) + 1
`
	mod, lerr := compileNative3Source(src)
	if lerr != nil {
		t.Fatalf("编译失败：%+v", lerr)
	}
	has := map[ir3Op]bool{}
	for _, ins := range mod.Main.Instrs {
		has[ins.Op] = true
	}
	for _, op := range []ir3Op{op3StoreGlobal, op3LoadGlobal, op3Call, op3PrintInt} {
		if !has[op] {
			t.Fatalf("主程序 IR 缺少指令 %s", ir3OpNames[op])
		}
	}
	if len(mod.Funcs) != 1 || mod.Funcs[0].Name != "加倍" || mod.Funcs[0].Ret != t3Int {
		t.Fatalf("函数 IR 不符合预期：%+v", mod.Funcs)
	}
	if len(mod.Globals) != 1 || mod.Globals[0].Name != "全局" {
		t.Fatalf("全局表不符合预期：%+v", mod.Globals)
	}
	dis := mod.Disasm()
	if !strings.Contains(dis, "六书 3.0 自研后端 IR v1") || !strings.Contains(dis, "全局[0] 全局: 整数") {
		t.Fatalf("IR 反汇编缺少关键内容：\n%s", dis)
	}
}

func TestNative3RejectsUnsupported(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"小数", "#六书 3.0\n说 1.5\n", "只支持整数运算"},
		{"小数除法", "#六书 3.0\n说 7 / 2\n", "小数除法"},
		{"嵌套列表", "#六书 3.0\n设 x = [[1, 2]]\n", "列表"},
		{"列表元素混合类型", "#六书 3.0\n设 x = [1, \"甲\"]\n", "类型"},
		{"字典", "#六书 3.0\n设 x = {\"甲\": 1}\n", "字典"},
		{"类", "#六书 3.0\n类 人：\n    属性 名 为 \"甲\"\n", "类"},
		{"默认参数", "#六书 3.0\n法 f(a = 2)：\n    返 a\n", "默认参数"},
		{"参数过多", "#六书 3.0\n法 f(a, b, c, d, e, f, g)：\n    返 a\n", "最多支持 6 个参数"},
		{"常量重赋值", "#六书 3.0\n常量 x = 1\nx = 2\n", "常量「x」不能重新赋值"},
		{"函数改全局常量", "#六书 3.0\n常量 x = 1\n法 f()：\n    x = 2\nf()\n", "常量「x」不能重新赋值"},
		{"文字下标赋值", "#六书 3.0\n设 s = \"甲\"\ns[0] = \"乙\"\n", "下标赋值"},
		{"真假列表排序", "#六书 3.0\n设 s: 列<真假> = [真, 假]\n说 排序(s)\n", "排序"},
		{"文字排序已支持但参数须为列表", "#六书 3.0\n说 排序(\"甲乙\")\n", "排序"},
		{"位运算非整数", "#六书 3.0\n说 真 & 假\n", "两边必须是整数"},
		{"位移非整数", "#六书 3.0\n说 1 << 真\n", "两边必须是整数"},
		{"位取反非整数", "#六书 3.0\n说 ~真\n", "只能用在整数前面"},
		{"列表比较类型不同", "#六书 3.0\n说 [1] == [真]\n", "暂不支持列表类型"},
		{"字符参数非整数", "#六书 3.0\n说 字符(\"甲\")\n", "必须是整数"},
		{"编码参数非文字", "#六书 3.0\n说 编码(1)\n", "必须是文字"},
		{"切片参数非列表或文字", "#六书 3.0\n说 切片(1, 0)\n", "只能用在列表或文字"},
		{"文字包含第二参数非文字", "#六书 3.0\n说 包含(\"甲\", 1)\n", "必须是文字"},
		{"文字切片起点非整数", "#六书 3.0\n说 切片(\"甲\", \"甲\")\n", "起点必须是整数"},
		{"文字切片终点非整数", "#六书 3.0\n说 切片(\"甲\", 0, \"甲\")\n", "终点必须是整数"},
		{"插入元素类型不符", "#六书 3.0\n设 x: 列<整数> = [1]\n插入(x, 0, \"甲\")\n", "列表元素类型"},
		{"删除位置非整数", "#六书 3.0\n设 x: 列<整数> = [1]\n删除(x, \"甲\")\n", "必须是整数"},
		{"未知函数", "#六书 3.0\n说 不存在的函数(1)\n", "没有定义过"},
		{"引入模块", "#六书 3.0\n引入 \"别的.ls\" 为 别\n", "引入模块"},
		{"函数重定义", "#六书 3.0\n法 f()：\n    返 1\n法 f()：\n    返 2\n", "重复定义"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod, lerr := compileNative3Source(c.src)
			if lerr == nil {
				t.Fatalf("期望失败，却编译通过：%+v", mod)
			}
			if !strings.Contains(lerr.Msg, c.want) {
				t.Fatalf("错误信息不符：得到「%s」，期望包含「%s」", lerr.Msg, c.want)
			}
		})
	}
}

func TestNative3DivisionByZeroExit(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("只在本机 linux/amd64 运行")
	}
	img := mustCompileNative3(t, "#六书 3.0\n说 1 // 0\n")
	_, code := runNative3Image(t, img)
	if code != 1 {
		t.Fatalf("除零应以退出码 1 结束，实际 %d", code)
	}
}

func TestNative3LocalConstShadowsGlobal(t *testing.T) {
	src := `#六书 3.0
常量 x = 1
法 局部常量():
    常量 x = 9
    返 x
说 x, 局部常量(), x
`
	img := mustCompileNative3(t, src)
	out, code := runNative3Image(t, img)
	if code != 0 || out != "1 9 1\n" {
		t.Fatalf("局部常量遮蔽全局输出不符：code=%d out=%q", code, out)
	}
}

func TestNative3MutualRecursion(t *testing.T) {
	src := `#六书 3.0
法 是偶(n):
    若 n == 0：
        返 真
    返 是奇(n - 1)
法 是奇(n):
    若 n == 0：
        返 假
    返 是偶(n - 1)
说 是偶(10), 是偶(9), 是奇(7), 是奇(8)
`
	img := mustCompileNative3(t, src)
	out, code := runNative3Image(t, img)
	if code != 0 || out != "真 假 真 假\n" {
		t.Fatalf("互递归输出不符：code=%d out=%q", code, out)
	}
}

func TestNative3ExtendedRuntime(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "文字拼接比较转文转数",
			src: `#六书 3.0
说 "六书" + "3.0"
说 长度("中文abc"), 长度("")
说 转文(123), 转文(真), 转文(空), 转数(" -42 "), 转数("+7"), 转数(假)
设 甲 = "甲乙"
设 乙 = "甲乙丙"
说 甲 == "甲乙", 甲 != 乙, 甲 < 乙, 乙 > 甲, 甲 <= "甲乙", 乙 >= "甲乙"
说 类型("字"), 类型(1)
`,
			want: "六书3.0\n5 0\n123 真 空 -42 7 0\n真 真 真 真 真 真\n文 数\n",
		},
		{
			name: "列表与内置函数",
			src: `#六书 3.0
设 xs: 列<整数> = []
遍历 i 从 1 到 6：
    附加(xs, i * 3)
xs[1] = 60
说 xs, 长度(xs), 求和(xs), 最大(xs), 最小(xs)
说 xs[0], xs[-1], 移出(xs), 长度(xs)
说 包含(xs, 60), 包含(xs, 999), 查找(xs, 60), 查找(xs, 999)
说 排序(xs)
说 反转(xs)
说 xs
设 ss: 列<文> = ["乙", "甲"]
附加(ss, "丙")
说 ss, 包含(ss, "甲"), 查找(ss, "丙"), 反转(ss)
设 bb: 列<真假> = [真, 假]
附加(bb, 真)
说 bb, 长度(bb), bb[-1]
说 范围(3), 范围(4, 0, -2)
`,
			want: "[3, 60, 9, 12, 15, 18] 6 117 60 3\n3 18 18 5\n真 假 1 -1\n[3, 9, 12, 15, 60]\n[15, 12, 9, 60, 3]\n[3, 60, 9, 12, 15]\n[“乙”, “甲”, “丙”] 真 2 [“丙”, “甲”, “乙”]\n[真, 假, 真] 3 真\n[0, 1, 2, 3] [4, 2, 0]\n",
		},
		{
			name: "文字下标字符编码与遍历",
			src: `#六书 3.0
设 s = "六书A🙂中"
说 长度(s), 编码("六"), 编码("书"), 编码("🙂")
说 字符(20845), 字符(65), 字符(128578), 字符(20013)
说 字符(编码("🙂")) == "🙂"
说 s[0], s[1], s[2], s[3], s[4], s[-1], s[-2], s[-3], s[-4]
设 累计 = ""
遍历 ch 在 s：
    说 "字", ch, 编码(ch)
    累计 = 累计 + ch
说 累计 == s, 长度(累计)
法 反转文(t: 文) -> 文：
    设 r = ""
    设 i = 长度(t) - 1
    当 i >= 0：
        r = r + t[i]
        i -= 1
    返 r
说 反转文(s)
`,
			want: "5 20845 20070 128578\n六 A 🙂 中\n真\n六 书 A 🙂 中 中 🙂 A 书\n字 六 20845\n字 书 20070\n字 A 65\n字 🙂 128578\n字 中 20013\n真 5\n中🙂A书六\n",
		},
		{
			name: "列表插入删除切片",
			src: `#六书 3.0
设 甲表: 列<整数> = [1, 2, 3]
说 插入(甲表, 1, 9), 甲表
说 插入(甲表, 0, 7), 插入(甲表, 100, 5), 插入(甲表, -1, 8)
说 甲表
说 删除(甲表), 删除(甲表, 0), 删除(甲表, -1), 甲表
说 切片(甲表, 1), 切片(甲表, 1, 3), 切片(甲表, -2), 切片(甲表, 0, 100), 切片(甲表, 3, 1)
设 乙表: 列<文> = ["甲", "乙", "丙"]
说 插入(乙表, 1, "新"), 删除(乙表, 0), 切片(乙表, 0, 2)
设 丙表: 列<整数> = []
说 切片(丙表, 0), 长度(切片(丙表, 0))
遍历 i 从 1 到 4：
    附加(丙表, i)
说 插入(丙表, 2, 99), 丙表, 长度(丙表)
`,
			want: "[1, 9, 2, 3] [1, 9, 2, 3]\n[7, 1, 9, 2, 3] [7, 1, 9, 2, 3, 5] [7, 1, 9, 2, 3, 8, 5]\n[7, 1, 9, 2, 3, 8, 5]\n[7, 1, 9, 2, 3, 8] [1, 9, 2, 3, 8] [1, 9, 2, 3] [1, 9, 2, 3]\n[9, 2, 3] [9, 2] [2, 3] [1, 9, 2, 3] []\n[“甲”, “新”, “乙”, “丙”] [“新”, “乙”, “丙”] [“新”, “乙”]\n[] 0\n[1, 2, 99, 3, 4] [1, 2, 99, 3, 4] 5\n",
		},
		{
			name: "文字包含查找反转切片",
			src: `#六书 3.0
设 s = "六书A🙂中A"
说 包含(s, "书A"), 包含(s, "🙂中"), 包含(s, "不存在"), 包含(s, "")
说 查找(s, "A"), 查找(s, "中"), 查找(s, ""), 查找(s, "不存在")
说 反转(s), 长度(反转(s)), 反转("")
说 切片(s, 1), 切片(s, 1, 4), 切片(s, -2), 切片(s, 0, 100), 切片(s, 4, 1), 切片(s, -100, 2)
说 切片("六书", 0, 1) + 切片("六书", 1, 2)
说 长度(切片(s, 1, 3)), 编码(切片(s, 3, 4))
说 包含("", ""), 查找("", ""), 反转("你好🙂世界"), 切片("你好🙂世界", -3, -1)
`,
			want: "真 真 假 真\n2 4 0 -1\nA中🙂A书六 6 \n书A🙂中A 书A🙂 中A 六书A🙂中A  六书\n六书\n2 128578\n真 0 界世🙂好你 🙂世\n",
		},
		{
			name: "仅文字包含触发文字运行时",
			src: `#六书 3.0
说 包含("甲乙丙", "乙丙"), 查找("甲乙丙", "丙")
`,
			want: "真 2\n",
		},
		{
			name: "位运算文字排序列表相等",
			src: `#六书 3.0
说 6 & 3, 6 | 3, 6 ^ 3, ~0, ~5
说 1 << 0, 1 << 10, 1 << 40, 8 >> 2, -8 >> 1, -1 >> 63
说 255 & 15 | 16 ^ 3
设 a: 列<文> = ["乙", "甲", "丙", "aa", "A"]
说 排序(a), a
设 b: 列<文> = ["甲", "乙"]
说 a == b, a != b, b == ["甲", "乙"], b != ["乙", "甲"]
设 c: 列<整数> = [1, 2, 3]
说 c == [1, 2, 3], c == [1, 2], c != [1, 2, 4]
设 d: 列<真假> = [真, 假]
说 d == [真, 假], d == [假, 真], 排序([3, 1, 2])
`,
			want: "2 7 5 -1 -6\n1 1024 1099511627776 2 -4 -1\n31\n[“A”, “aa”, “丙”, “乙”, “甲”] [“乙”, “甲”, “丙”, “aa”, “A”]\n假 真 真 真\n真 假 真\n真 假 [1, 2, 3]\n",
		},
		{
			name: "动态步长与列表别名",
			src: `#六书 3.0
设 步长 = 2
设 和 = 0
遍历 i 从 1 到 9 步 步长：
    和 += i
说 和
设 负 = 0 - 3
遍历 j 从 5 到 0 步 负：
    说 j
法 加满(器: 列<整数>, 上限):
    遍历 i 从 1 到 上限：
        附加(器, i)
    返 长度(器)
法 改首(器: 列<整数>)：
    器[0] = 77
    返 器
设 原: 列<整数> = [0]
设 别 = 原
说 加满(原, 6), 原
说 改首(别), 原
说 长度(别)
`,
			want: "25\n5\n2\n7 [0, 1, 2, 3, 4, 5, 6]\n[77, 1, 2, 3, 4, 5, 6] [77, 1, 2, 3, 4, 5, 6]\n7\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img := mustCompileNative3(t, c.src)
			out, code := runNative3Image(t, img)
			if code != 0 || out != c.want {
				t.Fatalf("code=%d\n得到 %q\n期望 %q", code, out, c.want)
			}
		})
	}
}

func TestNative3RuntimeErrorMessages(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"除零", "#六书 3.0\n说 1 // 0\n", "除数不能为 0"},
		{"取余零", "#六书 3.0\n说 1 % 0\n", "除数不能为 0"},
		{"步长零", "#六书 3.0\n设 s = 0\n遍历 i 从 1 到 3 步 s：\n    说 i\n", "步长不能为 0"},
		{"列表越界", "#六书 3.0\n设 x: 列<整数> = [1]\n说 x[5]\n", "列表下标越界"},
		{"空列表移出", "#六书 3.0\n设 x: 列<整数> = []\n移出(x)\n", "列表是空的"},
		{"空列表最大", "#六书 3.0\n设 x: 列<整数> = []\n说 最大(x)\n", "空列表没有最大值"},
		{"空列表最小", "#六书 3.0\n设 x: 列<整数> = []\n说 最小(x)\n", "空列表没有最小值"},
		{"转数失败", "#六书 3.0\n说 转数(\"12a\")\n", "文字不是整数"},
		{"文字下标越界", "#六书 3.0\n说 \"六书\"[5]\n", "文字下标越界"},
		{"编码多字", "#六书 3.0\n说 编码(\"六书\")\n", "编码需要一个字"},
		{"字符越界", "#六书 3.0\n说 字符(1114112)\n", "字符编码超出范围"},
		{"删除空列表", "#六书 3.0\n设 x: 列<整数> = []\n删除(x)\n", "列表是空的，没东西可删"},
		{"删除越界", "#六书 3.0\n设 x: 列<整数> = [1, 2]\n删除(x, 5)\n", "删除的位置越界了"},
		{"左移越界", "#六书 3.0\n说 1 << 64\n", "左移位数必须在 0 到 63 之间"},
		{"左移负数", "#六书 3.0\n说 1 << -1\n", "左移位数必须在 0 到 63 之间"},
		{"右移越界", "#六书 3.0\n说 1 >> 64\n", "右移位数必须在 0 到 63 之间"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img := mustCompileNative3(t, c.src)
			out, code := runNative3Image(t, img)
			if code != 1 || !strings.Contains(out, "六书运行时错误：") || !strings.Contains(out, c.want) {
				t.Fatalf("期望退出码 1 且包含「%s」，实际 code=%d out=%q", c.want, code, out)
			}
		})
	}
}

func TestNative3HeapBSS(t *testing.T) {
	mod, lerr := compileNative3Source("#六书 3.0\n设 x: 列<整数> = [1]\n说 x\n")
	if lerr != nil {
		t.Fatalf("编译失败：%+v", lerr)
	}
	if !mod.UsesHeap {
		t.Fatalf("使用列表时 UsesHeap 应为 true")
	}
	img, err := assembleNative3(mod)
	if err != nil {
		t.Fatalf("汇编失败：%v", err)
	}
	if len(img.Bytes) > 64*1024 {
		t.Fatalf("带堆的产物不应因 BSS 膨胀，实际 %d 字节", len(img.Bytes))
	}
	// RW 段 memsz 应包含 64MB 零初始化堆（filesz 不膨胀）。
	if !bytes.Contains(img.Bytes, []byte("heap3_end")) {
		// 符号表不写入产物，这里只做尺寸检查；mem alignment 需 0x1000。
		if len(img.Bytes) < 0x1000 {
			t.Fatalf("ELF 过短")
		}
	}
}
