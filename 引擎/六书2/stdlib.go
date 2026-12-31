package main

// ============================================================
// 六书 1.4 标准库（一）
// 字符串 / 列表 / 字典 / JSON / 数学 / 时间 / 文件 / 断言
// ============================================================

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func init() {
	extra := map[string]func(*Evaluator, []Value) Value{
		// 字符串
		"分割": bSplit, "合并": bJoin, "替换": bReplace,
		"去空": bTrim, "去左空": bTrimLeft, "去右空": bTrimRight,
		"开头是": bHasPrefix, "结尾是": bHasSuffix,
		"转大写": bUpper, "转小写": bLower,
		// 列表
		"扩展": bExtend, "去重": bUnique, "计数": bCount,
		"复制": bCopy, "展平": bFlatten,
		"映射": bMap, "过滤": bFilter, "归约": bReduce,
		// 字典
		"字典": bNewDict, "键集": bKeys, "值集": bValues, "条目": bItems,
		"取": bDictGet, "设键": bDictSet, "删键": bDictDel, "合并字典": bMergeDict,
		// 数据文本（结构化文本）
		"转数据文": bToJSON, "解析数据文": bFromJSON,
		// 数学
		"整数": bInteger, "正弦": bSin, "余弦": bCos, "正切": bTan,
		"反正弦": bAsin, "反余弦": bAcos, "反正切": bAtan,
		"对数": bLog, "指数": bExp, "幂": bPow,
		"四舍五入": bRound, "向下取整": bFloorMath, "向上取整": bCeil,
		"圆周率": bPi, "随机小数": bRandFloat,
		"最大数": bMaxN, "最小数": bMinN,
		// 时间
		"日期时间": bDateTime, "等待": bWaitMs,
		// 文件与目录
		"追加文": bAppendFile, "文件存在": bFileExists, "目录存在": bDirExists,
		"建目录": bMkdir, "列目录": bListDir, "删文件": bRemoveFile, "删目录": bRemoveDir,
		"路径拼接": bPathJoin, "当前目录": bCwd, "取环境": bGetenv,
		// 对象与断言
		"有属性": bHasField, "属性名": bFieldNames,
		"断言": bAssert, "断言等于": bAssertEqual,
	}
	for name, fn := range extra {
		builtins[name] = fn
	}
}

// ---------- 小工具 ----------

func mustStr(v Value, what string) string {
	s, ok := v.(string)
	if !ok {
		errf(0, "%s必须是文字，得到的是 %s", what, toText(v, true))
	}
	return s
}

func mustDict(v Value, name string) *Dict {
	d, ok := v.(*Dict)
	if !ok {
		errf(0, "%s 的参数必须是字典，得到的是 %s", name, toText(v, true))
	}
	return d
}

func mustObject(v Value, name string) *Object {
	o, ok := v.(*Object)
	if !ok {
		errf(0, "%s 的参数必须是对象，得到的是 %s", name, toText(v, true))
	}
	return o
}

// ---------- 字符串 ----------

func bSplit(ev *Evaluator, args []Value) Value {
	argc("分割", args, 1, 2)
	s := mustStr(args[0], "分割() 的第一个参数")
	var parts []string
	if len(args) == 1 {
		parts = strings.Fields(s)
	} else {
		sep := mustStr(args[1], "分割() 的分隔符")
		if sep == "" {
			for _, r := range s {
				parts = append(parts, string(r))
			}
		} else {
			parts = strings.Split(s, sep)
		}
	}
	items := make([]Value, len(parts))
	for i, p := range parts {
		items[i] = p
	}
	return &List{Items: items}
}

func bJoin(ev *Evaluator, args []Value) Value {
	argc("合并", args, 1, 2)
	l := needList(args[0], "合并()")
	sep := ""
	if len(args) == 2 {
		sep = mustStr(args[1], "合并() 的分隔符")
	}
	parts := make([]string, len(l.Items))
	for i, it := range l.Items {
		parts[i] = toText(it, false)
	}
	return strings.Join(parts, sep)
}

func bReplace(ev *Evaluator, args []Value) Value {
	argc("替换", args, 3, 4)
	s := mustStr(args[0], "替换() 的第一个参数")
	old := mustStr(args[1], "替换() 的旧文字")
	newS := mustStr(args[2], "替换() 的新文字")
	n := -1
	if len(args) == 4 {
		n = asInt(args[3], 0, "替换() 的次数")
	}
	return strings.Replace(s, old, newS, n)
}

