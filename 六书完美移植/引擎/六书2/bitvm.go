package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const bitFormatVersion = 1

const (
	opHalt   byte = 0
	opSet    byte = 1
	opAdd    byte = 2
	opSub    byte = 3
	opMul    byte = 4
	opDiv    byte = 5
	opMod    byte = 6
	opPrint  byte = 7
	opPutc   byte = 8
	opJump   byte = 9
	opJz     byte = 10
	opJnz    byte = 11
	opJeq    byte = 12
	opJlt    byte = 13
	opPrintc byte = 14
	opRead   byte = 15
)

var bitRegNames = [4]string{"甲", "乙", "丙", "丁"}

var bitOpNames = [16]string{
	"停", "置数", "加", "减", "乘", "除", "取余", "印数",
	"印符", "跳", "零跳", "非零跳", "等跳", "小跳", "印文", "读入",
}

var bitOpAlias = map[string]byte{
	"停止": opHalt,
	"加数": opAdd,
	"加":  opAdd,
}

const bitHelpText = `六书比特 —— 用 0 和 1 直接写的指令体系（.lsb 文件）

用法：
  六书 比特 程序.lsb                    运行比特程序（纯 0/1）
  六书 比特 源码.lsa                    把中文助记符汇编成 0/1 后直接运行
  六书 比特 --汇编 源码.lsa 输出.lsb     只汇编，生成 .lsb 文件
  六书 比特 --反汇编 程序.lsb            把 0/1 翻回中文助记符（带每格原始位）
  六书 比特 --版本                      查看比特格式版本

文件格式（空白可随便加，只看 0 和 1）：
  开头 8 位：格式版本号 00000001
  之后每 16 位一格：4 位操作码 + 2 位甲寄存器 + 2 位乙寄存器 + 8 位立即数`

type bitInstr struct {
	word int
	op   byte
	a, b byte
	imm  byte
	text rune
	raw  uint16
}

func bitWord(op, a, b byte, imm int) uint16 {
	return uint16(op&0xF)<<12 | uint16(a&3)<<10 | uint16(b&3)<<8 | uint16(imm&0xFF)
}

func wordBits(w uint16) string {
	s := strconv.FormatUint(uint64(w), 2)
	for len(s) < 16 {
		s = "0" + s
	}
	return s
}

func bitsFromText(src string) (string, error) {
	var sb strings.Builder
	line := 1
	for _, r := range src {
		switch r {
		case '\n':
			line++
		case ' ', '\t', '\r', '　', '\ufeff':
		case '0', '1':
			sb.WriteRune(r)
		default:
			return "", fmt.Errorf("比特程序里只能有 0 和 1（第 %d 行出现了「%c」）", line, r)
		}
	}
	return sb.String(), nil
}

func decodeBits(bits string) ([]bitInstr, int, error) {
	if len(bits) < 8 {
		return nil, 0, fmt.Errorf("太短了：开头要有 8 位格式版本号（现在是 %d 位）", len(bits))
	}
	ver, _ := strconv.ParseUint(bits[:8], 2, 16)
	if int(ver) != bitFormatVersion {
		return nil, 0, fmt.Errorf("不认识的格式版本 %d（本引擎只认版本 %d，二进制是 00000001）", ver, bitFormatVersion)
	}
	rest := bits[8:]
	if len(rest) == 0 {
		return nil, 0, fmt.Errorf("只有版本号，后面没有指令")
	}
	if len(rest)%16 != 0 {
		return nil, 0, fmt.Errorf("指令区有 %d 位，不是 16 的整数倍（每格 16 位；是不是少写或多写了几位？）", len(rest))
	}
	total := len(rest) / 16
	var out []bitInstr
	for w := 0; w < total; {
		val, _ := strconv.ParseUint(rest[w*16:(w+1)*16], 2, 16)
		word := uint16(val)
		in := bitInstr{word: w, op: byte(word >> 12), a: byte((word >> 10) & 3), b: byte((word >> 8) & 3), imm: byte(word & 0xFF), raw: word}
		if in.op == opPrintc {
			if w+1 >= total {
				return nil, 0, fmt.Errorf("第 %d 格的「印文」后面少了一格字符码（要再写 16 位）", w)
			}
			cpv, _ := strconv.ParseUint(rest[(w+1)*16:(w+2)*16], 2, 16)
			cp := rune(cpv)
			if !isPrintableRune(cp) {
				return nil, 0, fmt.Errorf("第 %d 格「印文」的字符码 %d 不是有效字符", w+1, cpv)
			}
			in.text = cp
			out = append(out, in)
			w += 2
			continue
		}
		out = append(out, in)
		w++
	}
	return out, total, nil
}

func isPrintableRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return true
	}
	return r >= 0x20 && r <= 0xFFFF && !(r >= 0xD800 && r <= 0xDFFF)
}

func runBits(bits string) error {
	prog, total, err := decodeBits(bits)
	if err != nil {
		return err
	}
	byWord := make(map[int]int, len(prog))
	for i, in := range prog {
		byWord[in.word] = i
	}
	var regs [4]int64
	pc := 0
	const maxSteps = 20_000_000
	for steps := 0; ; steps++ {
		if steps > maxSteps {
			return fmt.Errorf("跑了 %d 步还没停，可能是死循环（检查「跳」和条件跳的地址）", maxSteps)
		}
		idx, ok := byWord[pc]
		if !ok {
			if pc < 0 || pc >= total {
				return fmt.Errorf("程序计数器跑到了第 %d 格，指令区只有 %d 格（是不是忘了写「停」，或跳转地址写错了？）", pc, total)
			}
			return fmt.Errorf("程序计数器落在第 %d 格——那是「印文」的字符码，不是指令开头（地址要指向指令）", pc)
		}
		in := prog[idx]
		switch in.op {
		case opHalt:
			return nil
		case opSet:
			regs[in.a] = int64(in.imm)
			pc++
		case opAdd:
			regs[in.a] += regs[in.b]
			pc++
		case opSub:
			regs[in.a] -= regs[in.b]
			pc++
		case opMul:
			regs[in.a] *= regs[in.b]
			pc++
		case opDiv:
			if regs[in.b] == 0 {
				return fmt.Errorf("第 %d 格「除」：除数是 0", in.word)
			}
			regs[in.a] /= regs[in.b]
			pc++
		case opMod:
			if regs[in.b] == 0 {
				return fmt.Errorf("第 %d 格「取余」：除数是 0", in.word)
			}
			regs[in.a] %= regs[in.b]
			pc++
		case opPrint:
			fmt.Println(regs[in.a])
			pc++
		case opPutc:
			r := regs[in.a]
			if r < 0 || r > 0xFFFF || !isPrintableRune(rune(r)) {
				return fmt.Errorf("第 %d 格「印符」：寄存器「%s」的值 %d 不是可显示的字符码（0~65535，常用 32~65535；9=制表，10=换行）", in.word, bitRegNames[in.a], r)
			}
			fmt.Print(string(rune(r)))
			pc++
		case opJump:
			pc = int(in.imm)
		case opJz:
			if regs[in.a] == 0 {
				pc = int(in.imm)
			} else {
				pc++
			}
		case opJnz:
			if regs[in.a] != 0 {
				pc = int(in.imm)
			} else {
				pc++
			}
		case opJeq:
			if regs[in.a] == regs[in.b] {
				pc = int(in.imm)
			} else {
				pc++
			}
		case opJlt:
			if regs[in.a] < regs[in.b] {
				pc = int(in.imm)
			} else {
				pc++
			}
		case opPrintc:
			fmt.Print(string(in.text))
			pc += 2
		case opRead:
			line, ok := readStdinLine()
			if !ok {
				return fmt.Errorf("第 %d 格「读入」：键盘输入已经结束了，没读到整数", in.word)
			}
			s := strings.TrimSpace(line)
			v, e := strconv.ParseInt(s, 10, 64)
			if e != nil {
				return fmt.Errorf("第 %d 格「读入」：要一个整数，读到的是「%s」", in.word, s)
			}
			regs[in.a] = v
			pc++
		default:
			return fmt.Errorf("第 %d 格：不认识的操作码 %d", in.word, in.op)
		}
	}
}

