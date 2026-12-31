import { expect, test } from "@playwright/test";
import { readSidebarGeometry, waitForBody } from "./support";

// Real-browser layout regressions for the reader shell. jsdom computes no
// geometry, so horizontal centering, the narrow-screen outline sheet, and the
// sidebar reveal of the active file can only be locked down with a genuine
// layout engine — the same reasoning as scroll-restoration.spec.ts.

// Two animation frames: any scroll a wheel dispatch could have produced is
// applied before the next frame paints, so positions read afterwards reflect
// the settled state — without an arbitrary timeout.
async function waitForScrollSettle(page: import("@playwright/test").Page) {
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
      }),
  );
}

// One geometry snapshot of the sidebar's single scroll container lives in
// ./support (readSidebarGeometry) so the WebKit mobile scroll smoke reads the
// same source of truth.

async function setSidebarScrollTop(
  page: import("@playwright/test").Page,
  where: "top" | "max",
) {
  await page.evaluate((target) => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    if (viewport instanceof HTMLElement) {
      viewport.scrollTop =
        target === "top" ? 0 : viewport.scrollHeight - viewport.clientHeight;
    }
  }, where);
}

// Land on the nested fixture with the tree viewport already scrolled deep
// past both sticky ancestors — the reload + reveal flow from the tests below,
// factored out for the collapse regressions.
async function openRevealedNestedFile(page: import("@playwright/test").Page) {
  await page.setViewportSize({ width: 1280, height: 720 });
  await waitForBody(page, "/doc/a/b/c.md");

  const targetScrollY = await page.evaluate(() => {
    window.scrollTo(0, 220);
    return window.scrollY;
  });
  await page.waitForFunction(
    ([key, value]) => window.sessionStorage.getItem(key) === value,
    ["m2h.scroll.a/b/c.md", String(targetScrollY)],
  );

  await page.reload();
  await page.waitForFunction(
    () => document.querySelector('[aria-current="page"]') !== null,
  );
  // The reveal runs before first paint; wait until it has actually scrolled.
  await page.waitForFunction(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    return (
      viewport !== null && viewport !== undefined && viewport.scrollTop > 0
    );
  });
  return targetScrollY;
}

// The mobile sidebar sheet's focus and first-touch contracts live in
// mobile-sidebar.spec.ts, under the mobile device profiles.

test("centers the capped document inside a wide canvas", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await waitForBody(page, "/doc/scroll.md");

  const gaps = await page.evaluate(() => {
    const canvas = document.querySelector(".reader-canvas");
    const article = document.querySelector(".reader-document");
    if (canvas === null || article === null) {
      throw new Error("reader canvas or document was not rendered");
    }
    const canvasRect = canvas.getBoundingClientRect();
    const articleRect = article.getBoundingClientRect();
    return {
      canvasWidth: canvasRect.width,
      left: articleRect.left - canvasRect.left,
      right: canvasRect.right - articleRect.right,
    };
  });

  // 1600px minus the 256px sidebar leaves the canvas far wider than the
  // standard 980px cap, so the cap engages and the margins must match.
  expect(gaps.canvasWidth).toBeGreaterThan(1030);
  expect(Math.abs(gaps.left - gaps.right)).toBeLessThanOrEqual(1);
});

test("does not create page-level horizontal overflow in full width without TOC", async ({
  page,
}) => {
  // The fixture pairs a frontmatter panel (width:100% in its base rule) with
  // an H2 (so the TOC rail renders): full width + frontmatter + TOC hidden +
  // sidebar visible is the combination where a width contract that adds
  // margins on top of 100% spills past the canvas into a window-level
  // scrollbar.
  await page.setViewportSize({ width: 1440, height: 900 });
  await waitForBody(page, "/doc/layout-frontmatter.md");

  await page.getByRole("button", { name: /文档宽度：/ }).click();
  await page.getByRole("menuitemradio", { name: "全屏" }).click();

  await expect(page.locator(".reader-toc")).toBeVisible();

  await page.getByRole("button", { name: "隐藏文档目录" }).click();

  // The rail is no longer unmounted — the slot collapses to zero width (and
  // clips the sliding rail), which is what reclaims the canvas width.
  await expect
    .poll(() =>
      page.evaluate(
        () =>
          document.querySelector(".reader-toc-slot")?.getBoundingClientRect()
            .width ?? -1,
      ),
    )
    .toBe(0);

  const geometry = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));

  expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth);
});

