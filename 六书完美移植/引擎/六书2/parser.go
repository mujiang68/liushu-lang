package main

import (
	"fmt"
	"strings"
)

// 运算符优先级（数字越大越先算）
var precedence = map[string]int{
	"||": 1,
	"&&": 2,
	"|":  3,
	"^":  4,
	"&":  5,
	"==": 6, "!=": 6,
	"<": 7, ">": 7, "<=": 7, ">=": 7,
	"<<": 8, ">>": 8,
	"+": 9, "-": 9,
	"*": 10, "/": 10, "//": 10, "%": 10,
	"**": 11,
}

type Parser struct {
	toks  []Token
	pos   int
	depth int // 当前是否在语句块内（>0 表示非最外层）；用于限定「导出」「模块」只能写在最外层
}

func tokDesc(t Token) string {
	switch t.Type {
	case tEOF:
		return "文件结尾"
	case tNewline:
		return "换行"
	case tIndent:
		return "缩进"
	case tDedent:
		return "缩进结束"
	case tNumber:
		return fmtNum(t.Num)
	case tString:
		return "“" + t.Str + "”"
	}
	if t.Str != "" {
		return t.Str
	}
	return "?"
}

// ---------- 基础工具 ----------

func (p *Parser) peek() Token { return p.toks[p.pos] }

func (p *Parser) isType(tt TokType) bool { return p.peek().Type == tt }

func (p *Parser) isOp(op string) bool {
	t := p.peek()
	return t.Type == tOp && t.Str == op
}

func (p *Parser) isKW(kw string) bool {
	t := p.peek()
	return t.Type == tKW && t.Str == kw
}

func (p *Parser) advance() Token {
	t := p.peek()
	if t.Type != tEOF {
		p.pos++
	}
	return t
}

func (p *Parser) skipNewlines() {
	for p.isType(tNewline) {
		p.advance()
	}
}

func (p *Parser) errHere(msg string) {
	t := p.peek()
	panic(&LSErr{Msg: msg, Line: t.Line})
}

func (p *Parser) errGot(msg string, t Token) {
	panic(&LSErr{Msg: msg, Line: t.Line})
}

func (p *Parser) expectOp(op, msg string) Token {
	if p.isOp(op) {
		return p.advance()
	}
	t := p.peek()
	p.errGot(fmt.Sprintf("%s（看到的是「%s」）", msg, tokDesc(t)), t)
	return Token{}
}

// ---------- 程序 ----------

func (p *Parser) parseProgram() *Block {
	b := &Block{Line: 1}
	p.depth = 0
	p.skipNewlines()
	for !p.isType(tEOF) {
		if p.isType(tIndent) {
			p.errHere("这一行多了缩进，最外层不需要缩进。把这一行前面的空格删掉，让它和最外层对齐")
		}
		s := p.parseStmt()
		if !isCompound(s) {
			p.checkStmtEnd()
		}
		b.Stmts = append(b.Stmts, s)
		p.skipNewlines()
	}
	return b
}

func isCompound(s Stmt) bool {
	switch s.(type) {
	case *IfStmt, *WhileStmt, *ForInStmt, *ForRangeStmt, *FuncDefStmt, *ClassDefStmt, *InterfaceDefStmt, *EnumDefStmt, *TryStmt, *MatchStmt:
		return true
	}
	return false
}

func (p *Parser) checkStmtEnd() {
	if p.isType(tNewline) || p.isType(tDedent) || p.isType(tEOF) {
		return
	}
	t := p.peek()
	p.errGot(fmt.Sprintf("这一句后面多了「%s」，是不是忘了换行，或者句子没写对？", tokDesc(t)), t)
}

// ---------- 语句 ----------

func (p *Parser) parseStmt() Stmt {
	t := p.peek()
	// 上下文关键字：导出 / 模块 / 自 不进 lexer 保留字表，按前瞻识别；识别不出来时照旧走表达式语句。
	if t.Type == tIdent {
		switch t.Str {
		case "自":
			return p.parseSelfImport(t)
		case "导出":
			return p.parseExport(t)
		case "模块":
			return p.parseModuleDecl(t)
		}
	}
	if t.Type == tKW {
		switch t.Str {
		case "若":
			return p.parseIf()
		case "当":
			return p.parseWhile()
		case "遍历":
			return p.parseFor()
		case "法":
			return p.parseFunc()
		case "说":
			return p.parseSay()
		case "令", "常量":
			return p.parseLet()
		case "返":
			p.advance()
			if p.isType(tNewline) || p.isType(tDedent) || p.isType(tEOF) {
				return &ReturnStmt{Val: nil, Line: t.Line}
			}
			return &ReturnStmt{Val: p.parseExpr(), Line: t.Line}
		case "跳出":
			p.advance()
			return &BreakStmt{Line: t.Line}
		case "跳过":
			p.advance()
			return &ContinueStmt{Line: t.Line}
		case "引入":
			p.advance()
			if !p.isType(tString) {
				p.errHere("「引入」后面要跟一个字符串路径，比如「引入 \"工具.ls\"」")
			}
			s := p.advance()
			if p.isKW("为") {
				p.advance()
				if !p.isType(tIdent) {
					p.errHere("「为」后面要跟别名，比如「引入 \"几何.ls\" 为 几何」")
				}
				alias := p.advance().Str
				return &ImportStmt{Path: s.Str, Alias: alias, Line: t.Line}
			}
			return &ImportStmt{Path: s.Str, Line: t.Line}
		case "类":
			return p.parseClass()
		case "接口":
			return p.parseInterface()
		case "枚举":
			return p.parseEnum()
		case "尝试":
			return p.parseTry()
		case "匹配":
			return p.parseMatch()
		case "抛出":
			p.advance()
			return &ThrowStmt{Val: p.parseExpr(), Line: t.Line}
		}
	}
	return p.parseExprStmt()
}

