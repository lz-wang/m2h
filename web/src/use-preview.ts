import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import {
  APIError,
  browserAPI,
  type DocumentResponse,
  type FileListResponse,
  type FileMetadata,
  type FileSummary,
  type PreviewAPI,
  type PreviewKind,
  type RootSummary,
} from "./api";
import { useTheme } from "./hooks/use-theme";
import {
  autoOpenDocument,
  type DocumentWidth,
  encodeHeadingHash,
  type Mode,
  type ResolvedMode,
  readRoute,
  rootFiles,
  routeURL,
} from "./model";

export type PreviewPhase =
  | "loading-files"
  | "loading-document"
  | "home"
  | "ready"
  | "empty"
  | "not-found"
  | "error";

// Shared wording for the sidebar's failure and — when no document is open to
// keep showing — the reader's full error panel.
const filesErrorMessage = "无法读取 Markdown 文件列表，请检查服务日志后重试。";

export interface PreviewState {
  kind: PreviewKind;
  version: string;
  roots: RootSummary[];
  files: FileSummary[];
  selectedPath: string | null;
  document: DocumentResponse | null;
  mode: Mode;
  resolvedMode: ResolvedMode;
  width: DocumentWidth;
  toc: boolean;
  annotationsOpen: boolean;
  // The reader's own lifecycle. "loading-files" means only "the URL names no
  // document and the workspace default must be picked from the file list" —
  // it says nothing about the sidebar's freshness, which filesLoading below
  // owns.
  phase: PreviewPhase;
  // The sidebar's independent loading/failure state. A file-list refresh runs
  // beside the document request and may finish later or fail without touching
  // what the reader shows.
  filesLoading: boolean;
  filesError: string | null;
  homeRequest: { revision: number; forceRefresh: boolean };
  // Display metadata cache keyed by the virtual document path. Entries land
  // as the reader points at sidebar files (deduplicated, one request per
  // path) and are dropped whenever the file list reloads, so a refresh never
  // serves stale metadata.
  metadata: ReadonlyMap<string, FileMetadata>;
  loadFileMetadata(path: string): Promise<void>;
  error: string | null;
  visualError: string | null;
  refresh(): Promise<void>;
  goHome(): void;
  select(this: void, path: string, hash?: string): Promise<void>;
  // Fetches the open document's original Markdown source on demand (the
  // share menu's full-text copy); null when nothing is open.
  readCurrentMarkdown(): Promise<string | null>;
  setMode(this: void, mode: Mode): void;
  setWidth(this: void, width: DocumentWidth): void;
  setTOC(this: void, toc: boolean): void;
  setAnnotationsOpen(this: void, open: boolean): void;
  replaceHash(this: void, id: string | null): void;
  reportVisualError(this: void, message: string): void;
  retry(): Promise<void>;
}

type HistoryAction = "push" | "replace" | "none";

