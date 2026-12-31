import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App, searchShortcutModifier } from "./App";
import { APIError, type FileListResponse, type PreviewAPI } from "./api";
import * as clipboard from "./lib/clipboard";
import { readScrollPosition, saveScrollPosition } from "./lib/scroll-position";

import { scrollIntoViewMock } from "./test/setup";

const initialFiles: FileListResponse = {
  kind: "directory",
  version: "0.9.1",
  roots: [
    {
      id: "r0",
      name: "docs",
      files: [
        { path: "README.md", name: "README.md" },
        { path: "guides/setup.md", name: "setup.md" },
      ],
    },
  ],
};

beforeEach(() => {
  window.localStorage.clear();
  window.sessionStorage.clear();
  // The default URL for these tests is an explicit /doc deep link: an
  // address that names a document always opens it directly, no matter what
  // the workspace's own default document would have been.
  window.history.replaceState(null, "", "/doc/README.md");
  document.documentElement.className = "";
  delete document.documentElement.dataset.mode;
  // index.html loads the Markdown stylesheet once as a stable /ui/markdown.css;
  // mirror that here so tests can assert applyTheme never swaps its href.
  document.getElementById("m2h-markdown-styles")?.remove();
  const stylesheet = document.createElement("link");
  stylesheet.id = "m2h-markdown-styles";
  stylesheet.rel = "stylesheet";
  stylesheet.href = "/ui/markdown.css";
  document.head.append(stylesheet);
});

describe("search shortcut hint", () => {
  it("uses the operating system reported by User-Agent Client Hints", () => {
    const originalUserAgentData = Object.getOwnPropertyDescriptor(
      navigator,
      "userAgentData",
    );
    try {
      Object.defineProperty(navigator, "userAgentData", {
        configurable: true,
        value: { platform: "macOS" },
      });
      expect(searchShortcutModifier()).toBe("Cmd");

      Object.defineProperty(navigator, "userAgentData", {
        configurable: true,
        value: { platform: "Windows" },
      });
      expect(searchShortcutModifier()).toBe("Ctrl");
    } finally {
      if (originalUserAgentData === undefined) {
        Reflect.deleteProperty(navigator, "userAgentData");
      } else {
        Object.defineProperty(
          navigator,
          "userAgentData",
          originalUserAgentData,
        );
      }
    }
  });
});

