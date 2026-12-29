package main

import (
	"strconv"
	"strings"
	"unicode"
)

type TokType int

const (
	tEOF TokType = iota
	tNewline
	tIndent
	tDedent
	tNumber
	tString
	tIdent
	tKW
	tOp
)

type Token struct {
	Type TokType
	Str  string
	Num  float64
	Line int
}

func isIdStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }
func isIdChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// 保留字（规范写法）
var keywords = map[string]bool{
	"若": true, "否则若": true, "否则": true, "当": true, "遍历": true,
	"在": true, "从": true, "到": true, "步": true, "法": true, "返": true,
	"跳出": true, "跳过": true, "令": true, "常量": true, "为": true, "说": true,
	"真": true, "假": true, "空": true, "且": true, "或": true, "非": true, "与": true,
	"等于": true, "不等于": true, "大于": true, "小于": true, "大于等于": true, "小于等于": true,
	"引入": true, "继承": true, "接口": true, "实现": true, "匹配": true, "情况": true,
	// 1.4：类 / 异常 / 枚举
	"类": true, "属性": true, "新建": true,
	"尝试": true, "捕获": true, "抛出": true, "最后": true, "枚举": true,
	// 中文运算符（纯中文写法，两边要留空格）
	"加": true, "减": true, "乘": true, "除": true, "取余": true,
	"并且": true, "或者": true,
	"位与": true, "位或": true, "位异或": true, "左移": true, "右移": true, "位非": true,
}

// 2.6：英文关键字别名（大小写敏感，整词精确匹配），等价于右边的规范六书词。
// 命中后与中文同义词走同一套路径：规范词在保留字表里产 tKW，否则按上下文词产 tIdent。
var enAlias = map[string]string{
	"if": "若", "elif": "否则若", "else": "否则", "while": "当", "for": "遍历",
	"in": "在", "from": "从", "to": "到", "step": "步", "break": "跳出",
	"continue": "跳过", "return": "返", "function": "法", "fn": "法", "def": "法",
	"let": "令", "var": "令", "const": "常量", "as": "为", "print": "说", "say": "说",
	"and": "且", "or": "或", "not": "非", "true": "真", "True": "真",
	"false": "假", "False": "假", "null": "空", "nil": "空", "None": "空",
	"class": "类", "extends": "继承", "implements": "实现", "interface": "接口",
	"enum": "枚举", "new": "新建", "try": "尝试", "catch": "捕获", "finally": "最后",
	"throw": "抛出", "match": "匹配", "case": "情况", "import": "引入",
	"export": "导出", "module": "模块", "self": "自我", "this": "自我", "super": "父",
}

// 同义词：写起来不一样，意思一样
var kwAlias = map[string]string{
	"如果": "若", "假如": "若", "否则如果": "否则若", "否则假如": "否则若",
	"函数": "法", "返回": "返", "只要": "当", "设": "令",
	"打印": "说", "输出": "说", "导入": "引入",
	"不":   "非",
	"结构体": "类", "字段": "属性", "新建对象": "新建",
	"按位取反": "位非", "试试": "尝试", "接住": "捕获", "抛出错误": "抛出",
}

var wordOps = map[string]string{
	"且": "&&", "与": "&&", "并且": "&&",
	"或": "||", "或者": "||", "非": "!",
	"等于": "==", "不等于": "!=", "大于": ">", "小于": "<",
	"大于等于": ">=", "小于等于": "<=",
	"加": "+", "减": "-", "乘": "*", "除": "/", "取余": "%",
	"位与": "&", "位或": "|", "位异或": "^", "左移": "<<", "右移": ">>",
}

// 全角符号 → 半角（写纯中文时可以全程不切输入法）
var fullwidth = map[rune]rune{
	'：': ':', '（': '(', '）': ')', '，': ',', '、': ',',
	'【': '[', '】': ']', '；': ';', '＃': '#',
	'＝': '=', '＋': '+', '－': '-', '＊': '*', '／': '/', '％': '%',
	'＜': '<', '＞': '>', '！': '!', '｛': '{', '｝': '}', '［': '[', '］': ']',
}

// 中文数字：0-9 和单位
var cnDigits = map[rune]int{
	'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
	'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
}

var cnUnits = map[rune]float64{'十': 10, '百': 100, '千': 1000}

// isCnNumeralWord 判断一个词是不是纯中文数字（如 三、十二、二百零五、三万五千）。
func isCnNumeralWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if _, ok := cnDigits[r]; ok {
			continue
		}
		if _, ok := cnUnits[r]; ok {
			continue
		}
		if r == '万' || r == '亿' {
			continue
		}
		return false
	}
	return true
}