test("collapses the width ladder on mobile viewports without touching the preference", async ({
  page,
}) => {
  // Below 768px the sidebar is off-canvas, so the reader owns the viewport.
  await page.setViewportSize({ width: 375, height: 720 });
  // A non-default width (`wide`): it survives the round trip untouched.
  await page.goto("/doc/layout-frontmatter.md?width=wide");
  await page.waitForFunction(
    () =>
      document.querySelector(".markdown-body p, .markdown-body h2") !== null,
  );

  // The reader's configured width survives: pure CSS collapses the ladder,
  // never the URL or the stored preference.
  expect(await page.evaluate(() => window.location.search)).toBe("?width=wide");
  await expect(page.locator(".document-width-control")).toBeHidden();
  // The title's frontmatter summary hides; the full inspection panel stays.
  await expect(page.locator(".document-meta")).toBeHidden();
  await expect(page.locator(".reader-frontmatter")).toBeVisible();

  // The article spans the full viewport with no side gutter.
  const geometry = await page.evaluate(() => {
    const article = document.querySelector(".reader-document");
    if (article === null) {
      throw new Error("reader document was not rendered");
    }
    return {
      viewport: document.documentElement.clientWidth,
      left: article.getBoundingClientRect().left,
      width: article.getBoundingClientRect().width,
    };
  });
  expect(geometry.left).toBe(0);
  expect(geometry.width).toBe(geometry.viewport);

  // Widening the window restores the wide cap (and the menu) with the same
  // URL still in place.
  await page.setViewportSize({ width: 1440, height: 800 });
  await expect
    .poll(() =>
      page.evaluate(() => {
        const article = document.querySelector(".reader-document");
        return article === null ? -1 : article.getBoundingClientRect().width;
      }),
    )
    .toBeLessThanOrEqual(1280);
  expect(await page.evaluate(() => window.location.search)).toBe("?width=wide");
  await expect(page.locator(".document-width-control")).toBeVisible();
});

test("shows document metadata on the sidebar entry tooltip", async ({
  page,
}) => {
  await page.goto("/doc/README.md");
  await expect(page.locator('[aria-current="page"]')).toContainText(
    "README.md",
  );

  // Hovering the entry in the sidebar reveals its tooltip: name, title, and
  // — when the document declares one — the frontmatter description wrapping
  // underneath.
  await page.locator('[aria-current="page"]').hover();
  await expect(page.locator(".tree-tooltip-name")).toHaveText("README.md");
  await expect(page.locator(".tree-tooltip-title")).toHaveText("工作区入口");
  await expect(page.locator(".tree-tooltip-description")).toContainText(
    "e2e 固定目录的入口文档",
  );

  // The popup is a multi-line tooltip, so it must anchor by its vertical
  // center on the hovered row — only then does the popup arrow keep pointing
  // at this file instead of visually landing on the row below it.
  const alignment = await page.evaluate(() => {
    const row = document.querySelector<HTMLElement>('[aria-current="page"]');
    const tooltip = document.querySelector<HTMLElement>(".tree-tooltip");

    if (row === null || tooltip === null) {
      throw new Error("file row or tooltip not rendered");
    }

    const rowRect = row.getBoundingClientRect();
    const tooltipRect = tooltip.getBoundingClientRect();

    return {
      rowCenter: rowRect.top + rowRect.height / 2,
      tooltipCenter: tooltipRect.top + tooltipRect.height / 2,
    };
  });
  expect(
    Math.abs(alignment.rowCenter - alignment.tooltipCenter),
  ).toBeLessThanOrEqual(2);

  // Title and description share the tooltip's inverted foreground at the same
  // opacity. Computed opacity is checked alongside color because equal colors
  // at different opacities would still render at different brightness.
  const colors = await page.evaluate(() => {
    const title = document.querySelector<HTMLElement>(".tree-tooltip-title");
    const description = document.querySelector<HTMLElement>(
      ".tree-tooltip-description",
    );

    if (title === null || description === null) {
      throw new Error("tooltip text not rendered");
    }

    const titleStyle = getComputedStyle(title);
    const descriptionStyle = getComputedStyle(description);

    return {
      titleColor: titleStyle.color,
      descriptionColor: descriptionStyle.color,
      titleOpacity: titleStyle.opacity,
      descriptionOpacity: descriptionStyle.opacity,
    };
  });
  expect(colors.descriptionColor).toBe(colors.titleColor);
  expect(colors.descriptionOpacity).toBe(colors.titleOpacity);

  // Picking a document from the tree still opens it under /doc/ (expanding
  // the collapsed directories on the way).
  await page.locator('[data-tree-path="a"]').click();
  await page.locator('[data-tree-path="a/b"]').click();
  await page.getByRole("button", { name: "a-01.md，a/b/a-01.md" }).click();
  await expect(page.locator(".markdown-body")).toBeVisible();
  expect(await page.evaluate(() => window.location.pathname)).toBe(
    "/doc/a/b/a-01.md",
  );
});

