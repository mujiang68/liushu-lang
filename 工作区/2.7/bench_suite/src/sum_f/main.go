package main

import "fmt"

// 负载2：1e7 次 float64 累加循环；校验值 5,000,000.0
func main() {
	var sum float64 = 0.0
	var i float64 = 1.0
	for i <= 10000000 {
		sum += 0.5
		i += 1.0
	}
	fmt.Printf("check=%.1f\n", sum)
}
