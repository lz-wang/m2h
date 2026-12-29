import DOMPurify from "dompurify";

import type { DocumentResponse } from "../api";
import { appPath } from "./base-path";
import printStyles from "./print-document.css?inline";
import { renderRichContent } from "./render-rich-content";

const pageNumbers =
  '@page { @bottom-center { content: counter(page) "/" counter(pages); font: 10pt sans-serif; } }';

// Landscape paper for wide tables. @page rules cannot be scoped by a
// selector, so the sheet orientation — and the tighter visual-height budget
// that goes with the shorter page — is injected as extra CSS instead.
const landscapePage = `@page { size: A4 landscape; }
html { --m2h-print-visual-height: 165mm; }
html .markdown-body figure.m2h-print-visual { --m2h-print-visual-height: 150mm; }`;

export function supportsPrintPageNumbers(): boolean {
  try {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(pageNumbers);
    const page = sheet.cssRules[0];
    return page instanceof CSSPageRule && page.cssRules.length > 0;
  } catch {
    return false;
  }
}

export interface PreparedPrint {
  article: HTMLElement;
  warnings: string[];
  // A table this wide cannot stay readable on A4 portrait even with every
  // cell wrapped; the dialog offers landscape paper when it is present.
  wideTable: boolean;
}

// Decode eager images in the isolated article, including offscreen tab
// panels. A single deadline bounds both slow images and runtime downloads.
export async function preparePrintDocument(
  source: DocumentResponse,
  signal: AbortSignal,
): Promise<PreparedPrint> {
  const article = document.createElement("article");
  article.className = "markdown-body";
  article.append(
    DOMPurify.sanitize(source.html, {
      RETURN_DOM_FRAGMENT: true,
      FORBID_TAGS: ["style", "link", "iframe", "form"],
    }),
  );
  const first = article.firstElementChild;
  if (first?.tagName !== "H1" || first.textContent?.trim() !== source.title) {
    const title = document.createElement("h1");
    title.textContent = source.title;
    article.prepend(title);
  }

  for (const details of article.querySelectorAll("details"))
    details.open = true;
  const warnings = new Set<string>();
  const deadline = AbortSignal.timeout(15_000);
  const active = AbortSignal.any([signal, deadline]);
  const images = [...article.querySelectorAll("img")];
  const prepareImages = images.map(async (image) => {
    image.loading = "eager";
    try {
      await image.decode();
    } catch {
      if (!active.aborted) warnings.add("部分图片未能加载");
    }
  });
  const rich = renderRichContent(article, {
    mode: "light",
    printing: true,
    isCurrent: () => !active.aborted,
    onVisualError: (message) => warnings.add(message),
  }).catch(() => {
    if (!active.aborted) warnings.add("图表或公式所需的资源未能加载");
  });
  await untilAborted(Promise.all([...prepareImages, rich]), active).catch(
    () => {
      signal.throwIfAborted();
      warnings.add("部分图片、图表或公式准备超时");
    },
  );

  // Only the Markdown article is exported. Also remove rich-content controls
  // and keep visual blocks together independently of surrounding prose.
  for (const control of article.querySelectorAll(".m2h-lightbox-trigger")) {
    control.remove();
  }
  for (const visual of article.querySelectorAll(
    "img, .m2h-rich-visual-frame, svg:not(svg svg):not(.markdown-alert-title svg):not(.m2h-rich-visual-frame svg):not(.katex svg)",
  )) {
    const figure = visual.closest("figure");
    const block =
      figure?.querySelectorAll("img, svg:not(svg svg)").length === 1
        ? figure
        : (visual.closest("picture") ?? visual);
    block.classList.add("m2h-print-visual");
  }
  for (const visual of article.querySelectorAll<HTMLElement | SVGElement>(
    "img, svg.m2h-print-visual, .m2h-print-visual svg:not(svg svg)",
  )) {
    for (const property of ["width", "height", "max-width", "max-height"]) {
      visual.style.removeProperty(property);
    }
    if (visual instanceof SVGSVGElement) {
      const { width, height } = visual.viewBox.baseVal;
      if (width > 0 && height > 0) {
        visual.style.setProperty("--m2h-print-svg-width", `${width}px`);
        visual.style.setProperty(
          "--m2h-print-svg-ratio",
          String(width / height),
        );
      }
    }
  }
  const wideTable = [...article.querySelectorAll("table")].some((table) =>
    [...table.rows].some((row) => row.cells.length >= 8),
  );
  return { article, warnings: [...warnings], wideTable };
}