test("shows the image magnifier on hover and keyboard focus only", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await waitForBody(page, "/doc/images.md");
  await page.waitForFunction(
    () => document.querySelectorAll(".m2h-lightbox-trigger").length > 0,
  );

  const readOpacity = () =>
    page.evaluate(() => {
      const trigger = document.querySelector(
        ".m2h-lightbox-trigger",
      ) as HTMLElement | null;
      return trigger === null ? null : getComputedStyle(trigger).opacity;
    });

  // Idle: the trigger is fully faded out and click-transparent.
  await expect.poll(readOpacity).toBe("0");

  // Hovering the image's frame fades it in (the 120ms transition settles).
  await page.hover(".m2h-image-frame");
  await expect.poll(readOpacity).toBe("1");

  // Keyboard focus keeps it visible: :focus-visible must survive the hover
  // gating or Tab users would reach an invisible button. Park the mouse away
  // from the image so hover cannot do the work, then Tab to the trigger.
  await page.mouse.move(1, 1);
  await page.evaluate(() => {
    (document.activeElement as HTMLElement | null)?.blur();
  });
  for (let step = 0; step < 50; step += 1) {
    const focused = await page.evaluate(() =>
      document.activeElement?.classList.contains("m2h-lightbox-trigger"),
    );
    if (focused === true) {
      break;
    }
    await page.keyboard.press("Tab");
  }
  await expect
    .poll(() =>
      page.evaluate(() =>
        document.activeElement?.classList.contains("m2h-lightbox-trigger"),
      ),
    )
    .toBe(true);
  await expect.poll(readOpacity).toBe("1");
});

test("keeps the floating navigation beside the reader canvas, clear of the TOC rail", async ({
  page,
}) => {
  // scroll.md has one H2, so the TOC rail renders and offsets the pair.
  await page.setViewportSize({ width: 1440, height: 800 });
  await waitForBody(page, "/doc/scroll.md");
  await expect(page.locator(".reader-toc")).toBeVisible();

  // The navigation offset now animates with the rail (200ms linear), so the
  // geometry is polled until the pair settles fully left of the rail with
  // the standard 1.5rem gap.
  await expect
    .poll(() =>
      page.evaluate(() => {
        const nav = document.querySelector(".reader-navigation");
        const toc = document.querySelector(".reader-toc");
        if (nav === null || toc === null) {
          throw new Error("navigation or TOC rail was not rendered");
        }
        return Math.round(
          toc.getBoundingClientRect().left - nav.getBoundingClientRect().right,
        );
      }),
    )
    .toBe(24);

  // Below 1200px the rail hides and the pair returns to the viewport edge
  // once the offset transition settles.
  await page.setViewportSize({ width: 1100, height: 800 });
  await expect(page.locator(".reader-toc")).toBeHidden();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const nav = document.querySelector(".reader-navigation");
        if (nav === null) {
          throw new Error("reader navigation was not rendered");
        }
        return Math.round(
          window.innerWidth - nav.getBoundingClientRect().right,
        );
      }),
    )
    .toBe(24);
});

test("resizes from both sides of the clipped file sidebar without a gap", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 720 });
  await waitForBody(page, "/doc/scroll.md");
  await page.evaluate(() => window.scrollTo(0, 420));
  const sidebar = page.locator('[data-slot="sidebar-container"]');
  const reader = page.locator(".reader-inset");
  const handle = page.getByRole("button", { name: "调整侧边栏宽度" });
  await expect(sidebar).toHaveCSS("overflow", "clip");
  const dividerColor = () =>
    handle.evaluate((el) => getComputedStyle(el, "::after").backgroundColor);
  const idle = await dividerColor();
  const drag = async (offset: number, delta: number, width: number) => {
    const edge = await reader.evaluate((el) => el.getBoundingClientRect().left);
    const box = await handle.boundingBox();
    if (!box) throw new Error("missing resize button");
    expect(box.x + box.width).toBe(edge);
    const x = edge + offset;
    await page.mouse.move(x, 360);
    expect(await dividerColor()).not.toBe(idle);
    await page.mouse.down();
    await page.mouse.move(x + delta, 360, { steps: 4 });
    // The gap, reader and fixed panel follow the pointer before release.
    expect((await sidebar.boundingBox())?.width).toBe(width);
    expect((await reader.boundingBox())?.x).toBe(width);
    await page.mouse.up();
  };
  await drag(-8, 128, 384);
  await drag(6, 160, 480);
  await drag(-1, -300, 208);
  await drag(0, 96, 304);
  await page.reload();
  await expect(sidebar).toHaveCSS("width", "304px");
  const toggle = page.getByRole("button", { name: "切换文件导航" });
  await toggle.click();
  await expect.poll(async () => (await reader.boundingBox())?.x).toBe(0);
  await expect(handle).toHaveCount(0);
  await expect(page.locator(".reader-resize-edge")).toHaveCount(0);
  await toggle.click();
  await expect.poll(async () => (await reader.boundingBox())?.x).toBe(304);
  await drag(4, -48, 256);
});