// parseCnNumeral 把中文数字换成数值：十二 → 12，二百零五 → 205，一亿二千万 → 120000000。
func parseCnNumeral(s string) (float64, bool) {
	var total, section, number float64
	hasAny := false
	for _, r := range s {
		if d, ok := cnDigits[r]; ok {
			number = float64(d)
			hasAny = true
			continue
		}
		if u, ok := cnUnits[r]; ok {
			if number == 0 {
				number = 1
			}
			section += number * u
			number = 0
			hasAny = true
			continue
		}
		switch r {
		case '万':
			section += number
			number = 0
			total += section * 10000
			section = 0
		case '亿':
			section += number
			number = 0
			total = (total + section) * 100000000
			section = 0
		default:
			return 0, false
		}
		hasAny = true
	}
	return total + section + number, hasAny
}

// digitVal 认阿拉伯数字（半角/全角）并返回它的数值。
func digitVal(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if r >= '０' && r <= '９' {
		return int(r - '０'), true
	}
	return 0, false
}

var escapes = map[rune]rune{
	'n': '\n', 't': '\t', 'r': '\r', '\\': '\\', '"': '"', '\'': '\'',
}

// lex 把源码切成 Token 序列，并处理缩进（INDENT / DEDENT）。
func lex(src string) []Token {
	src = strings.TrimPrefix(src, "\ufeff")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	lines := strings.Split(src, "\n")
	toks := make([]Token, 0, 256)
	indentStack := []int{0}
	paren := 0

	for idx, line := range lines {
		lineno := idx + 1
		rs := []rune(line)

		if paren > 0 {
			// 括号里面可以随便换行，不算缩进
			paren = lexLine(rs, 0, lineno, &toks, paren)
			continue
		}

		i := 0
		for i < len(rs) && rs[i] == ' ' {
			i++
		}
		if i == len(rs) || rs[i] == '#' || rs[i] == '＃' {
			continue
		}
		if rs[i] == '\t' {
			errf(lineno, "缩进里用了 Tab，六书请统一用空格（建议每层 4 个空格）")
		}

		indent := i
		if indent > indentStack[len(indentStack)-1] {
			indentStack = append(indentStack, indent)
			toks = append(toks, Token{Type: tIndent, Line: lineno})
		} else {
			for indent < indentStack[len(indentStack)-1] {
				indentStack = indentStack[:len(indentStack)-1]
				toks = append(toks, Token{Type: tDedent, Line: lineno})
			}
			if indent != indentStack[len(indentStack)-1] {
				errf(lineno, "缩进对不齐：这一行的空格数和上面的层级对不上：同一层的语句要缩进相同的空格数（建议每层 4 个空格）")
			}
		}

		paren = lexLine(rs, i, lineno, &toks, paren)
		if paren == 0 {
			toks = append(toks, Token{Type: tNewline, Line: lineno})
		}
	}

	for len(indentStack) > 1 {
		indentStack = indentStack[:len(indentStack)-1]
		toks = append(toks, Token{Type: tDedent, Line: len(lines)})
	}
	toks = append(toks, Token{Type: tEOF, Line: len(lines)})
	return toks
}