describe("App directory preview", () => {
  it("shows the home route even when the root has a README", async () => {
    window.history.replaceState(null, "", "/");
    const api = createAPI();
    render(<App api={api} />);

    await screen.findByRole("article", { name: "文档首页" });
    expect(api.listFiles).toHaveBeenCalledTimes(1);
    expect(api.getDocument).not.toHaveBeenCalled();
    expect(window.location.pathname).toBe("/");
    expect(screen.getByText("2 个 Markdown 文件")).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "README.md，README.md" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "guides" })
        .getAttribute("aria-expanded"),
    ).toBe("false");
  });

  it("retries recent metadata and opens a document from either list", async () => {
    window.history.replaceState(null, "", "/");
    const user = userEvent.setup();
    const estimate = {
      path: "guides/setup.md",
      title: "Setup guide",
      date: "2026-11-19",
      dateSource: "mtime",
    } as const;
    const api = createAPI({
      getRecent: vi
        .fn<PreviewAPI["getRecent"]>()
        .mockRejectedValueOnce(new Error("offline"))
        .mockResolvedValue({ created: [estimate], updated: [estimate] }),
    });
    render(<App api={api} />);
    await screen.findByText("无法读取最近文档。");
    await user.click(screen.getByRole("button", { name: "重试" }));

    const created = within(
      await screen.findByRole("region", { name: "最新创建" }),
    );
    const updated = within(screen.getByRole("region", { name: "最近更新" }));
    expect(created.getByText("估算")).toBeTruthy();
    expect(updated.queryByText("估算")).toBeNull();
    expect(created.getByText("guides")).toBeTruthy();
    const link = updated.getByRole("link", { name: /Setup guide/ });
    expect(link.getAttribute("href")).toBe("/doc/guides/setup.md");
    // A modified click remains a native link action, without changing this tab.
    fireEvent.click(link, { metaKey: true });
    expect(api.getDocument).not.toHaveBeenCalled();
    await user.click(link);
    await screen.findByText("Body for guides/setup.md");
    expect(api.getRecent).toHaveBeenCalledTimes(2);

    await user.click(screen.getByRole("button", { name: "文档首页" }));
    await screen.findByRole("region", { name: "最新创建" });
    expect(api.getRecent).toHaveBeenCalledTimes(3);
    expect(screen.queryByText("Body for guides/setup.md")).toBeNull();
  });

  it("never auto-opens a document when the address names one explicitly", async () => {
    const api = createAPI();
    render(<App api={api} />);

    // The deep link wins over the workspace default: /doc/guides/setup.md
    // opens setup.md even though a README exists.
    await screen.findByText("Body for README.md");
    window.history.replaceState(null, "", "/doc/guides/setup.md");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await screen.findByText("Body for guides/setup.md");
    expect(api.getDocument).toHaveBeenLastCalledWith(
      "guides/setup.md",
      expect.any(AbortSignal),
    );
  });

  it("opens an explicit deep link and uses API title metadata", async () => {
    const api = createAPI();
    render(<App api={api} />);

    await screen.findByText("Body for README.md");
    expect(api.listFiles).toHaveBeenCalledTimes(1);
    expect(api.getDocument).toHaveBeenCalledWith(
      "README.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname + window.location.search).toBe(
      "/doc/README.md",
    );
    expect(api.getRecent).not.toHaveBeenCalled();
    expect(document.title).toBe("README");
    expect(document.documentElement.dataset.mode).toBe("auto");
    expect(
      document.getElementById("m2h-markdown-styles")?.getAttribute("href"),
    ).toBe("/ui/markdown.css");
    expect(screen.getByText("2 个 Markdown 文件")).toBeTruthy();
    const title = screen.getByRole("region", { name: "当前文档标题" });
    expect(title.textContent).toBe("README");
    expect(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    ).toBeTruthy();
  });

  it("keeps a missing deep link and shows its not-found state", async () => {
    window.history.replaceState(null, "", "/doc/missing.md");
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockRejectedValue(new APIError(404, "not found"));
    const api = createAPI({ getDocument });
    render(<App api={api} />);

    const notFound = await screen.findByRole("status");
    expect(notFound.textContent).toContain("您浏览的文档不存在或已被删除");
    expect(getDocument).toHaveBeenCalledWith(
      "missing.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/missing.md");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows not-found when a sidebar document becomes stale", async () => {
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockRejectedValue(new APIError(404, "not found"));
    const api = createAPI({ getDocument });
    render(<App api={api} />);

    const notFound = await screen.findByRole("status");
    expect(notFound.textContent).toContain("您浏览的文档不存在或已被删除");
    expect(api.listFiles).toHaveBeenCalledTimes(1);
    expect(getDocument).toHaveBeenCalledWith(
      "README.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/README.md");
  });

  it("requests a deleted popstate document even when it is absent from the tree", async () => {
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockImplementation(async (path: string) => {
        if (path === "deleted.md") {
          throw new APIError(404, "not found");
        }
        return {
          path,
          title: "Readme API Title",
          html: "<p>Body for README.md</p>",
          frontmatter: null,
          toc: [],
        };
      });
    const api = createAPI({ getDocument });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    await act(async () => {
      window.history.pushState(null, "", "/doc/deleted.md");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });

    const notFound = await screen.findByRole("status");
    expect(notFound.textContent).toContain("您浏览的文档不存在或已被删除");
    expect(getDocument).toHaveBeenLastCalledWith(
      "deleted.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/deleted.md");
  });

  it("shows a home route for a multi-root workspace", async () => {
    window.history.replaceState(null, "", "/");
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "README.md", name: "README.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [{ path: "README.md", name: "README.md" }],
          },
        ],
      }),
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => ({
          path,
          title: path.startsWith("r1/") ? "Beta Readme" : "Alpha Readme",
          html: `<p>Body for ${path}</p>`,
          frontmatter: null,
          toc: [],
        })),
    });
    render(<App api={api} />);

    await screen.findByRole("article", { name: "文档首页" });
    expect(api.getDocument).not.toHaveBeenCalled();
    expect(window.location.pathname).toBe("/");
    expect(
      screen
        .getByRole("button", { name: "beta" })
        .getAttribute("aria-expanded"),
    ).toBe("false");
  });

  it("shows the home route when the first root only has nested documents", async () => {
    window.history.replaceState(null, "", "/");
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "nested/guide.md", name: "guide.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [{ path: "README.md", name: "README.md" }],
          },
        ],
      }),
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => ({
          path,
          title: "Title",
          html: `<p>Body for ${path}</p>`,
          frontmatter: null,
          toc: [],
        })),
    });
    render(<App api={api} />);

    await screen.findByRole("article", { name: "文档首页" });
    expect(api.getDocument).not.toHaveBeenCalled();
    expect(window.location.pathname).toBe("/");
  });

  it("shows project attribution below the rendered document", async () => {
    const view = render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    // The attribution is a document-level footer inside <main>, so it
    // deliberately reads as generic — locate it by class, not by a landmark
    // role.
    const footer = document.querySelector(".reader-footer");
    if (!(footer instanceof HTMLElement)) {
      throw new Error("reader footer was not rendered");
    }
    expect(footer.textContent).toBe("Served by m2h 0.9.1");
    // The sidebar carries no footer chrome anymore: the attribution moved
    // into the reader canvas, and the navigation shell ends at the file tree.
    expect(document.querySelector('[data-slot="sidebar-footer"]')).toBeNull();

    const repository = within(footer).getByRole("link", { name: "m2h" });
    expect(repository.getAttribute("href")).toBe(
      "https://github.com/lz-wang/m2h",
    );
    expect(repository.getAttribute("target")).toBe("_blank");
    expect(repository.getAttribute("rel")).toContain("noreferrer");

    // Release versions display bare (no "v") but link to the "v"-tagged
    // release, the same semantics the sidebar footer used.
    const release = within(footer).getByRole("link", { name: "0.9.1" });
    expect(release.getAttribute("href")).toBe(
      "https://github.com/lz-wang/m2h/releases/tag/v0.9.1",
    );
    expect(release.getAttribute("target")).toBe("_blank");
    expect(release.getAttribute("rel")).toContain("noreferrer");
    view.unmount();

    // Development builds display their full dev-<date>-<sha> version and
    // link to the release list instead of any single tag.
    render(
      <App
        api={createAPI({
          listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
            ...initialFiles,
            version: "dev-20260812-abcdef0",
          }),
        })}
      />,
    );
    const development = await screen.findByRole("link", {
      name: "dev-20260812-abcdef0",
    });
    expect(development.getAttribute("href")).toBe(
      "https://github.com/lz-wang/m2h/releases",
    );
    expect(development.getAttribute("target")).toBe("_blank");
  });

  it("hides file navigation for a single-file preview and opens its only document", async () => {
    window.history.replaceState(null, "", "/");
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "single",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "README.md",
            files: [
              {
                path: "README.md",
                name: "README.md",
              },
            ],
          },
        ],
      }),
    });
    render(<App api={api} />);

    // A single-file preview has no sidebar to pick from, so its only
    // document opens by itself even from the workspace root.
    await screen.findByText("Body for README.md");
    expect(api.getDocument).toHaveBeenCalledWith(
      "README.md",
      expect.any(AbortSignal),
    );
    expect(screen.queryByRole("button", { name: "切换文件导航" })).toBeNull();
    expect(
      screen.queryByRole("searchbox", { name: "按文件名或路径筛选文件" }),
    ).toBeNull();
    expect(api.getRecent).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "文档首页" })).toBeNull();
    // Shared toolbar controls remain available in single-file mode.
    expect(screen.getByRole("button", { name: "文档宽度：标准" })).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    ).toBeTruthy();
    // The attribution belongs to the reader, not the navigation: a
    // single-file preview renders no sidebar yet still closes the document
    // with the project footer.
    expect(document.querySelector(".reader-footer")).not.toBeNull();
  });

  it("groups a multi-root workspace into labeled root trees, expanding only the selected root", async () => {
    window.history.replaceState(null, "", "/doc/r0/README.md");
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockImplementation(async (path: string) => ({
        path,
        title: path.includes("r1/") ? "Beta Readme" : "Alpha Readme",
        html: `<h1>${path.includes("r1/") ? "Beta" : "Alpha"}</h1>`,
        frontmatter: null,
        toc: [],
      }));
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "README.md", name: "README.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [
              { path: "README.md", name: "README.md" },
              {
                path: "guide/intro.md",
                name: "intro.md",
              },
            ],
          },
        ],
      }),
      getDocument,
    });
    render(<App api={api} />);

    // The deep link opens the primary root's document under its virtual key
    // and the URL carries the key unchanged.
    await screen.findByRole("heading", { level: 1, name: "Alpha" });
    expect(getDocument).toHaveBeenCalledWith(
      "r0/README.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/r0/README.md");

    // Only the root holding the selection starts expanded; the other root
    // reads as a collapsed parallel row until the reader opens it.
    const alpha = screen.getByRole("button", { name: "alpha" });
    const beta = screen.getByRole("button", { name: "beta" });
    expect(alpha.getAttribute("aria-expanded")).toBe("true");
    expect(beta.getAttribute("aria-expanded")).toBe("false");
    expect(alpha.querySelector(".lucide-library-big")).toBeTruthy();
    expect(beta.querySelector(".lucide-library-big")).toBeTruthy();
    expect(screen.getByText("3 个 Markdown 文件")).toBeTruthy();

    // Same-named documents in two roots stay distinct; the second root's copy
    // is selectable through its own virtual key while showing its plain
    // root-relative name.
    const user = userEvent.setup();
    await user.click(beta);
    const guide = screen.getByRole("button", { name: "r1/guide" });
    expect(guide.querySelector(".lucide-folder")).toBeTruthy();
    await user.click(guide);
    expect(guide.querySelector(".lucide-folder-open")).toBeTruthy();
    await user.click(
      screen.getByRole("button", { name: "README.md，r1/README.md" }),
    );
    await screen.findByRole("heading", { level: 1, name: "Beta" });
    expect(getDocument).toHaveBeenLastCalledWith(
      "r1/README.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/r1/README.md");

    // Search stays global across roots but keeps the root grouping: matching
    // a root's name surfaces every document under it.
    const search = screen.getByRole("searchbox", {
      name: "按文件名或路径筛选文件",
    });
    await user.clear(search);
    await user.type(search, "beta");
    expect(
      screen.getByRole("button", { name: "README.md，r1/README.md" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "intro.md，r1/guide/intro.md" }),
    ).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: "README.md，r0/README.md" }),
    ).toBeNull();
    expect(screen.getByText("2 个 Markdown 文件")).toBeTruthy();

    // A query matching neither root nor document leaves the empty state.
    await user.clear(search);
    await user.type(search, "missing");
    expect(screen.getByText("没有匹配的文档")).toBeTruthy();
  });

  it("matches the sidebar search against file names and paths", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/doc/README.md");
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "directory",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "docs",
            files: [
              { path: "notes/plan.md", name: "plan.md" },
              { path: "b.md", name: "b.md" },
            ],
          },
        ],
      }),
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => ({
          path,
          title: "Title",
          html: `<p>Body for ${path}</p>`,
          frontmatter: null,
          toc: [],
        })),
    });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    // The filter is file location only: a query matching a path segment
    // surfaces the file even though its name alone would not, and the file
    // name still matches on its own.
    const search = screen.getByRole("searchbox", {
      name: "按文件名或路径筛选文件",
    });
    await user.type(search, "notes");
    expect(
      screen.getByRole("button", { name: "plan.md，notes/plan.md" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "b.md，b.md" })).toBeNull();

    await user.clear(search);
    await user.type(search, "plan.md");
    expect(
      screen.getByRole("button", { name: "plan.md，notes/plan.md" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "b.md，b.md" })).toBeNull();
  });

  it("restores a dark deep link and expands the selected directory", async () => {
    window.history.replaceState(
      null,
      "",
      "/doc/guides/setup.md?mode=dark#install",
    );
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "guides/setup.md",
        title: "Setup API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [],
      }),
    });
    render(<App api={api} />);

    await screen.findByRole("heading", { level: 2, name: "Install" });
    expect(api.getDocument).toHaveBeenCalledWith(
      "guides/setup.md",
      expect.any(AbortSignal),
    );
    expect(
      screen
        .getByRole("button", { name: "guides" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    expect(
      screen
        .getByRole("button", { name: "setup.md，guides/setup.md" })
        .getAttribute("aria-current"),
    ).toBe("page");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(
      document.getElementById("m2h-markdown-styles")?.getAttribute("href"),
    ).toBe("/ui/markdown.css");
    expect(window.location.hash).toBe("#install");
    await waitFor(() =>
      expect(scrollIntoViewMock).toHaveBeenCalledWith(
        expect.objectContaining({ block: "start" }),
      ),
    );
  });

  it("keeps deeply nested tree items aligned to the root trailing edge", async () => {
    const path = "internal/markdown/testdata/gfm.md";
    const name = "gfm.md";
    const file = { path, name };
    window.history.replaceState(null, "", `/doc/${path}`);
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "directory",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "testdata",
            files: [file],
          },
        ],
      }),
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path,
        title: "GFM Fixture",
        html: "<p>Nested fixture</p>",
        frontmatter: null,
        toc: [],
      }),
    });
    render(<App api={api} />);

    const fileButton = await screen.findByRole("button", {
      name: `${name}，${path}`,
    });
    const submenus: HTMLElement[] = [];
    for (
      let ancestor = fileButton.parentElement;
      ancestor !== null;
      ancestor = ancestor.parentElement
    ) {
      if (
        ancestor instanceof HTMLElement &&
        ancestor.dataset.sidebar === "menu-sub"
      ) {
        submenus.push(ancestor);
      }
    }

    expect(submenus).toHaveLength(3);
    for (const submenu of submenus) {
      expect(submenu.classList).toContain("ml-3.5");
      expect(submenu.classList).toContain("pl-2.5");
      expect(submenu.classList).not.toContain("mx-3.5");
      expect(submenu.classList).not.toContain("px-2.5");
    }
  });

  it("preserves cross-document fragments for keyboard navigation and theme changes", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => {
          if (path === "README.md") {
            return {
              path,
              title: "Readme API Title",
              html: '<a href="/doc/guides/setup.md#install">Setup section</a>',
              frontmatter: null,
              toc: [],
            };
          }
          return {
            path,
            title: "Setup API Title",
            html: '<h2 id="install">Install</h2>',
            frontmatter: null,
            toc: [],
          };
        }),
    });
    render(<App api={api} />);
    const link = await screen.findByRole("link", { name: "Setup section" });

    fireEvent.keyDown(link, { key: "Enter" });
    await screen.findByRole("heading", { level: 2, name: "Install" });
    await settleScrollPosition();
    expect(
      window.location.pathname + window.location.search + window.location.hash,
    ).toBe("/doc/guides/setup.md#install");

    await user.click(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    );
    await user.click(
      await screen.findByRole("menuitemradio", { name: "深色" }),
    );
    expect(window.location.search + window.location.hash).toBe(
      "?mode=dark#install",
    );
  });

  it("pushes document selections and restores popstate routes", async () => {
    const user = userEvent.setup();
    const api = createAPI();
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    await user.click(screen.getByRole("button", { name: "guides" }));
    await user.click(
      screen.getByRole("button", { name: "setup.md，guides/setup.md" }),
    );
    await screen.findByText("Body for guides/setup.md");
    expect(window.location.pathname + window.location.search).toBe(
      "/doc/guides/setup.md",
    );

    window.history.replaceState(null, "", "/doc/README.md?mode=light");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await screen.findByText("Body for README.md");
    expect(screen.getByRole("button", { name: "显示主题：浅色" })).toBeTruthy();
    expect(document.documentElement.classList.contains("dark")).toBe(false);
  });

  it("keeps the home refresh control off document routes", async () => {
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    expect(screen.queryByRole("button", { name: "刷新文档首页" })).toBeNull();
  });

  it("supports keyboard tree toggles and the theme menu", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const folder = screen.getByRole("button", { name: "guides" });
    folder.focus();
    await user.keyboard("{Enter}");
    expect(folder.getAttribute("aria-expanded")).toBe("true");

    await user.click(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    );
    await user.click(
      await screen.findByRole("menuitemradio", { name: "深色" }),
    );
    expect(screen.getByRole("button", { name: "显示主题：深色" })).toBeTruthy();
    expect(window.location.search).toBe("?mode=dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });

  it("switches document width presets and uses matching toolbar icons", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    expect(screen.getByRole("button", { name: "文档宽度：标准" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "文档宽度：标准" }));
    await user.click(
      await screen.findByRole("menuitemradio", { name: "全屏" }),
    );
    expect(screen.getByRole("button", { name: "文档宽度：全屏" })).toBeTruthy();
    expect(document.querySelector(".reader-canvas-full")).toBeTruthy();
    expect(window.location.search).toBe("?width=full");

    expect(
      screen
        .getByRole("button", { name: "显示主题：跟随系统" })
        .querySelector(".lucide-sun-moon"),
    ).toBeTruthy();
    await user.click(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    );
    await user.click(
      await screen.findByRole("menuitemradio", { name: "浅色" }),
    );
    expect(
      screen
        .getByRole("button", { name: "显示主题：浅色" })
        .querySelector(".lucide-sun"),
    ).toBeTruthy();
  });

  it("shows consistent tooltips for non-TOC toolbar actions except the title", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const targets = [
      [screen.getByRole("button", { name: "切换文件导航" }), "收起文件导航"],
      [screen.getByRole("button", { name: "文档宽度：标准" }), "调整文档宽度"],
      [
        screen.getByRole("button", { name: "显示主题：跟随系统" }),
        "切换显示主题",
      ],
    ] as const;

    for (const [target, content] of targets) {
      await user.hover(target);
      expect(
        await screen.findByText(content, {
          selector: '[data-slot="tooltip-content"]',
        }),
      ).toBeTruthy();
      await user.unhover(target);
    }

    await user.hover(screen.getByRole("region", { name: "当前文档标题" }));
    expect(
      screen.queryByText("README.md", { selector: '[role="tooltip"]' }),
    ).toBeNull();
  });

  it("places the TOC control at the right edge of the toolbar", async () => {
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const tocToggle = screen.getByRole("button", {
      name: "当前文档没有目录",
    });
    const themeToggle = screen.getByRole("button", {
      name: "显示主题：跟随系统",
    });
    expect(themeToggle.closest(".toolbar-actions")).not.toBeNull();
    expect(screen.queryByRole("button", { name: "分享文档" })).toBeNull();
    expect(
      tocToggle.compareDocumentPosition(themeToggle) &
        Node.DOCUMENT_POSITION_PRECEDING,
    ).toBe(Node.DOCUMENT_POSITION_PRECEDING);
  });

  it("keeps Markdown and print actions available when public sharing is disabled", async () => {
    const user = userEvent.setup();
    const getMarkdown = vi.fn<PreviewAPI["getMarkdown"]>(
      async () => "# Original Markdown",
    );
    render(
      <App
        api={createAPI({ getMarkdown })}
        authIdentity={{
          username: "alice",
          displayName: "Alice",
          provider: "local",
        }}
        sharesAvailable={false}
      />,
    );
    await screen.findByText("Body for README.md");

    const share = screen.getByRole("button", { name: "分享文档" });
    await user.click(share);
    expect(screen.queryByRole("menuitem", { name: "公开分享文档" })).toBeNull();
    expect(
      screen.getByRole("menuitem", { name: "下载 Markdown 文件" }),
    ).toBeTruthy();
    await user.click(
      screen.getByRole("menuitem", { name: "复制 Markdown 原文" }),
    );
    await waitFor(() =>
      expect(getMarkdown).toHaveBeenCalledWith(
        "README.md",
        expect.any(AbortSignal),
      ),
    );

    await user.click(share);
    await user.click(
      screen.getByRole("menuitem", { name: "打印 / 另存为 PDF" }),
    );
    const printDialog = screen.getByRole("dialog", {
      name: "打印 / 另存为 PDF",
    });
    expect(
      within(printDialog).queryByRole("checkbox", { name: "隐藏 Frontmatter" }),
    ).toBeNull();
    expect(
      within(printDialog).getByRole("checkbox", { name: "显示页码" }),
    ).toBeTruthy();

    await user.click(within(printDialog).getByRole("button", { name: "取消" }));
    expect(
      screen.queryByRole("dialog", { name: "打印 / 另存为 PDF" }),
    ).toBeNull();
  });

  it("filters documents locally by file name and path", async () => {
    const user = userEvent.setup();
    const api = createAPI();
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    const search = screen.getByRole("searchbox", {
      name: "按文件名或路径筛选文件",
    });
    expect(search.getAttribute("placeholder")).toBe(
      "筛选文件名或路径（Ctrl+K全文搜索）",
    );
    // The name matches even when the query is not a full path...
    await user.type(search, "setup");
    expect(
      screen.getByRole("button", {
        name: "setup.md，guides/setup.md",
      }),
    ).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: "README.md，README.md" }),
    ).toBeNull();
    expect(screen.getByText("1 个 Markdown 文件")).toBeTruthy();

    // ...and so does the path segment the name alone would not cover.
    await user.clear(search);
    await user.type(search, "guides");
    expect(
      screen.getByRole("button", {
        name: "setup.md，guides/setup.md",
      }),
    ).toBeTruthy();
    expect(screen.getByText("1 个 Markdown 文件")).toBeTruthy();

    await user.clear(search);
    await user.type(search, "missing.md");
    expect(screen.getByText("没有匹配的文档")).toBeTruthy();
    expect(api.listFiles).toHaveBeenCalledTimes(1);
    expect(api.getDocument).toHaveBeenCalledTimes(1);
  });

  it("loads sidebar file metadata lazily and caches it per row", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/doc/README.md");
    const getFileMetadata = vi
      .fn<PreviewAPI["getFileMetadata"]>()
      .mockImplementation(async (path: string) => {
        if (path === "guides/setup.md") {
          return { title: "Setup Guide", description: "安装与配置" };
        }
        throw new APIError(500, "metadata failed");
      });
    const api = createAPI({ getFileMetadata });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    // The initial render fetches nothing: metadata is pulled by pointing at
    // a row, never eagerly.
    expect(getFileMetadata).not.toHaveBeenCalled();

    // Hovering pulls the row's metadata and upgrades its accessible name.
    await user.click(screen.getByRole("button", { name: "guides" }));
    const row = screen.getByRole("button", {
      name: "setup.md，guides/setup.md",
    });
    await user.hover(row);
    await waitFor(() =>
      expect(row.getAttribute("aria-label")).toBe(
        "Setup Guide，guides/setup.md",
      ),
    );
    expect(getFileMetadata).toHaveBeenCalledTimes(1);
    expect(getFileMetadata).toHaveBeenCalledWith("guides/setup.md");

    // Repeated hover and keyboard focus on the same row are cache hits.
    fireEvent.pointerEnter(row);
    fireEvent.focus(row);
    expect(getFileMetadata).toHaveBeenCalledTimes(1);

    // A failing lookup keeps the filename fallback and never reaches the
    // reader's error state.
    const readmeRow = screen.getByRole("button", {
      name: "README.md，README.md",
    });
    fireEvent.pointerEnter(readmeRow);
    await waitFor(() => expect(getFileMetadata).toHaveBeenCalledTimes(2));
    expect(readmeRow.getAttribute("aria-label")).toBe("README.md，README.md");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("Body for README.md")).toBeTruthy();
  });

  it("exposes full file names and resizes the desktop sidebar without drag transitions", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const file = screen.getByRole("button", {
      name: "README.md，README.md",
    });
    await user.hover(file);
    const tooltipName = await screen.findByText("README.md", {
      selector: ".tree-tooltip-name",
    });
    // Hovering pulls the file's display metadata; the tooltip then gains the
    // title line (the mocked metadata title is the name without extension).
    await screen.findByText("README", { selector: ".tree-tooltip-title" });
    expect(
      tooltipName.closest('[data-slot="tooltip-content"]')?.textContent,
    ).toContain("README");
    const resize = screen.getByRole("button", { name: "调整侧边栏宽度" });
    const sidebar = document.querySelector<HTMLElement>(
      '[data-slot="sidebar"]',
    );
    const gap = document.querySelector<HTMLElement>(
      '[data-slot="sidebar-gap"]',
    );
    const container = document.querySelector<HTMLElement>(
      '[data-slot="sidebar-container"]',
    );
    if (sidebar === null || gap === null || container === null) {
      throw new Error("desktop sidebar layout was not rendered");
    }

    expect(gap.classList).toContain("transition-[width]");
    expect(container.classList).toContain("transition-[left,right,width]");
    fireEvent.pointerDown(resize, { clientX: 256 });
    expect(sidebar.dataset.resizing).toBe("true");
    expect(gap.classList).toContain("transition-none");
    expect(container.classList).toContain("transition-none");
    fireEvent.pointerMove(window, { clientX: 356 });
    expect(
      document
        .querySelector('[data-slot="sidebar-wrapper"]')
        ?.getAttribute("style"),
    ).toContain("356px");
    expect(
      JSON.parse(window.localStorage.getItem("m2h.preview.layout") ?? "{}"),
    ).toMatchObject({
      sidebarWidth: 256,
    });
    fireEvent.pointerUp(window);
    expect(sidebar.dataset.resizing).toBeUndefined();
    expect(gap.classList).toContain("transition-[width]");
    expect(container.classList).toContain("transition-[left,right,width]");
    expect(
      document
        .querySelector('[data-slot="sidebar-wrapper"]')
        ?.getAttribute("style"),
    ).toContain("356px");
    expect(
      JSON.parse(window.localStorage.getItem("m2h.preview.layout") ?? "{}"),
    ).toMatchObject({
      sidebarWidth: 356,
    });
  });

  it.each([
    ["复制文档网页链接", "/doc/guides/setup.md"],
    ["复制 Markdown 链接", "/raw/guides/setup.md"],
  ])("offers the complete link when %s fails", async (label, path) => {
    const user = userEvent.setup();
    const copy = vi.spyOn(clipboard, "copyText").mockResolvedValue(false);
    try {
      render(<App api={createAPI()} />);
      await screen.findByText("Body for README.md");
      await user.click(screen.getByRole("button", { name: "guides" }));
      fireEvent.contextMenu(
        screen.getByRole("button", { name: "setup.md，guides/setup.md" }),
      );
      await user.click(await screen.findByRole("menuitem", { name: label }));
      const field = await screen.findByRole<HTMLTextAreaElement>("textbox", {
        name: "文档链接",
      });
      expect(field.value).toBe(window.location.origin + path);
      expect(screen.getByText(/自动复制失败.*手动复制/)).toBeTruthy();
      expect(screen.queryByText(/^已复制/)).toBeNull();
    } finally {
      copy.mockRestore();
    }
  });

  it("keeps file rows visibly rendering their icon and file name", async () => {
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    // The context-menu refactor once dropped the file button's children: the
    // row kept its aria-label, height and tooltip, so every role-based query
    // stayed green while nothing was visibly rendered. Assert the rendered
    // content itself, not the accessible name.
    const fileButton = screen.getByRole("button", {
      name: "README.md，README.md",
    });
    expect(fileButton.textContent).toContain("README.md");

    // DOM contract of a file row: button.document-tree-file renders its
    // leading icon and the truncated file name as direct children.
    expect(fileButton.querySelector(":scope > svg")).not.toBeNull();
    expect(
      fileButton.querySelector(":scope > span.truncate")?.textContent,
    ).toBe("README.md");
  });

  it("opens a context menu on file rows without changing the selection", async () => {
    const user = userEvent.setup();
    const copied: string[] = [];
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      value: () => {
        copied.push(document.querySelector("textarea")?.value ?? "");
        return true;
      },
    });
    const api = createAPI();
    try {
      render(<App api={api} />);
      await screen.findByText("Body for README.md");
      await user.click(screen.getByRole("button", { name: "guides" }));

      // Right-click a file row that is not the open document.
      fireEvent.contextMenu(
        screen.getByRole("button", {
          name: "setup.md，guides/setup.md",
        }),
      );

      // "新页面打开" keeps the browser's native link semantics.
      const open = await screen.findByRole("menuitem", { name: "新页面打开" });
      expect(open.getAttribute("href")).toBe("/doc/guides/setup.md");
      expect(open.getAttribute("target")).toBe("_blank");
      expect(open.getAttribute("rel")).toContain("noopener");
      expect(open.getAttribute("rel")).toContain("noreferrer");
      expect(
        screen.getAllByRole("menuitem").map((item) => item.textContent),
      ).toEqual([
        "新页面打开",
        "分享给 Agent",
        "复制文档网页链接",
        "复制 Markdown 链接",
      ]);
      // The server's local path is never part of the menu: it never crosses
      // the API in the first place.
      expect(
        screen.queryByRole("menuitem", { name: "复制文档本地路径" }),
      ).toBeNull();

      // Right-clicking navigated nowhere: the open document, its body and
      // its request count are all unchanged.
      expect(screen.getByText("Body for README.md")).toBeTruthy();
      expect(window.location.pathname).toBe("/doc/README.md");
      expect(api.getDocument).toHaveBeenCalledTimes(1);

      await user.click(
        screen.getByRole("menuitem", { name: "复制文档网页链接" }),
      );
      await waitFor(() =>
        expect(copied.at(-1)).toBe("http://localhost/doc/guides/setup.md"),
      );
      expect((await screen.findByRole("status")).textContent).toBe(
        "已复制文档链接",
      );
      expect(api.getDocument).toHaveBeenCalledTimes(1);
    } finally {
      Reflect.deleteProperty(document, "execCommand");
    }
  });

  it("copies remote CLI instructions for the clicked file and the open file independently", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    const api = createAPI();
    try {
      render(<App api={api} />);
      await screen.findByText("Body for README.md");
      await user.click(screen.getByRole("button", { name: "guides" }));
      fireEvent.contextMenu(
        screen.getByRole("button", { name: /guides\/setup.md/ }),
      );
      await user.click(
        await screen.findByRole("menuitem", { name: "分享给 Agent" }),
      );
      await user.click(screen.getByRole("button", { name: "复制指令" }));
      expect(await navigator.clipboard.readText()).toContain(
        "m2h kb read --remote wiki 'guides/setup.md'",
      );
      expect(api.getDocument).toHaveBeenCalledTimes(1);
      expect(api.getMarkdown).not.toHaveBeenCalled();
      expect(window.location.pathname).toBe("/doc/README.md");
      await user.click(screen.getByRole("button", { name: "分享给 Agent" }));
      await user.click(screen.getByRole("button", { name: "复制指令" }));
      expect(await navigator.clipboard.readText()).toContain(
        "m2h kb read --remote wiki 'README.md'",
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("shares a collapsed folder without navigating and keeps left-click toggling", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");
    const guidesRow = screen.getByRole("button", { name: "guides" });
    expect(guidesRow.getAttribute("aria-expanded")).toBe("false");

    fireEvent.contextMenu(guidesRow);
    await user.click(
      await screen.findByRole("menuitem", { name: "分享给 Agent" }),
    );
    const dialog = await screen.findByRole("dialog", { name: "分享给 Agent" });
    expect(within(dialog).queryByRole("checkbox")).toBeNull();
    const prompt = within(dialog).getByRole("textbox").textContent;
    expect(prompt).toContain("m2h kb list --remote wiki --format json");
    expect(prompt).toContain('"guides/"');
    expect(prompt).not.toContain("--token-env");
    await user.keyboard("{Escape}");
    expect(guidesRow.getAttribute("aria-expanded")).toBe("false");

    // Left-click behavior is untouched: the directory toggles open and the
    // open document stays put.
    await user.click(guidesRow);
    expect(guidesRow.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("Body for README.md")).toBeTruthy();
    expect(window.location.pathname).toBe("/doc/README.md");
  });

  it("opens root-prefixed file menus in a workspace", async () => {
    window.history.replaceState(null, "", "/doc/r0/README.md");
    const user = userEvent.setup();
    const copied: string[] = [];
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      value: () => {
        copied.push(document.querySelector("textarea")?.value ?? "");
        return true;
      },
    });
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "README.md", name: "README.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [{ path: "README.md", name: "README.md" }],
          },
        ],
      }),
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => ({
          path,
          title: path.startsWith("r1/") ? "Beta Readme" : "Alpha Readme",
          html: `<p>Body for ${path}</p>`,
          frontmatter: null,
          toc: [],
        })),
    });
    try {
      render(<App api={api} />);
      await screen.findByText("Body for r0/README.md");

      fireEvent.contextMenu(screen.getByRole("button", { name: "beta" }));
      await user.click(
        await screen.findByRole("menuitem", { name: "分享给 Agent" }),
      );
      const prompt = await screen.findByRole("textbox", { name: "Agent 指令" });
      expect(prompt.textContent).toContain('"r1/"');
      expect(prompt.textContent).toContain("m2h kb list --remote wiki");
      await user.keyboard("{Escape}");

      // Same-named files carry their own root's addresses, never the other
      // root's.
      fireEvent.contextMenu(
        screen.getByRole("button", { name: "README.md，r0/README.md" }),
      );
      expect(
        (
          await screen.findByRole("menuitem", { name: "新页面打开" })
        ).getAttribute("href"),
      ).toBe("/doc/r0/README.md");
      await user.click(
        screen.getByRole("menuitem", { name: "复制 Markdown 链接" }),
      );
      await waitFor(() =>
        expect(copied.at(-1)).toBe("http://localhost/raw/r0/README.md"),
      );

      // The second root starts collapsed (the open document lives in r0);
      // expand it to reach its file row.
      await user.click(screen.getByRole("button", { name: "beta" }));
      fireEvent.contextMenu(
        screen.getByRole("button", { name: "README.md，r1/README.md" }),
      );
      expect(
        (
          await screen.findByRole("menuitem", { name: "新页面打开" })
        ).getAttribute("href"),
      ).toBe("/doc/r1/README.md");
      await user.click(
        screen.getByRole("menuitem", { name: "复制 Markdown 链接" }),
      );
      await waitFor(() =>
        expect(copied.at(-1)).toBe("http://localhost/raw/r1/README.md"),
      );
      // The right-clicked second-root document never became the open one.
      expect(window.location.pathname).toBe("/doc/r0/README.md");
    } finally {
      Reflect.deleteProperty(document, "execCommand");
    }
  });

  it("restores sidebar layout but removes the legacy stored document width", async () => {
    const user = userEvent.setup();
    window.localStorage.setItem(
      "m2h.preview.layout",
      JSON.stringify({
        sidebarOpen: false,
        sidebarWidth: 420,
        documentWidth: "wide",
      }),
    );
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    expect(document.querySelector(".reader-canvas-standard")).toBeTruthy();
    expect(
      JSON.parse(window.localStorage.getItem("m2h.preview.layout") ?? "{}"),
    ).not.toHaveProperty("documentWidth");
    expect(
      JSON.parse(window.localStorage.getItem("m2h.preview.layout") ?? "{}"),
    ).toHaveProperty("rightSidebarWidth", 240);
    expect(
      document
        .querySelector('[data-slot="sidebar-wrapper"]')
        ?.getAttribute("style"),
    ).toContain("420px");
    expect(
      document
        .querySelector('[data-slot="sidebar"]')
        ?.getAttribute("data-state"),
    ).toBe("collapsed");
    await user.hover(screen.getByRole("button", { name: "切换文件导航" }));
    expect(await screen.findByText("展开文件导航")).toBeTruthy();
  });

  it("reveals the active file in the mobile sheet even with the sidebar collapsed", async () => {
    // The mobile Sheet runs on its own openMobile state: a desktop session
    // that collapsed and persisted the sidebar leaves sidebarOpen=false even
    // while the mobile Sheet is open. The tree's visibility must follow the
    // Sheet, or the active-file reveal silently never runs and the reader
    // opens the tree with the current file hidden off-viewport.
    window.localStorage.setItem(
      "m2h.preview.layout",
      JSON.stringify({ sidebarOpen: false, sidebarWidth: 256 }),
    );
    // useIsMobile reads window.innerWidth inside its effect; stubbing keeps
    // this test on the mobile Sheet path and vi.unstubAllGlobals restores it
    // for the tests that follow.
    vi.stubGlobal("innerWidth", 375);
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    // Mobile: the persistent sidebar is gone; the trigger owns the Sheet.
    expect(
      document.querySelector('[data-slot="sidebar-container"]'),
    ).toBeNull();
    await user.click(screen.getByRole("button", { name: "切换文件导航" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog)
        .getByRole("button", {
          name: "README.md，README.md",
        })
        .getAttribute("aria-current"),
    ).toBe("page");

    // jsdom computes no geometry, so the reveal's math reserves its 8px
    // padding against a zero-height viewport and writes a deterministic
    // negative scrollTop. The signal is that the reveal ran at all — under
    // the stale desktop-only flag it never touches the viewport.
    const viewport = document.querySelector<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    expect(viewport).toBeTruthy();
    expect(viewport?.scrollTop).toBeLessThan(0);
  });

  it("shows empty, API, deleted-document, and attachment errors", async () => {
    let view = render(
      <App
        api={createAPI({
          listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
            kind: "directory",
            version: "0.9.1",
            roots: [
              {
                id: "r0",
                name: "docs",
                files: [],
              },
            ],
          }),
        })}
      />,
    );
    expect(await screen.findByText("目录中没有 Markdown 文件")).toBeTruthy();
    expect(window.location.pathname + window.location.search).toBe(
      "/doc/README.md",
    );
    view.unmount();

    // From the workspace root a failing listing leaves no document to open:
    // the reader owns the error (the sidebar shows the same text).
    window.history.replaceState(null, "", "/");
    view = render(
      <App
        api={createAPI({
          listFiles: vi
            .fn<PreviewAPI["listFiles"]>()
            .mockRejectedValue(new Error("offline")),
        })}
      />,
    );
    const listAlert = await screen.findByRole("alert");
    expect(listAlert.textContent).toContain("无法读取 Markdown 文件列表");
    view.unmount();

    // A deep link keeps its document: the listing failure is the sidebar's
    // own lightweight state and must not evict the rendered body.
    window.history.replaceState(null, "", "/doc/README.md");
    view = render(
      <App
        api={createAPI({
          listFiles: vi
            .fn<PreviewAPI["listFiles"]>()
            .mockRejectedValue(new Error("offline")),
        })}
      />,
    );
    expect(await screen.findByText("Body for README.md")).toBeTruthy();
    expect(screen.getByText("无法读取文件列表")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    view.unmount();

    // Set an explicit document route for the deleted-document request.
    window.history.replaceState(null, "", "/doc/README.md");
    view = render(
      <App
        api={createAPI({
          getDocument: vi
            .fn<PreviewAPI["getDocument"]>()
            .mockRejectedValue(new APIError(404, "not found")),
        })}
      />,
    );
    const notFound = await screen.findByRole("status");
    expect(notFound.textContent).toContain("您浏览的文档不存在或已被删除");
    expect(screen.queryByRole("alert")).toBeNull();
    view.unmount();

    render(
      <App
        api={createAPI({
          getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
            path: "README.md",
            title: "Readme API Title",
            html: '<img src="/assets/missing.png" alt="missing diagram">',
            frontmatter: null,
            toc: [],
          }),
        })}
      />,
    );
    const image = await screen.findByRole("img", { name: "missing diagram" });
    fireEvent.error(image);
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toContain(
        "/assets/missing.png",
      ),
    );

    // The in-place placeholder swap lives in the body DOM. Once it ran, the
    // element reports the fallback asset — a later error event from it (the
    // placeholder itself failing) must not overwrite the reported source or
    // double the warning.
    expect(image.dataset.m2hFallback).toBe("true");
    expect(image.dataset.m2hOriginalSrc).toBe("/assets/missing.png");
    expect(image.getAttribute("src")).toBe("/ui/image-load-failed.svg");
    fireEvent.error(image);
    await waitFor(() =>
      expect(document.querySelectorAll(".asset-warning")).toHaveLength(1),
    );
    expect(screen.getByRole("status").textContent).toContain(
      "/assets/missing.png",
    );
  });

  it("loads document images through the lazy pipeline transparently", async () => {
    render(
      <App
        api={createAPI({
          getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
            path: "README.md",
            title: "Readme API Title",
            html: '<p><img src="/assets/banner.png" alt="Banner"></p>',
            frontmatter: null,
            toc: [],
          }),
        })}
      />,
    );
    const image = await screen.findByRole("img", { name: "Banner" });
    // jsdom has no IntersectionObserver, so the eager fallback restored the
    // parked source right after mount — eager loading, not eager settling:
    // the machine follows the real load event before the busy marker drops.
    expect(image.getAttribute("src")).toBe("/assets/banner.png");
    expect(image.dataset.m2hLazyState).toBe("loading");
    expect(image.getAttribute("aria-busy")).toBe("true");
    fireEvent.load(image);
    await waitFor(() => expect(image.dataset.m2hLazyState).toBe("loaded"));
    expect(image.getAttribute("aria-busy")).toBeNull();
  });

  it("shows the empty-document state for blank bodies while keeping frontmatter", async () => {
    // Case A: a zero-byte Markdown file renders an empty body.
    let view = render(
      <App
        api={createAPI({
          getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
            path: "README.md",
            title: "Readme API Title",
            html: "",
            frontmatter: null,
            toc: [],
          }),
        })}
      />,
    );
    expect(await screen.findByText("当前文档无内容")).toBeTruthy();
    expect(document.querySelector(".reader-document")).toBeNull();
    view.unmount();

    // Case B: whitespace-only Markdown is just as empty.
    view = render(
      <App
        api={createAPI({
          getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
            path: "README.md",
            title: "Readme API Title",
            html: " \n ",
            frontmatter: null,
            toc: [],
          }),
        })}
      />,
    );
    expect(await screen.findByText("当前文档无内容")).toBeTruthy();
    view.unmount();

    // Case C: frontmatter over an empty body keeps the metadata panel above
    // the empty state instead of hiding it.
    view = render(
      <App
        api={createAPI({
          getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
            path: "README.md",
            title: "Readme API Title",
            html: "",
            frontmatter: {
              entries: [{ key: "author", value: "lzwang" }],
            },
            toc: [],
          }),
        })}
      />,
    );
    expect(await screen.findByText("当前文档无内容")).toBeTruthy();
    expect(screen.getByText("Frontmatter")).toBeTruthy();
    view.unmount();

    // Case D: a document with a real body never shows the empty state.
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");
    expect(screen.queryByText("当前文档无内容")).toBeNull();
  });

  it("renders frontmatter summary and a collapsed panel", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h1 id="top">Readme</h1>',
        frontmatter: {
          entries: [
            { key: "date", value: "2026-07-11" },
            { key: "tags", value: "- Go\n- Markdown" },
            { key: "author", value: "lzwang" },
          ],
          date: "2026-07-11",
          tags: ["Go", "Markdown"],
        },
        toc: [],
      }),
    });
    render(<App api={api} />);

    await screen.findByRole("heading", { name: "Readme", level: 1 });

    // Toolbar summary surfaces the normalized date and tags.
    const titleRegion = screen.getByRole("region", { name: "当前文档标题" });
    expect(within(titleRegion).getByText("2026-07-11")).toBeTruthy();
    expect(within(titleRegion).getByText("Go · Markdown")).toBeTruthy();

    // The frontmatter panel is present but collapsed by default.
    const panel = screen.getByText("Frontmatter").closest("details");
    if (panel === null) {
      throw new Error("frontmatter panel was not rendered");
    }
    expect(panel.hasAttribute("open")).toBe(false);
    expect(within(panel).getByText("3")).toBeTruthy();

    // Expanding opens the panel.
    await user.click(screen.getByText("Frontmatter"));
    expect(panel.hasAttribute("open")).toBe(true);
  });

  it("prefers created and updated dates over the generic date in the summary", async () => {
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h1 id="top">Readme</h1>',
        frontmatter: {
          entries: [
            { key: "create_at", value: "2026-08-20T11:20:00+08:00" },
            { key: "update_at", value: "2026-08-28T19:20:00+08:00" },
            { key: "date", value: "2026-08-15" },
          ],
          created: "2026-08-20",
          updated: "2026-08-28",
          date: "2026-08-15",
        },
        toc: [],
      }),
    });
    render(<App api={api} />);

    await screen.findByRole("heading", { name: "Readme", level: 1 });

    // Created and updated both surface; the generic date does not — it is
    // only the fallback when neither alias-normalized date exists.
    const titleRegion = screen.getByRole("region", { name: "当前文档标题" });
    expect(within(titleRegion).getByText("2026-08-20")).toBeTruthy();
    expect(within(titleRegion).getByText("2026-08-28")).toBeTruthy();
    expect(within(titleRegion).queryByText("2026-08-15")).toBeNull();

    const icons = Array.from(
      titleRegion.querySelectorAll(".document-meta svg"),
    ).map((svg) => svg.getAttribute("class") ?? "");
    expect(icons.some((cls) => cls.includes("lucide-calendar-plus"))).toBe(
      true,
    );
    expect(icons.some((cls) => cls.includes("lucide-calendar-sync"))).toBe(
      true,
    );
    expect(icons.some((cls) => cls.includes("lucide-calendar-days"))).toBe(
      false,
    );
  });

  it("shows the created date alone when only it exists", async () => {
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h1 id="top">Readme</h1>',
        frontmatter: {
          entries: [{ key: "create_date", value: "2026-08-20" }],
          created: "2026-08-20",
          date: "2026-08-15",
        },
        toc: [],
      }),
    });
    render(<App api={api} />);

    await screen.findByRole("heading", { name: "Readme", level: 1 });

    const titleRegion = screen.getByRole("region", { name: "当前文档标题" });
    expect(within(titleRegion).getByText("2026-08-20")).toBeTruthy();
    expect(within(titleRegion).queryByText("2026-08-15")).toBeNull();
  });

  it("keeps the panel but hides the summary without date or tags", async () => {
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h1 id="top">Readme</h1>',
        frontmatter: {
          entries: [{ key: "author", value: "lzwang" }],
        },
        toc: [],
      }),
    });
    render(<App api={api} />);

    await screen.findByRole("heading", { name: "Readme", level: 1 });

    expect(screen.queryByText("2026-07-11")).toBeNull();
    expect(screen.queryByText("Frontmatter")).toBeTruthy();
  });

  it("renders no frontmatter UI when metadata is absent", async () => {
    render(<App api={createAPI()} />);

    await screen.findByText("Body for README.md");
    expect(screen.queryByText("Frontmatter")).toBeNull();
  });

  it("preserves the Markdown DOM across theme changes", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const article = document.querySelector<HTMLElement>(".reader-document");
    if (article === null) {
      throw new Error("reader article was not rendered");
    }
    const paragraph = article.querySelector("p");
    if (paragraph === null) {
      throw new Error("document paragraph was not rendered");
    }

    await user.click(
      screen.getByRole("button", { name: "显示主题：跟随系统" }),
    );
    await user.click(
      await screen.findByRole("menuitemradio", { name: "深色" }),
    );

    // The article body is not rebuilt on a theme switch: the same paragraph
    // node survives. Only Mermaid SVGs regenerate (their colors are baked in),
    // which is covered at the renderer level — DOM identity, not innerHTML
    // equality, is the regression signal.
    expect(article.querySelector("p")).toBe(paragraph);
    expect(article.textContent).toContain("Body for README.md");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    // The stylesheet URL is stable across a theme switch: no ?mode= change, so
    // there is no new Markdown CSS request and no full-body style recalculation.
    expect(
      document.getElementById("m2h-markdown-styles")?.getAttribute("href"),
    ).toBe("/ui/markdown.css");
  });

  it("keeps focus on an in-body link when the resolved theme changes", async () => {
    const themeMedia = installThemeMedia(false);
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<p>read <a href="https://example.com">external link</a> here</p>',
        frontmatter: null,
        toc: [],
      }),
    });
    render(<App api={api} />);

    const link = await screen.findByRole("link", { name: "external link" });
    const article = document.querySelector<HTMLElement>(".reader-document");
    if (article === null) {
      throw new Error("reader article was not rendered");
    }
    const paragraph = article.querySelector("p");
    if (paragraph === null) {
      throw new Error("document paragraph was not rendered");
    }

    link.focus();
    expect(document.activeElement).toBe(link);

    // Flip the system preference while in "auto" mode: resolvedMode changes
    // but the article is not rebuilt, so the focused link and the paragraph
    // node keep their identity and focus.
    await act(async () => {
      themeMedia.setMatches(true);
    });

    expect(document.activeElement).toBe(link);
    expect(article.querySelector("p")).toBe(paragraph);
  });

  it("preserves enhanced Markdown DOM across width changes", async () => {
    const user = userEvent.setup();
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const article = document.querySelector<HTMLElement>(".reader-document");
    if (article === null) {
      throw new Error("reader article was not rendered");
    }

    article.innerHTML = '<div data-rich-enhanced="true">enhanced content</div>';

    await user.click(screen.getByRole("button", { name: "文档宽度：标准" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "宽" }));

    expect(article.querySelector('[data-rich-enhanced="true"]')).not.toBeNull();
    expect(article.textContent).toBe("enhanced content");
  });

  it("renders the table of contents with H2-H4 entries and highlights the active heading", async () => {
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h1 id="top">Readme</h1><h2 id="install">Install</h2><h3 id="homebrew">Homebrew</h3><p>body</p>',
        frontmatter: null,
        toc: [
          { level: 1, id: "top", text: "Readme" },
          { level: 2, id: "install", text: "Install" },
          { level: 3, id: "homebrew", text: "Homebrew" },
          { level: 5, id: "deep", text: "Deep" },
        ],
      }),
    });
    render(<App api={api} />);

    const nav = await screen.findByRole("navigation", { name: "文档目录" });
    // H1 (already the document title) and H5 (too deep) are excluded.
    expect(within(nav).getByRole("link", { name: "Install" })).toBeTruthy();
    expect(within(nav).getByRole("link", { name: "Homebrew" })).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: "Readme" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Deep" })).toBeNull();

    expect(screen.getByRole("button", { name: "隐藏文档目录" })).toBeTruthy();

    // Pinned to the top of the document, no section is active yet so the URL
    // stays clean and no TOC link reports the current location.
    expect(within(nav).queryByRole("link", { current: "location" })).toBeNull();

    // Scrolling partway down: every heading sits at top:0 in jsdom, so the last
    // heading (the H5) becomes the active position and the TOC highlights its
    // nearest H2–H4 ancestor.
    await driveWindowScroll(100);
    expect(
      await screen.findByRole("link", {
        name: "Homebrew",
        current: "location",
      }),
    ).toBeTruthy();
  });

  it("toggles the table of contents off and on through the toolbar", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("navigation", { name: "文档目录" });
    expect(window.location.search).toBe("");

    // The floating jump pair shifts left of the rail (CSS offsets it by
    // --reader-toc-width); the attribute is the toggle the CSS keys on.
    const readerNavigation = document.querySelector(".reader-navigation");
    expect(readerNavigation?.getAttribute("data-toc-visible")).toBe("true");
    // The rail scrolls through the same transient-scrollbar ScrollArea as
    // the sidebar.
    expect(
      document.querySelector(
        '.reader-toc-scroll[data-scrollbar-visibility="scrolling"]',
      ),
    ).not.toBeNull();

    await user.click(screen.getByRole("button", { name: "隐藏文档目录" }));
    expect(screen.queryByRole("navigation", { name: "文档目录" })).toBeNull();
    expect(window.location.search).toBe("?toc=false");
    // No rail: the pair hugs the viewport's right edge again.
    expect(readerNavigation?.getAttribute("data-toc-visible")).toBe("false");

    await user.click(screen.getByRole("button", { name: "显示文档目录" }));
    expect(
      await screen.findByRole("navigation", { name: "文档目录" }),
    ).toBeTruthy();
    expect(window.location.search).toBe("");
  });

  it("disables the TOC toggle and omits the panel without H2-H4 headings", async () => {
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const toggle = screen.getByRole("button", { name: "当前文档没有目录" });
    expect((toggle as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole("navigation", { name: "文档目录" })).toBeNull();
    // The narrow-screen sheet trigger follows the same availability rule.
    expect(screen.queryByRole("button", { name: "打开文档目录" })).toBeNull();
  });

  it("opens the narrow-screen TOC sheet, navigates, and leaves the rail state alone", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    render(<App api={api} />);

    await user.click(
      await screen.findByRole("button", { name: "打开文档目录" }),
    );
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("link", { name: "Install" }));

    // The sheet hands the scroll to the next frame after closing; the shared
    // heading navigator then records the fragment through the URL funnel.
    await expect.poll(() => window.location.hash).toBe("#install");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // The sheet is a transient UI: the persistent rail state stays untouched.
    expect(window.location.search).toBe("");
    expect(screen.getByRole("button", { name: "隐藏文档目录" })).toBeTruthy();
  });

  it("scrolls to a Unicode heading and records the hash when a TOC entry is clicked", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="安装">安装</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "安装", text: "安装" }],
      }),
    });
    render(<App api={api} />);
    const link = await screen.findByRole("link", { name: "安装" });
    await user.click(link);
    expect(scrollIntoViewMock).toHaveBeenCalledWith(
      expect.objectContaining({ block: "start" }),
    );
    expect(window.location.hash).toBe(`#${encodeURIComponent("安装")}`);
  });

  it("does not reload the document for a same-document fragment link", async () => {
    const user = userEvent.setup();
    const getDocument = vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
      path: "README.md",
      title: "Readme API Title",
      html: '<h2 id="section">Section</h2><p><a href="#section">jump</a></p>',
      frontmatter: null,
      toc: [{ level: 2, id: "section", text: "Section" }],
    });
    const api = createAPI({ getDocument });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Section" });
    expect(getDocument).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole("link", { name: "jump" }));
    // The fragment resolves inside the open document, so it scrolls in place and
    // updates the hash without fetching the document again.
    expect(getDocument).toHaveBeenCalledTimes(1);
    expect(scrollIntoViewMock).toHaveBeenCalledWith(
      expect.objectContaining({ block: "start" }),
    );
    expect(window.location.pathname + window.location.hash).toBe(
      "/doc/README.md#section",
    );
  });

  it("syncs the URL hash to the active heading while scrolling, even with the TOC hidden", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="alpha">Alpha</h2><h2 id="beta">Beta</h2>',
        frontmatter: null,
        toc: [
          { level: 2, id: "alpha", text: "Alpha" },
          { level: 2, id: "beta", text: "Beta" },
        ],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Alpha" });
    // Pinned at the top, the URL stays clean.
    expect(window.location.hash).toBe("");

    // With the TOC panel hidden the URL must still follow the reading position.
    await user.click(screen.getByRole("button", { name: "隐藏文档目录" }));

    // Scrolled partway down: every heading sits at top:0 in jsdom, so the spy
    // reports the last heading "beta" and the URL follows via replaceState.
    await settleScrollPosition();
    expect(window.location.hash).toBe("#beta");
    expect(window.location.search).toBe("?toc=false");
  });

  it("does not reload when a heading permalink is clicked", async () => {
    const getDocument = vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
      path: "README.md",
      title: "Readme API Title",
      html: '<h2 id="section">Section</h2>',
      frontmatter: null,
      toc: [{ level: 2, id: "section", text: "Section" }],
    });
    const api = createAPI({ getDocument });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Section" });
    const anchor = document.querySelector(".markdown-body .m2h-heading-anchor");
    if (!(anchor instanceof HTMLAnchorElement)) {
      throw new Error("heading permalink was not rendered");
    }
    expect(anchor.getAttribute("href")).toBe("#section");

    scrollIntoViewMock.mockClear();
    await act(async () => {
      fireEvent.click(anchor);
    });
    // A permalink is a same-document link: it scrolls and updates the hash
    // without fetching the document again.
    expect(getDocument).toHaveBeenCalledTimes(1);
    expect(scrollIntoViewMock).toHaveBeenCalledWith(
      expect.objectContaining({ block: "start" }),
    );
    expect(window.location.hash).toBe("#section");
  });

  it("locates a Unicode heading from a deep link", async () => {
    window.history.replaceState(
      null,
      "",
      `/doc/README.md#${encodeURIComponent("安装")}`,
    );
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="安装">安装</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "安装", text: "安装" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "安装" });
    await waitFor(() =>
      expect(scrollIntoViewMock).toHaveBeenCalledWith(
        expect.objectContaining({ block: "start" }),
      ),
    );
    await settleScrollPosition();
    expect(window.location.hash).toBe(`#${encodeURIComponent("安装")}`);
  });

  it("locates a duplicate heading by its suffixed id", async () => {
    window.history.replaceState(null, "", "/doc/README.md#foo-1");
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="foo">First</h2><h2 id="foo-1">Second</h2>',
        frontmatter: null,
        toc: [
          { level: 2, id: "foo", text: "First" },
          { level: 2, id: "foo-1", text: "Second" },
        ],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Second" });
    await waitFor(() =>
      expect(scrollIntoViewMock).toHaveBeenCalledWith(
        expect.objectContaining({ block: "start" }),
      ),
    );
    await settleScrollPosition();
    expect(window.location.hash).toBe("#foo-1");
  });

  it("restores the saved pixel offset after a reload, ignoring the fragment", async () => {
    // A reload must return to the exact pixel the tab saved for the document —
    // the URL fragment only names the enclosing section. Model the
    // NavigationTiming entry a reload produces, plus the saved offset.
    vi.spyOn(performance, "getEntriesByType").mockReturnValue([
      { type: "reload" } as unknown as PerformanceEntry,
    ]);
    saveScrollPosition("guides/setup.md", 4287);
    window.history.replaceState(null, "", "/doc/guides/setup.md#install");
    // scrollIntoView is a shared mock in the test setup; reset it so the count
    // reflects only this test's landing decision.
    scrollIntoViewMock.mockClear();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "guides/setup.md",
        title: "Setup API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    const scrollTo = vi.fn<typeof window.scrollTo>();
    Object.defineProperty(window, "scrollTo", {
      configurable: true,
      writable: true,
      value: scrollTo,
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Install" });
    expect(scrollTo).toHaveBeenCalledWith(0, 4287);
    expect(scrollIntoViewMock).not.toHaveBeenCalled();
    // The URL keeps its fragment: the scroll spy resyncs it only from real
    // scroll events once the restore lands.
    expect(window.location.hash).toBe("#install");
  });

  it("falls back to the fragment after a reload with nothing saved", async () => {
    vi.spyOn(performance, "getEntriesByType").mockReturnValue([
      { type: "reload" } as unknown as PerformanceEntry,
    ]);
    window.history.replaceState(null, "", "/doc/guides/setup.md#install");
    scrollIntoViewMock.mockClear();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "guides/setup.md",
        title: "Setup API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Install" });
    expect(scrollIntoViewMock).toHaveBeenCalledWith(
      expect.objectContaining({ block: "start" }),
    );
  });

  it("persists the window scroll offset per document and flushes it on pagehide", async () => {
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("heading", { level: 2, name: "Install" });
    // A scroll drives the rAF-throttled saver (rAF is setTimeout(0) in the test
    // setup, so one macrotask turn is enough).
    await driveWindowScroll(250);
    expect(readScrollPosition("README.md")).toBe(250);
    // A scroll followed immediately by pagehide never runs its rAF: the flush
    // must persist the offset synchronously.
    await act(async () => {
      Object.defineProperty(window, "scrollY", {
        configurable: true,
        value: 310,
      });
      fireEvent.scroll(window);
      window.dispatchEvent(new Event("pagehide"));
      await new Promise((resolve) => {
        setTimeout(resolve, 0);
      });
    });
    expect(readScrollPosition("README.md")).toBe(310);
  });

  it("shows floating jump buttons that reflect the scroll boundaries", async () => {
    // Model a tall document: jsdom reports no layout, so the scrollable height
    // is stubbed directly on the scrolling element. Earlier tests leave the
    // window mid-scroll, so pin the viewport to the top before mounting.
    Object.defineProperty(document.documentElement, "scrollHeight", {
      configurable: true,
      value: 4000,
    });
    await driveWindowScroll(0);
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const top = screen.getByRole("button", { name: "回到顶部" });
    const bottom = screen.getByRole("button", { name: "前往底部" });
    // Pinned at the very top, jumping up is a no-op.
    expect((top as HTMLButtonElement).disabled).toBe(true);
    expect((bottom as HTMLButtonElement).disabled).toBe(false);

    // Mid-document: both edges are reachable.
    await driveWindowScroll(2000);
    expect((top as HTMLButtonElement).disabled).toBe(false);
    expect((bottom as HTMLButtonElement).disabled).toBe(false);

    // At the bottom edge the downward jump disables instead.
    await driveWindowScroll(4000);
    expect((top as HTMLButtonElement).disabled).toBe(false);
    expect((bottom as HTMLButtonElement).disabled).toBe(true);
  });

  it("jumps to the top and bottom with smooth window scrolling", async () => {
    const user = userEvent.setup();
    Object.defineProperty(document.documentElement, "scrollHeight", {
      configurable: true,
      value: 4000,
    });
    const scrollTo = vi.fn<typeof window.scrollTo>();
    Object.defineProperty(window, "scrollTo", {
      configurable: true,
      writable: true,
      value: scrollTo,
    });
    await driveWindowScroll(0);
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");
    // Start mid-document so both jumps are enabled.
    await driveWindowScroll(2000);

    await user.click(screen.getByRole("button", { name: "前往底部" }));
    expect(scrollTo).toHaveBeenCalledWith({ top: 4000, behavior: "smooth" });

    await user.click(screen.getByRole("button", { name: "回到顶部" }));
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: "smooth" });
  });

  it("disables both jump buttons when the document fits the viewport", async () => {
    // No scrollable overflow (jsdom's own geometry) and a fresh viewport:
    // both edges are already reached.
    Object.defineProperty(document.documentElement, "scrollHeight", {
      configurable: true,
      value: 0,
    });
    await driveWindowScroll(0);
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    // jsdom's document has no scrollable overflow: both edges are already
    // reached, so neither jump is offered.
    expect(
      (screen.getByRole("button", { name: "回到顶部" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    expect(
      (screen.getByRole("button", { name: "前往底部" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("refreshes the jump states when late content grows the document", async () => {
    // Capture ResizeObserver callbacks so the test can deliver the resize a
    // client-rendered body growth fires — no scroll or resize event at all.
    const callbacks: ResizeObserverCallback[] = [];
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: ResizeObserverCallback) {
          callbacks.push(callback);
        }
        observe(): void {}
        unobserve(): void {}
        disconnect(): void {}
      },
    );
    render(<App api={createAPI()} />);
    await screen.findByText("Body for README.md");

    const bottom = screen.getByRole("button", {
      name: "前往底部",
    }) as HTMLButtonElement;
    // Mount-time geometry: the (empty) document fits the viewport.
    expect(bottom.disabled).toBe(true);

    // The body renders after mount and grows far past the viewport; the
    // document resize must flip the bottom jump back on.
    Object.defineProperty(document.documentElement, "scrollHeight", {
      configurable: true,
      value: 4000,
    });
    await act(async () => {
      for (const callback of callbacks) {
        callback([], {} as ResizeObserver);
      }
      await new Promise((resolve) => {
        setTimeout(resolve, 0);
      });
    });
    expect(bottom.disabled).toBe(false);
  });

  it("lands a deep link into the second root and switches roots in place", async () => {
    window.history.replaceState(null, "", "/doc/r1/README.md#section");
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockImplementation(async (path: string) => ({
        path,
        title: path.startsWith("r1/") ? "Beta Readme" : "Alpha Readme",
        html: path.startsWith("r1/")
          ? '<h2 id="section">Section</h2>'
          : "<p>Alpha body</p>",
        frontmatter: null,
        toc: path.startsWith("r1/")
          ? [{ level: 2, id: "section", text: "Section" }]
          : [],
      }));
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "README.md", name: "README.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [{ path: "README.md", name: "README.md" }],
          },
        ],
      }),
      getDocument,
    });
    render(<App api={api} />);

    // A fresh #hash link into the second root opens that root's same-named
    // document (not the primary's) and scrolls to the section.
    await screen.findByRole("heading", { level: 2, name: "Section" });
    expect(getDocument).toHaveBeenCalledWith(
      "r1/README.md",
      expect.any(AbortSignal),
    );
    await waitFor(() =>
      expect(scrollIntoViewMock).toHaveBeenCalledWith(
        expect.objectContaining({ block: "start" }),
      ),
    );
    expect(window.location.pathname + window.location.hash).toBe(
      "/doc/r1/README.md#section",
    );

    // Switching to the first root's copy pushes its own virtual path. The
    // first root starts collapsed (the deep link lives in the second), so it
    // opens first.
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "alpha" }));
    await user.click(
      screen.getByRole("button", { name: "README.md，r0/README.md" }),
    );
    await screen.findByText("Alpha body");
    expect(window.location.pathname).toBe("/doc/r0/README.md");
  });

  it("restores per-root scroll positions independently after a reload", async () => {
    // The two roots hold same-named documents; their saved offsets must never
    // leak across the virtual key boundary.
    vi.spyOn(performance, "getEntriesByType").mockReturnValue([
      { type: "reload" } as unknown as PerformanceEntry,
    ]);
    saveScrollPosition("r0/README.md", 111);
    saveScrollPosition("r1/README.md", 222);
    window.history.replaceState(null, "", "/doc/r1/README.md");
    const getDocument = vi
      .fn<PreviewAPI["getDocument"]>()
      .mockImplementation(async (path: string) => ({
        path,
        title: path.startsWith("r1/") ? "Beta Readme" : "Alpha Readme",
        html: `<p>Body for ${path}</p>`,
        frontmatter: null,
        toc: [],
      }));
    const api = createAPI({
      listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue({
        kind: "workspace",
        version: "0.9.1",
        roots: [
          {
            id: "r0",
            name: "alpha",
            files: [{ path: "README.md", name: "README.md" }],
          },
          {
            id: "r1",
            name: "beta",
            files: [{ path: "README.md", name: "README.md" }],
          },
        ],
      }),
      getDocument,
    });
    const scrollTo = vi.fn<typeof window.scrollTo>();
    Object.defineProperty(window, "scrollTo", {
      configurable: true,
      writable: true,
      value: scrollTo,
    });
    render(<App api={api} />);

    // The reloaded tab returns to the second root's own pixel offset.
    await screen.findByText("Body for r1/README.md");
    expect(scrollTo).toHaveBeenCalledWith(0, 222);

    // Switching documents restores the first root's own offset. The first
    // root starts collapsed, so it opens first.
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "alpha" }));
    await user.click(
      screen.getByRole("button", { name: "README.md，r0/README.md" }),
    );
    await screen.findByText("Body for r0/README.md");
    expect(scrollTo).toHaveBeenCalledWith(0, 111);
    expect(readScrollPosition("r1/README.md")).toBe(222);
  });

  it("keeps toc and width query parameters independent", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      getDocument: vi.fn<PreviewAPI["getDocument"]>().mockResolvedValue({
        path: "README.md",
        title: "Readme API Title",
        html: '<h2 id="install">Install</h2>',
        frontmatter: null,
        toc: [{ level: 2, id: "install", text: "Install" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByRole("navigation", { name: "文档目录" });

    await user.click(screen.getByRole("button", { name: "隐藏文档目录" }));
    await user.click(screen.getByRole("button", { name: "文档宽度：标准" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "宽" }));
    expect(window.location.search).toBe("?width=wide&toc=false");
  });
});

describe("image lightbox integration", () => {
  function lightboxAPI(htmls: Record<string, string>): PreviewAPI {
    return createAPI({
      getDocument: vi
        .fn<PreviewAPI["getDocument"]>()
        .mockImplementation(async (path: string) => {
          const html = htmls[path];
          return {
            path,
            title: "Readme API Title",
            html: html ?? `<p>Body for ${path}</p>`,
            frontmatter: null,
            toc: [],
          };
        }),
    });
  }

  // jsdom never delivers image load events, and the eager fallback restores
  // sources without settling the machine: while an image is loading its
  // magnifier trigger stays hidden. Hand the document's loading images their
  // load events, exactly as a browser finishing the fetch would, so the
  // withheld presentation comes back.
  async function deliverImageLoads(): Promise<void> {
    await waitFor(() =>
      expect(
        document.querySelectorAll('img[data-m2h-lazy-state="loading"]').length,
      ).toBeGreaterThan(0),
    );
    document
      .querySelectorAll<HTMLImageElement>('img[data-m2h-lazy-state="loading"]')
      .forEach((image) => {
        image.dispatchEvent(new Event("load"));
      });
  }

  it("opens the lightbox from a dynamically injected trigger click", async () => {
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md":
            '<p><img src="/banner.png" alt="Banner"></p><p><img src="/logo.png" alt="Logo"></p>',
        })}
      />,
    );
    await deliverImageLoads();
    const triggers = await screen.findAllByRole("button", { name: "查看大图" });
    expect(triggers).toHaveLength(2);

    await user.click(triggers[1] as HTMLButtonElement);

    // The lightbox carries the clicked image's snapshot (document-order index
    // 1) and the whole document's image list. The snapshot src is the browser-
    // resolved URL (currentSrc), not the raw attribute.
    const dialog = await screen.findByRole("dialog", { name: "视觉内容预览" });
    const image = dialog.querySelector("img");
    expect(image?.getAttribute("src")).toContain("/logo.png");
    expect(screen.getByText("2 / 2")).toBeTruthy();
  });

  it("keeps intercepting plain markdown links beside image triggers", async () => {
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md":
            '<p><a href="/doc/guides/setup.md">Setup guide</a></p><p><img src="/banner.png" alt="Banner"></p>',
        })}
      />,
    );
    await deliverImageLoads();
    await screen.findAllByRole("button", { name: "查看大图" });

    // The link interception path is untouched by the lightbox delegation.
    await user.click(screen.getByRole("link", { name: "Setup guide" }));
    await screen.findByText("Body for guides/setup.md");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("follows a linked image's anchor instead of opening the lightbox", async () => {
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md":
            '<p><a href="/doc/guides/setup.md"><img src="/banner.png" alt="Banner"></a></p>',
        })}
      />,
    );
    await deliverImageLoads();
    await screen.findAllByRole("button", { name: "查看大图" });

    // Pressing the image itself keeps the link semantics: the document
    // switches, and no lightbox appears.
    await user.click(screen.getByRole("img", { name: "Banner" }));
    await screen.findByText("Body for guides/setup.md");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens the lightbox from a linked image's magnifier trigger", async () => {
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md":
            '<p><a href="/doc/guides/setup.md"><img src="/banner.png" alt="Banner"></a></p>',
        })}
      />,
    );
    await deliverImageLoads();
    await user.click(
      (
        await screen.findAllByRole("button", { name: "查看大图" })
      )[0] as HTMLButtonElement,
    );

    const dialog = await screen.findByRole("dialog", { name: "视觉内容预览" });
    expect(dialog.querySelector("img")?.getAttribute("src")).toContain(
      "/banner.png",
    );
  });

  it("keeps the lightbox open across a theme switch", async () => {
    // The modal lightbox blocks the toolbar, so the theme flips the way it
    // can while viewing: the system preference changing under "auto" mode.
    const theme = installThemeMedia(false);
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md": '<p><img src="/banner.png" alt="Banner"></p>',
        })}
      />,
    );
    await deliverImageLoads();
    await user.click(
      (
        await screen.findAllByRole("button", { name: "查看大图" })
      )[0] as HTMLButtonElement,
    );
    await screen.findByRole("dialog", { name: "视觉内容预览" });

    // Switching the resolved theme re-renders Mermaid only; the article — and
    // the lightbox riding beside it — must survive.
    await act(async () => {
      theme.setMatches(true);
    });
    expect(document.documentElement.classList).toContain("dark");
    expect(
      await screen.findByRole("dialog", { name: "视觉内容预览" }),
    ).toBeTruthy();
    // The body was not re-enhanced either: still exactly one trigger. (The
    // modal dialog inerts the article, so this is a DOM query, not a role
    // query.)
    expect(document.querySelectorAll(".m2h-lightbox-trigger")).toHaveLength(1);
  });

  // Cross-feature regression: a sortable table reorders <tr> rows after the
  // triggers were injected. The pressed trigger must open the image currently
  // beside it, not whatever held its position when the body was enhanced.
  it("opens the image beside the pressed trigger after table rows reorder", async () => {
    const user = userEvent.setup();
    render(
      <App
        api={lightboxAPI({
          "README.md": `<table><thead><tr><th>Name</th><th>Image</th></tr></thead>
            <tbody>
              <tr><td>Alpha</td><td><img src="/a.png" alt="A"></td></tr>
              <tr><td>Beta</td><td><img src="/b.png" alt="B"></td></tr>
            </tbody></table>`,
        })}
      />,
    );
    await deliverImageLoads();
    const triggers = await screen.findAllByRole("button", { name: "查看大图" });
    expect(triggers).toHaveLength(2);

    // What Tablesort's afterSort does to the DOM: the Beta row is moved to
    // the front, so the first trigger in document order is Beta's.
    const rows = document.querySelectorAll("tbody tr");
    rows[0]?.parentElement?.prepend(rows[1] as Node);

    await user.click(
      (
        await screen.findAllByRole("button", { name: "查看大图" })
      )[0] as HTMLButtonElement,
    );

    const dialog = await screen.findByRole("dialog", { name: "视觉内容预览" });
    expect(dialog.querySelector("img")?.getAttribute("src")).toContain(
      "/b.png",
    );
    expect(screen.getByText("1 / 2")).toBeTruthy();
  });
});

