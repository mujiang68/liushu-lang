package main

// ============================================================
// 六书 2.9 / 2.10 底层多线程运行时
//
// 线程：真实并发执行（Go 调度器驱动，默认铺满所有 CPU 核心），
//       共享全局变量与堆对象，每个线程有独立调用栈；支持返回值与错误传播。
// 同步：互斥锁 / 读写锁 / 原子数 / 通道（有缓冲、无缓冲、关闭）。
// 2.10：逻辑核可扩展调度——不设固定线程池上限，并发度可设到 16/128/1024+
//       逻辑核（上限 max(1024, 逻辑核心数×2)）；线程注册表按 64 分片降低竞争；
//       新增 逻辑核心数() / 自动并发度()。解释器与 --原生编译 共用本实现。
// ============================================================

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
)

// ---------- 注册内置函数 ----------
// 放在 init 里而不是 builtins 变量初始式里，避免 Go 编译器报初始化循环
//（启动线程 → callValue → 报错建议 → builtins 表）。

func init() {
	for name, fn := range map[string]func(*Evaluator, []Value) Value{
		"启动线程": bStartThread, "等待线程": bWaitThread, "等待全部线程": bWaitAllThreads,
		"线程是否结束": bThreadDone, "线程编号": bThreadID,
		"并发度": bConcurrency, "设置并发度": bSetConcurrency,
		"逻辑核心数": bLogicalCPUs, "自动并发度": bAutoConcurrency,
		"新建锁": bNewLock, "新建读写锁": bNewRWLock, "加锁": bLock, "解锁": bUnlock,
		"尝试加锁": bTryLock, "加读锁": bRLock, "解读锁": bRUnlock, "尝试加读锁": bTryRLock,
		"新建通道": bNewChannel, "通道发送": bChanSend, "通道接收": bChanRecv,
		"尝试发送通道": bTryChanSend, "尝试接收通道": bTryChanRecv, "关闭通道": bChanClose,
		"通道已关闭": bChanClosed, "通道长度": bChanLen, "通道容量": bChanCap,
		"新建原子": bNewAtomic, "原子读": bAtomicLoad, "原子写": bAtomicStore,
		"原子加": bAtomicAdd, "原子比较交换": bAtomicCAS,
	} {
		builtins[name] = fn
	}
}

// ---------- 线程 ----------

var nextThreadID atomic.Int64 // 主线程编号 0，新建线程从 1 递增

type LSThread struct {
	id       int64
	done     chan struct{}
	result   Value
	err      any
	failed   bool
	consumed atomic.Bool // 错误已通过「等待线程」或「等待全部线程」抛出/处理过，顶层不再重复抛
}

const threadRegistryShards = 64 // 2.10：按线程编号分片，1024+ 线程并发启动/登记不抢同一把锁

type threadRegistryShard struct {
	mu   sync.Mutex
	list []*LSThread
}

type threadRegistry struct {
	shards [threadRegistryShards]threadRegistryShard
}

func newThreadRegistry() *threadRegistry { return &threadRegistry{} }

func (tr *threadRegistry) add(t *LSThread) {
	s := &tr.shards[int(t.id%threadRegistryShards)]
	s.mu.Lock()
	s.list = append(s.list, t)
	s.mu.Unlock()
}

// snapshot 按线程编号（启动顺序）返回当前全部线程，供 waitAllThreads 稳定按启动顺序传播首个错误。
func (tr *threadRegistry) snapshot() []*LSThread {
	total := 0
	for i := range tr.shards {
		s := &tr.shards[i]
		s.mu.Lock()
		total += len(s.list)
		s.mu.Unlock()
	}
	snap := make([]*LSThread, 0, total)
	for i := range tr.shards {
		s := &tr.shards[i]
		s.mu.Lock()
		snap = append(snap, s.list...)
		s.mu.Unlock()
	}
	sort.Slice(snap, func(i, j int) bool { return snap[i].id < snap[j].id })
	return snap
}