// parseSelfImport 选择性引入：自 "路径" 引入 甲, 乙, 丙。
// 「自」是上下文关键字：后面不是字符串时，按普通表达式语句处理。
func (p *Parser) parseSelfImport(t Token) Stmt {
	// 前瞻：下一个必须是字符串路径，否则按普通表达式语句处理
	if p.pos+1 >= len(p.toks) || p.toks[p.pos+1].Type != tString {
		return p.parseExprStmt()
	}
	p.advance() // 吃掉「自」
	pathTok := p.advance()
	if !p.isKW("引入") {
		p.errHere("「自 \"路径\"」后面要写「引入 名字, ...」")
	}
	p.advance() // 吃掉「引入」
	names := []string{}
	if !p.isType(tIdent) {
		p.errHere("「引入」后面要写要引入的公开名字，逗号分隔")
	}
	names = append(names, p.advance().Str)
	for p.isOp(",") {
		p.advance()
		if !p.isType(tIdent) {
			p.errHere("选择性引入的名字之间用逗号分隔，后面还要跟名字")
		}
		names = append(names, p.advance().Str)
	}
	return &ImportStmt{Path: pathTok.Str, Self: true, Names: names, Line: t.Line}
}

// parseExport 导出声明：导出 甲, 乙（只能写在最外层）。
func (p *Parser) parseExport(t Token) Stmt {
	if p.depth > 0 {
		p.errHere("「导出」只能写在最外层")
	}
	p.advance()
	names := []string{}
	if !p.isType(tIdent) {
		p.errHere("「导出」后面要写要导出的名字，逗号分隔")
	}
	names = append(names, p.advance().Str)
	for p.isOp(",") {
		p.advance()
		if !p.isType(tIdent) {
			p.errHere("导出的名字之间用逗号分隔，后面还要跟名字")
		}
		names = append(names, p.advance().Str)
	}
	return &ExportStmt{Names: names, Line: t.Line}
}

// parseModuleDecl 可选模块名声明：模块 名字（只能写在最外层）。
func (p *Parser) parseModuleDecl(t Token) Stmt {
	if p.depth > 0 {
		p.errHere("「模块」声明只能写在最外层")
	}
	p.advance()
	if !p.isType(tIdent) {
		p.errHere("「模块」后面要跟模块名")
	}
	name := p.advance().Str
	return &ModuleDeclStmt{Name: name, Line: t.Line}
}

// 2.6 增强赋值：复合符号 → 对应的算术运算符。
var enhanceAssignOp = map[string]string{
	"+=": "+", "-=": "-", "*=": "*", "/=": "/",
	"%=": "%", "//=": "//", "**=": "**",
}

func (p *Parser) parseExprStmt() Stmt {
	line := p.peek().Line
	e := p.parseExpr()
	if p.isOp("=") {
		p.advance()
		v := p.parseExpr()
		switch lhs := e.(type) {
		case *Var:
			return &AssignStmt{Name: lhs.Name, Val: v, Line: line}
		case *IndexExpr:
			return &IndexAssignStmt{Obj: lhs.Obj, Idx: lhs.Idx, Val: v, Line: line}
		case *MemberExpr:
			return &SetFieldStmt{Obj: lhs.Obj, Field: lhs.Name, Val: v, Line: line}
		}
		p.errHere("等号左边只能是变量、「对象.字段」或「列表[下标]」")
	}
	// 2.6 增强赋值：x += 右 等价于 x = x + 右，左边只能是单个变量名
	if t := p.peek(); t.Type == tOp {
		if op, ok := enhanceAssignOp[t.Str]; ok {
			lhs, isVar := e.(*Var)
			if !isVar {
				p.errGot(fmt.Sprintf("2.6 的「%s」左边只能是变量名；请写成「对象.字段 = 对象.字段 %s 1」", t.Str, op), t)
			}
			p.advance()
			rhs := p.parseExpr()
			bin := &BinOp{Op: op, L: &Var{Name: lhs.Name, Line: lhs.Line}, R: rhs, Line: line}
			return &AssignStmt{Name: lhs.Name, Val: bin, Line: line}
		}
	}
	return &ExprStmt{X: e, Line: line}
}

