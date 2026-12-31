package main

import "fmt"

// LSErr 是六书的所有用户可见错误：带行号的中文提示。
type LSErr struct {
	Msg  string
	Line int
}

func (e *LSErr) Error() string { return e.Msg }

// errf 抛出一个带行号的中文错误（panic 出来，由最外层统一接住）。
func errf(line int, format string, a ...any) {
	panic(&LSErr{Msg: fmt.Sprintf(format, a...), Line: line})
}

func formatErr(e *LSErr) string {
	if e.Line > 0 {
		return fmt.Sprintf("六书错误（第 %d 行）：%s", e.Line, e.Msg)
	}
	return "六书错误：" + e.Msg
}