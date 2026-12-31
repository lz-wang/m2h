import { expect, test } from "@playwright/test";

// Real-browser regressions for enhanced code blocks: the collapse fold, the
// line-number gutter, and the frame-pinned copy control. The fold is pure CSS
// layout (max-height in lh units + overflow clipping) and the toggle flips
// data attributes the stylesheet keys on; the gutter and copy control must
// hold their viewport positions while the source scrolls sideways — jsdom
// computes no geometry, so all of it can only be locked down with a genuine
// layout engine.

// Wait until the document body has painted, so geometry assertions never race
// the client-rendered article (same helper contract as layout.spec.ts). The
// fixture holds a Mermaid diagram, so also wait for its source block to be
// replaced: pre-counting assertions must not observe the transient <pre>.
async function waitForBody(
  page: import("@playwright/test").Page,
  path: string,
) {
  await page.goto(path);
  await page.waitForFunction(
    () =>
      document.querySelector(".markdown-body p, .markdown-body h2") !== null &&
      document.querySelector("pre > code.language-mermaid") === null,
  );
}

test("collapses overlong code blocks behind an expand toggle", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  // The fixture holds five blocks: 3 lines, exactly 25, exactly 26, 120 lines
  // (with one very long line for the horizontal-scroll assertion), and a
  // 3-line but overwide block at the end.
  await waitForBody(page, "/doc/long-code.md");

  // Only the >25-line blocks get a wrapper, both collapsed by default; the
  // short, exactly-25-line, and short-but-wide blocks stay bare <pre>.
  const blocks = await page.evaluate(() =>
    Array.from(document.querySelectorAll<HTMLElement>(".m2h-code-block")).map(
      (wrapper) => ({
        lineCount: wrapper.dataset.lineCount,
        collapsed: wrapper.dataset.collapsed,
      }),
    ),
  );
  expect(blocks).toEqual([
    { lineCount: "26", collapsed: "true" },
    { lineCount: "120", collapsed: "true" },
  ]);
  const barePres = await page.evaluate(() => {
    const pres = document.querySelectorAll("pre");
    return (
      pres.length - document.querySelectorAll(".m2h-code-block pre").length
    );
  });
  expect(barePres).toBe(3);

  // Geometry of the 120-line block (index 1): the fold clips vertically …
  const collapsed = await measureBlock(page, 1);
  expect(collapsed.clientHeight).toBeLessThan(collapsed.scrollHeight);
  // … but the long line still overflows horizontally and stays scrollable —
  // the collapse must never trade away horizontal scrolling.
  expect(collapsed.scrollWidth).toBeGreaterThan(collapsed.clientWidth);
  const scrolledLeft = await page.evaluate(() => {
    const pre = document.querySelectorAll<HTMLElement>(
      ".m2h-code-block pre",
    )[1];
    if (pre === undefined) {
      throw new Error("collapsed code block was not rendered");
    }
    pre.scrollLeft = 200;
    return pre.scrollLeft;
  });
  expect(scrolledLeft).toBeGreaterThan(0);

  // The toggle announces the full line count, the copy control stays put …
  const block = page.locator(".m2h-code-block").nth(1);
  const toggle = block.locator(".m2h-code-toggle");
  await expect(toggle).toBeVisible();
  await expect(toggle).toHaveText("展开代码（共120行）");
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await expect(block.locator(".m2h-code-copy")).toBeVisible();

  // … expanding reveals the whole block …
  await toggle.click();
  await expect(toggle).toHaveText("折叠代码");
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  const expanded = await measureBlock(page, 1);
  expect(expanded.datasetCollapsed).toBe("false");
  expect(Math.abs(expanded.clientHeight - expanded.scrollHeight)).toBeLessThan(
    2,
  );

  // … and collapsing again restores the folded height.
  await toggle.click();
  await expect(toggle).toHaveText("展开代码（共120行）");
  const refolded = await measureBlock(page, 1);
  expect(refolded.datasetCollapsed).toBe("true");
  expect(refolded.clientHeight).toBe(collapsed.clientHeight);
});

