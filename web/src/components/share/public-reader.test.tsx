import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";

import { PublicReader } from "./public-reader";

const id = "a".repeat(43);

afterEach(() => {
  vi.unstubAllGlobals();
});

it("loads only the shared document and provides reader controls", async () => {
  const request = vi.fn<typeof fetch>().mockResolvedValueOnce(
    new Response(
      JSON.stringify({
        filename: "guide.md",
        title: "Guide",
        html: '<h1 id="guide">Guide</h1><p>Public text.</p>',
        toc: [{ id: "guide", text: "Guide", level: 1 }],
      }),
    ),
  );
  vi.stubGlobal("fetch", request);
  render(<PublicReader id={id} />);
  const main = screen.getByRole("main");
  expect(await within(main).findByText("Public text.")).toBeTruthy();
  expect(
    await within(main).findByRole("navigation", { name: "文档目录" }),
  ).toBeTruthy();
  const toolbar = within(screen.getByRole("banner"));
  expect(
    toolbar
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label")),
  ).toEqual([
    "分享文档",
    "文档宽度：标准",
    "显示主题：跟随系统",
    "隐藏文档目录",
    "打开文档目录",
  ]);
  expect(request.mock.calls.map(([path]) => path)).toEqual([
    `/api/public/shares/${id}`,
  ]);
  expect(screen.queryByRole("button", { name: "设置" })).toBeNull();
});

it("retries a service failure and displays the resulting unavailable link", async () => {
  const request = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(new Response(null, { status: 500 }))
    .mockResolvedValueOnce(new Response(null, { status: 404 }));
  vi.stubGlobal("fetch", request);
  render(<PublicReader id={id} />);
  await userEvent.click(
    await screen.findByRole("button", { name: "重新加载" }),
  );
  expect(await screen.findByText("此分享链接不可用。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "分享文档" })).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("explains an invalid Frontmatter response", async () => {
  const request = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(new Response(null, { status: 422 }));
  vi.stubGlobal("fetch", request);
  render(<PublicReader id={id} />);
  expect(await screen.findByText(/分享文档的 Frontmatter 无效/)).toBeTruthy();
});

it("offers only print, copy and download and rechecks the link on export", async () => {
  const request = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(
      Response.json({
        filename: "guide.md",
        title: "Guide",
        html: "<p>Text</p>",
        toc: [],
      }),
    )
    .mockResolvedValueOnce(new Response("# raw"))
    .mockResolvedValueOnce(new Response(null, { status: 404 }));
  vi.stubGlobal("fetch", request);
  vi.stubGlobal("isSecureContext", true);
  const user = userEvent.setup();
  render(<PublicReader id={id} />);
  const trigger = await screen.findByRole("button", { name: "分享文档" });
  await user.click(trigger);
  expect(
    screen.getAllByRole("menuitem").map((item) => item.textContent),
  ).toEqual(["打印 / 另存为 PDF", "复制 Markdown 原文", "下载 Markdown 文件"]);
  await user.click(screen.getByText("复制 Markdown 原文"));
  expect(await screen.findByText("已复制 Markdown 原文")).toBeTruthy();
  expect(await navigator.clipboard.readText()).toBe("# raw");
  await user.click(trigger);
  await user.click(screen.getByText("下载 Markdown 文件"));
  expect(
    await screen.findByText("无法下载 Markdown 文件，请重试"),
  ).toBeTruthy();
  expect(request.mock.calls.map(([path]) => path)).toEqual([
    `/api/public/shares/${id}`,
    `/api/public/shares/${id}/raw`,
    `/api/public/shares/${id}/raw`,
  ]);
});