func (p *Parser) parseLet() Stmt {
	kw := p.advance() // 令 / 常量
	line := kw.Line
	isConst := kw.Str == "常量"
	isDestructure := false
	names := []string{}
	if p.isOp("[") {
		isDestructure = true
		// 解构写法：设 [甲, 乙] 为 表达式
		p.advance()
		if p.isType(tIdent) {
			names = append(names, p.advance().Str)
			for p.isOp(",") {
				p.advance()
				if !p.isType(tIdent) {
					p.errHere("解构名字之间要用逗号，后面还要跟变量名")
				}
				names = append(names, p.advance().Str)
			}
		} else if !p.isOp("]") {
			p.errHere("「[」后面要写变量名，比如「设 [甲, 乙] 为 ...」")
		}
		p.expectOp("]", "解构声明少了右方括号「]」")
	} else {
		if !p.isType(tIdent) {
			p.errHere("「" + kw.Str + "」后面要跟一个变量名")
		}
		names = append(names, p.advance().Str)
		for p.isOp(",") {
			p.advance()
			if !p.isType(tIdent) {
				p.errHere("多个变量名之间要用逗号，后面还要跟变量名")
			}
			names = append(names, p.advance().Str)
		}
	}
	if len(names) == 0 {
		p.errHere("解构声明至少要写一个变量名")
	}
	// 2.15：可选的静态类型标注，如「设 甲: 整数32 = 1」。
	// 类型标注只供 --静态检查 使用；解释器/原生运行仍按动态值执行。
	typeName := ""
	if !isDestructure && p.isOp(":") {
		if len(names) != 1 {
			p.errHere("带类型标注的声明一次只能写一个变量名")
		}
		p.advance() // :
		typeName = p.parseTypeName()
	}
	if p.isKW("为") || p.isOp("=") {
		p.advance()
	} else {
		p.errHere("变量名后面要写「为」或「=」")
	}
	val := p.parseExpr()
	return &AssignStmt{Name: names[0], Names: names, Const: isConst, Destructure: isDestructure, Type: typeName, Val: val, Line: line}
}

func (p *Parser) parseSay() Stmt {
	line := p.advance().Line // 说
	// 说（甲，乙） 这种带括号的写法：括号里第一层出现逗号就按“多个参数”处理
	if p.isOp("(") && p.parenHasComma() {
		p.advance() // (
		items := []Expr{}
		if !p.isOp(")") {
			items = append(items, p.parseExpr())
			for p.isOp(",") {
				p.advance()
				items = append(items, p.parseExpr())
			}
		}
		p.expectOp(")", "说(...) 少了右括号「)」")
		return &SayStmt{Items: items, Line: line}
	}
	items := []Expr{p.parseExpr()}
	for p.isOp(",") {
		p.advance()
		items = append(items, p.parseExpr())
	}
	return &SayStmt{Items: items, Line: line}
}

// parenHasComma：当前位置是「(」，往后数到与它配对的「)」之前，
// 第一层（不在别的括号里）有没有逗号。
func (p *Parser) parenHasComma() bool {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		t := p.toks[i]
		if t.Type != tOp {
			continue
		}
		switch t.Str {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
			if depth == 0 {
				return false
			}
		case ",":
			if depth == 1 {
				return true
			}
		}
	}
	return false
}

func (p *Parser) parseIf() Stmt {
	line := p.advance().Line // 若
	test := p.parseExpr()
	body := p.parseBlock()
	arms := []IfArm{{Cond: test, Body: body}}
	p.skipNewlines()
	for p.isKW("否则若") {
		p.advance()
		t := p.parseExpr()
		b := p.parseBlock()
		arms = append(arms, IfArm{Cond: t, Body: b})
		p.skipNewlines()
	}
	var orelse *Block
	if p.isKW("否则") {
		p.advance()
		orelse = p.parseBlock()
	}
	return &IfStmt{Arms: arms, Else: orelse, Line: line}
}

func (p *Parser) parseWhile() Stmt {
	line := p.advance().Line // 当
	test := p.parseExpr()
	body := p.parseBlock()
	return &WhileStmt{Cond: test, Body: body, Line: line}
}

func (p *Parser) parseFor() Stmt {
	line := p.advance().Line // 遍历
	if !p.isType(tIdent) {
		p.errHere("「遍历」后面要跟一个变量名，比如「遍历 甲 从 1 到 10：」")
	}
	name := p.advance().Str
	if p.isKW("在") {
		p.advance()
		it := p.parseExpr()
		body := p.parseBlock()
		return &ForInStmt{Name: name, Iter: it, Body: body, Line: line}
	}
	if p.isKW("从") {
		p.advance()
		start := p.parseExpr()
		if !p.isKW("到") {
			p.errHere("「从 ... 到 ...」里少了「到」")
		}
		p.advance()
		stop := p.parseExpr()
		var step Expr
		if p.isKW("步") {
			p.advance()
			step = p.parseExpr()
		}
		body := p.parseBlock()
		return &ForRangeStmt{Name: name, Start: start, Stop: stop, Step: step, Body: body, Line: line}
	}
	p.errHere("「遍历 变量」后面要写「在 列表」或「从 起点 到 终点」")
	return nil
}

// parseParams 解析参数列表；支持「名字: 类型 = 默认值」，默认值只能从右往左出现。
func (p *Parser) parseParams() []Param {
	params := []Param{}
	seenDefault := false
	if !p.isOp(")") {
		for {
			if !p.isType(tIdent) {
				p.errHere("参数必须是变量名")
			}
			pline := p.peek().Line
			pname := p.advance().Str
			ptype := ""
			if p.isOp(":") {
				p.advance()
				ptype = p.parseTypeName()
			}
			var def Expr
			if p.isOp("=") {
				p.advance()
				def = p.parseExpr()
				seenDefault = true
			} else if seenDefault {
				_ = pline
				p.errHere("带默认值的参数后面不能再有没有默认值的参数")
			}
			params = append(params, Param{Name: pname, Type: ptype, Default: def})
			if p.isOp(",") {
				p.advance()
				continue
			}
			break
		}
	}
	return params
}

