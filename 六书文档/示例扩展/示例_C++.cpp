// 六书 2.5 外部扩展协议 · C++ 示例（无第三方库，标准库 only）。
//
// 编译（Linux）：
//   g++ -O2 -std=c++17 -o 示例_C++ 示例_C++.cpp
//
// 被六书这样加载（直接运行编译出的可执行文件）：
//   设 算 为 加载扩展("示例扩展/示例_C++")
//   说 算.翻倍(21)        // 42
//
// 协议：stdio 一行一条 UTF-8 JSON（\n 结尾）。本文件自带一个极简 JSON
// 解析器，只覆盖 数 / 文字 / 布尔 / 列表 / 字典 / 空 这些六书可传类型。

#include <cctype>
#include <iostream>
#include <map>
#include <string>
#include <vector>
#include <sstream>

struct JVal {
    enum Type { Null, Bool, Num, Str, Arr, Obj } type = Null;
    bool boolean = false;
    double num = 0.0;
    std::string str;
    std::vector<JVal> arr;
    std::vector<std::pair<std::string, JVal>> obj; // 保留键顺序
};

struct JParser {
    const std::string& s;
    size_t i = 0;

    explicit JParser(const std::string& src) : s(src) {}

    void 空白() {
        while (i < s.size() && std::isspace((unsigned char)s[i])) ++i;
    }

    JVal 解析() {
        空白();
        char c = s[i];
        if (c == '{') return 解析对象();
        if (c == '[') return 解析数组();
        if (c == '"') { JVal v; v.type = JVal::Str; v.str = 解析字符串(); return v; }
        if (c == 't' || c == 'f') return 解析布尔();
        if (c == 'n') { i += 4; return JVal(); } // null
        return 解析数字();
    }

    JVal 解析对象() {
        JVal v; v.type = JVal::Obj;
        ++i; // {
        空白();
        if (s[i] == '}') { ++i; return v; }
        while (true) {
            空白();
            std::string k = 解析字符串();
            空白(); ++i; // :
            JVal val = 解析();
            v.obj.emplace_back(k, val);
            空白();
            if (s[i] == ',') { ++i; continue; }
            ++i; // }
            break;
        }
        return v;
    }

    JVal 解析数组() {
        JVal v; v.type = JVal::Arr;
        ++i; // [
        空白();
        if (s[i] == ']') { ++i; return v; }
        while (true) {
            v.arr.push_back(解析());
            空白();
            if (s[i] == ',') { ++i; continue; }
            ++i; // ]
            break;
        }
        return v;
    }

    std::string 解析字符串() {
        ++i; // 开头引号
        std::string out;
        while (i < s.size() && s[i] != '"') {
            if (s[i] == '\\') {
                ++i;
                char e = s[i++];
                if (e == 'n') out.push_back('\n');
                else if (e == 't') out.push_back('\t');
                else out.push_back(e);
            } else {
                out.push_back(s[i++]);
            }
        }
        ++i; // 收尾引号
        return out;
    }

    JVal 解析布尔() {
        JVal v; v.type = JVal::Bool;
        if (s[i] == 't') { v.boolean = true; i += 4; }
        else { v.boolean = false; i += 5; }
        return v;
    }

    JVal 解析数字() {
        JVal v; v.type = JVal::Num;
        size_t 起 = i;
        while (i < s.size() && (std::isdigit((unsigned char)s[i]) || s[i] == '-' ||
               s[i] == '+' || s[i] == '.' || s[i] == 'e' || s[i] == 'E')) ++i;
        v.num = std::stod(s.substr(起, i - 起));
        return v;
    }
};

static const JVal* 取值(const JVal& obj, const std::string& 键) {
    if (obj.type != JVal::Obj) return nullptr;
    for (const auto& kv : obj.obj)
        if (kv.first == 键) return &kv.second;
    return nullptr;
}

static std::string 转义(const std::string& x) {
    std::string out;
    for (char c : x) {
        if (c == '"' || c == '\\') { out.push_back('\\'); out.push_back(c); }
        else if (c == '\n') out += "\\n";
        else if (c == '\t') out += "\\t";
        else out.push_back(c);
    }
    return out;
}

