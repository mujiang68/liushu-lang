// ============================================================
// 六书 2.5 外部扩展协议（B 部分）
//
// 通过 stdio 上的 JSON 行协议接入任意语言编写的扩展进程：
//   加载扩展(命令[, 参数列表])  -> 扩展模块对象
//   关闭扩展(模块)             -> 结束子进程
//   扩展函数表(模块)           -> 函数名列表（按发现顺序）
//
// 本文件只引用 Go 标准库，不依赖引擎 CLI / 图形 / 联机符号。
// 协议细节见 六书文档/示例扩展/协议说明.md。
// ============================================================

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// ---------- 运行期类型 ----------

// extFunc 是发现握手里声明的一个扩展函数。
type extFunc struct {
	name   string
	params int    // 固定参数个数；-1 表示任意个（可变参数）
	desc   string
}

// extModule 对应一个已加载的扩展子进程。
type extModule struct {
	name    string
	obj     *Object
	proc    *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	funcs   []extFunc
	funcsBy map[string]extFunc
	nextID  int
	closed  bool
	broken  bool
	mu      sync.Mutex
}

// 全局登记：避免扩展对象被 GC 回收；同时用于反查模块对象。
var (
	extMu      sync.Mutex
	extModules []*extModule
	extObjs   = map[*Object]*extModule{}
)

// ---------- 内置函数注册 ----------

func init() {
	builtins["加载扩展"] = bLoadExt
	builtins["关闭扩展"] = bCloseExt
	builtins["扩展函数表"] = bExtFuncs
}

// ---------- 内置函数实现 ----------

func bLoadExt(ev *Evaluator, args []Value) Value {
	argc("加载扩展", args, 1, 2)
	cmd, ok := args[0].(string)
	if !ok {
		errf(0, "加载扩展() 的第一个参数必须是文字（可执行命令或路径）")
	}
	var cmdArgs []string
	if len(args) == 2 {
		l, ok := args[1].(*List)
		if !ok {
			errf(0, "加载扩展() 的第二个参数必须是文字列表（传给命令的参数）")
		}
		for i, it := range l.Values() {
			s, ok := it.(string)
			if !ok {
				errf(0, "加载扩展() 的第 %d 个参数必须是文字", i+1)
			}
			cmdArgs = append(cmdArgs, s)
		}
	}

	mod, err := startExt(cmd, cmdArgs)
	if err != nil {
		errf(0, "%s", err.Error())
	}

	// 合成一个对象：字段名 -> 扩展函数对应的内置函数，可直接 模块.函数(...) 调用。
	cls := &Class{
		Name:     "扩展模块「" + mod.name + "」",
		Defaults: map[string]Expr{},
		Methods:  map[string]*UserFunc{},
	}
	obj := &Object{Class: cls, Fields: map[string]Value{}}
	for _, f := range mod.funcs {
		fn := f
		obj.Fields[fn.name] = &Builtin{
			Name: fn.name,
			Fn: func(ev *Evaluator, args []Value) Value {
				return mod.call(fn.name, args)
			},
		}
	}
	mod.obj = obj

	extMu.Lock()
	extModules = append(extModules, mod)
	extObjs[obj] = mod
	extMu.Unlock()

	return obj
}

func bCloseExt(ev *Evaluator, args []Value) Value {
	argc("关闭扩展", args, 1, 1)
	obj, ok := args[0].(*Object)
	if !ok {
		errf(0, "关闭扩展() 的参数必须是加载扩展() 返回的模块对象")
	}
	extMu.Lock()
	mod, ok := extObjs[obj]
	extMu.Unlock()
	if !ok {
		errf(0, "关闭扩展() 的参数不是扩展模块（可能已经关闭）")
	}
	mod.close()
	return nil
}

func bExtFuncs(ev *Evaluator, args []Value) Value {
	argc("扩展函数表", args, 1, 1)
	obj, ok := args[0].(*Object)
	if !ok {
		errf(0, "扩展函数表() 的参数必须是加载扩展() 返回的模块对象")
	}
	extMu.Lock()
	mod, ok := extObjs[obj]
	extMu.Unlock()
	if !ok {
		errf(0, "扩展函数表() 的参数不是扩展模块")
	}
	items := make([]Value, len(mod.funcs))
	for i, f := range mod.funcs {
		items[i] = f.name
	}
	return &List{Items: items}
}

