// 负载1：1e7 次整数累加循环；校验值 50,000,005,000,000
fn main() {
    let mut sum: i64 = 0;
    let mut i: i64 = 1;
    while i <= 10_000_000 {
        sum += i;
        i += 1;
    }
    println!("check={}", sum);
}