// Abort waiting promptly even when a browser resource has not settled yet.
function untilAborted<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      work.catch(() => {});
      reject(signal.reason);
      return;
    }
    signal.addEventListener("abort", onAbort, { once: true });
    function onAbort() {
      reject(signal.reason);
    }
    void work.then(resolve, reject).finally(() => {
      signal.removeEventListener("abort", onAbort);
    });
  });
}

export function printPageURL(): string {
  return appPath("/ui/print.html");
}

async function waitForPrintPage(popup: Window): Promise<Document> {
  const deadline = performance.now() + 5_000;
  while (!popup.closed && performance.now() < deadline) {
    const target = popup.document;
    if (
      target.body?.id === "m2h-print-page" &&
      target.readyState === "complete"
    ) {
      return target;
    }
    await new Promise<void>((resolve) => window.setTimeout(resolve, 50));
  }
  throw new Error("print page did not load");
}

export async function openPrintPreview(
  popup: Window,
  source: DocumentResponse,
  prepared: PreparedPrint,
  options: {
    hideFrontmatter: boolean;
    showPageNumbers: boolean;
    landscape: boolean;
  },
): Promise<void> {
  const target = await waitForPrintPage(popup);
  popup.opener = null;
  target.title = source.title;
  target.documentElement.lang = document.documentElement.lang;
  target.documentElement.className = "m2h-mode-light m2h-print";

  const markdownStyles =
    document.querySelector<HTMLLinkElement>("#m2h-markdown-styles")?.href ??
    new URL(appPath("/ui/markdown.css"), window.location.href).href;
  const katexStyles = [
    ...document.querySelectorAll<HTMLLinkElement>('link[rel="stylesheet"]'),
  ].find((link) =>
    new URL(link.href).pathname.endsWith("/katex.min.css"),
  )?.href;
  const styles = [markdownStyles];
  if (katexStyles && prepared.article.querySelector(".katex"))
    styles.push(katexStyles);
  const stylesReady = styles.map(
    (href) =>
      new Promise<void>((resolve, reject) => {
        const link = target.createElement("link");
        link.rel = "stylesheet";
        link.href = href;
        link.onload = () => resolve();
        link.onerror = () => reject(new Error("print stylesheet failed"));
        target.head.append(link);
      }),
  );
  const style = target.createElement("style");
  style.textContent =
    printStyles +
    (options.landscape ? landscapePage : "") +
    (options.showPageNumbers ? pageNumbers : "");
  target.head.append(style);

  const article = target.importNode(prepared.article, true);
  if (!options.hideFrontmatter && source.frontmatter?.entries.length) {
    const table = target.createElement("table");
    table.className = "m2h-print-frontmatter";
    const caption = table.createCaption();
    caption.textContent = "Frontmatter";
    const body = table.createTBody();
    for (const entry of source.frontmatter.entries) {
      const row = body.insertRow();
      const label = target.createElement("th");
      label.scope = "row";
      label.textContent = entry.key;
      row.append(label);
      row.insertCell().textContent = entry.value;
    }
    article.firstElementChild?.after(table);
  }
  target.body.replaceChildren(article);

  const deadline = AbortSignal.timeout(10_000);
  await untilAborted(Promise.all(stylesReady), deadline);
  const images = [...article.querySelectorAll("img")];
  await untilAborted(
    Promise.allSettled([
      ...images.map((image) => image.decode()),
      target.fonts.ready,
    ]),
    deadline,
  ).catch(() => {});
  if (!popup.closed) {
    popup.focus();
    popup.print();
  }
}
