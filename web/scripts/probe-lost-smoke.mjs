import { chromium } from "@playwright/test";
import { readFileSync } from "fs";
const token = readFileSync("/tmp/artex.token", "utf8").trim();
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.addInitScript((t) => localStorage.setItem("artex_token", t), token);
await page.goto("http://127.0.0.1:8787/security/intranet", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(3000);
// 点击活跃行的探活按钮（目标已停止，期望出现「失连」徽标而非「存活」）
await page.locator('button:has-text("探活")').first().click();
await page.waitForTimeout(8000);
const alive = await page.locator('text=存活').count();
const lost = await page.locator('text=失连').count();
console.log("存活徽标数:", alive, "失连徽标数:", lost, "=> 判定:", lost > 0 && alive === 0 ? "PASS" : "FAIL");
await page.screenshot({ path: "/tmp/probe-lost.png" });
await browser.close();
console.log("PROBE_LOST_SMOKE_DONE");
