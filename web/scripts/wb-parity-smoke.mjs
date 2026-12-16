// 会话管理功能补全冒烟：探活 → 工作台五页签 → 删除会话（保留记录分支）
import { chromium } from "@playwright/test";
import { readFileSync } from "fs";

const token = readFileSync("/tmp/artex.token", "utf8").trim();
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.addInitScript((t) => localStorage.setItem("artex_token", t), token);
await page.goto("http://127.0.0.1:8787/security/intranet", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(3000);

// 1) 探活
const probeBtn = page.locator('button:has-text("探活")').first();
console.log("探活按钮存在:", (await probeBtn.count()) > 0);
await probeBtn.click();
await page.waitForTimeout(6000);
console.log("存活徽标出现:", (await page.locator('span:has-text("存活")').count()) > 0);
await page.screenshot({ path: "/tmp/parity-1-probe.png" });

// 2) 工作台五页签
await page.locator("button", { hasText: "工作台" }).first().click();
await page.waitForTimeout(2000);
for (const tab of ["命令终端", "文件管理", "基础信息", "数据库", "插件"]) {
  const n = await page.locator('[role="tab"]', { hasText: tab }).count();
  console.log(`页签[${tab}]:`, n > 0 ? "OK" : "缺失");
}
console.log("删除会话按钮:", (await page.locator('button:has-text("删除会话")').count()) > 0);

await page.locator('[role="tab"]', { hasText: "基础信息" }).click();
await page.waitForTimeout(2500);
console.log("基础信息有内容:", (await page.locator("text=CurrentUser").count()) > 0 || (await page.locator("td,dt,div").filter({ hasText: "java.vm" }).count()) > 0);
await page.screenshot({ path: "/tmp/parity-2-basics.png" });

await page.locator('[role="tab"]', { hasText: "数据库" }).click();
await page.waitForTimeout(2000);
await page.screenshot({ path: "/tmp/parity-3-sql.png" });

await page.locator('[role="tab"]', { hasText: "插件" }).click();
await page.waitForTimeout(2500);
await page.screenshot({ path: "/tmp/parity-4-plugins.png" });

// 3) 删除会话确认框（先取消，不真删当前会话）
await page.locator('button:has-text("删除会话")').click();
await page.waitForTimeout(1200);
console.log("确认框出现:", (await page.locator("text=目标上的马文件不会被清除").count()) > 0);
console.log("同时删除连接记录勾选框:", (await page.locator("#wb-del-record").count()) > 0);
await page.locator('button:has-text("取消")').click();
await page.waitForTimeout(800);
await page.keyboard.press("Escape");
await page.waitForTimeout(1000);

await browser.close();
console.log("PARITY_SMOKE_DONE");
