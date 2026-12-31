package main

// ============================================================
// 六书 2.16：类型表达式（供运行时类型校验与静态检查共用）
//
// 支持：
//   基础类型：数、整数、文、真假、列、典、空、法、对象、类、枚举类型、
//             线程、锁、读写锁、通道、原子，以及 整数8/16/32/64、
//             无符号8/16/32/64 和用户类/接口/枚举名；
//   参数化容器：列<T>、典<K, V>（别名 列表<T>、字典<K, V>）；
//   可空类型：可空<T>。
// 类型字符串是规范形式：名字<参数,参数>，逗号后不留空格。
// ============================================================

import (
	"strings"
	"unicode"
)

type lsType struct {
	Name string
	Args []lsType
}

func (t lsType) String() string {
	if len(t.Args) == 0 {
		return t.Name
	}
	parts := make([]string, len(t.Args))
	for i, a := range t.Args {
		parts[i] = a.String()
	}
	return t.Name + "<" + strings.Join(parts, ",") + ">"
}

// lsNormalizeBaseType 把常见别名统一成规范类型名。
func lsNormalizeBaseType(name string) string {
	switch name {
	case "数字":
		return "数"
	case "文字":
		return "文"
	case "逻辑":
		return "真假"
	case "列表":
		return "列"
	case "字典":
		return "典"
	case "函数":
		return "法"
	case "互斥锁":
		return "锁"
	case "原子数":
		return "原子"
	}
	return name
}

// parseLSType 解析类型字符串；格式不对返回 false。
func parseLSType(s string) (lsType, bool) {
	t, rest, ok := parseLSTypePart(strings.TrimSpace(s))
	if !ok || strings.TrimSpace(rest) != "" {
		return lsType{}, false
	}
	return t, true
}

func parseLSTypePart(s string) (lsType, string, bool) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if s == "" {
		return lsType{}, s, false
	}
	rs := []rune(s)
	i := 0
	for i < len(rs) {
		r := rs[i]
		if r == '<' || r == ',' || r == '>' || unicode.IsSpace(r) {
			break
		}
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return lsType{}, s, false
		}
		i++
	}
	if i == 0 {
		return lsType{}, s, false
	}
	name := lsNormalizeBaseType(string(rs[:i]))
	rest := string(rs[i:])
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	out := lsType{Name: name}
	if strings.HasPrefix(rest, "<") {
		rest = rest[1:]
		for {
			arg, r2, ok := parseLSTypePart(rest)
			if !ok {
				return lsType{}, s, false
			}
			out.Args = append(out.Args, arg)
			rest = strings.TrimLeftFunc(r2, unicode.IsSpace)
			if strings.HasPrefix(rest, ",") {
				rest = rest[1:]
				continue
			}
			if strings.HasPrefix(rest, ">") {
				rest = rest[1:]
				break
			}
			return lsType{}, s, false
		}
	}
	return out, rest, true
}

// normTypeString 把类型标注规范成统一字符串；解析失败时退回去首尾空格的原串。
func normTypeString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if t, ok := parseLSType(s); ok {
		return t.String()
	}
	return s
}

// typeUsesAnyTypeParam 判断类型表达式里是否引用了给定类型参数名（2.17）。
// 泛型函数/方法在运行时擦除类型参数：含类型参数的类型标注不能做具体运行时校验。
func typeUsesAnyTypeParam(t string, params []string) bool {
	if t == "" || len(params) == 0 {
		return false
	}
	lt, ok := parseLSType(t)
	if !ok {
		return false
	}
	set := make(map[string]bool, len(params))
	for _, p := range params {
		set[p] = true
	}
	var walk func(lsType) bool
	walk = func(x lsType) bool {
		if len(x.Args) == 0 && set[x.Name] {
			return true
		}
		for _, a := range x.Args {
			if walk(a) {
				return true
			}
		}
		return false
	}
	return walk(lt)
}
