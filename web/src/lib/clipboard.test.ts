import { afterEach, describe, expect, it, vi } from "vitest";

import { copyText } from "./clipboard";

const restorees: Array<() => void> = [];

function replaceProperty(
  target: object,
  property: PropertyKey,
  value: unknown,
): void {
  const descriptor = Object.getOwnPropertyDescriptor(target, property);
  Object.defineProperty(target, property, { configurable: true, value });
  restorees.push(() => {
    if (descriptor === undefined) {
      Reflect.deleteProperty(target, property);
      return;
    }
    Object.defineProperty(target, property, descriptor);
  });
}

afterEach(() => {
  for (const restore of restorees.splice(0)) {
    restore();
  }
});

describe("copyText", () => {
  it("writes through the Clipboard API in a secure context", async () => {
    replaceProperty(window, "isSecureContext", true);
    const writeText = vi
      .fn<(value: string) => Promise<void>>()
      .mockResolvedValue(undefined);
    replaceProperty(navigator, "clipboard", { writeText });
    const execCommand = vi.fn<typeof document.execCommand>(() => true);
    replaceProperty(document, "execCommand", execCommand);

    await expect(copyText("# 计划 doc.md")).resolves.toBe(true);
    expect(writeText).toHaveBeenCalledWith("# 计划 doc.md");
    expect(execCommand).not.toHaveBeenCalled();
  });

  it("falls back to execCommand when the Clipboard API rejects", async () => {
    replaceProperty(window, "isSecureContext", true);
    const writeText = vi
      .fn<(value: string) => Promise<void>>()
      .mockRejectedValue(new DOMException("denied", "NotAllowedError"));
    replaceProperty(navigator, "clipboard", { writeText });
    const execCommand = vi.fn<typeof document.execCommand>(() => true);
    replaceProperty(document, "execCommand", execCommand);

    await expect(copyText("body")).resolves.toBe(true);
    expect(execCommand).toHaveBeenCalledWith("copy");
  });

  it("uses execCommand directly on plain HTTP previews", async () => {
    replaceProperty(window, "isSecureContext", false);
    const writeText = vi.fn<(value: string) => Promise<void>>();
    replaceProperty(navigator, "clipboard", { writeText });
    const execCommand = vi.fn<typeof document.execCommand>(() => true);
    replaceProperty(document, "execCommand", execCommand);

    await expect(copyText("http://192.168.1.4:8793 reader")).resolves.toBe(
      true,
    );
    expect(writeText).not.toHaveBeenCalled();
    expect(execCommand).toHaveBeenCalledWith("copy");
  });

  it("reports failure when every path fails and cleans up the textarea", async () => {
    replaceProperty(window, "isSecureContext", false);
    const execCommand = vi.fn<typeof document.execCommand>(() => {
      throw new Error("unsupported");
    });
    replaceProperty(document, "execCommand", execCommand);

    await expect(copyText("lost")).resolves.toBe(false);
    expect(document.querySelectorAll("textarea")).toHaveLength(0);
  });
});

describe("copyText fallback", () => {
  it.each(["missing", "throws", "rejects"] as const)(
    "copies the complete text inside the active modal when writeText %s",
    async (mode) => {
      replaceProperty(window, "isSecureContext", true);
      replaceProperty(
        navigator,
        "clipboard",
        mode === "missing"
          ? undefined
          : {
              writeText() {
                if (mode === "throws") throw new Error("blocked");
                return Promise.reject(new Error("denied"));
              },
            },
      );
      const dialog = document.createElement("div");
      dialog.setAttribute("role", "dialog");
      const input = document.createElement("input");
      input.value = "original text";
      input.onfocus = () => input.select();
      dialog.append(input);
      document.body.append(dialog);
      try {
        input.focus();
        input.setSelectionRange(2, 9, "backward");
        let selected: string | null = null;
        const execCommand = vi.fn<typeof document.execCommand>(() => {
          const field = dialog.querySelector("textarea");
          if (field && field === document.activeElement)
            selected = field.value.slice(
              field.selectionStart,
              field.selectionEnd,
            );
          return true;
        });
        replaceProperty(document, "execCommand", execCommand);
        const value = "  原文\nline 2 🧪\n";
        await expect(copyText(value)).resolves.toBe(true);
        expect(execCommand).toHaveBeenCalledWith("copy");
        expect(selected).toBe(value);
        expect(dialog.querySelector("textarea")).toBeNull();
        expect(document.activeElement).toBe(input);
        expect([
          input.selectionStart,
          input.selectionEnd,
          input.selectionDirection,
        ]).toEqual([2, 9, "backward"]);
      } finally {
        dialog.remove();
      }
    },
  );

  it.each(["focus", "selection"])(
    "does not copy unrelated text after losing %s",
    async (mode) => {
      replaceProperty(window, "isSecureContext", false);
      const execCommand = vi.fn<typeof document.execCommand>(() => true);
      replaceProperty(document, "execCommand", execCommand);
      const button = document.createElement("button");
      document.body.append(button);
      button.focus();
      try {
        replaceProperty(
          HTMLTextAreaElement.prototype,
          "select",
          function (this: HTMLTextAreaElement) {
            this.setSelectionRange(
              0,
              mode === "selection" ? 1 : this.value.length,
            );
            if (mode === "focus") button.focus();
          },
        );
        await expect(copyText("complete text")).resolves.toBe(false);
        expect(execCommand).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(button);
        expect(document.querySelector("textarea")).toBeNull();
      } finally {
        button.remove();
      }
    },
  );

  it.each(["missing", "returns false", "throws"] as const)(
    "restores the document selection and reports failure when execCommand %s",
    async (mode) => {
      replaceProperty(window, "isSecureContext", true);
      replaceProperty(navigator, "clipboard", {
        writeText: vi
          .fn<typeof navigator.clipboard.writeText>()
          .mockRejectedValue(new Error("denied")),
      });
      const button = document.createElement("button");
      const text = document.createTextNode("before");
      const selection = window.getSelection();
      if (!selection) throw new Error("missing selection");
      document.body.append(button, text);
      try {
        button.focus();
        selection.setBaseAndExtent(text, 5, text, 1);
        replaceProperty(
          document,
          "execCommand",
          mode === "missing"
            ? undefined
            : () => {
                selection.removeAllRanges();
                if (mode === "throws") throw new Error("denied");
                return false;
              },
        );
        await expect(copyText("copy")).resolves.toBe(false);
        expect(document.querySelector("textarea")).toBeNull();
        expect(document.activeElement).toBe(button);
        expect(selection.toString()).toBe("efor");
        expect([selection.anchorOffset, selection.focusOffset]).toEqual([5, 1]);
      } finally {
        selection.removeAllRanges();
        button.remove();
        text.remove();
      }
    },
  );
});