func (p *Parser) parseFunc() Stmt {
	line := p.advance().Line // 法
	// 2.4 运算符重载：类里可以定义名为 加/减/乘/除/取余 的方法（这些原本是运算符关键字）
	opMethod := p.peek().Type == tKW && (p.peek().Str == "加" || p.peek().Str == "减" || p.peek().Str == "乘" || p.peek().Str == "除" || p.peek().Str == "取余")
	if !p.isType(tIdent) && !opMethod {
		p.errHere("「法」后面要跟函数名，比如「法 加(甲, 乙)：」")
	}
	name := p.advance().Str
	typeParams := []string{}
	if p.isOp("<") {
		typeParams = p.parseTypeParams()
	}
	p.expectOp("(", "函数名后面要跟「(参数)」")
	params := p.parseParams()
	p.expectOp(")", "参数列表少了右括号「)」")
	retType := ""
	if p.isOp("->") {
		p.advance()
		retType = p.parseTypeName()
	}
	body := p.parseBlock()
	return &FuncDefStmt{Name: name, TypeParams: typeParams, Params: params, ReturnType: retType, Body: body, Line: line}
}

// parseTypeParams 解析声明里的类型参数列表，如 <T>、<T, U>（2.17）。
func (p *Parser) parseTypeParams() []string {
	p.expectOp("<", "类型参数列表要用「<...>」")
	out := []string{}
	seen := map[string]bool{}
	for {
		if !p.isType(tIdent) {
			p.errHere("「<」后面要跟类型参数名，比如「<T>」或「<T, U>」")
		}
		tok := p.advance()
		if seen[tok.Str] {
			p.errHere("类型参数「" + tok.Str + "」重复声明了")
		}
		seen[tok.Str] = true
		out = append(out, tok.Str)
		if p.isOp(",") {
			p.advance()
			continue
		}
		break
	}
	p.expectTypeClose()
	return out
}

// parseTypeArgs 解析类型实参列表，如 <整数32>、<T, 文>（2.17）。
func (p *Parser) parseTypeArgs() []string {
	p.expectOp("<", "类型实参列表要用「<...>」")
	out := []string{}
	for {
		out = append(out, p.parseTypeName())
		if p.isOp(",") {
			p.advance()
			continue
		}
		break
	}
	p.expectTypeClose()
	return out
}

func (p *Parser) parseTypeName() string {
	t := p.peek()
	if t.Type == tIdent || (t.Type == tKW && (t.Str == "空" || t.Str == "法")) {
		p.advance()
		name := t.Str
		if name == "小于" {
			name = "<"
		}
		// 2.16：参数化类型与可空类型，例如「列<整数32>」「典<文, 数>」「可空<整数32>」。
		if p.isOp("<") {
			p.advance()
			args := []string{}
			for {
				args = append(args, p.parseTypeName())
				if p.isOp(",") {
					p.advance()
					continue
				}
				break
			}
			p.expectTypeClose()
			return name + "<" + strings.Join(args, ",") + ">"
		}
		return name
	}
	p.errHere("类型标注后面要跟类型名，比如「数」「文」「真假」「列<整数32>」「典<文, 数>」「可空<整数32>」或类名")
	return ""
}

// expectTypeClose 吃掉类型参数的右尖括号。嵌套泛型末尾的「>>」会被词法器当成
// 一个右移运算符，这里把它拆成两个右尖括号，保证「列<列<整数32>>」能解析。
func (p *Parser) expectTypeClose() {
	if p.isOp(">") {
		p.advance()
		return
	}
	if p.isOp(">>") {
		p.toks[p.pos].Str = ">"
		return
	}
	if p.isOp(">=") {
		p.toks[p.pos].Str = "="
		return
	}
	p.errHere("泛型类型少了右尖括号「>」")
}

