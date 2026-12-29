import { expect, test } from "@playwright/test";

test("timeline keeps its progress line and stacks dates in narrow prose", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/doc/timeline.md?mode=auto");
  const list = page.locator(".markdown-body .m2h-timeline");
  const current = list.locator(".m2h-timeline-active");
  const date = current.locator(".m2h-timeline-date");
  const title = current.locator(".m2h-timeline-title");
  await expect(list.getByRole("listitem")).toHaveCount(5);
  await expect(current.getByText("进行中")).toBeVisible();
  await expect(current.getByRole("link")).toHaveAttribute(
    "href",
    "/doc/table-layout.md",
  );
  await expect(current.locator("p")).toHaveCount(2);
  const lines = await list
    .locator(".m2h-timeline-track")
    .evaluateAll((tracks) =>
      tracks.map((track) => {
        const line = getComputedStyle(track, "::before");
        if (line.content === "none") return "none";
        return line.backgroundImage === "none" ? "solid" : "dashed";
      }),
    );
  expect(lines).toEqual(["solid", "solid", "dashed", "dashed", "none"]);
  const top = (element: HTMLElement | SVGElement) =>
    element.getBoundingClientRect().top;
  expect(await date.evaluate(top)).toBe(await title.evaluate(top));
  const light = await date.evaluate((node) => getComputedStyle(node).color);
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(date).not.toHaveCSS("color", light);

  // Sidebars can narrow the document without changing the viewport.
  await list.evaluate((node) => {
    node.style.width = "320px";
  });
  expect(await date.evaluate(top)).toBeLessThan(await title.evaluate(top));
  expect(await list.evaluate((node) => node.scrollWidth)).toBe(320);
});
