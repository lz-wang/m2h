import { JSDOM } from "jsdom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import type { DocumentResponse } from "../api";
import {
  openPrintPreview,
  type PreparedPrint,
  preparePrintDocument,
  printPageURL,
  supportsPrintPageNumbers,
} from "./print-document";
import { renderRichContent } from "./render-rich-content";

vi.mock("./render-rich-content", () => ({
  renderRichContent: vi.fn<typeof renderRichContent>(),
}));

// Vitest replaces CSS imports (including ?inline) with empty strings; stub
// the sheet so the injection assertions below observe the real code path.
vi.mock("./print-document.css?inline", () => ({ default: "/*print-styles*/" }));

const rich = vi.mocked(renderRichContent);

function source(html: string, title = "Guide"): DocumentResponse {
  return {
    path: "guide.md",
    title,
    html,
    frontmatter: { entries: [{ key: "author", value: "m2h" }] },
    toc: [],
  };
}

function preparedDocument(html: string): PreparedPrint {
  // The happy path is exercised through preparePrintDocument below; these
  // openPrintPreview cases only need a ready-made article.
  return {
    article: (() => {
      const host = document.createElement("div");
      host.innerHTML = html;
      const article = document.createElement("article");
      article.className = "markdown-body";
      article.replaceChildren(...host.childNodes);
      return article;
    })(),
    warnings: [],
    wideTable: false,
  };
}

function printPopup(bodyId = "m2h-print-page") {
  const dom = new JSDOM(
    `<!doctype html><html><head></head><body id="${bodyId}"></body></html>`,
  );
  const popup = {
    closed: false,
    document: dom.window.document,
    focus: vi.fn<() => void>(),
    print: vi.fn<() => void>(),
    opener: {} as unknown,
  };
  Object.defineProperty(popup.document, "fonts", {
    value: { ready: Promise.resolve() },
    configurable: true,
  });
  return { dom, popup: popup as unknown as Window & typeof popup };
}