test("fades the sidebar scrollbar in while scrolling and out after it stops", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  // The tree fixture holds 24 notes, so the sidebar viewport overflows.
  await waitForBody(page, "/doc/tree/note-24.md");

  const readScrollbar = () =>
    page.evaluate(() => {
      const root = document.querySelector(
        '.tree-scroll[data-scrollbar-visibility="scrolling"]',
      ) as HTMLElement | null;
      const bar = root?.querySelector<HTMLElement>(
        '[data-slot="scroll-area-scrollbar"]',
      );
      if (root === null || root === undefined) {
        return { mounted: false, opacity: null, scrolling: null };
      }
      return {
        mounted: bar !== null && bar !== undefined,
        opacity: bar ? getComputedStyle(bar).opacity : null,
        scrolling: root.dataset.m2hScrolling ?? null,
      };
    });

  // The initial active-file reveal scrolls the tree (note-24 sits at its
  // bottom), which legitimately shows the scrollbar; let that burst settle
  // before asserting the idle state.
  await expect.poll(async () => (await readScrollbar()).scrolling).toBeNull();

  // Idle: the (overflowing) scrollbar is mounted but fully faded out.
  const idle = await readScrollbar();
  expect(idle.mounted).toBe(true);
  expect(idle.opacity).toBe("0");

  // A real wheel over the tree fades it in. Start from the top of the tree —
  // the reveal above already scrolled it to the bottom, where a downward
  // wheel has nowhere to go and no scroll event would fire.
  await setSidebarScrollTop(page, "top");
  const viewport = await readSidebarGeometry(page);
  await page.mouse.move(
    viewport.x + viewport.width / 2,
    viewport.y + viewport.height / 2,
  );
  await page.mouse.wheel(0, 400);
  await expect.poll(async () => (await readScrollbar()).scrolling).toBe("true");
  await expect.poll(async () => (await readScrollbar()).opacity).toBe("1");

  // … and ~700ms after the last scroll it fades back out.
  await expect
    .poll(async () => (await readScrollbar()).opacity, { timeout: 5_000 })
    .toBe("0");
  expect((await readScrollbar()).scrolling).toBeNull();
});

test("keeps the sticky reader toolbar opaque", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });

  const readToolbar = () =>
    page.evaluate(() => {
      const toolbar = document.querySelector<HTMLElement>(".reader-toolbar");

      if (toolbar === null) {
        throw new Error("reader toolbar was not rendered");
      }

      const toolbarStyle = getComputedStyle(toolbar);
      const bodyStyle = getComputedStyle(document.body);

      return {
        position: toolbarStyle.position,
        top: toolbarStyle.top,
        height: toolbarStyle.height,
        background: toolbarStyle.backgroundColor,
        pageBackground: bodyStyle.backgroundColor,
        backdropFilter: toolbarStyle.backdropFilter,
      };
    });

  // Light theme: the toolbar reads as part of the page — the same opaque
  // surface as the body, no blur letting content bleed through — while the
  // geometry the heading spy and scroll restoration depend on is unchanged.
  await waitForBody(page, "/doc/scroll.md?mode=light");

  const light = await readToolbar();

  expect(light.position).toBe("sticky");
  expect(light.top).toBe("0px");
  expect(light.height).toBe("48px");
  expect(light.background).toBe(light.pageBackground);
  expect(light.backdropFilter).toBe("none");

  await page.goto("/doc/scroll.md?mode=dark");
  await page.waitForFunction(() =>
    document.documentElement.classList.contains("dark"),
  );

  const dark = await readToolbar();

  expect(dark.position).toBe("sticky");
  expect(dark.top).toBe("0px");
  expect(dark.height).toBe("48px");
  expect(dark.background).toBe(dark.pageBackground);
  expect(dark.backdropFilter).toBe("none");
});

test("paints the sidebar and the TOC rail with the same surface", async ({
  page,
}) => {
  // --sidebar is an alias of --background (see web/src/index.css): the
  // navigation column must read as the same surface as the reader and the
  // TOC rail in both themes, not as a slightly lighter/darker plate beside
  // them. Computed values are compared per theme so an alias that only
  // holds in one palette cannot slip through.
  await page.setViewportSize({ width: 1440, height: 800 });
  await waitForBody(page, "/doc/scroll.md");
  await expect(page.locator(".reader-toc")).toBeVisible();

  const readNavigationBackgrounds = () =>
    page.evaluate(() => {
      const sidebar = document.querySelector<HTMLElement>(
        '[data-slot="sidebar-inner"]',
      );
      const toc = document.querySelector<HTMLElement>(".reader-toc");

      if (sidebar === null || toc === null) {
        throw new Error("sidebar or TOC not rendered");
      }

      return {
        sidebar: getComputedStyle(sidebar).backgroundColor,
        toc: getComputedStyle(toc).backgroundColor,
      };
    });

  let backgrounds = await readNavigationBackgrounds();
  expect(backgrounds.sidebar).toBe(backgrounds.toc);

  await page.getByRole("button", { name: /^显示主题：/ }).click();
  await page.getByRole("menuitemradio", { name: "深色" }).click();
  await page.waitForFunction(() =>
    document.documentElement.classList.contains("m2h-mode-dark"),
  );

  backgrounds = await readNavigationBackgrounds();
  expect(backgrounds.sidebar).toBe(backgrounds.toc);
});

