package main

import "fmt"

// 负载1：1e7 次整数累加循环；校验值 50,000,005,000,000
func main() {
	var sum int64 = 0
	var i int64 = 1
	for i <= 10000000 {
		sum += i
		i++
	}
	fmt.Printf("check=%d\n", sum)
}
