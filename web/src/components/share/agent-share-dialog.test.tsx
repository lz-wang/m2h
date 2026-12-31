import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";

import * as api from "@/api";
import * as clipboard from "@/lib/clipboard";
import { AgentShareDialog } from "./agent-share-dialog";

const item: api.AnnotationItem = {
  id: "id",
  authorId: "a",
  authorName: "private name",
  mine: true,
  color: "amber",
  quote: "段落",
  comment: "请补充示例",
  documentHash: "old",
  selector: {
    quote: { exact: "段落", prefix: "", suffix: "" },
    position: { start: 0, end: 2 },
    version: 1,
  },
  createdAt: 1,
  updatedAt: 2,
};

function setup(resolved?: api.AnnotationItem[]) {
  const user = userEvent.setup();
  const copy = vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
  const list = vi.spyOn(api, "listAnnotations").mockResolvedValue([
    item,
    {
      ...item,
      id: "orphan",
      comment: "失效评论",
      selector: {
        ...item.selector,
        quote: { ...item.selector.quote, exact: "已删除" },
      },
    },
  ]);
  const getDocument = vi.fn<api.PreviewAPI["getDocument"]>(async (path) => ({
    path,
    title: "title",
    html: "<p>段落</p>",
    toc: [],
    frontmatter: null,
    documentHash: "new",
  }));
  const onClose = vi.fn<() => void>();
  const onStatus = vi.fn<(message: string) => void>();
  render(
    <AgentShareDialog
      target={{ kind: "file", path: "r1/guide.md" }}
      authenticated
      resolved={resolved}
      getDocument={getDocument}
      onClose={onClose}
      onStatus={onStatus}
    />,
  );
  return {
    user,
    copy,
    list,
    getDocument,
    onClose,
    onStatus,
    checkbox: screen.getByRole("checkbox"),
    button: screen.getByRole("button", { name: "复制指令" }),
    preview: screen.getByRole<HTMLTextAreaElement>("textbox", {
      name: "Agent 指令",
    }),
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

it("excludes even loaded annotations by default and copies exactly the preview", async () => {
  const {
    user,
    copy,
    list,
    getDocument,
    onStatus,
    onClose,
    checkbox,
    button,
    preview,
  } = setup([item]);
  expect(checkbox).toHaveProperty("checked", false);
  const prompt = preview.value;
  expect(prompt).toContain("m2h kb read --remote wiki 'r1/guide.md'");
  expect(prompt).not.toMatch(/段落|请补充|private name|Bearer|--root/);
  await user.click(checkbox);
  expect(preview.value).toContain(item.comment);
  await user.click(checkbox);
  await user.click(button);
  expect(copy).toHaveBeenCalledWith(prompt);
  expect(onClose).toHaveBeenCalledOnce();
  expect(onStatus).toHaveBeenCalledWith("已复制 Agent 指令");
  expect(list).not.toHaveBeenCalled();
  expect(getDocument).not.toHaveBeenCalled();
});

it("only resolves the clicked document on opt-in and excludes orphaned comments", async () => {
  const { user, copy, list, getDocument, checkbox, button, preview } = setup();
  expect(list).not.toHaveBeenCalled();
  await user.click(checkbox);
  await waitFor(() => expect(preview.value).toContain(item.comment));
  expect(list).toHaveBeenCalledWith("r1/guide.md", expect.any(AbortSignal));
  expect(getDocument).toHaveBeenCalledWith(
    "r1/guide.md",
    expect.any(AbortSignal),
  );
  expect(preview.value).toContain("段落");
  expect(preview.value).not.toMatch(/失效评论|private name|Bearer/);
  await user.click(button);
  expect(copy).toHaveBeenCalledWith(preview.value);
});

it("recovers after a failed request or clipboard denial", async () => {
  const { user, copy, list, getDocument, onClose, checkbox, button, preview } =
    setup();
  list
    .mockRejectedValueOnce(new Error("unavailable"))
    .mockResolvedValueOnce([]);
  await user.click(checkbox);
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(checkbox).toHaveProperty("checked", false);
  await user.click(checkbox);
  expect(await screen.findByText("暂无可定位的标注")).toBeTruthy();
  expect(checkbox).toHaveProperty("disabled", true);
  expect(getDocument).not.toHaveBeenCalled();
  copy.mockResolvedValue(false);
  await user.click(button);
  expect(await screen.findByText("请手动复制上方指令。")).toBeTruthy();
  expect(document.activeElement).toBe(preview);
  expect(preview.selectionEnd - preview.selectionStart).toBe(
    preview.value.length,
  );
  expect(onClose).not.toHaveBeenCalled();
});
