package main

// 六书 3.0 自研原生后端：x86-64 机器码直出 + Linux ELF64 静态可执行文件封装。
//
// 这一层完全不生成 Go/C/Rust 源码，不调用外部汇编器/编译器/链接器：
//   - 六书 IR（ir3.go） -> 本文件手写的 x86-64 编码器 -> 代码段/只读数据段 -> ELF64 文件头 + 程序头；
//   - 运行时只使用 Linux 系统调用（write=1、exit=60），不依赖 libc、Go runtime。
//
// 第一阶段目标：先把「六书源码 -> 自研 IR -> 自研机器码 -> 独立 ELF 二进制」整条链路打通。

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

const (
	rax3  = 0
	rcx3  = 1
	rdx3  = 2
	rbx3  = 3
	rsp3  = 4
	rbp3  = 5
	rsi3  = 6
	rdi3  = 7
	r8_3  = 8
	r9_3  = 9
	r10_3 = 10
	r11_3 = 11
)

type x64FixLocal3 struct {
	off, end int
	label    string
}

type x64FixSym3 struct {
	off, end int
	sym      string
}

type x64Asm3 struct {
	buf      []byte
	labels   map[string]int
	fixLocal []x64FixLocal3
	fixSym   []x64FixSym3
	labelSeq int
}

func newX64Asm3() *x64Asm3 {
	return &x64Asm3{labels: map[string]int{}}
}

func (a *x64Asm3) emit(bs ...byte) { a.buf = append(a.buf, bs...) }
func (a *x64Asm3) emitU32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	a.buf = append(a.buf, b[:]...)
}
func (a *x64Asm3) emitU64(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	a.buf = append(a.buf, b[:]...)
}
func (a *x64Asm3) label(name string) {
	if _, dup := a.labels[name]; dup {
		panic(fmt.Sprintf("x64 标号重复：%s", name))
	}
	a.labels[name] = len(a.buf)
}
func (a *x64Asm3) newLocal(prefix string) string {
	a.labelSeq++
	return fmt.Sprintf("%s3_%d", prefix, a.labelSeq)
}

func rexW3(r, b int) byte {
	rex := byte(0x48)
	if r >= 8 {
		rex |= 4
	}
	if b >= 8 {
		rex |= 1
	}
	return rex
}

// movRegImm64: mov reg, imm64（REX.W + B8+rd）。
func (a *x64Asm3) movRegImm64(reg int, imm int64) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, byte(0xB8+(reg&7)))
	a.emitU64(uint64(imm))
}

// movRR: mov dst, src（89 /r，r/m=dst，reg=src）。
func (a *x64Asm3) movRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x89, byte(0xC0|((src&7)<<3)|(dst&7)))
}

// movRM: mov reg, [base+disp]（8B /r）。
func (a *x64Asm3) movRM(reg, base int, disp int32) {
	a.emit(rexW3(reg, base), 0x8B)
	a.emitModRM3(reg, base, disp)
}

// movMR: mov [base+disp], reg（89 /r，r/m=base，reg=reg）。
func (a *x64Asm3) movMR(base int, disp int32, reg int) {
	a.emit(rexW3(reg, base), 0x89)
	a.emitModRM3(reg, base, disp)
}

func (a *x64Asm3) emitModRM3(reg, base int, disp int32) {
	lowBase := base & 7
	if lowBase == 4 {
		panic("x64 后端暂不支持以 rsp/r12 为基址的编码")
	}
	if disp == 0 && lowBase != 5 {
		a.emit(byte(((reg & 7) << 3) | lowBase))
		return
	}
	if disp >= -128 && disp <= 127 {
		a.emit(byte(0x40|((reg&7)<<3)|lowBase), byte(int8(disp)))
		return
	}
	a.emit(byte(0x80 | ((reg & 7) << 3) | lowBase))
	a.emitU32(uint32(disp))
}

// leaRbp: lea reg, [rbp+disp8]（8D /r）。
func (a *x64Asm3) leaRbp(reg int, disp int32) {
	a.emit(rexW3(reg, 0), 0x8D, byte(0x45|((reg&7)<<3)), byte(int8(disp)))
}

// leaRipSym: lea reg, [rip+sym]（8D /r，mod=00 rm=101）。
func (a *x64Asm3) leaRipSym(reg int, sym string) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 4
	}
	a.emit(rex, 0x8D, byte(0x05|((reg&7)<<3)))
	off := len(a.buf)
	a.emitU32(0)
	a.fixSym = append(a.fixSym, x64FixSym3{off: off, end: len(a.buf), sym: sym})
}

