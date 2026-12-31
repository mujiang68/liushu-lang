package main

// ============================================================
// 六书 2.12 底层能力：固定宽度整数、线性内存/地址、结构体打包
//
// 设计原则：
//   - 固定宽度整数：显式调用 整数8/16/32/64、无符号8/16/32/64 做二补码回绕；
//     返回普通数字（float64），8/16/32 位范围可精确表示，64 位超过 2^53 需注意精度。
//   - 线性内存：解释器与原生共用同一块小端字节内存（默认基址 0x10000），
//     地址用数字表示；提供 8/16/32/64 位整数与 32/64 位浮点读写、C 风格字符串与打包结构体。
//     这是受边界检查保护的沙箱式线性内存，不暴露宿主裸指针。
//   - 结构体布局：用逗号分隔的字段类型串描述（如 "整数32,整数32,浮点64"），
//     采用紧凑打包（无填充）小端布局；结构大小/偏移/读写都可计算。
// ============================================================

import (
	"encoding/binary"
	"math"
	"math/bits"
	"strings"
	"sync"
)

func init() {
	wrap := func(name string, bits int, signed bool) {
		b2, s2 := bits, signed
		builtins[name] = func(ev *Evaluator, args []Value) Value {
			argc(name, args, 1, 1)
			return llWrapInt(mustNum(args[0], name+" 的参数"), b2, s2, name)
		}
	}
	wrap("整数8", 8, true)
	wrap("整数16", 16, true)
	wrap("整数32", 32, true)
	wrap("整数64", 64, true)
	wrap("无符号8", 8, false)
	wrap("无符号16", 16, false)
	wrap("无符号32", 32, false)
	wrap("无符号64", 64, false)

	builtins["内存重置"] = bMemReset
	builtins["内存分配"] = bMemAlloc
	builtins["地址加"] = bAddrAdd
	builtins["指针加"] = bAddrAdd
	builtins["内存写8"] = func(ev *Evaluator, args []Value) Value { return bMemWriteInt("内存写8", args, 1, true) }
	builtins["内存写16"] = func(ev *Evaluator, args []Value) Value { return bMemWriteInt("内存写16", args, 2, true) }
	builtins["内存写32"] = func(ev *Evaluator, args []Value) Value { return bMemWriteInt("内存写32", args, 4, true) }
	builtins["内存写64"] = func(ev *Evaluator, args []Value) Value { return bMemWriteInt("内存写64", args, 8, true) }
	builtins["内存读8"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读8", args, 1, true) }
	builtins["内存读16"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读16", args, 2, true) }
	builtins["内存读32"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读32", args, 4, true) }
	builtins["内存读64"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读64", args, 8, true) }
	builtins["内存读无符号8"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读无符号8", args, 1, false) }
	builtins["内存读无符号16"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读无符号16", args, 2, false) }
	builtins["内存读无符号32"] = func(ev *Evaluator, args []Value) Value { return bMemReadInt("内存读无符号32", args, 4, false) }
	builtins["内存写浮点32"] = func(ev *Evaluator, args []Value) Value { return bMemWriteFloat("内存写浮点32", args, 4) }
	builtins["内存读浮点32"] = func(ev *Evaluator, args []Value) Value { return bMemReadFloat("内存读浮点32", args, 4) }
	builtins["内存写浮点64"] = func(ev *Evaluator, args []Value) Value { return bMemWriteFloat("内存写浮点64", args, 8) }
	builtins["内存读浮点64"] = func(ev *Evaluator, args []Value) Value { return bMemReadFloat("内存读浮点64", args, 8) }
	builtins["内存写文"] = bMemWriteStr
	builtins["内存读文"] = bMemReadStr
	builtins["结构大小"] = bStructSize
	builtins["结构偏移"] = bStructOffset
	builtins["结构写"] = bStructWrite
	builtins["结构读"] = bStructRead
	builtins["对齐结构大小"] = bStructAlignedSize
	builtins["对齐结构偏移"] = bStructAlignedOffset
	builtins["对齐结构写"] = bStructAlignedWrite
	builtins["对齐结构读"] = bStructAlignedRead
	builtins["内存填充"] = bMemFill
	builtins["内存复制"] = bMemCopy
	builtins["内存比较"] = bMemCompare
	builtins["内存清零"] = bMemZero
	builtins["字节交换16"] = bSwap16
	builtins["字节交换32"] = bSwap32
	builtins["字节交换64"] = bSwap64
	builtins["浮点位32"] = bFloatBits32
	builtins["位转浮点32"] = bBitsFloat32
	builtins["浮点位64"] = bFloatBits64
	builtins["位转浮点64"] = bBitsFloat64
}

// ---------- 固定宽度整数 ----------

func llWrapInt(x float64, bits int, signed bool, name string) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		errf(0, "%s() 需要有限数字，得到的是 %s", name, fmtNum(x))
	}
	if bits == 64 {
		if signed {
			v := toInt64(x, 0, name+"() 的参数")
			return float64(v)
		}
		if x < 0 || x >= 18446744073709551616.0 {
			mod := math.Mod(math.Trunc(x), 18446744073709551616.0)
			if mod < 0 {
				mod += 18446744073709551616.0
			}
			return mod
		}
		return float64(uint64(math.Trunc(x)))
	}
	mod := math.Mod(math.Trunc(x), math.Pow(2, float64(bits)))
	if mod < 0 {
		mod += math.Pow(2, float64(bits))
	}
	if signed && mod >= math.Pow(2, float64(bits-1)) {
		mod -= math.Pow(2, float64(bits))
	}
	return mod
}

// llMatchesFixed 判断数字值是否落在指定位宽、是否有符号的整数范围内（2.15 固定宽度类型标注）。
func llMatchesFixed(v Value, bits int, signed bool) bool {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return false
	}
	if signed {
		lo := -math.Ldexp(1, bits-1)
		hi := math.Ldexp(1, bits-1)
		return f >= lo && f < hi
	}
	hi := math.Ldexp(1, bits)
	return f >= 0 && f < hi
}

// ---------- 线性内存沙箱 ----------

const (
	llMemBase    = uint64(0x10000)
	llMemMaxSize = 256 << 20 // 单次重置最多 256 MiB，防止误操作吃光内存
)

var llMem = struct {
	mu   sync.Mutex
	data []byte
	used int
}{data: make([]byte, 0)}

func llReset(n int) {
	if n < 0 || n > llMemMaxSize {
		errf(0, "内存重置() 的容量必须在 0 到 %d 字节之间，得到 %d", llMemMaxSize, n)
	}
	llMem.mu.Lock()
	llMem.data = make([]byte, n)
	llMem.used = 0
	llMem.mu.Unlock()
}

func llAlloc(n int) uint64 {
	if n < 0 {
		errf(0, "内存分配() 的字节数不能是负数")
	}
	aligned := (n + 7) &^ 7
	if aligned < 8 {
		aligned = 8
	}
	llMem.mu.Lock()
	defer llMem.mu.Unlock()
	if len(llMem.data)+aligned > llMemMaxSize {
		errf(0, "内存分配() 超出线性内存上限 %d 字节", llMemMaxSize)
	}
	start := len(llMem.data)
	llMem.data = append(llMem.data, make([]byte, aligned)...)
	llMem.used = len(llMem.data)
	return llMemBase + uint64(start)
}

func llCheck(addr uint64, size int) int {
	if addr < llMemBase || size < 0 {
		errf(0, "内存地址无效：%d（可用 内存分配() 获取地址）", addr)
	}
	off := addr - llMemBase
	llMem.mu.Lock()
	total := uint64(len(llMem.data))
	llMem.mu.Unlock()
	if off > total || uint64(size) > total-off {
		errf(0, "内存访问越界：地址 %d，长度 %d，已分配 %d 字节", addr, size, total)
	}
	return int(off)
}

func bMemReset(ev *Evaluator, args []Value) Value {
	argc("内存重置", args, 0, 1)
	n := 0
	if len(args) == 1 {
		n = asInt(args[0], 0, "内存重置() 的容量")
	}
	llReset(n)
	return float64(0)
}

func bMemAlloc(ev *Evaluator, args []Value) Value {
	argc("内存分配", args, 1, 1)
	n := asInt(args[0], 0, "内存分配() 的字节数")
	return float64(llAlloc(n))
}

func bAddrAdd(ev *Evaluator, args []Value) Value {
	argc("地址加", args, 2, 2)
	base := toInt64(args[0], 0, "地址加() 的地址")
	off := toInt64(args[1], 0, "地址加() 的偏移")
	return float64(base + off)
}

func bMemWriteInt(name string, args []Value, size int, signed bool) Value {
	argc(name, args, 2, 2)
	addr := uint64(toInt64(args[0], 0, name+"() 的地址"))
	off := llCheck(addr, size)
	v := toInt64(args[1], 0, name+"() 的值")
	llMem.mu.Lock()
	defer llMem.mu.Unlock()
	switch size {
	case 1:
		llMem.data[off] = byte(v)
	case 2:
		binary.LittleEndian.PutUint16(llMem.data[off:], uint16(v))
	case 4:
		binary.LittleEndian.PutUint32(llMem.data[off:], uint32(v))
	case 8:
		binary.LittleEndian.PutUint64(llMem.data[off:], uint64(v))
	}
	return nil
}

func bMemReadInt(name string, args []Value, size int, signed bool) Value {
	argc(name, args, 1, 1)
	addr := uint64(toInt64(args[0], 0, name+"() 的地址"))
	off := llCheck(addr, size)
	llMem.mu.Lock()
	defer llMem.mu.Unlock()
	switch size {
	case 1:
		if signed {
			return float64(int8(llMem.data[off]))
		}
		return float64(llMem.data[off])
	case 2:
		u := binary.LittleEndian.Uint16(llMem.data[off:])
		if signed {
			return float64(int16(u))
		}
		return float64(u)
	case 4:
		u := binary.LittleEndian.Uint32(llMem.data[off:])
		if signed {
			return float64(int32(u))
		}
		return float64(u)
	case 8:
		u := binary.LittleEndian.Uint64(llMem.data[off:])
		if signed {
			return float64(int64(u))
		}
		return float64(u)
	}
	return float64(0)
}

func bMemWriteFloat(name string, args []Value, size int) Value {
	argc(name, args, 2, 2)
	addr := uint64(toInt64(args[0], 0, name+"() 的地址"))
	off := llCheck(addr, size)
	f := mustNum(args[1], name+"() 的值")
	llMem.mu.Lock()
	defer llMem.mu.Unlock()
	if size == 4 {
		binary.LittleEndian.PutUint32(llMem.data[off:], math.Float32bits(float32(f)))
	} else {
		binary.LittleEndian.PutUint64(llMem.data[off:], math.Float64bits(f))
	}
	return nil
}

func bMemReadFloat(name string, args []Value, size int) Value {
	argc(name, args, 1, 1)
	addr := uint64(toInt64(args[0], 0, name+"() 的地址"))
	off := llCheck(addr, size)
	llMem.mu.Lock()
	defer llMem.mu.Unlock()
	if size == 4 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(llMem.data[off:])))
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(llMem.data[off:]))
}

