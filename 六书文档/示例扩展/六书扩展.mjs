// 六书 2.5 外部扩展协议 · Node.js SDK（仅内置模块）
//
// 协议：stdio 一行一条 UTF-8 JSON（\n 结尾，不用 \r\n）。
//   发现请求：{"六书":"1.0","方法":"发现"}
//   发现回应：{"结果":{"名称":"文本","版本":"1.0.0","说明":"…","函数":[{"名":"字数","参数":1,"说明":"…"}]}}
//   调用请求：{"编号":2,"方法":"调用","函数":"字数","参数":["你好"]}
//   调用回应：{"编号":2,"结果":2} 或 {"编号":2,"错误":"…"}
//
// 用法：
//   import { 扩展 } from "./六书扩展.mjs";
//   扩展("文本", "1.0.0", "示例文本扩展", {
//     字数: { 参数: 1, 说明: "按码点数字数", 回调: (参数) => [...参数[0]].length },
//   }).运行();
//
// 回调收到参数数组；返回值可为 数 / 文字 / 真 / 假 / 数组 / 对象 / null。
// 回调抛异常会自动回成「错误」。

import { createInterface } from "node:readline";

export class 扩展 {
  constructor(名称, 版本 = "0.1.0", 说明 = "", 函数表 = {}) {
    this.名称 = 名称;
    this.版本 = 版本;
    this.说明 = 说明;
    this.函数表 = 函数表; // {名: {参数, 说明, 回调}}
  }

  注册(名, 回调, 参数 = -1, 说明 = "") {
    this.函数表[名] = { 参数, 说明, 回调 };
  }

  回(对象) {
    process.stdout.write(JSON.stringify(对象) + "\n");
  }

  运行() {
    const rl = createInterface({ input: process.stdin, terminal: false });
    rl.on("line", (行) => {
      行 = 行.trim();
      if (!行) return;
      let 消息;
      try {
        消息 = JSON.parse(行);
      } catch {
        this.回({ 错误: "收到的不是合法 JSON" });
        return;
      }
      if (消息.方法 === "发现") {
        this.回({
          结果: {
            名称: this.名称,
            版本: this.版本,
            说明: this.说明,
            函数: Object.entries(this.函数表).map(([名, f]) => ({
              名,
              参数: f.参数,
              说明: f.说明,
            })),
          },
        });
      } else if (消息.方法 === "调用") {
        this.处理调用(消息);
      }
    });
    rl.on("close", () => process.exit(0)); // stdin EOF：引擎退出/关闭扩展
  }

  处理调用(消息) {
    const 编号 = 消息.编号;
    const 名 = 消息.函数;
    const 参数 = 消息.参数 || [];
    const 项 = this.函数表[名];
    if (!项) {
      this.回({ 编号, 错误: `没有函数「${名}」` });
      return;
    }
    try {
      const 结果 = 项.回调(参数);
      this.回({ 编号, 结果 });
    } catch (e) {
      this.回({ 编号, 错误: String((e && e.message) || e) });
    }
  }
}