func bTrim(ev *Evaluator, args []Value) Value {
	argc("去空", args, 1, 1)
	return strings.TrimSpace(mustStr(args[0], "去空() 的参数"))
}

func bTrimLeft(ev *Evaluator, args []Value) Value {
	argc("去左空", args, 1, 1)
	return strings.TrimLeftFunc(mustStr(args[0], "去左空() 的参数"), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '　'
	})
}

func bTrimRight(ev *Evaluator, args []Value) Value {
	argc("去右空", args, 1, 1)
	return strings.TrimRightFunc(mustStr(args[0], "去右空() 的参数"), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '　'
	})
}

func bHasPrefix(ev *Evaluator, args []Value) Value {
	argc("开头是", args, 2, 2)
	return strings.HasPrefix(mustStr(args[0], "开头是() 的第一个参数"), mustStr(args[1], "开头是() 的第二个参数"))
}

func bHasSuffix(ev *Evaluator, args []Value) Value {
	argc("结尾是", args, 2, 2)
	return strings.HasSuffix(mustStr(args[0], "结尾是() 的第一个参数"), mustStr(args[1], "结尾是() 的第二个参数"))
}

func bUpper(ev *Evaluator, args []Value) Value {
	argc("转大写", args, 1, 1)
	return strings.ToUpper(mustStr(args[0], "转大写() 的参数"))
}

func bLower(ev *Evaluator, args []Value) Value {
	argc("转小写", args, 1, 1)
	return strings.ToLower(mustStr(args[0], "转小写() 的参数"))
}

// ---------- 列表 ----------

func bExtend(ev *Evaluator, args []Value) Value {
	argc("扩展", args, 2, 2)
	a := needList(args[0], "扩展()")
	b := needList(args[1], "扩展()")
	a.Items = append(a.Items, b.Items...)
	return a
}

func bUnique(ev *Evaluator, args []Value) Value {
	argc("去重", args, 1, 1)
	l := needList(args[0], "去重()")
	out := []Value{}
	for _, it := range l.Items {
		dup := false
		for _, seen := range out {
			if equal(seen, it) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, it)
		}
	}
	return &List{Items: out}
}

func bCount(ev *Evaluator, args []Value) Value {
	argc("计数", args, 2, 2)
	l := needList(args[0], "计数()")
	n := 0
	for _, it := range l.Items {
		if equal(it, args[1]) {
			n++
		}
	}
	return float64(n)
}

func bCopy(ev *Evaluator, args []Value) Value {
	argc("复制", args, 1, 1)
	switch x := args[0].(type) {
	case *List:
		items := make([]Value, len(x.Items))
		copy(items, x.Items)
		return &List{Items: items}
	case *Dict:
		d := NewDict()
		for i, k := range x.keys {
			d.set(k, x.vals[i])
		}
		return d
	}
	return args[0]
}

func bFlatten(ev *Evaluator, args []Value) Value {
	argc("展平", args, 1, 1)
	l := needList(args[0], "展平()")
	out := []Value{}
	for _, it := range l.Items {
		if inner, ok := it.(*List); ok {
			out = append(out, inner.Items...)
		} else {
			out = append(out, it)
		}
	}
	return &List{Items: out}
}

func bMap(ev *Evaluator, args []Value) Value {
	argc("映射", args, 2, 2)
	l := needList(args[0], "映射()")
	out := make([]Value, len(l.Items))
	for i, it := range l.Items {
		out[i] = ev.callValue(args[1], []Value{it}, 0)
	}
	return &List{Items: out}
}

func bFilter(ev *Evaluator, args []Value) Value {
	argc("过滤", args, 2, 2)
	l := needList(args[0], "过滤()")
	out := []Value{}
	for _, it := range l.Items {
		if truthy(ev.callValue(args[1], []Value{it}, 0)) {
			out = append(out, it)
		}
	}
	return &List{Items: out}
}

func bReduce(ev *Evaluator, args []Value) Value {
	argc("归约", args, 3, 3)
	l := needList(args[0], "归约()")
	acc := args[1]
	for _, it := range l.Items {
		acc = ev.callValue(args[2], []Value{acc, it}, 0)
	}
	return acc
}

// ---------- 字典 ----------

func bNewDict(ev *Evaluator, args []Value) Value {
	argc("字典", args, 0, 0)
	return NewDict()
}

func bKeys(ev *Evaluator, args []Value) Value {
	argc("键集", args, 1, 1)
	d := mustDict(args[0], "键集()")
	items := make([]Value, len(d.keys))
	copy(items, d.keys)
	return &List{Items: items}
}

