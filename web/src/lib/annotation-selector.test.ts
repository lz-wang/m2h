import { beforeEach, describe, expect, it } from "vitest";

import {
  codePointsBefore,
  selectorFromRange,
  TextIndex,
  utf16OffsetAt,
} from "./annotation-selector";

function mountBody(html: string): HTMLElement {
  const root = document.createElement("article");
  root.innerHTML = html;
  document.body.append(root);
  return root;
}

beforeEach(() => {
  document.body.replaceChildren();
});

describe("code point helpers", () => {
  it("counts code points before a UTF-16 offset, pairing surrogates", () => {
    // "a😀b": a=1 unit, emoji=2 units, b=1 unit.
    const data = "a\u{1F600}b";
    expect(codePointsBefore(data, 0)).toBe(0);
    expect(codePointsBefore(data, 1)).toBe(1);
    expect(codePointsBefore(data, 2)).toBe(2); // boundary inside the pair snaps after it
    expect(codePointsBefore(data, 3)).toBe(2);
    expect(codePointsBefore(data, 4)).toBe(3);
    expect(utf16OffsetAt(data, 0)).toBe(0);
    expect(utf16OffsetAt(data, 1)).toBe(1);
    expect(utf16OffsetAt(data, 2)).toBe(3);
    expect(utf16OffsetAt(data, 3)).toBe(4);
  });
});

describe("TextIndex", () => {
  it("anchors badge and superscript text inside a definition list", () => {
    const root = mountBody(
      '<dl><dt>面积 m<sup>2</sup></dt><dd><span class="m2h-badge m2h-badge-blue">待核对</span></dd></dl>',
    );
    const index = new TextIndex(root);
    for (const [start, end, exact] of [
      [0, 5, "面积 m2"],
      [5, 8, "待核对"],
    ] as const) {
      const range = index.rangeFromSpan({ start, end });
      if (!range) throw new Error("missing text range");
      expect(selectorFromRange(index, range)).toMatchObject({
        position: { start, end },
        quote: { exact },
      });
    }
  });

  it("concatenates content text in DOM order, skipping decorations and generated visuals", () => {
    const root = mountBody(
      '<h2 id="section">存储</h2>' +
        "<p>建议使用 SQLite 作为持久化存储。</p>" +
        '<span data-m2h-decor="code-copy">Copy</span>' +
        '<span class="katex">ignored math</span>' +
        "<svg><text>icon</text></svg>" +
        "<p>结尾。</p>",
    );
    const index = new TextIndex(root);
    expect(index.text).toBe("存储建议使用 SQLite 作为持久化存储。结尾。");
    expect(index.length).toBe(index.text.length); // all BMP here
  });

  it("measures emoji as single code points across node boundaries", () => {
    const root = mountBody("<p>a\u{1F600}b</p><p>c</p>");
    const index = new TextIndex(root);
    expect(index.length).toBe(4);
    expect(index.slice(1, 2)).toBe("\u{1F600}");
    expect(index.slice(2, 4)).toBe("bc");
  });

  it("maps DOM ranges to spans and back", () => {
    const root = mountBody("<p>第一段。</p><p>第二段正文。</p>");
    const index = new TextIndex(root);
    const first = root.querySelectorAll("p")[0]?.firstChild as Text;
    const second = root.querySelectorAll("p")[1]?.firstChild as Text;
    const range = document.createRange();
    range.setStart(first, 3);
    range.setEnd(second, 4);
    const span = index.spanFromRange(range);
    expect(span).toEqual({ start: 3, end: 8 });
    const back = index.rangeFromSpan({ start: 3, end: 8 });
    expect(back).not.toBeNull();
    expect(back?.toString()).toBe("。第二段正");
  });

  it("keeps both boundaries inside a cell when adjacent rows move", () => {
    const root = mountBody(
      "<table><tbody><tr><td>允许</td></tr><tr><td><em>允</em>许</td></tr><tr><td>允许</td></tr></tbody></table>",
    );
    const index = new TextIndex(root);
    const rows = root.querySelectorAll("tr");
    const cell = rows[1].cells[0];
    rows[0].parentElement?.append(rows[1], rows[0]);

    const range = index.rangeFromSpan({ start: 2, end: 4 });
    expect(range?.toString()).toBe("允许");
    expect(range?.startContainer.parentElement?.closest("td")).toBe(cell);
    expect(range?.endContainer.parentElement).toBe(cell);
    if (!range) throw new Error("missing cell range");
    expect(selectorFromRange(index, range)?.position).toEqual({
      start: 2,
      end: 4,
    });
  });

  it("rejects ranges touching excluded regions", () => {
    const root = mountBody('<p>正文</p><span data-m2h-decor="x">装饰</span>');
    const index = new TextIndex(root);
    const decoration = root.querySelector("span")?.firstChild as Text;
    const range = document.createRange();
    range.selectNodeContents(decoration);
    expect(index.spanFromRange(range)).toBeNull();
  });

  it("rejects collapsed and out-of-body ranges", () => {
    const root = mountBody("<p>正文内容</p>");
    const index = new TextIndex(root);
    const text = root.querySelector("p")?.firstChild as Text;
    const collapsed = document.createRange();
    collapsed.setStart(text, 1);
    collapsed.setEnd(text, 1);
    expect(index.spanFromRange(collapsed)).toBeNull();

    const outside = document.createElement("p");
    outside.textContent = "outside";
    document.body.append(outside);
    const foreign = document.createRange();
    foreign.selectNodeContents(outside.firstChild as Text);
    expect(index.spanFromRange(foreign)).toBeNull();
  });

  it("finds every occurrence of a quote", () => {
    const root = mountBody("<p>重复 重复 重复</p>");
    const index = new TextIndex(root);
    expect(index.findAll("重复")).toEqual([0, 3, 6]);
  });
  it("finds overlapping Unicode quotes and preserves offsets across text nodes", () => {
    const index = new TextIndex(mountBody("<p>甲😀<em>😀😀</em>甲</p>"));
    expect(index.findAll("😀😀")).toEqual([1, 2]);
    expect(index.findAll("甲")).toEqual([0, 4]);
    expect(index.slice(1, 4)).toBe("😀😀😀");
    expect(index.slice(4, 5)).toBe("甲");
    expect(index.rangeFromSpan({ start: 1, end: 4 })?.toString()).toBe(
      "😀😀😀",
    );
  });
});

