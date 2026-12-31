import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { jsonBody } from "@/test/request";
import { DocumentEditor } from "./document-editor";

const hash = "sha256:" + "b".repeat(64);
const request = vi.fn<typeof fetch>();
const ref = { rootId: "identity", path: "intro.md" };
const content = "# Start\r\n";
const saved = vi.fn<() => Promise<void>>(async () => {});
function json(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
function button(name: string) {
  return screen.getByRole("button", { name });
}
async function open(canManage = true) {
  render(
    <DocumentEditor
      documentHash={hash}
      documentRef={ref}
      canManage={canManage}
      onSaved={saved}
    />,
  );
  await userEvent.click(button("编辑文档"));
}
beforeEach(() => {
  vi.stubGlobal("fetch", request);
  request.mockReset();
  saved.mockClear();
});

it("renders a sanitized preview and saves with the loaded hash and line endings", async () => {
  request
    .mockResolvedValueOnce(json({ content, hash }))
    .mockResolvedValueOnce(
      json({
        path: ref.path,
        title: "Preview",
        html: '<h1>Preview</h1><style>*{color:red}</style><a href="/evil">link</a><script>bad()</script>',
        frontmatter: null,
        toc: [],
      }),
    )
    .mockResolvedValueOnce(
      json({ verified: true, operation: { state: "committed" } }),
    );
  await open();
  const field = await screen.findByLabelText("Markdown 原文");
  fireEvent.change(field, { target: { value: "# Preview\n" } });
  await userEvent.click(button("预览"));
  const heading = await screen.findByText("Preview");
  expect(
    heading.closest("article")?.querySelector("style,script,a[href]"),
  ).toBeNull();
  await userEvent.click(button("保存"));
  await waitFor(() => expect(saved).toHaveBeenCalledOnce());
  expect(JSON.parse(jsonBody(request.mock.calls[2][1]?.body))).toEqual({
    rootId: ref.rootId,
    action: "apply",
    changes: [
      {
        action: "update",
        path: ref.path,
        content: "# Preview\r\n",
        expect: hash,
      },
    ],
  });
});

it("keeps drafts through rejected saves and requires explicit discard after conflicts", async () => {
  request
    .mockResolvedValueOnce(json({}, 503))
    .mockResolvedValueOnce(json({ content, hash }))
    .mockResolvedValueOnce(json({ verified: false }))
    .mockResolvedValueOnce(json({ error: "conflict" }, 409));
  await open();
  await userEvent.click(await screen.findByRole("button", { name: "重试" }));
  const field = (await screen.findByLabelText(
    "Markdown 原文",
  )) as HTMLTextAreaElement;
  fireEvent.change(field, { target: { value: "my changes" } });
  await userEvent.click(button("保存"));
  expect((await screen.findByRole("alert")).textContent).toContain("未能确认");
  await userEvent.click(button("保存"));
  expect((await screen.findByRole("alert")).textContent).toContain(
    "草稿已保留",
  );
  expect(field.value).toBe("my changes");
  expect((button("保存") as HTMLButtonElement).disabled).toBe(true);
  const confirm = vi
    .spyOn(window, "confirm")
    .mockReturnValueOnce(false)
    .mockReturnValueOnce(true);
  await userEvent.click(button("取消"));
  expect(field.isConnected).toBe(true);
  await userEvent.click(button("取消"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(saved).not.toHaveBeenCalled();
  confirm.mockRestore();
});

it("only reloads a selected historical version after the manager chooses to save", async () => {
  request
    .mockResolvedValueOnce(json({ content, hash }))
    .mockResolvedValueOnce(
      json({
        operations: [
          {
            state: "committed",
            actor: "local:editor",
            created: 1,
            changes: [
              { path: ref.path, revision: "old", before: "v" },
              {
                path: ref.path,
                revision: "removed",
                before: "p",
                purged: true,
              },
            ],
          },
        ],
      }),
    )
    .mockResolvedValueOnce(json({ content: "earlier", hash }))
    .mockResolvedValueOnce(
      json({ verified: true, operation: { state: "committed" } }),
    );
  await open();
  await screen.findByLabelText("Markdown 原文");
  await userEvent.click(button("历史"));
  await userEvent.click(await screen.findByRole("button", { name: /修改前/ }));
  await userEvent.click(
    await screen.findByRole("button", { name: "载入为草稿" }),
  );
  expect(request).toHaveBeenCalledTimes(3);
  await userEvent.click(button("保存"));
  await waitFor(() => expect(saved).toHaveBeenCalledOnce());
  expect(JSON.parse(jsonBody(request.mock.calls[3][1]?.body))).toMatchObject({
    changes: [{ action: "restore", revision: "old~", expect: hash }],
  });
});
