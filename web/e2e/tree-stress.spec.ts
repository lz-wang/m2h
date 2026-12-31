import { expect, test } from "@playwright/test";

// Exercise both kinds of collapse: one that clamps a deep scroll position
// and one that only changes content height under a stationary viewport.

const rootDir = "tree-stress";
const level1 = `${rootDir}/level-1`;
const level2a = `${level1}/level-2-a`;
const level3 = `${level2a}/level-3`;
const deepFile = `${level3}/sticky-compositor-raster-invalidation-note-17.md`;
const rootFile = `${rootDir}/sticky-compositor-raster-invalidation-note-01.md`;

type TreeMetrics = {
  scrollTop: number;
  scrollLeft: number;
  scrollHeight: number;
  clientHeight: number;
  scrollWidth: number;
  clientWidth: number;
  hasOverflowY: boolean;
  overflowYEnd: string;
};

async function readTreeMetrics(
  page: import("@playwright/test").Page,
): Promise<TreeMetrics> {
  return page.evaluate(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    const area = tree?.closest<HTMLElement>('[data-slot="scroll-area"]');
    if (!(viewport instanceof HTMLElement) || !(area instanceof HTMLElement)) {
      throw new Error("tree scroll area was not rendered");
    }
    return {
      scrollTop: viewport.scrollTop,
      scrollLeft: viewport.scrollLeft,
      scrollHeight: viewport.scrollHeight,
      clientHeight: viewport.clientHeight,
      scrollWidth: viewport.scrollWidth,
      clientWidth: viewport.clientWidth,
      hasOverflowY: area.hasAttribute("data-has-overflow-y"),
      overflowYEnd: viewport.style.getPropertyValue(
        "--scroll-area-overflow-y-end",
      ),
    };
  });
}

async function waitForTreePage(
  page: import("@playwright/test").Page,
  path: string,
) {
  await page.goto(`/doc/${path}`);
  await page.waitForFunction(
    () => document.querySelector('[aria-current="page"]') !== null,
  );
}

// Grow the viewport until the tree as currently collapsed fits with margin.
// The suite used to hard-code 1360/1440-tall viewports calibrated against the
// fixture directory, but every root-level e2e document adds a sidebar row, so
// each new fixture eroded the margin until the "collapse → no overflow"
// precondition quietly broke. Measuring the real shortfall and resizing once
// keeps the precondition true regardless of how many fixtures exist. The
// trailing poll confirms the ScrollArea recomputed (a viewport resize is one
// of Base UI's own recompute triggers) — the same no-overflow state the tests
// below end in.
const COLLAPSED_TREE_FIT_MARGIN = 96;

async function fitCollapsedTreeInView(
  page: import("@playwright/test").Page,
): Promise<void> {
  const metrics = await readTreeMetrics(page);
  const shortfall = metrics.scrollHeight - metrics.clientHeight;
  if (shortfall > -COLLAPSED_TREE_FIT_MARGIN) {
    const size = page.viewportSize();
    if (size === null) {
      throw new Error("viewport size was not set");
    }
    await page.setViewportSize({
      width: size.width,
      height: size.height + shortfall + COLLAPSED_TREE_FIT_MARGIN,
    });
  }
  await expect
    .poll(async () => (await readTreeMetrics(page)).hasOverflowY)
    .toBe(false);
}

// Is the active file row back inside the tree viewport (the re-expand reveal)?
async function activeRowInsideViewport(
  page: import("@playwright/test").Page,
): Promise<boolean> {
  return page.evaluate(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    const active = document.querySelector<HTMLElement>('[aria-current="page"]');
    if (viewport === null || viewport === undefined || active === null) {
      return false;
    }
    const viewportRect = viewport.getBoundingClientRect();
    const activeRect = active.getBoundingClientRect();
    return (
      activeRect.top >= viewportRect.top - 1 &&
      activeRect.bottom <= viewportRect.bottom + 1
    );
  });
}

