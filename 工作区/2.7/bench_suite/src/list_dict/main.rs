use std::collections::HashMap;

// 负载4：列表追加+遍历求和；字典插入+查找求和；校验值 7,500,100,000
fn main() {
    let mut arr: Vec<i64> = Vec::with_capacity(100_000);
    for i in 1..=100_000 {
        arr.push(i);
    }
    let list_sum: i64 = arr.iter().sum();

    let mut m: HashMap<i64, i64> = HashMap::with_capacity(50_000);
    for i in 1..=50_000 {
        m.insert(i, i * 2);
    }
    let dict_sum: i64 = (1..=50_000).map(|i| m[&i]).sum();

    println!("check={}", list_sum + dict_sum);
}