test("paints desktop and narrow-screen TOC with the same surface", async ({
  page,
}) => {
  // The desktop rail and the narrow-screen Sheet are two presentations of the
  // same document outline, so they must share one surface contract: the
  // reader's page surface (--background), not Sheet's generic popover token.
  // In dark mode --background and --popover differ, which is exactly where a
  // drift would show; light mode alone cannot catch it (both resolve to
  // white).
  for (const mode of ["light", "dark"] as const) {
    await page.setViewportSize({ width: 1440, height: 800 });
    await waitForBody(page, `/doc/scroll.md?mode=${mode}`);

    if (mode === "dark") {
      await page.waitForFunction(() =>
        document.documentElement.classList.contains("dark"),
      );
    }

    const desktopBackground = await page
      .locator(".reader-toc")
      .evaluate((element) => getComputedStyle(element).backgroundColor);

    const sidebarBackground = await page
      .locator('[data-slot="sidebar-inner"]')
      .evaluate((element) => getComputedStyle(element).backgroundColor);

    expect(desktopBackground).toBe(sidebarBackground);

    await page.setViewportSize({ width: 375, height: 720 });

    await page.getByRole("button", { name: "打开文档目录" }).click();

    const sheet = page.getByRole("dialog");
    await expect(sheet).toBeVisible();

    const sheetBackground = await sheet.evaluate(
      (element) => getComputedStyle(element).backgroundColor,
    );

    expect(sheetBackground).toBe(desktopBackground);

    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
  }
});

test("offers the outline in a sheet on narrow viewports", async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 768 });
  await waitForBody(page, "/doc/scroll.md");

  // Below 1200px the rail and its persistent toggle disappear; the toolbar
  // sheet trigger takes over instead of leaving a "pressed but invisible" TOC.
  await expect(page.locator(".reader-toc")).toBeHidden();
  await expect(page.locator(".reader-toc-toggle")).toBeHidden();

  const trigger = page.getByRole("button", { name: "打开文档目录" });
  await expect(trigger).toBeVisible();
  await trigger.click();

  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  const link = dialog.getByRole("link", { name: "目标章节" });
  await expect(link).toBeVisible();
  await link.click();

  // The sheet closes first and hands the body scroll to the next frame; the
  // fragment is then recorded through the shared URL funnel.
  await expect(dialog).toBeHidden();
  await expect
    .poll(() => page.evaluate(() => window.location.hash))
    .toBe(encodeURI("#目标章节"));

  const heading = page.locator(".markdown-body h2", { hasText: "目标章节" });
  const toolbarBottom = await page.evaluate(() => {
    const toolbar = document.querySelector(".reader-toolbar");
    if (toolbar === null) {
      throw new Error("reader toolbar was not rendered");
    }
    return toolbar.getBoundingClientRect().bottom;
  });
  // The heading lands just below the sticky toolbar, not underneath it.
  await expect
    .poll(() =>
      heading.evaluate((element) => element.getBoundingClientRect().top),
    )
    .toBeGreaterThanOrEqual(toolbarBottom - 1);
  await expect
    .poll(() =>
      heading.evaluate((element) => element.getBoundingClientRect().top),
    )
    .toBeLessThanOrEqual(toolbarBottom + 200);
});

