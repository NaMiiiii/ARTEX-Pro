// 独立截图脚本：绕开 playwright.config 的 webServer，直接连 8787 内嵌 UI。
import { chromium } from "@playwright/test";
import { readFileSync } from "fs";

const token = readFileSync("/tmp/artex.token", "utf8").trim();
const browser = await chromium.launch();
const page = await browser.newPage();
await page.addInitScript((t) => localStorage.setItem("artex_token", t), token);
await page.goto("http://127.0.0.1:8787/tasks", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(2500);
await page.goto("http://127.0.0.1:8787/security/skills", { waitUntil: "domcontentloaded" });
await page.waitForTimeout(2500);
const eye = page.locator("svg.lucide-eye").first();
await eye.waitFor({ timeout: 8000 });
await eye.click();
await page.waitForTimeout(2000);
await page.screenshot({ path: "/tmp/skills-view-dialog.png", fullPage: false });
await browser.close();
console.log("OK screenshot saved");