describe("App global full-text search", () => {
  // Opens the dialog (the caller has already fired the shortcut), types a
  // query into the debounced state machine, and returns the dialog scope —
  // result buttons are looked up inside it because their accessible name
  // ("标题，路径") is deliberately identical to the sidebar's row buttons.
  async function searchFor(
    user: ReturnType<typeof userEvent.setup>,
    query: string,
  ): Promise<HTMLElement> {
    const dialog = await screen.findByRole("dialog", { name: "全文搜索" });
    await user.type(
      within(dialog).getByRole("searchbox", { name: "全文搜索" }),
      query,
    );
    return dialog;
  }

  it("opens the workspace search with Ctrl+K and Meta+K", async () => {
    const api = createAPI();
    render(<App api={api} />);
    await screen.findByText("Body for README.md");
    expect(screen.queryByRole("button", { name: "全文搜索" })).toBeNull();

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    expect(screen.getByRole("dialog", { name: "全文搜索" })).toBeTruthy();

    fireEvent.keyDown(window, { key: "k", metaKey: true });
    expect(screen.getByRole("dialog", { name: "全文搜索" })).toBeTruthy();
  });

  it("selects a cross-document result through the normal navigation", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      search: vi.fn<PreviewAPI["search"]>().mockResolvedValue({
        query: "needle",
        results: [{ path: "guides/setup.md", title: "Setup API Title" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const dialog = await searchFor(user, "needle");
    await user.click(
      await within(dialog).findByRole("button", {
        name: "Setup API Title，guides/setup.md",
      }),
    );

    expect(api.getDocument).toHaveBeenLastCalledWith(
      "guides/setup.md",
      expect.any(AbortSignal),
    );
    expect(window.location.pathname).toBe("/doc/guides/setup.md");
    await screen.findByText("Body for guides/setup.md");
  });

  it("navigates in place when the hit is in the current document", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      search: vi.fn<PreviewAPI["search"]>().mockResolvedValue({
        query: "needle",
        results: [
          {
            path: "README.md",
            title: "Readme API Title",
            heading: { id: "section-two", text: "Section Two" },
          },
        ],
      }),
    });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const dialog = await searchFor(user, "needle");
    await user.click(
      await within(dialog).findByRole("button", {
        name: "Readme API Title，README.md",
      }),
    );

    // The current document is never refetched; only the fragment moves.
    expect(api.getDocument).toHaveBeenCalledTimes(1);
    expect(window.location.hash).toBe("#section-two");
  });

  it.each(["README.md", "guides/setup.md"])(
    "activates a headingless tab search hit in %s",
    async (path) => {
      const user = userEvent.setup();
      const html = `<h2 id="outer">Outer</h2><div class="m2h-tabbed-set"><input class="m2h-tabbed-radio" type="radio" name="searchtab" id="first" checked><input class="m2h-tabbed-radio" type="radio" name="searchtab" id="second"><div class="m2h-tabbed-content"><section class="m2h-tabbed-panel" data-m2h-tab-id="first">First</section><section class="m2h-tabbed-panel" data-m2h-tab-id="second">needle</section></div></div>`;
      const api = createAPI({
        getDocument: vi
          .fn<PreviewAPI["getDocument"]>()
          .mockImplementation(async (requested: string) => ({
            path: requested,
            title: "Tabs",
            html,
            frontmatter: null,
            toc: [{ id: "outer", text: "Outer", level: 2 }],
          })),
        search: vi.fn<PreviewAPI["search"]>().mockResolvedValue({
          query: "needle",
          results: [
            {
              path,
              title: "Tabs",
              tabId: "second",
              heading: { id: "outer", text: "Outer" },
            },
          ],
        }),
      });
      const scroll = vi
        .spyOn(Element.prototype, "scrollIntoView")
        .mockImplementation(() => {});
      render(<App api={api} />);
      await screen.findByText("First");
      fireEvent.keyDown(window, { key: "k", ctrlKey: true });
      const dialog = await searchFor(user, "needle");
      await user.click(
        await within(dialog).findByRole("button", { name: `Tabs，${path}` }),
      );
      await waitFor(() =>
        expect(
          document.querySelector<HTMLInputElement>("#second")?.checked,
        ).toBe(true),
      );
      expect(scroll.mock.instances.at(-1)).toBe(
        document.querySelector('[data-m2h-tab-id="second"]'),
      );
      expect(window.location.hash).toBe("");
      expect(api.getDocument).toHaveBeenCalledTimes(
        path === "README.md" ? 1 : 2,
      );
    },
  );

  it("returns the reader to the top for a metadata-only hit", async () => {
    const user = userEvent.setup();
    const api = createAPI({
      search: vi.fn<PreviewAPI["search"]>().mockResolvedValue({
        query: "needle",
        results: [{ path: "README.md", title: "Readme API Title" }],
      }),
    });
    render(<App api={api} />);
    await screen.findByText("Body for README.md");

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const dialog = await searchFor(user, "needle");
    await user.click(
      await within(dialog).findByRole("button", {
        name: "Readme API Title，README.md",
      }),
    );

    expect(api.getDocument).toHaveBeenCalledTimes(1);
    expect(window.location.hash).toBe("");
  });
});