test("keeps a long mobile TOC scrollable on first open", async ({ page }) => {
  // The narrow-screen sheet scrolls through the same ScrollArea as the
  // sidebar, but its ScrollArea root kept the flex default min-height: auto:
  // a long outline held its content-based minimum height, the viewport never
  // received a constrained box, and a touch gesture had no scrollable
  // overflow at all. The sidebar already went through this class of bug, so
  // the TOC's first-open touch path gets locked down the same way.
  await page.setViewportSize({ width: 375, height: 720 });
  await waitForBody(page, "/doc/toc-scroll.md");

  await page.getByRole("button", { name: "打开文档目录" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();

  // The 50-section outline really overflows its viewport…
  await expect
    .poll(() =>
      page.evaluate(() => {
        const viewport = document.querySelector<HTMLElement>(
          '.reader-toc-sheet-scroll [data-slot="scroll-area-viewport"]',
        );
        return viewport === null
          ? null
          : viewport.scrollHeight > viewport.clientHeight;
      }),
    )
    .toBe(true);

  // …along one axis only: the outline never widens past its viewport.
  await expect
    .poll(() =>
      page.evaluate(() => {
        const viewport = document.querySelector<HTMLElement>(
          '.reader-toc-sheet-scroll [data-slot="scroll-area-viewport"]',
        );
        return viewport === null
          ? Number.POSITIVE_INFINITY
          : viewport.scrollWidth - viewport.clientWidth;
      }),
    )
    .toBeLessThanOrEqual(0);

  // …and a first-open touch swipe — with no in-sheet interaction first —
  // scrolls the TOC viewport itself, never the reader window behind the
  // sheet.
  await page.evaluate(() => {
    const viewport = document.querySelector<HTMLElement>(
      '.reader-toc-sheet-scroll [data-slot="scroll-area-viewport"]',
    );
    if (viewport instanceof HTMLElement) {
      viewport.scrollTop = 0;
    }
  });
  expect(await page.evaluate(() => window.scrollY)).toBe(0);

  const session = await page.context().newCDPSession(page);
  await session.send("Input.dispatchTouchEvent", {
    type: "touchStart",
    touchPoints: [{ x: 200, y: 500 }],
  });
  for (const y of [460, 420, 380, 340, 300]) {
    await session.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      touchPoints: [{ x: 200, y }],
    });
  }
  await session.send("Input.dispatchTouchEvent", {
    type: "touchEnd",
    touchPoints: [],
  });

  await expect
    .poll(() =>
      page.evaluate(() => {
        const viewport = document.querySelector<HTMLElement>(
          '.reader-toc-sheet-scroll [data-slot="scroll-area-viewport"]',
        );
        return viewport === null ? -1 : viewport.scrollTop;
      }),
    )
    .toBeGreaterThan(0);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
});

test("reveals the active file in the tree after a reload without moving the reader", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  // The tree fixture holds 24 notes; note-24 sits far below the sidebar's
  // initial fold, so the reload must scroll the tree viewport to reveal it.
  await waitForBody(page, "/doc/tree/note-24.md");

  const targetScrollY = await page.evaluate(() => {
    window.scrollTo(0, 200);
    return window.scrollY;
  });
  await page.waitForFunction(
    ([key, value]) => window.sessionStorage.getItem(key) === value,
    ["m2h.scroll.tree/note-24.md", String(targetScrollY)],
  );

  await page.reload();
  await page.waitForFunction(
    () => document.querySelector('[aria-current="page"]') !== null,
  );

  // The saved reading offset comes back first …
  await expect
    .poll(() => page.evaluate(() => window.scrollY))
    .toBe(targetScrollY);

  // … and the tree reveal brings the active file inside the sidebar viewport.
  await expect
    .poll(() =>
      page.evaluate(() => {
        const tree = document.querySelector('[aria-label="Markdown 文件树"]');
        const viewport = tree?.closest<HTMLElement>(
          '[data-slot="scroll-area-viewport"]',
        );
        const active = document.querySelector<HTMLElement>(
          '[aria-current="page"]',
        );
        if (viewport === null || viewport === undefined || active === null) {
          return null;
        }
        const viewportRect = viewport.getBoundingClientRect();
        const activeRect = active.getBoundingClientRect();
        return (
          activeRect.top >= viewportRect.top - 1 &&
          activeRect.bottom <= viewportRect.bottom + 1
        );
      }),
    )
    .toBe(true);

  // The reveal scrolled the tree (not just left it at the top) …
  await expect
    .poll(() =>
      page.evaluate(() => {
        const tree = document.querySelector('[aria-label="Markdown 文件树"]');
        const viewport = tree?.closest<HTMLElement>(
          '[data-slot="scroll-area-viewport"]',
        );
        return viewport === null || viewport === undefined
          ? -1
          : viewport.scrollTop;
      }),
    )
    .toBeGreaterThan(0);

  // … and it never touched the reader's restored position.
  expect(await page.evaluate(() => window.scrollY)).toBe(targetScrollY);
});

test("pins ancestor directories above the revealed active file", async ({
  page,
}) => {
  // The fixture nests a/b/ with 24 notes and c.md last, so revealing c.md
  // scrolls the tree well past both ancestor directories.
  const targetScrollY = await openRevealedNestedFile(page);

  const geometry = await page.evaluate(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    const dirA = document.querySelector<HTMLElement>('[data-tree-path="a"]');
    const dirB = document.querySelector<HTMLElement>('[data-tree-path="a/b"]');
    const active = document.querySelector<HTMLElement>('[aria-current="page"]');
    if (
      viewport === undefined ||
      viewport === null ||
      dirA === null ||
      dirB === null ||
      active === null
    ) {
      throw new Error("tree viewport or sticky rows were not rendered");
    }
    const viewportTop = viewport.getBoundingClientRect().top;
    const a = dirA.getBoundingClientRect();
    const b = dirB.getBoundingClientRect();
    const c = active.getBoundingClientRect();
    return {
      aTop: a.top - viewportTop,
      aBottom: a.bottom - viewportTop,
      bTop: b.top - viewportTop,
      bBottom: b.bottom - viewportTop,
      cTop: c.top - viewportTop,
    };
  });

  // Both ancestors stick to the viewport top, stacking exactly one row apart …
  expect(Math.abs(geometry.aTop)).toBeLessThanOrEqual(1);
  expect(Math.abs(geometry.bTop - geometry.aBottom)).toBeLessThanOrEqual(1);
  // … and the revealed file sits clear of the sticky stack, not under it.
  expect(geometry.cTop).toBeGreaterThanOrEqual(geometry.bBottom - 1);

  // The sticky reveal is a tree-viewport-only scroll: the reader keeps the
  // offset restored from sessionStorage.
  expect(await page.evaluate(() => window.scrollY)).toBe(targetScrollY);
});