// lexLine 扫描一行，把 Token 追加到 toks，返回新的括号嵌套深度。
func lexLine(rs []rune, start, lineno int, toks *[]Token, paren int) int {
	i := start
	for i < len(rs) {
		r := rs[i]

		if r == ' ' || r == '　' {
			i++
			continue
		}
		if r == '\t' {
			errf(lineno, "缩进里用了 Tab，六书请统一用空格（建议每层 4 个空格）")
		}
		if r == '#' || r == '＃' {
			break
		}

		// 字符串："..."  '...'  “...”
		if r == '"' || r == '\'' || r == '“' {
			close := r
			if r == '“' {
				close = '”'
			}
			j := i + 1
			var b strings.Builder
			for j < len(rs) && rs[j] != close {
				if rs[j] == '\\' && j+1 < len(rs) {
					esc := rs[j+1]
					if e, ok := escapes[esc]; ok {
						b.WriteRune(e)
					} else {
						// 不认识的转义（包括 \{ \}）原样保留，交给插值处理
						b.WriteRune('\\')
						b.WriteRune(esc)
					}
					j += 2
					continue
				}
				b.WriteRune(rs[j])
				j++
			}
			if j >= len(rs) {
				errf(lineno, "字符串少了结尾的引号")
			}
			*toks = append(*toks, Token{Type: tString, Str: b.String(), Line: lineno})
			i = j + 1
			continue
		}

		// 数字（支持全角数字 ０-９）
		if _, isD := digitVal(r); isD {
			j := i
			var sb strings.Builder
			for j < len(rs) {
				if d, ok := digitVal(rs[j]); ok {
					sb.WriteByte(byte('0' + d))
					j++
				} else if rs[j] == '_' {
					j++
				} else {
					break
				}
			}
			if j+1 < len(rs) && rs[j] == '.' {
				if _, ok := digitVal(rs[j+1]); ok {
					sb.WriteByte('.')
					j++
					for j < len(rs) {
						if d, ok := digitVal(rs[j]); ok {
							sb.WriteByte(byte('0' + d))
							j++
						} else if rs[j] == '_' {
							j++
						} else {
							break
						}
					}
				}
			}
			lit := sb.String()
			f, err := strconv.ParseFloat(lit, 64)
			if err != nil {
				errf(lineno, "数字「%s」写错了", lit)
			}
			if j < len(rs) && isIdStart(rs[j]) {
				errf(lineno, "数字和文字之间要留一个空格")
			}
			*toks = append(*toks, Token{Type: tNumber, Num: f, Line: lineno})
			i = j
			continue
		}

		// 名字 / 关键字 / 中文数字
		if isIdStart(r) {
			j := i
			for j < len(rs) && isIdChar(rs[j]) {
				j++
			}
			word := string(rs[i:j])
			if isCnNumeralWord(word) {
				if v, ok := parseCnNumeral(word); ok {
					*toks = append(*toks, Token{Type: tNumber, Num: v, Line: lineno})
					i = j
					continue
				}
			}
			if canon, ok := enAlias[word]; ok {
				if keywords[canon] {
					*toks = append(*toks, Token{Type: tKW, Str: canon, Line: lineno})
				} else {
					// 导出 / 模块 / 自我 / 父 这类上下文词：按标识符保留规范中文词
					*toks = append(*toks, Token{Type: tIdent, Str: canon, Line: lineno})
				}
			} else if canon, ok := kwAlias[word]; ok {
				*toks = append(*toks, Token{Type: tKW, Str: canon, Line: lineno})
			} else if keywords[word] {
				*toks = append(*toks, Token{Type: tKW, Str: word, Line: lineno})
			} else {
				*toks = append(*toks, Token{Type: tIdent, Str: word, Line: lineno})
			}
			i = j
			continue
		}

		// 全角标点 → 半角
		if fw, ok := fullwidth[r]; ok {
			r = fw
		}

		// 三字符增强赋值（2.6）：必须先于双字符识别，避免把 //= 拆成 // 与 =
		if i+2 < len(rs) {
			three := string(rs[i : i+3])
			if three == "//=" || three == "**=" {
				*toks = append(*toks, Token{Type: tOp, Str: three, Line: lineno})
				i += 3
				continue
			}
		}
		// 双字符运算符
		if i+1 < len(rs) {
			two := string(rs[i : i+2])
			if two == "==" || two == "!=" || two == "<=" || two == ">=" || two == "//" || two == "**" || two == "<<" || two == ">>" || two == "->" || two == "+=" || two == "-=" || two == "*=" || two == "/=" || two == "%=" {
				*toks = append(*toks, Token{Type: tOp, Str: two, Line: lineno})
				i += 2
				continue
			}
		}
		if r == '+' || r == '-' || r == '*' || r == '/' || r == '%' || r == '<' || r == '>' || r == '=' || r == '!' || r == '&' || r == '|' || r == '^' || r == '~' {
			*toks = append(*toks, Token{Type: tOp, Str: string(r), Line: lineno})
			i++
			continue
		}
		switch r {
		case '(':
			paren++
			*toks = append(*toks, Token{Type: tOp, Str: "(", Line: lineno})
		case ')':
			paren--
			*toks = append(*toks, Token{Type: tOp, Str: ")", Line: lineno})
		case '[', ']', '{', '}', ',', ':', '.':
			*toks = append(*toks, Token{Type: tOp, Str: string(r), Line: lineno})
		case ';':
			*toks = append(*toks, Token{Type: tNewline, Line: lineno})
		case '。':
			errf(lineno, "六书的句子之间用换行分隔，不用「。」")
		default:
			errf(lineno, "看不懂的字符「%c」", r)
		}
		i++
	}
	return paren
}
