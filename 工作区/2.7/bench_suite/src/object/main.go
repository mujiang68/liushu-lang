package main

import "fmt"

// 负载5：结构体字段读写 + 方法调用循环；校验值 60,000,300,000
type Point struct {
	a int64
	b int64
}

func (p *Point) calc(x int64) int64 {
	p.a += x
	p.b = p.a * 2
	return p.a + p.b
}

func main() {
	var acc int64 = 0
	for i := int64(1); i <= 200000; i++ {
		p := &Point{}
		acc += p.calc(i)
	}
	fmt.Printf("check=%d\n", acc)
}