test("keeps sidebar wheel scrolling isolated from the reader window", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await waitForBody(page, "/doc/tree/note-24.md");

  const readerY = await page.evaluate(() => {
    window.scrollTo(0, 200);
    return window.scrollY;
  });

  // Start from the top of the tree so a downward wheel has room to scroll.
  await setSidebarScrollTop(page, "top");
  const viewport = await readSidebarGeometry(page);
  await page.mouse.move(
    viewport.x + viewport.width / 2,
    viewport.y + viewport.height / 2,
  );

  // A wheel over the tree scrolls the tree viewport …
  await page.mouse.wheel(0, 500);
  await expect
    .poll(async () => (await readSidebarGeometry(page)).scrollTop)
    .toBeGreaterThan(0);
  // … and never the reader window behind it.
  expect(await page.evaluate(() => window.scrollY)).toBe(readerY);

  // Pinned at the bottom edge, further wheels must not scroll-chain into the
  // document — this is what overscroll-behavior-y: contain is for.
  await setSidebarScrollTop(page, "max");
  await page.mouse.wheel(0, 1000);
  await waitForScrollSettle(page);
  expect(await page.evaluate(() => window.scrollY)).toBe(readerY);

  // The same holds at the top edge, wheeling up and out of the tree.
  await setSidebarScrollTop(page, "top");
  await page.mouse.wheel(0, -1000);
  await waitForScrollSettle(page);
  expect(await page.evaluate(() => window.scrollY)).toBe(readerY);
});

test("normalizes the tree viewport after collapsing a sticky ancestor", async ({
  page,
}) => {
  const targetScrollY = await openRevealedNestedFile(page);

  // Collapsing the outermost sticky directory unmounts its whole subtree —
  // including the active file — in a single commit while the viewport is
  // scrolled deep into it.
  await page.locator('[data-tree-path="a"]').click();
  await expect(page.locator('[data-tree-path="a/b"]')).toBeHidden();

  const geometry = await readSidebarGeometry(page);
  // The viewport is re-clamped to the shrunken tree before paint …
  expect(geometry.scrollTop).toBeLessThanOrEqual(
    geometry.scrollHeight - geometry.clientHeight + 1,
  );
  // … keeps no lateral drift and never overflows horizontally at all.
  expect(geometry.scrollLeft).toBe(0);
  expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth + 1);

  // The reader keeps the offset restored from sessionStorage.
  expect(await page.evaluate(() => window.scrollY)).toBe(targetScrollY);
});

test("reveals the active file again after re-expanding its collapsed ancestor", async ({
  page,
}) => {
  await openRevealedNestedFile(page);

  await page.locator('[data-tree-path="a"]').click();
  await expect(page.locator('[data-tree-path="a/b"]')).toBeHidden();

  // Re-expanding remounts the subtree with c.md as its last row, far below
  // the fold. The collapse reset the reveal's record, so it must run again
  // and bring the active file back inside the viewport.
  await page.locator('[data-tree-path="a"]').click();
  await expect(page.locator('[aria-current="page"]')).toBeVisible();

  await expect
    .poll(() =>
      page.evaluate(() => {
        const tree = document.querySelector('[aria-label="Markdown 文件树"]');
        const viewport = tree?.closest<HTMLElement>(
          '[data-slot="scroll-area-viewport"]',
        );
        const active = document.querySelector<HTMLElement>(
          '[aria-current="page"]',
        );
        if (viewport === null || viewport === undefined || active === null) {
          return null;
        }
        const viewportRect = viewport.getBoundingClientRect();
        const activeRect = active.getBoundingClientRect();
        return (
          activeRect.top >= viewportRect.top - 1 &&
          activeRect.bottom <= viewportRect.bottom + 1
        );
      }),
    )
    .toBe(true);
});