func bMemWriteStr(ev *Evaluator, args []Value) Value {
	argc("内存写文", args, 2, 2)
	addr := uint64(toInt64(args[0], 0, "内存写文() 的地址"))
	s, ok := args[1].(string)
	if !ok {
		errf(0, "内存写文() 的值必须是文字，得到的是 %s", toText(args[1], true))
	}
	need := len(s) + 1
	off := llCheck(addr, need)
	llMem.mu.Lock()
	copy(llMem.data[off:], []byte(s))
	llMem.data[off+len(s)] = 0
	llMem.mu.Unlock()
	return float64(len(s))
}

func bMemReadStr(ev *Evaluator, args []Value) Value {
	argc("内存读文", args, 1, 1)
	addr := uint64(toInt64(args[0], 0, "内存读文() 的地址"))
	off := llCheck(addr, 1)
	llMem.mu.Lock()
	data := llMem.data[off:]
	end := 0
	for end < len(data) && data[end] != 0 && end < 1<<20 {
		end++
	}
	s := string(data[:end])
	llMem.mu.Unlock()
	return s
}

// ---------- 结构体打包布局 ----------

func llLayoutKinds(layout string, fn string) []string {
	norm := strings.ReplaceAll(layout, "，", ",")
	parts := strings.Split(norm, ",")
	kinds := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			errf(0, "%s() 的布局「%s」里有空字段", fn, layout)
		}
		if _, ok := llKindSize(p); !ok {
			errf(0, "%s() 不认识的字段类型「%s」；可用：整数8/16/32/64、无符号8/16/32/64、浮点32/64", fn, p)
		}
		kinds = append(kinds, p)
	}
	if len(kinds) == 0 {
		errf(0, "%s() 的布局不能为空", fn)
	}
	return kinds
}