func (tr *threadRegistry) count() int {
	n := 0
	for i := range tr.shards {
		s := &tr.shards[i]
		s.mu.Lock()
		n += len(s.list)
		s.mu.Unlock()
	}
	return n
}

// spawnThread 启动一个新线程执行 fn(args...)，立即返回线程句柄。
func (ev *Evaluator) spawnThread(fn Value, args []Value, line int) *LSThread {
	switch fn.(type) {
	case *UserFunc, *BoundMethod, *Builtin:
	default:
		errf(line, "启动线程() 的第一个参数必须是函数，得到的是 %s", toText(fn, true))
	}
	t := &LSThread{id: nextThreadID.Add(1), done: make(chan struct{})}
	callArgs := append([]Value(nil), args...)
	ev.threadReg.add(t)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				t.err = r
				t.failed = true
			}
			close(t.done)
		}()
		t.result = ev.callValue(fn, callArgs, line)
	}()
	return t
}

func (t *LSThread) wait() Value {
	<-t.done
	if t.failed {
		t.consumed.Store(true)
		panic(t.err)
	}
	return t.result
}

func (t *LSThread) finished() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// waitAllThreads 等待当前求值器启动的全部线程（包括线程中再启动的线程）结束；
// 按启动顺序重新抛出第一个线程错误。解释器与原生程序在顶层结束时自动调用。
func (ev *Evaluator) waitAllThreads() {
	if ev.threadReg == nil {
		return
	}
	var snap []*LSThread
	for {
		snap = ev.threadReg.snapshot()
		for _, t := range snap {
			<-t.done
		}
		if ev.threadReg.count() == len(snap) {
			break
		}
	}
	for _, t := range snap {
		if t.failed && !t.consumed.Swap(true) {
			panic(t.err)
		}
	}
}

func needThread(v Value, name string) *LSThread {
	t, ok := v.(*LSThread)
	if !ok {
		errf(0, "%s 的参数必须是线程，得到的是 %s", name, toText(v, true))
	}
	return t
}

func bStartThread(ev *Evaluator, args []Value) Value {
	if len(args) < 1 {
		errf(0, "「启动线程」至少需要 1 个参数：要运行的函数，后面可以跟函数参数")
	}
	return ev.spawnThread(args[0], args[1:], 0)
}

func bWaitThread(ev *Evaluator, args []Value) Value {
	argc("等待线程", args, 1, 1)
	return needThread(args[0], "等待线程()").wait()
}

func bWaitAllThreads(ev *Evaluator, args []Value) Value {
	argc("等待全部线程", args, 0, 0)
	ev.waitAllThreads()
	return nil
}

func bThreadDone(ev *Evaluator, args []Value) Value {
	argc("线程是否结束", args, 1, 1)
	return needThread(args[0], "线程是否结束()").finished()
}

func bThreadID(ev *Evaluator, args []Value) Value {
	argc("线程编号", args, 1, 1)
	return float64(needThread(args[0], "线程编号()").id)
}

func bConcurrency(ev *Evaluator, args []Value) Value {
	argc("并发度", args, 0, 0)
	return float64(runtime.GOMAXPROCS(0))
}

// maxLSConcurrency 允许的并发度上限：至少 1024（覆盖 16/128/1024 逻辑核需求），
// 物理核心更多时按逻辑核心数×2 自动放宽；同时避免误设天文数字耗尽调度器资源。
func maxLSConcurrency() int {
	n := runtime.NumCPU() * 2
	if n < 1024 {
		n = 1024
	}
	return n
}

func bSetConcurrency(ev *Evaluator, args []Value) Value {
	argc("设置并发度", args, 1, 1)
	n := asInt(args[0], 0, "设置并发度() 的参数")
	if n < 1 {
		errf(0, "设置并发度() 的参数不能小于 1，得到的是 %d", n)
	}
	if limit := maxLSConcurrency(); n > limit {
		errf(0, "设置并发度() 的参数超过上限 %d（当前逻辑核心 %d，允许 max(1024, 逻辑核心×2)）", limit, runtime.NumCPU())
	}
	old := runtime.GOMAXPROCS(n)
	return float64(old)
}

