import { type ChildProcess, spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { expect, type Locator, type Page, test } from "@playwright/test";
import { extractText } from "unpdf";

import { stopServerProcess } from "./server-process";

// Authenticated-mode regression: a second m2h instance (`--auth local`) on
// its own port and data directory. The default unauthenticated server the
// other specs use stays untouched — both modes must keep working side by
// side, exactly like a deployment that turns auth on later.
const authPort = 8874;
const baseURL = `http://127.0.0.1:${authPort}`;

let authServer: ChildProcess | undefined;
let dataDir: string | undefined;

test.beforeAll(async () => {
  dataDir = mkdtempSync(join(tmpdir(), "m2h-auth-e2e-"));
  authServer = spawn(
    "./build/e2e/m2h",
    [
      "--no-open",
      "--host",
      "127.0.0.1",
      "--port",
      String(authPort),
      "--auth",
      "local",
      "--data-dir",
      dataDir,
      "web/e2e/docs",
    ],
    {
      cwd: join(import.meta.dirname, "..", ".."),
      env: {
        ...process.env,
        M2H_LOCAL_USERS_JSON: JSON.stringify({
          alice: "password-1",
          bob: "password-2",
        }),
      },
      stdio: "ignore",
    },
  );
  // Wait for the listener: poll the capability endpoint.
  const deadline = Date.now() + 30_000;
  for (;;) {
    try {
      const response = await fetch(`${baseURL}/api/config`);
      if (response.ok) {
        break;
      }
    } catch {
      // not listening yet
    }
    if (Date.now() > deadline) {
      throw new Error("authenticated m2h server never came up");
    }
    await new Promise((resolve) => {
      setTimeout(resolve, 200);
    });
  }
});

test.afterAll(async () => {
  await stopServerProcess(authServer);
  if (dataDir !== undefined) {
    rmSync(dataDir, { recursive: true, force: true });
  }
});

async function selectFirstParagraph(page: Page) {
  await page
    .locator("article.markdown-body p")
    .first()
    .evaluate((paragraph) => {
      if (!paragraph.firstChild) throw new Error("fixture paragraph is empty");
      const range = document.createRange();
      range.selectNodeContents(paragraph.firstChild);
      const selection = window.getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
      document.dispatchEvent(new Event("selectionchange"));
    });
}

async function login(page: Page, username: string, password: string) {
  await page.goto(`${baseURL}/`);
  await page.getByLabel("用户名").fill(username);
  await page.getByLabel("密码").fill(password);
  // The login page renders at the reader's own URL and success never
  // navigates, so waiting for the URL proves nothing: the helper would
  // return while the argon2id verification is still running. Wait for the
  // login response itself, then for the session cookie it installs —
  // callers capture that cookie immediately and raced an empty header.
  const loginResponse = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/auth/login") &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "登录" }).click();
  expect((await loginResponse).status()).toBe(200);
  await expect
    .poll(async () =>
      (await page.context().cookies(baseURL)).some(
        (cookie) => cookie.name === "m2h_session",
      ),
    )
    .toBe(true);
}

async function dragAnnotationHandle(
  page: Page,
  handle: Locator,
  dx: number,
  dy: number,
) {
  const rect = await handle.boundingBox();
  if (!rect) throw new Error("missing annotation window control");
  const x = rect.x + rect.width / 2;
  const y = rect.y + rect.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + dx, y + dy, { steps: 5 });
  await page.mouse.up();
}

