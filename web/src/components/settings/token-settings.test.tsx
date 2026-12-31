import { jsonBody, requestURL } from "@/test/request";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import * as clipboard from "@/lib/clipboard";
import { ManagementDialog } from "./management-dialog";
import type { ReaderPreferences } from "./preferences";

const fetchMock = vi.fn<typeof fetch>();

function jsonResponse(payload: unknown, status = 200): Response {
  return new Response(JSON.stringify(payload), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function tokenPayload(
  overrides: Record<string, unknown> = {},
): Record<string, unknown> {
  return {
    id: "t1",
    name: "llm-agent",
    kind: "persistent",
    scope: {
      permission: "read",
      resource: { type: "all_published" },
    },
    createdAt: 1,
    expiresAt: 0,
    lastUsedAt: 0,
    ...overrides,
  };
}

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockReset();
});

async function openDialog(canWrite = false, canManage = false) {
  function Harness() {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button type="button" onClick={() => setOpen(true)}>
          API 令牌设置
        </button>
        <ManagementDialog
          canWrite={canWrite}
          canManage={canManage}
          canPurge={canManage}
          reader={{
            mode: "auto",
            width: "standard",
            setMode: vi.fn<ReaderPreferences["setMode"]>(),
            setWidth: vi.fn<ReaderPreferences["setWidth"]>(),
          }}
          annotationsEnabled={false}
          open={open}
          onOpenChange={setOpen}
          tokensEnabled
          sharesEnabled={false}
        />
      </>
    );
  }
  render(<Harness />);
  await userEvent.click(screen.getByRole("button", { name: "API 令牌设置" }));
  await userEvent.click(screen.getByRole("tab", { name: "凭据管理" }));
}

