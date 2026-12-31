package main

// ---------- 数据 ----------

type List struct {
	Items []Value
	// 2.8 数值列表快路径：NumOnly=true 时元素全部以 float64 存在 Nums 里（不装箱）。
	// 一旦混入非数字或需要被通用代码直接读取，就 materialize 回 Items 并关闭 NumOnly。
	Nums    []float64
	NumOnly bool
}

func (l *List) Len() int {
	if l.NumOnly {
		return len(l.Nums)
	}
	return len(l.Items)
}

// materialize 把数值快路径转回通用 Items 表示（保持元素类型 float64）。
func (l *List) materialize() []Value {
	if !l.NumOnly {
		return l.Items
	}
	items := make([]Value, len(l.Nums))
	for i, x := range l.Nums {
		items[i] = x
	}
	l.Items = items
	l.Nums = nil
	l.NumOnly = false
	return l.Items
}

func (l *List) Values() []Value { return l.materialize() }

func (l *List) Pick(i int) Value {
	if l.NumOnly {
		return l.Nums[i]
	}
	return l.Items[i]
}

func (l *List) SetAt(i int, v Value) {
	if l.NumOnly {
		if f, ok := v.(float64); ok {
			l.Nums[i] = f
			return
		}
		l.materialize()
	}
	l.Items[i] = v
}

func (l *List) AppendVal(v Value) {
	if l.NumOnly {
		if f, ok := v.(float64); ok {
			l.Nums = append(l.Nums, f)
			return
		}
		l.materialize()
	}
	l.Items = append(l.Items, v)
}

// Dict 是保持插入顺序的字典。
type Dict struct {
	keys []Value
	vals []Value
	idx  map[any]int
	// 2.8 数值字典快路径：NumOnly=true 时键值都是 float64，分别存在 nkeys/nvals，配合 float64 map。
	nkeys   []float64
	nvals   []float64
	nidx    map[float64]int
	NumOnly bool
}

func NewDict() *Dict {
	return &Dict{idx: map[any]int{}}
}

func NewNumDict() *Dict {
	return &Dict{nidx: map[float64]int{}, NumOnly: true}
}
func (d *Dict) nset(k, v float64) {
	if i, ok := d.nidx[k]; ok {
		d.nvals[i] = v
		return
	}
	d.nidx[k] = len(d.nkeys)
	d.nkeys = append(d.nkeys, k)
	d.nvals = append(d.nvals, v)
}

func (d *Dict) nget(k float64) (float64, bool) {
	if !d.NumOnly {
		return 0, false
	}
	i, ok := d.nidx[k]
	if !ok {
		return 0, false
	}
	return d.nvals[i], true
}

func (d *Dict) Len() int {
	if d.NumOnly {
		return len(d.nkeys)
	}
	return len(d.keys)
}

func (d *Dict) materialize() {
	if !d.NumOnly {
		return
	}
	keys := make([]Value, len(d.nkeys))
	vals := make([]Value, len(d.nvals))
	idx := make(map[any]int, len(d.nkeys))
	for i, k := range d.nkeys {
		keys[i] = k
		vals[i] = d.nvals[i]
		idx[k] = i
	}
	d.keys, d.vals, d.idx = keys, vals, idx
	d.nkeys, d.nvals, d.nidx = nil, nil, nil
	d.NumOnly = false
}

func (d *Dict) pairs() ([]Value, []Value) {
	d.materialize()
	return d.keys, d.vals
}

func (d *Dict) get(k any) (Value, bool) {
	if d.NumOnly {
		f, ok := k.(float64)
		if !ok {
			return nil, false
		}
		i, ok := d.nidx[f]
		if !ok {
			return nil, false
		}
		return d.nvals[i], true
	}
	i, ok := d.idx[k]
	if !ok {
		return nil, false
	}
	return d.vals[i], true
}

func (d *Dict) set(k any, v Value) {
	if d.NumOnly {
		fk, okk := k.(float64)
		fv, okv := v.(float64)
		if okk && okv {
			if i, ok := d.nidx[fk]; ok {
				d.nvals[i] = fv
				return
			}
			d.nidx[fk] = len(d.nkeys)
			d.nkeys = append(d.nkeys, fk)
			d.nvals = append(d.nvals, fv)
			return
		}
		d.materialize()
	}
	if i, ok := d.idx[k]; ok {
		d.vals[i] = v
		return
	}
	d.idx[k] = len(d.keys)
	d.keys = append(d.keys, k)
	d.vals = append(d.vals, v)
}