func llKindSize(kind string) (int, bool) {
	switch kind {
	case "整数8", "无符号8":
		return 1, true
	case "整数16", "无符号16":
		return 2, true
	case "整数32", "无符号32", "浮点32":
		return 4, true
	case "整数64", "无符号64", "浮点64":
		return 8, true
	}
	return 0, false
}

func bStructSize(ev *Evaluator, args []Value) Value {
	argc("结构大小", args, 1, 1)
	s, ok := args[0].(string)
	if !ok {
		errf(0, "结构大小() 的布局必须是文字，如 \"整数32,浮点64\"")
	}
	total := 0
	for _, k := range llLayoutKinds(s, "结构大小") {
		sz, _ := llKindSize(k)
		total += sz
	}
	return float64(total)
}

func bStructOffset(ev *Evaluator, args []Value) Value {
	argc("结构偏移", args, 2, 2)
	s, ok := args[0].(string)
	if !ok {
		errf(0, "结构偏移() 的布局必须是文字")
	}
	kinds := llLayoutKinds(s, "结构偏移")
	idx := asInt(args[1], 0, "结构偏移() 的字段序号")
	if idx < 0 || idx >= len(kinds) {
		errf(0, "结构偏移() 的字段序号 %d 越界（共 %d 个字段，从 0 开始）", idx, len(kinds))
	}
	off := 0
	for i := 0; i < idx; i++ {
		sz, _ := llKindSize(kinds[i])
		off += sz
	}
	return float64(off)
}