func bValues(ev *Evaluator, args []Value) Value {
	argc("值集", args, 1, 1)
	d := mustDict(args[0], "值集()")
	items := make([]Value, len(d.vals))
	copy(items, d.vals)
	return &List{Items: items}
}

func bItems(ev *Evaluator, args []Value) Value {
	argc("条目", args, 1, 1)
	d := mustDict(args[0], "条目()")
	items := make([]Value, len(d.keys))
	for i := range d.keys {
		items[i] = &List{Items: []Value{d.keys[i], d.vals[i]}}
	}
	return &List{Items: items}
}

func bDictGet(ev *Evaluator, args []Value) Value {
	argc("取", args, 2, 3)
	d := mustDict(args[0], "取()")
	if !isHashable(args[1]) {
		errf(0, "列表和字典不能当字典的键")
	}
	if v, ok := d.get(args[1]); ok {
		return v
	}
	if len(args) == 3 {
		return args[2]
	}
	return nil
}

func bDictSet(ev *Evaluator, args []Value) Value {
	argc("设键", args, 3, 3)
	d := mustDict(args[0], "设键()")
	if !isHashable(args[1]) {
		errf(0, "列表和字典不能当字典的键")
	}
	d.set(args[1], args[2])
	return d
}

func bDictDel(ev *Evaluator, args []Value) Value {
	argc("删键", args, 2, 2)
	d := mustDict(args[0], "删键()")
	if !isHashable(args[1]) {
		errf(0, "列表和字典不能当字典的键")
	}
	i, ok := d.idx[args[1]]
	if !ok {
		return nil
	}
	old := d.vals[i]
	d.keys = append(d.keys[:i], d.keys[i+1:]...)
	d.vals = append(d.vals[:i], d.vals[i+1:]...)
	d.idx = map[any]int{}
	for j, k := range d.keys {
		d.idx[k] = j
	}
	return old
}

func bMergeDict(ev *Evaluator, args []Value) Value {
	argc("合并字典", args, 2, 2)
	a := mustDict(args[0], "合并字典()")
	b := mustDict(args[1], "合并字典()")
	d := NewDict()
	for i, k := range a.keys {
		d.set(k, a.vals[i])
	}
	for i, k := range b.keys {
		d.set(k, b.vals[i])
	}
	return d
}

// ---------- JSON ----------

func bToJSON(ev *Evaluator, args []Value) Value {
	argc("转数据文", args, 1, 1)
	conv, err := valueToJSON(args[0])
	if err != nil {
		errf(0, "转数据文() 失败：%s", err.Error())
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(conv); err != nil {
		errf(0, "转数据文() 失败：%s", err.Error())
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func valueToJSON(v Value) (any, error) {
	switch x := v.(type) {
	case nil, bool, float64, string:
		return x, nil
	case *List:
		out := make([]any, len(x.Items))
		for i, it := range x.Items {
			c, err := valueToJSON(it)
			if err != nil {
				return nil, err
			}
			out[i] = c
		}
		return out, nil
	case *Dict:
		out := map[string]any{}
		for i, k := range x.keys {
			ks, ok := k.(string)
			if !ok {
				errf(0, "数据文本的字典键只能是文字，得到的是 %s", toText(k, true))
			}
			c, err := valueToJSON(x.vals[i])
			if err != nil {
				return nil, err
			}
			out[ks] = c
		}
		return out, nil
	case *Object:
		out := map[string]any{}
		for _, name := range x.Class.FieldOrder {
			c, err := valueToJSON(x.Fields[name])
			if err != nil {
				return nil, err
			}
			out[name] = c
		}
		return out, nil
	case *EnumVal:
		return x.Name, nil
	}
	errf(0, "不能把 %s 转成数据文本", toText(v, true))
	return nil, nil
}

func bFromJSON(ev *Evaluator, args []Value) Value {
	argc("解析数据文", args, 1, 1)
	s := mustStr(args[0], "解析数据文() 的参数")
	var raw any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		errf(0, "解析数据文() 失败：%s", err.Error())
	}
	return jsonToValue(raw)
}

func jsonToValue(raw any) Value {
	switch x := raw.(type) {
	case nil:
		return nil
	case bool:
		return x
	case float64:
		return x
	case string:
		return x
	case []any:
		items := make([]Value, len(x))
		for i, it := range x {
			items[i] = jsonToValue(it)
		}
		return &List{Items: items}
	case map[string]any:
		d := NewDict()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d.set(k, jsonToValue(x[k]))
		}
		return d
	}
	return nil
}

// ---------- 数学 ----------

func bInteger(ev *Evaluator, args []Value) Value {
	argc("整数", args, 1, 1)
	var f float64
	switch x := args[0].(type) {
	case float64:
		f = math.Trunc(x)
	case string:
		v, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			errf(0, "「%s」不是数字，转不成整数", x)
		}
		f = math.Trunc(v)
	default:
		errf(0, "整数() 需要数字或文字，得到的是 %s", toText(args[0], true))
	}
	if f >= 9223372036854775808.0 || f < -9223372036854775808.0 {
		errf(0, "整数() 的数超出了 64 位整数范围")
	}
	return float64(int64(f))
}