func bLogicalCPUs(ev *Evaluator, args []Value) Value {
	argc("逻辑核心数", args, 0, 0)
	return float64(runtime.NumCPU())
}

// bAutoConcurrency 把并发度恢复为操作系统可见的逻辑核心数，返回旧值。
// 在 16/128/1024 核机器上即自动铺满对应逻辑核。
func bAutoConcurrency(ev *Evaluator, args []Value) Value {
	argc("自动并发度", args, 0, 0)
	old := runtime.GOMAXPROCS(runtime.NumCPU())
	return float64(old)
}

// ---------- 锁 ----------

type LSMutex struct {
	mu sync.Mutex
}

type LSRWMutex struct {
	mu sync.RWMutex
}

func needMutex(v Value, name string) *LSMutex {
	m, ok := v.(*LSMutex)
	if !ok {
		errf(0, "%s 的参数必须是互斥锁（用 新建锁() 创建），得到的是 %s", name, toText(v, true))
	}
	return m
}

func needRWMutex(v Value, name string) *LSRWMutex {
	m, ok := v.(*LSRWMutex)
	if !ok {
		errf(0, "%s 的参数必须是读写锁（用 新建读写锁() 创建），得到的是 %s", name, toText(v, true))
	}
	return m
}

func lockAny(v Value, name string) {
	switch x := v.(type) {
	case *LSMutex:
		x.mu.Lock()
	case *LSRWMutex:
		x.mu.Lock() // 读写锁的默认加锁按写锁处理
	default:
		errf(0, "%s 的参数必须是锁，得到的是 %s", name, toText(v, true))
	}
}

func unlockAny(v Value, name string) {
	switch x := v.(type) {
	case *LSMutex:
		x.mu.Unlock()
	case *LSRWMutex:
		x.mu.Unlock()
	default:
		errf(0, "%s 的参数必须是锁，得到的是 %s", name, toText(v, true))
	}
}

func bNewLock(ev *Evaluator, args []Value) Value {
	argc("新建锁", args, 0, 0)
	return &LSMutex{}
}

func bNewRWLock(ev *Evaluator, args []Value) Value {
	argc("新建读写锁", args, 0, 0)
	return &LSRWMutex{}
}

func bLock(ev *Evaluator, args []Value) Value {
	argc("加锁", args, 1, 1)
	lockAny(args[0], "加锁()")
	return nil
}

func bUnlock(ev *Evaluator, args []Value) Value {
	argc("解锁", args, 1, 1)
	unlockAny(args[0], "解锁()")
	return nil
}

func bTryLock(ev *Evaluator, args []Value) Value {
	argc("尝试加锁", args, 1, 1)
	switch x := args[0].(type) {
	case *LSMutex:
		return x.mu.TryLock()
	case *LSRWMutex:
		return x.mu.TryLock()
	}
	errf(0, "尝试加锁() 的参数必须是锁，得到的是 %s", toText(args[0], true))
	return false
}

func bRLock(ev *Evaluator, args []Value) Value {
	argc("加读锁", args, 1, 1)
	needRWMutex(args[0], "加读锁()").mu.RLock()
	return nil
}

func bRUnlock(ev *Evaluator, args []Value) Value {
	argc("解读锁", args, 1, 1)
	needRWMutex(args[0], "解读锁()").mu.RUnlock()
	return nil
}

func bTryRLock(ev *Evaluator, args []Value) Value {
	argc("尝试加读锁", args, 1, 1)
	return needRWMutex(args[0], "尝试加读锁()").mu.TryRLock()
}

// ---------- 通道 ----------

type chWaiter struct {
	val     Value
	done    bool
	aborted bool
}

// LSChannel 是自己实现的阻塞通道，支持容量 0（无缓冲 rendezvous）和正容量缓冲；
// 关闭后仍可把缓冲区里的值接收完，再接收得到 空。
type LSChannel struct {
	mu          sync.Mutex
	notEmpty    *sync.Cond
	notFull     *sync.Cond
	buf         []Value
	cap         int
	closed      bool
	waiters     []*chWaiter // 无缓冲时正在等待接收者的发送方
	recvWaiters int         // 正在等待数据的接收者数量（供非阻塞发送判断）
}

