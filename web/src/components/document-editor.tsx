import DOMPurify from "dompurify";
import { History, PencilLine, Save } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import {
  APIError,
  draftHistory,
  previewDraft,
  readDraft,
  saveDraft,
  type DocumentRef,
  type DraftSource,
  type PastVersion,
} from "@/api";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogTitle } from "./ui/dialog";

interface Props {
  documentRef: DocumentRef;
  documentHash: string;
  canManage: boolean;
  onSaved(this: void): Promise<void>;
}
type View = "编辑" | "预览" | "历史";
const views: View[] = ["编辑", "预览", "历史"];

export function DocumentEditor({
  documentRef: ref,
  documentHash,
  canManage,
  onSaved,
}: Props) {
  const [open, setOpen] = useState(false);
  const [view, setView] = useState<View>("编辑");
  const [source, setSource] = useState<DraftSource | null>(null);
  const [text, setText] = useState("");
  const [html, setHTML] = useState<DocumentFragment | null>(null);
  const [history, setHistory] = useState<PastVersion[]>([]);
  const [past, setPast] = useState<{
    version: PastVersion;
    content: string;
  } | null>(null);
  const [restoring, setRestoring] = useState<string>();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const generation = useRef(0);
  const input = useRef<HTMLTextAreaElement>(null);
  const dirty = source !== null && source.content !== text;
  const savable = dirty && !busy && !conflict && view !== "历史";

  useEffect(() => {
    if (!dirty || !open) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty, open]);

  useEffect(() => {
    if (open && source && view === "编辑" && !busy) input.current?.focus();
  }, [open, source, view, busy]);

  async function run(label: string, task: () => Promise<() => void>) {
    const ticket = ++generation.current;
    setBusy(label);
    setError("");
    try {
      const done = await task();
      if (generation.current === ticket) done();
    } catch (cause) {
      if (generation.current !== ticket) return;
      if (cause instanceof APIError && cause.status === 409) {
        setConflict(true);
      } else
        setError(cause instanceof Error ? cause.message : "操作失败，请重试。");
    } finally {
      if (generation.current === ticket) setBusy("");
    }
  }
  function load() {
    setSource(null);
    setText("");
    setView("编辑");
    setConflict(false);
    setRestoring(undefined);
    setPast(null);
    setHistory([]);
    setHTML(null);
    void run("正在读取原文…", async () => {
      const current = await readDraft(ref);
      return () => {
        setSource(current);
        setText(current.content);
      };
    });
  }
  function close() {
    if (busy === "正在保存…") return;
    if (dirty && !window.confirm("放弃未保存的修改？")) return;
    generation.current++;
    setOpen(false);
    setText("");
    setSource(null);
  }
  function selectView(next: View) {
    if (view === next || busy) return;
    setView(next);
    setError("");
    if (next === "预览") {
      setHTML(null);
      void run("正在生成预览…", async () => {
        const doc = await previewDraft(ref, text);
        const clean = DOMPurify.sanitize(doc.html, {
          RETURN_DOM_FRAGMENT: true,
          FORBID_TAGS: [
            "style",
            "link",
            "iframe",
            "form",
            "input",
            "button",
            "textarea",
            "select",
          ],
          FORBID_ATTR: [
            "style",
            "autofocus",
            "href",
            "tabindex",
            "contenteditable",
          ],
        });
        return () => setHTML(clean);
      });
    }
    if (next === "历史") {
      setPast(null);
      setHistory([]);
      void run("正在读取历史…", async () => {
        const versions = await draftHistory(ref);
        return () => setHistory(versions);
      });
    }
  }
  function save() {
    if (!source || !savable) return;
    void run("正在保存…", async () => {
      await saveDraft(ref, { hash: source.hash, content: text }, restoring);
      return () => {
        setOpen(false);
        setSource(null);
        setText("");
        void onSaved();
      };
    });
  }

  return (
    <>
      <Button
        className="toolbar-control"
        variant="ghost"
        size="icon"
        title="编辑文档"
        aria-label="编辑文档"
        onClick={() => {
          setOpen(true);
          load();
        }}
      >
        <PencilLine aria-hidden="true" />
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next) close();
        }}
      >
        <DialogContent
          aria-describedby={undefined}
          className="top-[6dvh] h-[88dvh] max-h-[88dvh] max-w-4xl gap-0"
          onKeyDown={(event) => {
            if (
              (event.ctrlKey || event.metaKey) &&
              event.key.toLowerCase() === "s"
            ) {
              event.preventDefault();
              save();
            }
          }}
        >
          <div className="flex h-12 shrink-0 items-center gap-3 px-4 pr-12">
            <DialogTitle className="shrink-0">编辑文档</DialogTitle>
            <span
              className="text-muted-foreground truncate font-mono text-xs"
              title={ref.path}
            >
              {ref.path}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1 border-b px-3 pb-2">
            {views.map((name) => (
              <Button
                key={name}
                size="sm"
                variant={view === name ? "secondary" : "ghost"}
                aria-pressed={view === name}
                disabled={!source || !!busy}
                onClick={() => selectView(name)}
              >
                {name === "历史" && <History aria-hidden="true" />}
                {name}
              </Button>
            ))}
          </div>
          {conflict && (
            <p
              role="alert"
              className="text-destructive shrink-0 px-4 py-2 text-sm"
            >
              远端文档已变更。草稿已保留，请复制草稿并重新读取原文后合并。
            </p>
          )}
          {error && (
            <div
              className="text-destructive max-h-24 shrink-0 overflow-auto px-4 py-2 text-sm break-words"
              role="alert"
            >
              {error}{" "}
              {!source && (
                <Button variant="outline" size="sm" onClick={load}>
                  重试
                </Button>
              )}
            </div>
          )}
          <div className="bg-background relative min-h-0 flex-1 overflow-auto">
            {busy && busy !== "正在保存…" ? (
              <output className="text-muted-foreground block p-5 text-sm">
                {busy}
              </output>
            ) : source && view === "编辑" ? (
              <textarea
                aria-label="Markdown 原文"
                spellCheck={false}
                ref={input}
                className="block size-full resize-none p-4 font-mono text-sm leading-6 outline-none focus-visible:ring-inset focus-visible:ring-ring/40 focus-visible:ring-2 sm:px-7"
                readOnly={!!busy}
                value={text}
                onChange={(event) => {
                  const value = event.target.value;
                  setText(
                    source.content.includes("\r\n")
                      ? value.replaceAll("\n", "\r\n")
                      : value,
                  );
                  setRestoring(undefined);
                }}
              />
            ) : view === "预览" ? (
              <article
                className="markdown-body mx-auto max-w-3xl px-5 py-6"
                inert
                ref={(node) => {
                  if (node && html) node.replaceChildren(html.cloneNode(true));
                }}
              />
            ) : (
              view === "历史" && (
                <div className="p-4">
                  {past ? (
                    <>
                      <div className="mb-3 flex flex-wrap gap-2">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => setPast(null)}
                        >
                          返回列表
                        </Button>
                        {canManage && (
                          <Button
                            size="sm"
                            onClick={() => {
                              if (
                                dirty &&
                                !window.confirm("用历史版本替换当前草稿？")
                              )
                                return;
                              setText(past.content);
                              setRestoring(
                                past.version.path === ref.path
                                  ? past.version.revision
                                  : undefined,
                              );
                              setView("编辑");
                            }}
                          >
                            载入为草稿
                          </Button>
                        )}
                      </div>
                      <pre className="font-mono text-sm leading-6 whitespace-pre-wrap break-words">
                        {past.content}
                      </pre>
                    </>
                  ) : history.length === 0 && !error ? (
                    <p className="text-muted-foreground text-sm">
                      暂无可用的历史版本
                    </p>
                  ) : (
                    history.map((v) => (
                      <button
                        type="button"
                        key={v.revision}
                        className="hover:bg-muted block w-full border-b px-2 py-3 text-left text-sm"
                        onClick={() =>
                          void run("正在读取版本…", async () => {
                            const prior = await readDraft(ref, v);
                            return () =>
                              setPast({ version: v, content: prior.content });
                          })
                        }
                      >
                        <span>
                          {new Date(v.created).toLocaleString()} 修改前
                        </span>
                        <span className="text-muted-foreground mt-1 block truncate text-xs">
                          {v.actor} · {v.path}
                        </span>
                      </button>
                    ))
                  )}
                </div>
              )
            )}
          </div>
          <div className="flex shrink-0 items-center gap-2 border-t px-4 py-3">
            <output className="text-muted-foreground min-w-0 flex-1 truncate text-xs">
              {busy === "正在保存…"
                ? busy
                : dirty
                  ? restoring
                    ? "待恢复 · 未保存"
                    : "未保存"
                  : source
                    ? source.hash !== documentHash
                      ? "已载入远端新版本"
                      : "已是最新版本"
                    : ""}
            </output>
            <Button
              variant="outline"
              onClick={close}
              disabled={busy === "正在保存…"}
            >
              取消
            </Button>
            <Button disabled={!savable} onClick={save}>
              <Save aria-hidden="true" />
              保存
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