func llWriteKind(kind string, addr uint64, v Value, fn string) {
	switch kind {
	case "整数8", "整数16", "整数32", "整数64":
		size, _ := llKindSize(kind)
		bMemWriteInt(fn, []Value{float64(addr), v}, size, true)
	case "无符号8", "无符号16", "无符号32", "无符号64":
		size, _ := llKindSize(kind)
		bMemWriteInt(fn, []Value{float64(addr), v}, size, false)
	case "浮点32":
		bMemWriteFloat(fn, []Value{float64(addr), v}, 4)
	case "浮点64":
		bMemWriteFloat(fn, []Value{float64(addr), v}, 8)
	}
}

func llReadKind(kind string, addr uint64, fn string) Value {
	switch kind {
	case "整数8", "整数16", "整数32", "整数64":
		size, _ := llKindSize(kind)
		return bMemReadInt(fn, []Value{float64(addr)}, size, true)
	case "无符号8", "无符号16", "无符号32", "无符号64":
		size, _ := llKindSize(kind)
		return bMemReadInt(fn, []Value{float64(addr)}, size, false)
	case "浮点32":
		return bMemReadFloat(fn, []Value{float64(addr)}, 4)
	case "浮点64":
		return bMemReadFloat(fn, []Value{float64(addr)}, 8)
	}
	return nil
}

func bStructWrite(ev *Evaluator, args []Value) Value {
	argc("结构写", args, 3, 3)
	layout, ok := args[0].(string)
	if !ok {
		errf(0, "结构写() 的布局必须是文字")
	}
	kinds := llLayoutKinds(layout, "结构写")
	base := uint64(toInt64(args[1], 0, "结构写() 的地址"))
	vals, ok := args[2].(*List)
	if !ok {
		errf(0, "结构写() 的值必须是列表，得到的是 %s", toText(args[2], true))
	}
	if vals.Len() != len(kinds) {
		errf(0, "结构写() 需要 %d 个字段值，给了 %d 个", len(kinds), vals.Len())
	}
	off := 0
	for i, k := range kinds {
		sz, _ := llKindSize(k)
		llWriteKind(k, base+uint64(off), vals.Pick(i), "结构写")
		off += sz
	}
	return float64(off)
}