describe("TokenSettings", () => {
  it("requires a nonempty explicit action selection for permanent removal", async () => {
    const scope = {
      permission: "manage",
      actions: ["purge"],
      resource: { type: "all_published" },
    };
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(
        jsonResponse(tokenPayload({ scope, secret: "sample" })),
      );
    await openDialog(true, true);
    await userEvent.click(screen.getByRole("button", { name: "新建" }));
    await userEvent.selectOptions(screen.getByLabelText("权限"), "manage");
    await userEvent.click(screen.getByLabelText("仅允许指定操作"));
    const submit = screen.getByRole("button", {
      name: "创建",
    }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    await userEvent.click(screen.getByLabelText("永久清理"));
    await userEvent.click(submit);
    expect(
      JSON.parse(jsonBody(fetchMock.mock.calls[1]?.[1]?.body)),
    ).toMatchObject({ scope });
    expect(await screen.findByText("sample")).toBeTruthy();
  });
  it("recognizes management credentials", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        tokens: [
          tokenPayload({
            scope: {
              permission: "manage",
              resource: { type: "all_published" },
            },
          }),
        ],
      }),
    );
    await openDialog(true, true);
    expect(await screen.findByText("管理")).toBeTruthy();
  });
  it("lists tokens with scope and last-used metadata", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ tokens: [tokenPayload({ lastUsedAt: 1760000000000 })] }),
    );
    await openDialog();
    await waitFor(() => expect(screen.getByText("llm-agent")).toBeTruthy());
    expect(screen.getAllByText(/全部已发布文档/).length).toBeGreaterThan(0);
    expect(screen.getByRole("columnheader", { name: "上次使用" })).toBeTruthy();
  });

  it("filters expired tokens and sorts table columns", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        tokens: [
          tokenPayload({
            id: "a",
            name: "Alpha",
            expiresAt: Date.now() + 60000,
          }),
          tokenPayload({ id: "b", name: "Beta", expiresAt: 0 }),
          tokenPayload({ id: "c", name: "Expired", expiresAt: 1 }),
        ],
      }),
    );
    await openDialog();
    await screen.findByText("Alpha");
    expect(screen.queryByText("Expired")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "令牌名称" }));
    const rows = screen.getAllByRole("row");
    expect(rows[1]?.textContent).toContain("Alpha");
    expect(
      screen
        .getByRole("columnheader", { name: "令牌名称" })
        .getAttribute("aria-sort"),
    ).toBe("ascending");
  });

  it("sorts by most recently used by default, with unused tokens last", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        tokens: [
          tokenPayload({ id: "a", name: "unused", lastUsedAt: 0 }),
          tokenPayload({ id: "b", name: "older", lastUsedAt: 100 }),
          tokenPayload({ id: "c", name: "recent", lastUsedAt: 200 }),
        ],
      }),
    );
    await openDialog();
    await screen.findByText("recent");
    const rows = screen.getAllByRole("row");
    expect(
      rows.slice(1).map((row) => row.querySelector("td")?.textContent),
    ).toEqual(["recent", "older", "unused"]);
    expect(
      screen
        .getByRole("columnheader", { name: "上次使用" })
        .getAttribute("aria-sort"),
    ).toBe("descending");
  });

  it("creates a token and shows the secret exactly once", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(
        jsonResponse(tokenPayload({ id: "t2", secret: "m2h_secret_once" })),
      );
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));

    await userEvent.type(screen.getByLabelText("令牌名称"), "agent");
    await userEvent.click(screen.getByRole("button", { name: "创建" }));
    expect(await screen.findByText("m2h_secret_once")).toBeTruthy();

    const call = fetchMock.mock.calls[1];
    expect(call?.[0]).toBe("/api/tokens");
    const body = JSON.parse(jsonBody(call?.[1]?.body)) as {
      kind: string;
      scope: { resource: { type: string } };
    };
    expect(body.kind).toBe("persistent");
    expect(body.scope.resource.type).toBe("all_published");
  });

  it("deletes a token immediately", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [tokenPayload()] }))
      .mockResolvedValueOnce(jsonResponse({ ok: true }));
    await openDialog();
    await waitFor(() => expect(screen.getByText("llm-agent")).toBeTruthy());
    const heading = screen.getByRole("heading", { name: "API 令牌" });
    expect(heading.parentElement?.classList.contains("border-b")).toBe(true);

    await userEvent.click(
      screen.getByRole("button", { name: "删除 llm-agent" }),
    );
    expect(await screen.findByText("还没有令牌")).toBeTruthy();
    expect(heading.parentElement?.classList.contains("border-b")).toBe(false);
  });

  it("keeps the token and reports an error if deletion fails", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [tokenPayload()] }))
      .mockResolvedValueOnce(jsonResponse({ error: "删除失败" }, 500));
    await openDialog();
    await userEvent.click(
      await screen.findByRole("button", { name: "删除 llm-agent" }),
    );
    expect((await screen.findByRole("alert")).textContent).toContain(
      "删除失败",
    );
    expect(screen.getByText("llm-agent")).toBeTruthy();
  });

  it("keeps the fresh secret selectable and reports a failed copy", async () => {
    const copySpy = vi.spyOn(clipboard, "copyText").mockResolvedValue(false);
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(
        jsonResponse(tokenPayload({ secret: "m2h_test_manual" })),
      );
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));
    await userEvent.click(screen.getByRole("button", { name: "创建" }));
    const copy = await screen.findByRole("button", { name: "复制令牌" });
    await userEvent.click(copy);
    expect(await screen.findByText(/自动复制失败.*手动复制/)).toBeTruthy();
    expect(
      screen.getByText("m2h_test_manual").classList.contains("select-all"),
    ).toBe(true);
    expect(copy.querySelector(".lucide-check")).toBeNull();
    copySpy.mockRestore();
  });

  it("copies the fresh secret to the clipboard", async () => {
    const copySpy = vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(
        jsonResponse(tokenPayload({ secret: "m2h_copy_me" })),
      );
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));
    await userEvent.type(screen.getByLabelText("令牌名称"), "x");
    await userEvent.click(screen.getByRole("button", { name: "创建" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "复制令牌" }),
    );
    await waitFor(() => expect(copySpy).toHaveBeenCalledWith("m2h_copy_me"));
    copySpy.mockRestore();
  });

  it("generates a name and uses the default scope and duration", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(jsonResponse(tokenPayload({ secret: "secret" })));
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));
    await userEvent.click(screen.getByRole("button", { name: "创建" }));
    await screen.findByText("secret");
    const body = JSON.parse(jsonBody(fetchMock.mock.calls[1]?.[1]?.body));
    expect(body.name).toMatch(/^[a-f0-9]{7}$/);
    expect(body.expiresInDays).toBe(30 / 1440);
    expect(body.scope.resource.type).toBe("all_published");
  });

  it("drops the fresh secret when the dialog closes and reopens", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(
        jsonResponse(tokenPayload({ id: "t2", secret: "m2h_ephemeral" })),
      )
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }));
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));
    await userEvent.type(screen.getByLabelText("令牌名称"), "agent");
    await userEvent.click(screen.getByRole("button", { name: "创建" }));
    expect(await screen.findByText("m2h_ephemeral")).toBeTruthy();

    // Close the dialog (Escape), reopen it: the secret must not reappear.
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByText("m2h_ephemeral")).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "新建" }));
    expect(screen.queryByText("m2h_ephemeral")).toBeNull();
    expect(screen.queryByText(/仅显示这一次/)).toBeNull();
  });

  it("scopes a new token to a selected document root", async () => {
    // The listing answers the URL positional id AND the persistent
    // identity the token scope validation requires; the picker must
    // submit the identity.
    const filesResponse = jsonResponse({
      kind: "directory",
      version: "test",
      roots: [
        {
          id: "r0",
          rootId: "root-uuid-1",
          name: "docs",
          files: [
            { path: "guide.md", name: "guide.md" },
            { path: "design.md", name: "design.md" },
          ],
        },
      ],
    });
    // Call order: listTokens (open), /api/files (lazy on scope pick),
    // create. The URL-routed fallback covers any stragglers.
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockResolvedValueOnce(filesResponse)
      .mockResolvedValueOnce(
        jsonResponse(
          tokenPayload({
            scope: {
              permission: "read",
              resource: { type: "root", rootId: "root-1" },
            },
          }),
        ),
      )
      .mockImplementation(async (input: RequestInfo | URL) => {
        if (requestURL(input).includes("/api/files")) {
          return filesResponse;
        }
        return jsonResponse({ tokens: [] });
      });
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));

    await userEvent.selectOptions(
      screen.getByLabelText("访问范围"),
      "指定文档根目录",
    );
    const rootSelect = await screen.findByLabelText("文档根目录");
    await waitFor(() =>
      expect(rootSelect.querySelector("option")).not.toBeNull(),
    );
    await userEvent.selectOptions(
      screen.getByLabelText("文档根目录"),
      "root-uuid-1",
    );
    await userEvent.type(screen.getByLabelText("令牌名称"), "root-agent");
    await userEvent.click(screen.getByRole("button", { name: "创建" }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          (call) => requestURL(call[0]) === "/api/files",
        ),
      ).toBe(true),
    );
    const createCall = fetchMock.mock.calls.find(
      (call) =>
        requestURL(call[0]) === "/api/tokens" &&
        String(call[1]?.method) === "POST",
    );
    expect(createCall).toBeTruthy();
    const body = JSON.parse(jsonBody(createCall?.[1]?.body)) as {
      scope: { resource: { type: string; rootId?: string } };
    };
    expect(body.scope.resource.type).toBe("root");
    expect(body.scope.resource.rootId).toBe("root-uuid-1");
  });

  it("scopes a new token to a single selected document", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockImplementation(async (input: RequestInfo | URL) => {
        if (requestURL(input).includes("/api/files")) {
          return jsonResponse({
            kind: "directory",
            version: "test",
            roots: [
              {
                id: "r0",
                rootId: "root-uuid-1",
                name: "docs",
                files: [{ path: "guide.md", name: "guide.md" }],
              },
            ],
          });
        }
        return jsonResponse({ tokens: [] });
      });
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));

    await userEvent.selectOptions(
      screen.getByLabelText("访问范围"),
      "指定单篇文档",
    );
    await waitFor(() => expect(screen.getByLabelText("文档路径")).toBeTruthy());
    await userEvent.selectOptions(
      screen.getByLabelText("文档根目录"),
      "root-uuid-1",
    );
    await userEvent.click(screen.getByLabelText("文档路径"));
    await userEvent.click(
      await screen.findByRole("option", { name: "guide.md" }),
    );
    await userEvent.type(screen.getByLabelText("令牌名称"), "doc-agent");
    await userEvent.click(screen.getByRole("button", { name: "创建" }));

    await waitFor(() => {
      const createCall = fetchMock.mock.calls.find(
        (call) =>
          requestURL(call[0]) === "/api/tokens" &&
          String(call[1]?.method) === "POST",
      );
      expect(createCall).toBeTruthy();
      const body = JSON.parse(jsonBody(createCall?.[1]?.body)) as {
        scope: {
          resource: { type: string; rootId?: string; path?: string };
        };
      };
      expect(body.scope.resource.type).toBe("document");
      expect(body.scope.resource.rootId).toBe("root-uuid-1");
      expect(body.scope.resource.path).toBe("guide.md");
    });
  });

  it("explains itself when the document listing cannot be loaded", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
      .mockImplementation(async (input: RequestInfo | URL) => {
        if (requestURL(input).includes("/api/files")) {
          return jsonResponse({ error: "boom" }, 500);
        }
        return jsonResponse({ tokens: [] });
      });
    await openDialog();
    await userEvent.click(await screen.findByRole("button", { name: "新建" }));

    await userEvent.selectOptions(
      screen.getByLabelText("访问范围"),
      "指定文档根目录",
    );
    expect(await screen.findByText(/无法加载文档列表/)).toBeTruthy();
  });
});

