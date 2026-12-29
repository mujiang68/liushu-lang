package main

import "fmt"

// 负载3：递归 fib(32)；校验值 2,178,309
func fib(n int64) int64 {
	if n < 2 {
		return n
	}
	return fib(n-1) + fib(n-2)
}

func main() {
	fmt.Printf("check=%d\n", fib(32))
}
