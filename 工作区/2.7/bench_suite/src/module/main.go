package main

import "fmt"

// 负载6：多文件包 / 函数调用分发；校验值 41,671,041,737,500（float64）
func main() {
	var acc float64 = 0
	for i := 1; i <= 50000; i++ {
		x := float64(i)
		acc += square(x) + double(x) + half(x)
	}
	fmt.Printf("check=%.0f\n", acc)
}