func bSin(ev *Evaluator, args []Value) Value {
	argc("正弦", args, 1, 1)
	return math.Sin(mustNum(args[0], "正弦() 的参数"))
}

func bCos(ev *Evaluator, args []Value) Value {
	argc("余弦", args, 1, 1)
	return math.Cos(mustNum(args[0], "余弦() 的参数"))
}

func bTan(ev *Evaluator, args []Value) Value {
	argc("正切", args, 1, 1)
	return math.Tan(mustNum(args[0], "正切() 的参数"))
}

func bAsin(ev *Evaluator, args []Value) Value {
	argc("反正弦", args, 1, 1)
	return math.Asin(mustNum(args[0], "反正弦() 的参数"))
}

func bAcos(ev *Evaluator, args []Value) Value {
	argc("反余弦", args, 1, 1)
	return math.Acos(mustNum(args[0], "反余弦() 的参数"))
}

func bAtan(ev *Evaluator, args []Value) Value {
	argc("反正切", args, 1, 1)
	return math.Atan(mustNum(args[0], "反正切() 的参数"))
}

func bLog(ev *Evaluator, args []Value) Value {
	argc("对数", args, 1, 2)
	x := mustNum(args[0], "对数() 的参数")
	if x <= 0 {
		errf(0, "对数() 的参数必须大于 0")
	}
	if len(args) == 1 {
		return math.Log(x)
	}
	base := mustNum(args[1], "对数() 的底数")
	if base <= 0 || base == 1 {
		errf(0, "对数() 的底数必须大于 0 且不等于 1")
	}
	return math.Log(x) / math.Log(base)
}

func bExp(ev *Evaluator, args []Value) Value {
	argc("指数", args, 1, 1)
	return math.Exp(mustNum(args[0], "指数() 的参数"))
}

func bPow(ev *Evaluator, args []Value) Value {
	argc("幂", args, 2, 2)
	return math.Pow(mustNum(args[0], "幂() 的底数"), mustNum(args[1], "幂() 的指数"))
}

func bRound(ev *Evaluator, args []Value) Value {
	argc("四舍五入", args, 1, 1)
	return math.Round(mustNum(args[0], "四舍五入() 的参数"))
}

func bFloorMath(ev *Evaluator, args []Value) Value {
	argc("向下取整", args, 1, 1)
	return math.Floor(mustNum(args[0], "向下取整() 的参数"))
}

func bCeil(ev *Evaluator, args []Value) Value {
	argc("向上取整", args, 1, 1)
	return math.Ceil(mustNum(args[0], "向上取整() 的参数"))
}

func bPi(ev *Evaluator, args []Value) Value {
	argc("圆周率", args, 0, 0)
	return math.Pi
}

func bRandFloat(ev *Evaluator, args []Value) Value {
	argc("随机小数", args, 0, 0)
	return rand.Float64()
}

func bMaxN(ev *Evaluator, args []Value) Value {
	if len(args) == 0 {
		errf(0, "最大数() 至少要 1 个参数")
	}
	best := mustNum(args[0], "最大数() 的参数")
	for _, a := range args[1:] {
		if v := mustNum(a, "最大数() 的参数"); v > best {
			best = v
		}
	}
	return best
}

func bMinN(ev *Evaluator, args []Value) Value {
	if len(args) == 0 {
		errf(0, "最小数() 至少要 1 个参数")
	}
	best := mustNum(args[0], "最小数() 的参数")
	for _, a := range args[1:] {
		if v := mustNum(a, "最小数() 的参数"); v < best {
			best = v
		}
	}
	return best
}

// ---------- 时间 ----------

func bDateTime(ev *Evaluator, args []Value) Value {
	argc("日期时间", args, 0, 0)
	return time.Now().Format("2006-01-02 15:04:05")
}

