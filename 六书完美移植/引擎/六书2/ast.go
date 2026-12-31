package main

// ============================================================
// 语法树（AST）
// ============================================================

// ---------- 表达式 ----------

type Expr interface{ isExpr() }

type Literal struct {
	Val  Value
	Line int
}

type InterpPart struct {
	Lit string // 字面部分
	E   Expr   // 如果 E != nil，这一部分是 {表达式}
}

type InterpStr struct {
	Parts []InterpPart
	Line  int
}

type Var struct {
	Name string
	Line int
}

type BinOp struct {
	Op   string
	L, R Expr
	Line int
}

type UnaryOp struct {
	Op   string
	X    Expr
	Line int
}

type ListLit struct {
	Items []Expr
	Line  int
}

type DictLit struct {
	Keys []Expr
	Vals []Expr
	Line int
}

type IndexExpr struct {
	Obj, Idx Expr
	Line     int
}

type SliceExpr struct {
	Obj, Start, Stop Expr
	Line             int
}

type CallExpr struct {
	Fn   Expr
	Args []Expr
	Line int
}

type MemberExpr struct {
	Obj  Expr
	Name string
	Line int
}

type NewExpr struct {
	Class    string
	TypeArgs []string // 2.17：泛型类实例化类型参数，如 新建 盒子<整数32>(...)
	Args     []Expr
	Line     int
}

// ListComp 是 2.6 列表推导式：[元素 遍历 变量 在 列表 若 条件]
// 或 [元素 遍历 变量 从 起 到 止 [步 s] 若 条件]。Range=true 时用区间，否则遍历 Iter。
type ListComp struct {
	Elm   Expr
	Var   string
	Iter  Expr
	Start Expr
	End   Expr
	Step  Expr
	Cond  Expr
	Range bool
	Line  int
}

// DictComp 是 2.6 字典推导式：{键: 值 遍历 变量 在 列表 若 条件}（区间同理）。
type DictComp struct {
	Key   Expr
	Val   Expr
	Var   string
	Iter  Expr
	Start Expr
	End   Expr
	Step  Expr
	Cond  Expr
	Range bool
	Line  int
}

// LambdaExpr 是匿名函数：法(甲, 乙 = 2)：甲 + 乙
type LambdaExpr struct {
	Params     []Param
	ReturnType string
	Body       Expr
	Line       int
}

func (*Literal) isExpr()    {}
func (*InterpStr) isExpr()  {}
func (*Var) isExpr()        {}
func (*BinOp) isExpr()      {}
func (*UnaryOp) isExpr()    {}
func (*ListLit) isExpr()    {}
func (*DictLit) isExpr()    {}
func (*IndexExpr) isExpr()  {}
func (*SliceExpr) isExpr()  {}
func (*CallExpr) isExpr()   {}
func (*MemberExpr) isExpr() {}
func (*NewExpr) isExpr()    {}
func (*LambdaExpr) isExpr() {}
func (*ListComp) isExpr()   {}
func (*DictComp) isExpr()   {}

// ---------- 语句 ----------

type Stmt interface{ isStmt() }

type AssignStmt struct {
	Name        string
	Names       []string // 2.3：多变量解构声明（设 [甲, 乙] 为 ... / 设 甲, 乙 为 ...）；旧代码只填 Name
	Val         Expr
	Const       bool   // 2.3：常量绑定，不可重新赋值
	Destructure bool   // 2.3：方括号解构（即使只有一个变量也从列表拆）
	Type        string // 2.15：可选的单变量静态类型标注（设 甲: 整数32 = 1）；空串表示不标注
	Line        int
}

// assignNames：统一取赋值语句声明的所有名字（兼容只填 Name 的旧节点）。
func assignNames(x *AssignStmt) []string {
	if len(x.Names) > 0 {
		return x.Names
	}
	return []string{x.Name}
}

type IndexAssignStmt struct {
	Obj, Idx, Val Expr
	Line          int
}

type SetFieldStmt struct {
	Obj   Expr
	Field string
	Val   Expr
	Line  int
}

type SayStmt struct {
	Items []Expr
	Line  int
}

type ExprStmt struct {
	X    Expr
	Line int
}

type IfArm struct {
	Cond Expr
	Body *Block
}

type IfStmt struct {
	Arms []IfArm
	Else *Block
	Line int
}

type WhileStmt struct {
	Cond Expr
	Body *Block
	Line int
}