func newLSChannel(capacity int) *LSChannel {
	c := &LSChannel{cap: capacity}
	c.notEmpty = sync.NewCond(&c.mu)
	c.notFull = sync.NewCond(&c.mu)
	return c
}

func needChannel(v Value, name string) *LSChannel {
	c, ok := v.(*LSChannel)
	if !ok {
		errf(0, "%s 的参数必须是通道（用 新建通道() 创建），得到的是 %s", name, toText(v, true))
	}
	return c
}

func (c *LSChannel) send(v Value) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		errf(0, "不能向已经关闭的通道发送")
	}
	if c.cap == 0 {
		w := &chWaiter{val: v}
		c.waiters = append(c.waiters, w)
		c.notEmpty.Signal()
		for !w.done && !w.aborted {
			c.notFull.Wait()
		}
		if w.aborted {
			errf(0, "通道已关闭，发送被中止")
		}
		return
	}
	for len(c.buf) >= c.cap && !c.closed {
		c.notFull.Wait()
	}
	if c.closed {
		errf(0, "不能向已经关闭的通道发送")
	}
	c.buf = append(c.buf, v)
	c.notEmpty.Signal()
}

func (c *LSChannel) recv() (Value, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		if c.cap == 0 {
			if len(c.waiters) > 0 {
				w := c.waiters[0]
				c.waiters = c.waiters[1:]
				w.done = true
				c.notFull.Signal()
				return w.val, true
			}
			if c.closed {
				return nil, false
			}
			c.recvWaiters++
			c.notEmpty.Wait()
			c.recvWaiters--
			continue
		}
		if len(c.buf) > 0 {
			v := c.buf[0]
			c.buf = c.buf[1:]
			c.notFull.Signal()
			return v, true
		}
		if c.closed {
			return nil, false
		}
		c.recvWaiters++
		c.notEmpty.Wait()
		c.recvWaiters--
	}
}

func (c *LSChannel) trySend(v Value) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	if c.cap == 0 {
		if c.recvWaiters == 0 {
			return false
		}
		c.waiters = append(c.waiters, &chWaiter{val: v})
		c.notEmpty.Signal()
		return true
	}
	if len(c.buf) >= c.cap {
		return false
	}
	c.buf = append(c.buf, v)
	c.notEmpty.Signal()
	return true
}

func (c *LSChannel) tryRecv() (Value, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cap == 0 {
		if len(c.waiters) > 0 {
			w := c.waiters[0]
			c.waiters = c.waiters[1:]
			w.done = true
			c.notFull.Signal()
			return w.val, true
		}
		return nil, false
	}
	if len(c.buf) > 0 {
		v := c.buf[0]
		c.buf = c.buf[1:]
		c.notFull.Signal()
		return v, true
	}
	return nil, false
}

func (c *LSChannel) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		errf(0, "通道已经关闭，不能重复关闭")
	}
	c.closed = true
	for _, w := range c.waiters {
		w.aborted = true
	}
	c.waiters = nil
	c.notEmpty.Broadcast()
	c.notFull.Broadcast()
}

func (c *LSChannel) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *LSChannel) length() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.buf)
}

func bNewChannel(ev *Evaluator, args []Value) Value {
	argc("新建通道", args, 0, 1)
	cap := 0
	if len(args) == 1 {
		cap = asInt(args[0], 0, "新建通道() 的容量")
		if cap < 0 {
			errf(0, "新建通道() 的容量不能是负数，得到的是 %d", cap)
		}
	}
	return newLSChannel(cap)
}

func bChanSend(ev *Evaluator, args []Value) Value {
	argc("通道发送", args, 2, 2)
	needChannel(args[0], "通道发送()").send(args[1])
	return nil
}

func bChanRecv(ev *Evaluator, args []Value) Value {
	argc("通道接收", args, 1, 1)
	v, ok := needChannel(args[0], "通道接收()").recv()
	if !ok {
		return nil
	}
	return v
}