func bStructRead(ev *Evaluator, args []Value) Value {
	argc("结构读", args, 2, 2)
	layout, ok := args[0].(string)
	if !ok {
		errf(0, "结构读() 的布局必须是文字")
	}
	kinds := llLayoutKinds(layout, "结构读")
	base := uint64(toInt64(args[1], 0, "结构读() 的地址"))
	out := &List{Items: make([]Value, 0, len(kinds))}
	off := 0
	for _, k := range kinds {
		sz, _ := llKindSize(k)
		out.AppendVal(llReadKind(k, base+uint64(off), "结构读"))
		off += sz
	}
	return out
}

// ---------- 自然对齐结构体布局（C ABI 风格） ----------

func llAlignUp(n, align int) int {
	if align <= 1 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

func llFieldAlign(kind string) int {
	sz, _ := llKindSize(kind)
	if sz > 8 {
		return 8
	}
	return sz
}

func llAlignedOffsets(kinds []string) ([]int, int) {
	offs := make([]int, len(kinds))
	off := 0
	maxAlign := 1
	for i, k := range kinds {
		a := llFieldAlign(k)
		if a > maxAlign {
			maxAlign = a
		}
		off = llAlignUp(off, a)
		offs[i] = off
		sz, _ := llKindSize(k)
		off += sz
	}
	total := llAlignUp(off, maxAlign)
	return offs, total
}

func bStructAlignedSize(ev *Evaluator, args []Value) Value {
	argc("对齐结构大小", args, 1, 1)
	s, ok := args[0].(string)
	if !ok {
		errf(0, "对齐结构大小() 的布局必须是文字，如 \"整数8,整数32,浮点64\"")
	}
	kinds := llLayoutKinds(s, "对齐结构大小")
	_, total := llAlignedOffsets(kinds)
	return float64(total)
}

func bStructAlignedOffset(ev *Evaluator, args []Value) Value {
	argc("对齐结构偏移", args, 2, 2)
	s, ok := args[0].(string)
	if !ok {
		errf(0, "对齐结构偏移() 的布局必须是文字")
	}
	kinds := llLayoutKinds(s, "对齐结构偏移")
	idx := asInt(args[1], 0, "对齐结构偏移() 的字段序号")
	if idx < 0 || idx >= len(kinds) {
		errf(0, "对齐结构偏移() 的字段序号 %d 越界（共 %d 个字段，从 0 开始）", idx, len(kinds))
	}
	offs, _ := llAlignedOffsets(kinds)
	return float64(offs[idx])
}

func bStructAlignedWrite(ev *Evaluator, args []Value) Value {
	argc("对齐结构写", args, 3, 3)
	layout, ok := args[0].(string)
	if !ok {
		errf(0, "对齐结构写() 的布局必须是文字")
	}
	kinds := llLayoutKinds(layout, "对齐结构写")
	base := uint64(toInt64(args[1], 0, "对齐结构写() 的地址"))
	vals, ok := args[2].(*List)
	if !ok {
		errf(0, "对齐结构写() 的值必须是列表，得到的是 %s", toText(args[2], true))
	}
	if vals.Len() != len(kinds) {
		errf(0, "对齐结构写() 需要 %d 个字段值，给了 %d 个", len(kinds), vals.Len())
	}
	offs, total := llAlignedOffsets(kinds)
	// 先按总大小做一次边界检查，避免字段写到越界一半才报错
	_ = llCheck(base, total)
	for i, k := range kinds {
		llWriteKind(k, base+uint64(offs[i]), vals.Pick(i), "对齐结构写")
	}
	return float64(total)
}

func bStructAlignedRead(ev *Evaluator, args []Value) Value {
	argc("对齐结构读", args, 2, 2)
	layout, ok := args[0].(string)
	if !ok {
		errf(0, "对齐结构读() 的布局必须是文字")
	}
	kinds := llLayoutKinds(layout, "对齐结构读")
	base := uint64(toInt64(args[1], 0, "对齐结构读() 的地址"))
	offs, total := llAlignedOffsets(kinds)
	_ = llCheck(base, total)
	out := &List{Items: make([]Value, 0, len(kinds))}
	for i, k := range kinds {
		out.AppendVal(llReadKind(k, base+uint64(offs[i]), "对齐结构读"))
	}
	return out
}

// ---------- 内存块操作 ----------

func bMemFill(ev *Evaluator, args []Value) Value {
	argc("内存填充", args, 3, 3)
	addr := uint64(toInt64(args[0], 0, "内存填充() 的地址"))
	val := asInt(args[1], 0, "内存填充() 的字节值")
	n := asInt(args[2], 0, "内存填充() 的长度")
	if n < 0 {
		errf(0, "内存填充() 的长度不能是负数")
	}
	off := llCheck(addr, n)
	b := byte(val)
	llMem.mu.Lock()
	for i := 0; i < n; i++ {
		llMem.data[off+i] = b
	}
	llMem.mu.Unlock()
	return float64(n)
}

func bMemZero(ev *Evaluator, args []Value) Value {
	argc("内存清零", args, 2, 2)
	addr := uint64(toInt64(args[0], 0, "内存清零() 的地址"))
	n := asInt(args[1], 0, "内存清零() 的长度")
	if n < 0 {
		errf(0, "内存清零() 的长度不能是负数")
	}
	off := llCheck(addr, n)
	llMem.mu.Lock()
	for i := 0; i < n; i++ {
		llMem.data[off+i] = 0
	}
	llMem.mu.Unlock()
	return float64(n)
}

func bMemCopy(ev *Evaluator, args []Value) Value {
	argc("内存复制", args, 3, 3)
	dst := uint64(toInt64(args[0], 0, "内存复制() 的目标地址"))
	src := uint64(toInt64(args[1], 0, "内存复制() 的源地址"))
	n := asInt(args[2], 0, "内存复制() 的长度")
	if n < 0 {
		errf(0, "内存复制() 的长度不能是负数")
	}
	doff := llCheck(dst, n)
	soff := llCheck(src, n)
	llMem.mu.Lock()
	copy(llMem.data[doff:doff+n], llMem.data[soff:soff+n])
	llMem.mu.Unlock()
	return float64(n)
}

func bMemCompare(ev *Evaluator, args []Value) Value {
	argc("内存比较", args, 3, 3)
	a := uint64(toInt64(args[0], 0, "内存比较() 的第一个地址"))
	b := uint64(toInt64(args[1], 0, "内存比较() 的第二个地址"))
	n := asInt(args[2], 0, "内存比较() 的长度")
	if n < 0 {
		errf(0, "内存比较() 的长度不能是负数")
	}
	aoff := llCheck(a, n)
	boff := llCheck(b, n)
	llMem.mu.Lock()
	for i := 0; i < n; i++ {
		x, y := llMem.data[aoff+i], llMem.data[boff+i]
		if x < y {
			llMem.mu.Unlock()
			return float64(-1)
		}
		if x > y {
			llMem.mu.Unlock()
			return float64(1)
		}
	}
	llMem.mu.Unlock()
	return float64(0)
}

// ---------- 字节序与位重解释 ----------

func bSwap16(ev *Evaluator, args []Value) Value {
	argc("字节交换16", args, 1, 1)
	v := uint16(toInt64(args[0], 0, "字节交换16() 的数值"))
	return float64(bits.ReverseBytes16(v))
}

func bSwap32(ev *Evaluator, args []Value) Value {
	argc("字节交换32", args, 1, 1)
	v := uint32(toInt64(args[0], 0, "字节交换32() 的数值"))
	return float64(bits.ReverseBytes32(v))
}

func bSwap64(ev *Evaluator, args []Value) Value {
	argc("字节交换64", args, 1, 1)
	v := uint64(toInt64(args[0], 0, "字节交换64() 的数值"))
	return float64(bits.ReverseBytes64(v))
}

func bFloatBits32(ev *Evaluator, args []Value) Value {
	argc("浮点位32", args, 1, 1)
	f := mustNum(args[0], "浮点位32() 的数值")
	return float64(math.Float32bits(float32(f)))
}

func bBitsFloat32(ev *Evaluator, args []Value) Value {
	argc("位转浮点32", args, 1, 1)
	u := uint32(toInt64(args[0], 0, "位转浮点32() 的整数位"))
	return float64(math.Float32frombits(u))
}

func bFloatBits64(ev *Evaluator, args []Value) Value {
	argc("浮点位64", args, 1, 1)
	f := mustNum(args[0], "浮点位64() 的数值")
	return float64(math.Float64bits(f))
}

func bBitsFloat64(ev *Evaluator, args []Value) Value {
	argc("位转浮点64", args, 1, 1)
	u := uint64(toInt64(args[0], 0, "位转浮点64() 的整数位"))
	return math.Float64frombits(u)
}
