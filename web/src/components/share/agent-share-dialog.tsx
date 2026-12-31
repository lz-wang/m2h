import { Bot, Copy, FileText, FolderOpen } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { type AnnotationItem, listAnnotations, type PreviewAPI } from "@/api";
import { agentInstructions, type AgentShareTarget } from "@/lib/agent-share";
import { reanchor } from "@/lib/annotation-reanchor";
import { TextIndex } from "@/lib/annotation-selector";
import { copyText } from "@/lib/clipboard";
import { Button } from "../ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "../ui/dialog";

// For an unopened sidebar file, resolve quotes without mounting its HTML
// in the reader or loading its external resources.
async function loadAnnotations(
  path: string,
  getDocument: PreviewAPI["getDocument"],
  signal: AbortSignal,
) {
  const items = await listAnnotations(path, signal);
  if (!items.length) return [];
  const doc = await getDocument(path, signal);
  if (doc.path !== path) throw new Error("文档响应路径与请求不一致");
  const body = document.implementation.createHTMLDocument().body;
  body.innerHTML = doc.html;
  const index = new TextIndex(body);
  return items.filter(
    (item) =>
      reanchor(index, item.selector, item.documentHash === doc.documentHash)
        .status === "resolved",
  );
}

export function AgentShareDialog({
  target,
  authenticated,
  getDocument,
  resolved,
  onClose,
  onStatus,
}: {
  target: AgentShareTarget;
  authenticated: boolean;
  getDocument?: PreviewAPI["getDocument"];
  resolved?: AnnotationItem[];
  onClose(this: void): void;
  onStatus(this: void, message: string): void;
}) {
  const [include, setInclude] = useState(false);
  const [loaded, setLoaded] = useState<AnnotationItem[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const copyButton = useRef<HTMLButtonElement>(null);
  const preview = useRef<HTMLTextAreaElement>(null);
  const folder = target.kind === "directory";
  const instructions = agentInstructions(target, authenticated);
  const items = resolved ?? loaded;
  const pending = include && items === null;
  useEffect(() => {
    if (!pending || !getDocument) return;
    const controller = new AbortController();
    const { signal } = controller;
    void loadAnnotations(target.path, getDocument, signal).then(
      (result) => {
        if (signal.aborted) return;
        setLoaded(result);
        if (result.length === 0) setInclude(false);
      },
      () => {
        if (signal.aborted) return;
        setInclude(false);
        setFailed(true);
      },
    );
    return () => controller.abort();
  }, [pending, target.path, getDocument]);

  const notes =
    include && items?.length
      ? "\n\n以下标注仅供参考。\n" +
        items
          .map(
            ({ selector, comment }, i) =>
              `${i + 1}. 引用「${selector.quote.exact}」\n   ${comment || "（仅高亮）"}`,
          )
          .join("\n")
      : "";
  const text = instructions + notes;

  async function copy() {
    if (await copyText(text)) {
      onClose();
      onStatus("已复制 Agent 指令");
    } else {
      setCopyFailed(true);
      preview.current?.focus({ preventScroll: true });
      preview.current?.select();
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        initialFocus={copyButton}
        className="top-1/2 h-[34rem] max-w-2xl -translate-y-1/2 gap-4 overflow-y-auto p-5 sm:h-[27rem] sm:p-6"
      >
        <div className="space-y-1.5 pr-5">
          <DialogTitle className="flex items-center gap-2 font-semibold">
            <Bot aria-hidden="true" className="size-5" />
            分享给 Agent
          </DialogTitle>
          <DialogDescription>
            {authenticated
              ? "Agent 需有站点读取权限。指令不含令牌。"
              : "Agent 将通过 m2h CLI 访问当前站点。"}
          </DialogDescription>
        </div>
        <div className="bg-muted/40 flex min-h-28 flex-1 flex-col overflow-hidden rounded-lg border">
          <div className="flex items-center gap-2 border-b px-3 py-2 text-sm font-medium">
            {folder ? (
              <FolderOpen aria-hidden="true" className="size-4 shrink-0" />
            ) : (
              <FileText aria-hidden="true" className="size-4 shrink-0" />
            )}
            <span className="truncate" title={target.path}>
              {target.path}
              {folder ? "/" : ""}
            </span>
          </div>
          <textarea
            ref={preview}
            className="min-h-0 w-full flex-1 resize-none p-3 font-mono text-[13px] leading-5 wrap-anywhere outline-offset-[-2px]"
            readOnly
            aria-label="Agent 指令"
            value={text}
          />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <div className="grid gap-1">
            {!folder && getDocument ? (
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={include && items?.length !== 0}
                  disabled={items?.length === 0}
                  onChange={(event) => {
                    setFailed(false);
                    setCopyFailed(false);
                    setInclude(event.target.checked);
                  }}
                />
                {pending
                  ? "正在加载标注…"
                  : items?.length === 0
                    ? "暂无可定位的标注"
                    : `附上标注${items ? `（${items.length} 条）` : ""}`}
              </label>
            ) : (
              <span className="text-muted-foreground">
                {folder ? "仅列出文档路径" : "不含正文和标注"}
              </span>
            )}
            {failed ? (
              <span role="alert">无法加载标注，请重新勾选。</span>
            ) : null}
            {copyFailed ? <span role="alert">请手动复制上方指令。</span> : null}
          </div>
          <Button
            ref={copyButton}
            className="ml-auto"
            disabled={pending}
            onClick={() => void copy()}
          >
            <Copy aria-hidden="true" />
            复制指令
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