func formatBitInstr(in bitInstr) string {
	switch in.op {
	case opHalt:
		return "停"
	case opSet:
		return fmt.Sprintf("置数 %s %d", bitRegNames[in.a], in.imm)
	case opAdd, opSub, opMul, opDiv, opMod:
		return fmt.Sprintf("%s %s %s", bitOpNames[in.op], bitRegNames[in.a], bitRegNames[in.b])
	case opPrint, opPutc, opRead:
		return fmt.Sprintf("%s %s", bitOpNames[in.op], bitRegNames[in.a])
	case opJump:
		return fmt.Sprintf("跳 %d", in.imm)
	case opJz, opJnz:
		return fmt.Sprintf("%s %s %d", bitOpNames[in.op], bitRegNames[in.a], in.imm)
	case opJeq, opJlt:
		return fmt.Sprintf("%s %s %s %d", bitOpNames[in.op], bitRegNames[in.a], bitRegNames[in.b], in.imm)
	case opPrintc:
		return fmt.Sprintf("印文 %s（码点 %d，占 2 格）", string(in.text), in.text)
	}
	return fmt.Sprintf("未知操作码 %d", in.op)
}

func disasmBits(bits string) (string, error) {
	prog, total, err := decodeBits(bits)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "比特格式版本 %d（00000001）｜ %d 格 × 16 位 = %d 位（%d 字节）｜ %d 条指令\n",
		bitFormatVersion, total, 8+total*16, (8+total*16)/8, len(prog))
	for _, in := range prog {
		raw := fmt.Sprintf("%04b %02b %02b %08b", in.raw>>12, (in.raw>>10)&3, (in.raw>>8)&3, in.raw&0xFF)
		fmt.Fprintf(&sb, "%3d  %s  %s\n", in.word, raw, formatBitInstr(in))
		if in.op == opPrintc {
			fmt.Fprintf(&sb, "%3d  %016b  ↑ 「印文」的字符码（%s）\n", in.word+1, uint16(in.text), string(in.text))
		}
	}
	return sb.String(), nil
}

func runBitFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书比特：找不到文件「%s」\n", path)
		return 2
	}
	var bits string
	if strings.EqualFold(filepath.Ext(path), ".lsa") {
		bits, err = assembleBits(string(data))
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特汇编错误："+err.Error())
			return 1
		}
		bits, err = bitsFromText(bits)
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特错误："+err.Error())
			return 1
		}
	} else {
		bits, err = bitsFromText(string(data))
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特错误："+err.Error())
			return 1
		}
	}
	if err := runBits(bits); err != nil {
		fmt.Fprintln(os.Stderr, "比特错误："+err.Error())
		return 1
	}
	return 0
}

func runBitCLI(args []string) int {
	if len(args) == 0 {
		fmt.Print(bitHelpText)
		return 0
	}
	switch args[0] {
	case "-h", "--帮助", "--help", "帮助":
		fmt.Print(bitHelpText)
		return 0
	case "--版本", "-v", "版本":
		fmt.Printf("比特格式版本 %d（%08b）｜ 每格 16 位：4 位操作码 + 2 位甲寄存器 + 2 位乙寄存器 + 8 位立即数 ｜ 引擎 %s\n", bitFormatVersion, bitFormatVersion, EngineVersion)
		return 0
	case "--反汇编", "反汇编":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法：六书 比特 --反汇编 程序.lsb")
			return 2
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "六书比特：找不到文件「%s」\n", args[1])
			return 2
		}
		bits, err := bitsFromText(string(data))
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特错误："+err.Error())
			return 1
		}
		out, err := disasmBits(bits)
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特错误："+err.Error())
			return 1
		}
		fmt.Print(out)
		return 0
	case "--汇编", "汇编":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "用法：六书 比特 --汇编 源码.lsa 输出.lsb")
			return 2
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "六书比特：找不到文件「%s」\n", args[1])
			return 2
		}
		bits, err := assembleBits(string(data))
		if err != nil {
			fmt.Fprintln(os.Stderr, "比特汇编错误："+err.Error())
			return 1
		}
		if err := os.WriteFile(args[2], []byte(bits), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "六书比特：写不了「%s」（%v）\n", args[2], err)
			return 2
		}
		words := strings.Count(bits, "\n") - 1
		if words < 0 {
			words = 0
		}
		fmt.Printf("已汇编：%s → %s（%d 格，%d 字节）\n", args[1], args[2], words, len(bits))
		return 0
	default:
		return runBitFile(args[0])
	}
}
