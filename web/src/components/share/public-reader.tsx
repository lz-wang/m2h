import { ImageOff } from "lucide-react";
import {
  type CSSProperties,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";

import { APIError, getSharedDocument } from "../../api";
import { useCopyStatus } from "../../hooks/use-copy-status";
import { useTheme } from "../../hooks/use-theme";
import { activateTabForElement } from "../../lib/tabbed";
import { decodeHeadingHash, encodeHeadingHash, readRoute } from "../../model";
import { useHeadingNavigation } from "../../use-heading-navigation";
import { useHeadingSpy } from "../../use-heading-spy";
import { PreviewContent } from "../preview-content";
import { ReaderFooter } from "../reader-footer";
import { DocumentWidthMenu, ThemeMenu } from "../reader-preferences";
import {
  TableOfContentsPanel,
  TableOfContentsSheet,
  TOCToggle,
} from "../table-of-contents";
import { TooltipProvider } from "../ui/tooltip";
import { DocumentShareMenu } from "./document-share-menu";

type PublicDocument = Awaited<ReturnType<typeof getSharedDocument>>;
type PublicState =
  | { phase: "loading-document" | "not-found"; document: null }
  | { phase: "error"; document: null; message: string }
  | { phase: "ready"; document: PublicDocument };

export function PublicReader({ id }: { id: string }) {
  const { copyStatus, announceCopyStatus } = useCopyStatus();
  const [preferences] = useState(() =>
    readRoute(location.pathname, location.search),
  );
  const [mode, setMode] = useState(preferences.mode);
  const [width, setWidth] = useState(preferences.width);
  const [toc, setToc] = useState(preferences.toc);
  const resolvedMode = useTheme(mode);
  const [state, setState] = useState<PublicState>({
    phase: "loading-document",
    document: null,
  });
  const [revision, setRevision] = useState(0);
  const [visualError, setVisualError] = useState<string | null>(null);
  const container = useRef<HTMLDivElement>(null);
  const headings = state.document?.toc ?? [];
  const active = useHeadingSpy(headings, container, state.phase === "ready");
  const navigate = useHeadingNavigation(container, (heading) => {
    history.replaceState(
      history.state,
      "",
      location.pathname + location.search + encodeHeadingHash(heading ?? ""),
    );
  });

  useEffect(() => {
    const controller = new AbortController();
    void getSharedDocument(id, controller.signal).then(
      (document) => {
        if (!controller.signal.aborted) setState({ phase: "ready", document });
      },
      (error: unknown) => {
        if (!controller.signal.aborted) {
          const status = error instanceof APIError ? error.status : undefined;
          if (status === 404) {
            setState({ phase: "not-found", document: null });
          } else {
            setState({
              phase: "error",
              document: null,
              message:
                status === 422
                  ? "分享文档的 Frontmatter 无效。请联系分享者修正文档。"
                  : "无法加载分享文档，请稍后重试。",
            });
          }
        }
      },
    );
    return () => controller.abort();
  }, [id, revision]);

  useEffect(() => {
    if (state.document !== null)
      document.title = `${state.document.title} · m2h`;
  }, [state.document]);

  const restoreAnchor = useCallback((body: HTMLElement) => {
    const anchor = decodeHeadingHash(location.hash);
    const target = anchor ? document.getElementById(anchor) : null;
    if (target !== null && body.contains(target)) {
      activateTabForElement(target);
      target.scrollIntoView({ block: "start" });
    }
  }, []);

  function navigateToHeading(heading: string) {
    navigate(heading, { behavior: "smooth" });
  }

  return (
    <TooltipProvider>
      <div
        className="reader-inset"
        style={{ "--reader-toc-width": "240px" } as CSSProperties}
      >
        <header className="reader-toolbar">
          <span className="min-w-0 flex-1 truncate px-2 text-sm font-medium">
            {state.document?.title ?? "公开分享"}
          </span>
          <div className="toolbar-actions">
            {state.phase === "ready" ? (
              <DocumentShareMenu
                key={id}
                shareId={id}
                document={state.document}
                onStatus={announceCopyStatus}
              />
            ) : null}
            <DocumentWidthMenu width={width} onChange={setWidth} />
            <ThemeMenu mode={mode} onChange={setMode} />
            {headings.length > 0 ? (
              <>
                <TOCToggle enabled={toc} available onChange={setToc} />
                <TableOfContentsSheet
                  items={headings}
                  activeID={active}
                  onNavigate={navigateToHeading}
                />
              </>
            ) : null}
          </div>
        </header>
        <main className="reader-main" ref={container}>
          <div className={`reader-canvas reader-canvas-${width}`}>
            {visualError !== null ? (
              <output className="asset-warning">
                <ImageOff aria-hidden="true" />
                <span>{visualError}</span>
              </output>
            ) : null}
            {state.phase === "not-found" ? (
              <output className="state-panel">
                <span className="state-title">此分享链接不可用。</span>
              </output>
            ) : (
              <PreviewContent
                phase={state.phase}
                html={state.document?.html ?? null}
                frontmatter={null}
                error={state.phase === "error" ? state.message : null}
                resolvedMode={resolvedMode}
                onRetry={() => {
                  // The retry event owns the transient resets — id never
                  // changes in-mount, so this is the only refetch path.
                  setState({ phase: "loading-document", document: null });
                  setVisualError(null);
                  setRevision((value) => value + 1);
                }}
                onVisualError={setVisualError}
                onBodyReady={restoreAnchor}
                onClick={(event) => {
                  const link =
                    event.target instanceof Element
                      ? event.target.closest("a[href^='#']")
                      : null;
                  const anchor = decodeHeadingHash(
                    link?.getAttribute("href") ?? "",
                  );
                  const target = anchor
                    ? document.getElementById(anchor)
                    : null;
                  if (target !== null && event.currentTarget.contains(target))
                    activateTabForElement(target);
                }}
              />
            )}
            {state.document !== null ? <ReaderFooter version="" /> : null}
          </div>
          {headings.length > 0 ? (
            <div className="reader-rail-slot" data-open={toc}>
              <div
                className="reader-rail"
                data-toc-open={toc}
                data-annotations-open="false"
              >
                <TableOfContentsPanel
                  visible={toc}
                  items={headings}
                  activeID={active}
                  onNavigate={navigateToHeading}
                />
              </div>
            </div>
          ) : null}
        </main>
        {copyStatus !== null ? (
          <output className="copy-status" aria-live="polite">
            {copyStatus}
          </output>
        ) : null}
      </div>
    </TooltipProvider>
  );
}