func (a *x64Asm3) addRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x01, byte(0xC0|((src&7)<<3)|(dst&7)))
}
func (a *x64Asm3) subRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x29, byte(0xC0|((src&7)<<3)|(dst&7)))
}
func (a *x64Asm3) xorRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x31, byte(0xC0|((src&7)<<3)|(dst&7)))
}
func (a *x64Asm3) andRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x21, byte(0xC0|((src&7)<<3)|(dst&7)))
}
func (a *x64Asm3) notReg(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xF7, byte(0xD0|(reg&7)))
}
func (a *x64Asm3) shlCL(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xD3, byte(0xE0|(reg&7)))
}
func (a *x64Asm3) sarCL(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xD3, byte(0xF8|(reg&7)))
}
func (a *x64Asm3) imulRR(dst, src int) {
	// imul dst, src：0F AF /r，reg=dst，r/m=src。
	a.emit(rexW3(dst, src), 0x0F, 0xAF, byte(0xC0|((dst&7)<<3)|(src&7)))
}
func (a *x64Asm3) cmpRR(aReg, bReg int) {
	// cmp a, b：39 /r，r/m=a，reg=b（算 a-b）。
	a.emit(rexW3(bReg, aReg), 0x39, byte(0xC0|((bReg&7)<<3)|(aReg&7)))
}
func (a *x64Asm3) testRR(aReg, bReg int) {
	a.emit(rexW3(bReg, aReg), 0x85, byte(0xC0|((bReg&7)<<3)|(aReg&7)))
}
func (a *x64Asm3) negReg(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xF7, byte(0xD8|(reg&7))) // F7 /3
}
func (a *x64Asm3) setccAl(cc byte) { a.emit(0x0F, 0x90|cc, 0xC0) }
func (a *x64Asm3) movzxEaxAl()     { a.emit(0x0F, 0xB6, 0xC0) }

func (a *x64Asm3) addImm8(reg int, imm int8) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0x83, byte(0xC0|(reg&7)), byte(imm))
}
func (a *x64Asm3) decReg(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xFF, byte(0xC8|(reg&7)))
}
func (a *x64Asm3) pushRbp()   { a.emit(0x55) }
func (a *x64Asm3) popRbp()    { a.emit(0x5D) }
func (a *x64Asm3) ret()       { a.emit(0xC3) }
func (a *x64Asm3) syscall()   { a.emit(0x0F, 0x05) }
func (a *x64Asm3) movRbpRsp() { a.emit(0x48, 0x89, 0xE5) }
func (a *x64Asm3) movRspRbp() { a.emit(0x48, 0x89, 0xEC) }
func (a *x64Asm3) subRspImm32(n int) {
	a.emit(0x48, 0x81, 0xEC)
	a.emitU32(uint32(n))
}
func (a *x64Asm3) addRegImm32(reg int, imm int32) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0x81, byte(0xC0|(reg&7)))
	a.emitU32(uint32(imm))
}
func (a *x64Asm3) andRegImm32(reg int, imm uint32) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0x81, byte(0xE0|(reg&7)))
	a.emitU32(imm)
}
func (a *x64Asm3) cmpRegImm32(reg int, imm int32) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0x81, byte(0xF8|(reg&7)))
	a.emitU32(uint32(imm))
}
func (a *x64Asm3) incReg(reg int) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xFF, byte(0xC0|(reg&7)))
}
func (a *x64Asm3) shlRegImm(reg int, imm byte) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xC1, byte(0xE0|(reg&7)), imm)
}
func (a *x64Asm3) shrRegImm(reg int, imm byte) {
	rex := byte(0x48)
	if reg >= 8 {
		rex |= 1
	}
	a.emit(rex, 0xC1, byte(0xE8|(reg&7)), imm)
}
func (a *x64Asm3) orRR(dst, src int) {
	a.emit(rexW3(src, dst), 0x09, byte(0xC0|((src&7)<<3)|(dst&7)))
}
func (a *x64Asm3) leaDisp(reg, base int, disp int32) {
	a.emit(rexW3(reg, base), 0x8D)
	a.emitModRM3(reg, base, disp)
}
func (a *x64Asm3) movzxByteReg(reg, base int, disp int32) {
	rex := byte(0)
	if reg >= 8 {
		rex |= 4
	}
	if base >= 8 {
		rex |= 1
	}
	if rex != 0 {
		a.emit(0x40 | rex)
	}
	a.emit(0x0F, 0xB6)
	a.emitModRM3(reg, base, disp)
}
func (a *x64Asm3) movBytePtrReg(base int, disp int32, src int) {
	rex := byte(0)
	if src >= 8 {
		rex |= 4
	}
	if base >= 8 {
		rex |= 1
	}
	if rex != 0 {
		a.emit(0x40 | rex)
	}
	a.emit(0x88)
	a.emitModRM3(src, base, disp)
}
func (a *x64Asm3) movBytePtrImm(base int, disp int32, imm byte) {
	rex := byte(0)
	if base >= 8 {
		rex |= 1
	}
	if rex != 0 {
		a.emit(0x40 | rex)
	}
	a.emit(0xC6)
	a.emitModRM3(0, base, disp)
	a.emit(imm)
}
func (a *x64Asm3) repMovsb() { a.emit(0xF3, 0xA4) }
func (a *x64Asm3) movRegImm32(reg int, imm uint32) {
	rex := byte(0)
	if reg >= 8 {
		rex |= 1
	}
	if rex != 0 {
		a.emit(0x40 | rex)
	}
	a.emit(0xB8 + byte(reg&7))
	a.emitU32(imm)
}

