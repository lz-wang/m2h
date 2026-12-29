import { expect, test } from "@playwright/test";

test("definition terms lead to the formatted heading and badges sort by label", async ({
  page,
}) => {
  await page.goto("/doc/README.md");
  await expect(page.locator(".reader-toolbar")).toBeVisible();
  await page.keyboard.press("Control+k");
  await page
    .getByRole("searchbox", { name: "全文搜索" })
    .fill("ExampleMetricTerm");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "扩展语法回归，markup.md" })
    .click();

  const body = page.locator(".markdown-body");
  await expect(body.locator("dt")).toHaveText("ExampleMetricTerm");
  await expect(body.locator("dd sup")).toHaveText("16");
  const heading = body.locator("h2");
  await expect(heading).toBeInViewport();
  await expect
    .poll(() => decodeURIComponent(new URL(page.url()).hash))
    .toBe("#" + (await heading.getAttribute("id")));
  const toc = page.getByRole("navigation", { name: "文档目录" });
  await expect(
    toc.getByText("Ctrl+K 配置 待核对", { exact: true }),
  ).toBeVisible();
  const badge = heading.locator(".m2h-badge");
  await expect(badge).toHaveText("待核对");
  await page.emulateMedia({ colorScheme: "light" });
  await expect(badge).toHaveCSS("color", "rgb(145, 59, 0)");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(badge).toHaveCSS("color", "rgb(255, 183, 124)");

  const cells = body.locator("tbody tr td:first-child");
  await expect(cells).toHaveText(["P2", "P1"]);
  await body.locator("th").first().getByRole("button").click();
  await expect(cells).toHaveText(["P1", "P2"]);
});
