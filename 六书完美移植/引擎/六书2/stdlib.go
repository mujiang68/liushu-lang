package main

// ============================================================
// 六书 1.4 标准库（一）
// 字符串 / 列表 / 字典 / JSON / 数学 / 时间 / 文件 / 断言
// ============================================================

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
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
		// 2.1 新增：继承反射 / 摘要 / Base64 / 正则 / 时间戳 / 排序按 / 随机种子
		"属于": bInstanceOf, "父类": bParentClassName,
		"摘要": bSHA256, "编码64": bBase64Encode, "解码64": bBase64Decode,
		"正则匹配": bRegexMatch, "正则查找": bRegexFindAll, "正则替换": bRegexReplace,
		"时间戳": bUnixTimestamp, "排序按": bSortBy, "设随机种子": bSeedRand,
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
	vals := l.Values()
	parts := make([]string, len(vals))
	for i, it := range vals {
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
	a.Items = append(a.Values(), b.Values()...)
	return a
}

func bUnique(ev *Evaluator, args []Value) Value {
	argc("去重", args, 1, 1)
	l := needList(args[0], "去重()")
	out := []Value{}
	for _, it := range l.Values() {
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
	for _, it := range l.Values() {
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
		xs := x.Values()
		items := make([]Value, len(xs))
		copy(items, xs)
		return &List{Items: items}
	case *Dict:
		d := NewDict()
		ks, vs := x.pairs()
		for i, k := range ks {
			d.set(k, vs[i])
		}
		return d
	}
	return args[0]
}

func bFlatten(ev *Evaluator, args []Value) Value {
	argc("展平", args, 1, 1)
	l := needList(args[0], "展平()")
	out := []Value{}
	for _, it := range l.Values() {
		if inner, ok := it.(*List); ok {
			out = append(out, inner.Values()...)
		} else {
			out = append(out, it)
		}
	}
	return &List{Items: out}
}

func bMap(ev *Evaluator, args []Value) Value {
	argc("映射", args, 2, 2)
	l := needList(args[0], "映射()")
	vals := l.Values()
	out := make([]Value, len(vals))
	for i, it := range vals {
		out[i] = ev.callValue(args[1], []Value{it}, 0)
	}
	return &List{Items: out}
}

func bFilter(ev *Evaluator, args []Value) Value {
	argc("过滤", args, 2, 2)
	l := needList(args[0], "过滤()")
	out := []Value{}
	for _, it := range l.Values() {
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
	for _, it := range l.Values() {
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
	ks, _ := d.pairs()
	items := make([]Value, len(ks))
	copy(items, ks)
	return &List{Items: items}
}

func bValues(ev *Evaluator, args []Value) Value {
	argc("值集", args, 1, 1)
	d := mustDict(args[0], "值集()")
	_, vs := d.pairs()
	items := make([]Value, len(vs))
	copy(items, vs)
	return &List{Items: items}
}

func bItems(ev *Evaluator, args []Value) Value {
	argc("条目", args, 1, 1)
	d := mustDict(args[0], "条目()")
	ks, vs := d.pairs()
	items := make([]Value, len(ks))
	for i := range ks {
		items[i] = &List{Items: []Value{ks[i], vs[i]}}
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
	d.materialize()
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
	aks, avs := a.pairs()
	for i, k := range aks {
		d.set(k, avs[i])
	}
	bks, bvs := b.pairs()
	for i, k := range bks {
		d.set(k, bvs[i])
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
		vals := x.Values()
		out := make([]any, len(vals))
		for i, it := range vals {
			c, err := valueToJSON(it)
			if err != nil {
				return nil, err
			}
			out[i] = c
		}
		return out, nil
	case *Dict:
		out := map[string]any{}
		ksv, vsv := x.pairs()
		for i, k := range ksv {
			ks, ok := k.(string)
			if !ok {
				errf(0, "数据文本的字典键只能是文字，得到的是 %s", toText(k, true))
			}
			c, err := valueToJSON(vsv[i])
			if err != nil {
				return nil, err
			}
			out[ks] = c
		}
		return out, nil
	case *Object:
		out := map[string]any{}
		for _, name := range x.Class.FieldOrder {
			fv, _ := x.getField(name)
			c, err := valueToJSON(fv)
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
	return o.hasField(name)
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

// ============================================================
// 六书 2.1 新增标准库：继承反射 / 摘要 / Base64 / 正则 / 时间戳 / 排序按
// ============================================================

func bInstanceOf(ev *Evaluator, args []Value) Value {
	argc("属于", args, 2, 2)
	if name, ok := args[1].(string); ok {
		return ev.matchesType(args[0], name)
	}
	if cls, ok := args[1].(*Class); ok {
		o, ok := args[0].(*Object)
		if !ok {
			return false
		}
		for c := o.Class; c != nil; c = c.Parent {
			if c == cls {
				return true
			}
		}
		return false
	}
	errf(0, "属于() 的第二个参数必须是类型名文字或类，得到的是 %s", toText(args[1], true))
	return false
}

func bParentClassName(ev *Evaluator, args []Value) Value {
	argc("父类", args, 1, 1)
	o := mustObject(args[0], "父类()")
	if o.Class.Parent == nil {
		return nil
	}
	return o.Class.Parent.Name
}

func bSHA256(ev *Evaluator, args []Value) Value {
	argc("摘要", args, 1, 1)
	s := mustStr(args[0], "摘要() 的参数")
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func bBase64Encode(ev *Evaluator, args []Value) Value {
	argc("编码64", args, 1, 1)
	s := mustStr(args[0], "编码64() 的参数")
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func bBase64Decode(ev *Evaluator, args []Value) Value {
	argc("解码64", args, 1, 1)
	s := strings.TrimSpace(mustStr(args[0], "解码64() 的参数"))
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
	}
	if err != nil {
		errf(0, "解码64()：不是合法的 Base64 文字")
	}
	return string(raw)
}

func mustRegex(pattern string, fn string) *regexp.Regexp {
	re, err := regexp.Compile(pattern)
	if err != nil {
		errf(0, "%s()：正则表达式写错了：%v", fn, err)
	}
	return re
}

func bRegexMatch(ev *Evaluator, args []Value) Value {
	argc("正则匹配", args, 2, 2)
	s := mustStr(args[0], "正则匹配() 的文字")
	re := mustRegex(mustStr(args[1], "正则匹配() 的正则"), "正则匹配")
	return re.MatchString(s)
}

func bRegexFindAll(ev *Evaluator, args []Value) Value {
	argc("正则查找", args, 2, 2)
	s := mustStr(args[0], "正则查找() 的文字")
	re := mustRegex(mustStr(args[1], "正则查找() 的正则"), "正则查找")
	ms := re.FindAllString(s, -1)
	items := make([]Value, len(ms))
	for i, m := range ms {
		items[i] = m
	}
	return &List{Items: items}
}

func bRegexReplace(ev *Evaluator, args []Value) Value {
	argc("正则替换", args, 3, 3)
	s := mustStr(args[0], "正则替换() 的文字")
	re := mustRegex(mustStr(args[1], "正则替换() 的正则"), "正则替换")
	rep := mustStr(args[2], "正则替换() 的替换文字")
	return re.ReplaceAllString(s, rep)
}

func bUnixTimestamp(ev *Evaluator, args []Value) Value {
	argc("时间戳", args, 0, 0)
	return float64(time.Now().UnixMilli()) / 1000.0
}

func bSeedRand(ev *Evaluator, args []Value) Value {
	argc("设随机种子", args, 1, 1)
	rand.Seed(int64(asInt(args[0], 0, "设随机种子() 的种子")))
	return nil
}

func bSortBy(ev *Evaluator, args []Value) Value {
	argc("排序按", args, 2, 2)
	l, ok := args[0].(*List)
	if !ok {
		errf(0, "排序按() 的第一个参数必须是列表，得到的是 %s", toText(args[0], true))
	}
	cmp := args[1]
	switch cmp.(type) {
	case *UserFunc, *BoundMethod, *Builtin:
	default:
		errf(0, "排序按() 的第二个参数必须是比较函数（比如 法(甲, 乙)：甲 - 乙）")
	}
	lvals := l.Values()
	items := make([]Value, len(lvals))
	copy(items, lvals)
	sort.SliceStable(items, func(i, j int) bool {
		r := ev.callValue(cmp, []Value{items[i], items[j]}, 0)
		f, ok := asNum(r)
		if !ok {
			errf(0, "排序按() 的比较函数必须返回数字（负数排前，正数排后），得到的是 %s", toText(r, true))
		}
		return f < 0
	})
	return &List{Items: items}
}