func (a *x64Asm3) jmpLabel(label string) {
	a.emit(0xE9)
	off := len(a.buf)
	a.emitU32(0)
	a.fixLocal = append(a.fixLocal, x64FixLocal3{off: off, end: len(a.buf), label: label})
}
func (a *x64Asm3) jccLabel(cc byte, label string) {
	a.emit(0x0F, 0x80|cc)
	off := len(a.buf)
	a.emitU32(0)
	a.fixLocal = append(a.fixLocal, x64FixLocal3{off: off, end: len(a.buf), label: label})
}
func (a *x64Asm3) callLabel(label string) {
	a.emit(0xE8)
	off := len(a.buf)
	a.emitU32(0)
	a.fixLocal = append(a.fixLocal, x64FixLocal3{off: off, end: len(a.buf), label: label})
}

// 条件码：setcc/jcc 使用的 cc 值。
const (
	ccE3  = 0x4 // ==
	ccNE3 = 0x5 // !=
	ccB3  = 0x2
	ccAE3 = 0x3
	ccL3  = 0xC // <
	ccGE3 = 0xD // >=
	ccLE3 = 0xE // <=
	ccG3  = 0xF // >
)

// 字节级指令（用于运行时小函数）：
//
//	mov byte [rsi], imm8  -> C6 06 ib
//	mov byte [rsi], dl    -> 88 16
//	add dl, imm8          -> 80 C2 ib
//	xor edx, edx          -> 31 D2
//	xor edi, edi          -> 31 FF
//	div rcx               -> 48 F7 F1
//	cqo                   -> 48 99
func (a *x64Asm3) movBytePtrRSIImm(imm byte) { a.emit(0xC6, 0x06, imm) }
func (a *x64Asm3) movBytePtrRSIDL()          { a.emit(0x88, 0x16) }
func (a *x64Asm3) addDLImm(imm byte)         { a.emit(0x80, 0xC2, imm) }
func (a *x64Asm3) xorEdxEdx()                { a.emit(0x31, 0xD2) }
func (a *x64Asm3) xorEdiEdi()                { a.emit(0x31, 0xFF) }
func (a *x64Asm3) divRcx()                   { a.emit(0x48, 0xF7, 0xF1) }
func (a *x64Asm3) cqo()                      { a.emit(0x48, 0x99) }

type ir3StrEntry struct {
	label string
	text  string
	off   int // rodata 内偏移（相对 rodata 起点）
}

type ir3StrTable struct {
	byText map[string]string
	items  []ir3StrEntry
}

func newIR3StrTable() *ir3StrTable {
	return &ir3StrTable{byText: map[string]string{}}
}
func (t *ir3StrTable) intern(s string) string {
	if l, ok := t.byText[s]; ok {
		return l
	}
	l := fmt.Sprintf("str3_%d", len(t.items))
	t.byText[s] = l
	t.items = append(t.items, ir3StrEntry{label: l, text: s})
	return l
}

type ir3ELFImage struct {
	Bytes      []byte
	CodeBytes  int
	RODataSize int
	DataSize   int
	EntryVaddr uint64
	InstrCount int
	Globals    int
}

func alignUp3(n, a int) int { return (n + a - 1) &^ (a - 1) }

