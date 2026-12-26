import { ContextMenu } from "@base-ui/react/context-menu";
import {
  ChevronRight,
  ExternalLink,
  FileText,
  Folder,
  FolderOpen,
  Link,
} from "lucide-react";
import type { CSSProperties, ReactNode } from "react";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { FileMetadata, FileSummary } from "@/api";
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
} from "@/components/ui/sidebar";
import { copyText } from "@/lib/clipboard";
import {
  absoluteURL,
  ancestorDirectories,
  buildTree,
  type DirectoryNode,
  documentURL,
  type FileNode,
  markdownURL,
  selectionExpandedPaths,
  type TreeNode,
} from "@/model";

interface DocumentTreeProps {
  // Files of ONE root, root-relative: a multi-root workspace renders one tree
  // per root and keeps display paths free of the root-id prefix.
  files: FileSummary[];
  // Display metadata cache keyed by the virtual document key. Entries land
  // lazily via onRequestMetadata (hover/focus); until then rows fall back to
  // the plain file name.
  metadata: ReadonlyMap<string, FileMetadata>;
  // Requests the display metadata of one file. Deduplication and caching
  // live upstream (use-preview); this only forwards the virtual key.
  onRequestMetadata(this: void, path: string): void;
  // The virtual document key of the selection (root-prefixed in a multi-root
  // workspace); it is translated to this tree's root-relative space below.
  selectedPath: string | null;
  // Root identity: "" for a single-root preview (paths stay unprefixed) or
  // the root id whose virtual prefix this tree owns.
  rootBase?: string;
  // Present only in a multi-root workspace: renders the labeled root row the
  // tree nests under. Roots start collapsed unless the selection lives in
  // them. Collapsing uses the same directory
  // mechanics as inner directories.
  rootLabel?: string;
  // Reports context-menu copy outcomes to the app-level status line, shared
  // with the toolbar share menu.
  onCopyStatus?(this: void, message: string): void;
  searching?: boolean;
  // False while the sidebar is collapsed offcanvas: geometry measured there is
  // meaningless, so the reveal waits until the tree becomes visible again.
  visible?: boolean;
  onSelect(this: void, path: string): void;
}