// ---------- 进程启动与握手 ----------

func startExt(name string, args []string) (*extModule, error) {
	cmd := exec.Command(name, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("扩展启动失败：无法打开标准输入管道：%v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("扩展启动失败：无法打开标准输出管道：%v", err)
	}
	cmd.Stderr = os.Stderr // 扩展的调试输出直接透传到六书自己的 stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("扩展启动失败：无法运行命令「%s」：%v", name, err)
	}

	mod := &extModule{
		name:    name,
		proc:    cmd,
		stdin:   stdin,
		stdout:  bufio.NewReader(stdout),
		funcsBy: map[string]extFunc{},
		nextID:  2,
	}

	// 1) 引擎先发发现请求。
	if _, werr := fmt.Fprintf(stdin, "%s\n", `{"六书":"1.0","方法":"发现"}`); werr != nil {
		mod.kill()
		return nil, fmt.Errorf("扩展「%s」握手失败：写不进标准输入：%v", name, werr)
	}

	// 2) 读发现回应（带超时）。
	line, err := mod.readLine(5 * time.Second)
	if err != nil {
		mod.kill()
		return nil, fmt.Errorf("扩展「%s」握手失败：%v", name, err)
	}
	resp, err := decodeJSONLine(line)
	if err != nil {
		mod.kill()
		return nil, fmt.Errorf("扩展「%s」回的不是合法 JSON：%v", name, err)
	}
	resVal, _ := resp.get("结果")
	resDict, ok := resVal.(*Dict)
	if !ok {
		mod.kill()
		return nil, fmt.Errorf("扩展「%s」握手失败：回应里没有「结果」", name)
	}

	// 名称缺省用命令名。
	if v, ok := resDict.get("名称"); ok {
		if s, ok := v.(string); ok && s != "" {
			mod.name = s
		}
	}

	// 函数清单（顺序保留发现顺序）。
	if v, ok := resDict.get("函数"); ok {
		if l, ok := v.(*List); ok {
			for _, it := range l.Items {
				fd, ok := it.(*Dict)
				if !ok {
					continue
				}
				fnName := ""
				if nv, ok := fd.get("名"); ok {
					if s, ok := nv.(string); ok {
						fnName = s
					}
				}
				if fnName == "" {
					continue
				}
				params := -1
				if pv, ok := fd.get("参数"); ok {
					if f, ok := pv.(float64); ok {
						params = int(f)
					}
				}
				desc := ""
				if dv, ok := fd.get("说明"); ok {
					if s, ok := dv.(string); ok {
						desc = s
					}
				}
				fn := extFunc{name: fnName, params: params, desc: desc}
				mod.funcs = append(mod.funcs, fn)
				mod.funcsBy[fnName] = fn
			}
		}
	}

	return mod, nil
}

// call 调用扩展里的一个函数；同一扩展严格串行同步。
func (mod *extModule) call(fnName string, args []Value) Value {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.broken || mod.closed {
		errf(0, "扩展「%s」已经不可用了", mod.name)
	}

	// 参数个数检查（声明了固定个数才检查；-1 为可变参数）。
	if fn, ok := mod.funcsBy[fnName]; ok && fn.params >= 0 && len(args) != fn.params {
		errf(0, "扩展「%s」的「%s」需要 %d 个参数，却给了 %d 个", mod.name, fnName, fn.params, len(args))
	}

	// 把参数编码成 JSON 数组。
	var argBuf bytes.Buffer
	argBuf.WriteByte('[')
	for i, a := range args {
		if i > 0 {
			argBuf.WriteByte(',')
		}
		if f, ok := a.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
			errf(0, "扩展「%s」的第 %d 个参数是非数或无穷大，不能传给扩展", mod.name, i+1)
		}
		if err := writeValueJSON(&argBuf, a); err != nil {
			errf(0, "扩展「%s」的第 %d 个参数不能传给扩展（只支持 数、文、真值、列表、字典、空）", mod.name, i+1)
		}
	}
	argBuf.WriteByte(']')

	// 调用请求行。
	var req bytes.Buffer
	req.WriteString(`{"编号":`)
	req.WriteString(strconv.Itoa(mod.nextID))
	mod.nextID++
	req.WriteString(`,"方法":"调用","函数":`)
	writeJSONString(&req, fnName)
	req.WriteString(`,"参数":`)
	req.Write(argBuf.Bytes())
	req.WriteString("}\n")

	if _, werr := mod.stdin.Write(req.Bytes()); werr != nil {
		mod.markBroken()
		errf(0, "扩展「%s」意外退出了", mod.name)
	}

	line, err := mod.readLine(10 * time.Second)
	if err != nil {
		mod.markBroken()
		errf(0, "扩展「%s」意外退出了", mod.name)
	}
	resp, err := decodeJSONLine(line)
	if err != nil {
		mod.markBroken()
		errf(0, "扩展「%s」回的不是合法 JSON：%s", mod.name, err)
	}

	// 扩展侧报错。
	if em, ok := resp.get("错误"); ok && em != nil {
		errf(0, "扩展「%s」的「%s」出错：%s", mod.name, fnName, toText(em, true))
	}
	res, _ := resp.get("结果")
	return res
}