test("re-measures overflow after a collapse that scrolls and resizes nothing", async ({
  page,
}) => {
  // The collapse below must end in a no-overflow state for the re-measure
  // assertion to be observable, so the viewport is grown until the fully
  // collapsed tree (the fixture root plus tree-stress's root notes) fits with
  // margin — measured at runtime instead of hard-coded, so it cannot rot with
  // the fixture count.
  await page.setViewportSize({ width: 1280, height: 900 });
  await waitForTreePage(page, rootFile);
  // The deep link only expanded the fixture root (rootFile is a direct
  // child), which is exactly the collapsed end state the test ends in.
  await fitCollapsedTreeInView(page);

  // Expand level-1, then level-2-a: 40 more rows render on top of the other
  // fixtures' rows, guaranteed overflow. Nothing scrolls — every expansion
  // happens below the fold at scrollTop 0.
  await page.locator(`[data-tree-path="${level1}"]`).click();
  await page.locator(`[data-tree-path="${level2a}"]`).click();
  await expect(page.locator(`[data-tree-path="${level3}"]`)).toBeVisible();

  // Wait for Base UI to measure the expanded content.
  await expect
    .poll(async () => (await readTreeMetrics(page)).hasOverflowY)
    .toBe(true);

  const before = await readTreeMetrics(page);
  expect(before.scrollTop).toBe(0);
  expect(before.hasOverflowY).toBe(true);
  expect(before.scrollHeight).toBeGreaterThan(before.clientHeight);
  // At scrollTop 0 the whole scroll range is "left to the end".
  expect(before.overflowYEnd).toMatch(/^[1-9][0-9]*\.?[0-9]*px$/);

  // Spy on the viewport's scroll events: the collapse below keeps scrollTop
  // valid (0 <= a much smaller maxScrollTop) and never resizes the viewport
  // box, so neither of Base UI's other two recompute triggers may fire.
  await page.evaluate(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    window.__treeScrollEvents = 0;
    viewport?.addEventListener(
      "scroll",
      () => {
        window.__treeScrollEvents += 1;
      },
      { passive: true },
    );
  });

  // Collapsing level-1 unmounts both subtrees (100 rows) in one commit.
  await page.locator(`[data-tree-path="${level1}"]`).click();
  await expect(page.locator(`[data-tree-path="${level2a}"]`)).toBeHidden();

  // Let any ResizeObserver delivery land before reading the state.
  await expect
    .poll(async () => (await readTreeMetrics(page)).hasOverflowY)
    .toBe(false);

  const after = await readTreeMetrics(page);
  // No scroll happened and the position is untouched …
  const scrollEvents = await page.evaluate(() => window.__treeScrollEvents);
  expect(scrollEvents).toBe(0);
  expect(after.scrollTop).toBe(0);
  // The remaining scroll distance must reflect the shorter content.
  expect(after.overflowYEnd).toBe("0px");
});

test("survives repeated nested collapse and expand cycles", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  // Deep-link a level-3 note: the reveal expands all three ancestors and
  // scrolls the viewport deep under both sticky directory rows.
  await waitForTreePage(page, deepFile);
  await page.waitForFunction(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    return (
      viewport !== null && viewport !== undefined && viewport.scrollTop > 0
    );
  });

  // Alternate between the outer directory (unmounts the whole 100-row
  // subtree) and the nested one (unmounts 72 rows under a sticky ancestor);
  // both collapse paths must normalize before paint, every single round.
  // The collapsed directory's own row stays visible — only its subtree
  // unmounts — so the hidden check targets the level-3 row inside it.
  for (let round = 1; round <= 12; round += 1) {
    const target = round % 2 === 1 ? level1 : level2a;

    await page.locator(`[data-tree-path="${target}"]`).click();
    await expect(page.locator(`[data-tree-path="${level3}"]`)).toBeHidden();

    const collapsed = await readTreeMetrics(page);
    expect(collapsed.scrollTop).toBeGreaterThanOrEqual(0);
    expect(collapsed.scrollTop).toBeLessThanOrEqual(
      collapsed.scrollHeight - collapsed.clientHeight + 1,
    );
    expect(collapsed.scrollLeft).toBe(0);
    expect(collapsed.scrollWidth).toBeLessThanOrEqual(
      collapsed.clientWidth + 1,
    );

    await page.locator(`[data-tree-path="${target}"]`).click();
    await expect(page.locator('[aria-current="page"]')).toBeVisible();
    await expect.poll(() => activeRowInsideViewport(page)).toBe(true);
  }
});