export function DocumentTree({
  files,
  metadata,
  onRequestMetadata,
  selectedPath,
  rootBase = "",
  rootLabel,
  onCopyStatus,
  searching = false,
  visible = true,
  onSelect,
}: DocumentTreeProps) {
  const hasRootRow = rootLabel !== undefined;
  const tree = useMemo(() => buildTree(files), [files]);
  // Translate the virtual selection key into this root's path space: only the
  // tree owning the selected root reports a selection, every other root's
  // tree sees null.
  const selectedRelative =
    selectedPath !== null &&
    (rootBase === "" || selectedPath.startsWith(`${rootBase}/`))
      ? rootBase === ""
        ? selectedPath
        : selectedPath.slice(rootBase.length + 1)
      : null;
  const rootRowPath = hasRootRow ? rootBase : undefined;
  const [expanded, setExpanded] = useState(() =>
    selectionExpandedPaths(selectedRelative, rootRowPath),
  );
  const treeRef = useRef<HTMLUListElement>(null);
  const revealedPathRef = useRef<string | null>(null);

  // A new selection only ever ADDS expansion: its ancestors (and its own root
  // row in a multi-root workspace) merge into whatever the reader has already
  // opened. Merged during render (the documented "adjust state when a prop
  // changes" pattern) so the expanded set never lags a selection by a render.
  const [seenSelection, setSeenSelection] = useState({
    selectedRelative,
    rootRowPath,
  });
  if (
    seenSelection.selectedRelative !== selectedRelative ||
    seenSelection.rootRowPath !== rootRowPath
  ) {
    setSeenSelection({ selectedRelative, rootRowPath });
    if (selectedRelative !== null) {
      const next = selectionExpandedPaths(selectedRelative, rootRowPath);
      setExpanded((current) => {
        const merged = new Set(current);
        for (const ancestor of next) {
          merged.add(ancestor);
        }
        return merged;
      });
    }
  }

  // Reveal the active file inside the sidebar's scroll viewport. Deliberately
  // only the viewport's own scrollTop is adjusted — scrollIntoView() could
  // scroll every scrollable ancestor up to the window and disturb the reader's
  // refresh position restore. The math mirrors block: "nearest": already
  // visible stays put, otherwise scroll just far enough to bring the item into
  // view, which is what file browsers do and avoids centering jumps. The
  // visible top starts below the active file's sticky ancestor rows: once the
  // reveal scrolls, those directories stick to the viewport top and would
  // otherwise cover the very item this just brought into view.
  // expanded/tree/searching are deliberate re-run triggers — they reshape the rendered tree the DOM measurement below walks, even though the body never reads them.
  useLayoutEffect(() => {
    if (
      !visible ||
      selectedRelative === null ||
      revealedPathRef.current === selectedRelative
    ) {
      return;
    }

    const root = treeRef.current;
    if (root === null) {
      return;
    }

    const active = root.querySelector<HTMLElement>('[aria-current="page"]');
    const viewport = root.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );

    if (active === null || viewport === null) {
      return;
    }

    const viewportRect = viewport.getBoundingClientRect();
    const activeRect = active.getBoundingClientRect();
    // Measured from the DOM rather than derived from row-height constants so
    // density/font/accessibility scaling never desynchronizes the reservation.
    const ancestorPaths = new Set(ancestorDirectories(selectedRelative));
    if (hasRootRow) {
      ancestorPaths.add(rootBase);
    }
    const stickyHeight = Array.from(
      root.querySelectorAll<HTMLElement>('[data-tree-directory="true"]'),
    )
      .filter((element) => ancestorPaths.has(element.dataset.treePath ?? ""))
      .reduce(
        (height, element) => height + element.getBoundingClientRect().height,
        0,
      );
    const padding = 8;

    const visibleTop = viewportRect.top + stickyHeight + padding;
    const visibleBottom = viewportRect.bottom - padding;

    if (activeRect.top < visibleTop) {
      viewport.scrollTop -= visibleTop - activeRect.top;
    } else if (activeRect.bottom > visibleBottom) {
      viewport.scrollTop += activeRect.bottom - visibleBottom;
    }

    revealedPathRef.current = selectedRelative;
  }, [
    visible,
    selectedRelative,
    expanded,
    tree,
    searching,
    rootBase,
    hasRootRow,
  ]);

  // Collapsing a directory unmounts its whole subtree in one commit while the
  // viewport may be scrolled deep into it: scrollHeight/scrollWidth and the
  // sticky rows all mutate at once. This ref hands that mutation to the
  // normalization layout effect below, which re-clamps the viewport geometry
  // before the browser paints instead of trusting it to settle on its own.
  const collapsedPathRef = useRef<string | null>(null);

  // expanded is the deliberate re-run trigger — the collapse has already removed the subtree by the time this commit runs, even though the body never reads it.
  useLayoutEffect(() => {
    if (collapsedPathRef.current === null) {
      return;
    }
    collapsedPathRef.current = null;

    const root = treeRef.current;
    const viewport = root?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );

    if (viewport === null || viewport === undefined) {
      return;
    }

    const maxScrollTop = Math.max(
      0,
      viewport.scrollHeight - viewport.clientHeight,
    );

    viewport.scrollTop = Math.max(
      0,
      Math.min(viewport.scrollTop, maxScrollTop),
    );
    viewport.scrollLeft = 0;
  }, [expanded]);

  const toggle = (path: string) => {
    const collapsing = expanded.has(path);

    if (collapsing) {
      collapsedPathRef.current = path;

      // Collapsing an ancestor of the selected file unmounts the active row,
      // so the reveal above bails without recording it. Clearing the recorded
      // path also covers the subtler case where the reveal already ran: on
      // re-expand, the active file is scrolled back into view instead of
      // staying wherever the collapse happened to leave the viewport.
      if (selectedRelative?.startsWith(`${path}/`)) {
        revealedPathRef.current = null;
      }
    }

    setExpanded((current) => {
      const next = new Set(current);

      if (next.has(path)) {
        next.delete(path);
      } else {
        next.add(path);
      }

      return next;
    });
  };

  // Selection identity crosses the tree boundary as the virtual key: inner
  // rows speak root-relative paths, the app addresses documents by
  // "<rootId>/<path>" in a multi-root workspace.
  const selectFromTree = (path: string) => {
    onSelect(rootBase === "" ? path : `${rootBase}/${path}`);
  };

  const items = (
    <>
      {tree.map((node) => (
        <TreeItem
          key={`${node.type}:${node.path}`}
          node={node}
          base={rootBase}
          metadata={metadata}
          onRequestMetadata={onRequestMetadata}
          onCopyStatus={onCopyStatus}
          expanded={expanded}
          selectedPath={selectedRelative}
          onSelect={selectFromTree}
          onToggle={toggle}
          searching={searching}
          depth={hasRootRow ? 1 : 0}
        />
      ))}
    </>
  );

  return (
    <SidebarMenu
      ref={treeRef}
      aria-label={
        rootLabel === undefined
          ? "Markdown 文件树"
          : `Markdown 文件树：${rootLabel}`
      }
    >
      {hasRootRow ? (
        <RootItem
          label={rootLabel}
          path={rootBase}
          expanded={searching || expanded.has(rootBase)}
          onToggle={toggle}
        >
          {items}
        </RootItem>
      ) : (
        items
      )}
    </SidebarMenu>
  );
}

