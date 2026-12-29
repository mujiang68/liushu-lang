package main

import "fmt"

// 负载4：列表追加+遍历求和；字典插入+查找求和；校验值 7,500,100,000
func main() {
	arr := make([]int64, 0, 100000)
	for i := int64(1); i <= 100000; i++ {
		arr = append(arr, i)
	}
	var listSum int64 = 0
	for _, v := range arr {
		listSum += v
	}

	m := make(map[int64]int64, 50000)
	for i := int64(1); i <= 50000; i++ {
		m[i] = i * 2
	}
	var dictSum int64 = 0
	for i := int64(1); i <= 50000; i++ {
		dictSum += m[i]
	}

	fmt.Printf("check=%d\n", listSum+dictSum)
}
