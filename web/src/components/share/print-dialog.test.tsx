import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { DocumentResponse } from "../../api";
import type { PreparedPrint } from "../../lib/print-document";
import { PrintDialog } from "./print-dialog";

const printModule = vi.hoisted(() => ({
  prepare:
    vi.fn<
      (source: DocumentResponse, signal: AbortSignal) => Promise<PreparedPrint>
    >(),
  openPreview: vi.fn<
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
}));

vi.mock("../../lib/print-document", () => ({
  preparePrintDocument: printModule.prepare,
  openPrintPreview: printModule.openPreview,
  printPageURL: () => "/ui/print.html",
  supportsPrintPageNumbers: () => true,
}));

const doc: DocumentResponse = {
  path: "guide.md",
  title: "Guide",
  html: "<h1>Guide</h1>",
  frontmatter: { entries: [{ key: "author", value: "m2h" }] },
  toc: [],
};

function prepared(overrides: Partial<PreparedPrint> = {}): PreparedPrint {
  return {
    article: document.createElement("article"),
    warnings: [],
    wideTable: false,
    ...overrides,
  };
}

function popup(close = vi.fn<() => void>()): Window {
  return {
    closed: false,
    focus: vi.fn<() => void>(),
    print: vi.fn<() => void>(),
    close,
  } as unknown as Window;
}

let open: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  printModule.prepare.mockReset();
  printModule.openPreview.mockReset();
  printModule.prepare.mockResolvedValue(prepared());
  printModule.openPreview.mockResolvedValue(undefined);
  open = vi.spyOn(window, "open").mockReturnValue(popup());
});

afterEach(() => {
  open.mockRestore();
});

it("shows a preparation failure with a retry that re-prepares", async () => {
  printModule.prepare.mockRejectedValueOnce(new Error("boom"));
  const user = userEvent.setup();
  render(<PrintDialog document={doc} onClose={vi.fn<() => void>()} />);
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe("无法准备打印内容。");
  expect(
    screen.getByRole("button", { name: "重试", hidden: false }),
  ).toBeDefined();

  printModule.prepare.mockResolvedValue(prepared());
  await user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "打开打印预览" })).toBeDefined(),
  );
  expect(printModule.prepare).toHaveBeenCalledTimes(2);
});

it("reports preparation warnings but still allows printing", async () => {
  printModule.prepare.mockResolvedValue(
    prepared({ warnings: ["部分图片未能加载"] }),
  );
  render(<PrintDialog document={doc} onClose={vi.fn<() => void>()} />);
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe("部分图片未能加载。仍可继续打印。");
  expect(screen.getByRole("button", { name: "继续打印" })).toBeDefined();
});

it("explains when the browser blocks the print window", async () => {
  open.mockReturnValue(null);
  const onClose = vi.fn<() => void>();
  const user = userEvent.setup();
  render(<PrintDialog document={doc} onClose={onClose} />);
  await user.click(await screen.findByRole("button", { name: "打开打印预览" }));
  expect((await screen.findByRole("alert")).textContent).toBe(
    "浏览器阻止了打印窗口。请允许此站点打开弹出式窗口后重试。",
  );
  expect(printModule.openPreview).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
});

it("closes the popup and reports when the preview cannot open", async () => {
  printModule.openPreview.mockRejectedValue(new Error("stylesheet failed"));
  const close = vi.fn<() => void>();
  const blocked = popup(close);
  open.mockReturnValue(blocked);
  const onClose = vi.fn<() => void>();
  const user = userEvent.setup();
  render(<PrintDialog document={doc} onClose={onClose} />);
  await user.click(await screen.findByRole("button", { name: "打开打印预览" }));
  expect((await screen.findByRole("alert")).textContent).toBe(
    "无法打开打印预览。请重试。",
  );
  expect(close).toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  // The dialog itself stays open for another attempt.
  expect(screen.getByRole("button", { name: "打开打印预览" })).toBeDefined();
});

it("closes the dialog once the preview opens", async () => {
  const onClose = vi.fn<() => void>();
  const user = userEvent.setup();
  render(<PrintDialog document={doc} onClose={onClose} />);
  await user.click(await screen.findByRole("button", { name: "打开打印预览" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
  const [popupArg, documentArg, preparedArg, options] =
    printModule.openPreview.mock.calls[0];
  expect(popupArg).toBeDefined();
  expect(documentArg.path).toBe("guide.md");
  expect(preparedArg.wideTable).toBe(false);
  expect(options).toEqual({
    hideFrontmatter: true,
    showPageNumbers: true,
    landscape: false,
  });
});

it("offers landscape paper only for wide tables and forwards the choice", async () => {
  printModule.prepare.mockResolvedValue(prepared({ wideTable: true }));
  const user = userEvent.setup();
  render(<PrintDialog document={doc} onClose={vi.fn<() => void>()} />);
  const landscape = await screen.findByRole("checkbox", {
    name: "宽表格横向打印",
  });
  await user.click(landscape);
  await user.click(screen.getByRole("button", { name: "打开打印预览" }));
  await waitFor(() => expect(printModule.openPreview).toHaveBeenCalled());
  expect(printModule.openPreview.mock.calls[0][3].landscape).toBe(true);
});

it("keeps the preparation status bottom-left without resizing the dialog", async () => {
  render(<PrintDialog document={doc} onClose={vi.fn<() => void>()} />);
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("正在准备打印内容…");
  // The status shares the footer row with the action buttons and sits to
  // their left, instead of occupying its own line above them.
  const footer = status.parentElement;
  expect(footer?.firstElementChild).toBe(status);
  expect(footer?.className).toContain("justify-between");
  expect(footer?.lastElementChild?.textContent).toContain("取消");
  // Once preparation finishes the text goes away but the slot stays in the
  // DOM, so the footer keeps its height and the dialog does not resize.
  await waitFor(() => expect(status.textContent).toBe(""));
  expect(screen.getByRole("status")).toBe(status);
});

it("omits the frontmatter toggle when the document has none", async () => {
  printModule.prepare.mockResolvedValue(prepared());
  render(
    <PrintDialog
      document={{ ...doc, frontmatter: null }}
      onClose={vi.fn<() => void>()}
    />,
  );
  await screen.findByRole("button", { name: "打开打印预览" });
  expect(
    screen.queryByRole("checkbox", { name: "隐藏 Frontmatter" }),
  ).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "宽表格横向打印" })).toBeNull();
});