test("jumps between document edges with the floating navigation", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await waitForBody(page, "/doc/scroll.md");

  const up = page.getByRole("button", { name: "回到顶部" });
  const down = page.getByRole("button", { name: "前往底部" });

  // At the very top the upward jump reports "already there" by disabling —
  // the affordance stays visible instead of hiding on a timer.
  await expect(up).toBeDisabled();
  await expect(down).toBeEnabled();

  // The downward jump smooth-scrolls the window to the document's bottom edge.
  await down.click();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const max = document.documentElement.scrollHeight - window.innerHeight;
        return Math.abs(window.scrollY - max);
      }),
    )
    .toBeLessThanOrEqual(2);
  await expect(down).toBeDisabled();
  await expect(up).toBeEnabled();

  // … and the upward jump returns to the top, where the states swap back.
  await up.click();
  await expect
    .poll(() => page.evaluate(() => window.scrollY))
    .toBeLessThanOrEqual(1);
  await expect(up).toBeDisabled();
  await expect(down).toBeEnabled();

  // The jump pair floats fully inside the viewport, clear of its bottom edge.
  const geometry = await page.evaluate(() => {
    const nav = document.querySelector(".reader-navigation");
    if (nav === null) {
      throw new Error("reader navigation was not rendered");
    }
    const rect = nav.getBoundingClientRect();
    return { bottom: rect.bottom, innerHeight: window.innerHeight };
  });
  expect(geometry.bottom).toBeLessThanOrEqual(geometry.innerHeight);
});

test("lets the file tree fill the sidebar after removing the footer", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  // The 24-note tree overflows its column, so the scroll area is what has to
  // reach all the way down.
  await waitForBody(page, "/doc/tree/note-24.md");

  const geometry = await page.evaluate(() => {
    const inner = document.querySelector<HTMLElement>(
      '[data-slot="sidebar-inner"]',
    );
    const scroll = document.querySelector<HTMLElement>(".tree-scroll");
    return {
      footerCount: document.querySelectorAll('[data-slot="sidebar-footer"]')
        .length,
      innerBottom: inner?.getBoundingClientRect().bottom ?? -1,
      scrollBottom: scroll?.getBoundingClientRect().bottom ?? -1,
    };
  });

  // The sidebar carries no footer chrome anymore…
  expect(geometry.footerCount).toBe(0);
  // … and the tree's scroll area ends exactly at the sidebar's bottom edge:
  // removing the footer handed its height back to the tree, which is the
  // user-visible point of the move.
  expect(
    Math.abs(geometry.scrollBottom - geometry.innerBottom),
  ).toBeLessThanOrEqual(1);
});

test("centers the project attribution below the rendered document", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await waitForBody(page, "/doc/scroll.md");

  // The attribution closes the document page: it renders after the article,
  // shares the canvas's horizontal center in every width mode (standard and
  // full are the two extremes — wide's centered cap converges to the same
  // point), and never opens a page-level horizontal scrollbar.
  const read = () =>
    page.evaluate(() => {
      const canvas = document.querySelector(".reader-canvas");
      const article = document.querySelector(".reader-document");
      const footer = document.querySelector(".reader-footer");
      if (canvas === null || article === null || footer === null) {
        throw new Error("reader canvas, document or footer was not rendered");
      }
      const canvasRect = canvas.getBoundingClientRect();
      const articleRect = article.getBoundingClientRect();
      const footerRect = footer.getBoundingClientRect();
      const footerStyle = getComputedStyle(footer);
      return {
        text: footer.textContent ?? "",
        below: footerRect.top > articleRect.bottom,
        centerDelta: Math.abs(
          (footerRect.left + footerRect.right) / 2 -
            (canvasRect.left + canvasRect.right) / 2,
        ),
        // The air under the attribution is part of the reading contract: the
        // canvas keeps exactly two of the footer's own line-heights (the same
        // rhythm it keeps above the article's last block), so a future font
        // or spacing change re-scales the assertion instead of breaking it.
        footerLineHeight: Number.parseFloat(footerStyle.lineHeight),
        bottomGap: canvasRect.bottom - footerRect.bottom,
        overflow:
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      };
    });

  const expectContract = (geometry: {
    text: string;
    below: boolean;
    centerDelta: number;
    footerLineHeight: number;
    bottomGap: number;
    overflow: number;
  }) => {
    expect(geometry.text).toMatch(/^Served by m2h \S+$/);
    expect(geometry.below).toBe(true);
    expect(geometry.centerDelta).toBeLessThanOrEqual(1);
    expect(geometry.overflow).toBeLessThanOrEqual(0);
    expect(
      Math.abs(geometry.bottomGap - 2 * geometry.footerLineHeight),
    ).toBeLessThanOrEqual(1);
  };

  const standard = await read();
  expectContract(standard);

  // Full width re-flows the canvas edge to edge; the attribution must stay
  // centered under the document and inside the viewport.
  await page.getByRole("button", { name: /文档宽度：/ }).click();
  await page.getByRole("menuitemradio", { name: "全屏" }).click();
  expectContract(await read());
});