function createAPI(overrides: Partial<PreviewAPI> = {}): PreviewAPI {
  return {
    listFiles: vi.fn<PreviewAPI["listFiles"]>().mockResolvedValue(initialFiles),
    getRecent: vi
      .fn<PreviewAPI["getRecent"]>()
      .mockResolvedValue({ created: [], updated: [] }),
    getDocument: vi
      .fn<PreviewAPI["getDocument"]>()
      .mockImplementation(async (path: string) => {
        const file = initialFiles.roots[0]?.files.find(
          (candidate) => candidate.path === path,
        );
        if (file === undefined) {
          throw new APIError(404, "not found");
        }
        return {
          path,
          title: file.name.replace(/\.md$/, ""),
          html: `<p>Body for ${path}</p>`,
          frontmatter: null,
          toc: [],
        };
      }),
    getMarkdown: vi
      .fn<PreviewAPI["getMarkdown"]>()
      .mockImplementation(async (path: string) => {
        const file = initialFiles.roots[0]?.files.find(
          (candidate) => candidate.path === path,
        );
        if (file === undefined) {
          throw new APIError(404, "not found");
        }
        return `# Raw source of ${path}\n`;
      }),
    getFileMetadata: vi
      .fn<PreviewAPI["getFileMetadata"]>()
      .mockImplementation(async (path: string) => {
        const file = initialFiles.roots[0]?.files.find(
          (candidate) => candidate.path === path,
        );
        if (file === undefined) {
          throw new APIError(404, "not found");
        }
        return { title: file.name.replace(/\.md$/, "") };
      }),
    search: vi
      .fn<PreviewAPI["search"]>()
      .mockResolvedValue({ query: "", results: [] }),
    ...overrides,
  };
}