func (p *Parser) parseClass() Stmt {
	line := p.advance().Line // 类
	if !p.isType(tIdent) {
		p.errHere("「类」后面要跟类名，比如「类 玩家：」")
	}
	name := p.advance().Str
	typeParams := []string{}
	if p.isOp("<") {
		typeParams = p.parseTypeParams()
	}
	parent := ""
	implements := []string{}
	for {
		if p.isKW("继承") {
			p.advance()
			if parent != "" {
				p.errHere("一个类只能继承一个父类（六书和 Java/Python 一样是单继承）")
			}
			if !p.isType(tIdent) {
				p.errHere("「继承」后面要跟父类名，比如「类 狗 继承 动物：」")
			}
			parent = p.advance().Str
			continue
		}
		if p.isKW("实现") {
			p.advance()
			for {
				if !p.isType(tIdent) {
					p.errHere("「实现」后面要跟接口名，比如「类 狗 实现 会叫：」")
				}
				implements = append(implements, p.advance().Str)
				if p.isOp(",") {
					p.advance()
					continue
				}
				break
			}
			continue
		}
		break
	}
	p.expectOp(":", "类名后面要跟冒号「：」")
	if !p.isType(tNewline) {
		p.errHere("类定义后面要换行，并缩进写属性和方法")
	}
	p.advance()
	p.skipNewlines()
	if !p.isType(tIndent) {
		p.errHere("类里面的属性和方法要缩进 4 个空格")
	}
	p.advance()
	cls := &ClassDefStmt{Name: name, TypeParams: typeParams, Parent: parent, Implements: implements, Line: line}
	for {
		p.skipNewlines()
		if p.isType(tDedent) {
			p.advance()
			break
		}
		if p.isType(tEOF) {
			break
		}
		if p.isType(tIndent) {
			p.errHere("这一行的缩进比类里的属性和方法多了一层")
		}
		if p.isKW("属性") {
			fl := p.advance().Line
			if !p.isType(tIdent) {
				p.errHere("「属性」后面要跟字段名，比如「属性 生命 为 100」")
			}
			fname := p.advance().Str
			ftype := ""
			if p.isOp(":") {
				p.advance()
				ftype = p.parseTypeName()
			}
			var def Expr
			if p.isKW("为") || p.isOp("=") {
				p.advance()
				def = p.parseExpr()
			}
			p.checkStmtEnd()
			cls.Fields = append(cls.Fields, ClassField{Name: fname, Type: ftype, Default: def, Line: fl})
		} else if p.isKW("法") {
			fd, ok := p.parseFunc().(*FuncDefStmt)
			if !ok {
				p.errHere("类里面的方法写法不对")
			}
			cls.Methods = append(cls.Methods, fd)
		} else {
			p.errHere("类里面只能写「属性 名字 为 默认值」或「法 方法(...)：」")
		}
	}
	return cls
}

func (p *Parser) parseInterface() Stmt {
	line := p.advance().Line // 接口
	if !p.isType(tIdent) {
		p.errHere("「接口」后面要跟接口名，比如「接口 会叫：」")
	}
	name := p.advance().Str
	p.expectOp(":", "接口名后面要跟冒号「：」")
	if !p.isType(tNewline) {
		p.errHere("接口定义后面要换行，并缩进写方法签名，比如「    法 叫声() -> 文」")
	}
	p.advance()
	p.skipNewlines()
	if !p.isType(tIndent) {
		p.errHere("接口里面的方法签名要缩进 4 个空格")
	}
	p.advance()
	iface := &InterfaceDefStmt{Name: name, Line: line}
	for {
		p.skipNewlines()
		if p.isType(tDedent) {
			p.advance()
			break
		}
		if p.isType(tEOF) {
			break
		}
		if p.isType(tIndent) {
			p.errHere("这一行的缩进比接口里的方法多了一层")
		}
		if !p.isKW("法") {
			p.errHere("接口里面只能写「法 方法名(参数) -> 返回类型」这样的方法签名（没有方法体）")
		}
		ml := p.advance().Line
		if !p.isType(tIdent) {
			p.errHere("接口方法名必须是名字")
		}
		mname := p.advance().Str
		p.expectOp("(", "接口方法名后面要跟「(参数)」")
		params := p.parseParams()
		p.expectOp(")", "接口方法参数列表少了右括号「)」")
		ret := ""
		if p.isOp("->") {
			p.advance()
			ret = p.parseTypeName()
		}
		p.checkStmtEnd()
		iface.Methods = append(iface.Methods, InterfaceMethod{Name: mname, Params: params, ReturnType: ret, Line: ml})
	}
	return iface
}

func (p *Parser) parseEnum() Stmt {
	line := p.advance().Line // 枚举
	if !p.isType(tIdent) {
		p.errHere("「枚举」后面要跟枚举名，比如「枚举 颜色：」")
	}
	name := p.advance().Str
	p.expectOp(":", "枚举名后面要跟冒号「：」")
	members := []string{}
	if p.isType(tNewline) {
		p.advance()
		p.skipNewlines()
		if !p.isType(tIndent) {
			p.errHere("枚举成员要缩进写，每行一个名字")
		}
		p.advance()
		for {
			p.skipNewlines()
			if p.isType(tDedent) {
				p.advance()
				break
			}
			if p.isType(tEOF) {
				break
			}
			if !p.isType(tIdent) {
				p.errHere("枚举成员必须是名字")
			}
			members = append(members, p.advance().Str)
			if p.isOp(",") {
				p.advance()
			}
			p.checkStmtEnd()
		}
	} else {
		for {
			if !p.isType(tIdent) {
				p.errHere("枚举成员必须是名字")
			}
			members = append(members, p.advance().Str)
			if p.isOp(",") {
				p.advance()
				continue
			}
			break
		}
	}
	if len(members) == 0 {
		panic(&LSErr{Msg: "枚举至少要有一个成员", Line: line})
	}
	return &EnumDefStmt{Name: name, Members: members, Line: line}
}

func (p *Parser) parseTry() Stmt {
	line := p.advance().Line // 尝试
	tryBody := p.parseBlock()
	p.skipNewlines()
	var catchName string
	var catchBody, finallyBody *Block
	if p.isKW("捕获") {
		p.advance()
		if p.isType(tIdent) {
			catchName = p.advance().Str
		} else {
			catchName = "错误"
		}
		catchBody = p.parseBlock()
		p.skipNewlines()
	}
	if p.isKW("最后") {
		p.advance()
		finallyBody = p.parseBlock()
	}
	if catchBody == nil && finallyBody == nil {
		panic(&LSErr{Msg: "「尝试」后面至少要跟一个「捕获」或「最后」", Line: line})
	}
	return &TryStmt{Try: tryBody, CatchName: catchName, Catch: catchBody, Finally: finallyBody, Line: line}
}

