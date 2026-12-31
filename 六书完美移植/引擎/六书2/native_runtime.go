package main

// 原生运行时模板（被拼接到生成的 Go 程序末尾）。

const nativeRuntime = `
var stdin = bufio.NewReaderSize(os.Stdin, 1<<16)

func readStdinLine() (string, bool) {
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	return line, true
}

type nFieldDef struct {
	Name string
	Line int
	Fn   func(*Env) Value
}

type nMethodDef struct {
	Name  string
	Line  int
	Build func(*Class) *UserFunc
}

var nClassFields = map[*Class][]nFieldDef{}

func nDefineInterface(env *Env, name string, methods []InterfaceMethod, line int) {
	seen := map[string]bool{}
	for _, m := range methods {
		if seen[m.Name] {
			errf(line, "接口「%s」里重复声明了方法「%s」", name, m.Name)
		}
		seen[m.Name] = true
	}
	env.define(name, &Interface{Name: name, Methods: methods})
}

func nDefineClass(env *Env, name, parentName string, implements []string, fields []nFieldDef, methods []nMethodDef, line int) *Class {
	var parent *Class
	if parentName != "" {
		pv := env.get(parentName, line)
		pc, ok := pv.(*Class)
		if !ok {
			errf(line, "「继承」后面必须是已经定义的类名，「%s」不是类", parentName)
		}
		for c := pc; c != nil; c = c.Parent {
			if c.Name == name {
				errf(line, "类「%s」继承「%s」形成了循环继承", name, parentName)
			}
		}
		parent = pc
	}
	cls := &Class{Name: name, Parent: parent, Defaults: map[string]Expr{}, Methods: map[string]*UserFunc{}, Closure: env}
	var defs []nFieldDef
	if parent != nil {
		defs = append(defs, nClassFields[parent]...)
		for mn, mf := range parent.Methods {
			cls.Methods[mn] = mf
		}
	}
	seenField := map[string]bool{}
	for _, f := range fields {
		if seenField[f.Name] {
			errf(f.Line, "类「%s」里重复声明了属性「%s」", name, f.Name)
		}
		seenField[f.Name] = true
		if parent != nil {
			if _, isMethod := parent.Methods[f.Name]; isMethod {
				errf(f.Line, "类「%s」的属性「%s」与父类「%s」的方法重名了", name, f.Name, parent.Name)
			}
		}
		replaced := false
		for i := range defs {
			if defs[i].Name == f.Name {
				defs[i] = f
				replaced = true
				break
			}
		}
		if !replaced {
			defs = append(defs, f)
		}
	}
	for _, f := range defs {
		cls.FieldOrder = append(cls.FieldOrder, f.Name)
	}
	seenMethod := map[string]bool{}
	for _, md := range methods {
		if seenMethod[md.Name] {
			errf(md.Line, "类「%s」里重复定义了方法「%s」", name, md.Name)
		}
		seenMethod[md.Name] = true
		for _, f := range defs {
			if f.Name == md.Name {
				errf(md.Line, "类「%s」里的属性和方法重名了：「%s」", name, md.Name)
			}
		}
	}
	for _, md := range methods {
		cls.Methods[md.Name] = md.Build(cls)
	}
	var eff []*Interface
	if parent != nil {
		eff = append(eff, parent.Interfaces...)
	}
	for _, iname := range implements {
		iv := env.get(iname, line)
		iface, ok := iv.(*Interface)
		if !ok {
			errf(line, "「实现」后面必须是已经定义的接口名，「%s」不是接口", iname)
		}
		dup := false
		for _, old := range eff {
			if old == iface {
				dup = true
				break
			}
		}
		if !dup {
			eff = append(eff, iface)
		}
	}
	for _, iface := range eff {
		for _, sig := range iface.Methods {
			m, has := cls.Methods[sig.Name]
			if !has {
				errf(line, "类「%s」声明实现接口「%s」，但缺少方法「%s」", name, iface.Name, sig.Name)
			}
			req, total := 0, len(m.Params)
			for _, mp := range m.Params {
				if mp.Default == nil {
					req++
				}
			}
			want := len(sig.Params)
			if want < req || want > total {
				errf(line, "类「%s」的方法「%s」与接口「%s」的参数个数不符：接口要求 %d 个参数，方法接受 %d 到 %d 个", name, sig.Name, iface.Name, want, req, total)
			}
			for i := 0; i < want; i++ {
				stType, mtType := sig.Params[i].Type, m.Params[i].Type
				if stType != "" && mtType != "" && stType != mtType {
					errf(line, "类「%s」的方法「%s」第 %d 个参数类型「%s」与接口「%s」要求的「%s」不一致", name, sig.Name, i+1, mtType, iface.Name, stType)
				}
			}
			if sig.ReturnType != "" && m.ReturnType != "" && sig.ReturnType != m.ReturnType {
				errf(line, "类「%s」的方法「%s」返回类型「%s」与接口「%s」要求的「%s」不一致", name, sig.Name, m.ReturnType, iface.Name, sig.ReturnType)
			}
		}
	}
	cls.Interfaces = eff
	cls.FieldIdx = make(map[string]int, len(defs))
	for i, f := range defs {
		cls.FieldIdx[f.Name] = i
	}
	nClassFields[cls] = defs
	env.define(name, cls)
	return cls
}

func nDefineEnum(env *Env, name string, members []string, line int) {
	def := &EnumDef{Name: name, Members: map[string]bool{}, Vals: map[string]*EnumVal{}}
	for _, m := range members {
		if def.Members[m] {
			errf(line, "枚举「%s」里重复写了成员「%s」", name, m)
		}
		def.Members[m] = true
		def.Order = append(def.Order, m)
	}
	env.define(name, def)
}

func nNew(ev *Evaluator, env *Env, className string, args []Value, line int) Value {
	cv := env.get(className, line)
	cls, ok := cv.(*Class)
	if !ok {
		errf(line, "「%s」不是一个类，不能用「新建」", className)
	}
	obj := &Object{Class: cls, Fields: map[string]Value{}}
	defEnv := NewEnv(cls.Closure)
	defEnv.define("自我", obj)
	for _, fd := range nClassFields[cls] {
		obj.Fields[fd.Name] = fd.Fn(defEnv)
	}
	if ctor, ok := cls.Methods["构造"]; ok {
		ev.callValue(&BoundMethod{Obj: obj, Fn: ctor}, args, line)
	} else if len(args) > 0 {
		errf(line, "类「%s」没有定义「构造」，不能给 %d 个参数", cls.Name, len(args))
	}
	return obj
}

func nObjValue(o *Object) Value {
	if o == nil {
		return nil
	}
	return o
}

func nNewObj(ev *Evaluator, env *Env, className string, args []Value, line int) *Object {
	v := nNew(ev, env, className, args, line)
	o, _ := v.(*Object)
	return o
}

func nSetField(obj Value, field string, val Value, line int) {
	if mod, ok := obj.(*Module); ok {
		errf(line, "不能给模块「%s」的成员赋值", mod.Name)
	}
	o, ok := obj.(*Object)
	if !ok {
		errf(line, "只有对象才能给属性「%s」赋值，得到的是 %s", field, toText(obj, true))
	}
	if !o.hasDeclaredField(field) {
		errf(line, "类「%s」没有声明过属性「%s」", o.Class.Name, field)
	}
	o.setFieldValue(field, val)
}

func nIndexSet(obj, idx, val Value, line int) {
	switch o := obj.(type) {
	case *List:
		i := checkIndex(idx, o.Len(), line)
		o.SetAt(i, val)
	case *Dict:
		if !isHashable(idx) {
			errf(line, "列表和字典不能当字典的键")
		}
		o.set(idx, val)
	default:
		errf(line, "只有列表和字典能用下标赋值")
	}
}

func checkIndexNum(f float64, n, line int) int {
	if f != math.Trunc(f) {
		errf(line, "下标必须是整数，得到的是 %s", fmtNum(f))
	}
	i := int(f)
	if i < 0 {
		i += n
	}
	if i < 0 || i >= n {
		errf(line, "下标越界：一共 %d 项，写的是 %s（下标从 0 开始）", n, fmtNum(f))
	}
	return i
}

func nIndexSetNum(obj Value, idx, val float64, line int) {
	switch o := obj.(type) {
	case *Dict:
		if o.NumOnly {
			o.nset(idx, val)
			return
		}
	case *List:
		if o.NumOnly {
			i := checkIndexNum(idx, len(o.Nums), line)
			o.Nums[i] = val
			return
		}
	}
	nIndexSet(obj, idx, val, line)
}

func nNumIndex(ev *Evaluator, obj Value, idx float64, line int) float64 {
	switch x := obj.(type) {
	case *Dict:
		if x.NumOnly {
			if v, ok := x.nget(idx); ok {
				return v
			}
			errf(line, "字典里没有 %s 这个键", toText(idx, true))
		}
	case *List:
		if x.NumOnly {
			i := checkIndexNum(idx, len(x.Nums), line)
			return x.Nums[i]
		}
	}
	return nMustNum(ev.indexValue(obj, idx, line), line)
}

func nAppendFast(ev *Evaluator, obj Value, v float64, line int) Value {
	if l, ok := obj.(*List); ok && l.NumOnly {
		l.Nums = append(l.Nums, v)
		return l
	}
	fn := builtins["附加"]
	if fn == nil {
		errf(line, "没有定义过「附加」这个变量")
	}
	return ev.callBuiltin(&Builtin{Name: "附加", Fn: fn}, []Value{obj, v}, line)
}

func nIter(seq Value, line int) []Value {
	switch x := seq.(type) {
	case *List:
		return x.Values()
	case string:
		items := make([]Value, 0, len(x))
		for _, r := range x {
			items = append(items, string(r))
		}
		return items
	case *Dict:
		ks, _ := x.pairs()
		return ks
	}
	errf(line, "「遍历 ... 在 ...」后面要跟列表、文字或字典，得到的是 %s", toText(seq, true))
	return nil
}

func nSlice(obj, start, stop Value, hasStart, hasStop bool, line int) Value {
	bound := func(v Value, has bool, def, n int, what string) int {
		if !has {
			return def
		}
		f, ok := asNum(v)
		if !ok || f != math.Trunc(f) {
			errf(line, "%s必须是整数", what)
		}
		x := int(f)
		if x < 0 {
			x += n
		}
		if x < 0 {
			x = 0
		}
		if x > n {
			x = n
		}
		return x
	}
	switch x := obj.(type) {
	case *List:
		n := x.Len()
		a := bound(start, hasStart, 0, n, "切片起点")
		b := bound(stop, hasStop, n, n, "切片终点")
		if b < a {
			b = a
		}
		items := make([]Value, b-a)
		for i := 0; i < b-a; i++ {
			items[i] = x.Pick(a + i)
		}
		return &List{Items: items}
	case string:
		rs := []rune(x)
		n := len(rs)
		a := bound(start, hasStart, 0, n, "切片起点")
		b := bound(stop, hasStop, n, n, "切片终点")
		if b < a {
			b = a
		}
		return string(rs[a:b])
	}
	errf(line, "只有列表和文字才能切片（比如 列[1:3]）")
	return nil
}

var nRunEval *Evaluator // 原生运行时当前求值器（由 nRun 设置，供运算符重载调用方法）

func nAdd(a, b Value, line int) Value {
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload("+", a, b, line); ok {
			return v
		}
	}
	switch x := a.(type) {
	case float64:
		if y, ok := b.(float64); ok {
			return x + y
		}
	case string:
		if y, ok := b.(string); ok {
			return x + y
		}
	case *List:
		if y, ok := b.(*List); ok {
			xs, ys := x.Values(), y.Values()
			items := make([]Value, 0, len(xs)+len(ys))
			items = append(items, xs...)
			items = append(items, ys...)
			return &List{Items: items}
		}
	}
	errf(line, "%s 和 %s 不能相加（文字和数字要先用 转文() 或 转数() 转一下）", toText(a, true), toText(b, true))
	return nil
}

func nMul(a, b Value, line int) Value {
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload("*", a, b, line); ok {
			return v
		}
	}
	if x, ok := asNum(a); ok {
		if y, ok2 := asNum(b); ok2 {
			return x * y
		}
	}
	if s, ok := a.(string); ok {
		if n, ok2 := asNum(b); ok2 {
			return repeatStr(s, n, line)
		}
	}
	if s, ok := b.(string); ok {
		if n, ok2 := asNum(a); ok2 {
			return repeatStr(s, n, line)
		}
	}
	if l, ok := a.(*List); ok {
		if n, ok2 := asNum(b); ok2 {
			return repeatList(l, n, line)
		}
	}
	if l, ok := b.(*List); ok {
		if n, ok2 := asNum(a); ok2 {
			return repeatList(l, n, line)
		}
	}
	errf(line, "「*」两边必须是数字，得到的是 %s 和 %s", toText(a, true), toText(b, true))
	return nil
}

func nNumOp(op string, a, b Value, line int) Value {
	if nRunEval != nil {
		if v, ok := nRunEval.tryOverload(op, a, b, line); ok {
			return v
		}
	}
	x, ok1 := asNum(a)
	y, ok2 := asNum(b)
	if !ok1 || !ok2 {
		errf(line, "「%s」两边必须是数字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
	}
	switch op {
	case "-":
		return x - y
	case "/":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return x / y
	case "//":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return math.Floor(x / y)
	case "%":
		if y == 0 {
			errf(line, "除数不能是 0")
		}
		return math.Mod(x, y)
	case "**":
		return math.Pow(x, y)
	}
	errf(line, "内部错误：不认识的运算符 %s", op)
	return nil
}

func nBitOp(op string, a, b Value, line int) Value {
	x := toInt64(a, line, "「"+op+"」左边的数")
	y := toInt64(b, line, "「"+op+"」右边的数")
	switch op {
	case "&":
		return float64(x & y)
	case "|":
		return float64(x | y)
	case "^":
		return float64(x ^ y)
	case "<<":
		if y < 0 || y > 63 {
			errf(line, "左移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
		}
		return float64(x << uint(y))
	case ">>":
		if y < 0 || y > 63 {
			errf(line, "右移位数必须在 0 到 63 之间，得到的是 %s", fmtNum(float64(y)))
		}
		return float64(x >> uint(y))
	}
	errf(line, "内部错误：不认识的位运算符 %s", op)
	return nil
}

func nCmp(op string, a, b Value, line int) bool {
	if x, ok := asNum(a); ok {
		if y, ok2 := asNum(b); ok2 {
			switch op {
			case "<":
				return x < y
			case ">":
				return x > y
			case "<=":
				return x <= y
			default:
				return x >= y
			}
		}
	}
	if x, ok := a.(string); ok {
		if y, ok2 := b.(string); ok2 {
			switch op {
			case "<":
				return x < y
			case ">":
				return x > y
			case "<=":
				return x <= y
			default:
				return x >= y
			}
		}
	}
	errf(line, "「%s」两边要都是数字或都是文字，得到的是 %s 和 %s", op, toText(a, true), toText(b, true))
	return false
}

func nNeg(v Value, line int) Value {
	if f, ok := asNum(v); ok {
		return -f
	}
	errf(line, "「-」只能用在数字前面")
	return nil
}

func nPos(v Value, line int) Value {
	if f, ok := asNum(v); ok {
		return f
	}
	errf(line, "「+」只能用在数字前面")
	return nil
}

func nBitNot(v Value, line int) Value {
	iv := toInt64(v, line, "「位非」后面的数")
	return float64(^iv)
}

func nMakeDict(line int, kv ...Value) Value {
	d := NewDict()
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i]
		if !isHashable(k) {
			errf(line, "列表和字典不能当字典的键")
		}
		d.set(k, kv[i+1])
	}
	return d
}

func nMustNum(v Value, line int) float64 {
	f, ok := asNum(v)
	if !ok {
		errf(line, "这里需要数字，得到的是 %s", toText(v, true))
	}
	return f
}

func nDivNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return a / b
}

func nFloorDivNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return math.Floor(a / b)
}

func nModNum(a, b float64, line int) float64 {
	if b == 0 {
		errf(line, "除数不能是 0")
	}
	return math.Mod(a, b)
}

func nRet(ev *Evaluator, v Value, retType, name string, line int) Value {
	if retType != "" && !ev.matchesType(v, retType) {
		errf(line, "「%s」声明返回「%s」，实际返回的是「%s」", name, retType, valueTypeName(v))
	}
	return v
}

func nTryCaught(r any, caught *any, has *bool) {
	switch r.(type) {
	case *LSErr, *Thrown:
		*caught = r
		*has = true
	default:
		panic(r)
	}
}

func nCaughtValue(r any) Value {
	switch e := r.(type) {
	case *LSErr:
		return e.Msg
	case *Thrown:
		return e.Val
	}
	return nil
}

func nRun() (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 1
			switch e := r.(type) {
			case *LSErr:
				fmt.Fprintln(os.Stderr, formatErr(e))
			case *Thrown:
				fmt.Fprintf(os.Stderr, "六书错误（第 %d 行）：未捕获的抛出：%s\n", e.Line, toText(e.Val, true))
			default:
				fmt.Fprintln(os.Stderr, "六书内部错误：", r)
			}
		}
	}()
	wd, _ := os.Getwd()
	ev := NewEvaluator(wd)
	nRunEval = ev
	nClassFields = map[*Class][]nFieldDef{}
	nMain(ev, ev.globals)
	ev.waitAllThreads()
	return 0
}
`