describe("Account settings in the app toolbar", () => {
  it("opens the management panel and confirms logout before calling the handler", async () => {
    const { App } = await import("../../App");
    const initialFiles = {
      kind: "directory" as const,
      version: "test",
      roots: [
        {
          id: "r0",
          name: "docs",
          files: [{ path: "README.md", name: "README.md" }],
        },
      ],
    };
    const document = {
      path: "README.md",
      title: "Readme",
      html: "<h1>Readme</h1>",
      frontmatter: null,
      toc: [],
    };
    const onLogout = vi.fn<() => void>();
    const user = userEvent.setup();
    const fetchCalls = vi.fn<typeof fetch>();
    fetchCalls.mockImplementation(async (input: RequestInfo | URL) => {
      const url = requestURL(input);
      if (url.includes("/api/files")) {
        return jsonResponse(initialFiles);
      }
      if (url.includes("/api/document")) {
        return jsonResponse(document);
      }
      if (url.includes("/api/file-metadata")) {
        return jsonResponse({ title: "Readme" });
      }
      if (url.includes("/api/tokens")) return jsonResponse({ tokens: [] });
      if (url.includes("/api/shares")) return jsonResponse([]);
      return jsonResponse({
        authMode: "none",
        features: { annotations: false, tokens: false },
      });
    });
    vi.stubGlobal("fetch", fetchCalls);
    render(
      <App
        tokensAvailable
        sharesAvailable
        authIdentity={{
          username: "alice",
          displayName: "Alice",
          provider: "local",
        }}
        onLogout={onLogout}
      />,
    );
    const settings = await screen.findByRole("button", { name: "设置" });
    await user.click(settings);
    const logoutItem = screen.getByRole("menuitem", {
      name: "退出登录",
    });
    expect(logoutItem.textContent).toBe("退出登录");
    expect(screen.queryByRole("menuitem", { name: "凭据管理" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "分享管理" })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "管理面板" }));
    expect(screen.getByRole("dialog", { name: "管理面板" })).toBeTruthy();
    expect(
      screen.getByRole("tab", { name: "偏好设置", selected: true }),
    ).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "凭据管理" }));
    expect(await screen.findByText("还没有令牌")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "分享管理" }));
    expect(screen.getByRole("tabpanel", { name: "分享管理" })).toBeTruthy();
    expect(screen.queryByRole("tabpanel", { name: "凭据管理" })).toBeNull();
    expect(await screen.findByText("暂无有效分享")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "关闭" }));

    await user.click(settings);
    await user.click(screen.getByRole("menuitem", { name: "退出登录" }));
    expect(
      screen.getByRole("dialog", {
        name: "确认退出登录？",
        description: "当前账号 Alice（alice）",
      }),
    ).toBeTruthy();
    expect(onLogout).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(onLogout).not.toHaveBeenCalled();
    await user.click(settings);
    await user.click(screen.getByRole("menuitem", { name: "退出登录" }));
    await user.click(screen.getByRole("button", { name: "退出登录" }));
    expect(onLogout).toHaveBeenCalledTimes(1);
  });
});

it("offers publishing only to trusted writers", async () => {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({ tokens: [] }))
    .mockResolvedValueOnce(jsonResponse(tokenPayload({ secret: "fixture" })));
  await openDialog(true);
  await userEvent.click(await screen.findByRole("button", { name: "新建" }));
  const permission = screen.getByLabelText("权限");
  expect((permission as HTMLSelectElement).value).toBe("read");
  await userEvent.selectOptions(permission, "write");
  await userEvent.click(screen.getByRole("button", { name: "创建" }));
  await screen.findByText("fixture");
  expect(
    fetchMock.mock.calls.some(
      ([, init]) =>
        typeof init?.body === "string" &&
        init.body.includes('"permission":"write"'),
    ),
  ).toBe(true);
});