func (p *Parser) parseMatch() Stmt {
	line := p.advance().Line // 匹配
	subject := p.parseExpr()
	if !p.isOp(":") {
		p.errHere("「匹配 表达式」后面要跟冒号「：」")
	}
	p.advance()
	if !p.isType(tNewline) {
		p.errHere("匹配语句的冒号后面要换行，并缩进写「情况 值：」或「否则：」")
	}
	p.advance()
	p.skipNewlines()
	if !p.isType(tIndent) {
		p.errHere("匹配里面的「情况」和「否则」要缩进 4 个空格")
	}
	p.advance()
	m := &MatchStmt{Subject: subject, Line: line}
	hasDefault := false
	for {
		p.skipNewlines()
		if p.isType(tDedent) {
			p.advance()
			break
		}
		if p.isType(tEOF) {
			break
		}
		if p.isType(tIndent) {
			p.errHere("这一行的缩进比「情况」多了一层")
		}
		if p.isKW("情况") {
			if hasDefault {
				p.errHere("「否则」后面不能再写「情况」")
			}
			cl := p.advance().Line
			pats := []Expr{p.parseExpr()}
			for p.isOp(",") {
				p.advance()
				pats = append(pats, p.parseExpr())
			}
			body := p.parseBlock()
			m.Cases = append(m.Cases, MatchCase{Patterns: pats, Body: body, Line: cl})
		} else if p.isKW("否则") {
			if hasDefault {
				p.errHere("一个「匹配」里只能有一个「否则」")
			}
			p.advance()
			m.Default = p.parseBlock()
			hasDefault = true
		} else {
			p.errHere("「匹配」里面只能写「情况 值：」或「否则：」")
		}
	}
	if len(m.Cases) == 0 && m.Default == nil {
		p.errHere("「匹配」里面至少要有一种「情况」或「否则」")
	}
	return m
}

func (p *Parser) parseBlock() *Block {
	if !p.isOp(":") {
		t := p.peek()
		p.errGot(fmt.Sprintf("这里缺少「：」（看到的是「%s」）。块的第一行末尾要有冒号，例如「若 甲 大于 0：」「法 打招呼()：」「遍历 x 在 列表：」", tokDesc(t)), t)
	}
	colon := p.advance()

	if p.isType(tNewline) {
		p.advance()
		p.skipNewlines()
		if !p.isType(tIndent) {
			p.errGot("「：」后面要换行，并把语句块缩进 4 个空格", colon)
		}
		p.advance() // INDENT
		p.depth++
		b := &Block{Line: colon.Line}
		for {
			p.skipNewlines()
			if p.isType(tDedent) {
				p.advance()
				break
			}
			if p.isType(tEOF) {
				break
			}
			if p.isType(tIndent) {
				p.errHere("这一行的缩进比上面多了一层，是不是多敲了空格？把这一行前面的空格删掉，让它和上一层对齐")
			}
			s := p.parseStmt()
			if !isCompound(s) {
				p.checkStmtEnd()
			}
			b.Stmts = append(b.Stmts, s)
		}
		p.depth--
		if len(b.Stmts) == 0 {
			p.errGot("缩进的语句块里至少要有一句", colon)
		}
		return b
	}
	// 单行写法：若 甲 > 3：说 "大了"
	p.depth++
	s := p.parseStmt()
	p.depth--
	if !isCompound(s) {
		p.checkStmtEnd()
	}
	return &Block{Stmts: []Stmt{s}, Line: colon.Line}
}

// ---------- 表达式 ----------

func (p *Parser) opValue(t Token) string {
	if t.Type == tOp {
		if _, ok := precedence[t.Str]; ok {
			return t.Str
		}
	}
	if t.Type == tKW {
		if v, ok := wordOps[t.Str]; ok {
			return v
		}
	}
	return ""
}

func (p *Parser) parseExpr() Expr { return p.parseExprPrec(1) }

func (p *Parser) parseExprPrec(minPrec int) Expr {
	left := p.parseUnary()
	for {
		t := p.peek()
		if t.Type != tOp && t.Type != tKW {
			break
		}
		op := p.opValue(t)
		if op == "" {
			break
		}
		prec, ok := precedence[op]
		if !ok || prec < minPrec {
			break
		}
		p.advance()
		nextMin := prec + 1
		if op == "**" {
			nextMin = prec
		}
		right := p.parseExprPrec(nextMin)
		left = &BinOp{Op: op, L: left, R: right, Line: t.Line}
	}
	return left
}

func (p *Parser) parseUnary() Expr {
	t := p.peek()
	if t.Type == tOp && (t.Str == "-" || t.Str == "+" || t.Str == "!" || t.Str == "~") {
		p.advance()
		return &UnaryOp{Op: t.Str, X: p.parseUnary(), Line: t.Line}
	}
	if t.Type == tKW && (t.Str == "非" || t.Str == "位非") {
		p.advance()
		op := "!"
		if t.Str == "位非" {
			op = "~"
		}
		return &UnaryOp{Op: op, X: p.parseUnary(), Line: t.Line}
	}
	return p.parsePostfix()
}