func isHashable(v Value) bool {
	switch v.(type) {
	case *List, *Dict:
		return false
	}
	return true
}

// ---------- 函数 / 类 / 对象 / 枚举 ----------

type UserFunc struct {
	Name       string
	TypeParams []string // 2.17：泛型类型参数（运行时擦除，仅用于跳过含类型参数的运行时标注校验）
	Params     []Param
	ReturnType string
	Body       *Block
	Closure    *Env
	Owner      *Class // 方法所属的类（用于「父」指向定义它的类的父类）；普通函数为 nil
	// Native 不为 nil 时，这个函数是原生编译器生成的原生 Go 闭包；解释器调用它时直接进入原生代码。
	Native func(ev *Evaluator, self *Object, args []Value, line int) Value
}

// Interface 是运行时的一个接口定义（只声明方法签名，由类用「实现」声明支持）。
type Interface struct {
	Name    string
	Methods []InterfaceMethod
}

// Class 是运行时的一个类定义（支持单继承、可声明实现多个接口）。
type Class struct {
	Name       string
	Parent     *Class
	Interfaces []*Interface
	FieldOrder []string
	Defaults   map[string]Expr
	Methods    map[string]*UserFunc
	Closure    *Env
	FieldIdx   map[string]int // 2.8：对象字段固定槽位（供原生数值对象/直接方法调用快路径使用）
}

// SuperProxy 绑定到当前对象和「定义该方法的类的父类」，让方法里可以用「父.方法(...)」。
type SuperProxy struct {
	Obj   *Object
	Start *Class
}

// Object 是类的一个实例。
type Object struct {
	Class  *Class
	Fields map[string]Value
	// 2.8 数值对象快路径：Fields 为 nil 时，声明的属性存在 Nums 固定槽位里（不装箱、不查 map）。
	// 一旦有非数字写入或通用代码需要 Fields，就 demote 回普通 map 表示，Fast 置 false。
	Fast bool
	Nums [4]float64
}

const nFastMaxFields = 4

func (o *Object) getField(name string) (Value, bool) {
	if o.Fast {
		if i, ok := o.Class.FieldIdx[name]; ok && i < nFastMaxFields {
			return o.Nums[i], true
		}
		return nil, false
	}
	if o.Fields == nil {
		return nil, false
	}
	v, ok := o.Fields[name]
	return v, ok
}

func (o *Object) hasField(name string) bool {
	if o.Fast {
		_, ok := o.Class.FieldIdx[name]
		return ok
	}
	if o.Fields == nil {
		return false
	}
	_, ok := o.Fields[name]
	return ok
}

// hasDeclaredField 判断类是否声明过这个属性（赋值校验用；解释器加载的模块类可能只填了 Defaults）。
func (o *Object) hasDeclaredField(name string) bool {
	if o.Class.FieldIdx != nil {
		if _, ok := o.Class.FieldIdx[name]; ok {
			return true
		}
	}
	if o.Class.Defaults != nil {
		if _, ok := o.Class.Defaults[name]; ok {
			return true
		}
	}
	if o.Fields != nil {
		_, ok := o.Fields[name]
		return ok
	}
	return false
}

func (o *Object) demoteFields() {
	if !o.Fast {
		return
	}
	m := make(map[string]Value, len(o.Class.FieldOrder))
	for _, fn := range o.Class.FieldOrder {
		if i, ok := o.Class.FieldIdx[fn]; ok && i < nFastMaxFields {
			m[fn] = o.Nums[i]
		}
	}
	o.Fields = m
	o.Fast = false
}

func (o *Object) setFieldValue(name string, v Value) {
	if o.Fast {
		if f, ok := v.(float64); ok {
			if i, ok := o.Class.FieldIdx[name]; ok && i < nFastMaxFields {
				o.Nums[i] = f
				return
			}
		}
		o.demoteFields()
	}
	if o.Fields == nil {
		o.Fields = map[string]Value{}
	}
	o.Fields[name] = v
}