test.describe("authenticated mode", () => {
  test("anonymous visitors meet the login page, not the documents", async ({
    page,
  }) => {
    await page.goto(`${baseURL}/`);
    await expect(page.getByRole("heading", { name: "登录 m2h" })).toBeVisible();

    const raw = await page.request.get(`${baseURL}/raw/README.md`);
    expect(raw.status()).toBe(401);
    const search = await page.request.get(`${baseURL}/api/search?q=demo`);
    expect(search.status()).toBe(401);
  });

  test("wrong credentials fail uniformly and rate-limit", async ({ page }) => {
    await page.goto(`${baseURL}/`);
    await page.getByLabel("用户名").fill("alice");
    await page.getByLabel("密码").fill("wrong-password");
    await page.getByRole("button", { name: "登录" }).click();
    await expect(page.getByRole("alert")).toContainText("用户名或密码错误");

    // The unknown-user variant reads exactly the same — no account probe.
    await page.getByLabel("用户名").fill("whoever");
    await page.getByRole("button", { name: "登录" }).click();
    await expect(page.getByRole("alert")).toContainText("用户名或密码错误");
  });

  test("login opens the reader and survives reload", async ({ page }) => {
    await login(page, "alice", "password-1");
    await expect(page.getByRole("button", { name: "设置" })).toBeVisible();
    const refresh = page
      .locator(".toolbar-actions")
      .getByRole("button")
      .first();
    await expect(refresh).toHaveAccessibleName("刷新文档首页");
    const refreshed = page.waitForResponse((response) =>
      response.url().endsWith("/api/recent?refresh=true"),
    );
    await refresh.click();
    expect((await refreshed).ok()).toBe(true);

    await page.reload();
    // The session cookie restored the reader — no login page.
    await expect(page.getByRole("button", { name: "设置" })).toBeVisible({
      timeout: 10_000,
    });
    const raw = await page.request.get(`${baseURL}/raw/README.md`);
    expect(raw.status()).toBe(200);
  });

  test("logout returns to the system-themed login page", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/README.md?mode=light`);
    await expect(page.locator("html")).toHaveCSS("color-scheme", "light");
    await page.getByRole("button", { name: "设置" }).click();
    const logout = page.getByRole("menuitem", {
      name: "退出登录",
      exact: true,
    });
    await logout.click();
    const confirmLogout = page.getByRole("dialog", { name: "确认退出登录？" });
    await expect(confirmLogout).toHaveAccessibleDescription("当前账号 alice");
    await confirmLogout.getByRole("button", { name: "取消" }).click();
    await expect(page.locator("html")).toHaveCSS("color-scheme", "light");

    await page.getByRole("button", { name: "设置" }).click();
    await logout.click();
    await confirmLogout.getByRole("button", { name: "退出登录" }).click();
    await expect(page.getByRole("heading", { name: "登录 m2h" })).toBeVisible();
    const root = page.locator("html");
    const loginPage = page.getByRole("main");
    const darkClass = /(?:^|\s)dark(?:\s|$)/;
    await expect(root).toHaveAttribute("data-mode", "auto");
    await expect(root).toHaveClass(darkClass);
    const darkBackground = await loginPage.evaluate(
      (element) => getComputedStyle(element).backgroundColor,
    );
    await page.emulateMedia({ colorScheme: "light" });
    await expect(root).not.toHaveClass(darkClass);
    await expect(loginPage).not.toHaveCSS("background-color", darkBackground);
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(loginPage).toHaveCSS("background-color", darkBackground);
    const raw = await page.request.get(`${baseURL}/raw/README.md`);
    expect(raw.status()).toBe(401);
  });

  for (const failed of ["mermaid", "katex", "tablesort"]) {
    test(
      "annotations survive a missing " + failed + " runtime",
      async ({ page }) => {
        const errors: Error[] = [];
        page.on("pageerror", (error) => errors.push(error));
        await login(page, "alice", "password-1");
        await page.route("**/runtime/" + failed + ".min.js", (route) =>
          route.abort(),
        );
        await page.route("**/api/document?path=README.md", async (route) => {
          const response = await route.fetch();
          await route.fulfill({
            response,
            json: {
              ...(await response.json()),
              html:
                '<p>Selectable text</p><p>$x^2$</p><pre><code class="language-mermaid">graph TD\nA--&gt;B</code></pre>' +
                "<table><thead><tr><th>Name</th></tr></thead><tbody><tr><td>B</td></tr><tr><td>A</td></tr></tbody></table>",
            },
          });
        });
        await page.goto(baseURL + "/doc/README.md");
        await expect(page.getByText(/加载失败/).first()).toBeVisible();
        const body = page.locator("article.markdown-body");
        await expect(body.locator(".mermaid svg")).toHaveCount(
          failed === "mermaid" ? 0 : 1,
        );
        await expect(body.locator(".katex")).toHaveCount(
          failed === "katex" ? 0 : 1,
        );
        await expect(body.locator("table[data-m2h-sortable]")).toHaveCount(
          failed === "tablesort" ? 0 : 1,
        );
        await expect(async () => {
          await selectFirstParagraph(page);
          await expect(
            page.getByRole("toolbar", { name: "标注选中文本" }),
          ).toBeVisible({ timeout: 500 });
        }).toPass({ timeout: 4000 });
        expect(errors).toEqual([]);
      },
    );
  }

  test("annotations: highlight, comment, reload, and delete", async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await page
      .context()
      .grantPermissions(["clipboard-read", "clipboard-write"], {
        origin: baseURL,
      });
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/README.md`);
    // The body mounts asynchronously after the document API answers.
    await page.waitForSelector("article p");

    // Select the document's first paragraph text through the DOM. The
    // whole selection is re-made on every retry: the annotation index
    // settles only after the rich-content pass, and a body remount leaves
    // an older selection pointing at detached nodes.
    await expect(async () => {
      await selectFirstParagraph(page);
      await page
        .getByRole("toolbar", { name: "标注选中文本" })
        .waitFor({ timeout: 1_000 });
    }).toPass({ timeout: 15_000 });
    const selectedText = await page.evaluate(() =>
      window.getSelection()?.toString(),
    );
    const toolbar = page.getByRole("toolbar", { name: "标注选中文本" });
    await expect(toolbar.getByRole("button")).toHaveCount(1);
    await toolbar.getByRole("button", { name: "标注" }).click();
    const draftRange = (name = "m2h-annotation-draft-amber") =>
      page.evaluate(
        (name) =>
          Array.from(CSS.highlights.get(name) ?? [], (range) =>
            range.toString(),
          ),
        name,
      );
    const composer = page.getByRole("region", { name: "新建标注" });
    const palette = composer.getByRole("group", { name: "标注颜色" });
    const amber = palette.getByRole("button", { name: "琥珀色" });
    const red = palette.getByRole("button", { name: "红色" });
    const purple = palette.getByRole("button", { name: "紫色" });
    const editor = composer.getByPlaceholder("添加评论…");
    await expect(editor).toBeFocused();
    const placeholderColor = await editor.evaluate(
      (element) => getComputedStyle(element, "::placeholder").color,
    );
    expect(
      await palette
        .getByRole("button")
        .evaluateAll((buttons) =>
          buttons.map((button) => button.getAttribute("aria-label")),
        ),
    ).toEqual(["琥珀色", "绿色", "红色", "紫色", "蓝色"]);
    await expect(amber).toHaveAttribute("aria-pressed", "true");
    await expect.poll(draftRange).toEqual([selectedText]);
    await red.click();
    await expect(editor).toHaveCSS("border-top-color", "rgb(207, 34, 46)");
    await expect
      .poll(() => draftRange("m2h-annotation-draft-red"))
      .toEqual([selectedText]);
    await purple.click();
    await expect(editor).toHaveCSS("border-top-color", "rgb(130, 80, 223)");
    await expect
      .poll(() => draftRange("m2h-annotation-draft-purple"))
      .toEqual([selectedText]);
    await amber.click();
    await expect(amber).toHaveAttribute("aria-pressed", "true");
    await expect(editor).toBeFocused();
    await expect(editor).toHaveCSS("border-top-color", "rgb(191, 135, 0)");
    await editor.fill("正在撰写");
    await expect.poll(draftRange).toEqual([selectedText]);
    const initialCard = await composer.boundingBox();
    const initialEditor = await editor.boundingBox();
    if (!initialCard || !initialEditor)
      throw new Error("missing comment composer");
    await dragAnnotationHandle(
      page,
      composer.getByRole("button", { name: "移动标注窗口" }),
      48,
      32,
    );
    expect(await composer.boundingBox()).toMatchObject({
      x: initialCard.x + 48,
      y: initialCard.y + 32,
    });
    await dragAnnotationHandle(
      page,
      composer.getByRole("button", { name: "从右下角调整标注窗口大小" }),
      60,
      44,
    );
    expect(await editor.boundingBox()).toMatchObject({
      width: initialEditor.width + 60,
      height: initialEditor.height + 44,
    });
    const cornerDrags = [
      {
        name: "左上角",
        cursor: "nwse-resize",
        dx: -20,
        dy: -12,
        originX: -20,
        originY: -12,
        width: 20,
        height: 12,
      },
      {
        name: "右上角",
        cursor: "nesw-resize",
        dx: 12,
        dy: 8,
        originX: 0,
        originY: 8,
        width: 12,
        height: -8,
      },
      {
        name: "左下角",
        cursor: "nesw-resize",
        dx: 16,
        dy: 10,
        originX: 16,
        originY: 0,
        width: -16,
        height: 10,
      },
    ];
    for (const {
      name,
      cursor,
      dx,
      dy,
      originX,
      originY,
      width,
      height,
    } of cornerDrags) {
      const handle = composer.getByRole("button", {
        name: `从${name}调整标注窗口大小`,
      });
      const before = await composer.boundingBox();
      if (!before) throw new Error("missing comment composer bounds");
      await expect(handle).toHaveCSS("cursor", cursor);
      await dragAnnotationHandle(page, handle, dx, dy);
      expect(await composer.boundingBox()).toMatchObject({
        x: before.x + originX,
        y: before.y + originY,
        width: before.width + width,
        height: before.height + height,
      });
    }
    await expect(editor).toBeFocused();
    await expect(editor).toHaveValue("正在撰写");
    await expect.poll(draftRange).toEqual([selectedText]);

    await page.getByRole("button", { name: "取消" }).click();
    await expect.poll(draftRange).toEqual([]);
    await expect
      .poll(() => page.evaluate(() => window.getSelection()?.toString()))
      .toBe(selectedText);
    await toolbar.getByRole("button", { name: "标注" }).click();
    await expect(amber).toHaveAttribute("aria-pressed", "true");
    await page.getByPlaceholder("添加评论…").fill("需要补充备份方案");
    const draftPin = composer.getByRole("button", { name: "固定悬浮框" });
    await expect(draftPin).toHaveAttribute("aria-pressed", "false");
    await draftPin.click();
    await expect(draftPin.locator(".lucide-pin-off")).toBeVisible();
    const draftBounds = await composer.boundingBox();
    await page.getByRole("button", { name: "保存" }).click();
    await expect.poll(draftRange).toEqual([]);
    const savedCard = page.getByRole("region", { name: "标注窗口" });
    await expect(savedCard).toContainText("需要补充备份方案");
    await expect(savedCard.locator(".annotation-comment-box")).toHaveCSS(
      "border-top-color",
      "rgb(191, 135, 0)",
    );
    await expect(
      savedCard.getByRole("button", { name: "固定悬浮框" }),
    ).toHaveAttribute("aria-pressed", "true");
    expect(await savedCard.boundingBox()).toEqual(draftBounds);
    await savedCard.getByRole("button", { name: "关闭标注窗口" }).click();

    await expect(page.locator(".annotation-comment-marker")).toHaveCount(0);

    const point = await page.evaluate(() => {
      window.getSelection()?.removeAllRanges();
      const text = document.querySelector("article p")?.firstChild;
      if (!text) throw new Error("missing annotated text");
      const range = document.createRange();
      range.setStart(text, 0);
      range.setEnd(text, Math.min(4, text.textContent?.length ?? 0));
      const rect = range.getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    });
    await expect(async () => {
      await page.mouse.move(point.x + 2, point.y);
      await page.mouse.move(point.x, point.y);
      await expect(page.getByRole("button", { name: "编辑评论" })).toBeVisible({
        timeout: 500,
      });
    }).toPass({ timeout: 10_000 });
    await expect(page.locator(".annotation-comment-box")).toHaveCSS(
      "min-height",
      "56px",
    );
    await page.getByRole("button", { name: "编辑评论", exact: true }).hover();
    await expect(page.getByRole("tooltip")).toHaveText("编辑评论");
    const actions = page.locator(".annotation-hover-actions");
    const positions = await actions.evaluate((element) => {
      const buttons = [...element.querySelectorAll("button")];
      return buttons.map((button) => ({
        text: button.getAttribute("aria-label"),
        left: button.getBoundingClientRect().left,
      }));
    });
    expect(positions.map((button) => button.text?.trim())).toEqual([
      "复制标注（Markdown）",
      "复制标注（JSON）",
      "编辑评论",
      "删除标注",
    ]);
    expect(positions[0].left).toBeLessThan(positions[1].left);
    await page.getByRole("button", { name: "复制标注（Markdown）" }).click();
    await expect(
      page
        .getByRole("button", { name: "复制标注（Markdown）" })
        .locator(".lucide-check"),
    ).toBeVisible();
    const copiedMarkdown = await page.evaluate(() =>
      navigator.clipboard.readText(),
    );
    expect(copiedMarkdown).toContain("# 文档评审意见");
    expect(copiedMarkdown).toContain("<!--评审意见--1--START-->");
    expect(copiedMarkdown).toContain("- 评审意见: 需要补充备份方案");
    expect(copiedMarkdown).toContain("需要补充备份方案");
    const match = copiedMarkdown.match(
      /Authorization: Bearer (m2h_[A-Za-z0-9_-]+)/,
    );
    expect(match).not.toBeNull();
    const token = match?.[1];
    if (!token) throw new Error("missing temporary credential");
    const allowed = await page.request.get(`${baseURL}/raw/README.md`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    const denied = await page.request.get(`${baseURL}/raw/scroll.md`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(allowed.status()).toBe(200);
    expect(denied.status()).toBe(403);
    await page.getByRole("button", { name: "复制标注（JSON）" }).click();
    await expect(
      page
        .getByRole("button", { name: "复制标注（JSON）" })
        .locator(".lucide-check"),
    ).toBeVisible();
    const singleExport = JSON.parse(
      await page.evaluate(() => navigator.clipboard.readText()),
    ) as { annotations: unknown[] };
    expect(singleExport.annotations).toHaveLength(1);
    expect(singleExport.annotations[0]).toMatchObject({ color: "amber" });
    const hoverCard = page.getByRole("region", { name: "标注窗口" });
    await hoverCard.locator(".annotation-comment-box").dblclick();
    const hoverEditor = hoverCard.getByPlaceholder("添加评论…");
    await expect(hoverCard.locator("time")).toHaveCount(0);
    await expect(hoverCard.getByText("alice", { exact: true })).toHaveCount(0);
    await expect(
      hoverCard.getByRole("button", { name: "琥珀色" }),
    ).toHaveAttribute("aria-pressed", "true");
    await hoverCard.getByRole("button", { name: "绿色" }).click();
    await expect(hoverEditor).toHaveCSS("border-top-color", "rgb(26, 127, 55)");
    await hoverCard.getByRole("button", { name: "取消" }).click();
    await expect(hoverCard.locator(".annotation-comment-box")).toHaveCSS(
      "border-top-color",
      "rgb(191, 135, 0)",
    );
    await hoverCard.locator(".annotation-comment-box").dblclick();
    await hoverCard.getByRole("button", { name: "紫色" }).click();
    await hoverEditor.fill("已经补充备份方案");
    await hoverCard.getByRole("button", { name: "保存" }).click();
    await expect(hoverCard).toContainText("已经补充备份方案");
    await expect(hoverCard.locator("time")).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(
          () =>
            CSS.highlights.has("m2h-annotations-purple") ||
            CSS.highlights.has("m2h-annotations-purple-active"),
        ),
      )
      .toBe(true);
    await page.mouse.move(point.x, point.y);
    await page.mouse.click(point.x, point.y);
    const annotationPanel = page.getByRole("complementary", {
      name: "标注面板",
    });
    await expect(annotationPanel).toContainText("已经补充备份方案");
    await page.evaluate(() => {
      const createTreeWalker = document.createTreeWalker.bind(document);
      document.createTreeWalker = (root, whatToShow, filter) => {
        if (
          root instanceof HTMLElement &&
          root.tagName === "ARTICLE" &&
          whatToShow === NodeFilter.SHOW_TEXT
        ) {
          root.dataset.textIndexRebuilt = "true";
        }
        return createTreeWalker(root, whatToShow, filter);
      };
    });
    await annotationPanel.getByRole("button", { name: "编辑此评论" }).click();
    await expect(annotationPanel.locator("time")).toHaveCount(0);
    await expect(
      annotationPanel.getByRole("button", { name: "紫色" }),
    ).toHaveAttribute("aria-pressed", "true");
    await annotationPanel.getByRole("button", { name: "琥珀色" }).click();
    await annotationPanel.getByPlaceholder("添加评论…").fill("");
    await annotationPanel.getByRole("button", { name: "保存" }).click();
    await expect(annotationPanel).not.toContainText("已经补充备份方案");
    // Wait for passive effects and their rich-content callbacks to settle.
    await page.evaluate(
      () =>
        new Promise<void>((resolve) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        }),
    );
    await expect(page.locator("article[data-text-index-rebuilt]")).toHaveCount(
      0,
    );
    const emptyComment = hoverCard.getByText("双击添加评论...", {
      exact: true,
    });
    await expect(async () => {
      await page.mouse.move(point.x + 1, point.y);
      await page.mouse.move(point.x, point.y);
      await expect(emptyComment).toBeVisible({ timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await expect(emptyComment).toHaveCSS("color", placeholderColor);
    const timestamp = await annotationPanel.locator("time").innerText();
    expect(timestamp).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
    await expect(hoverCard.locator("time")).toHaveText(timestamp);
    await emptyComment.dblclick();
    await expect(hoverEditor).toHaveValue("");
    await hoverEditor.press("Escape");
    await page.getByRole("button", { name: "编辑此评论" }).click();
    await page.getByPlaceholder("添加评论…").fill("侧边栏已更新");
    await page.getByRole("button", { name: "保存" }).click();
    await expect(
      page.getByRole("complementary", { name: "标注面板" }),
    ).toContainText("侧边栏已更新");
    const titleCenter = await annotationPanel
      .getByText(/本页标注/)
      .evaluate((element) => {
        const rect = element.getBoundingClientRect();
        return rect.top + rect.height / 2;
      });
    for (const name of ["复制全部标注（Markdown）", "批量删除标注", "更多"]) {
      const icon = await annotationPanel
        .getByRole("button", { name, exact: true })
        .locator("svg")
        .boundingBox();
      if (!icon) throw new Error(`missing annotation action: ${name}`);
      expect(Math.abs(icon.y + icon.height / 2 - titleCenter)).toBeLessThan(1);
    }
    await expect(
      annotationPanel.locator(".lucide-brush-cleaning"),
    ).toBeVisible();
    await annotationPanel.getByRole("button", { name: "更多" }).click();
    await page.getByRole("menuitem", { name: "复制全部标注（JSON）" }).click();
    await expect(
      page
        .getByRole("button", { name: "更多", exact: true })
        .locator(".lucide-check"),
    ).toBeVisible();
    const exported = JSON.parse(
      await page.evaluate(() => navigator.clipboard.readText()),
    ) as {
      document: {
        url: string;
        authentication: { authorization: string; expiresInMinutes: number };
      };
      annotations: Array<{ comment: string; createdAt: string }>;
    };
    expect(exported.document.url).toBe(`${baseURL}/raw/README.md`);
    expect(exported.document.authentication.expiresInMinutes).toBe(30);
    expect(exported.document.authentication.authorization).toMatch(
      /^Bearer m2h_/,
    );
    expect(exported.annotations).toHaveLength(1);
    expect(exported.annotations[0].comment).toBe("侧边栏已更新");
    expect(exported.annotations[0].createdAt).toMatch(/T.*[+-]\d\d:\d\d$/);
    await expect(page.getByText(/已复制/)).toHaveCount(0);
    await page
      .getByRole("button", { name: "复制全部标注（Markdown）" })
      .click();
    await expect(
      page
        .getByRole("button", { name: "复制全部标注（Markdown）" })
        .locator(".lucide-check"),
    ).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(
      "侧边栏已更新",
    );
    await page.getByRole("button", { name: "复制此标注（Markdown）" }).click();
    await expect(
      page
        .getByRole("button", { name: "复制此标注（Markdown）" })
        .locator(".lucide-check"),
    ).toBeVisible();
    await page.getByRole("button", { name: "复制此标注（JSON）" }).click();
    await expect(
      page
        .getByRole("button", { name: "复制此标注（JSON）" })
        .locator(".lucide-check"),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "收起标注面板" }),
    ).toHaveAttribute("aria-pressed", "true");

    await annotationPanel.getByRole("button", { name: "更多" }).click();
    await page.getByRole("menuitem", { name: "关闭标注侧边栏" }).click();
    await expect(annotationPanel).toBeHidden();
    await page.getByRole("button", { name: "打开标注面板" }).click();
    await expect(annotationPanel).toContainText("侧边栏已更新");

    // Reload restores both the annotation and the open panel from the URL.
    await expect(page).toHaveURL(`${baseURL}/doc/README.md?annotations=true`);
    await page.reload();
    await expect(page.getByText("侧边栏已更新")).toBeVisible({
      timeout: 10_000,
    });
    const annotation = page.locator("[data-annotation-id]").filter({
      hasText: "侧边栏已更新",
    });
    await expect(annotation).toHaveCSS("border-left-width", "3px");
    await expect(annotation).toHaveCSS("border-left-color", "rgb(191, 135, 0)");

    const card = page.getByRole("region", { name: "标注窗口" });
    const openHoverCard = () =>
      expect(async () => {
        await page.mouse.move(point.x + 2, point.y);
        await page.mouse.move(point.x, point.y);
        await expect(card).toBeVisible({ timeout: 500 });
      }).toPass({ timeout: 10_000 });
    await openHoverCard();

    const pin = card.getByRole("button", { name: "固定悬浮框" });
    await expect(pin).toHaveAttribute("aria-pressed", "false");
    await expect(pin.locator(".lucide-pin")).toBeVisible();
    await pin.click();
    await expect(pin).toHaveAttribute("aria-pressed", "true");
    await expect(pin.locator(".lucide-pin-off")).toBeVisible();
    await page.mouse.move(8, 8);
    await expect(card).toBeVisible();

    await pin.click();
    await expect(pin).toHaveAttribute("aria-pressed", "false");
    await expect(pin.locator(".lucide-pin")).toBeVisible();
    await page.mouse.move(8, 8);
    await expect(card).toBeHidden();
    await openHoverCard();

    const start = await card.boundingBox();
    if (!start) throw new Error("missing annotation hover card");
    await dragAnnotationHandle(
      page,
      card.getByRole("button", { name: "移动标注窗口" }),
      48,
      32,
    );
    expect(await card.boundingBox()).toMatchObject({
      x: start.x + 48,
      y: start.y + 32,
    });

    await dragAnnotationHandle(
      page,
      card.getByRole("button", { name: "从右下角调整标注窗口大小" }),
      60,
      44,
    );
    await page.mouse.move(8, 8);
    expect(await card.boundingBox()).toMatchObject({
      width: start.width + 60,
      height: start.height + 44,
    });
    await page.getByRole("button", { name: "删除标注", exact: true }).click();
    await expect(page.getByText(/还没有标注/)).toBeVisible();
  });

  test("manual annotation copy retains a token only after confirmation", async ({
    page,
    request,
  }) => {
    await login(page, "bob", "password-2");
    const identity = await (
      await page.request.get(`${baseURL}/api/document?path=README.md`)
    ).json();
    const exact = "此文档用于验证正文渲染和侧栏悬停提示。";
    const response = await page.request.post(`${baseURL}/api/annotations`, {
      headers: { Origin: baseURL },
      data: {
        documentRef: identity.documentRef,
        documentHash: identity.documentHash,
        selector: {
          quote: { exact, prefix: "", suffix: "" },
          position: { start: 0, end: exact.length },
          version: 1,
        },
        comment: "手动复制评审意见",
      },
    });
    expect(response.status()).toBe(201);
    const { id } = (await response.json()) as { id: string };
    try {
      await page.addInitScript(() => {
        Object.defineProperty(navigator, "clipboard", { value: undefined });
        document.execCommand = () => false;
      });
      await page.goto(`${baseURL}/doc/README.md?annotations=true`);
      const copy = page
        .getByRole("button", { name: "复制此标注（JSON）" })
        .first();
      const dialog = page.getByRole("dialog", { name: "复制标注" });
      const exportReview = async () => {
        await copy.click();
        await expect(dialog).toContainText("自动复制失败");
        const text = await dialog
          .getByRole("textbox", { name: "标注" })
          .inputValue();
        const review = JSON.parse(text) as {
          annotations: { comment: string; id: string }[];
          document: { authentication: { authorization: string } };
        };
        expect(review.annotations).toContainEqual(
          expect.objectContaining({ id, comment: "手动复制评审意见" }),
        );
        const headers = {
          Authorization: review.document.authentication.authorization,
        };
        return async () =>
          (await request.get(`${baseURL}/raw/README.md`, { headers })).status();
      };
      const cancelled = await exportReview();
      expect(await cancelled()).toBe(200);
      await page.keyboard.press("Escape");
      await expect(dialog).toBeHidden();
      await expect.poll(cancelled).not.toBe(200);
      const confirmed = await exportReview();
      await dialog.getByRole("button", { name: "已手动复制" }).click();
      await expect(dialog).toBeHidden();
      await expect(copy.locator(".lucide-check")).toBeVisible();
      expect(await confirmed()).toBe(200);
    } finally {
      await page.request.delete(`${baseURL}/api/annotations/${id}`, {
        headers: { Origin: baseURL },
      });
    }
  });

  test("settings groups theme and document width in submenus", async ({
    page,
  }) => {
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/README.md`);

    const settings = page.getByRole("button", { name: "设置" });
    const theme = page.getByRole("menuitem", { name: "页面主题" });
    const width = page.getByRole("menuitem", { name: "正文宽度" });
    await expect(page.getByRole("button", { name: /^文档宽度/ })).toHaveCount(
      0,
    );

    await settings.press("Enter");
    await expect(theme).toBeFocused();
    await expect(page.getByRole("menuitemradio")).toHaveCount(0);
    await page.keyboard.press("ArrowRight");
    const systemTheme = page.getByRole("menuitemradio", {
      name: "系统主题",
      checked: true,
    });
    await expect(systemTheme).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(systemTheme).toBeHidden();
    await expect(theme).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(systemTheme).toBeFocused();
    await page.keyboard.press("End");
    await expect(
      page.getByRole("menuitemradio", { name: "深色主题" }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.locator("html")).toHaveCSS("color-scheme", "dark");
    await expect(settings).toBeFocused();
    await expect(theme).toBeHidden();

    await settings.click();
    await width.hover();
    await expect(
      page.getByRole("menuitemradio", { name: "标准", checked: true }),
    ).toBeVisible();
    await page.getByRole("menuitemradio", { name: "宽", exact: true }).click();
    await expect(page).toHaveURL(
      ({ searchParams }) =>
        searchParams.get("mode") === "dark" &&
        searchParams.get("width") === "wide",
    );
    await expect(page.locator(".reader-canvas-wide")).toBeVisible();
    await expect(width).toBeHidden();

    await settings.click();
    await width.hover();
    await expect(
      page.getByRole("menuitemradio", { name: "宽", checked: true }),
    ).toBeVisible();
  });

  test("preferences sync reading controls and offer annotation visibility", async ({
    page,
  }) => {
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/README.md`);
    const open = async () => {
      await page.getByRole("button", { name: "设置" }).click();
      await page.getByRole("menuitem", { name: "管理面板" }).click();
    };
    await open();
    const dialog = page.getByRole("dialog", { name: "管理面板" });
    await expect(dialog.getByRole("tab").first()).toHaveText("偏好设置");
    await dialog.getByText("深色主题", { exact: true }).click();
    await dialog.getByText("宽", { exact: true }).click();
    await expect(page.locator("html")).toHaveCSS("color-scheme", "dark");
    await expect(page.locator(".reader-canvas-wide")).toBeVisible();
    await expect(dialog.getByLabel("默认隐藏已失效的标注")).toBeVisible();
    await expect(dialog.getByText("标注颜色顺序")).toHaveCount(0);
  });

  test("token settings offer finite and permanent lifetimes", async ({
    page,
  }) => {
    await login(page, "alice", "password-1");
    await page.getByRole("button", { name: "设置" }).click();
    await page.getByRole("menuitem", { name: "管理面板" }).click();
    const dialog = page.getByRole("dialog", { name: "管理面板" });
    await expect(
      dialog.getByRole("tab", { name: "偏好设置", selected: true }),
    ).toBeVisible();
    await dialog.getByRole("tab", { name: "凭据管理" }).click();
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "新建" }).click();
    const createDialog = page.getByRole("dialog", { name: "新建 API 令牌" });
    const mainBounds = await page
      .locator('[data-slot="dialog-content"]')
      .first()
      .boundingBox();
    if (!mainBounds) throw new Error("missing token manager geometry");
    const backdrop = await page.evaluate(
      ({ x, y }) => {
        const target = document.elementFromPoint(x, y);
        if (!target) return null;
        return {
          slot: target.getAttribute("data-slot"),
          blur: getComputedStyle(target).backdropFilter,
          pointerEvents: getComputedStyle(target).pointerEvents,
        };
      },
      { x: mainBounds.x + 20, y: mainBounds.y + 20 },
    );
    expect(backdrop?.slot).toBe("dialog-overlay");
    expect(backdrop?.blur).toContain("blur(");
    expect(backdrop?.pointerEvents).toBe("auto");
    await expect(
      createDialog.getByLabel("有效期").locator("option"),
    ).toHaveCount(11);
    await expect
      .poll(async () => {
        const popupBox = await createDialog.boundingBox();
        const viewport = page.viewportSize();
        if (!popupBox || !viewport) return Infinity;
        return Math.abs(popupBox.y + popupBox.height / 2 - viewport.height / 2);
      })
      .toBeLessThan(2);
    const files = Promise.withResolvers<void>();
    await page.route(
      "**/api/files",
      async (route) => {
        await files.promise;
        await route.continue();
      },
      { times: 1 },
    );
    await createDialog.getByLabel("访问范围").selectOption("指定单篇文档");
    await expect(createDialog.getByText("正在加载文档列表…")).toBeVisible();
    const loadingBounds = await createDialog.evaluate((el: HTMLElement) => [
      el.offsetWidth,
      el.offsetHeight,
    ]);
    files.resolve();
    const rootSelect = createDialog.getByLabel("文档根目录");
    await expect(rootSelect.locator("option")).not.toHaveCount(0);
    await expect(createDialog.getByLabel("文档路径")).toBeVisible();
    expect(
      await createDialog.evaluate((el: HTMLElement) => [
        el.offsetWidth,
        el.offsetHeight,
      ]),
    ).toEqual(loadingBounds);
    const scopeBox = await createDialog.getByLabel("访问范围").boundingBox();
    const rootBox = await rootSelect.boundingBox();
    const documentBox = await createDialog
      .getByRole("combobox", { name: "文档路径" })
      .boundingBox();
    if (!scopeBox || !rootBox || !documentBox)
      throw new Error("missing scope geometry");
    expect(Math.abs(scopeBox.y - rootBox.y)).toBeLessThan(2);
    expect(
      Math.abs(documentBox.width - (rootBox.x + rootBox.width - scopeBox.x)),
    ).toBeLessThan(2);
    await createDialog.getByRole("combobox", { name: "文档路径" }).click();
    await page.getByRole("option", { name: "README.md", exact: true }).click();
    await expect(
      createDialog.getByRole("combobox", { name: "文档路径" }),
    ).toContainText("README.md");
    await createDialog.getByLabel("令牌名称").fill("permanent-e2e");
    await createDialog.getByLabel("有效期").selectOption("permanent");
    await createDialog.getByRole("button", { name: "创建" }).click();
    await expect(createDialog.getByText(/令牌已创建/)).toBeVisible();
    const copyToken = createDialog.getByRole("button", { name: "复制令牌" });
    const resultBounds = await createDialog.boundingBox();
    await page.evaluate(() => {
      Object.defineProperty(navigator, "clipboard", { value: undefined });
      document.execCommand = (command) => {
        const field = document.activeElement;
        if (command === "copy" && field instanceof HTMLTextAreaElement) {
          const root = field.closest('[role="dialog"]');
          if (root && root.querySelector("code")?.textContent === field.value) {
            root.setAttribute("data-test-copy", "complete");
          }
        }
        return false;
      };
    });
    await copyToken.click();
    await expect(createDialog).toHaveAttribute("data-test-copy", "complete");
    await expect(createDialog).toContainText("自动复制失败");
    await expect(copyToken).toBeFocused();
    await expect(createDialog.locator("textarea")).toHaveCount(0);
    expect(await createDialog.boundingBox()).toMatchObject({
      width: resultBounds?.width,
      height: resultBounds?.height,
    });
    const closing = await createDialog.evaluate((element) => {
      const button = element.querySelector<HTMLButtonElement>(
        '[data-slot="dialog-close"]',
      );
      if (!button) throw new Error("missing close button");
      button.click();
      return {
        hasResult: element.textContent?.includes("令牌已创建"),
        hasForm: !!element.querySelector('input[aria-label="令牌名称"]'),
      };
    });
    expect(closing).toEqual({ hasResult: true, hasForm: false });
    await expect(createDialog).toBeHidden();
    const tokenRow = dialog.getByRole("row").filter({
      has: page.getByRole("cell", { name: "permanent-e2e", exact: true }),
    });
    await expect(
      tokenRow.getByRole("cell", { name: "单篇文档（README.md）" }),
    ).toBeVisible();
    await expect(
      tokenRow.getByRole("cell", { name: "永久", exact: true }),
    ).toBeVisible();
    const gap = await dialog
      .getByRole("button", { name: "新建" })
      .evaluate((button) => {
        const header = button.parentElement;
        if (!header) throw new Error("missing token header");
        return (
          header.getBoundingClientRect().bottom -
          button.getBoundingClientRect().bottom -
          Number.parseFloat(getComputedStyle(header).borderBottomWidth)
        );
      });
    expect(gap).toBeCloseTo(16, 0);
    await tokenRow.getByRole("button", { name: "删除 permanent-e2e" }).click();
    await expect(tokenRow).toHaveCount(0);
  });

  test("outline and annotations share a fixed, resizable rail", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/toc-scroll.md`);
    await expect(
      page.getByRole("navigation", { name: "文档目录" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "打开标注面板" }).click();
    const panel = page.getByRole("complementary", { name: "标注面板" });
    const separator = page.getByRole("separator", {
      name: "调整目录与标注高度",
    });
    await expect(panel).toBeVisible();
    await expect(separator).toBeVisible();
    const outline = page.getByRole("navigation", { name: "文档目录" });
    const outlineTitle = outline.getByText("本页目录", { exact: true });
    const annotationTitle = panel.getByText(/本页标注/);
    const titleStyle = (title: Locator) =>
      title.evaluate((element) => {
        const { fontSize, fontWeight, lineHeight, color } =
          getComputedStyle(element);
        const { x } = element.getBoundingClientRect();
        return { fontSize, fontWeight, lineHeight, color, x };
      });
    expect(await titleStyle(outlineTitle)).toEqual(
      await titleStyle(annotationTitle),
    );
    const titleBox = await outlineTitle.boundingBox();
    const viewport = outline.locator('[data-slot="scroll-area-viewport"]');
    const scrollTop = await viewport.evaluate((element) => {
      element.scrollTop = 160;
      return element.scrollTop;
    });
    expect(scrollTop).toBeGreaterThan(0);
    expect(await outlineTitle.boundingBox()).toEqual(titleBox);

    expect(
      await separator.evaluate(
        (element) => getComputedStyle(element, "::before").height,
      ),
    ).toBe("1px");
    const widthHandle = page.getByRole("separator", {
      name: "调整右侧边栏宽度",
    });
    await widthHandle.hover();
    const edgeLine = await widthHandle.evaluate((element) => {
      const { width, backgroundColor } = getComputedStyle(element, "::after");
      return { thickness: width, backgroundColor };
    });
    await separator.hover();
    expect(
      await separator.evaluate((element) => {
        const { height, backgroundColor } = getComputedStyle(
          element,
          "::after",
        );
        return { thickness: height, backgroundColor };
      }),
    ).toEqual(edgeLine);

    const top = await panel.evaluate(
      (element) => element.getBoundingClientRect().top,
    );
    await page.evaluate(() => window.scrollTo(0, 600));
    expect(
      await panel.evaluate((element) => element.getBoundingClientRect().top),
    ).toBe(top);
    await separator.focus();
    await page.keyboard.press("ArrowUp");
    await expect(separator).toHaveAttribute("aria-valuenow", "45");
    await expect(page.locator(".reader-toc-slot")).toHaveCSS(
      "transition-duration",
      "0s",
    );
    const box = await separator.boundingBox();
    if (!box) throw new Error("missing separator geometry");
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    expect(
      await separator.evaluate((element) => element.hasPointerCapture(1)),
    ).toBe(true);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2 + 80, {
      steps: 5,
    });
    await page.mouse.up();
    await expect
      .poll(async () => Number(await separator.getAttribute("aria-valuenow")))
      .toBeGreaterThan(45);
    await page.getByRole("button", { name: "收起标注面板" }).click();
    await expect(panel).toHaveCount(0);
  });

  test("the right sidebar resizes with pointer and keyboard input and restores its width", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/toc-scroll.md`);
    const handle = page.getByRole("separator", { name: "调整右侧边栏宽度" });
    const rail = page.locator(".reader-rail");
    const slot = page.locator(".reader-rail-slot");
    const leftSidebar = page.locator('[data-slot="sidebar-container"]');
    const readerNavigation = page.getByRole("navigation", {
      name: "阅读位置导航",
    });
    await expect(handle).toBeVisible();
    await expect(rail).toHaveCSS("width", "240px");
    const divider = await leftSidebar.evaluate(
      (element) => getComputedStyle(element).borderRight,
    );
    expect(divider).toMatch(/^1px solid /);
    const rightDivider = await rail.evaluate((element) => {
      const style = getComputedStyle(element, "::after");
      return { content: style.content, border: style.borderLeft };
    });
    expect(rightDivider).toEqual({ content: '""', border: divider });
    await expect(leftSidebar).toHaveCSS("width", "256px");
    await page.getByRole("button", { name: "打开标注面板" }).click();

    const leftHandle = page.getByRole("button", { name: "调整侧边栏宽度" });
    const dividerStyle = (target: Locator) =>
      target.evaluate((element) => {
        const { width, backgroundColor } = getComputedStyle(element, "::after");
        return { width, backgroundColor };
      });
    expect(await dividerStyle(handle)).toEqual(await dividerStyle(leftHandle));
    await leftHandle.hover();
    const hoveredDivider = await dividerStyle(leftHandle);
    await handle.hover();
    expect(await dividerStyle(handle)).toEqual(hoveredDivider);

    const box = await handle.boundingBox();
    if (!box) throw new Error("right sidebar handle is missing");
    await page.mouse.move(box.x + box.width / 2, box.y + 32);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 - 80, box.y + 32, { steps: 5 });
    await expect(rail).toHaveCSS("width", "320px");
    await expect(slot).toHaveCSS("width", "320px");
    await expect(readerNavigation).toHaveCSS("right", "344px");
    expect(await dividerStyle(handle)).toEqual(hoveredDivider);
    await page.mouse.up();
    await expect(handle).toHaveAttribute("aria-valuenow", "320");

    await handle.press("ArrowLeft");
    await expect(handle).toHaveAttribute("aria-valuenow", "336");
    await expect(leftSidebar).toHaveCSS("width", "256px");
    await page.reload();
    await expect(handle).toHaveAttribute("aria-valuenow", "336");
    await expect(rail).toHaveCSS("width", "336px");

    await page.setViewportSize({ width: 375, height: 780 });
    await expect(
      page.getByRole("complementary", { name: "标注面板" }),
    ).toBeVisible();
    await expect(rail).toBeVisible();
    await expect(handle).toHaveCount(0);
  });

  test("home hides both panels and document history restores the annotation panel", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/toc-scroll.md`);
    const outline = page.getByRole("navigation", { name: "文档目录" });
    const panel = page.getByRole("complementary", { name: "标注面板" });
    await expect(outline).toBeVisible();
    await page.getByRole("button", { name: "打开标注面板" }).click();
    await expect(panel).toBeVisible();
    await page.getByRole("button", { name: "文档首页" }).click();

    await expect(page.getByRole("article", { name: "文档首页" })).toBeVisible();
    await expect(page.locator(".markdown-body")).toHaveCount(0);
    await expect(outline).toHaveCount(0);
    await expect(panel).toHaveCount(0);
    await expect(page.getByRole("button", { name: /标注面板/ })).toHaveCount(0);
    await expect(page).toHaveURL(`${baseURL}/`);
    await page.goBack();
    await expect(outline).toBeVisible();
    await expect(panel).toBeVisible();
    await expect(page).toHaveURL(/annotations=true/);
    await page.goForward();
    await expect(panel).toBeHidden();
    await expect(page).toHaveURL(`${baseURL}/`);
  });

  test("annotation links open the mobile panel and closing preserves other URL settings", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(
      `${baseURL}/doc/README.md?mode=light&toc=false&annotations=true`,
    );
    await page.getByLabel("用户名").fill("alice");
    await page.getByLabel("密码").fill("password-1");
    await page.getByRole("button", { name: "登录" }).click();
    await expect(
      page.getByRole("complementary", { name: "标注面板" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "收起标注面板" }).click();
    await expect(page).toHaveURL(
      `${baseURL}/doc/README.md?mode=light&toc=false`,
    );
    await expect(
      page.getByRole("button", { name: "打开标注面板" }),
    ).toBeVisible();
  });

  test("bearer tokens search and read within their scope", async ({
    page,
    request,
  }) => {
    await login(page, "alice", "password-1");
    const cookies = await page.context().cookies(baseURL);
    const cookieHeader = cookies
      .map((cookie) => `${cookie.name}=${cookie.value}`)
      .join("; ");

    const created = await request.post(`${baseURL}/api/tokens`, {
      headers: { Cookie: cookieHeader, Origin: baseURL },
      data: {
        kind: "persistent",
        name: "e2e-agent",
        scope: {
          permission: "read",
          resource: { type: "all_published" },
        },
      },
    });
    expect(created.status()).toBe(201);
    const token = ((await created.json()) as { secret: string }).secret;

    const search = await request.get(`${baseURL}/api/search?q=demo`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(search.status()).toBe(200);

    const raw = await request.get(`${baseURL}/raw/README.md`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(raw.status()).toBe(200);

    // Token management stays session-only.
    const listed = await request.get(`${baseURL}/api/tokens`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(listed.status()).toBe(403);

    // A persistent read token includes the document’s review comments.
    const annotations = await request.get(
      `${baseURL}/api/annotations?path=README.md`,
      { headers: { Authorization: `Bearer ${token}` } },
    );
    expect(annotations.status()).toBe(200);
  });

  test("an unresolved annotation is re-anchored through the UI", async ({
    page,
    request,
  }) => {
    await login(page, "alice", "password-1");
    const cookies = await page.context().cookies(baseURL);
    const cookieHeader = cookies
      .map((cookie) => `${cookie.name}=${cookie.value}`)
      .join("; ");

    // Seed an annotation whose quote no longer exists in the document —
    // the state an edit behind the server's back leaves behind.
    const document = await request.get(
      `${baseURL}/api/document?path=README.md`,
      {
        headers: { Cookie: cookieHeader },
      },
    );
    const identity = (await document.json()) as {
      documentRef: { rootId: string; path: string };
      documentHash: string;
    };
    const createOrphan = (comment: string) =>
      request.post(`${baseURL}/api/annotations`, {
        headers: { Cookie: cookieHeader, Origin: baseURL },
        data: {
          documentRef: identity.documentRef,
          documentHash: identity.documentHash,
          selector: {
            quote: { exact: "旧版本残留的句子", prefix: "", suffix: "" },
            position: { start: 0, end: 8 },
            version: 1,
          },
          comment,
        },
      });
    expect((await createOrphan("位置失效的评审意见")).status()).toBe(201);

    await page.goto(`${baseURL}/doc/README.md`);
    await page.waitForSelector("article p");
    await page.getByRole("button", { name: /打开标注面板/ }).click();
    const locate = page
      .getByRole("listitem")
      .filter({ hasText: "旧版本残留的句子" })
      .getByRole("button", { name: "定位到正文" });
    await expect(locate).toBeDisabled({ timeout: 10_000 });

    await expect(
      page.getByRole("button", { name: "复制全部标注（Markdown）" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "复制此标注（JSON）" }),
    ).toBeDisabled();
    await locate.hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "此标注无法定位，文档可能已经更新",
    );

    // The human repair flow: re-associate onto freshly selected text.
    await page.getByRole("button", { name: "重新关联" }).click();
    await expect(page.getByText(/按 Esc 取消/)).toBeVisible();
    await expect(async () => {
      await selectFirstParagraph(page);
      await page
        .getByRole("toolbar", { name: "重新关联标注" })
        .waitFor({ timeout: 1_000 });
    }).toPass({ timeout: 15_000 });
    await page.getByRole("button", { name: "关联到此选区" }).click();

    // The annotation resolves and the locate control becomes available.
    await expect(
      page
        .getByRole("listitem")
        .filter({ hasText: "位置失效的评审意见" })
        .getByRole("button", { name: "定位到正文" }),
    ).toBeEnabled({ timeout: 10_000 });
    await expect(page.getByText(/按 Esc 取消/)).toBeHidden();

    // Reload proves the new anchor persisted.
    await page.reload();
    await expect(page.getByText("位置失效的评审意见")).toBeVisible({
      timeout: 10_000,
    });
    await expect(page.getByRole("button", { name: "重新关联" })).toBeHidden();

    expect((await createOrphan("确认前新增的失效标注")).status()).toBe(201);
    await page.reload();
    await expect(page.getByRole("button", { name: "重新关联" })).toBeVisible();
    await page
      .context()
      .grantPermissions(["clipboard-read", "clipboard-write"], {
        origin: baseURL,
      });
    const panel = page.getByRole("complementary", { name: "标注面板" });
    await panel
      .getByRole("button", { name: "复制全部标注（Markdown）" })
      .click();
    const clipboard = () => page.evaluate(() => navigator.clipboard.readText());
    await expect.poll(clipboard).toContain("位置失效的评审意见");
    expect(await clipboard()).not.toContain("确认前新增的失效标注");
    await panel.getByRole("button", { name: "更多" }).click();
    await page.getByRole("menuitem", { name: "复制全部标注（JSON）" }).click();
    await expect.poll(clipboard).toMatch(/^\s*\{/);
    expect(JSON.parse(await clipboard()).annotations).toEqual([
      expect.objectContaining({ comment: "位置失效的评审意见" }),
    ]);
    await page.getByRole("button", { name: "设置" }).click();
    await page.getByRole("menuitem", { name: "管理面板" }).click();
    await page.getByLabel("默认隐藏已失效的标注").check();
    await page.reload();
    await expect(panel.getByText("位置失效的评审意见")).toBeVisible();
    await expect(panel.getByText("确认前新增的失效标注")).toBeHidden();
    await panel.getByRole("button", { name: "显示 1 条失效标注" }).click();
    await expect(panel.getByText("确认前新增的失效标注")).toBeVisible();
    await page.getByRole("button", { name: "收起标注面板" }).click();
    await page.getByRole("button", { name: "打开标注面板" }).click();
    await expect(panel.getByText("确认前新增的失效标注")).toBeHidden();
    await panel.getByRole("button", { name: "编辑此评论" }).click();
    const palette = panel.getByRole("group", { name: "标注颜色" });
    await expect(palette.getByRole("button").first()).toHaveAccessibleName(
      "琥珀色",
    );
    await expect(
      palette.getByRole("button", { name: "琥珀色" }),
    ).toHaveAttribute("aria-pressed", "true");
    await panel.getByRole("button", { name: "取消" }).click();
    await selectFirstParagraph(page);
    await page
      .getByRole("toolbar", { name: "标注选中文本" })
      .getByRole("button", { name: "标注" })
      .click();
    const draft = page.getByRole("region", { name: "新建标注" });
    await expect(draft.getByRole("button", { name: "琥珀色" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect
      .poll(() =>
        page.evaluate(
          () => CSS.highlights.get("m2h-annotation-draft-amber")?.size,
        ),
      )
      .toBe(1);
    await draft.getByRole("button", { name: "红色" }).click();
    await draft.getByRole("button", { name: "保存" }).click();
    await expect(draft).toBeHidden();
    await page.reload();
    await expect(panel.getByText("位置失效的评审意见")).toBeVisible();
    await selectFirstParagraph(page);
    await page
      .getByRole("toolbar", { name: "标注选中文本" })
      .getByRole("button", { name: "标注" })
      .click();
    await expect(draft.getByRole("button", { name: "红色" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect
      .poll(() =>
        page.evaluate(
          () => CSS.highlights.get("m2h-annotation-draft-red")?.size,
        ),
      )
      .toBe(1);
    await draft.getByRole("button", { name: "取消" }).click();
    await page.getByRole("button", { name: "删除此标注" }).first().hover();
    await expect(
      page.getByRole("tooltip").filter({ hasText: /^删除此标注$/ }),
    ).toBeVisible();

    const bulkDelete = page.getByRole("button", { name: "批量删除标注" });
    await bulkDelete.hover();
    await expect(
      page.getByRole("tooltip").filter({ hasText: /^批量删除标注$/ }),
    ).toBeVisible();
    await bulkDelete.click();
    const dialog = page.getByRole("dialog", { name: "批量删除标注" });
    await expect
      .poll(() =>
        dialog.evaluate((element) => {
          const rect = element.getBoundingClientRect();
          return Math.hypot(
            rect.left + rect.width / 2 - window.innerWidth / 2,
            rect.top + rect.height / 2 - window.innerHeight / 2,
          );
        }),
      )
      .toBeLessThan(1);
    await page.getByRole("button", { name: "确认删除" }).click();
    await expect(page.getByText("确认前新增的失效标注")).toBeHidden();
    await expect(page.getByText("位置失效的评审意见")).toBeVisible();

    await page.getByRole("button", { name: "批量删除标注" }).click();
    await expect(page.getByRole("button", { name: "确认删除" })).toBeDisabled();
    await page
      .getByRole("checkbox", { name: "删除我在当前文档中的全部标注" })
      .check();
    await page.getByRole("button", { name: "确认删除" }).click();
    await expect(page.getByText(/还没有标注/)).toBeVisible();
  });

  test("the re-anchor flow cancels on Escape with nothing selected", async ({
    page,
    request,
  }) => {
    await login(page, "alice", "password-1");
    const cookies = await page.context().cookies(baseURL);
    const cookieHeader = cookies
      .map((cookie) => `${cookie.name}=${cookie.value}`)
      .join("; ");
    const document = await request.get(
      `${baseURL}/api/document?path=README.md`,
      { headers: { Cookie: cookieHeader } },
    );
    const identity = (await document.json()) as {
      documentRef: { rootId: string; path: string };
      documentHash: string;
    };
    const created = await request.post(`${baseURL}/api/annotations`, {
      headers: { Cookie: cookieHeader, Origin: baseURL },
      data: {
        documentRef: identity.documentRef,
        documentHash: identity.documentHash,
        selector: {
          quote: { exact: "另一个失效引用", prefix: "", suffix: "" },
          position: { start: 0, end: 7 },
          version: 1,
        },
        comment: "待重新关联",
      },
    });
    expect(created.status()).toBe(201);

    await page.goto(`${baseURL}/doc/README.md`);
    await page.waitForSelector("article p");
    await page.getByRole("button", { name: /打开标注面板/ }).click();
    const locate = page
      .getByRole("listitem")
      .filter({ hasText: "待重新关联" })
      .getByRole("button", { name: "定位到正文" });
    await expect(locate).toBeDisabled({ timeout: 10_000 });

    // Enter the flow, select nothing, press Escape: the banner's promise.
    await page.getByRole("button", { name: "重新关联" }).click();
    await expect(page.getByText(/按 Esc 取消/)).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByText(/按 Esc 取消/)).toBeHidden();
    // The annotation is untouched — still unresolved.
    await expect(locate).toBeDisabled();

    await page.getByRole("button", { name: "删除此标注" }).click();
    await expect(page.getByText("待重新关联")).toBeHidden();
  });
  test("annotation deletion keeps errors visible and retries only failed items", async ({
    page,
  }) => {
    await login(page, "alice", "password-1");
    const path = "README.md";
    const identity = await (
      await page.request.get(`${baseURL}/api/document?path=${path}`)
    ).json();
    const seed = async (exact: string, comment: string): Promise<string> => {
      const response = await page.request.post(`${baseURL}/api/annotations`, {
        headers: { Origin: baseURL },
        data: {
          documentRef: identity.documentRef,
          documentHash: identity.documentHash,
          selector: {
            quote: { exact, prefix: "", suffix: "" },
            position: { start: 0, end: exact.length },
            version: 1,
          },
          comment,
        },
      });
      expect(response.status()).toBe(201);
      return (await response.json()).id;
    };
    const popupId = await seed("此文档", "悬浮框删除失败");
    const rowId = await seed("无匹配文本 A", "侧栏删除失败");
    const bulkOk = await seed("无匹配文本 B", "批量删除成功");
    const bulkFailed = await seed("无匹配文本 C", "批量删除失败");
    const firstFailure = new Map([
      [popupId, 500],
      [rowId, 403],
      [bulkFailed, 500],
    ]);
    const attempts = new Map<string, number>();
    await page.route("**/api/annotations/*", async (route) => {
      if (route.request().method() === "DELETE") {
        const id =
          new URL(route.request().url()).pathname.split("/").at(-1) ?? "";
        const count = (attempts.get(id) ?? 0) + 1;
        attempts.set(id, count);
        const status = firstFailure.get(id);
        if (count === 1 && status !== undefined) {
          await route.fulfill({
            status,
            json: { error: "simulated delete failure" },
          });
          return;
        }
      }
      await route.continue();
    });
    await page.goto(`${baseURL}/doc/${path}`);
    const paragraph = page.locator("article p").first();
    const point = await paragraph.evaluate((element) => {
      const text = element.firstChild;
      if (!text) throw new Error("missing annotated text");
      const range = document.createRange();
      range.setStart(text, 0);
      range.setEnd(text, 1);
      const rect = range.getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    });
    const card = page.getByRole("region", { name: "标注窗口" });
    await expect(async () => {
      await page.mouse.move(point.x + 1, point.y);
      await page.mouse.move(point.x, point.y);
      await expect(card).toBeVisible({ timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await card.getByRole("button", { name: "删除标注", exact: true }).click();
    await expect(card.getByRole("alert")).toHaveText("删除标注失败，请重试。");
    await page.mouse.move(8, 8);
    await expect(card).toBeVisible();
    await card.getByRole("button", { name: "重试删除标注" }).click();
    await expect(card).toBeHidden();

    await page.getByRole("button", { name: "打开标注面板" }).click();
    const sidebar = page.getByRole("complementary", { name: "标注面板" });
    const row = sidebar
      .getByRole("listitem")
      .filter({ hasText: "侧栏删除失败" });
    await row.getByRole("button", { name: "删除此标注" }).click();
    await expect(row.getByRole("alert")).toHaveText("没有权限执行此操作。");
    await row.getByRole("button", { name: "重试删除此标注" }).click();
    await expect(row).toBeHidden();

    await sidebar.getByRole("button", { name: "批量删除标注" }).click();
    const dialog = page.getByRole("dialog", { name: "批量删除标注" });
    await expect(
      dialog.getByRole("checkbox", { name: "删除我在当前文档中的全部标注" }),
    ).toBeVisible();
    await dialog.getByRole("button", { name: "确认删除" }).click();
    await expect(dialog.getByRole("alert")).toContainText(
      "已删除 1 条，1 条删除失败。",
    );
    await expect(dialog.getByRole("alert")).toContainText(
      "删除标注失败，请重试。",
    );
    const partial = await page.request.get(
      `${baseURL}/api/annotations?path=${path}`,
    );
    const remaining = (await partial.json()) as {
      annotations: Array<{ id: string }>;
    };
    expect(remaining.annotations.map(({ id }) => id)).toEqual([bulkFailed]);
    await dialog.getByRole("button", { name: "重试失败项" }).click();
    await expect(dialog).toBeHidden();
    await expect(sidebar.getByText(/还没有标注/)).toBeVisible();
    expect(attempts.get(popupId)).toBe(2);
    expect(attempts.get(rowId)).toBe(2);
    expect(attempts.get(bulkOk)).toBe(1);
    expect(attempts.get(bulkFailed)).toBe(2);
  });

  for (const scenario of ["toolbar", "popup", "scroll"] as const) {
    test(`annotation hover after ${scenario} interaction`, async ({ page }) => {
      await login(page, "alice", "password-1");
      const url = `${baseURL}/doc/README.md?annotations=true`;
      const response = await page.request.get(
        `${baseURL}/api/document?path=README.md`,
      );
      const { documentRef, documentHash } = (await response.json()) as {
        documentRef: { rootId: string; path: string };
        documentHash: string;
      };
      const exact = "此文档用于验证正文渲染和侧栏悬停提示。";
      const created = await page.request.post(`${baseURL}/api/annotations`, {
        headers: { Origin: baseURL },
        data: {
          documentRef,
          documentHash,
          selector: {
            quote: { exact, prefix: "", suffix: "" },
            position: { start: 0, end: exact.length },
            version: 1,
          },
          comment: "悬停窗口测试",
        },
      });
      expect(created.status()).toBe(201);
      const { id } = (await created.json()) as { id: string };
      try {
        await page.goto(url);
        await expect(
          page.locator(`[data-annotation-id="${id}"]`),
        ).toBeVisible();
        const point = await page
          .locator("article p")
          .first()
          .evaluate((p) => {
            const range = document.createRange();
            range.selectNodeContents(p);
            const rect = range.getBoundingClientRect();
            return {
              x: rect.left + rect.width / 2,
              y: rect.top + rect.height / 2,
            };
          });
        await page.mouse.move(point.x, point.y);
        const popup = page.getByRole("region", { name: "标注窗口" });
        await expect(popup).toContainText("悬停窗口测试");
        await expect(
          popup.getByRole("button", { name: "固定悬浮框" }),
        ).toHaveAttribute("aria-pressed", "false");

        if (scenario === "toolbar") {
          await page.getByRole("button", { name: "收起标注面板" }).hover();
          await expect(popup).toBeHidden();
        } else if (scenario === "popup") {
          await page.clock.install();
          await popup.locator(".annotation-comment-box").hover();
          await page.clock.runFor(300);
          await expect(popup).toBeVisible();
        } else {
          await page.evaluate(() => {
            document.body.style.minHeight = "200vh";
            window.scrollBy({ top: 72, behavior: "instant" });
          });
          await expect(popup).toBeHidden();

          await page.evaluate(() =>
            window.scrollTo({ top: 0, behavior: "instant" }),
          );
          await page.mouse.move(point.x + 1, point.y);
          await expect(popup).toBeVisible();
          const pin = popup.getByRole("button", { name: "固定悬浮框" });
          await pin.click();
          await expect(pin).toHaveAttribute("aria-pressed", "true");
          await page.mouse.move(point.x, point.y);
          await page.evaluate(() =>
            window.scrollBy({ top: 72, behavior: "instant" }),
          );
          await expect(popup).toBeVisible();
        }
      } finally {
        const deleted = await page.request.delete(
          `${baseURL}/api/annotations/${id}`,
          { headers: { Origin: baseURL } },
        );
        expect(deleted.ok()).toBe(true);
      }
    });
  }

  test("keeps annotations on the same cells across sorting and reload", async ({
    page,
  }) => {
    await login(page, "alice", "password-1");
    await page.goto(`${baseURL}/doc/table-layout.md`);
    const rows = page.locator("article table:not([class]) tbody tr");
    const keys = rows.locator("td:first-child");
    const sort = page.getByRole("button", { name: /^字段：/ });
    const toolbar = page.getByRole("toolbar", { name: "标注选中文本" });
    const composer = page.getByRole("region", { name: "新建标注" });
    const cellIn = (row: string) =>
      rows
        .filter({ has: page.getByRole("cell", { name: row, exact: true }) })
        .locator("td:nth-child(2)");
    const beginAnnotation = async (
      row: string,
      color: string,
      comment: string,
    ) => {
      await expect(async () => {
        await cellIn(row).evaluate((cell) => {
          const range = document.createRange();
          range.selectNodeContents(cell.firstChild ?? cell);
          const selection = window.getSelection();
          selection?.removeAllRanges();
          selection?.addRange(range);
          document.dispatchEvent(new Event("selectionchange"));
        });
        await toolbar.waitFor({ timeout: 1_000 });
      }).toPass({ timeout: 12_000 });
      await toolbar.getByRole("button", { name: "标注" }).click();
      await composer.getByRole("button", { name: color }).click();
      await composer.getByPlaceholder("添加评论…").fill(comment);
    };
    const save = async () => {
      await composer.getByRole("button", { name: "保存" }).click();
      await expect(composer).toBeHidden();
    };
    const highlighted = (groups: string[]) =>
      page.evaluate(
        (groups) =>
          groups.flatMap((group) =>
            Array.from(CSS.highlights.get(group) ?? [], (range) => ({
              row: range.startContainer.parentElement?.closest("tr")?.cells[0]
                ?.textContent,
              text: range.toString(),
            })),
          ),
        groups,
      );
    const red = ["m2h-annotations-red", "m2h-annotations-red-active"];
    const purple = ["m2h-annotations-purple", "m2h-annotations-purple-active"];

    await expect(keys).toHaveText(["beta", "gamma", "alpha"]);
    await beginAnnotation("beta", "红色", "beta 的必填标注");
    await save();
    await expect
      .poll(() => highlighted(red))
      .toEqual([{ row: "beta", text: "是" }]);

    await sort.click();
    await expect(keys).toHaveText(["alpha", "beta", "gamma"]);
    await expect
      .poll(() => highlighted(red))
      .toEqual([{ row: "beta", text: "是" }]);
    const popup = page.getByRole("region", { name: "标注窗口" });
    const point = await cellIn("beta").evaluate((cell) => {
      const range = document.createRange();
      range.selectNodeContents(cell.firstChild ?? cell);
      const rect = range.getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    });
    await expect(async () => {
      await page.mouse.move(point.x + 1, point.y);
      await page.mouse.move(point.x, point.y);
      await expect(popup).toContainText("beta 的必填标注", { timeout: 500 });
    }).toPass({ timeout: 5_000 });

    await page.getByRole("button", { name: "打开标注面板" }).click();
    const panel = page.getByRole("complementary", { name: "标注面板" });
    await panel.getByRole("button", { name: "定位到正文" }).click();
    await expect
      .poll(() => highlighted(["m2h-annotations-red-active"]))
      .toEqual([{ row: "beta", text: "是" }]);

    await beginAnnotation("alpha", "紫色", "alpha 的必填标注");
    await sort.focus();
    await page.keyboard.press("Enter");
    await expect(keys).toHaveText(["gamma", "beta", "alpha"]);
    await expect
      .poll(() => highlighted(["m2h-annotation-draft-purple"]))
      .toEqual([{ row: "alpha", text: "是" }]);
    await save();
    await expect
      .poll(() => highlighted(purple))
      .toEqual([{ row: "alpha", text: "是" }]);
    await sort.click();
    await expect(keys).toHaveText(["beta", "gamma", "alpha"]);
    await expect
      .poll(() => highlighted(red))
      .toEqual([{ row: "beta", text: "是" }]);
    await expect
      .poll(() => highlighted(purple))
      .toEqual([{ row: "alpha", text: "是" }]);
    await page.reload();
    await expect(keys).toHaveText(["beta", "gamma", "alpha"]);
    await expect
      .poll(() => highlighted(red))
      .toEqual([{ row: "beta", text: "是" }]);
    await expect
      .poll(() => highlighted(purple))
      .toEqual([{ row: "alpha", text: "是" }]);
  });

  test("overlapping annotations offer the exact hits and independent actions", async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await page
      .context()
      .grantPermissions(["clipboard-read", "clipboard-write"], {
        origin: baseURL,
      });
    await login(page, "alice", "password-1");
    const documentResponse = await page.request.get(
      `${baseURL}/api/document?path=README.md`,
    );
    const identity = (await documentResponse.json()) as {
      documentRef: { rootId: string; path: string };
      documentHash: string;
    };
    const create = async (exact: string, comment: string, color: string) => {
      const response = await page.request.post(`${baseURL}/api/annotations`, {
        headers: { Origin: baseURL },
        data: {
          documentRef: identity.documentRef,
          documentHash: identity.documentHash,
          selector: {
            quote: { exact, prefix: "", suffix: "" },
            position: { start: 0, end: exact.length },
            version: 1,
          },
          comment,
          color,
        },
      });
      expect(response.status()).toBe(201);
      return (await response.json()) as { id: string; updatedAt: number };
    };
    const wide = await create(
      "此文档用于验证正文渲染",
      "较宽选区的标注",
      "blue",
    );
    const older = await create("验证正文", "同一选区的旧标注", "green");
    const newer = await create("验证正文", "同一选区的新标注", "red");

    await page.goto(`${baseURL}/doc/README.md`);
    await page.waitForSelector("article p");
    const paintedText = (name: string) =>
      page.evaluate(
        (name) => Array.from(CSS.highlights.get(name) ?? [], String),
        name,
      );
    await expect
      .poll(() => paintedText("m2h-annotations-red"))
      .toEqual(["验证正文"]);
    expect(await paintedText("m2h-annotations-green")).toEqual([]);
    expect(await paintedText("m2h-annotations")).toEqual([
      "此文档用于",
      "渲染",
    ]);
    const highlightOpacity = () =>
      page
        .locator("article p")
        .first()
        .evaluate((element) => {
          const context = document.createElement("canvas").getContext("2d");
          if (!context) throw new Error("missing canvas context");
          const names = [
            "m2h-annotations",
            "m2h-annotations-green",
            "m2h-annotations-amber",
            "m2h-annotations-red",
            "m2h-annotations-purple",
          ];
          return names.map((name) =>
            [name, `${name}-active`].map((group) => {
              context.clearRect(0, 0, 1, 1);
              context.fillStyle = getComputedStyle(
                element,
                `::highlight(${group})`,
              ).backgroundColor;
              context.fillRect(0, 0, 1, 1);
              const alpha = context.getImageData(0, 0, 1, 1).data[3];
              return Math.round((alpha / 255) * 100);
            }),
          );
        });
    expect(await highlightOpacity()).toEqual(
      Array.from({ length: 5 }, () => [19, 31]),
    );
    await page.getByRole("button", { name: "设置" }).click();
    await page.getByRole("menuitem", { name: "页面主题" }).hover();
    await page.getByRole("menuitemradio", { name: "深色主题" }).click();
    await expect
      .poll(highlightOpacity)
      .toEqual(Array.from({ length: 5 }, () => [39, 47]));
    await page.getByRole("button", { name: "设置" }).click();
    await page.getByRole("menuitem", { name: "页面主题" }).hover();
    await page.getByRole("menuitemradio", { name: "浅色主题" }).click();
    const pointAt = (offset: number) =>
      page.evaluate((offset) => {
        const text = document.querySelector("article p")?.firstChild;
        if (!text) throw new Error("missing annotated text");
        const range = document.createRange();
        range.setStart(text, offset);
        range.setEnd(text, offset + 1);
        const rect = range.getBoundingClientRect();
        return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
      }, offset);
    const wideOnly = await pointAt(1);
    const overlap = await pointAt(6);
    const card = page.getByRole("region", { name: "标注窗口" });
    const list = card.getByRole("list", { name: "重叠标注" });
    const comment = card.locator(".annotation-comment-box");

    await page.evaluate(() => {
      const getClientRects = Range.prototype.getClientRects;
      Range.prototype.getClientRects = function () {
        const body = this.startContainer.parentElement?.closest("article");
        if (body && String(this) === "验证正文") {
          body.dataset.readUnrelatedAnnotationRect = "true";
        }
        return getClientRects.call(this);
      };
    });
    await expect(async () => {
      await page.mouse.move(wideOnly.x + 1, wideOnly.y);
      await page.mouse.move(wideOnly.x, wideOnly.y);
      await expect(comment).toHaveText("较宽选区的标注", { timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await expect(list).toBeHidden();
    await expect(
      page.locator("article[data-read-unrelated-annotation-rect]"),
    ).toHaveCount(0);
    await expect(card.getByText("alice", { exact: true })).toBeVisible();
    await expect(card.locator("time")).toHaveAttribute(
      "datetime",
      new Date(wide.updatedAt).toISOString(),
    );

    const wideCard = card.filter({
      has: page
        .locator(".annotation-comment-box")
        .filter({ hasText: "较宽选区的标注" }),
    });
    await wideCard.getByRole("button", { name: "固定悬浮框" }).click();
    await dragAnnotationHandle(
      page,
      wideCard.getByRole("button", { name: "移动标注窗口" }),
      -180,
      220,
    );
    await page.mouse.move(overlap.x, overlap.y);
    const overlapCard = card.filter({
      has: page.getByRole("list", { name: "重叠标注" }),
    });
    await expect(overlapCard.getByText("3 条标注")).toBeVisible();
    await expect(wideCard).toBeVisible();
    await page.mouse.click(overlap.x, overlap.y);
    await expect(
      overlapCard.getByRole("button", { name: "固定悬浮框" }),
    ).toHaveAttribute("aria-pressed", "true");
    await wideCard.getByRole("button", { name: "关闭标注窗口" }).click();
    await expect(card).toHaveCount(1);
    await page.mouse.move(8, 8);
    await expect(list.getByRole("button")).toHaveText([
      /同一选区的新标注/,
      /同一选区的旧标注/,
      /较宽选区的标注/,
    ]);

    await list.getByRole("button", { name: /同一选区的新标注/ }).click();
    await expect(comment).toHaveText("同一选区的新标注");
    await expect(card.locator("time")).toHaveAttribute(
      "datetime",
      new Date(newer.updatedAt).toISOString(),
    );
    const copy = card.getByRole("button", { name: "复制标注（JSON）" });
    await copy.click();
    await expect(copy.locator(".lucide-check")).toBeVisible();
    const copied = JSON.parse(
      await page.evaluate(() => navigator.clipboard.readText()),
    );
    expect(copied.annotations).toEqual([
      expect.objectContaining({
        id: newer.id,
        comment: "同一选区的新标注",
        color: "red",
      }),
    ]);

    await page.getByRole("button", { name: "打开标注面板" }).click();
    const sidebar = page.getByRole("complementary", { name: "标注面板" });
    const sidebarTime = sidebar.locator(
      `[data-annotation-id="${newer.id}"] time`,
    );
    await expect(sidebarTime).toHaveAttribute(
      "datetime",
      new Date(newer.updatedAt).toISOString(),
    );

    await card.getByRole("button", { name: "编辑评论", exact: true }).click();
    await card.getByPlaceholder("添加评论…").fill("更新后的新标注");
    // The exported timestamps have whole-second precision.
    await expect
      .poll(() => Math.floor(Date.now() / 1000))
      .toBeGreaterThan(Math.floor(newer.updatedAt / 1000));
    const updateResponse = page.waitForResponse(
      (response) =>
        response.url() === `${baseURL}/api/annotations/${newer.id}/comment` &&
        response.request().method() === "PATCH",
    );
    await card.getByRole("button", { name: "保存" }).click();
    const { updatedAt } = (await (await updateResponse).json()) as {
      updatedAt: number;
    };
    expect(updatedAt).toBeGreaterThan(newer.updatedAt);
    const updatedTime = new Date(updatedAt).toISOString();
    await expect(comment).toHaveText("更新后的新标注");
    await expect(card.locator("time")).toHaveAttribute("datetime", updatedTime);
    await expect(sidebarTime).toHaveAttribute("datetime", updatedTime);
    await expect(card).not.toContainText("更新于");
    await expect(sidebar).not.toContainText("更新于");
    await copy.click();
    await expect
      .poll(async () => {
        const clipboard = await page.evaluate(() =>
          navigator.clipboard.readText(),
        );
        const result = JSON.parse(clipboard) as {
          annotations: Array<{ updatedAt: string }>;
        };
        return Date.parse(result.annotations[0].updatedAt);
      })
      .toBe(Math.floor(updatedAt / 1000) * 1000);
    await card.getByRole("button", { name: "返回标注列表" }).click();
    await expect(
      list.getByRole("button", { name: /更新后的新标注/ }).locator("time"),
    ).toHaveAttribute("datetime", updatedTime);
    await list.getByRole("button", { name: /同一选区的旧标注/ }).click();
    await card.getByRole("button", { name: "删除标注", exact: true }).click();
    await expect(list.getByRole("button")).toHaveText([
      /更新后的新标注/,
      /较宽选区的标注/,
    ]);

    const remaining = await page.request.get(
      `${baseURL}/api/annotations?path=README.md`,
    );
    const { annotations: entries } = (await remaining.json()) as {
      annotations: Array<{ id: string }>;
    };
    expect(entries.map(({ id }) => id)).toEqual([wide.id, newer.id]);
    expect(entries.map(({ id }) => id)).not.toContain(older.id);
  });
});

test("Agent sharing keeps annotations opt-in and scoped to the chosen document", async ({
  page,
}) => {
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"], {
    origin: baseURL,
  });
  await login(page, "alice", "password-1");
  const path = "search-demo.md";
  const { documentRef, documentHash } = await (
    await page.request.get(`${baseURL}/api/document?path=${path}`)
  ).json();
  const exact = "unique-backend-token";
  const note = "请说明搜索范围";
  const created = await page.request.post(`${baseURL}/api/annotations`, {
    headers: { Origin: baseURL },
    data: {
      documentRef,
      documentHash,
      selector: {
        quote: { exact, prefix: "", suffix: "" },
        position: { start: 0, end: exact.length },
        version: 1,
      },
      comment: note,
    },
  });
  expect(created.status()).toBe(201);
  const id = (await created.json()).id;
  const grants: string[] = [];
  page.on("request", (request) => {
    if (/\/api\/(tokens|shares)/.test(request.url()))
      grants.push(request.url());
  });
  const menuItem = page.getByRole("menuitem", { name: "分享给 Agent" });
  const dialog = page.getByRole("dialog", { name: "分享给 Agent" });
  const prompt = dialog.getByLabel("Agent 指令");
  const checkbox = dialog.getByRole("checkbox");
  const copy = dialog.getByRole("button", { name: "复制指令" });
  const size = () =>
    dialog.evaluate((el: HTMLElement) => [el.offsetWidth, el.offsetHeight]);
  try {
    await page.goto(`${baseURL}/doc/${path}`);
    await page.getByRole("button", { name: "分享文档" }).click();
    await menuItem.click();
    await expect(checkbox).toBeEnabled();
    await expect(checkbox).not.toBeChecked();
    const plain = await prompt.inputValue();
    expect(plain).toContain(
      `m2h remote add wiki '${baseURL}' --token-env M2H_WIKI_TOKEN`,
    );
    expect(plain).toContain("m2h kb read --remote wiki 'search-demo.md'");
    expect(plain).not.toMatch(/Bearer|unique-backend-token|请说明搜索范围/);
    await copy.click();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      plain,
    );

    await page.goto(`${baseURL}/doc/images.md`);
    const gate = Promise.withResolvers<void>();
    let requests = 0;
    await page.route(
      "**/api/annotations?path=search-demo.md",
      async (route) => {
        requests++;
        if (requests === 1) {
          await route.fulfill({ status: 500 });
        } else {
          await gate.promise;
          await route.continue();
        }
      },
    );
    await page
      .locator(".document-tree-file")
      .filter({ hasText: path })
      .click({ button: "right" });
    await menuItem.click();
    await expect(prompt).toHaveValue(plain);
    expect(requests).toBe(0);
    const initial = await size();
    await checkbox.click();
    await expect(dialog.getByRole("alert")).toBeVisible();
    expect(await size()).toEqual(initial);
    await checkbox.click();
    await expect(copy).toBeDisabled();
    expect(await size()).toEqual(initial);
    gate.resolve();
    await expect(prompt).toHaveValue(/请说明搜索范围/);
    expect(await size()).toEqual(initial);
    await copy.click();
    const annotated = await page.evaluate(() => navigator.clipboard.readText());
    expect(annotated).toContain(plain);
    expect(annotated).toContain(exact);
    expect(annotated).not.toContain("Bearer");
    await expect(page).toHaveURL(`${baseURL}/doc/images.md`);
    // If both clipboard paths fail, the preview itself must be ready for
    // keyboard copying without another click or a nested dialog.
    await page.evaluate(() => {
      Object.defineProperty(navigator, "clipboard", { value: undefined });
      document.execCommand = () => false;
    });
    await page.getByRole("button", { name: "分享文档" }).click();
    await menuItem.click();
    await copy.click();
    await expect(dialog.getByRole("alert")).toBeVisible();
    await expect(prompt).toBeFocused();
    expect(
      await prompt.evaluate(
        (el: HTMLTextAreaElement) =>
          el.selectionStart === 0 && el.selectionEnd === el.value.length,
      ),
    ).toBe(true);
    await page.keyboard.press("Escape");
    expect(grants).toEqual([]);
  } finally {
    await page.request.delete(`${baseURL}/api/annotations/${id}`, {
      headers: { Origin: baseURL },
    });
  }
});

test("public document sharing opens in an anonymous browser and revokes the link", async ({
  page,
  browser,
}) => {
  await login(page, "alice", "password-1");
  await page.goto(`${baseURL}/doc/image-lightbox.md`);
  const checkExisting = async () => {
    const gate = Promise.withResolvers<void>();
    await page.route(
      "**/api/shares*",
      async (route) => {
        await gate.promise;
        await route.continue();
      },
      { times: 1 },
    );
    await page.getByRole("button", { name: "分享文档", exact: true }).click();
    await page.getByRole("menuitem", { name: "公开分享文档" }).click();
    await expect(create.getByRole("status")).toHaveText("正在检查已有分享");
    const size = await dialogSize(create);
    const shell = await create.elementHandle();
    gate.resolve();
    return { size, shell };
  };
  const dialogSize = (dialog: Locator) =>
    dialog.evaluate((el: HTMLElement) => [el.offsetWidth, el.offsetHeight]);
  const create = page.getByRole("dialog", { name: "确认分享文档？" });
  const initial = await checkExisting();
  await expect(create).toHaveCSS("width", "576px");
  const duration = create.getByLabel("分享有效期", { exact: true });
  const createLink = create.getByRole("button", { name: "分享", exact: true });
  await expect(duration).toHaveValue("30m");
  const hint = create.getByText(
    "有效期内，持链接者可下载原文，含 Frontmatter 和注释。",
    {
      exact: true,
    },
  );
  await expect(hint).toBeVisible();
  await createLink.click({ trial: true });
  expect(await dialogSize(create)).toEqual(initial.size);
  const path = create.getByText("image-lightbox.md", { exact: true });
  await expect(path).toBeVisible();
  await expect(path).toHaveCSS("font-family", /monospace/);
  const alignment = await duration.evaluate((select) => {
    const card = select.closest("dl");
    const title = card?.querySelector("dd");
    const pathValue = card?.querySelector("code");
    if (!card || !title || !pathValue) throw new Error("Missing share details");
    return {
      heights: Array.from(
        card.children,
        (row) => row.getBoundingClientRect().height,
      ),
      leftEdges: [title, pathValue, select].map((field) => {
        const style = getComputedStyle(field);
        return (
          field.getBoundingClientRect().left +
          Number.parseFloat(style.borderLeftWidth) +
          Number.parseFloat(style.paddingLeft)
        );
      }),
    };
  });
  expect(alignment.heights).toHaveLength(3);
  expect(
    Math.max(...alignment.heights) - Math.min(...alignment.heights),
  ).toBeLessThan(0.5);
  expect(
    Math.max(...alignment.leftEdges) - Math.min(...alignment.leftEdges),
  ).toBeLessThan(0.5);
  const pathBox = await path.boundingBox();
  const durationBox = await duration.boundingBox();
  const arrowBox = await duration
    .locator("xpath=..")
    .locator("svg")
    .boundingBox();
  const cancelBox = await create
    .getByRole("button", { name: "取消" })
    .boundingBox();
  const buttonBox = await createLink.boundingBox();
  if (!pathBox || !durationBox || !arrowBox || !cancelBox || !buttonBox) {
    throw new Error("Missing share creation controls");
  }
  expect(pathBox.x).toBeCloseTo(durationBox.x, 0);
  expect(arrowBox.x + arrowBox.width).toBeLessThan(
    durationBox.x + durationBox.width,
  );
  expect(arrowBox.x).toBeGreaterThan(durationBox.x);
  expect(cancelBox.x + cancelBox.width).toBeLessThan(buttonBox.x);
  expect(buttonBox.y).toBeGreaterThanOrEqual(
    durationBox.y + durationBox.height,
  );
  await createLink.click();
  const shared = page.getByRole("dialog", { name: "已分享文档" });
  await expect(shared).toHaveCSS("width", "576px");
  expect(await dialogSize(shared)).toEqual(initial.size);
  expect(
    await shared.evaluate((el, original) => el === original, initial.shell),
  ).toBe(true);
  const shareLink = await shared
    .getByRole("textbox", { name: "公开链接" })
    .inputValue();
  expect(new URL(shareLink).pathname).toMatch(/^\/share\/[A-Za-z0-9_-]{43}$/);
  await expect(
    shared.getByRole("link", { name: "打开", exact: true }),
  ).toHaveAttribute("href", shareLink);

  const anonymous = await browser.newContext();
  try {
    const reader = await anonymous.newPage();
    const requests: string[] = [];
    reader.on("request", (request) =>
      requests.push(new URL(request.url()).pathname),
    );
    await reader.goto(shareLink);
    await expect(
      reader.getByRole("heading", { name: "图片 Lightbox 回归文档" }),
    ).toBeVisible();
    await expect(
      reader.getByRole("navigation", { name: "文档目录" }),
    ).toBeVisible();
    const image = reader.getByRole("img", { name: "第一张图片" });
    await expect(image).toBeVisible();
    await expect
      .poll(() =>
        image.evaluate(
          (element) =>
            element instanceof HTMLImageElement && element.naturalWidth,
        ),
      )
      .toBeGreaterThan(0);
    expect(requests).toContain(
      `/api/public/shares/${new URL(shareLink).pathname.split("/").at(-1)}`,
    );
    expect(requests).not.toContain("/api/files");
    expect(requests).not.toContain("/api/auth/me");
    expect((await anonymous.request.get(`${baseURL}/api/files`)).status()).toBe(
      401,
    );

    const menu = reader.getByRole("button", { name: "分享文档" });
    await menu.click();
    await expect(reader.getByRole("menuitem")).toHaveText([
      "打印 / 另存为 PDF",
      "复制 Markdown 原文",
      "下载 Markdown 文件",
    ]);
    const raw = readFileSync(
      join(import.meta.dirname, "docs/image-lightbox.md"),
    );
    await anonymous.grantPermissions(["clipboard-read", "clipboard-write"], {
      origin: baseURL,
    });
    await reader.getByRole("menuitem", { name: "复制 Markdown 原文" }).click();
    await expect(reader.getByText("已复制 Markdown 原文")).toBeVisible();
    expect(await reader.evaluate(() => navigator.clipboard.readText())).toBe(
      raw.toString("utf8"),
    );
    await menu.click();
    const pendingDownload = reader.waitForEvent("download");
    await reader.getByRole("menuitem", { name: "下载 Markdown 文件" }).click();
    const download = await pendingDownload;
    expect(download.suggestedFilename()).toBe("image-lightbox.md");
    expect(readFileSync(await download.path())).toEqual(raw);
    await menu.click();
    await reader.getByRole("menuitem", { name: "打印 / 另存为 PDF" }).click();
    const print = reader.getByRole("dialog", { name: "打印 / 另存为 PDF" });
    const popup = reader.waitForEvent("popup");
    await print.getByRole("button", { name: "打开打印预览" }).click();
    const preview = await popup;
    await expect(
      preview.getByRole("heading", { name: "图片 Lightbox 回归文档" }),
    ).toBeVisible();
    await expect(print).toBeHidden();
    await preview.close();
    expect(
      requests.some(
        (path) => path.startsWith("/raw/") || path.startsWith("/api/shares"),
      ),
    ).toBe(false);

    await reader.setViewportSize({ width: 390, height: 844 });
    await reader.getByRole("button", { name: "打开文档目录" }).click();
    await expect(
      reader.getByRole("navigation", { name: "文档目录" }),
    ).toBeVisible();
    await reader.keyboard.press("Escape");
    await expect(
      reader.getByRole("navigation", { name: "文档目录" }),
    ).toBeHidden();

    await expect(shared.getByRole("button", { name: "关闭" })).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(shared).toBeHidden();
    await page.setViewportSize({ width: 390, height: 844 });
    const checking = await checkExisting();
    await expect(shared).toBeVisible();
    expect(await dialogSize(shared)).toEqual(checking.size);
    expect(
      await shared.evaluate((el, original) => el === original, checking.shell),
    ).toBe(true);
    expect(
      await shared.evaluate((el) => el.contains(document.activeElement)),
    ).toBe(true);
    await page.keyboard.press("Escape");
    await expect(shared).toBeHidden();
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("menuitem", { name: "管理面板" }).click();
    const management = page.getByRole("dialog", { name: "管理面板" });
    await management.getByRole("tab", { name: "分享管理" }).click();
    const settings = management.getByRole("tabpanel", { name: "分享管理" });
    const navigation = await management.getByRole("tablist").boundingBox();
    const content = await settings.boundingBox();
    expect(navigation).not.toBeNull();
    expect(content).not.toBeNull();
    if (navigation && content) {
      expect(content.x).toBeGreaterThanOrEqual(navigation.x + navigation.width);
    }
    await expect(
      settings.getByRole("columnheader", { name: "剩余有效期" }),
    ).toHaveCSS("text-align", "center");
    await expect(
      settings.getByRole("columnheader", { name: "操作" }),
    ).toHaveCSS("text-align", "center");
    await settings
      .getByRole("row", { name: /图片 Lightbox 回归文档/ })
      .getByRole("button", { name: "撤销分享链接" })
      .click();
    const confirmation = page.getByRole("dialog", { name: "撤销分享" });
    await expect(confirmation).toBeVisible();
    await confirmation.getByRole("button", { name: "确认撤销" }).click();
    const empty = settings.getByText("暂无有效分享", { exact: true });
    await expect(empty).toBeVisible();
    await expect(empty).toHaveCSS("text-align", "center");
    expect((await reader.reload())?.status()).toBe(404);
    await expect(reader.getByText("此分享链接不可用。")).toBeVisible();
  } finally {
    await anonymous.close();
  }
});

test("share menu copies and downloads the original Markdown", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"], {
    origin: baseURL,
  });
  await login(page, "alice", "password-1");
  await page.goto(`${baseURL}/doc/README.md`);
  const raw = await (await page.request.get(`${baseURL}/raw/README.md`)).body();
  const share = page.getByRole("button", { name: "分享文档" });

  await share.click();
  await page.getByRole("menuitem", { name: "复制 Markdown 原文" }).click();
  await expect(page.getByText("已复制 Markdown 原文")).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
    raw.toString("utf8"),
  );

  await share.click();
  const pending = page.waitForEvent("download");
  await page.getByRole("menuitem", { name: "下载 Markdown 文件" }).click();
  const download = await pending;
  expect(download.suggestedFilename()).toBe("README.md");
  expect(readFileSync(await download.path())).toEqual(raw);
});

test("print dialog keeps its size while the preparation status clears", async ({
  page,
}) => {
  await login(page, "alice", "password-1");
  await page.goto(`${baseURL}/doc/README.md`);
  // Hold the article's only image back so the preparation status stays
  // visible long enough to measure the dialog in both states.
  let releaseImage!: () => void;
  const held = new Promise<void>((resolve) => {
    releaseImage = resolve;
  });
  await page.route("**/api/document?path=README.md", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        html: `<h1>Size check</h1><table><tr>${"<td>cell</td>".repeat(8)}</tr></table><figure><img src="/assets/images/portrait.png" alt="Held image"><figcaption>Held image</figcaption></figure>`,
      },
    });
  });
  await page.route("**/assets/images/portrait.png", async (route) => {
    await held;
    await route.continue();
  });
  await page.reload();
  await page.getByRole("button", { name: "分享文档" }).click();
  await page.getByRole("menuitem", { name: "打印 / 另存为 PDF" }).click();
  const dialog = page.getByRole("dialog", { name: "打印 / 另存为 PDF" });
  await expect(dialog.getByRole("status")).toHaveText("正在准备打印内容…");
  const whilePreparing = await dialog.evaluate((el: HTMLElement) => [
    el.offsetWidth,
    el.offsetHeight,
  ]);
  releaseImage();
  await expect(dialog.getByRole("status")).toHaveText("");
  await expect(dialog.getByLabel("宽表格横向打印")).toBeVisible();
  expect(
    await dialog.evaluate((el: HTMLElement) => [
      el.offsetWidth,
      el.offsetHeight,
    ]),
  ).toEqual(whilePreparing);
});

test("client printing uses a light document without reader controls", async ({
  browserName,
  page,
}, testInfo) => {
  await login(page, "alice", "password-1");
  await page.goto(`${baseURL}/doc/README.md`);
  await page.route("**/api/document?path=README.md", async (route) => {
    const response = await route.fetch();
    const steps = Array.from(
      { length: 16 },
      (_, index) => `N${index}[Step ${index + 1}]`,
    );
    const diagram = [
      "flowchart TD",
      ["A[Print diagram start]", ...steps, "Z[Print diagram end]"].join(
        " --> ",
      ),
    ].join("\n");
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        html: `<h1>Print verification</h1>
          <p>${"First page content. ".repeat(270)}</p>
          <figure><img loading="lazy" src="/assets/images/portrait.png" alt="Tall visual"><figcaption>Tall visual caption</figcaption></figure>
          <div class="m2h-tabbed-set"><div class="m2h-tabbed-content"><section class="m2h-tabbed-panel"><p>Print every tab</p></section></div></div>
          <p>Rendered formula $x^2$</p>
          <pre><code class="language-mermaid">${diagram}</code></pre>
          <pre><code>${"Code block line\n".repeat(42)}Complete code block</code></pre>
          <p>Last page content.</p>`,
        title: "Print verification",
        frontmatter: { entries: [{ key: "author", value: "PDF metadata" }] },
      },
    });
  });
  await page.reload();
  await page.getByRole("button", { name: "分享文档" }).click();
  await page.getByRole("menuitem", { name: "打印 / 另存为 PDF" }).click();
  const dialog = page.getByRole("dialog", { name: "打印 / 另存为 PDF" });
  await expect(
    dialog.getByRole("checkbox", { name: "隐藏 Frontmatter" }),
  ).toBeChecked();
  await expect(
    dialog.getByRole("checkbox", { name: "显示页码" }),
  ).toBeChecked();
  await dialog.getByRole("checkbox", { name: "隐藏 Frontmatter" }).uncheck();
  const pending = page.waitForEvent("popup");
  await dialog.getByRole("button", { name: "打开打印预览" }).click();
  const printable = await pending;

  await expect(
    printable.getByRole("heading", { name: "Print verification" }),
  ).toHaveCount(1);
  await expect(printable.getByText("PDF metadata")).toBeVisible();
  await expect(printable.getByText("Print every tab")).toBeVisible();
  await expect(printable.locator(".katex")).toHaveCount(1);
  const diagram = printable.locator(".mermaid > svg");
  await expect(diagram).toBeVisible();
  await expect
    .poll(() =>
      diagram.evaluate((svg: SVGSVGElement) => ({
        tallerThanPage: svg.viewBox.baseVal.height > 1000,
        fitsPage: svg.getBoundingClientRect().height < 950,
      })),
    )
    .toEqual({ tallerThanPage: true, fitsPage: true });
  await expect(
    printable.getByText("Complete code block", { exact: false }),
  ).toBeVisible();
  await expect(
    printable.locator(
      ".reader-toolbar, .reader-navigation, .m2h-lightbox-trigger, aside",
    ),
  ).toHaveCount(0);
  await expect(printable.locator("html")).toHaveClass(
    "m2h-mode-light m2h-print",
  );
  // The reading stylesheet keeps code blocks as no-wrap scrollports; under
  // print media the dedicated page must win that cascade so long lines wrap
  // instead of being truncated at the sheet edge.
  await printable.emulateMedia({ media: "print" });
  expect(
    await printable.evaluate(() => {
      const pre = document.querySelector(".markdown-body pre");
      const code = pre?.querySelector("code");
      const table = document.querySelector<HTMLTableElement>(
        ".markdown-body table",
      );
      const cell = table?.querySelector("td");
      return {
        preOverflow: pre ? getComputedStyle(pre).overflow : "",
        codeWhitespace: code ? getComputedStyle(code).whiteSpace : "",
        codeOverflowWrap: code ? getComputedStyle(code).overflowWrap : "",
        tableDisplay: table ? getComputedStyle(table).display : "",
        tableOverflow: table ? getComputedStyle(table).overflow : "",
        // The frontmatter table keeps its own pre-wrap cells: the wrap rules
        // target content tables only.
        frontmatterCell: table?.classList.contains("m2h-print-frontmatter")
          ? getComputedStyle(cell ?? table).whiteSpace
          : "",
      };
    }),
  ).toEqual({
    preOverflow: "visible",
    codeWhitespace: "pre-wrap",
    codeOverflowWrap: "anywhere",
    tableDisplay: "table",
    tableOverflow: "visible",
    frontmatterCell: "pre-wrap",
  });
  await printable.emulateMedia({ media: null });
  const imageHeight = await printable
    .getByAltText("Tall visual")
    .evaluate(async (image: HTMLImageElement) => {
      await image.decode();
      await document.fonts.ready;
      return image.getBoundingClientRect().height;
    });
  expect(imageHeight).toBeGreaterThan(0);
  expect(imageHeight).toBeLessThan(900);
  await expect(dialog).not.toBeVisible();
  if (browserName === "chromium") {
    await printable.pdf({
      path: testInfo.outputPath("printed.pdf"),
      preferCSSPageSize: true,
    });
  }
  await printable.close();
});

// The computed-style guards above prove the print cascade wins; this test
// goes one step further and asserts the rendered PDF itself: the sheet
// actually carries the tail of a wrapped code line and every column of a
// wide table, which is the content the reading layout used to truncate.
test("printed PDF preserves long code lines and wide table columns", async ({
  page,
}, testInfo) => {
  await login(page, "alice", "password-1");
  await page.goto(`${baseURL}/doc/README.md`);
  const columns = Array.from({ length: 12 }, (_, index) => index);
  const longLine = `${"m2h".repeat(80)}CODE_LINE_END_MARKER`;
  await page.route("**/api/document?path=README.md", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        html: `<h1>PDF integrity</h1>
          <pre><code>${longLine}</code></pre>
          <table>
            <thead><tr>${columns.map((index) => `<th>Head ${index}</th>`).join("")}</tr></thead>
            <tbody><tr>${columns
              .map((index) =>
                index === 11
                  ? "<td>TABLE_LAST_COLUMN_MARKER</td>"
                  : `<td>value ${index}</td>`,
              )
              .join("")}</tr></tbody>
          </table>
          <p>Body after table.</p>`,
        title: "PDF integrity",
      },
    });
  });
  await page.reload();
  await page.getByRole("button", { name: "分享文档" }).click();
  await page.getByRole("menuitem", { name: "打印 / 另存为 PDF" }).click();
  const dialog = page.getByRole("dialog", { name: "打印 / 另存为 PDF" });
  const landscape = dialog.getByRole("checkbox", { name: "宽表格横向打印" });
  // The 12-column table is detected as wide and offered landscape paper.
  await expect(landscape).toBeVisible();
  await landscape.check();
  const pending = page.waitForEvent("popup");
  await dialog.getByRole("button", { name: "打开打印预览" }).click();
  const printable = await pending;
  await expect(
    printable.getByRole("heading", { name: "PDF integrity" }),
  ).toHaveCount(1);

  const pdf = await printable.pdf({
    path: testInfo.outputPath("printed-wide.pdf"),
    preferCSSPageSize: true,
  });
  // Wrapping breaks the markers at arbitrary points, so compare against the
  // whitespace-stripped text; Chromium encodes the stream, but /MediaBox is
  // plain text in the page tree dictionaries.
  const { text } = await extractText(new Uint8Array(pdf), {
    mergePages: true,
  });
  const squashed = text.replace(/\s+/g, "");
  expect(squashed).toContain("CODE_LINE_END_MARKER");
  expect(squashed).toContain("TABLE_LAST_COLUMN_MARKER");
  expect(text).toContain("Body after table.");
  const box = mediaBoxSize(pdf);
  expect(box.width).toBeGreaterThan(800); // A4 landscape ≈ 841.89pt wide
  expect(box.height).toBeLessThan(700); // ...and ≈ 595.28pt tall
  await printable.close();
});

function mediaBoxSize(pdf: Buffer): { width: number; height: number } {
  const match =
    /\/MediaBox\s*\[\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/.exec(
      pdf.toString("latin1"),
    );
  if (!match) throw new Error("PDF MediaBox not found");
  return {
    width: Number(match[3]) - Number(match[1]),
    height: Number(match[4]) - Number(match[2]),
  };
}
