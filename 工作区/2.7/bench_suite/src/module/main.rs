mod helpers_a;
mod helpers_b;

// 负载6：多文件 mod / 函数调用分发；校验值 41,671,041,737,500（f64）
fn main() {
    let mut acc: f64 = 0.0;
    for i in 1..=50_000 {
        let x = i as f64;
        acc += helpers_a::square(x) + helpers_a::double(x) + helpers_b::half(x);
    }
    println!("check={}", acc);
}