type ForInStmt struct {
	Name string
	Iter Expr
	Body *Block
	Line int
}

type ForRangeStmt struct {
	Name        string
	Start, Stop Expr
	Step        Expr
	Body        *Block
	Line        int
}

type Param struct {
	Name    string
	Type    string // 可选类型标注；空字符串表示不检查
	Default Expr   // 可选默认值；nil 表示必填
}

type FuncDefStmt struct {
	Name       string
	TypeParams []string // 2.17：泛型类型参数（如 <T, U>），运行时擦除
	Params     []Param
	ReturnType string
	Body       *Block
	Line       int
}

type ClassField struct {
	Name    string
	Type    string // 2.17：可选字段类型标注（属性 值: T）
	Default Expr   // 可以为 nil，表示默认是空
	Line    int
}

type ClassDefStmt struct {
	Name       string
	TypeParams []string // 2.17：泛型类类型参数（如 <T>），运行时擦除
	Parent     string   // 可选父类名（单继承）
	Implements []string // 可选实现的接口名（可多个）
	Fields     []ClassField
	Methods    []*FuncDefStmt
	Line       int
}

// InterfaceMethod 是接口里声明的方法签名（没有方法体）。
type InterfaceMethod struct {
	Name       string
	Params     []Param
	ReturnType string
	Line       int
}

// InterfaceDefStmt 是接口定义：接口 名字：法 方法(...) -> 类型
type InterfaceDefStmt struct {
	Name    string
	Methods []InterfaceMethod
	Line    int
}

type EnumDefStmt struct {
	Name    string
	Members []string
	Line    int
}

type TryStmt struct {
	Try       *Block
	CatchName string
	Catch     *Block
	Finally   *Block
	Line      int
}

type ThrowStmt struct {
	Val  Expr
	Line int
}

type MatchCase struct {
	Patterns []Expr
	Body     *Block
	Line     int
}

// MatchStmt 是值匹配：匹配 表达式：情况 1：… 情况 2, 3：… 否则：…
type MatchStmt struct {
	Subject Expr
	Cases   []MatchCase
	Default *Block
	Line    int
}

type ReturnStmt struct {
	Val  Expr
	Line int
}

type BreakStmt struct{ Line int }

type ContinueStmt struct{ Line int }

type ImportStmt struct {
	Path  string
	Alias string   // 命名空间引入：`引入 "路径" 为 别名`；空串表示旧式文本包含
	Self  bool     // 选择性引入：`自 "路径" 引入 甲, 乙`
	Names []string // 选择性引入公开名字
	Line  int
	// 原生编译期填的入口绝对路径（运行时 ev.loadModule 直接用），解释器不用。
	Resolved string
	// 原生编译期填的模块展示名（运行期错误消息用）。
	ResolvedName string
}

// ExportStmt 是模块顶层的导出声明：`导出 甲, 乙`（上下文关键字，不是保留字）。
type ExportStmt struct {
	Names []string
	Line  int
}

// ModuleDeclStmt 是可选的模块名声明：`模块 名字`（上下文关键字）。
type ModuleDeclStmt struct {
	Name string
	Line int
}

type Block struct {
	Stmts []Stmt
	Line  int
}

func (*AssignStmt) isStmt()       {}
func (*IndexAssignStmt) isStmt()  {}
func (*SetFieldStmt) isStmt()     {}
func (*SayStmt) isStmt()          {}
func (*ExprStmt) isStmt()         {}
func (*IfStmt) isStmt()           {}
func (*WhileStmt) isStmt()        {}
func (*ForInStmt) isStmt()        {}
func (*ForRangeStmt) isStmt()     {}
func (*FuncDefStmt) isStmt()      {}
func (*ClassDefStmt) isStmt()     {}
func (*InterfaceDefStmt) isStmt() {}
func (*EnumDefStmt) isStmt()      {}
func (*TryStmt) isStmt()          {}
func (*ThrowStmt) isStmt()        {}
func (*MatchStmt) isStmt()        {}
func (*ReturnStmt) isStmt()       {}
func (*BreakStmt) isStmt()        {}
func (*ContinueStmt) isStmt()     {}
func (*ImportStmt) isStmt()       {}
func (*ExportStmt) isStmt()       {}
func (*ModuleDeclStmt) isStmt()   {}
func (*Block) isStmt()            {}