test("numbers code lines in a gutter that stays pinned while scrolling", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await waitForBody(page, "/doc/long-code.md");

  // Every fenced source block carries a gutter with exactly one number per
  // source line; the trailing newline never materializes as an extra number.
  const blocks = await page.evaluate(() =>
    Array.from(document.querySelectorAll<HTMLElement>("pre")).map((pre) => ({
      numbers: pre.querySelectorAll(":scope > .m2h-code-line-numbers > span")
        .length,
      withLines: pre.classList.contains("m2h-code-with-lines"),
    })),
  );
  expect(blocks).toEqual([
    { numbers: 3, withLines: true },
    { numbers: 25, withLines: true },
    { numbers: 26, withLines: true },
    { numbers: 120, withLines: true },
    { numbers: 3, withLines: true },
  ]);

  // The rendered diagram is never numbered.
  expect(
    await page.evaluate(
      () => document.querySelectorAll(".mermaid .m2h-code-line-numbers").length,
    ),
  ).toBe(0);

  // Pixel lock-step: the gutter inherits the pre's font metrics, so across
  // 120 lines the number column and the code column end the same height and
  // the first number is level with the first source line. A divergent
  // font-size or line-height accumulates tens of pixels of drift instead.
  const alignment = await page.evaluate(() => {
    const pre = document.querySelectorAll<HTMLElement>("pre")[3];
    if (pre === undefined) {
      throw new Error("120-line block was not rendered");
    }
    const gutter = pre.querySelector<HTMLElement>(
      ":scope > .m2h-code-line-numbers",
    );
    const code = pre.querySelector<HTMLElement>(":scope > code");
    if (gutter === null || code === null) {
      throw new Error("gutter or code element was not rendered");
    }
    return {
      gutterHeight: gutter.getBoundingClientRect().height,
      codeHeight: code.getBoundingClientRect().height,
      firstNumberTop:
        gutter.firstElementChild?.getBoundingClientRect().top ?? -1,
      codeTop: code.getBoundingClientRect().top,
    };
  });
  expect(Math.abs(alignment.gutterHeight - alignment.codeHeight)).toBeLessThan(
    2,
  );
  expect(Math.abs(alignment.firstNumberTop - alignment.codeTop)).toBeLessThan(
    2,
  );

  // Scrolling the long line sideways keeps the numbers pinned at the block's
  // left edge instead of scrolling away with the content.
  const sticky = await page.evaluate(() => {
    const pre = document.querySelectorAll<HTMLElement>("pre")[3];
    if (pre === undefined) {
      throw new Error("120-line block was not rendered");
    }
    pre.scrollLeft = 300;
    const gutter = pre.querySelector<HTMLElement>(
      ":scope > .m2h-code-line-numbers",
    );
    if (gutter === null) {
      throw new Error("gutter was not rendered");
    }
    const preRect = pre.getBoundingClientRect();
    const gutterRect = gutter.getBoundingClientRect();
    return {
      scrollLeft: pre.scrollLeft,
      leftGap: gutterRect.left - preRect.left,
      visible: gutterRect.right > preRect.left,
    };
  });
  expect(sticky.scrollLeft).toBeGreaterThan(0);

  /*
   * The sticky gutter must cover the scrollport's actual left edge. A positive
   * ~16px gap means source text can leak through the pre's former left padding.
   */
  expect(Math.abs(sticky.leftGap)).toBeLessThanOrEqual(1);

  expect(sticky.visible).toBe(true);

  // Layout responsibility invariant: the numbered pre owns no left inset; the
  // gutter's own padding provides it. Locking both computed values keeps a
  // future github-markdown-css upgrade (or stylesheet edit) from silently
  // reintroducing the uncovered strip beside the gutter.
  const paddingGeometry = await page.evaluate(() => {
    const pre = document.querySelector<HTMLElement>("pre.m2h-code-with-lines");
    const gutter = pre?.querySelector<HTMLElement>(
      ":scope > .m2h-code-line-numbers",
    );
    if (pre === null || gutter === null) {
      throw new Error("numbered code block was not rendered");
    }
    return {
      prePaddingLeft: getComputedStyle(pre).paddingLeft,
      gutterPaddingLeft: getComputedStyle(gutter).paddingLeft,
    };
  });
  expect(paddingGeometry.prePaddingLeft).toBe("0px");
  expect(paddingGeometry.gutterPaddingLeft).toBe("16px");

  // The gutter keeps its opaque plate and padding but no divider line.
  expect(
    await page.evaluate(() => {
      const gutter = document.querySelector<HTMLElement>(
        ".m2h-code-line-numbers",
      );
      if (gutter === null) {
        throw new Error("gutter was not rendered");
      }
      return getComputedStyle(gutter).borderRightWidth;
    }),
  ).toBe("0px");
});

