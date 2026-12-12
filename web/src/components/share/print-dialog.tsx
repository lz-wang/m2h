import { useEffect, useState } from "react";

import type { DocumentResponse } from "../../api";
import {
  openPrintPreview,
  type PreparedPrint,
  preparePrintDocument,
  printPageURL,
  supportsPrintPageNumbers,
} from "../../lib/print-document";
import { Button } from "../ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "../ui/dialog";

export function PrintDialog({
  document,
  onClose,
}: {
  document: DocumentResponse;
  onClose(): void;
}) {
  const [hideFrontmatter, setHideFrontmatter] = useState(true);
  const [showPageNumbers, setShowPageNumbers] = useState(true);
  const [landscape, setLandscape] = useState(false);
  const [pageNumbersSupported] = useState(supportsPrintPageNumbers);
  const [prepared, setPrepared] = useState<PreparedPrint | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [preparationFailed, setPreparationFailed] = useState(false);
  const [opening, setOpening] = useState(false);
  const [openError, setOpenError] = useState<string | null>(null);

  useEffect(() => {
    void attempt;
    const controller = new AbortController();
    void preparePrintDocument(document, controller.signal).then(
      (result) => {
        if (!controller.signal.aborted) setPrepared(result);
      },
      () => {
        if (!controller.signal.aborted) setPreparationFailed(true);
      },
    );
    return () => controller.abort();
  }, [attempt, document]);

  function retry() {
    setPrepared(null);
    setPreparationFailed(false);
    setOpenError(null);
    setAttempt((value) => value + 1);
  }

  async function print() {
    if (!prepared || opening) return;
    // Open on the button gesture so popup blockers allow the dedicated page.
    const popup = window.open(printPageURL(), "_blank");
    if (!popup) {
      setOpenError("浏览器阻止了打印窗口。请允许此站点打开弹出式窗口后重试。");
      return;
    }
    setOpening(true);
    setOpenError(null);
    try {
      await openPrintPreview(popup, document, prepared, {
        hideFrontmatter,
        showPageNumbers: showPageNumbers && pageNumbersSupported,
        landscape: landscape && prepared.wideTable,
      });
      onClose();
    } catch {
      popup.close();
      setOpenError("无法打开打印预览。请重试。");
    } finally {
      setOpening(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !opening) onClose();
      }}
    >
      <DialogContent
        className="h-[22rem] max-w-md gap-4 overflow-y-auto [&>*]:shrink-0 p-5 sm:p-6"
        showCloseButton={false}
      >
        <DialogTitle>打印 / 另存为 PDF</DialogTitle>
        <DialogDescription>
          在浏览器打印预览中选择打印机或另存为 PDF。
        </DialogDescription>
        <fieldset disabled={opening} className="grid gap-3 py-1 text-sm">
          {document.frontmatter?.entries.length ? (
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={hideFrontmatter}
                onChange={(event) => setHideFrontmatter(event.target.checked)}
              />
              隐藏 Frontmatter
            </label>
          ) : null}
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={showPageNumbers}
              onChange={(event) => setShowPageNumbers(event.target.checked)}
              disabled={!pageNumbersSupported}
            />
            显示页码
          </label>
          {prepared?.wideTable ? (
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={landscape}
                onChange={(event) => setLandscape(event.target.checked)}
              />
              宽表格横向打印
            </label>
          ) : null}
          <p className="text-muted-foreground">
            {pageNumbersSupported
              ? "页码显示在每页底部中央。若预览同时显示浏览器的页眉页脚，可在预览中关闭。"
              : "当前浏览器不支持底部居中的自定义页码。仍可打印，也可使用浏览器的页眉页脚。"}
          </p>
        </fieldset>
        {preparationFailed || prepared?.warnings.length ? (
          <div role="alert" className="text-destructive text-sm">
            {preparationFailed
              ? "无法准备打印内容。"
              : `${prepared?.warnings.join("，")}。仍可继续打印。`}
          </div>
        ) : null}
        {openError ? (
          <p role="alert" className="text-destructive text-sm">
            {openError}
          </p>
        ) : null}
        <div className="mt-auto flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          {/* The status slot always renders so its disappearance cannot
              resize the dialog; it sits at the bottom-left of the row. */}
          <p
            role="status"
            className="text-muted-foreground min-w-0 flex-1 text-sm"
          >
            {prepared === null && !preparationFailed ? "正在准备打印内容…" : ""}
          </p>
          <div className="flex flex-wrap justify-end gap-2">
            <DialogClose
              render={<Button variant="outline" disabled={opening} />}
            >
              取消
            </DialogClose>
            {preparationFailed || prepared?.warnings.length ? (
              <Button variant="outline" onClick={retry} disabled={opening}>
                重试
              </Button>
            ) : null}
            <Button
              onClick={() => void print()}
              disabled={!prepared || opening}
            >
              {opening
                ? "正在打开预览…"
                : prepared?.warnings.length
                  ? "继续打印"
                  : "打开打印预览"}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
