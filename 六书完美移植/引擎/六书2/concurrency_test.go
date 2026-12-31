package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func runLSSourceForTest(t *testing.T, src string) *Evaluator {
	t.Helper()
	ev := NewEvaluator(".")
	var runErr any
	func() {
		defer func() {
			if r := recover(); r != nil {
				runErr = r
			}
		}()
		prog := (&Parser{toks: lex(src)}).parseProgram()
		if sig := ev.execBlock(prog, ev.globals); sig != nil {
			t.Fatalf("顶层出现控制流信号")
		}
		ev.waitAllThreads()
	}()
	if runErr != nil {
		switch e := runErr.(type) {
		case *LSErr:
			t.Fatalf("六书错误：%s", formatErr(e))
		case *Thrown:
			t.Fatalf("未捕获的抛出：%s", toText(e.Val, true))
		default:
			t.Fatalf("运行时错误：%v", runErr)
		}
	}
	return ev
}

// 并发压力下全局环境读改写、锁、原子、通道和输出都不出现数据竞争/死锁。
func TestConcurrencyRuntimeUnderRace(t *testing.T) {
	src := `#六书 2.9
设 共享计数 = 0
设 锁 = 新建锁()
设 原子计数 = 新建原子(0)
设 通道 = 新建通道(4)

法 工人(编号):
    设 序 = 0
    当 序 < 300:
        加锁(锁)
        共享计数 = 共享计数 + 1
        解锁(锁)
        原子加(原子计数, 1)
        若 序 % 75 == 0:
            通道发送(通道, 编号)
        序 = 序 + 1

设 线程们 = []
遍历 号 从 1 到 4:
    附加(线程们, 启动线程(工人, 号))
法 收信(件数):
    设 收到 = 0
    当 收到 < 件数:
        通道接收(通道)
        收到 = 收到 + 1
    返 收到
设 收线程 = 启动线程(收信, 16)
等待全部线程()
设 收数 = 等待线程(收线程)
设 结果 = 共享计数 * 1000000 + 原子读(原子计数) * 10 + 收数
`
	ev := runLSSourceForTest(t, src)
	got := ev.globals.get("结果", 0)
	// 4 个线程各 300 次：共享计数=1200，原子计数=1200，收信=16
	want := float64(1200*1000000 + 1200*10 + 16)
	if got != want {
		t.Fatalf("并发结果不对：得到 %v，期望 %v", got, want)
	}
}

// 多个线程同时首次引入同一模块：只加载一次、都拿到可用导出、无竞争。
func TestConcurrentModuleLoadUnderRace(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "计.ls")
	modSrc := "#六书 2.9\n模块 计\n法 平方(x)：\n    返 x * x\n导出 平方\n"
	if err := os.WriteFile(modPath, []byte(modSrc), 0644); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`#六书 2.9
设 总数 = 新建原子(0)
法 算():
    引入 %q 为 计
    原子加(总数, 计.平方(3))
设 线程们 = []
遍历 号 从 1 到 8:
    附加(线程们, 启动线程(算))
等待全部线程()
设 结果 = 原子读(总数)
`, modPath)
	ev := NewEvaluator(dir)
	var runErr any
	func() {
		defer func() {
			if r := recover(); r != nil {
				runErr = r
			}
		}()
		prog := (&Parser{toks: lex(src)}).parseProgram()
		if sig := ev.execBlock(prog, ev.globals); sig != nil {
			t.Fatalf("顶层出现控制流信号")
		}
		ev.waitAllThreads()
	}()
	if runErr != nil {
		t.Fatalf("并发加载模块失败：%v", runErr)
	}
	if got := ev.globals.get("结果", 0); got != float64(8*9) {
		t.Fatalf("并发加载模块结果不对：得到 %v，期望 72", got)
	}
}

// 2.10：并发度可设置到 16/128/1024（不设固定线程池），1024 个真实线程在分片注册表下无丢失计数。
func TestLogicalCoreScaleRuntime(t *testing.T) {
	old := runtime.GOMAXPROCS(0)
	defer runtime.GOMAXPROCS(old)
	for _, n := range []int{16, 128, 1024} {
		prev := runtime.GOMAXPROCS(n)
		if got := runtime.GOMAXPROCS(0); got != n {
			t.Fatalf("设置并发度(%d) 后读回 %d", n, got)
		}
		runtime.GOMAXPROCS(prev)
	}
	runtime.GOMAXPROCS(1024)
	src := `#六书 2.10
设 总数 = 新建原子(0)
法 加一()：
    原子加(总数, 1)
遍历 序 从 1 到 1024：
    启动线程(加一)
等待全部线程()
设 结果 = 原子读(总数)
`
	ev := runLSSourceForTest(t, src)
	if got := ev.globals.get("结果", 0); got != float64(1024) {
		t.Fatalf("1024 线程原子计数不对：得到 %v，期望 1024", got)
	}
}

// 未被显式等待的线程出错，顶层自动等待时会重新抛出。
func TestUnjoinedThreadErrorPropagatesAtExit(t *testing.T) {
	src := "#六书 2.9\n法 坏()：\n    抛出 \"线程失败\"\n启动线程(坏)\n设 收尾 = 1\n"
	ev := NewEvaluator(".")
	var caught any
	func() {
		defer func() { caught = recover() }()
		prog := (&Parser{toks: lex(src)}).parseProgram()
		ev.execBlock(prog, ev.globals)
		ev.waitAllThreads()
	}()
	if caught == nil {
		t.Fatalf("未等待的失败线程应当让程序报错退出")
	}
	if _, ok := caught.(*Thrown); !ok {
		t.Fatalf("期望抛出的线程错误，得到 %T %v", caught, caught)
	}
}