test("manual copy exposes every line of a collapsed code block after both writes fail", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async () => {
          throw new DOMException("denied", "NotAllowedError");
        },
      },
    });
    document.execCommand = () => false;
  });
  await page.goto("/doc/long-code.md");
  const block = page.locator('.m2h-code-block[data-line-count="120"]');
  const original = await block.locator("pre > code").textContent();
  await block.getByRole("button", { name: "复制代码" }).click();
  const dialog = page.getByRole("dialog", { name: "复制代码" });
  await expect(dialog).toContainText("自动复制失败");
  const field = dialog.getByRole("textbox", { name: "代码" });
  expect(await field.inputValue()).toBe(original);
  await expect(field).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(block).toHaveAttribute("data-collapsed", "true");
});

test("pins the copy control to the frame while code scrolls sideways", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await waitForBody(page, "/doc/long-code.md");

  /*
   * The copy control is an absolutely-positioned child of .m2h-code-frame,
   * never of the <pre> scrollport: an absolutely-positioned descendant of a
   * scroll container scrolls with the container's content, which is exactly
   * the regression this locks down. Both overwide shapes are covered — the
   * collapsed 120-line block (index 3) and the 3-line but wide block
   * (index 4) — because line count and width must never mask each other.
   * Scrolling either sideways slides the source under the sticky gutter
   * while the frame-pinned copy control keeps its exact viewport position.
   */
  const pinned = await page.evaluate(() =>
    [3, 4].map((index) => {
      const pre = document.querySelectorAll<HTMLElement>("pre")[index];
      if (pre === undefined) {
        throw new Error(`code block ${index} was not rendered`);
      }
      const frame = pre.closest<HTMLElement>(".m2h-code-frame");
      const button = frame?.querySelector<HTMLElement>(
        ":scope > .m2h-code-copy",
      );
      const gutter = pre.querySelector<HTMLElement>(
        ":scope > .m2h-code-line-numbers",
      );
      if (frame === null || button === null || gutter === null) {
        throw new Error("copy frame/control or gutter not found");
      }

      const buttonBefore = button.getBoundingClientRect();
      const gutterBefore = gutter.getBoundingClientRect();
      const preRectBefore = pre.getBoundingClientRect();

      pre.scrollLeft = 300;

      const buttonAfter = button.getBoundingClientRect();
      const gutterAfter = gutter.getBoundingClientRect();
      const frameRect = frame.getBoundingClientRect();

      return {
        collapsible: frame.classList.contains("m2h-code-block"),
        overwide: pre.scrollWidth > pre.clientWidth,
        scrollLeft: pre.scrollLeft,
        copyDeltaLeft: buttonAfter.left - buttonBefore.left,
        copyDeltaRight: buttonAfter.right - buttonBefore.right,
        rightGap: frameRect.right - buttonAfter.right,
        gutterDeltaLeft: gutterAfter.left - gutterBefore.left,
        gutterLeftGap: gutterAfter.left - preRectBefore.left,
      };
    }),
  );

  // The 120-line block folds; the short-but-wide one stays a bare frame.
  expect(pinned[0]?.collapsible).toBe(true);
  expect(pinned[1]?.collapsible).toBe(false);

  for (const block of pinned) {
    expect(block.overwide).toBe(true);
    expect(block.scrollLeft).toBeGreaterThan(0);
    // The control keeps its viewport position while the source slides …
    expect(Math.abs(block.copyDeltaLeft)).toBeLessThanOrEqual(1);
    expect(Math.abs(block.copyDeltaRight)).toBeLessThanOrEqual(1);
    // … stays inset 0.5rem (8px) from the frame's right edge …
    expect(Math.abs(block.rightGap - 8)).toBeLessThanOrEqual(1);
    // … and the sticky gutter stays pinned at the scrollport's left edge.
    expect(Math.abs(block.gutterDeltaLeft)).toBeLessThanOrEqual(1);
    expect(Math.abs(block.gutterLeftGap)).toBeLessThanOrEqual(1);
  }
});