// assembleNative3 把 IR 模块直接编成 Linux x86-64 ELF64 可执行文件（无外部工具）。
func assembleNative3(m *ir3Module) (*ir3ELFImage, error) {
	asm := newX64Asm3()
	st := newIR3StrTable()
	usesHeap := m.UsesHeap

	// 运行时固定文字先登记，保证 helper 里可以直接引用。
	strTrue := st.intern("真")
	strFalse := st.intern("假")
	strNL := st.intern("\n")
	strDash := st.intern("-")

	// 函数/主程序代码区。
	fnLabels := map[string]string{}
	for i, f := range m.Funcs {
		fnLabels[f.Name] = fmt.Sprintf("fn3_%d", i)
	}

	instrCount := 0
	emitFunc := func(f *ir3Func, startLabel string) error {
		slots := len(f.LocalTypes) + len(f.VTypes)
		frame := alignUp3(maxInt3(slots*8, 8), 16)
		asm.label(startLabel)
		asm.pushRbp()
		asm.movRbpRsp()
		asm.subRspImm32(frame)
		// 参数从寄存器落到局部槽（自研调用约定：rdi,rsi,rdx,rcx,r8,r9）。
		argRegs := []int{rdi3, rsi3, rdx3, rcx3, r8_3, r9_3}
		for i := range f.Params {
			if i >= len(argRegs) {
				return fmt.Errorf("函数「%s」参数超过 6 个，3.0 第一阶段暂不支持", f.Name)
			}
			asm.movMR(rbp3, int32(-8*(i+1)), argRegs[i])
		}
		slotOff := func(slot int) int32 { return int32(-8 * (slot + 1)) }
		vregOff := func(reg int) int32 {
			slot := len(f.LocalTypes) + reg
			return slotOff(slot)
		}

		for _, ins := range f.Instrs {
			instrCount++
			loadA := func() { asm.movRM(rax3, rbp3, vregOff(ins.A)) }
			loadB := func() { asm.movRM(rcx3, rbp3, vregOff(ins.B)) }
			loadC := func() { asm.movRM(rdx3, rbp3, vregOff(ins.C)) }
			storeD := func(reg int) {
				if ins.Dst >= 0 {
					asm.movMR(rbp3, vregOff(ins.Dst), reg)
				}
			}
			switch ins.Op {
			case op3Const:
				asm.movRegImm64(rax3, ins.Imm)
				storeD(rax3)
			case op3ConstStr:
				asm.leaRipSym(rax3, st.intern(ins.Sym))
				storeD(rax3)
			case op3LoadLocal:
				asm.movRM(rax3, rbp3, slotOff(ins.A))
				storeD(rax3)
			case op3StoreLocal:
				asm.movRM(rax3, rbp3, vregOff(ins.B))
				asm.movMR(rbp3, slotOff(ins.A), rax3)
			case op3LoadGlobal:
				gix := m.GlobalIx[ins.Sym]
				asm.leaRipSym(rax3, "glob3_"+ins.Sym)
				asm.movRM(rcx3, rax3, 0)
				_ = gix
				storeD(rcx3)
			case op3StoreGlobal:
				asm.leaRipSym(rcx3, "glob3_"+ins.Sym)
				asm.movRM(rax3, rbp3, vregOff(ins.A))
				asm.movMR(rcx3, 0, rax3)
			case op3Add, op3Sub, op3Mul:
				loadA()
				loadB()
				switch ins.Op {
				case op3Add:
					asm.addRR(rax3, rcx3)
				case op3Sub:
					asm.subRR(rax3, rcx3)
				case op3Mul:
					asm.imulRR(rax3, rcx3)
				}
				storeD(rax3)
			case op3Mod:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_mod")
				storeD(rax3)
			case op3DivFloor:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_floordiv")
				storeD(rax3)
			case op3Neg:
				loadA()
				asm.negReg(rax3)
				storeD(rax3)
			case op3BitNot:
				loadA()
				asm.notReg(rax3)
				storeD(rax3)
			case op3BitAnd, op3BitOr, op3BitXor:
				loadA()
				loadB()
				switch ins.Op {
				case op3BitAnd:
					asm.andRR(rax3, rcx3)
				case op3BitOr:
					asm.orRR(rax3, rcx3)
				case op3BitXor:
					asm.xorRR(rax3, rcx3)
				}
				storeD(rax3)
			case op3Shl:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_shift_left")
				storeD(rax3)
			case op3Shr:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_shift_right")
				storeD(rax3)
			case op3ToBool:
				loadA()
				asm.testRR(rax3, rax3)
				asm.setccAl(ccNE3)
				asm.movzxEaxAl()
				storeD(rax3)
			case op3Not:
				loadA()
				asm.testRR(rax3, rax3)
				asm.setccAl(ccE3)
				asm.movzxEaxAl()
				storeD(rax3)
			case op3Eq, op3Ne, op3Lt, op3Le, op3Gt, op3Ge:
				loadA()
				loadB()
				asm.cmpRR(rax3, rcx3)
				cc := byte(0)
				switch ins.Op {
				case op3Eq:
					cc = ccE3
				case op3Ne:
					cc = ccNE3
				case op3Lt:
					cc = ccL3
				case op3Le:
					cc = ccLE3
				case op3Gt:
					cc = ccG3
				case op3Ge:
					cc = ccGE3
				}
				asm.setccAl(cc)
				asm.movzxEaxAl()
				storeD(rax3)
			case op3Label:
				asm.label(fmt.Sprintf("%s_L%d", startLabel, ins.Label))
			case op3Jump:
				asm.jmpLabel(fmt.Sprintf("%s_L%d", startLabel, ins.Label))
			case op3JumpIfZero:
				loadA()
				asm.testRR(rax3, rax3)
				asm.jccLabel(ccE3, fmt.Sprintf("%s_L%d", startLabel, ins.Label))
			case op3JumpIfNotZero:
				loadA()
				asm.testRR(rax3, rax3)
				asm.jccLabel(ccNE3, fmt.Sprintf("%s_L%d", startLabel, ins.Label))
			case op3Call:
				if len(ins.Args) > 6 {
					return fmt.Errorf("调用「%s」参数超过 6 个，3.0 第一阶段暂不支持", ins.Func)
				}
				argRegs := []int{rdi3, rsi3, rdx3, rcx3, r8_3, r9_3}
				// 先把每个参数从栈槽读进目标寄存器。因为所有虚拟寄存器都在栈槽里，
				// 依次加载不会互相覆盖。
				for i, a := range ins.Args {
					asm.movRM(argRegs[i], rbp3, vregOff(a))
				}
				lbl, ok := fnLabels[ins.Func]
				if !ok {
					return fmt.Errorf("内部错误：调用了未知函数标签「%s」", ins.Func)
				}
				asm.callLabel(lbl)
				if ins.Dst >= 0 {
					asm.movMR(rbp3, vregOff(ins.Dst), rax3)
				}
			case op3Ret:
				if f.IsMain {
					asm.jmpLabel("ls3_exit")
				} else {
					if ins.A >= 0 {
						asm.movRM(rax3, rbp3, vregOff(ins.A))
					}
					asm.movRspRbp()
					asm.popRbp()
					asm.ret()
				}
			case op3PrintInt:
				asm.movRM(rdi3, rbp3, vregOff(ins.A))
				asm.callLabel("ls3_print_int")
			case op3PrintBool:
				asm.movRM(rdi3, rbp3, vregOff(ins.A))
				asm.callLabel("ls3_print_bool")
			case op3PrintStr:
				asm.leaRipSym(rdi3, st.intern(ins.Sym))
				asm.callLabel("ls3_print_str_ptr")
			case op3PrintStrPtr:
				asm.movRM(rdi3, rbp3, vregOff(ins.A))
				asm.callLabel("ls3_print_str_ptr")
			case op3PrintNL:
				asm.leaRipSym(rdi3, strNL)
				asm.callLabel("ls3_print_str_ptr")
			case op3Abs:
				loadA()
				lblDone := asm.newLocal("abs_done")
				asm.testRR(rax3, rax3)
				asm.jccLabel(ccGE3, lblDone)
				asm.negReg(rax3)
				asm.label(lblDone)
				storeD(rax3)
			case op3StrConcat:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_str_concat")
				storeD(rax3)
			case op3StrCmp:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_str_cmp")
				storeD(rax3)
			case op3StrLen:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_str_len_runes")
				storeD(rax3)
			case op3IntToStr:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_int_to_str")
				storeD(rax3)
			case op3BoolToStr:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_bool_to_str")
				storeD(rax3)
			case op3StrToInt:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_str_to_int")
				storeD(rax3)
			case op3CheckStep:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_check_step")
			case op3NewList:
				asm.movRegImm64(rdi3, ins.Imm)
				asm.callLabel("ls3_new_list")
				storeD(rax3)
			case op3ListAppend:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_list_append")
			case op3ListInsert:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				loadC()
				asm.movRR(rdx3, rdx3)
				asm.callLabel("ls3_list_insert")
				storeD(rax3)
			case op3ListDelete:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.movRegImm64(rdx3, ins.Imm)
				asm.callLabel("ls3_list_delete")
				storeD(rax3)
			case op3ListSlice:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				loadC()
				asm.movRegImm64(rcx3, ins.Imm)
				asm.callLabel("ls3_list_slice")
				storeD(rax3)
			case op3ListGet:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_list_get")
				storeD(rax3)
			case op3ListSet:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				loadC()
				asm.callLabel("ls3_list_set")
			case op3ListLen:
				loadA()
				asm.movRM(rcx3, rax3, 0)
				storeD(rcx3)
			case op3ListPop:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_pop")
				storeD(rax3)
			case op3ListSum:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_sum")
				storeD(rax3)
			case op3ListMax:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_max")
				storeD(rax3)
			case op3ListMin:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_min")
				storeD(rax3)
			case op3StrIndex:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_str_index")
				storeD(rax3)
			case op3StrFind:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.callLabel("ls3_str_find")
				storeD(rax3)
			case op3StrReverse:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_str_reverse")
				storeD(rax3)
			case op3StrSlice:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				loadC()
				asm.movRegImm64(rcx3, ins.Imm)
				asm.callLabel("ls3_str_slice")
				storeD(rax3)
			case op3Chr:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_chr")
				storeD(rax3)
			case op3Ord:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_ord")
				storeD(rax3)
			case op3ListFind:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.movRegImm64(rdx3, ins.Imm)
				asm.callLabel("ls3_list_find")
				storeD(rax3)
			case op3ListReverse:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_reverse")
				storeD(rax3)
			case op3ListSort:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_sort")
				storeD(rax3)
			case op3ListSortStr:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.callLabel("ls3_list_sort_str")
				storeD(rax3)
			case op3ListEq:
				loadA()
				asm.movRR(rdi3, rax3)
				loadB()
				asm.movRR(rsi3, rcx3)
				asm.movRegImm64(rdx3, ins.Imm)
				asm.callLabel("ls3_list_eq")
				storeD(rax3)
			case op3PrintList:
				loadA()
				asm.movRR(rdi3, rax3)
				asm.movRegImm64(rsi3, ins.Imm)
				asm.callLabel("ls3_print_list")
			default:
				return fmt.Errorf("内部错误：未知 IR 指令 %d", ins.Op)
			}
		}
		// 主程序末尾兜底退出；函数末尾兜底返回（正常已由 op3Ret 返回）。
		if f.IsMain {
			asm.label("ls3_exit")
			asm.movRegImm64(rax3, 60) // exit
			asm.xorEdiEdi()
			asm.syscall()
		} else {
			asm.movRspRbp()
			asm.popRbp()
			asm.ret()
		}
		return nil
	}

	// _start 放在代码最前面，入口地址就是 _start 的偏移。
	if err := emitFunc(m.Main, "_start"); err != nil {
		return nil, err
	}

	emitRuntime3(asm, st, strTrue, strFalse, strDash)
	emitRuntime3Ext(asm, st, usesHeap)

	for _, f := range m.Funcs {
		if err := emitFunc(f, fnLabels[f.Name]); err != nil {
			return nil, err
		}
	}

	code := asm.buf

	// 构建 rodata：每条文字 = [u64 长度][UTF-8 字节]，8 字节对齐。
	ro := make([]byte, 0)
	symOff := map[string]int{}
	for i := range st.items {
		for len(ro)%8 != 0 {
			ro = append(ro, 0)
		}
		ent := &st.items[i]
		ent.off = len(ro)
		symOff[ent.label] = len(ro)
		var lb [8]byte
		binary.LittleEndian.PutUint64(lb[:], uint64(len(ent.text)))
		ro = append(ro, lb[:]...)
		ro = append(ro, []byte(ent.text)...)
	}
	for len(ro)%8 != 0 {
		ro = append(ro, 0)
	}

	const baseVaddr = uint64(0x400000)
	const codeFileOff = 0x100
	codeVaddr := baseVaddr + codeFileOff
	codeLen := len(code)
	roStart := alignUp3(codeLen, 8)
	if roStart > codeLen {
		code = append(code, make([]byte, roStart-codeLen)...)
	}
	code = append(code, ro...)
	rxFileEnd := codeFileOff + len(code)
	globalsFileBytes := len(m.Globals) * 8
	heapSlots := 0
	if usesHeap {
		heapSlots = 24
	}
	dataFileBytes := alignUp3(globalsFileBytes+heapSlots, 16)
	needRW := dataFileBytes > 0
	rwFileOff := 0
	rwVaddr := uint64(0)
	heapSize := uint64(0)
	if needRW {
		rwFileOff = alignUp3(rxFileEnd, 0x1000)
		rwVaddr = baseVaddr + uint64(rwFileOff)
		for g := range m.Globals {
			symOff["glob3_"+m.Globals[g].Name] = g * 8
		}
		if usesHeap {
			heapSize = 64 * 1024 * 1024
			symOff["heap3_ptr"] = globalsFileBytes
			symOff["heap3_base"] = globalsFileBytes + 8
			symOff["heap3_end"] = globalsFileBytes + 16
		}
	}

	// 回填局部标号（跳转/调用）。
	for _, f := range asm.fixLocal {
		target, ok := asm.labels[f.label]
		if !ok {
			return nil, fmt.Errorf("内部错误：未定义代码标号「%s」", f.label)
		}
		rel := int64(target - f.end)
		if rel < -1<<31 || rel > 1<<31-1 {
			return nil, fmt.Errorf("内部错误：跳转距离超出 32 位")
		}
		binary.LittleEndian.PutUint32(code[f.off:f.off+4], uint32(int32(rel)))
	}
	// 回填文字/全局地址（RIP 相对）。
	for _, f := range asm.fixSym {
		var target uint64
		if off, ok := symOff[f.sym]; ok {
			if strings.HasPrefix(f.sym, "glob3_") || strings.HasPrefix(f.sym, "heap3_") {
				target = rwVaddr + uint64(off)
			} else {
				target = codeVaddr + uint64(roStart+off)
			}
		} else {
			return nil, fmt.Errorf("内部错误：未定义数据符号「%s」", f.sym)
		}
		rel := int64(target) - int64(codeVaddr+uint64(f.end))
		if rel < -1<<31 || rel > 1<<31-1 {
			return nil, fmt.Errorf("内部错误：数据地址超出 RIP 相对范围")
		}
		binary.LittleEndian.PutUint32(code[f.off:f.off+4], uint32(int32(rel)))
	}

	entry := codeVaddr + uint64(asm.labels["_start"])

	phnum := 1
	if needRW {
		phnum = 2
	}
	// ELF64 头（64 字节）+ 程序头（56 字节/个）。
	elf := make([]byte, codeFileOff, codeFileOff+len(code))
	copy(elf[0:4], []byte{0x7F, 'E', 'L', 'F'})
	elf[4] = 2 // ELFCLASS64
	elf[5] = 1 // ELFDATA2LSB
	elf[6] = 1 // EV_CURRENT
	// e_type=2（ET_EXEC），e_machine=0x3E（x86-64），e_version=1。
	binary.LittleEndian.PutUint16(elf[16:], 2)
	binary.LittleEndian.PutUint16(elf[18:], 0x3E)
	binary.LittleEndian.PutUint32(elf[20:], 1)
	binary.LittleEndian.PutUint64(elf[24:], entry)
	binary.LittleEndian.PutUint64(elf[32:], 64) // e_phoff
	binary.LittleEndian.PutUint64(elf[40:], 0)  // e_shoff
	binary.LittleEndian.PutUint32(elf[48:], 0)  // e_flags
	binary.LittleEndian.PutUint16(elf[52:], 64)
	binary.LittleEndian.PutUint16(elf[54:], 56)
	binary.LittleEndian.PutUint16(elf[56:], uint16(phnum))
	binary.LittleEndian.PutUint16(elf[58:], 0)
	binary.LittleEndian.PutUint16(elf[60:], 0)
	binary.LittleEndian.PutUint16(elf[62:], 0)

	putPhdr := func(idx int, flags uint32, off, vaddr, filesz, memsz uint64) {
		p := elf[64+idx*56 : 64+(idx+1)*56]
		binary.LittleEndian.PutUint32(p[0:], 1) // PT_LOAD
		binary.LittleEndian.PutUint32(p[4:], flags)
		binary.LittleEndian.PutUint64(p[8:], off)
		binary.LittleEndian.PutUint64(p[16:], vaddr)
		binary.LittleEndian.PutUint64(p[24:], vaddr)
		binary.LittleEndian.PutUint64(p[32:], filesz)
		binary.LittleEndian.PutUint64(p[40:], memsz)
		binary.LittleEndian.PutUint64(p[48:], 0x1000)
	}
	// 第一段：ELF 头 + 代码 + 只读数据（R+X）；第二段：全局变量 + 堆指针 + 零初始化堆 BSS（R+W）。
	putPhdr(0, 5, 0, baseVaddr, uint64(rxFileEnd), uint64(rxFileEnd))
	rwMemSz := uint64(dataFileBytes) + heapSize
	if needRW {
		putPhdr(1, 6, uint64(rwFileOff), rwVaddr, uint64(dataFileBytes), rwMemSz)
	}

	elf = append(elf, code...)
	if needRW {
		if len(elf) < rwFileOff {
			elf = append(elf, make([]byte, rwFileOff-len(elf))...)
		}
		data := make([]byte, dataFileBytes)
		if usesHeap {
			heapStart := rwVaddr + uint64(dataFileBytes)
			binary.LittleEndian.PutUint64(data[globalsFileBytes:globalsFileBytes+8], heapStart)
			binary.LittleEndian.PutUint64(data[globalsFileBytes+8:globalsFileBytes+16], heapStart)
			binary.LittleEndian.PutUint64(data[globalsFileBytes+16:globalsFileBytes+24], heapStart+heapSize)
		}
		elf = append(elf, data...)
	}

	return &ir3ELFImage{
		Bytes:      elf,
		CodeBytes:  codeLen,
		RODataSize: len(ro),
		DataSize:   globalsFileBytes,
		EntryVaddr: entry,
		InstrCount: instrCount,
		Globals:    len(m.Globals),
	}, nil
}