async function settleStylesheets(
  dom: JSDOM,
  event: "load" | "error",
): Promise<void> {
  for (let attempt = 0; attempt < 50; attempt++) {
    if (dom.window.document.head.querySelector("link[rel=stylesheet]")) break;
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  for (const link of dom.window.document.querySelectorAll<HTMLLinkElement>(
    "link[rel=stylesheet]",
  ))
    link.dispatchEvent(new dom.window.Event(event));
}

beforeEach(() => {
  rich.mockReset();
  rich.mockResolvedValue(undefined);
  document.documentElement.className = "";
  // jsdom ships no image decoder; default to the happy path so only the
  // explicit failure case reports a warning.
  Object.defineProperty(HTMLImageElement.prototype, "decode", {
    value: () => Promise.resolve(),
    configurable: true,
  });
});

afterEach(() => {
  document.documentElement.className = "";
  delete (HTMLImageElement.prototype as { decode?: unknown }).decode;
});

it("points the print entry at the dedicated UI page", () => {
  expect(printPageURL()).toContain("/ui/print.html");
});

it("detects margin-box support from the CSS parser", () => {
  // jsdom's CSSOM drops @page margin boxes, so the feature probe reports
  // unsupported here; the stubbed parser below models a browser that does.
  expect(supportsPrintPageNumbers()).toBe(false);
  const originalPage = globalThis.CSSPageRule;
  const originalSheet = globalThis.CSSStyleSheet;
  class FakePageRule {
    cssRules = [{}];
  }
  class FakeSheet {
    cssRules = [new FakePageRule()];
    replaceSync() {}
  }
  vi.stubGlobal("CSSPageRule", FakePageRule);
  vi.stubGlobal("CSSStyleSheet", FakeSheet);
  try {
    expect(supportsPrintPageNumbers()).toBe(true);
  } finally {
    vi.unstubAllGlobals();
    if (originalPage) globalThis.CSSPageRule = originalPage;
    if (originalSheet) globalThis.CSSStyleSheet = originalSheet;
  }
});

it("normalizes the title and expands details", async () => {
  const html = "<h2>Other</h2><details><summary>s</summary><p>x</p></details>";
  const result = await preparePrintDocument(
    source(html),
    new AbortController().signal,
  );
  const headings = result.article.querySelectorAll("h1");
  expect(headings).toHaveLength(1);
  expect(headings[0].textContent).toBe("Guide");
  expect(result.article.querySelector("details")?.open).toBe(true);
  expect(result.warnings).toEqual([]);
  expect(result.wideTable).toBe(false);
});

it("keeps a matching leading H1 untouched", async () => {
  const result = await preparePrintDocument(
    source("<h1>Guide</h1>"),
    new AbortController().signal,
  );
  expect(result.article.querySelectorAll("h1")).toHaveLength(1);
});

it("counts a decode failure as a preparation warning", async () => {
  Object.defineProperty(HTMLImageElement.prototype, "decode", {
    value: () => Promise.reject(new Error("broken")),
    configurable: true,
  });
  const result = await preparePrintDocument(
    source('<img src="broken.png" alt="x">'),
    new AbortController().signal,
  );
  expect(result.warnings).toEqual(["部分图片未能加载"]);
});

it("counts a rich-content failure as a preparation warning", async () => {
  rich.mockRejectedValue(new Error("runtime missing"));
  const result = await preparePrintDocument(
    source("<p>plain</p>"),
    new AbortController().signal,
  );
  expect(result.warnings).toEqual(["图表或公式所需的资源未能加载"]);
});

it("rejects promptly when the caller aborts", async () => {
  const controller = new AbortController();
  controller.abort(new Error("print cancelled"));
  await expect(
    preparePrintDocument(source("<p>x</p>"), controller.signal),
  ).rejects.toThrow("print cancelled");
});

it("removes lightbox controls and marks visual blocks for pagination", async () => {
  const result = await preparePrintDocument(
    source(
      '<figure><button class="m2h-lightbox-trigger">zoom</button><img src="a.png" alt="a"></figure>',
    ),
    new AbortController().signal,
  );
  expect(result.article.querySelector(".m2h-lightbox-trigger")).toBeNull();
  expect(
    result.article
      .querySelector("figure")
      ?.classList.contains("m2h-print-visual"),
  ).toBe(true);
});

it("records the intrinsic SVG geometry for the print stylesheet", async () => {
  const result = await preparePrintDocument(
    source('<svg viewBox="0 0 800 600"><rect width="1" height="1"/></svg>'),
    new AbortController().signal,
  );
  const svg = result.article.querySelector("svg");
  expect(svg).not.toBeNull();
  expect(svg?.style.getPropertyValue("--m2h-print-svg-width")).toBe("800px");
  expect(svg?.style.getPropertyValue("--m2h-print-svg-ratio")).toBe(
    String(800 / 600),
  );
});

it("flags wide tables by their widest row", async () => {
  const cells = (count: number) =>
    `<tr>${Array.from({ length: count }, (_, i) => `<td>c${i}</td>`).join("")}</tr>`;
  const wide = await preparePrintDocument(
    source(`<table><tbody>${cells(8)}</tbody></table>`),
    new AbortController().signal,
  );
  expect(wide.wideTable).toBe(true);
  const narrow = await preparePrintDocument(
    source(`<table><tbody>${cells(7)}</tbody></table>`),
    new AbortController().signal,
  );
  expect(narrow.wideTable).toBe(false);
});

it("opens the prepared article in the print page and calls print", async () => {
  const { dom, popup } = printPopup();
  const spy = vi.spyOn(window, "open");
  spy.mockReturnValue(popup);
  try {
    const doc = source("<h1>Guide</h1><p>Body</p>");
    const prepared = preparedDocument("<h1>Guide</h1><p>Body</p>");
    const promise = openPrintPreview(popup, doc, prepared, {
      hideFrontmatter: true,
      showPageNumbers: true,
      landscape: false,
    });
    await settleStylesheets(dom, "load");
    await promise;

    expect(popup.opener).toBeNull();
    expect(dom.window.document.title).toBe("Guide");
    expect(dom.window.document.documentElement.lang).toBe(
      document.documentElement.lang,
    );
    expect(dom.window.document.documentElement.className).toBe(
      "m2h-mode-light m2h-print",
    );
    const style = dom.window.document.querySelector("style");
    expect(style?.textContent).toContain("/*print-styles*/");
    expect(style?.textContent).toContain("@bottom-center");
    expect(style?.textContent).not.toContain("A4 landscape");
    const article = dom.window.document.body.querySelector(
      "article.markdown-body",
    );
    expect(article?.querySelector("p")?.textContent).toBe("Body");
    expect(popup.focus).toHaveBeenCalled();
    expect(popup.print).toHaveBeenCalled();
  } finally {
    spy.mockRestore();
  }
});

it("injects landscape paper and the frontmatter table on request", async () => {
  const { dom, popup } = printPopup();
  const spy = vi.spyOn(window, "open");
  spy.mockReturnValue(popup);
  try {
    const doc = source("<h1>Guide</h1>");
    const promise = openPrintPreview(
      popup,
      doc,
      preparedDocument("<h1>Guide</h1>"),
      {
        hideFrontmatter: false,
        showPageNumbers: false,
        landscape: true,
      },
    );
    await settleStylesheets(dom, "load");
    await promise;

    const style = dom.window.document.querySelector("style");
    expect(style?.textContent).toContain("A4 landscape");
    expect(style?.textContent).not.toContain("@bottom-center");
    const table = dom.window.document.body.querySelector<HTMLTableElement>(
      "table.m2h-print-frontmatter",
    );
    expect(table?.querySelector("caption")?.textContent).toBe("Frontmatter");
    const row = table?.rows[0];
    expect(row?.querySelector("th")?.textContent).toBe("author");
    expect(row?.querySelector("td")?.textContent).toBe("m2h");
  } finally {
    spy.mockRestore();
  }
});

it("loads the KaTeX stylesheet only when formulas are present", async () => {
  const katex = document.createElement("link");
  katex.rel = "stylesheet";
  katex.href = "/assets/katex.min.css";
  document.head.append(katex);
  const { dom, popup } = printPopup();
  const spy = vi.spyOn(window, "open");
  spy.mockReturnValue(popup);
  try {
    const withMath = preparedDocument('<p><span class="katex">x</span></p>');
    const promise = openPrintPreview(popup, source("<p>math</p>"), withMath, {
      hideFrontmatter: true,
      showPageNumbers: false,
      landscape: false,
    });
    await settleStylesheets(dom, "load");
    await promise;
    expect(
      dom.window.document.querySelectorAll("link[rel=stylesheet]"),
    ).toHaveLength(2);
  } finally {
    spy.mockRestore();
    katex.remove();
  }
});

it("fails the preview when a print stylesheet cannot load", async () => {
  const { dom, popup } = printPopup();
  const spy = vi.spyOn(window, "open");
  spy.mockReturnValue(popup);
  try {
    const promise = openPrintPreview(
      popup,
      source("<p>x</p>"),
      preparedDocument("<p>x</p>"),
      { hideFrontmatter: true, showPageNumbers: false, landscape: false },
    );
    await settleStylesheets(dom, "error");
    await expect(promise).rejects.toThrow("print stylesheet failed");
    expect(popup.print).not.toHaveBeenCalled();
  } finally {
    spy.mockRestore();
  }
});

it("rejects when the print page never identifies itself", async () => {
  const { popup } = printPopup("some-other-page");
  popup.closed = true;
  await expect(
    openPrintPreview(popup, source("<p>x</p>"), preparedDocument("<p>x</p>"), {
      hideFrontmatter: true,
      showPageNumbers: false,
      landscape: false,
    }),
  ).rejects.toThrow("print page did not load");
});
