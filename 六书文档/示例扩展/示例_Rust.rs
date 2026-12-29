// 六书 2.5 外部扩展协议 · Rust 示例（仅 std）。
//
// 本机未安装 rustc，本文件未实测；在有 Rust 工具链的机器上：
//   rustc -O 示例_Rust.rs -o 示例_Rust
// 被六书这样加载（直接运行可执行文件）：
//   设 算 为 加载扩展("示例扩展/示例_Rust")
//
// 协议：stdio 一行一条 UTF-8 JSON（\n 结尾）。下面自带极简 JSON 解析，
// 只覆盖 数 / 文字 / 布尔 / 列表 / 字典 / 空。

use std::io::{BufRead, Write};

#[derive(Clone, Debug)]
enum JVal {
    Null,
    Bool(bool),
    Num(f64),
    Str(String),
    Arr(Vec<JVal>),
    Obj(Vec<(String, JVal)>), // 保留键顺序
}

struct Parser {
    s: Vec<char>,
    i: usize,
}

impl Parser {
    fn new(src: &str) -> Self {
        Parser { s: src.chars().collect(), i: 0 }
    }

    fn ws(&mut self) {
        while self.i < self.s.len() && self.s[self.i].is_whitespace() { self.i += 1; }
    }

    fn parse(&mut self) -> Result<JVal, String> {
        self.ws();
        let c = self.s[self.i];
        match c {
            '{' => self.parse_obj(),
            '[' => self.parse_arr(),
            '"' => { let mut v = String::new(); self.parse_str(&mut v); Ok(JVal::Str(v)) }
            't' => { self.i += 4; Ok(JVal::Bool(true)) }
            'f' => { self.i += 5; Ok(JVal::Bool(false)) }
            'n' => { self.i += 4; Ok(JVal::Null) }
            _ => {
                let start = self.i;
                while self.i < self.s.len() && "-+0123456789.eE".contains(self.s[self.i]) { self.i += 1; }
                let txt: String = self.s[start..self.i].iter().collect();
                txt.parse::<f64>().map(JVal::Num).map_err(|e| e.to_string())
            }
        }
    }

    fn parse_obj(&mut self) -> Result<JVal, String> {
        let mut out: Vec<(String, JVal)> = Vec::new();
        self.i += 1; self.ws();
        if self.s[self.i] == '}' { self.i += 1; return Ok(JVal::Obj(out)); }
        loop {
            self.ws();
            let mut k = String::new(); self.parse_str(&mut k)?;
            self.ws(); self.i += 1;
            let v = self.parse()?;
            out.push((k, v));
            self.ws();
            if self.s[self.i] == ',' { self.i += 1; continue; }
            self.i += 1; break;
        }
        Ok(JVal::Obj(out))
    }

    fn parse_arr(&mut self) -> Result<JVal, String> {
        let mut out: Vec<JVal> = Vec::new();
        self.i += 1; self.ws();
        if self.s[self.i] == ']' { self.i += 1; return Ok(JVal::Arr(out)); }
        loop {
            out.push(self.parse()?);
            self.ws();
            if self.s[self.i] == ',' { self.i += 1; continue; }
            self.i += 1; break;
        }
        Ok(JVal::Arr(out))
    }

    fn parse_str(&mut self, out: &mut String) -> Result<(), String> {
        self.i += 1;
        while self.i < self.s.len() && self.s[self.i] != '"' {
            if self.s[self.i] == '\\' {
                self.i += 1;
                let e = self.s[self.i]; self.i += 1;
                match e {
                    'n' => out.push('\n'),
                    't' => out.push('\t'),
                    x => out.push(x),
                }
            } else {
                out.push(self.s[self.i]); self.i += 1;
            }
        }
        self.i += 1;
        Ok(())
    }
}

fn get<'a>(o: &'a JVal, key: &str) -> Option<&'a JVal> {
    match o {
        JVal::Obj(m) => m.iter().find(|(k, _)| k == key).map(|(_, v)| v),
        _ => None,
    }
}

fn esc(x: &str) -> String {
    let mut out = String::new();
    for c in x.chars() {
        match c {
            '"' | '\\' => { out.push('\\'); out.push(c); }
            '\n' => out.push_str("\\n"),
            '\t' => out.push_str("\\t"),
            _ => out.push(c),
        }
    }
    out
}

fn encode(v: &JVal) -> String {
    match v {
        JVal::Null => "null".to_string(),
        JVal::Bool(b) => if *b { "true" } else { "false" }.to_string(),
        JVal::Num(n) => format!("{}", n),
        JVal::Str(s) => format!("\"{}\"", esc(s)),
        JVal::Arr(a) => {
            let parts: Vec<String> = a.iter().map(encode).collect();
            format!("[{}]", parts.join(","))
        }
        JVal::Obj(m) => {
            let parts: Vec<String> = m.iter()
                .map(|(k, val)| format!("\"{}\":{}", esc(k), encode(val)))
                .collect();
            format!("{{{}}}", parts.join(","))
        }
    }
}

fn num(x: f64) -> JVal { JVal::Num(x) }
fn strv(x: &str) -> JVal { JVal::Str(x.to_string()) }

fn main() {
    let stdin = std::io::stdin();
    let mut out = std::io::stdout();
    for line in stdin.lock().lines() {
        let line = match line { Ok(l) => l, Err(_) => break };
        if line.trim().is_empty() { continue; }
        let msg = match Parser::new(&line).parse() {
            Ok(m) => m,
            Err(_) => {
                let e = JVal::Obj(vec![("错误".to_string(), strv("收到的不是合法 JSON"))]);
                let _ = writeln!(out, "{}", encode(e)); continue;
            }
        };
        let 方法 = get(&msg, "方法").cloned();
        let 方法 = match 方法 { Some(JVal::Str(s)) => s, _ => continue };

        if 方法 == "发现" {
            let f1 = JVal::Obj(vec![
                ("名".to_string(), strv("翻倍")),
                ("参数".to_string(), num(1.0)),
                ("说明".to_string(), strv("数字翻倍")),
            ]);
            let 函数 = JVal::Arr(vec![f1]);
            let 结果 = JVal::Obj(vec![
                ("名称".to_string(), strv("Rust示例")),
                ("版本".to_string(), strv("1.0.0")),
                ("说明".to_string(), strv("Rust 示例扩展")),
                ("函数".to_string(), 函数),
            ]);
            let resp = JVal::Obj(vec![("结果".to_string(), 结果)]);
            let _ = writeln!(out, "{}", encode(resp));
        } else if 方法 == "调用" {
            let 编号 = get(&msg, "编号").cloned();
            let 名 = get(&msg, "函数").cloned();
            let 参数 = get(&msg, "参数").cloned();
            let mut resp: Vec<(String, JVal)> = Vec::new();
            if let Some(编号) = 编号 { resp.push(("编号".to_string(), 编号)); }

            let 名 = match 名 { Some(JVal::Str(s)) => s, _ => String::new() };
            let 参数 = match 参数 { Some(JVal::Arr(a)) => a, _ => Vec::new() };
            if 名 == "翻倍" && 参数.len() == 1 {
                if let JVal::Num(n) = 参数[0] {
                    resp.push(("结果".to_string(), num(n * 2.0)));
                } else {
                    resp.push(("错误".to_string(), strv("翻倍需要 1 个数字参数")));
                }
            } else {
                resp.push(("错误".to_string(), strv("没有这个函数或参数不对")));
            }
            let _ = writeln!(out, "{}", encode(JVal::Obj(resp)));
        }
    }
}
