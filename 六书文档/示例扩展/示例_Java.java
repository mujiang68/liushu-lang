// 六书 2.5 外部扩展协议 · Java 示例（仅 JDK 标准库）。
//
// 本机未安装 javac，本文件未实测；在有 JDK 的机器上：
//   javac 示例_Java.java
//   java LiushuExtExample
// 被六书这样加载：
//   设 算 为 加载扩展("java", ["-cp", "示例扩展", "LiushuExtExample"])
//
// 协议：stdio 一行一条 UTF-8 JSON（\n 结尾）。下面自带极简 JSON 解析，
// 只覆盖 数 / 文字 / 布尔 / 列表 / 字典 / 空。

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

class LiushuExtExample {

    // ---- 极简 JSON 值 ----
    static final int NULL = 0, BOOL = 1, NUM = 2, STR = 3, ARR = 4, OBJ = 5;
    static class JVal {
        int type = NULL;
        boolean boolV;
        double num;
        String str;
        List<JVal> arr = new ArrayList<>();
        Map<String, JVal> obj = new LinkedHashMap<>(); // 保留键顺序
    }

    static class Parser {
        final String s; int i = 0;
        Parser(String src) { s = src; }

        void ws() { while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++; }

        JVal parse() {
            ws();
            char c = s.charAt(i);
            if (c == '{') return parseObj();
            if (c == '[') return parseArr();
            if (c == '"') { JVal v = new JVal(); v.type = STR; v.str = parseStr(); return v; }
            if (c == 't' || c == 'f') { JVal v = new JVal(); v.type = BOOL; v.boolV = c == 't'; i += v.boolV ? 4 : 5; return v; }
            if (c == 'n') { i += 4; return new JVal(); }
            int start = i;
            while (i < s.length() && "-+0123456789.eE".indexOf(s.charAt(i)) >= 0) i++;
            JVal v = new JVal(); v.type = NUM; v.num = Double.parseDouble(s.substring(start, i));
            return v;
        }

        JVal parseObj() {
            JVal v = new JVal(); v.type = OBJ;
            i++; ws();
            if (s.charAt(i) == '}') { i++; return v; }
            while (true) {
                ws(); String k = parseStr(); ws(); i++;
                v.obj.put(k, parse());
                ws();
                if (s.charAt(i) == ',') { i++; continue; }
                i++; break;
            }
            return v;
        }

        JVal parseArr() {
            JVal v = new JVal(); v.type = ARR;
            i++; ws();
            if (s.charAt(i) == ']') { i++; return v; }
            while (true) {
                v.arr.add(parse());
                ws();
                if (s.charAt(i) == ',') { i++; continue; }
                i++; break;
            }
            return v;
        }

        String parseStr() {
            i++; StringBuilder out = new StringBuilder();
            while (i < s.length() && s.charAt(i) != '"') {
                if (s.charAt(i) == '\\') {
                    i++; char e = s.charAt(i++);
                    if (e == 'n') out.append('\n');
                    else if (e == 't') out.append('\t');
                    else out.append(e);
                } else out.append(s.charAt(i++));
            }
            i++;
            return out.toString();
        }
    }

    static JVal get(JVal o, String key) { return o.obj == null ? null : o.obj.get(key); }

    static String esc(String x) {
        StringBuilder sb = new StringBuilder();
        for (char c : x.toCharArray()) {
            if (c == '"' || c == '\\') { sb.append('\\'); sb.append(c); }
            else if (c == '\n') sb.append("\\n");
            else if (c == '\t') sb.append("\\t");
            else sb.append(c);
        }
        return sb.toString();
    }

    static String encode(JVal v) {
        switch (v.type) {
            case BOOL: return v.boolV ? "true" : "false";
            case NUM:  return String.valueOf(v.num);
            case STR:  return "\"" + esc(v.str) + "\"";
            case ARR: {
                StringBuilder sb = new StringBuilder("[");
                for (int k = 0; k < v.arr.size(); k++) {
                    if (k > 0) sb.append(',');
                    sb.append(encode(v.arr.get(k)));
                }
                return sb.append(']').toString();
            }
            case OBJ: {
                StringBuilder sb = new StringBuilder("{");
                boolean first = true;
                for (Map.Entry<String, JVal> e : v.obj.entrySet()) {
                    if (!first) sb.append(',');
                    first = false;
                    sb.append("\"").append(esc(e.getKey())).append("\":").append(encode(e.getValue()));
                }
                return sb.append('}').toString();
            }
            default: return "null";
        }
    }

    static JVal num(double x) { JVal v = new JVal(); v.type = NUM; v.num = x; return v; }
    static JVal str(String x) { JVal v = new JVal(); v.type = STR; v.str = x; return v; }

    public static void main(String[] args) throws Exception {
        BufferedReader in = new BufferedReader(
                new InputStreamReader(System.in, StandardCharsets.UTF_8));
        String line;
        while ((line = in.readLine()) != null) {
            if (line.trim().isEmpty()) continue;
            JVal msg;
            try { msg = new Parser(line).parse(); }
            catch (Exception e) {
                JVal err = new JVal(); err.type = OBJ;
                err.obj.put("错误", str("收到的不是合法 JSON"));
                System.out.println(encode(err)); continue;
            }

            JVal 方法 = get(msg, "方法");
            if (方法 == null || 方法.type != STR) continue;

            if (方法.str.equals("发现")) {
                JVal f1 = new JVal(); f1.type = OBJ;
                f1.obj.put("名", str("翻倍"));
                f1.obj.put("参数", num(1));
                f1.obj.put("说明", str("数字翻倍"));
                JVal 函数 = new JVal(); 函数.type = ARR; 函数.arr.add(f1);
                JVal 结果 = new JVal(); 结果.type = OBJ;
                结果.obj.put("名称", str("Java示例"));
                结果.obj.put("版本", str("1.0.0"));
                结果.obj.put("说明", str("Java 示例扩展"));
                结果.obj.put("函数", 函数);
                JVal resp = new JVal(); resp.type = OBJ;
                resp.obj.put("结果", 结果);
                System.out.println(encode(resp));
            } else if (方法.str.equals("调用")) {
                JVal 编号 = get(msg, "编号");
                JVal 名 = get(msg, "函数");
                JVal 参数 = get(msg, "参数");
                JVal resp = new JVal(); resp.type = OBJ;
                if (编号 != null) resp.obj.put("编号", 编号);
                if (名 != null && 名.type == STR && 参数 != null && 参数.type == ARR
                        && 名.str.equals("翻倍") && 参数.arr.size() == 1
                        && 参数.arr.get(0).type == NUM) {
                    resp.obj.put("结果", num(参数.arr.get(0).num * 2));
                } else {
                    resp.obj.put("错误", str("没有这个函数或参数不对"));
                }
                System.out.println(encode(resp));
            }
        }
    }
}
