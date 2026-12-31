package main

import (
	"math"
	"strconv"
	"strings"
)

// fmtNum 把数字变成给人看的样子：整数不带 .0。
func fmtNum(f float64) string {
	if math.IsNaN(f) {
		return "非数"
	}
	if math.IsInf(f, 1) {
		return "无穷大"
	}
	if math.IsInf(f, -1) {
		return "负无穷大"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// toText 把任意值变成文字。nested=true 表示它在列表/字典里面，字符串要带引号。
func toText(v Value, nested bool) string {
	switch x := v.(type) {
	case nil:
		return "空"
	case bool:
		if x {
			return "真"
		}
		return "假"
	case float64:
		return fmtNum(x)
	case string:
		if nested {
			return "“" + x + "”"
		}
		return x
	case *List:
		n := x.Len()
		parts := make([]string, n)
		for i := 0; i < n; i++ {
			parts[i] = toText(x.Pick(i), true)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *Dict:
		ks, vs := x.pairs()
		parts := make([]string, len(ks))
		for i := range ks {
			parts[i] = toText(ks[i], true) + ": " + toText(vs[i], true)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case *Builtin:
		return "<法 " + x.Name + ">"
	case *UserFunc:
		return "<法 " + x.Name + ">"
	case *BoundMethod:
		return "<法 " + x.Fn.Name + ">"
	case *Class:
		return "<类 " + x.Name + ">"
	case *Object:
		return "<" + x.Class.Name + " 对象>"
	case *EnumDef:
		return "<枚举 " + x.Name + ">"
	case *EnumVal:
		return x.Def.Name + "." + x.Name
	case *Module:
		return "<模块 " + x.Name + ">"
	case *LSThread:
		return "<线程 #" + strconv.FormatInt(x.id, 10) + ">"
	case *LSMutex:
		return "<锁>"
	case *LSRWMutex:
		return "<读写锁>"
	case *LSChannel:
		return "<通道>"
	case *LSAtomic:
		return "<原子>"
	}
	return "?"
}

// toInt64 把数字转成 64 位整数（位运算用）；不是整数就报中文错。
func toInt64(v Value, line int, what string) int64 {
	f, ok := asNum(v)
	if !ok || f != math.Trunc(f) {
		errf(line, "%s必须是整数，得到的是 %s", what, toText(v, true))
	}
	if f >= 9223372036854775808.0 || f < -9223372036854775808.0 {
		errf(line, "%s超出了 64 位整数的范围", what)
	}
	return int64(f)
}

// truthy 判断一个值算“真”还是“假”。
func truthy(v Value) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return len(x) > 0
	case *List:
		return x.Len() > 0
	case *Dict:
		return x.Len() > 0
	case *Object:
		return true
	case *EnumVal:
		return true
	}
	return true
}

func asNum(v Value) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

// asInt 要求一个值是整数（1.0 这种也算），不是就报错。
func asInt(v Value, line int, what string) int {
	f, ok := asNum(v)
	if !ok || f != math.Trunc(f) {
		errf(line, "%s必须是整数，得到的是 %s", what, toText(v, true))
	}
	return int(f)
}

// equal 判等：类型不同就是不相等（1 不等于 "1"，真 不等于 1）。
func equal(a, b Value) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case *List:
		y, ok := b.(*List)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for i := 0; i < x.Len(); i++ {
			if !equal(x.Pick(i), y.Pick(i)) {
				return false
			}
		}
		return true
	case *Dict:
		y, ok := b.(*Dict)
		if !ok || x.Len() != y.Len() {
			return false
		}
		ks, vs := x.pairs()
		for i, k := range ks {
			v, found := y.get(k)
			if !found || !equal(v, vs[i]) {
				return false
			}
		}
		return true
	case *EnumVal:
		y, ok := b.(*EnumVal)
		return ok && x.Def.Name == y.Def.Name && x.Name == y.Name
	}
	// 剩下的都是指针类型（函数、类、对象、枚举定义）——比地址
	return a == b
}
