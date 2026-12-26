import { Menu } from "@base-ui/react/menu";
import {
  Clipboard,
  Download,
  FolderTree,
  Link2,
  Printer,
  Share2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";

import {
  type DocumentResponse,
  getMarkdownFile,
  getSharedMarkdown,
  type PreviewAPI,
} from "../../api";
import { copyText } from "../../lib/clipboard";
import { Button } from "../ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "../ui/dialog";
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/tooltip";
import { PrintDialog } from "./print-dialog";
import { ShareDialog } from "./share-dialogs";

type MenuProps = {
  document: DocumentResponse;
  onStatus(this: void, message: string): void;
} & (
  | { shareId: string }
  | { sharesEnabled: boolean; getMarkdown: PreviewAPI["getMarkdown"] }
);

export function DocumentShareMenu(props: MenuProps) {
  const { document, onStatus } = props;
  const publicReader = "shareId" in props;
  const [dialog, setDialog] = useState<"share" | "print" | null>(null);
  const [manualCopy, setManualCopy] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);
  const shareRef =
    !publicReader && props.sharesEnabled ? document.documentRef : undefined;

  async function exportMarkdown(action: "copy" | "download") {
    if (pending.current !== null) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    const { signal } = controller;
    try {
      if (action === "copy") {
        const raw = publicReader
          ? await (await getSharedMarkdown(props.shareId, signal)).text()
          : await props.getMarkdown(document.path, signal);
        signal.throwIfAborted();
        const copied = await copyText(raw);
        signal.throwIfAborted();
        if (copied) onStatus("已复制 Markdown 原文");
        else setManualCopy(raw);
      } else {
        const blob = publicReader
          ? await (await getSharedMarkdown(props.shareId, signal)).blob()
          : await getMarkdownFile(document.path, signal);
        signal.throwIfAborted();
        const url = URL.createObjectURL(blob);
        const link = window.document.createElement("a");
        link.href = url;
        link.download = document.path.split("/").at(-1) ?? "document.md";
        window.document.body.append(link);
        link.click();
        link.remove();
        window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
        onStatus("已开始下载 Markdown 文件");
      }
    } catch {
      if (!signal.aborted) {
        onStatus(
          action === "copy"
            ? "无法复制 Markdown 原文，请重试"
            : "无法下载 Markdown 文件，请重试",
        );
      }
    } finally {
      pending.current = null;
      if (!signal.aborted) setBusy(false);
    }
  }

  return (
    <>
      <Menu.Root modal={false}>
        <Tooltip>
          <Menu.Trigger
            render={
              <TooltipTrigger
                render={
                  <Button
                    variant="ghost"
                    size="icon"
                    className="toolbar-control"
                    aria-label="分享文档"
                  />
                }
              />
            }
          >
            <Share2 aria-hidden="true" />
          </Menu.Trigger>
          <TooltipContent side="bottom">分享文档</TooltipContent>
        </Tooltip>
        <Menu.Portal>
          <Menu.Positioner
            align="end"
            sideOffset={6}
            className="theme-menu-positioner"
          >
            <Menu.Popup className="theme-menu-popup share-menu-popup">
              {shareRef !== undefined ? (
                <Menu.Item
                  className="theme-menu-item"
                  onClick={() => setDialog("share")}
                >
                  <Link2 aria-hidden="true" />
                  公开分享文档
                </Menu.Item>
              ) : null}
              <Menu.Item
                className="theme-menu-item"
                onClick={() => setDialog("print")}
              >
                <Printer aria-hidden="true" />
                打印 / 另存为 PDF
              </Menu.Item>
              <Menu.Item
                className="theme-menu-item"
                disabled={busy}
                onClick={() => void exportMarkdown("copy")}
              >
                <Clipboard aria-hidden="true" />
                复制 Markdown 原文
              </Menu.Item>
              {!publicReader ? (
                <Menu.Item
                  className="theme-menu-item"
                  onClick={() =>
                    void copyText(document.path).then((copied) =>
                      onStatus(
                        copied
                          ? "已复制 Markdown 路径"
                          : "无法复制 Markdown 路径，请重试",
                      ),
                    )
                  }
                >
                  <FolderTree aria-hidden="true" />
                  复制 Markdown 路径
                </Menu.Item>
              ) : null}
              <Menu.Item
                className="theme-menu-item"
                disabled={busy}
                onClick={() => void exportMarkdown("download")}
              >
                <Download aria-hidden="true" />
                下载 Markdown 文件
              </Menu.Item>
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>
      {dialog === "share" && shareRef !== undefined ? (
        <ShareDialog
          target={{ documentRef: shareRef, title: document.title }}
          onClose={() => setDialog(null)}
        />
      ) : null}
      {dialog === "print" ? (
        <PrintDialog document={document} onClose={() => setDialog(null)} />
      ) : null}
      {manualCopy !== null ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setManualCopy(null);
          }}
        >
          <DialogContent className="gap-3 p-5 sm:p-6">
            <DialogTitle>复制 Markdown 原文</DialogTitle>
            <DialogDescription>
              浏览器未能写入剪贴板。请选中文本后手动复制。
            </DialogDescription>
            <textarea
              aria-label="Markdown 原文"
              className="border-border bg-background min-h-40 w-full rounded-md border p-3 font-mono text-sm"
              readOnly
              value={manualCopy}
              onFocus={(event) => event.currentTarget.select()}
            />
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