static std::string 编码(const JVal& v) {
    std::ostringstream o;
    switch (v.type) {
        case JVal::Null: o << "null"; break;
        case JVal::Bool: o << (v.boolean ? "true" : "false"); break;
        case JVal::Num: o << v.num; break;
        case JVal::Str: o << '"' << 转义(v.str) << '"'; break;
        case JVal::Arr: {
            o << '[';
            for (size_t k = 0; k < v.arr.size(); ++k) {
                if (k) o << ',';
                o << 编码(v.arr[k]);
            }
            o << ']';
            break;
        }
        case JVal::Obj: {
            o << '{';
            for (size_t k = 0; k < v.obj.size(); ++k) {
                if (k) o << ',';
                o << '"' << 转义(v.obj[k].first) << '"' << ':';
                o << 编码(v.obj[k].second);
            }
            o << '}';
            break;
        }
    }
    return o.str();
}

static void 回(const JVal& v) {
    std::cout << 编码(v) << "\n" << std::flush;
}

static JVal 数字(double x) { JVal v; v.type = JVal::Num; v.num = x; return v; }
static JVal 文字(const std::string& x) { JVal v; v.type = JVal::Str; v.str = x; return v; }

int main() {
    std::string 行;
    while (std::getline(std::cin, 行)) {
        if (行.empty()) continue;
        JParser p(行);
        JVal msg;
        try { msg = p.解析(); } catch (...) {
            JVal e; e.type = JVal::Obj;
            e.obj.emplace_back("错误", 文字("收到的不是合法 JSON"));
            回(e);
            continue;
        }

        const JVal* 方法 = 取值(msg, "方法");
        if (!方法 || 方法->type != JVal::Str) continue;

        if (方法->str == "发现") {
            JVal 函数; 函数.type = JVal::Arr;
            JVal f1; f1.type = JVal::Obj;
            f1.obj.emplace_back("名", 文字("翻倍"));
            f1.obj.emplace_back("参数", 数字(1));
            f1.obj.emplace_back("说明", 文字("数字翻倍"));
            JVal f2; f2.type = JVal::Obj;
            f2.obj.emplace_back("名", 文字("拼起来"));
            f2.obj.emplace_back("参数", 数字(2));
            f2.obj.emplace_back("说明", 文字("拼接两个文字"));
            函数.arr.push_back(f1);
            函数.arr.push_back(f2);

            JVal 结果; 结果.type = JVal::Obj;
            结果.obj.emplace_back("名称", 文字("C++示例"));
            结果.obj.emplace_back("版本", 文字("1.0.0"));
            结果.obj.emplace_back("说明", 文字("g++ 示例扩展"));
            结果.obj.emplace_back("函数", 函数);

            JVal resp; resp.type = JVal::Obj;
            resp.obj.emplace_back("结果", 结果);
            回(resp);
        } else if (方法->str == "调用") {
            const JVal* 编号 = 取值(msg, "编号");
            const JVal* 名 = 取值(msg, "函数");
            const JVal* 参数 = 取值(msg, "参数");
            if (!名 || 名->type != JVal::Str || !参数 || 参数->type != JVal::Arr) {
                JVal e; e.type = JVal::Obj;
                e.obj.emplace_back("错误", 文字("调用请求格式不对"));
                回(e);
                continue;
            }
            const auto& a = 参数->arr;
            JVal resp; resp.type = JVal::Obj;
            if (编号) resp.obj.emplace_back("编号", *编号);

            if (名->str == "翻倍") {
                if (a.size() != 1 || a[0].type != JVal::Num) {
                    resp.obj.emplace_back("错误", 文字("翻倍需要 1 个数字参数"));
                } else {
                    resp.obj.emplace_back("结果", 数字(a[0].num * 2));
                }
            } else if (名->str == "拼起来") {
                if (a.size() != 2 || a[0].type != JVal::Str || a[1].type != JVal::Str) {
                    resp.obj.emplace_back("错误", 文字("拼起来需要 2 个文字参数"));
                } else {
                    resp.obj.emplace_back("结果", 文字(a[0].str + a[1].str));
                }
            } else {
                resp.obj.emplace_back("错误", 文字("没有函数「" + 名->str + "」"));
            }
            回(resp);
        }
    }
    return 0; // stdin EOF：引擎退出/关闭扩展
}
