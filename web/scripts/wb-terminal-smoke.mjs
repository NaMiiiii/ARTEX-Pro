// 会话工作台「命令终端」原版形态验证：截图 + 实际执行 whoami 验证回显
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

// 原版形态断言
console.log("命令终端页签:", await page.locator('[role="tab"]', { hasText: "命令终端" }).count());
console.log("终端提示语:", (await page.locator("text=输入命令开始执行（经当前 webshell 通道）。").count()) > 0);
console.log("超时选择存在:", (await page.locator('select[aria-label="超时"]').count()) > 0);
console.log("ps1 提示符 $:", (await page.locator('form span:has-text("$")').count()) > 0);
await page.screenshot({ path: "/tmp/wb-terminal-1-initial.png" });

// 实际执行 whoami
await page.locator('form input[placeholder="whoami / ipconfig / ls ..."]').fill("whoami");
await page.locator('form button:has-text("执行")').click();
await page.waitForTimeout(5000);
const termText = await page.locator("div.bg-\\[\\#0a0a0a\\]").first().innerText();
console.log("终端回显含命令:", termText.includes("$ whoami"));
console.log("终端回显非空输出:", termText.split("\n").length > 1);
await page.screenshot({ path: "/tmp/wb-terminal-2-exec.png" });

await browser.close();
console.log("TERMINAL_SMOKE_DONE");
