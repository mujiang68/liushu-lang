// 负载2：1e7 次 float64 累加循环；校验值 5,000,000.0
fn main() {
    let mut sum: f64 = 0.0;
    let mut i: f64 = 1.0;
    while i <= 10_000_000.0 {
        sum += 0.5;
        i += 1.0;
    }
    println!("check={}", sum);
}