describe("selectorFromRange", () => {
  it("builds a versioned selector with quote, context and heading", () => {
    const root = mountBody(
      '<h2 id="storage">存储方案</h2>' +
        "<p>建议使用 SQLite 作为持久化存储，并定期备份。</p>",
    );
    const index = new TextIndex(root);
    const paragraph = root.querySelectorAll("p")[0]?.firstChild as Text;
    const range = document.createRange();
    range.setStart(paragraph, 2);
    range.setEnd(paragraph, 11);
    const selector = selectorFromRange(index, range);
    expect(selector).not.toBeNull();
    expect(selector?.version).toBe(1);
    expect(selector?.quote.exact).toBe("使用 SQLite");
    expect(selector?.quote.prefix.endsWith("建议")).toBe(true);
    expect(selector?.quote.suffix.startsWith(" 作为")).toBe(true);
    // The heading text precedes the paragraph in the canonical text.
    expect(selector?.position).toEqual({ start: 6, end: 15 });
    expect(selector?.headingId).toBe("storage");
  });

  it("returns null for whitespace-only selections", () => {
    const root = mountBody("<p>词 词</p>");
    const index = new TextIndex(root);
    const text = root.querySelector("p")?.firstChild as Text;
    const range = document.createRange();
    range.setStart(text, 1);
    range.setEnd(text, 2);
    expect(selectorFromRange(index, range)).toBeNull();
  });

  it("captures tab and block hints inside enhanced structures", () => {
    const root = mountBody(
      '<div class="m2h-tabbed-set">' +
        '<div class="m2h-tabbed-panel" data-m2h-tab-id="tab-2"><p>面板正文</p></div>' +
        "</div>" +
        "<blockquote><p>引用正文</p></blockquote>",
    );
    const index = new TextIndex(root);
    const panelText = root.querySelector(".m2h-tabbed-panel p")
      ?.firstChild as Text;
    const panelRange = document.createRange();
    panelRange.selectNodeContents(panelText);
    const panelSelector = selectorFromRange(index, panelRange);
    expect(panelSelector?.tabId).toBe("tab-2");

    const quoteText = root.querySelector("blockquote p")?.firstChild as Text;
    const quoteRange = document.createRange();
    quoteRange.selectNodeContents(quoteText);
    const quoteSelector = selectorFromRange(index, quoteRange);
    expect(quoteSelector?.blockHint).toBe("blockquote");
  });

  it("rejects selections spanning multiple blocks (paragraphs)", () => {
    const root = mountBody("<p>第一段的正文</p><p>第二段的正文</p>");
    const index = new TextIndex(root);
    const first = root.querySelectorAll("p")[0]?.firstChild as Text;
    const second = root.querySelectorAll("p")[1]?.firstChild as Text;
    const range = document.createRange();
    range.setStart(first, 0);
    range.setEnd(second, 4);
    expect(selectorFromRange(index, range)).toBeNull();
  });

  it("rejects selections spanning table cells", () => {
    const root = mountBody(
      "<table><tbody><tr><td>单元格甲</td><td>单元格乙</td></tr></tbody></table>",
    );
    const index = new TextIndex(root);
    const cells = root.querySelectorAll("td");
    const first = cells[0]?.firstChild as Text;
    const second = cells[1]?.firstChild as Text;
    const range = document.createRange();
    range.setStart(first, 0);
    range.setEnd(second, 3);
    expect(selectorFromRange(index, range)).toBeNull();
  });

  it("rejects selections whose visible text crosses excluded regions", () => {
    // The endpoints are plain content text, but the range's own text runs
    // through a KaTeX render — the canonical slice and the browser's
    // selection text disagree, and such a span cannot round-trip.
    const root = mountBody(
      '<p>正文起点</p><span class="katex">rendered math</span><p>正文终点</p>',
    );
    const index = new TextIndex(root);
    const first = root.querySelectorAll("p")[0]?.firstChild as Text;
    const last = root.querySelectorAll("p")[1]?.firstChild as Text;
    const range = document.createRange();
    range.setStart(first, 0);
    range.setEnd(last, 4);
    expect(selectorFromRange(index, range)).toBeNull();
  });

  it("accepts multi-node inline selections inside one block", () => {
    // Bold and inline code split one paragraph into several text nodes;
    // one logical block, one annotation.
    const root = mountBody(
      "<p>普通<strong>加粗</strong><code>代码</code>结尾</p>",
    );
    const index = new TextIndex(root);
    const paragraph = root.querySelector("p") as HTMLElement;
    const first = paragraph.firstChild as Text;
    const last = paragraph.lastChild as Text;
    const range = document.createRange();
    range.setStart(first, 0);
    range.setEnd(last, 2);
    const selector = selectorFromRange(index, range);
    expect(selector).not.toBeNull();
    expect(selector?.quote.exact).toBe("普通加粗代码结尾");
  });
});