test("keeps consistent vertical spacing around every code frame", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await waitForBody(page, "/doc/long-code.md");

  // External spacing is owned by the shared .m2h-code-frame (see
  // internal/assets/layout.css), not by the WebUI's collapsible modifier —
  // otherwise plain blocks would hug their neighbors while only the folded
  // ones got breathing room. The only legal exception is the vendored theme's
  // document-edge reset (first child loses its top, last child its bottom,
  // both with !important), so the frame's first/last-child status must match
  // exactly where a zero margin shows up.
  const margins = await page.evaluate(() =>
    Array.from(document.querySelectorAll<HTMLElement>(".m2h-code-frame")).map(
      (frame) => {
        const style = getComputedStyle(frame);
        const body = frame.closest(".markdown-body");
        return {
          top: style.marginTop,
          bottom: style.marginBottom,
          collapsible: frame.classList.contains("m2h-code-block"),
          firstChild: body !== null && body.firstElementChild === frame,
          lastChild: body !== null && body.lastElementChild === frame,
        };
      },
    ),
  );

  // The fixture pairs three bare frames (3-line, 25-line, 3-line-but-wide)
  // with the two collapsible ones, so both spacing paths are really exercised.
  expect(margins).toHaveLength(5);
  expect(margins.filter((margin) => margin.collapsible)).toHaveLength(2);

  for (const margin of margins) {
    expect(margin.top).toBe(margin.firstChild ? "0px" : "16px");
    expect(margin.bottom).toBe(margin.lastChild ? "0px" : "16px");
  }
});

interface BlockGeometry {
  clientHeight: number;
  scrollHeight: number;
  clientWidth: number;
  scrollWidth: number;
  datasetCollapsed: string | undefined;
}

async function measureBlock(
  page: import("@playwright/test").Page,
  index: number,
): Promise<BlockGeometry> {
  return page.evaluate((position) => {
    const pre = document.querySelectorAll<HTMLElement>(".m2h-code-block pre")[
      position
    ];
    if (pre === undefined) {
      throw new Error(`code block at index ${position} was not rendered`);
    }
    return {
      clientHeight: pre.clientHeight,
      scrollHeight: pre.scrollHeight,
      clientWidth: pre.clientWidth,
      scrollWidth: pre.scrollWidth,
      datasetCollapsed: pre.closest(".m2h-code-block")?.dataset.collapsed,
    };
  }, index);
}

test("large diagram collections render near the viewport and after a jump", async ({
  page,
}) => {
  await page.route("**/api/document?path=long-code.md", async (route) => {
    const response = await route.fetch();
    const html =
      '<p>Example</p><pre><code class="language-mermaid">graph TD\nA--&gt;B</code></pre>'.repeat(
        30,
      );
    await route.fulfill({
      response,
      json: { ...(await response.json()), html, toc: [] },
    });
  });
  await page.goto("/doc/long-code.md");
  const diagrams = page.locator(".markdown-body .mermaid");
  await expect(diagrams).toHaveCount(30);
  await expect(diagrams.first().locator("svg")).toBeVisible();
  await expect(diagrams.last()).toHaveAttribute("aria-busy", "true");
  await expect(diagrams.last()).toHaveText("");
  await diagrams.last().scrollIntoViewIfNeeded();
  await expect(diagrams.last().locator("svg")).toBeVisible();
  await expect(diagrams.last()).toHaveAttribute(
    "data-m2h-lightbox-item",
    "true",
  );
  await expect(diagrams.nth(15)).toHaveAttribute("aria-busy", "true");
});
