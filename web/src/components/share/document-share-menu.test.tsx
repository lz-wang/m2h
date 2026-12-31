import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { DocumentResponse, PreviewAPI } from "../../api";
import * as api from "../../api";
import * as clipboard from "../../lib/clipboard";
import type { PreparedPrint } from "../../lib/print-document";
import { DocumentShareMenu } from "./document-share-menu";

const printModule = vi.hoisted(() => ({
  prepare:
    vi.fn<
      (source: DocumentResponse, signal: AbortSignal) => Promise<PreparedPrint>
    >(),
}));

vi.mock("../../lib/print-document", () => ({
  preparePrintDocument: printModule.prepare,
  openPrintPreview: vi.fn<
    (
      popup: Window,
      source: DocumentResponse,
      prepared: PreparedPrint,
      options: {
        hideFrontmatter: boolean;
        showPageNumbers: boolean;
        landscape: boolean;
      },
    ) => Promise<void>
  >(),
  printPageURL: () => "/ui/print.html",
  supportsPrintPageNumbers: () => true,
}));

const doc: DocumentResponse = {
  path: "notes/guide.md",
  title: "Guide",
  html: "<h1>Guide</h1>",
  frontmatter: null,
  toc: [],
  documentRef: { rootId: "root", path: "notes/guide.md" },
};

const getMarkdown = vi.fn<PreviewAPI["getMarkdown"]>(async () => "# raw");

let createObjectURL: ReturnType<typeof vi.spyOn>;
let getMarkdownFile: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  getMarkdown.mockReset();
  getMarkdown.mockResolvedValue("# raw");
  printModule.prepare.mockReset();
  printModule.prepare.mockResolvedValue({
    article: document.createElement("article"),
    warnings: [],
    wideTable: false,
  });
  createObjectURL = vi
    .spyOn(URL, "createObjectURL")
    .mockReturnValue("blob:mock");
  vi.spyOn(URL, "revokeObjectURL").mockReturnValue();
  getMarkdownFile = vi
    .spyOn(api, "getMarkdownFile")
    .mockResolvedValue(new Blob(["# raw"], { type: "text/markdown" }));
});

afterEach(() => {
  vi.restoreAllMocks();
});

async function openMenu(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "分享文档" }));
}

it("copies the raw Markdown through the clipboard", async () => {
  vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "复制 Markdown 原文" }),
  );
  expect(onStatus).toHaveBeenCalledWith("已复制 Markdown 原文");
});

it("falls back to a manual copy dialog when the clipboard refuses", async () => {
  vi.spyOn(clipboard, "copyText").mockResolvedValue(false);
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "复制 Markdown 原文" }),
  );
  const area = (await screen.findByRole("textbox", {
    name: "Markdown 原文",
  })) as HTMLTextAreaElement;
  expect(area.value).toBe("# raw");
  expect(onStatus).not.toHaveBeenCalledWith("已复制 Markdown 原文");
});

it("reports a failed copy request", async () => {
  getMarkdown.mockRejectedValue(new Error("network"));
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "复制 Markdown 原文" }),
  );
  expect(onStatus).toHaveBeenCalledWith("无法复制 Markdown 原文，请重试");
});

it("copies the document's root-relative path", async () => {
  vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "复制 Markdown 路径" }),
  );
  expect(clipboard.copyText).toHaveBeenCalledWith("notes/guide.md");
  expect(onStatus).toHaveBeenCalledWith("已复制 Markdown 路径");
});

it("offers the entire path for manual copying after failure", async () => {
  vi.spyOn(clipboard, "copyText").mockResolvedValue(false);
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "复制 Markdown 路径" }),
  );
  const field = await screen.findByRole<HTMLTextAreaElement>("textbox", {
    name: "Markdown 路径",
  });
  expect(field.value).toBe(doc.path);
  expect(screen.getByText(/自动复制失败.*手动复制/)).toBeTruthy();
  expect(onStatus).not.toHaveBeenCalled();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("downloads the original file via a blob link", async () => {
  const blob = new Blob(["# raw"], { type: "text/markdown" });
  getMarkdownFile.mockResolvedValue(blob);
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "下载 Markdown 文件" }),
  );
  expect(getMarkdownFile).toHaveBeenCalledWith(
    "notes/guide.md",
    expect.any(AbortSignal),
  );
  expect(createObjectURL).toHaveBeenCalledWith(blob);
  expect(click).toHaveBeenCalled();
  expect(onStatus).toHaveBeenCalledWith("已开始下载 Markdown 文件");
});

it("reports a failed download request", async () => {
  getMarkdownFile.mockRejectedValue(new Error("network"));
  const onStatus = vi.fn<(message: string) => void>();
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={onStatus}
    />,
  );
  await openMenu(user);
  await user.click(
    screen.getByRole("menuitem", { name: "下载 Markdown 文件" }),
  );
  expect(onStatus).toHaveBeenCalledWith("无法下载 Markdown 文件，请重试");
});

it("opens the print dialog from the menu", async () => {
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={vi.fn<(message: string) => void>()}
    />,
  );
  await openMenu(user);
  await user.click(screen.getByRole("menuitem", { name: "打印 / 另存为 PDF" }));
  expect(
    await screen.findByRole("dialog", { name: "打印 / 另存为 PDF" }),
  ).toBeDefined();
  expect(printModule.prepare).toHaveBeenCalledWith(
    doc,
    expect.any(AbortSignal),
  );
});

it("orders public sharing and print above the markdown exports", async () => {
  const user = userEvent.setup();
  render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={vi.fn<(message: string) => void>()}
    />,
  );
  await openMenu(user);
  const items = screen.getAllByRole("menuitem");
  expect(items.map((item) => item.textContent)).toEqual([
    "公开分享文档",
    "分享给 Agent",
    "打印 / 另存为 PDF",
    "复制 Markdown 原文",
    "复制 Markdown 路径",
    "下载 Markdown 文件",
  ]);
});

it("shows the share entry only when shares are enabled", async () => {
  const user = userEvent.setup();
  const { rerender } = render(
    <DocumentShareMenu
      document={doc}
      sharesEnabled
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={vi.fn<(message: string) => void>()}
    />,
  );
  await openMenu(user);
  expect(screen.getByRole("menuitem", { name: "公开分享文档" })).toBeDefined();
  await user.keyboard("{Escape}");

  rerender(
    <DocumentShareMenu
      document={doc}
      sharesEnabled={false}
      getMarkdown={getMarkdown}
      onShareAgent={vi.fn<() => void>()}
      onStatus={vi.fn<(message: string) => void>()}
    />,
  );
  await openMenu(user);
  expect(screen.queryByRole("menuitem", { name: "公开分享文档" })).toBeNull();
});