// jsdom does not reflect layout or scroll offsets, so a real "scrolled to a
// heading" state never reaches the heading spy. Model it explicitly (a
// mid-document offset plus a scroll event on the window, which is the scroller)
// so the spy reports the active section and the URL-sync logic settles before
// assertions read the hash.
async function driveWindowScroll(offset: number): Promise<void> {
  Object.defineProperty(window, "scrollY", {
    configurable: true,
    value: offset,
  });
  await act(async () => {
    fireEvent.scroll(window);
    await new Promise((resolve) => {
      setTimeout(resolve, 0);
    });
  });
}

async function settleScrollPosition(): Promise<void> {
  await driveWindowScroll(100);
}

// installThemeMedia swaps window.matchMedia for a controllable prefers-color-
// scheme query so a test can flip the system theme (and thus resolvedMode in
// "auto" mode) without going through the theme menu — exercising the same
// resolved-mode change path while leaving document focus untouched.
function installThemeMedia(initialMatches: boolean): {
  setMatches(matches: boolean): void;
} {
  const listeners = new Set<(event: { matches: boolean }) => void>();
  const media = {
    matches: initialMatches,
    media: "(prefers-color-scheme: dark)",
    onchange: null as ((event: { matches: boolean }) => void) | null,
    addEventListener(
      _type: string,
      listener: (event: { matches: boolean }) => void,
    ): void {
      listeners.add(listener);
    },
    removeEventListener(
      _type: string,
      listener: (event: { matches: boolean }) => void,
    ): void {
      listeners.delete(listener);
    },
    addListener(listener: (event: { matches: boolean }) => void): void {
      listeners.add(listener);
    },
    removeListener(listener: (event: { matches: boolean }) => void): void {
      listeners.delete(listener);
    },
    dispatchEvent(): boolean {
      return true;
    },
  };
  vi.spyOn(window, "matchMedia").mockImplementation((query: string) => {
    if (query === "(prefers-color-scheme: dark)") {
      return media as unknown as MediaQueryList;
    }
    return { ...media, media: query } as unknown as MediaQueryList;
  });
  return {
    setMatches(matches: boolean) {
      media.matches = matches;
      for (const listener of listeners) {
        listener({ matches });
      }
    },
  };
}
