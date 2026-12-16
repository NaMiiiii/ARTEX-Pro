// 会话工作台「文件管理」原版形态验证：列目录 → 点文件读入编辑器 → 编辑后写入 → 回读比对
import { chromium } from "@playwright/test";
import { readFileSync } from "fs";

const token = readFileSync("/tmp/artex.token", "utf8").trim();
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.addInitScript((t) => localStorage.setItem("artex_token", t), token);
await page.goto("http://127.0.0.1:8787/security/intranet", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(3000);

const wb = page.locator("button", { hasText: "工作台" }).first();
if ((await wb.count()) === 0) {
  console.log("无活跃会话行，跳过");
  await browser.close();
  process.exit(0);
}
await wb.click();
await page.waitForTimeout(2000);

// 切到文件管理页签
await page.locator('[role="tab"]', { hasText: "文件管理" }).click();
await page.waitForTimeout(3000);

// 形态断言
console.log("路径输入框存在:", (await page.locator('input[placeholder*="路径"]').count()) > 0);
console.log("列目录按钮存在:", (await page.locator('button:has-text("列目录")').count()) > 0);
console.log("读取按钮存在:", (await page.locator('button:has-text("读取")').count()) > 0);
console.log("写入按钮存在:", (await page.locator('button:has-text("写入")').count()) > 0);
console.log("编辑器存在:", (await page.locator('textarea[placeholder*="文件内容"]').count()) > 0);
await page.screenshot({ path: "/tmp/wb-files-1-list.png" });

// 列出根目录行数
const rows = await page.locator("table tbody tr").count();
console.log("根目录条目数:", rows);

// 找一个文本文件读入编辑器：优先 shell.jsp（连接时生成的马体，必然存在）
const fileBtn = page.locator('table tbody tr button', { hasText: "shell.jsp" }).first();
const target = (await fileBtn.count()) > 0 ? "shell.jsp" : null;
if (!target) {
  console.log("无 shell.jsp，跳过读写验证");
  await browser.close();
  process.exit(0);
}
await fileBtn.click();
await page.waitForTimeout(4000);
const editor = page.locator('textarea[placeholder*="文件内容"]');
const original = await editor.inputValue();
console.log("编辑器读到内容字节:", original.length, "含 <%@:", original.includes("<%@") || original.includes("<%"));

// 追加标记并写回
const marker = `\n// artex-edit-test ${Date.now()}`;
await editor.fill(original + marker);
await page.locator('button:has-text("写入")').click();
await page.waitForTimeout(4000);

// 回读验证
await page.locator('button:has-text("读取")').click();
await page.waitForTimeout(4000);
const reread = await editor.inputValue();
console.log("回读含标记:", reread.includes(marker.trim()));
await page.screenshot({ path: "/tmp/wb-files-2-edit.png" });

await browser.close();
console.log("FILES_SMOKE_DONE");