func bTryChanSend(ev *Evaluator, args []Value) Value {
	argc("尝试发送通道", args, 2, 2)
	return needChannel(args[0], "尝试发送通道()").trySend(args[1])
}

func bTryChanRecv(ev *Evaluator, args []Value) Value {
	argc("尝试接收通道", args, 1, 1)
	v, ok := needChannel(args[0], "尝试接收通道()").tryRecv()
	if !ok {
		return &List{Items: []Value{nil, false}}
	}
	return &List{Items: []Value{v, true}}
}

func bChanClose(ev *Evaluator, args []Value) Value {
	argc("关闭通道", args, 1, 1)
	needChannel(args[0], "关闭通道()").close()
	return nil
}

func bChanClosed(ev *Evaluator, args []Value) Value {
	argc("通道已关闭", args, 1, 1)
	return needChannel(args[0], "通道已关闭()").isClosed()
}

func bChanLen(ev *Evaluator, args []Value) Value {
	argc("通道长度", args, 1, 1)
	return float64(needChannel(args[0], "通道长度()").length())
}

func bChanCap(ev *Evaluator, args []Value) Value {
	argc("通道容量", args, 1, 1)
	return float64(needChannel(args[0], "通道容量()").cap)
}

// ---------- 原子数 ----------

// LSAtomic 用 float64 位模式做原子 CAS，支持任意数字（整数和小数）。
type LSAtomic struct {
	bits atomic.Uint64
}

func needAtomic(v Value, name string) *LSAtomic {
	a, ok := v.(*LSAtomic)
	if !ok {
		errf(0, "%s 的参数必须是原子数（用 新建原子() 创建），得到的是 %s", name, toText(v, true))
	}
	return a
}

func bNewAtomic(ev *Evaluator, args []Value) Value {
	argc("新建原子", args, 0, 1)
	v := 0.0
	if len(args) == 1 {
		v = mustNum(args[0], "新建原子() 的初值")
	}
	a := &LSAtomic{}
	a.bits.Store(math.Float64bits(v))
	return a
}

func bAtomicLoad(ev *Evaluator, args []Value) Value {
	argc("原子读", args, 1, 1)
	return math.Float64frombits(needAtomic(args[0], "原子读()").bits.Load())
}

func bAtomicStore(ev *Evaluator, args []Value) Value {
	argc("原子写", args, 2, 2)
	v := mustNum(args[1], "原子写() 的值")
	needAtomic(args[0], "原子写()").bits.Store(math.Float64bits(v))
	return nil
}

func bAtomicAdd(ev *Evaluator, args []Value) Value {
	argc("原子加", args, 2, 2)
	a := needAtomic(args[0], "原子加()")
	delta := mustNum(args[1], "原子加() 的增量")
	for {
		oldBits := a.bits.Load()
		old := math.Float64frombits(oldBits)
		nv := old + delta
		if a.bits.CompareAndSwap(oldBits, math.Float64bits(nv)) {
			return nv
		}
	}
}

func bAtomicCAS(ev *Evaluator, args []Value) Value {
	argc("原子比较交换", args, 3, 3)
	a := needAtomic(args[0], "原子比较交换()")
	exp := math.Float64bits(mustNum(args[1], "原子比较交换() 的旧值"))
	nv := math.Float64bits(mustNum(args[2], "原子比较交换() 的新值"))
	return a.bits.CompareAndSwap(exp, nv)
}

// ---------- 共享输出锁（防止多线程打印互相穿插） ----------

var outputMu sync.Mutex

func lsPrintln(a ...any) {
	outputMu.Lock()
	fmt.Println(a...)
	outputMu.Unlock()
}

func lsPrint(a ...any) {
	outputMu.Lock()
	fmt.Print(a...)
	outputMu.Unlock()
}

// nWaitAllThreads 供原生编译生成的 nRun 调用（与解释器同一套等待逻辑）。
func nWaitAllThreads(ev *Evaluator) {
	ev.waitAllThreads()
}