export function usePreview(api: PreviewAPI = browserAPI): PreviewState {
  const [initialRoute] = useState(() =>
    readRoute(
      window.location.pathname,
      window.location.search,
      window.location.hash,
    ),
  );
  const [files, setFiles] = useState<FileSummary[]>([]);
  const [roots, setRoots] = useState<RootSummary[]>([]);
  const [kind, setKind] = useState<PreviewKind>("directory");
  const [version, setVersion] = useState("");
  const [selectedPath, setSelectedPath] = useState<string | null>(null);
  const [documentResponse, setDocumentResponse] =
    useState<DocumentResponse | null>(null);
  const [mode, setModeState] = useState<Mode>(initialRoute.mode);
  const resolvedMode = useTheme(mode);
  const [width, setWidthState] = useState<DocumentWidth>(initialRoute.width);
  const [toc, setTOCState] = useState<boolean>(initialRoute.toc);
  const [annotationsOpen, setAnnotationsOpenState] = useState(
    initialRoute.annotationsOpen,
  );
  // A deep link already names its document, so the reader starts on the
  // document request itself; only a document-less URL must consult the file
  // list first (to pick the workspace default).
  const [phase, setPhase] = useState<PreviewPhase>(
    initialRoute.path !== null ? "loading-document" : "loading-files",
  );
  const [filesLoading, setFilesLoading] = useState(true);
  const [homeRequest, setHomeRequest] = useState({
    revision: 0,
    forceRefresh: false,
  });
  const [filesError, setFilesError] = useState<string | null>(null);
  const [metadata, setMetadata] = useState<ReadonlyMap<string, FileMetadata>>(
    () => new Map(),
  );
  const [error, setError] = useState<string | null>(null);
  const [visualError, setVisualError] = useState<string | null>(null);
  const rootsRef = useRef<RootSummary[]>([]);
  const kindRef = useRef<PreviewKind | null>(null);
  const selectedPathRef = useRef<string | null>(null);
  const modeRef = useRef<Mode>(initialRoute.mode);
  const widthRef = useRef<DocumentWidth>(initialRoute.width);
  const tocRef = useRef<boolean>(initialRoute.toc);
  const annotationsOpenRef = useRef(initialRoute.annotationsOpen);
  const listController = useRef<AbortController | null>(null);
  const documentController = useRef<AbortController | null>(null);
  const documentRequest = useRef(0);
  const metadataRef = useRef<Map<string, FileMetadata>>(new Map());
  const metadataRequestsRef = useRef<Map<string, Promise<void>>>(new Map());
  // Bumped whenever the cache is dropped (a file-list reload): an in-flight
  // metadata response from before the reload must not repopulate it.
  const metadataGeneration = useRef(0);

  const writeRoute = useCallback(
    (path: string | null, action: HistoryAction, hash = "") => {
      if (action === "none") {
        return;
      }
      const url = routeURL(
        path,
        {
          mode: modeRef.current,
          width: widthRef.current,
          toc: tocRef.current,
          annotationsOpen: annotationsOpenRef.current,
        },
        hash,
      );
      if (action === "push") {
        window.history.pushState(null, "", url);
      } else {
        window.history.replaceState(null, "", url);
      }
    },
    [],
  );

  const loadDocument = useCallback(
    async (path: string, historyAction: HistoryAction, hash = "") => {
      documentController.current?.abort();
      const controller = new AbortController();
      documentController.current = controller;
      documentRequest.current += 1;
      const request = documentRequest.current;
      selectedPathRef.current = path;
      setSelectedPath(path);
      setDocumentResponse(null);
      setVisualError(null);
      setError(null);
      setPhase("loading-document");
      writeRoute(path, historyAction, hash);
      try {
        const loaded = await api.getDocument(path, controller.signal);
        if (request !== documentRequest.current || controller.signal.aborted) {
          return;
        }
        if (loaded.path !== path) {
          throw new Error("文档响应路径与请求不一致");
        }
        setDocumentResponse(loaded);
        setPhase("ready");
      } catch (reason: unknown) {
        if (controller.signal.aborted || isAbortError(reason)) {
          return;
        }
        setDocumentResponse(null);
        if (reason instanceof APIError && reason.status === 404) {
          setError(null);
          setPhase("not-found");
          return;
        }
        setError(documentError(reason));
        setPhase("error");
      }
    },
    [api, writeRoute],
  );

  // The sidebar's own fetch: request the file list and update only
  // file-tree state. It never touches the reader's phase — a slow or failing
  // listing must not hold the document hostage (or evict it once shown).
  // A fresh listing invalidates the sidebar's transient state: the loading
  // flag flips back on, a previous failure clears, and every cached metadata
  // entry drops (files may have changed on disk, and the "refresh reads the
  // latest state" rule leaves no room for stale titles — no watcher, no
  // mtime bookkeeping). Event-driven callers own this reset; the mount path
  // skips it because the initial state already IS the reset state.
  const resetListState = useCallback(() => {
    setFilesLoading(true);
    setFilesError(null);
    metadataGeneration.current += 1;
    metadataRef.current.clear();
    metadataRequestsRef.current.clear();
    setMetadata(new Map());
  }, []);

  const fetchFileList =
    useCallback(async (): Promise<FileListResponse | null> => {
      listController.current?.abort();
      const controller = new AbortController();
      listController.current = controller;
      try {
        const loaded = await api.listFiles(controller.signal);
        if (controller.signal.aborted) {
          return null;
        }
        // Documents are addressed by their virtual key: a multi-root workspace
        // prefixes each root's files with the root id, a single root keeps
        // bare relative paths (see model.ts rootFiles).
        const flattened = rootFiles(loaded.roots);
        rootsRef.current = loaded.roots;
        kindRef.current = loaded.kind;
        setFiles(flattened);
        setRoots(loaded.roots);
        setKind(loaded.kind);
        setVersion(loaded.version);
        setFilesLoading(false);
        return loaded;
      } catch (reason: unknown) {
        if (controller.signal.aborted || isAbortError(reason)) {
          return null;
        }
        setFilesLoading(false);
        setFilesError(filesErrorMessage);
        return null;
      }
    }, [api]);

  // On-demand display metadata for one sidebar file. pointerenter and focus
  // can fire almost simultaneously for the same row, so in-flight requests
  // are shared and settled entries are served from the cache — one request
  // per path, ever, until the next file-list reload drops it.
  const loadFileMetadata = useCallback(
    (path: string): Promise<void> => {
      const pending = metadataRequestsRef.current.get(path);
      if (pending !== undefined) {
        return pending;
      }
      if (metadataRef.current.has(path)) {
        return Promise.resolve();
      }
      const generation = metadataGeneration.current;
      const request = api
        .getFileMetadata(path)
        .then((loaded) => {
          if (generation !== metadataGeneration.current) {
            return;
          }
          metadataRef.current.set(path, loaded);
          setMetadata(new Map(metadataRef.current));
        })
        .catch(() => {
          // A failed lookup degrades to the filename-only tooltip and
          // accessible name; the reader is unaffected. Dropping the
          // in-flight entry lets a later hover retry.
        })
        .finally(() => {
          // Only retire the entry while it is still ours: a refresh may
          // have cleared the map and already hold a newer in-flight
          // request for the same path, and this older generation's
          // settlement must not evict it — that would let the next hover
          // issue a duplicate request.
          if (metadataRequestsRef.current.get(path) === request) {
            metadataRequestsRef.current.delete(path);
          }
        });
      metadataRequestsRef.current.set(path, request);
      return request;
    },
    [api],
  );

  // Entering the root waits for the fresh listing before HomePage mounts
  // and requests recent metadata. An in-place refresh keeps HomePage
  // mounted and requests the next set of recent records after listing.
  const loadWorkspaceDefault = useCallback(
    async (navigation?: "push" | "replace", forceRefresh = false) => {
      if (navigation !== undefined) {
        documentController.current?.abort();
        selectedPathRef.current = null;
        setSelectedPath(null);
        setDocumentResponse(null);
        setError(null);
        setVisualError(null);
        setPhase("loading-files");
        resetListState();
        writeRoute(null, navigation);
      }

      const listing = fetchFileList();
      const controller = listController.current;
      const loaded = await listing;
      if (controller?.signal.aborted || selectedPathRef.current !== null) {
        return;
      }
      if (loaded === null) {
        setError(filesErrorMessage);
        setPhase("error");
        return;
      }
      const target = autoOpenDocument(loaded.roots, loaded.kind);
      if (target !== null) {
        await loadDocument(target, "replace");
        return;
      }
      setError(null);
      setVisualError(null);
      setHomeRequest(({ revision }) => ({
        revision: revision + 1,
        forceRefresh,
      }));
      setPhase(
        loaded.roots.some((root) => root.files.length > 0) ? "home" : "empty",
      );
      writeRoute(null, "replace");
    },
    [fetchFileList, loadDocument, resetListState, writeRoute],
  );

  const goHome = useCallback(() => {
    if (kindRef.current === "single" || selectedPathRef.current === null) {
      return;
    }
    annotationsOpenRef.current = false;
    setAnnotationsOpenState(false);
    void loadWorkspaceDefault("push");
  }, [loadWorkspaceDefault]);

  useEffect(() => {
    const route = initialRoute;
    if (route.path !== null) {
      // A deep link names its document: the reader fetches it right away
      // while the sidebar's file list loads beside it — neither waits for
      // the other. allSettled so one failure cannot cancel the other.
      void Promise.allSettled([
        // oxlint-disable-next-line react/set-state-in-effect -- Deep-link boot: this effect synchronizes the reader with the backend API. loadDocument's synchronous prelude (selection, loading phase, route write) either matches the initial state or derives the route target, and shares one code path with event-driven loads — duplicating a reset-free boot variant would fork request bookkeeping and error handling.
        fetchFileList(),
        loadDocument(route.path, "none", route.hash),
      ]);
      return;
    }
    void loadWorkspaceDefault();
  }, [fetchFileList, initialRoute, loadDocument, loadWorkspaceDefault]);

  useEffect(() => {
    const handlePopState = () => {
      const route = readRoute(
        window.location.pathname,
        window.location.search,
        window.location.hash,
      );
      modeRef.current = route.mode;
      widthRef.current = route.width;
      tocRef.current = route.toc;
      annotationsOpenRef.current = route.annotationsOpen;
      setModeState(route.mode);
      setWidthState(route.width);
      setTOCState(route.toc);
      setAnnotationsOpenState(route.annotationsOpen);
      const kind = kindRef.current;
      const target =
        route.path ??
        (kind === null ? null : autoOpenDocument(rootsRef.current, kind));
      if (target === null) {
        void loadWorkspaceDefault("replace");
        return;
      }
      const targetHash = target === route.path ? route.hash : "";
      const canonical = routeURL(target, route, targetHash);
      const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
      if (canonical !== current) {
        window.history.replaceState(null, "", canonical);
      }
      void loadDocument(target, "none", targetHash);
    };
    window.addEventListener("popstate", handlePopState);
    return () => window.removeEventListener("popstate", handlePopState);
  }, [loadDocument, loadWorkspaceDefault]);

  // A layout effect (not passive) so the tab title updates synchronously during
  // commit, before paint — readers (and tests) see the new title immediately
  // rather than on the next passive-effect flush.
  useLayoutEffect(() => {
    document.title =
      documentResponse?.title ?? (phase === "home" ? "文档首页 · m2h" : "m2h");
  }, [documentResponse, phase]);

  // The toolbar's refresh: an open document reloads beside its file list, and
  // neither result may discard the other — allSettled, so a failing listing
  // never blanks a document that reloaded fine (and vice versa). With no
  // document open the workspace root reloads from a fresh list.
  const refresh = useCallback(async () => {
    resetListState();
    const path = selectedPathRef.current;
    if (path === null) {
      await loadWorkspaceDefault(undefined, true);
      return;
    }
    await Promise.allSettled([
      fetchFileList(),
      loadDocument(path, "none", window.location.hash),
    ]);
  }, [fetchFileList, loadDocument, loadWorkspaceDefault, resetListState]);

  // The share menu's lazy fetch of the open document's raw Markdown. It uses
  // the injected API so tests keep full control, and reports null rather than
  // fetching when no document is open.
  const readCurrentMarkdown = useCallback(async (): Promise<string | null> => {
    const path = selectedPathRef.current;
    if (path === null) {
      return null;
    }
    return api.getMarkdown(path);
  }, [api]);

  const select = useCallback(
    async (path: string, hash = "") => {
      const action: HistoryAction =
        path === selectedPathRef.current ? "replace" : "push";
      await loadDocument(path, action, hash);
    },
    [loadDocument],
  );

  const setMode = useCallback(
    (nextMode: Mode) => {
      modeRef.current = nextMode;
      setModeState(nextMode);
      writeRoute(selectedPathRef.current, "replace", window.location.hash);
    },
    [writeRoute],
  );

  const setWidth = useCallback(
    (nextWidth: DocumentWidth) => {
      widthRef.current = nextWidth;
      setWidthState(nextWidth);
      writeRoute(selectedPathRef.current, "replace", window.location.hash);
    },
    [writeRoute],
  );

  const setTOC = useCallback(
    (nextTOC: boolean) => {
      tocRef.current = nextTOC;
      setTOCState(nextTOC);
      writeRoute(selectedPathRef.current, "replace", window.location.hash);
    },
    [writeRoute],
  );

  const setAnnotationsOpen = useCallback(
    (open: boolean) => {
      const path = selectedPathRef.current;
      if (path === null || annotationsOpenRef.current === open) return;
      annotationsOpenRef.current = open;
      setAnnotationsOpenState(open);
      writeRoute(path, "replace", window.location.hash);
    },
    [writeRoute],
  );

  // replaceHash is the single funnel for rewriting the URL fragment from the UI
  // — TOC clicks, heading permalinks, native Markdown links and the scroll spy
  // all route through here so the document path and view preferences stay consistent. It always
  // replaces history (never pushes): scrolling past many headings must not spam
  // the back stack.
  const replaceHash = useCallback(
    (id: string | null) => {
      const hash = id === null ? "" : encodeHeadingHash(id);
      writeRoute(selectedPathRef.current, "replace", hash);
    },
    [writeRoute],
  );

  // The single funnel for reader-facing content failures: a broken image or a
  // diagram/chart that never rendered. The message arrives fully formed — the
  // page shows it verbatim in the top warning — so callers keep control of
  // what the reader is told.
  const reportVisualError = useCallback((message: string) => {
    setVisualError(message === "" ? "部分内容加载失败。" : message);
  }, []);

  return {
    kind,
    version,
    roots,
    files,
    selectedPath,
    document: documentResponse,
    mode,
    resolvedMode,
    width,
    toc,
    annotationsOpen,
    phase,
    filesLoading,
    filesError,
    homeRequest,
    metadata,
    loadFileMetadata,
    error,
    visualError,
    refresh,
    goHome,
    readCurrentMarkdown,
    select,
    setMode,
    setWidth,
    setTOC,
    setAnnotationsOpen,
    replaceHash,
    reportVisualError,
    retry: refresh,
  };
}

function documentError(reason: unknown): string {
  if (reason instanceof APIError && reason.status === 404) {
    return "文档已被删除或不再符合当前筛选条件，请重新加载后重试。";
  }
  if (reason instanceof APIError && reason.status === 422) {
    return "Frontmatter 格式无效，请检查 YAML。";
  }
  return "无法读取该文档，请检查服务日志后重试。";
}

function isAbortError(reason: unknown): boolean {
  return reason instanceof DOMException && reason.name === "AbortError";
}