// The labeled top-level row of one preview root in a multi-root workspace.
// It behaves exactly like a directory row — sticky, collapsible, chevron
// included — so the workspace reads as one tree of parallel roots.
function RootItem({
  label,
  path,
  expanded,
  onToggle,
  children,
}: {
  label: string;
  path: string;
  expanded: boolean;
  onToggle(this: void, path: string): void;
  children: ReactNode;
}) {
  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        aria-expanded={expanded}
        aria-label={label}
        data-tree-directory="true"
        data-tree-path={path}
        data-tree-depth={0}
        style={{ "--tree-sticky-top": "0rem" } as CSSProperties}
        className="document-tree-directory h-8 text-sm font-medium"
        onClick={() => onToggle(path)}
      >
        <ChevronRight
          aria-hidden="true"
          className={
            expanded ? "rotate-90 transition-transform" : "transition-transform"
          }
        />
        {expanded ? (
          <FolderOpen aria-hidden="true" />
        ) : (
          <Folder aria-hidden="true" />
        )}
        <span className="truncate">{label}</span>
      </SidebarMenuButton>
      {expanded ? (
        <SidebarMenuSub className="document-tree-sub">
          {children}
        </SidebarMenuSub>
      ) : null}
    </SidebarMenuItem>
  );
}

interface TreeItemProps {
  node: TreeNode;
  // Root identity for accessible names: file rows announce their virtual
  // document key ("<rootId>/<path>") so same-named documents in two roots
  // stay distinguishable to assistive technology while the visible label
  // keeps the plain root-relative name.
  base: string;
  metadata: ReadonlyMap<string, FileMetadata>;
  onRequestMetadata(this: void, path: string): void;
  onCopyStatus?: (message: string) => void;
  expanded: Set<string>;
  selectedPath: string | null;
  onSelect(this: void, path: string): void;
  onToggle(this: void, path: string): void;
  searching: boolean;
  depth: number;
}

// Dispatch-only: directory rows render through DirectoryItem, leaves through
// FileItem, so each node kind owns its own JSX in exactly one place.
function TreeItem({ node, ...rest }: TreeItemProps) {
  return node.type === "directory" ? (
    <DirectoryItem {...rest} node={node} />
  ) : (
    <FileItem {...rest} node={node} />
  );
}

// The tree's leaves: one Markdown file. The visible label keeps the plain
// root-relative file name; the accessible name and the tooltip show the
// document's title/description once their metadata has loaded (lazy, on
// hover/focus), falling back to the file name before that — the metadata
// request itself is issued by the pointer/focus events below, never render.
function FileItem({
  node,
  base,
  metadata,
  onRequestMetadata,
  onCopyStatus,
  selectedPath,
  onSelect,
}: TreeItemProps & { node: FileNode }) {
  const active = node.path === selectedPath;
  const identity = base === "" ? node.path : `${base}/${node.path}`;
  const fileMetadata = metadata.get(identity);
  const requestMetadata = () => {
    onRequestMetadata(identity);
  };
  const button = (
    <SidebarMenuButton
      isActive={active}
      aria-current={active ? "page" : undefined}
      aria-label={
        fileMetadata !== undefined
          ? `${fileMetadata.title}，${identity}`
          : `${node.name}，${identity}`
      }
      className="document-tree-file h-8 text-sm"
      onPointerEnter={requestMetadata}
      onFocus={requestMetadata}
      tooltip={{
        hidden: false,
        side: "right",
        // A multi-line popup (name/title/description) anchors by its vertical
        // center on the hovered row, so the popup arrow keeps pointing at THIS
        // file instead of drifting toward the next one.
        align: "center",
        className: "tree-tooltip",
        children: (
          <>
            <span className="tree-tooltip-name">{node.name}</span>
            {fileMetadata !== undefined ? (
              <span className="tree-tooltip-title">{fileMetadata.title}</span>
            ) : null}
            {fileMetadata !== undefined &&
            fileMetadata.description !== undefined &&
            fileMetadata.description !== "" ? (
              <span className="tree-tooltip-description">
                {fileMetadata.description}
              </span>
            ) : null}
          </>
        ),
      }}
      onClick={() => onSelect(node.path)}
    >
      <FileText aria-hidden="true" />
      <span className="truncate">{node.name}</span>
    </SidebarMenuButton>
  );
  return (
    <SidebarMenuItem>
      <ContextMenu.Root>
        <ContextMenu.Trigger render={button} />
        <FileContextMenu identity={identity} onCopyStatus={onCopyStatus} />
      </ContextMenu.Root>
    </SidebarMenuItem>
  );
}