func (p *Parser) parsePostfix() Expr {
	node := p.parsePrimary()
	for {
		if p.isOp("(") {
			tok := p.advance()
			args := []Expr{}
			if !p.isOp(")") {
				args = append(args, p.parseExpr())
				for p.isOp(",") {
					p.advance()
					if p.isOp(")") {
						break
					}
					args = append(args, p.parseExpr())
				}
			}
			p.expectOp(")", "函数调用少了右括号「)」")
			node = &CallExpr{Fn: node, Args: args, Line: tok.Line}
		} else if p.isOp("[") {
			tok := p.advance()
			node = p.parseSubscript(node, tok)
		} else if p.isOp(".") {
			tok := p.advance()
			mt := p.peek()
			memberOpName := mt.Type == tKW && (mt.Str == "加" || mt.Str == "减" || mt.Str == "乘" || mt.Str == "除" || mt.Str == "取余")
			if !p.isType(tIdent) && !memberOpName {
				p.errHere("「.」后面要跟字段名或方法名，比如「玩家.生命」")
			}
			node = &MemberExpr{Obj: node, Name: p.advance().Str, Line: tok.Line}
		} else {
			break
		}
	}
	return node
}

func (p *Parser) parseSubscript(obj Expr, tok Token) Expr {
	if p.isOp(":") {
		p.advance()
		var stop Expr
		if !p.isOp("]") {
			stop = p.parseExpr()
		}
		p.expectOp("]", "下标少了右括号「]」")
		return &SliceExpr{Obj: obj, Start: nil, Stop: stop, Line: tok.Line}
	}
	start := p.parseExpr()
	if p.isOp(":") {
		p.advance()
		var stop Expr
		if !p.isOp("]") {
			stop = p.parseExpr()
		}
		p.expectOp("]", "下标少了右括号「]」")
		return &SliceExpr{Obj: obj, Start: start, Stop: stop, Line: tok.Line}
	}
	p.expectOp("]", "下标少了右括号「]」")
	return &IndexExpr{Obj: obj, Idx: start, Line: tok.Line}
}

func (p *Parser) parsePrimary() Expr {
	t := p.peek()
	switch t.Type {
	case tNumber:
		p.advance()
		return &Literal{Val: t.Num, Line: t.Line}
	case tString:
		p.advance()
		return p.makeString(t)
	case tKW:
		switch t.Str {
		case "真":
			p.advance()
			return &Literal{Val: true, Line: t.Line}
		case "假":
			p.advance()
			return &Literal{Val: false, Line: t.Line}
		case "空":
			p.advance()
			return &Literal{Val: nil, Line: t.Line}
		case "法":
			// 匿名函数表达式：法(甲, 乙 = 2)：甲 + 乙
			p.advance()
			p.expectOp("(", "匿名函数「法」后面要跟「(参数)」")
			params := p.parseParams()
			p.expectOp(")", "匿名函数的参数列表少了右括号「)」")
			retType := ""
			if p.isOp("->") {
				p.advance()
				retType = p.parseTypeName()
			}
			p.expectOp(":", "匿名函数参数后面要跟冒号「：」和表达式")
			body := p.parseExpr()
			return &LambdaExpr{Params: params, ReturnType: retType, Body: body, Line: t.Line}
		case "新建":
			p.advance()
			if !p.isType(tIdent) {
				p.errHere("「新建」后面要跟类名，比如「新建 玩家(100)」")
			}
			cls := p.advance().Str
			typeArgs := []string{}
			if p.isOp("<") {
				typeArgs = p.parseTypeArgs()
			}
			p.expectOp("(", "类名后面要跟「(构造参数)」")
			args := []Expr{}
			if !p.isOp(")") {
				args = append(args, p.parseExpr())
				for p.isOp(",") {
					p.advance()
					if p.isOp(")") {
						break
					}
					args = append(args, p.parseExpr())
				}
			}
			p.expectOp(")", "构造参数少了右括号「)」")
			return &NewExpr{Class: cls, TypeArgs: typeArgs, Args: args, Line: t.Line}
		}
	case tIdent:
		p.advance()
		return &Var{Name: t.Str, Line: t.Line}
	case tOp:
		switch t.Str {
		case "(":
			p.advance()
			e := p.parseExpr()
			p.expectOp(")", "有一个「(」没有配对的「)」")
			return e
		case "[":
			p.advance()
			if p.isOp("]") {
				p.advance()
				return &ListLit{Line: t.Line}
			}
			elm := p.parseExpr()
			if p.isKW("遍历") {
				return p.parseListComp(elm, t.Line)
			}
			items := []Expr{elm}
			for p.isOp(",") {
				p.advance()
				if p.isOp("]") {
					break
				}
				items = append(items, p.parseExpr())
			}
			p.expectOp("]", "列表少了右括号「]」")
			return &ListLit{Items: items, Line: t.Line}
		case "{":
			p.advance()
			if p.isOp("}") {
				p.advance()
				return &DictLit{Line: t.Line}
			}
			k := p.parseExpr()
			p.expectOp(":", "字典里 键 和 值 之间要用冒号「：」")
			v := p.parseExpr()
			if p.isKW("遍历") {
				return p.parseDictComp(k, v, t.Line)
			}
			keys := []Expr{k}
			vals := []Expr{v}
			for p.isOp(",") {
				p.advance()
				if p.isOp("}") {
					break
				}
				kk := p.parseExpr()
				p.expectOp(":", "字典里 键 和 值 之间要用冒号「：」")
				vv := p.parseExpr()
				keys = append(keys, kk)
				vals = append(vals, vv)
			}
			p.expectOp("}", "字典少了右括号「}」")
			return &DictLit{Keys: keys, Vals: vals, Line: t.Line}
		}
	}
	p.errGot(fmt.Sprintf("这里应该是一个值（数字、文字、变量……），却看到了「%s」", tokDesc(t)), t)
	return nil
}

