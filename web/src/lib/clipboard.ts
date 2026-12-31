// The async API is normally available on HTTPS and loopback origins. LAN
// previews over plain HTTP need the synchronous fallback in the user gesture.
export async function copyText(value: string): Promise<boolean> {
  if (window.isSecureContext) {
    try {
      if (typeof navigator.clipboard?.writeText === "function") {
        await navigator.clipboard.writeText(value);
        return true;
      }
    } catch {
      // Permissions can change or the browser can reject a particular write.
    }
  }

  const active = document.activeElement;
  const input =
    active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement
      ? active
      : null;
  const start = input?.selectionStart;
  const end = input?.selectionEnd;
  const direction = input?.selectionDirection;
  const selection = window.getSelection();
  const ranges = selection
    ? Array.from({ length: selection.rangeCount }, (_, index) =>
        selection.getRangeAt(index).cloneRange(),
      )
    : [];
  const backward =
    ranges.length === 1 &&
    selection?.anchorNode === ranges[0].endContainer &&
    selection.anchorOffset === ranges[0].endOffset;

  // Keep the temporary control inside a modal's focus trap.
  const host =
    active?.closest('dialog[open], [role="dialog"], [role="alertdialog"]') ??
    document.body;
  const textarea = document.createElement("textarea");
  textarea.value = value;
  textarea.readOnly = true;
  textarea.tabIndex = -1;
  textarea.setAttribute("aria-hidden", "true");
  textarea.style.cssText = "position:fixed;left:-9999px;top:0;opacity:0";
  try {
    host.append(textarea);
    textarea.focus({ preventScroll: true });
    textarea.select();
    if (
      document.activeElement !== textarea ||
      textarea.selectionStart !== 0 ||
      textarea.selectionEnd !== textarea.value.length
    )
      return false;
    return document.execCommand("copy") === true;
  } catch {
    return false;
  } finally {
    textarea.remove();
    if (active instanceof HTMLElement && active.isConnected) {
      active.focus({ preventScroll: true });
    }
    if (selection) {
      selection.removeAllRanges();
      if (backward && typeof selection.setBaseAndExtent === "function") {
        const range = ranges[0];
        selection.setBaseAndExtent(
          range.endContainer,
          range.endOffset,
          range.startContainer,
          range.startOffset,
        );
      } else {
        for (const range of ranges) selection.addRange(range);
      }
    }
    if (input?.isConnected && start != null && end != null) {
      input.setSelectionRange(start, end, direction ?? undefined);
    }
  }
}