// close 结束子进程；重复关闭幂等。
func (mod *extModule) close() {
	extMu.Lock()
	if mod.closed {
		extMu.Unlock()
		return
	}
	mod.closed = true
	extMu.Unlock()

	_ = mod.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- mod.proc.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		if mod.proc.Process != nil {
			_ = mod.proc.Process.Kill()
		}
		<-done
	}
}

func (mod *extModule) kill() {
	if mod.proc.Process != nil {
		_ = mod.proc.Process.Kill()
	}
	_ = mod.proc.Wait()
}

func (mod *extModule) markBroken() {
	mod.broken = true
}

// readLine 带超时地读一行（不以 64KB 为上限，允许大结果）。
func (mod *extModule) readLine(timeout time.Duration) ([]byte, error) {
	ch := make(chan []byte, 1)
	go func() {
		b, err := mod.stdout.ReadBytes('\n')
		if err != nil {
			ch <- nil
			return
		}
		ch <- b
	}()
	select {
	case b := <-ch:
		if b == nil {
			return nil, errors.New("进程已经退出（读到输入末尾）")
		}
		return b, nil
	case <-time.After(timeout):
		return nil, errors.New("读取超时")
	}
}

// ---------- JSON 编解码（字典保留插入顺序） ----------

// decodeJSONLine 解析一行 JSON；字典用有序结构 *Dict，不丢键顺序。
func decodeJSONLine(line []byte) (*Dict, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	d, ok := v.(*Dict)
	if !ok {
		return nil, errors.New("回应不是字典（对象）")
	}
	return d, nil
}

func decodeValue(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			d := NewDict()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				d.set(key, v)
			}
			_, _ = dec.Token() // '}'
			return d, nil
		}
		if t == '[' {
			items := []Value{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				items = append(items, v)
			}
			_, _ = dec.Token() // ']'
			return &List{Items: items}, nil
		}
		return nil, errors.New("意外的 JSON 符号")
	case string:
		return t, nil
	case bool:
		return t, nil
	case json.Number:
		f, err := strconv.ParseFloat(t.String(), 64)
		if err != nil {
			return nil, err
		}
		return f, nil
	case nil:
		return nil, nil
	}
	return nil, errors.New("未知 JSON 值")
}

// writeValueJSON 把六书值写成 JSON 到缓冲区；不支持的类型返回错误。
func writeValueJSON(buf *bytes.Buffer, v Value) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return errors.New("非有限数")
		}
		buf.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
	case string:
		b, _ := json.Marshal(x)
		buf.Write(b)
	case *List:
		buf.WriteByte('[')
		for i, it := range x.Values() {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeValueJSON(buf, it); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case *Dict:
		buf.WriteByte('{')
		dks, dvs := x.pairs()
		for i, k := range dks {
			if i > 0 {
				buf.WriteByte(',')
			}
			ks, ok := k.(string)
			if !ok {
				return errors.New("字典键不是文字")
			}
			kb, _ := json.Marshal(ks)
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeValueJSON(buf, dvs[i]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return errors.New("不支持的类型")
	}
	return nil
}

// writeJSONString 写一个带引号转义的 JSON 字符串。
func writeJSONString(buf *bytes.Buffer, s string) {
	b, _ := json.Marshal(s)
	buf.Write(b)
}
