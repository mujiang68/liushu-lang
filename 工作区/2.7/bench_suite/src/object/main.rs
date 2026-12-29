// 负载5：结构体字段读写 + 方法调用循环；校验值 60,000,300,000
struct Point {
    a: i64,
    b: i64,
}

impl Point {
    fn calc(&mut self, x: i64) -> i64 {
        self.a += x;
        self.b = self.a * 2;
        self.a + self.b
    }
}

fn main() {
    let mut acc: i64 = 0;
    for i in 1..=200_000 {
        let mut p = Point { a: 0, b: 0 };
        acc += p.calc(i);
    }
    println!("check={}", acc);
}