function DirectoryItem({
  node,
  base,
  metadata,
  onRequestMetadata,
  onCopyStatus,
  expanded,
  selectedPath,
  onSelect,
  onToggle,
  searching,
  depth,
}: TreeItemProps & { node: DirectoryNode }) {
  const open = searching || expanded.has(node.path);
  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        aria-expanded={open}
        aria-label={base === "" ? node.name : `${base}/${node.name}`}
        data-tree-directory="true"
        data-tree-path={node.path}
        data-tree-depth={depth}
        style={{ "--tree-sticky-top": `${depth * 2}rem` } as CSSProperties}
        className="document-tree-directory h-8 text-sm font-medium"
        onClick={() => onToggle(node.path)}
      >
        <ChevronRight
          aria-hidden="true"
          className={
            open ? "rotate-90 transition-transform" : "transition-transform"
          }
        />
        {open ? (
          <FolderOpen aria-hidden="true" />
        ) : (
          <Folder aria-hidden="true" />
        )}
        <span className="truncate">{node.name}</span>
      </SidebarMenuButton>
      {open ? (
        <SidebarMenuSub className="document-tree-sub">
          {node.children.map((child) => (
            <TreeItem
              key={`${child.type}:${child.path}`}
              node={child}
              base={base}
              metadata={metadata}
              onRequestMetadata={onRequestMetadata}
              onCopyStatus={onCopyStatus}
              expanded={expanded}
              selectedPath={selectedPath}
              onSelect={onSelect}
              onToggle={onToggle}
              searching={searching}
              depth={depth + 1}
            />
          ))}
        </SidebarMenuSub>
      ) : null}
    </SidebarMenuItem>
  );
}

// Context-menu copy actions funnel through the shared clipboard helper and the
// app-level status line, exactly like the toolbar share menu.
function copyWithStatus(
  value: string,
  success: string,
  onCopyStatus?: (message: string) => void,
): void {
  void copyText(value).then((copied) => {
    onCopyStatus?.(copied ? success : "复制失败");
  });
}

// The file-row context menu: open the rendered page in a new tab (a real
// anchor keeps the browser's native link semantics and accessibility) plus
// the document's copyable addresses. Right-clicking never selects the
// document — the menu is a shortcut to actions, not navigation — so the
// reader's current document and scroll position stay untouched.
function FileContextMenu({
  identity,
  onCopyStatus,
}: {
  identity: string;
  onCopyStatus?: (message: string) => void;
}) {
  return (
    <ContextMenu.Portal>
      <ContextMenu.Positioner className="theme-menu-positioner" sideOffset={4}>
        <ContextMenu.Popup className="theme-menu-popup">
          <ContextMenu.LinkItem
            className="theme-menu-item"
            href={documentURL(identity)}
            target="_blank"
            rel="noopener noreferrer"
          >
            <ExternalLink aria-hidden="true" />
            <span>新页面打开</span>
          </ContextMenu.LinkItem>
          <ContextMenu.Separator className="context-menu-separator" />
          <ContextMenu.Item
            className="theme-menu-item"
            onClick={() =>
              copyWithStatus(
                absoluteURL(documentURL(identity), window.location.origin),
                "已复制文档链接",
                onCopyStatus,
              )
            }
          >
            <Link aria-hidden="true" />
            <span>复制文档网页链接</span>
          </ContextMenu.Item>
          <ContextMenu.Item
            className="theme-menu-item"
            onClick={() =>
              copyWithStatus(
                absoluteURL(markdownURL(identity), window.location.origin),
                "已复制 Markdown 链接",
                onCopyStatus,
              )
            }
          >
            <FileText aria-hidden="true" />
            <span>复制 Markdown 链接</span>
          </ContextMenu.Item>
        </ContextMenu.Popup>
      </ContextMenu.Positioner>
    </ContextMenu.Portal>
  );
}