test("keeps the reader edge clean and sticky rows aligned across root collapses", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 640 });
  // Present the real, scrollable a/b/c.md as a workspace document. Only
  // the listing is synthetic so the test can control both overflow states.
  const files = Array.from({ length: 120 }, (_, i) => ({
    path: `b/a-${i}.md`,
    name: `a-${i}.md`,
  }));
  files.push({ path: "b/c.md", name: "c.md" });
  await page.route("**/api/files", (route) =>
    route.fulfill({
      json: {
        kind: "workspace",
        version: "test",
        roots: [
          { id: "a", name: "notes", files },
          {
            id: "tree",
            name: "other",
            files: [{ path: "note-01.md", name: "note-01.md" }],
          },
        ],
      },
    }),
  );
  await waitForTreePage(page, "a/b/c.md");
  await expect(page.locator(".reader-document p").first()).toBeVisible();
  const readerY = await page.evaluate(() => {
    window.scrollTo(0, 220);
    return window.scrollY;
  });
  expect(readerY).toBeGreaterThan(0);
  const area = page.locator(".tree-scroll");
  const viewport = area.locator('[data-slot="scroll-area-viewport"]');
  const track = area.locator('[data-slot="scroll-area-scrollbar"]');
  const root = area.locator('[data-tree-path="a"]');
  const child = area.locator('[data-tree-path="b"]');
  const active = area.locator('[aria-current="page"]');
  await expect(track).toBeAttached();
  const originalTrack = await track.elementHandle();
  const bounds = await viewport.boundingBox();
  if (!bounds) throw new Error("tree viewport missing");
  // Sample the divider and the first 16px of the reader after each click.
  // Playwright's screenshot matcher would retry until two frames matched.
  const clip = {
    x: bounds.x + bounds.width,
    y: bounds.y,
    width: 17,
    height: bounds.height,
  };
  const before = await page.screenshot({ clip });
  for (const target of [root, child, root]) {
    await expect
      .poll(() => viewport.evaluate((v) => v.scrollTop))
      .toBeGreaterThan(0);
    const rootBox = await root.boundingBox();
    const childBox = await child.boundingBox();
    if (!rootBox || !childBox) throw new Error("sticky rows missing");
    expect(rootBox.y).toBe(bounds.y);
    expect(childBox.y).toBe(rootBox.y + rootBox.height);
    await target.click();
    expect(await page.screenshot({ clip })).toEqual(before);
    await expect(active).toHaveCount(0);
    await expect(area).not.toHaveAttribute("data-has-overflow-y");
    await expect(track).toHaveCSS("visibility", "hidden");
    await expect(track).toHaveCSS("pointer-events", "none");
    expect(await originalTrack.evaluate((el) => el.isConnected)).toBe(true);
    expect(await page.evaluate(() => window.scrollY)).toBe(readerY);
    await target.click();
    expect(await page.screenshot({ clip })).toEqual(before);
    await expect(active).toBeInViewport({ ratio: 1 });
    await expect(track).toHaveCSS("visibility", "visible");
    expect(await page.evaluate(() => window.scrollY)).toBe(readerY);
  }
});

test("leaves no text pixels at the sidebar boundary after a collapse", async ({
  page,
}) => {
  // Same fit-the-collapsed-tree contract as the re-measure test: after the
  // collapse below the whole tree fits, so the strip is scrollbar-free. The
  // viewport is calibrated by collapsing the subtree once, growing the
  // viewport until that end state fits, then deep-linking again to restore
  // the expanded, scrolled-under-sticky-rows state the shot starts from.
  await page.setViewportSize({ width: 1280, height: 900 });
  await waitForTreePage(page, deepFile);
  await page.locator(`[data-tree-path="${level1}"]`).click();
  await expect(page.locator(`[data-tree-path="${level2a}"]`)).toBeHidden();
  await fitCollapsedTreeInView(page);
  await waitForTreePage(page, deepFile);
  await expect(page.locator(`[data-tree-path="${level3}"]`)).toBeVisible();

  // Also check the top-of-tree case against the shared screenshot.
  await page.evaluate(() => {
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    if (viewport instanceof HTMLElement) {
      viewport.scrollTop = 0;
    }
  });
  await page.locator(`[data-tree-path="${level1}"]`).click();
  await expect(page.locator(`[data-tree-path="${level2a}"]`)).toBeHidden();
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
      }),
  );

  // A 24px vertical strip spanning the sidebar's right boundary, below the
  // reader toolbar: deliberately text-free in this state so the baseline stays
  // stable across platforms. The strip height is a fixed constant capped at
  // the viewport — spanning the whole (fixture-count-dependent) viewport would
  // re-couple the baseline's dimensions to the number of sidebar rows.
  const STRIP_HEIGHT = 1024;
  const clip = await page.evaluate((height) => {
    const sidebar = document.querySelector('[data-slot="sidebar-container"]');
    const tree = document.querySelector('[aria-label="Markdown 文件树"]');
    const viewport = tree?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    if (
      !(sidebar instanceof HTMLElement) ||
      !(viewport instanceof HTMLElement)
    ) {
      throw new Error("sidebar boundary was not rendered");
    }
    const sidebarRect = sidebar.getBoundingClientRect();
    const viewportRect = viewport.getBoundingClientRect();
    return {
      x: sidebarRect.right - 8,
      y: viewportRect.top + 4,
      width: 24,
      height: Math.min(viewportRect.height - 8, height),
    };
  }, STRIP_HEIGHT);

  await expect(page).toHaveScreenshot("sidebar-boundary-strip.png", {
    clip,
    animations: "allow",
    caret: "hide",
    maxDiffPixels: 0,
  });
});
