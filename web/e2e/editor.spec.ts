import { spawn, type ChildProcess } from "node:child_process";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, expect, type Page } from "@playwright/test";
import { stopServerProcess } from "./server-process";

const origin = "http://127.0.0.1:8897";
const base = origin + "/kb";
let root: string;
let server: ChildProcess | undefined;
const original = "# Original\n\nFirst paragraph.\n";
test.beforeAll(async () => {
  root = mkdtempSync(join(tmpdir(), "m2h-editor-"));
  const docs = join(root, "docs");
  mkdirSync(docs);
  for (const name of ["desktop", "phone", "stale"])
    writeFileSync(join(docs, name + ".md"), original);
  server = spawn(
    "./build/e2e/m2h",
    [
      "--no-open",
      "--host",
      "127.0.0.1",
      "--port",
      "8897",
      "--base-path",
      "/kb",
      "--auth",
      "local",
      "--allow-manage",
      "editor",
      "--data-dir",
      join(root, "data"),
      docs,
    ],
    {
      cwd: join(import.meta.dirname, "..", ".."),
      env: {
        ...process.env,
        M2H_LOCAL_USERS_JSON: JSON.stringify({
          editor: "test-editor",
          viewer: "test-viewer",
        }),
      },
      stdio: "ignore",
    },
  );
  await expect
    .poll(async () => {
      if (server?.exitCode !== null) throw new Error("editor server exited");
      return fetch(base + "/api/config").then(
        (r) => r.ok,
        () => false,
      );
    })
    .toBe(true);
});
test.afterAll(async () => {
  await stopServerProcess(server);
  if (root) rmSync(root, { recursive: true, force: true });
});
async function visit(page: Page, name: string, username = "editor") {
  const response = await page.request.post(base + "/api/auth/login", {
    headers: { Origin: origin },
    data: { username, password: "test-" + username },
  });
  expect(response.status()).toBe(200);
  await page.goto(base + "/doc/" + name + ".md");
  await expect(page.locator("article.markdown-body")).toContainText(
    "First paragraph.",
  );
}
for (const width of [1280, 360]) {
  test(
    "editor preserves geometry and verifies Markdown at width " + width,
    async ({ page }) => {
      const name = width === 360 ? "phone" : "desktop";
      const filename = join(root, "docs", name + ".md");
      await page.setViewportSize({ width, height: 720 });
      await visit(page, name);
      const gate = Promise.withResolvers<void>();
      await page.route(
        "**/api/kb",
        async (route) => {
          await gate.promise;
          await route.continue();
        },
        { times: 1 },
      );
      const edit = page.getByRole("button", { name: "编辑文档" });
      await edit.click();
      const dialog = page.getByRole("dialog", { name: "编辑文档" });
      await expect(dialog.getByText("正在读取原文…")).toBeVisible();
      await expect(dialog).toHaveCSS("opacity", "1");
      const bounds = await dialog.boundingBox();
      gate.resolve();
      if (!bounds) throw new Error("missing editor bounds");
      expect(bounds.x).toBeGreaterThanOrEqual(0);
      expect(bounds.width + bounds.x).toBeLessThanOrEqual(width);
      const raw = dialog.getByLabel("Markdown 原文");
      await expect(raw).toHaveValue(original);
      const save = dialog.getByRole("button", { name: "保存", exact: true });
      await expect(save).toBeDisabled();
      await raw.fill("# New\n\n[missing](absent.md)\n");
      await save.click();
      await expect(dialog.getByRole("alert")).toContainText("missing");
      expect(readFileSync(filename, "utf8")).toBe(original);
      expect(await dialog.boundingBox()).toEqual(bounds);
      const next = "# New\n\n**Updated** paragraph.\n";
      await raw.fill(next);
      await dialog.getByRole("button", { name: "预览" }).click();
      await expect(dialog.locator("strong")).toHaveText("Updated");
      expect(await dialog.boundingBox()).toEqual(bounds);
      expect(
        await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
      await save.click();
      await expect(dialog).toBeHidden();
      await expect(page.locator("article.markdown-body strong")).toHaveText(
        "Updated",
      );
      expect(readFileSync(filename, "utf8")).toBe(next);
      await edit.click();
      await dialog.getByRole("button", { name: "历史" }).click();
      await dialog
        .getByRole("button", { name: /修改前/ })
        .first()
        .click();
      await dialog.getByRole("button", { name: "载入为草稿" }).click();
      await expect(raw).toHaveValue(original);
      expect(readFileSync(filename, "utf8")).toBe(next);
      await raw.press("Control+s");
      await expect(dialog).toBeHidden();
      expect(readFileSync(filename, "utf8")).toBe(original);
    },
  );
}

test("stale version cannot overwrite a fresh edit", async ({ page }) => {
  await visit(page, "stale");
  await page.getByRole("button", { name: "编辑文档" }).click();
  const raw = page.getByLabel("Markdown 原文");
  await raw.fill("mine");
  const filename = join(root, "docs", "stale.md");
  writeFileSync(filename, "theirs");
  const save = page.getByRole("button", { name: "保存", exact: true });
  await save.click();
  await expect(page.getByRole("alert")).toContainText("草稿已保留");
  await expect(raw).toHaveValue("mine");
  await expect(save).toBeDisabled();
  page.once("dialog", (d) => void d.dismiss());
  await raw.press("Escape");
  await expect(raw).toHaveValue("mine");
  page.once("dialog", (d) => void d.accept());
  await raw.press("Escape");
  await expect(raw).toBeHidden();
  expect(readFileSync(filename, "utf8")).toBe("theirs");
});

test("reader has no editing entry", async ({ page }) => {
  await visit(page, "desktop", "viewer");
  await expect(page.getByRole("button", { name: "编辑文档" })).toHaveCount(0);
});
