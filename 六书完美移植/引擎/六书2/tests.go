package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// runTests 运行一个测试文件或目录下的全部 .ls 测试文件。
// 每个测试文件用全新的求值器执行；断言失败或未捕获错误记为失败。
func runTests(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "用法：六书 --测试 测试文件或目录")
		return 2
	}
	target := args[0]
	info, err := os.Stat(target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "六书：找不到「%s」\n", target)
		return 2
	}
	var files []string
	if info.IsDir() {
		err = filepath.WalkDir(target, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".ls") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "六书：读不了目录「%s」：%v\n", target, err)
			return 2
		}
		sort.Strings(files)
	} else {
		files = []string{target}
	}
	if len(files) == 0 {
		fmt.Println("没有找到 .ls 测试文件。")
		return 0
	}

	passed, failed := 0, 0
	for _, f := range files {
		if msg := runOneTestFile(f); msg == "" {
			passed++
			fmt.Printf("通过  %s\n", f)
		} else {
			failed++
			fmt.Printf("失败  %s\n", f)
			for _, line := range strings.Split(msg, "\n") {
				fmt.Printf("      %s\n", line)
			}
		}
	}
	fmt.Printf("\n测试完成：通过 %d，失败 %d，共 %d 个文件。\n", passed, failed, len(files))
	if failed > 0 {
		return 1
	}
	return 0
}

func runOneTestFile(path string) (errMsg string) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *LSErr:
				errMsg = formatErr(e)
			case *Thrown:
				errMsg = fmt.Sprintf("六书错误（第 %d 行）：未捕获的抛出：%s", e.Line, toText(e.Val, true))
			default:
				errMsg = fmt.Sprintf("六书内部错误：%v", r)
			}
		}
	}()
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("读不了测试文件：%v", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Sprintf("路径不对：%v", err)
	}
	ev := NewEvaluator(filepath.Dir(abs))
	src := string(data)
	h := parseHeader(src)
	if e := checkHeader(h); e != nil {
		return formatErr(e)
	}
	toks := lex(src)
	prog := (&Parser{toks: toks}).parseProgram()
	sig := ev.execBlock(prog, ev.globals)
	if sig != nil {
		return "测试文件最外层出现了不该出现的「返 / 跳出 / 跳过」"
	}
	ev.waitAllThreads()
	return ""
}
