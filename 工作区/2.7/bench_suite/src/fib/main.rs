// 负载3：递归 fib(32)；校验值 2,178,309
fn fib(n: i64) -> i64 {
    if n < 2 {
        n
    } else {
        fib(n - 1) + fib(n - 2)
    }
}

fn main() {
    println!("check={}", fib(32));
}