func maxInt3(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// emitRuntime3 发出发动机自带的纯机器码运行时小函数（无 libc、无 Go runtime）。
func emitRuntime3(a *x64Asm3, st *ir3StrTable, strTrue, strFalse, strDash string) {
	// ---- ls3_print_str_ptr(rdi = 指向 [u64 长度][字节...] 的文字描述符) ----
	a.label("ls3_print_str_ptr")
	a.movRM(rcx3, rdi3, 0) // rcx = 长度
	a.addImm8(rdi3, 8)     // rdi = 内容首地址
	a.movRR(rdx3, rcx3)    // rdx = 长度
	a.movRR(rsi3, rdi3)    // rsi = 内容
	a.movRegImm64(rax3, 1) // write
	a.movRegImm64(rdi3, 1) // stdout
	a.syscall()
	a.ret()

	// ---- ls3_print_bool(rdi = 0/1) ----
	lblFalse := a.newLocal("bool_false")
	lblDone := a.newLocal("bool_done")
	a.label("ls3_print_bool")
	a.testRR(rdi3, rdi3)
	a.jccLabel(ccE3, lblFalse)
	a.leaRipSym(rdi3, strTrue)
	a.jmpLabel(lblDone)
	a.label(lblFalse)
	a.leaRipSym(rdi3, strFalse)
	a.label(lblDone)
	a.callLabel("ls3_print_str_ptr")
	a.ret()

	// ---- ls3_print_int(rdi = 有符号整数，十进制打印，不带换行) ----
	// 栈帧 80 字节，数字缓冲区放在 [rbp-64, rbp-16)。
	lblNonNeg := a.newLocal("int_nonneg")
	lblDigit := a.newLocal("int_digit")
	lblWrite := a.newLocal("int_write")
	a.label("ls3_print_int")
	a.pushRbp()
	a.movRbpRsp()
	a.subRspImm32(80)
	a.leaRbp(rsi3, -16) // 缓冲区末尾（one-past-end）
	a.movRR(rax3, rdi3)
	a.xorRR(r8_3, r8_3) // 负数标记 = 0
	a.testRR(rax3, rax3)
	a.jccLabel(ccGE3, lblNonNeg)
	a.movRegImm64(r8_3, 1)
	a.negReg(rax3)
	a.label(lblNonNeg)
	a.movRegImm64(rcx3, 10)
	a.label(lblDigit)
	a.xorEdxEdx()
	a.divRcx()
	a.addDLImm('0')
	a.decReg(rsi3)
	a.movBytePtrRSIDL()
	a.testRR(rax3, rax3)
	a.jccLabel(ccNE3, lblDigit)
	a.testRR(r8_3, r8_3)
	a.jccLabel(ccE3, lblWrite)
	a.decReg(rsi3)
	a.movBytePtrRSIImm('-')
	a.label(lblWrite)
	a.leaRbp(rcx3, -16)
	a.movRR(rdx3, rcx3)
	a.subRR(rdx3, rsi3) // rdx = 长度
	a.movRegImm64(rax3, 1)
	a.movRegImm64(rdi3, 1)
	a.syscall()
	a.movRspRbp()
	a.popRbp()
	a.ret()
	_ = strDash

	// ---- ls3_floordiv(rdi=a, rsi=b) -> rax = floor(a / b)，除零退出码 1 ----
	lblFZ := a.newLocal("fdiv_zero")
	lblFDone := a.newLocal("fdiv_done")
	a.label("ls3_floordiv")
	a.testRR(rsi3, rsi3)
	a.jccLabel(ccE3, lblFZ)
	a.movRR(rax3, rdi3)
	a.cqo()
	a.emit(0x48, 0xF7, 0xFE) // idiv rsi（F7 /7，modrm FE）
	a.testRR(rdx3, rdx3)
	a.jccLabel(ccE3, lblFDone)
	a.movRR(rcx3, rdx3)
	a.xorRR(rcx3, rsi3)
	a.testRR(rcx3, rcx3)
	a.jccLabel(ccGE3, lblFDone) // 余数与除数同号：截断商就是向下取整
	a.decReg(rax3)
	a.label(lblFDone)
	a.ret()
	a.label(lblFZ)
	a.leaRipSym(rdi3, st.intern("六书运行时错误：除数不能为 0\n"))
	a.callLabel("ls3_die_msg")

	// ---- ls3_mod(rdi=a, rsi=b) -> rax = a % b（与六书数学 Mod 一致：符号随被除数） ----
	lblMZ := a.newLocal("mod_zero")
	a.label("ls3_mod")
	a.testRR(rsi3, rsi3)
	a.jccLabel(ccE3, lblMZ)
	a.movRR(rax3, rdi3)
	a.cqo()
	a.emit(0x48, 0xF7, 0xFE) // idiv rsi
	a.movRR(rax3, rdx3)
	a.ret()
	a.label(lblMZ)
	a.leaRipSym(rdi3, st.intern("六书运行时错误：除数不能为 0\n"))
	a.callLabel("ls3_die_msg")
}

// 调试辅助：按符号表排序后输出（保留给测试断言用）。
func sortedSymNames3(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
