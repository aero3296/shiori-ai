// Run only against an isolated synthetic demo spawned here.
import { chromium } from "playwright-core";
import { spawn } from "node:child_process";
import { mkdtemp, cp } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join } from "node:path";
import assert from "node:assert/strict";
import { createServer } from "node:net";
import { once } from "node:events";
const origin = "http://127.0.0.1:8787";
const probe = createServer().listen(8787, "127.0.0.1");
await once(probe, "listening");
probe.close();
await once(probe, "close");
const cwd = await mkdtemp(join(tmpdir(), "shiori-e2e-"));
await cp("web/dist", join(cwd, "web/dist"), { recursive: true });
const proc = spawn(resolve(process.argv[2]), [], {
  cwd,
  windowsHide: true,
  env: {
    SystemRoot: process.env.SystemRoot,
    TEMP: cwd,
    TMP: cwd,
    AI_PROVIDER: "demo",
  },
});
let browser;
try {
  for (let i = 0; i < 100; i++) {
    const s = await fetch(origin + "/api/stats")
      .then((r) => r.json())
      .catch(() => null);
    if (s?.demo && s.completed === 6) break;
    if (i === 99 || proc.exitCode !== null) throw Error("demo startup failed");
    await new Promise((r) => setTimeout(r, 150));
  }
  browser = await chromium.launch({ channel: "chrome", headless: true });
  for (const width of [1440, 1024, 390]) {
    const page = await browser.newPage({ viewport: { width, height: 900 } });
    page.setDefaultTimeout(5500);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.route("**/*", (r) =>
      r
        .request()
        .url()
        .startsWith(origin + "/")
        ? r.continue()
        : r.abort(),
    );
    await page.goto(origin);
    const cards = page.locator(".card");
    await cards.nth(6).waitFor();
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    const opener = cards.nth(1).locator(".open");
    if (width < 1200) {
      await opener.focus();
      await page.keyboard.press("Enter");
      await page.locator("aside .close:focus").waitFor();
      await page.keyboard.press("Shift+Tab");
      assert(
        await page.evaluate(() => !!document.activeElement.closest("aside")),
      );
      await page.keyboard.press("Tab");
      await page.keyboard.press("Escape");
      await page.locator("aside").waitFor({ state: "hidden" });
      assert(await opener.evaluate((el) => document.activeElement === el));
    }
    await opener.click();
    const pane = page.locator("aside");
    await pane.waitFor();
    const box = await pane.boundingBox();
    if (width === 390) assert(box.width === 390 && box.y > 0);
    else if (width === 1024) assert(box.x > 400 && box.y === 0);
    else assert(box.width > 440 && box.x > 800);
    const [dl] = await Promise.all([
      page.waitForEvent("download"),
      page.locator(".ghost").click(),
    ]);
    assert(dl.suggestedFilename().endsWith(".md"));
    await page.locator(".primary").click();
    if (width < 1200) await page.locator(".close").click();
    await cards.first().locator(".open").click();
    await page.locator(".ghost").click();
    await page.getByText(/正文尚未就绪/).waitFor();
    await page.locator(".toast button").click();
    if (width < 1200) await page.locator(".close").click();
    const input = page.locator("input");
    await input.dispatchEvent("compositionstart");
    await input.fill("不会命中");
    await page.waitForTimeout(420);
    assert.equal(await cards.count(), 7);
    await input.dispatchEvent("compositionend");
    await page.getByText("没有匹配的收藏", { exact: false }).waitFor();
    await page.getByText("清空筛选").click();
    await cards.nth(6).waitFor();
    let delayed = false;
    await page.route("**/api/search?*", async (route) => {
      if (new URL(route.request().url()).searchParams.get("q") === "雨水") {
        delayed = true;
        const response = await route.fetch();
        await page.waitForTimeout(1000);
        await route.fulfill({ response });
      } else await route.continue();
    });
    await input.fill("雨水");
    for (let n = 0; n < 30 && !delayed; n++) await page.waitForTimeout(50);
    assert(delayed);
    await input.fill("索引");
    await page.waitForTimeout(1250);
    assert.equal(await cards.count(), 1);
    assert.match(await cards.first().innerText(), /慢查询/);
    await page.locator(".sync").click();
    await page.locator(".sync:enabled").waitFor();
    if (width === 1024) {
      await page.route("**/api/insights/3", (route) =>
        route.fulfill({ status: 404, json: { error: "已删除" } }),
      );
      await cards.first().locator(".open").click();
      await page.getByText(/已删除/).waitFor();
      await pane.waitFor({ state: "hidden" });
      await page.locator(".toast button").click();
    }
    if (width === 390) {
      let retry = 0;
      await page.route("**/api/stats", async (r) => {
        const response = await r.fetch();
        const stats = await response.json();
        await r.fulfill({
          json: {
            ...stats,
            syncing: false,
            last_sync_error: retry ? "" : "模拟同步失败",
          },
        });
      });
      await page.locator("nav button").first().click();
      const retryButton = page.getByRole("button", { name: "重试同步" });
      await retryButton.waitFor();
      await page.route("**/api/sync", async (r) => {
        retry++;
        await r.continue();
      });
      await retryButton.focus();
      await page.keyboard.press("Enter");
      await retryButton.waitFor({ state: "hidden" });
      assert.equal(retry, 1);
      assert.match(await page.getByRole("status").innerText(), /上次同步/);
    }
    assert.deepEqual(errors, []);
    console.log(width, "passed", box);
    await page.close();
  }
} finally {
  await browser?.close();
  proc.kill();
}