func bWaitMs(ev *Evaluator, args []Value) Value {
	argc("等待", args, 1, 1)
	ms := asInt(args[0], 0, "等待() 的毫秒数")
	if ms < 0 {
		errf(0, "等待() 的毫秒数不能是负数")
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return nil
}

// ---------- 文件与目录 ----------

func bAppendFile(ev *Evaluator, args []Value) Value {
	argc("追加文", args, 2, 2)
	path := mustStr(args[0], "追加文() 的路径")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		errf(0, "打不开文件「%s」", path)
	}
	defer f.Close()
	if _, err := f.WriteString(toText(args[1], false)); err != nil {
		errf(0, "写不了文件「%s」", path)
	}
	return nil
}

func bFileExists(ev *Evaluator, args []Value) Value {
	argc("文件存在", args, 1, 1)
	path := mustStr(args[0], "文件存在() 的路径")
	_, err := os.Stat(path)
	return err == nil
}

func bDirExists(ev *Evaluator, args []Value) Value {
	argc("目录存在", args, 1, 1)
	path := mustStr(args[0], "目录存在() 的路径")
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func bMkdir(ev *Evaluator, args []Value) Value {
	argc("建目录", args, 1, 1)
	path := mustStr(args[0], "建目录() 的路径")
	if err := os.MkdirAll(path, 0755); err != nil {
		errf(0, "建不了目录「%s」", path)
	}
	return nil
}

func bListDir(ev *Evaluator, args []Value) Value {
	argc("列目录", args, 1, 1)
	path := mustStr(args[0], "列目录() 的路径")
	ents, err := os.ReadDir(path)
	if err != nil {
		errf(0, "读不了目录「%s」", path)
	}
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Name()
	}
	sort.Strings(names)
	items := make([]Value, len(names))
	for i, n := range names {
		items[i] = n
	}
	return &List{Items: items}
}

func bRemoveFile(ev *Evaluator, args []Value) Value {
	argc("删文件", args, 1, 1)
	path := mustStr(args[0], "删文件() 的路径")
	if err := os.Remove(path); err != nil {
		errf(0, "删不了「%s」：%s", path, err.Error())
	}
	return nil
}

func bRemoveDir(ev *Evaluator, args []Value) Value {
	argc("删目录", args, 1, 1)
	path := mustStr(args[0], "删目录() 的路径")
	if err := os.Remove(path); err != nil {
		errf(0, "删不了目录「%s」：%s", path, err.Error())
	}
	return nil
}

func bPathJoin(ev *Evaluator, args []Value) Value {
	if len(args) == 0 {
		errf(0, "路径拼接() 至少要 1 个参数")
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = mustStr(a, "路径拼接() 的参数")
	}
	return filepath.Join(parts...)
}

func bCwd(ev *Evaluator, args []Value) Value {
	argc("当前目录", args, 0, 0)
	wd, err := os.Getwd()
	if err != nil {
		errf(0, "取不到当前目录")
	}
	return wd
}

func bGetenv(ev *Evaluator, args []Value) Value {
	argc("取环境", args, 1, 2)
	name := mustStr(args[0], "取环境() 的变量名")
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	if len(args) == 2 {
		return args[1]
	}
	return ""
}

// ---------- 对象 / 断言 ----------

func bHasField(ev *Evaluator, args []Value) Value {
	argc("有属性", args, 2, 2)
	o := mustObject(args[0], "有属性()")
	name := mustStr(args[1], "有属性() 的属性名")
	_, ok := o.Fields[name]
	return ok
}

func bFieldNames(ev *Evaluator, args []Value) Value {
	argc("属性名", args, 1, 1)
	o := mustObject(args[0], "属性名()")
	items := make([]Value, len(o.Class.FieldOrder))
	for i, n := range o.Class.FieldOrder {
		items[i] = n
	}
	return &List{Items: items}
}

func bAssert(ev *Evaluator, args []Value) Value {
	argc("断言", args, 1, 2)
	if !truthy(args[0]) {
		msg := "断言失败"
		if len(args) == 2 {
			msg = toText(args[1], false)
		}
		errf(0, "%s", msg)
	}
	return nil
}

func bAssertEqual(ev *Evaluator, args []Value) Value {
	argc("断言等于", args, 2, 3)
	if !equal(args[0], args[1]) {
		msg := ""
		if len(args) == 3 {
			msg = "：" + toText(args[2], false)
		}
		errf(0, "断言等于失败：左边是 %s，右边是 %s%s", toText(args[0], true), toText(args[1], true), msg)
	}
	return nil
}