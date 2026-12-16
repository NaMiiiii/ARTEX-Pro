// 内网作战页 UI 冒烟：台账渲染 → 生成抽屉 → 连接页签 → 工作台 → 截图
import { chromium } from "@playwright/test";
import { readFileSync } from "fs";

const token = readFileSync("/tmp/artex.token", "utf8").trim();
const browser = await chromium.launch();
const page = await browser.newPage();
await page.addInitScript((t) => localStorage.setItem("artex_token", t), token);
await page.goto("http://127.0.0.1:8787/tasks", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(2500);
await page.goto("http://127.0.0.1:8787/security/intranet", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(3000);
await page.screenshot({ path: "/tmp/intranet-1-ledger.png", fullPage: false });
console.log("台账标题:", await page.locator("h1").first().textContent());
console.log("表格行数:", await page.locator("table tbody tr").count());

// 打开生成/连接抽屉
await page.locator("button", { hasText: "生成 Webshell" }).first().click();
await page.waitForTimeout(2000);
await page.screenshot({ path: "/tmp/intranet-2-generate.png", fullPage: false });
console.log("抽屉载荷下拉存在:", (await page.locator("text=载荷类型").count()) > 0);

// 切连接页签
await page.locator('[role="tab"]', { hasText: "连接已有马" }).click();
await page.waitForTimeout(1200);
await page.screenshot({ path: "/tmp/intranet-3-connect.png", fullPage: false });
// 切"从连接记录选择"
await page.locator("button", { hasText: "从连接记录选择" }).first().click();
await page.waitForTimeout(1200);
await page.screenshot({ path: "/tmp/intranet-4-records.png", fullPage: false });
console.log("记录重连按钮数:", await page.locator("button", { hasText: "重连" }).count());
await page.keyboard.press("Escape");
await page.waitForTimeout(800);

// 打开工作台（点第一个活跃行的工作台按钮）
const wb = page.locator("button", { hasText: "工作台" }).first();
if ((await wb.count()) > 0) {
  await wb.click();
  await page.waitForTimeout(2000);
  await page.screenshot({ path: "/tmp/intranet-5-workbench.png", fullPage: false });
  console.log("工作台命令框存在:", (await page.locator("text=命令执行").count()) > 0);
} else {
  console.log("无活跃会话行，跳过工作台");
}
await browser.close();
console.log("SMOKE_DONE");