// parseCompTail 解析推导式里「遍历 变量 在 列表 / 从 起 到 止 [步 s] [若 条件]」部分。
func (p *Parser) parseCompTail() (name string, iter Expr, start, end, step Expr, rng bool, cond Expr) {
	if !p.isType(tIdent) {
		p.errHere("推导式里「遍历」后面要跟一个变量名")
	}
	name = p.advance().Str
	if p.isKW("在") {
		p.advance()
		iter = p.parseExpr()
		rng = false
	} else if p.isKW("从") {
		p.advance()
		start = p.parseExpr()
		if !p.isKW("到") {
			p.errHere("推导式「从 ... 到 ...」里少了「到」")
		}
		p.advance()
		end = p.parseExpr()
		if p.isKW("步") {
			p.advance()
			step = p.parseExpr()
		}
		rng = true
	} else {
		p.errHere("推导式里变量后面要写「在 列表」或「从 起点 到 终点」")
	}
	if p.isKW("若") {
		p.advance()
		cond = p.parseExpr()
	}
	return
}

// parseListComp 解析列表推导式（elm 是已经解析好的元素表达式）。
func (p *Parser) parseListComp(elm Expr, line int) Expr {
	p.advance() // 遍历
	name, iter, start, end, step, rng, cond := p.parseCompTail()
	p.expectOp("]", "列表推导式少了右方括号「]」")
	switch elm.(type) {
	case *ListComp, *DictComp:
		p.errHere("2.6 暂不支持嵌套推导式（一层里面再写一层推导式）")
	}
	return &ListComp{Elm: elm, Var: name, Iter: iter, Start: start, End: end, Step: step, Cond: cond, Range: rng, Line: line}
}

// parseDictComp 解析字典推导式（key/val 是已经解析好的键、值表达式）。
func (p *Parser) parseDictComp(key, val Expr, line int) Expr {
	p.advance() // 遍历
	name, iter, start, end, step, rng, cond := p.parseCompTail()
	p.expectOp("}", "字典推导式少了右花括号「}」")
	switch key.(type) {
	case *ListComp, *DictComp:
		p.errHere("2.6 暂不支持嵌套推导式（一层里面再写一层推导式）")
	}
	switch val.(type) {
	case *ListComp, *DictComp:
		p.errHere("2.6 暂不支持嵌套推导式（一层里面再写一层推导式）")
	}
	return &DictComp{Key: key, Val: val, Var: name, Iter: iter, Start: start, End: end, Step: step, Cond: cond, Range: rng, Line: line}
}

func (p *Parser) makeString(tok Token) Expr {
	raw := tok.Str
	if !containsRune(raw, '{') {
		return &Literal{Val: raw, Line: tok.Line}
	}
	rs := []rune(raw)
	parts := []InterpPart{}
	var buf []rune
	flushLit := func() {
		if len(buf) > 0 {
			parts = append(parts, InterpPart{Lit: string(buf)})
			buf = nil
		}
	}
	i := 0
	for i < len(rs) {
		c := rs[i]
		if c == '\\' && i+1 < len(rs) && (rs[i+1] == '{' || rs[i+1] == '}') {
			buf = append(buf, rs[i+1])
			i += 2
			continue
		}
		if c == '{' {
			flushLit()
			depth := 1
			j := i + 1
			for j < len(rs) && depth > 0 {
				if rs[j] == '{' {
					depth++
				} else if rs[j] == '}' {
					depth--
				}
				j++
			}
			if depth != 0 {
				panic(&LSErr{Msg: "字符串里的「{」没有配对的「}」", Line: tok.Line})
			}
			inner := trimSpace(string(rs[i+1 : j-1]))
			if inner == "" {
				panic(&LSErr{Msg: "字符串里的「{}」中间要写一个表达式", Line: tok.Line})
			}
			sub := &Parser{toks: lex(inner)}
			e := sub.parseExpr()
			parts = append(parts, InterpPart{E: e})
			i = j
			continue
		}
		buf = append(buf, c)
		i++
	}
	flushLit()
	return &InterpStr{Parts: parts, Line: tok.Line}
}

func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}

func trimSpace(s string) string {
	// 只去掉头和尾的空格/制表符
	rs := []rune(s)
	a, b := 0, len(rs)
	for a < b && (rs[a] == ' ' || rs[a] == '\t' || rs[a] == '\n' || rs[a] == '\r') {
		a++
	}
	for b > a && (rs[b-1] == ' ' || rs[b-1] == '\t' || rs[b-1] == '\n' || rs[b-1] == '\r') {
		b--
	}
	return string(rs[a:b])
}
