import { execFileSync } from "node:child_process";
import { copyFileSync } from "node:fs";
import { pathToFileURL } from "node:url";
import { expect, test } from "@playwright/test";

for (const mode of ["reader", "export"]) {
  test(`${mode} previews footnotes and preserves round-trip navigation`, async ({
    page,
  }, info) => {
    if (mode === "reader") {
      await page.goto("/doc/footnotes.md");
    } else {
      const input = info.outputPath("notes.md");
      copyFileSync("e2e/docs/footnotes.md", input);
      execFileSync("../build/e2e/m2h", ["export", input, "-o", "notes.html"]);
      await page.goto(pathToFileURL(info.outputPath("notes.html")).href);
    }

    const refs = page.locator("a.footnote-ref");
    const tip = page.locator(".m2h-footnote-tooltip");
    await refs.last().hover();
    await expect(tip).toHaveText("步道经过石桥和 A 站。");
    await page.mouse.move(0, 0);
    await expect(tip).toHaveCount(0);

    await page.setViewportSize({ width: 320, height: 640 });
    await page.emulateMedia({ colorScheme: "dark" });
    const ref = refs.nth(1);
    await ref.hover();
    await expect(tip).toHaveCSS("background-color", "rgb(250, 250, 250)");
    await expect(tip).toBeInViewport({ ratio: 1 });
    await expect(tip).toContainText("绕行。");
    await expect(tip).not.toContainText("↩");
    const content = tip.locator("div");
    await expect(content).toHaveCSS("height", "66px");
    expect(
      await content.evaluate((el) => el.scrollHeight > el.clientHeight),
    ).toBe(true);
    await ref.click();
    await expect(tip).toHaveCount(0);
    const note = page.locator('.footnotes li[id="fn:2"]');
    await expect(note).toBeInViewport();
    await note.locator(".footnote-backref").click();
    await expect(ref).toBeInViewport();
  });
}

test.describe("touch navigation", () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test("tapping a reference goes straight to the note", async ({ page }) => {
    await page.goto("/doc/footnotes.md");
    await page.locator("a.footnote-ref").first().tap();
    await expect(page.locator(".footnotes li").first()).toBeInViewport();
    await expect(page.locator(".m2h-footnote-tooltip")).toHaveCount(0);
  });
});
