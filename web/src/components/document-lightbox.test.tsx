import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import type { ImageLightboxItem, LightboxItem } from "../lib/document-lightbox";
import { DocumentLightbox } from "./document-lightbox";

// jsdom runs no layout: the ResizeObserver stub never reports sizes, so the
// component's geometry stays unknown and the transform math falls back to its
// neutral baseline (fitScale 1, free pan). The zoom sequence below is exact in
// binary floating point (powers of 5/4), so the transform-string assertions
// are stable.
function makeItems(count: number): ImageLightboxItem[] {
  return Array.from({ length: count }, (_, index) => ({
    kind: "image" as const,
    src: `/img-${index}.png`,
    srcSet: null,
    sizes: null,
    alt: `Image ${index}`,
    title: null,
  }));
}

function renderLightbox(
  items: LightboxItem[],
  index: number,
  handlers?: { onIndexChange?: (index: number) => void; onClose?: () => void },
) {
  const onIndexChange =
    handlers?.onIndexChange ?? vi.fn<(index: number) => void>();
  const onClose = handlers?.onClose ?? vi.fn<() => void>();
  const view = render(
    <DocumentLightbox
      items={items}
      index={index}
      open
      onIndexChange={onIndexChange}
      onClose={onClose}
      onClosed={vi.fn<() => void>()}
    />,
  );
  return { onIndexChange, onClose, unmount: view.unmount };
}

// The parent's actual shape: closing flips `open`, and the snapshot state is
// dropped only when the dialog reports its exit transition finished.
function ControlledLightbox({
  items,
  index,
  onClose,
  onClosed,
}: {
  items: LightboxItem[];
  index: number;
  onClose(this: void): void;
  onClosed(this: void): void;
}) {
  const [open, setOpen] = useState(true);
  return (
    <DocumentLightbox
      items={items}
      index={index}
      open={open}
      onIndexChange={() => {}}
      onClose={() => {
        onClose();
        setOpen(false);
      }}
      onClosed={onClosed}
    />
  );
}

function currentItem(): HTMLImageElement {
  const dialog = screen.getByRole("dialog");
  const image = dialog.querySelector<HTMLImageElement>("img");
  if (image === null) {
    throw new Error("lightbox image was not rendered");
  }
  return image;
}

function currentVisual(): HTMLElement {
  const dialog = screen.getByRole("dialog");
  const visual = dialog.querySelector<HTMLElement>(
    ".image-lightbox-image, .image-lightbox-vector",
  );
  if (visual === null) {
    throw new Error("lightbox visual was not rendered");
  }
  return visual;
}

function currentScale(visual: HTMLElement): number {
  const match = visual.style.transform.match(/scale\(([^)]+)\)/);
  if (match === null) {
    throw new Error("lightbox image scale was not rendered");
  }
  return Number(match[1]);
}

describe("DocumentLightbox", () => {
  it("shows the item at the given index", () => {
    const items = makeItems(3);
    renderLightbox(items, 1);

    expect(currentItem().getAttribute("src")).toBe("/img-1.png");
    expect(screen.getByText("2 / 3")).toBeTruthy();
    // An accessible name for the dialog and the position for screen readers.
    expect(screen.getByRole("dialog", { name: "视觉内容预览" })).toBeTruthy();
    expect(screen.getByText("第 2 项，共 3 项")).toBeTruthy();
  });

  it("marks the stage and the backdrop with the item kind for the theme-aware diagram canvas", () => {
    const items: LightboxItem[] = [
      {
        kind: "image",
        src: "/img.png",
        srcSet: null,
        sizes: null,
        alt: "A",
        title: null,
      },
      {
        kind: "mermaid",
        markup: '<svg viewBox="0 0 100 50"></svg>',
        intrinsicWidth: 100,
        intrinsicHeight: 50,
        alt: "Mermaid 图表",
        title: null,
        format: "SVG",
      },
      {
        kind: "mermaid",
        markup: '<svg viewBox="0 0 100 50"></svg>',
        intrinsicWidth: 100,
        intrinsicHeight: 50,
        alt: "Mermaid 图表",
        title: null,
        format: "SVG",
      },
    ];

    const view = render(
      <DocumentLightbox
        items={items}
        index={0}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={() => {}}
      />,
    );
    const stage = () =>
      screen
        .getByRole("dialog")
        .querySelector<HTMLElement>(".image-lightbox-stage");
    const backdrop = () =>
      document.body.querySelector<HTMLElement>(".image-lightbox-backdrop");
    // A bitmap image keeps the transparent stage and the scrim backdrop…
    expect(stage()?.dataset.visualKind).toBe("image");
    expect(backdrop()?.dataset.visualKind).toBe("image");

    // … while both SVG visual kinds are marked, which is what the stylesheet
    // keys the full-viewport white/black diagram canvas on.
    view.rerender(
      <DocumentLightbox
        items={items}
        index={1}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={() => {}}
      />,
    );
    expect(stage()?.dataset.visualKind).toBe("mermaid");
    expect(backdrop()?.dataset.visualKind).toBe("mermaid");
    expect(
      stage()?.querySelectorAll(".image-lightbox-vector > svg"),
    ).toHaveLength(1);
    expect(stage()?.querySelectorAll(".image-lightbox-image")).toHaveLength(0);
    view.rerender(
      <DocumentLightbox
        items={items}
        index={2}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={() => {}}
      />,
    );
    expect(stage()?.dataset.visualKind).toBe("mermaid");
    expect(backdrop()?.dataset.visualKind).toBe("mermaid");
    expect(
      stage()?.querySelectorAll(".image-lightbox-vector > svg"),
    ).toHaveLength(1);
  });

  it("observes the stage but not an SVG visual's layout", async () => {
    const observed: Element[] = [];
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe(target: Element): void {
          observed.push(target);
        }
        unobserve(): void {}
        disconnect(): void {}
      },
    );
    const item: LightboxItem = {
      kind: "mermaid",
      markup: '<svg viewBox="0 0 100 50"></svg>',
      intrinsicWidth: 100,
      intrinsicHeight: 50,
      alt: "Mermaid 图表",
      title: null,
      format: "SVG",
    };

    const view = renderLightbox([item], 0);
    await waitFor(() => expect(observed).toHaveLength(1));
    expect(observed[0]?.classList.contains("image-lightbox-stage")).toBe(true);
    expect(observed).not.toContain(currentVisual());

    view.unmount();
    vi.unstubAllGlobals();
  });

  it("navigates to the previous and next item through the toolbar", async () => {
    const items = makeItems(3);
    const { onIndexChange } = renderLightbox(items, 1);

    await userEvent.click(screen.getByRole("button", { name: "上一项" }));
    expect(onIndexChange).toHaveBeenCalledWith(0);

    await userEvent.click(screen.getByRole("button", { name: "下一项" }));
    expect(onIndexChange).toHaveBeenCalledWith(2);
  });

  it("navigates with the arrow keys", () => {
    const items = makeItems(3);
    const { onIndexChange } = renderLightbox(items, 1);

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "ArrowLeft" });
    expect(onIndexChange).toHaveBeenCalledWith(0);

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "ArrowRight" });
    expect(onIndexChange).toHaveBeenCalledWith(2);
  });

  it("disables previous on the first item and next on the last", () => {
    const items = makeItems(3);
    renderLightbox(items, 0);
    expect(
      (screen.getByRole("button", { name: "上一项" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    expect(
      (screen.getByRole("button", { name: "下一项" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false);

    renderLightbox(items, 2);
    expect(
      (screen.getByRole("button", { name: "上一项" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false);
    expect(
      (screen.getByRole("button", { name: "下一项" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("zooms in to the cap and back out to the floor", async () => {
    renderLightbox(makeItems(1), 0);

    const zoomIn = screen.getByRole("button", { name: "放大图片" });
    await userEvent.click(zoomIn);
    expect(currentItem().style.transform).toContain("scale(1.25)");
    await userEvent.click(zoomIn);
    expect(currentItem().style.transform).toContain("scale(1.5625)");

    for (let click = 0; click < 12; click += 1) {
      await userEvent.click(zoomIn);
    }
    const peaked = currentItem().style.transform;
    expect(peaked).toContain("scale(5)");
    expect(
      (screen.getByRole("button", { name: "放大图片" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);

    const zoomOut = screen.getByRole("button", { name: "缩小图片" });
    for (let click = 0; click < 12; click += 1) {
      await userEvent.click(zoomOut);
    }
    expect(currentItem().style.transform).toContain("scale(1)");
    expect(
      (screen.getByRole("button", { name: "缩小图片" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  function assertImageZoomIn(visual: HTMLElement) {
    expect(currentScale(visual)).toBeCloseTo(Math.exp(0.008), 5);
    expect(currentScale(visual)).toBeLessThan(1.01);
  }

  function assertVectorZoomIn(visual: HTMLElement) {
    const vector = screen
      .getByRole("dialog")
      .querySelector<HTMLElement>(".image-lightbox-vector");
    expect(Number.parseFloat(vector?.style.width ?? "")).toBeCloseTo(
      100 * Math.exp(0.008),
      5,
    );
    expect(visual.style.transform).not.toContain("scale");
  }

  function assertImageZoomOut(visual: HTMLElement) {
    expect(currentScale(visual)).toBeCloseTo(1, 5);
  }

  function assertVectorZoomOut(_visual: HTMLElement) {
    const vector = screen
      .getByRole("dialog")
      .querySelector<HTMLElement>(".image-lightbox-vector");
    expect(vector?.style.width).toBe("100px");
  }

  it.each([
    ["图片", makeItems(1)[0]],
    [
      "Mermaid 图表",
      {
        kind: "mermaid" as const,
        markup: '<svg viewBox="0 0 100 50"></svg>',
        intrinsicWidth: 100,
        intrinsicHeight: 50,
        alt: "Mermaid 图表",
        title: null,
        format: "SVG" as const,
      },
    ],
  ])("uses the mouse wheel to zoom the %s", (_label, item) => {
    renderLightbox([item], 0);

    const visual = currentVisual();
    const zoomInEvent = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      deltaY: -10,
    });
    fireEvent(visual, zoomInEvent);

    expect(zoomInEvent.defaultPrevented).toBe(true);
    (item.kind === "image" ? assertImageZoomIn : assertVectorZoomIn)(visual);

    const zoomOutEvent = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      deltaY: 10,
    });
    fireEvent(visual, zoomOutEvent);

    expect(zoomOutEvent.defaultPrevented).toBe(true);
    (item.kind === "image" ? assertImageZoomOut : assertVectorZoomOut)(visual);
  });

  it("claims a horizontal-only wheel gesture without zooming", () => {
    renderLightbox(makeItems(1), 0);

    const image = currentItem();
    const event = new WheelEvent("wheel", {
      bubbles: true,
      cancelable: true,
      deltaX: -30,
      deltaY: 0,
    });
    fireEvent(image, event);

    // The gesture belongs to the Lightbox (never native scrolling), but a
    // horizontal delta is not reinterpreted as zoom.
    expect(event.defaultPrevented).toBe(true);
    expect(currentScale(image)).toBeCloseTo(1, 5);
  });

  it("caps one large wheel event below a ten-percent zoom jump", () => {
    renderLightbox(makeItems(1), 0);

    const image = currentItem();
    fireEvent.wheel(image, { deltaY: -1000 });

    expect(currentScale(image)).toBeCloseTo(Math.exp(0.08), 5);
    expect(currentScale(image)).toBeLessThan(1.1);
  });

  it("rotates in quarter turns in both directions", async () => {
    renderLightbox(makeItems(1), 0);

    const clockwise = screen.getByRole("button", { name: "顺时针旋转" });
    await userEvent.click(clockwise);
    expect(currentItem().style.transform).toContain("rotate(90deg)");
    await userEvent.click(clockwise);
    expect(currentItem().style.transform).toContain("rotate(180deg)");
    await userEvent.click(clockwise);
    expect(currentItem().style.transform).toContain("rotate(270deg)");
    await userEvent.click(clockwise);
    expect(currentItem().style.transform).toContain("rotate(0deg)");

    const counterClockwise = screen.getByRole("button", { name: "逆时针旋转" });
    await userEvent.click(counterClockwise);
    expect(currentItem().style.transform).toContain("rotate(270deg)");
    await userEvent.click(counterClockwise);
    expect(currentItem().style.transform).toContain("rotate(180deg)");
  });

  it("pans the image with pointer drags", () => {
    renderLightbox(makeItems(1), 0);

    const image = currentItem();
    fireEvent.pointerDown(image, { pointerId: 1, clientX: 100, clientY: 80 });
    fireEvent.pointerMove(image, { pointerId: 1, clientX: 200, clientY: 130 });
    fireEvent.pointerUp(image, { pointerId: 1, clientX: 200, clientY: 130 });

    expect(image.style.transform).toContain("translate3d(100px, 50px, 0)");
    expect(image.dataset.panning).toBeUndefined();
  });

  it("ignores pointer moves from other pointers during a drag", () => {
    renderLightbox(makeItems(1), 0);

    const image = currentItem();
    fireEvent.pointerDown(image, { pointerId: 1, clientX: 0, clientY: 0 });
    fireEvent.pointerMove(image, { pointerId: 2, clientX: 500, clientY: 500 });
    fireEvent.pointerUp(image, { pointerId: 1, clientX: 0, clientY: 0 });

    expect(image.style.transform).toContain("translate3d(0px, 0px, 0)");
  });

  // The vector arbitration contract: a mouse press on selectable diagram text
  // (`<text>`, `<tspan>`, or a `<foreignObject>` label) belongs to native
  // selection and must not start a pan; any other press pans. jsdom reports
  // no geometry, so the pan range is unbounded here and every press "can pan".
  const vectorItem: LightboxItem = {
    kind: "mermaid",
    markup:
      '<svg viewBox="0 0 100 50"><rect width="100" height="50"></rect><text x="10" y="20">标签</text></svg>',
    intrinsicWidth: 100,
    intrinsicHeight: 50,
    alt: "Mermaid 图表",
    title: null,
    format: "SVG",
  };

  it("zooms an ordinary SVG by resizing its native viewport and preserves shadow text selection", async () => {
    renderLightbox(
      [
        {
          ...vectorItem,
          kind: "svg",
          markup: vectorItem.markup.replace(
            "<svg",
            '<svg xmlns="http://www.w3.org/2000/svg"',
          ),
        },
      ],
      0,
    );
    const wrapper = currentVectorWrapper();
    const viewport = wrapper.querySelector<HTMLElement>(
      ".image-lightbox-vector",
    );
    const text = viewport
      ?.querySelector(".m2h-svg-content")
      ?.shadowRoot?.querySelector("text");
    if (text === null || text === undefined)
      throw new Error("missing SVG text");
    expect(screen.getByRole("dialog").querySelector("img")).toBeNull();
    expect(viewport?.style.width).toBe("100px");
    await userEvent.click(screen.getByRole("button", { name: "放大图片" }));
    expect(viewport?.style.width).toBe("125px");
    expect(wrapper.style.transform).not.toContain("scale(");
    const press = new Event("pointerdown", {
      bubbles: true,
      composed: true,
      cancelable: true,
    });
    Object.defineProperties(press, {
      pointerType: { value: "mouse" },
      button: { value: 0 },
      pointerId: { value: 1 },
      clientX: { value: 10 },
      clientY: { value: 10 },
    });
    expect(text.dispatchEvent(press)).toBe(true);
    expect(wrapper.dataset.panning).toBeUndefined();
    expect(document.querySelector(".image-lightbox-info")).toBeNull();
  });

  it("loads a lazy SVG image into the native vector viewer using its selected source", async () => {
    const fetcher = vi
      .fn<typeof fetch>()
      .mockResolvedValue(
        new Response(
          '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50"><text>普通 SVG</text></svg>',
        ),
      );
    vi.stubGlobal("fetch", fetcher);
    renderLightbox([{ ...makeItems(1)[0], src: "/lazy.svg" }], 0);
    const image = currentItem();
    Object.defineProperty(image, "currentSrc", {
      value: "http://localhost/selected.svg",
    });
    fireEvent.load(image);
    await waitFor(() =>
      expect(screen.getByRole("dialog").querySelector("img")).toBeNull(),
    );
    expect(fetcher).toHaveBeenCalledWith("http://localhost/selected.svg", {
      credentials: "same-origin",
    });
    const host = currentVectorWrapper().querySelector(
      ".image-lightbox-vector",
    )?.firstElementChild;
    expect(
      host?.querySelector(".m2h-svg-content")?.shadowRoot?.querySelector("text")
        ?.textContent,
    ).toBe("普通 SVG");
  });

  it("discards an SVG download when the viewer switches to another image", async () => {
    let finish: (response: Response) => void = () => {};
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>().mockImplementation(
        () =>
          new Promise<Response>((resolve) => {
            finish = resolve;
          }),
      ),
    );
    const items: LightboxItem[] = [
      { ...makeItems(1)[0], src: "/lazy.svg" },
      makeItems(2)[1],
    ];
    const view = render(
      <DocumentLightbox
        items={items}
        index={0}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={() => {}}
      />,
    );
    fireEvent.load(currentItem());
    view.rerender(
      <DocumentLightbox
        items={items}
        index={1}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={() => {}}
      />,
    );
    finish(
      new Response(
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50"><text>旧图</text></svg>',
      ),
    );
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(currentItem().getAttribute("src")).toBe("/img-1.png");
    expect(
      screen.getByRole("dialog").querySelector(".image-lightbox-vector"),
    ).toBeNull();
  });

  function currentVectorWrapper(): HTMLElement {
    const wrapper = screen
      .getByRole("dialog")
      .querySelector<HTMLElement>(".image-lightbox-vector-transform");
    if (wrapper === null) {
      throw new Error("lightbox vector wrapper was not rendered");
    }
    return wrapper;
  }

  it("leaves a mouse press on vector text to native selection instead of panning", () => {
    renderLightbox([vectorItem], 0);

    const text = screen.getByRole("dialog").querySelector("text");
    if (text === null) {
      throw new Error("vector text was not rendered");
    }
    // A fire that returns true means the handler did not preventDefault —
    // the gesture was left to the browser's selection machinery.
    expect(
      fireEvent.pointerDown(text, {
        pointerId: 1,
        clientX: 10,
        clientY: 10,
        button: 0,
        pointerType: "mouse",
      }),
    ).toBe(true);

    const wrapper = currentVectorWrapper();
    fireEvent.pointerMove(wrapper, {
      pointerId: 1,
      clientX: 60,
      clientY: 40,
      pointerType: "mouse",
    });
    expect(wrapper.style.transform).toContain("translate3d(0px, 0px, 0)");
    expect(wrapper.dataset.panning).toBeUndefined();
  });

  it("pans a vector visual from a non-text press and claims the gesture", () => {
    renderLightbox([vectorItem], 0);

    // The wrapper press stands in for a press on a shape or the diagram
    // background: jsdom's propagation of pointer events dispatched on SVG
    // elements is unreliable, so the vector-specific target arbitration is
    // covered by the text test above and the real-browser E2E, while this
    // test pins the pan path itself (claim, preventDefault, drag, clamp).
    const wrapper = currentVectorWrapper();
    expect(
      fireEvent.pointerDown(wrapper, {
        pointerId: 1,
        clientX: 0,
        clientY: 0,
        button: 0,
        pointerType: "mouse",
      }),
    ).toBe(false);

    fireEvent.pointerMove(wrapper, {
      pointerId: 1,
      clientX: 40,
      clientY: 30,
      pointerType: "mouse",
    });
    expect(wrapper.style.transform).toContain("translate3d(40px, 30px, 0)");
    expect(wrapper.dataset.panning).toBe("true");

    fireEvent.pointerUp(wrapper, { pointerId: 1, clientX: 40, clientY: 30 });
    expect(wrapper.dataset.panning).toBeUndefined();
  });

  it("blocks navigation from embedded vector links without blocking other clicks", () => {
    renderLightbox(
      [
        {
          ...vectorItem,
          markup:
            '<svg viewBox="0 0 100 50"><a href="https://example.invalid/linked"><rect width="10" height="10"></rect></a><rect class="plain" width="5" height="5"></rect></svg>',
        },
      ],
      0,
    );

    const dialog = screen.getByRole("dialog");
    const anchor = dialog.querySelector("a");
    const plain = dialog.querySelector("rect.plain");
    if (anchor === null || plain === null) {
      throw new Error("vector link was not rendered");
    }
    // The anchor's click is swallowed in the capture phase — navigation can
    // never commit — while a plain shape's click is left alone.
    expect(fireEvent.click(anchor, { bubbles: true, cancelable: true })).toBe(
      false,
    );
    expect(fireEvent.click(plain, { bubbles: true, cancelable: true })).toBe(
      true,
    );
  });

  it("resets zoom, rotation, and pan when the item changes", async () => {
    const items = makeItems(2);
    const onIndexChange = vi.fn<(index: number) => void>();
    const onClose = vi.fn<() => void>();
    const view = render(
      <DocumentLightbox
        items={items}
        index={0}
        open
        onIndexChange={onIndexChange}
        onClose={onClose}
        onClosed={vi.fn<() => void>()}
      />,
    );

    // Build up non-default viewing state on the first item, ending mid-drag.
    const zoomIn = screen.getByRole("button", { name: "放大图片" });
    await userEvent.click(zoomIn);
    await userEvent.click(zoomIn);
    await userEvent.click(screen.getByRole("button", { name: "顺时针旋转" }));
    const image = currentItem();
    fireEvent.pointerDown(image, { pointerId: 1, clientX: 0, clientY: 0 });
    fireEvent.pointerMove(image, { pointerId: 1, clientX: 100, clientY: 50 });
    expect(image.style.transform).toContain("translate3d(100px, 50px, 0)");
    expect(image.style.transform).toContain("rotate(90deg)");
    expect(image.style.transform).toContain("scale(1.5625)");
    expect(image.dataset.panning).toBe("true");

    // The parent feeds the switched index back as a rerender, exactly like
    // App.tsx does — the reset must land in that same commit, before paint.
    view.rerender(
      <DocumentLightbox
        items={items}
        index={1}
        open
        onIndexChange={onIndexChange}
        onClose={onClose}
        onClosed={vi.fn<() => void>()}
      />,
    );

    const nextItem = currentItem();
    expect(nextItem.getAttribute("src")).toBe("/img-1.png");
    expect(nextItem.style.transform).toContain("translate3d(0px, 0px, 0)");
    expect(nextItem.style.transform).toContain("rotate(0deg)");
    expect(nextItem.style.transform).toContain("scale(1)");
    // The in-flight drag died with the switch: no panning flag, and later
    // moves from the same pointer land nowhere.
    expect(nextItem.dataset.panning).toBeUndefined();
    fireEvent.pointerMove(nextItem, {
      pointerId: 1,
      clientX: 500,
      clientY: 500,
    });
    expect(nextItem.style.transform).toContain("translate3d(0px, 0px, 0)");
  });

  it("closes through the close button, blank area, and Escape", async () => {
    // Close button.
    const first = renderLightbox(makeItems(2), 0);
    await userEvent.click(
      screen.getByRole("button", { name: "关闭视觉内容预览" }),
    );
    expect(first.onClose).toHaveBeenCalledTimes(1);

    // Blank popup area (the press target is the popup itself, not the image,
    // toolbar, or close button).
    const second = renderLightbox(makeItems(2), 0);
    fireEvent.pointerDown(screen.getByRole("dialog"));
    expect(second.onClose).toHaveBeenCalledTimes(1);

    // Escape goes through the Dialog's own close handling (floating-ui listens
    // with focus inside the popup, so a toolbar button is focused first).
    const third = renderLightbox(makeItems(2), 0);
    await userEvent.click(screen.getByRole("button", { name: "放大图片" }));
    await userEvent.keyboard("{Escape}");
    expect(third.onClose).toHaveBeenCalledTimes(1);
  });

  it("reports the finished exit transition so the parent can drop the state", async () => {
    const onClose = vi.fn<() => void>();
    const onClosed = vi.fn<() => void>();
    render(
      <ControlledLightbox
        items={makeItems(2)}
        index={0}
        onClose={onClose}
        onClosed={onClosed}
      />,
    );

    await userEvent.click(
      screen.getByRole("button", { name: "关闭视觉内容预览" }),
    );
    expect(onClose).toHaveBeenCalledTimes(1);

    // jsdom computes no transitions, so the completion fires promptly; in a
    // real browser this is what waits out the 160/180ms exit animation.
    await waitFor(() => expect(onClosed).toHaveBeenCalledTimes(1));
  });

  it("does not close on a press over the image or the toolbar", () => {
    const { onClose } = renderLightbox(makeItems(2), 0);

    fireEvent.pointerDown(currentItem());
    fireEvent.pointerDown(screen.getByRole("button", { name: "放大图片" }));

    expect(onClose).not.toHaveBeenCalled();
  });

  it("renders nothing for an out-of-range index", () => {
    renderLightbox(makeItems(1), 5);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  // --- Info area ---------------------------------------------------------------

  function infoOf(): HTMLElement {
    const info = screen
      .getByRole("dialog")
      .querySelector<HTMLElement>(".image-lightbox-info");
    if (info === null) {
      throw new Error("lightbox info was not rendered");
    }
    return info;
  }

  it("toggles information and resets it when closed", () => {
    const items = makeItems(1);
    const props = {
      items,
      index: 0,
      onIndexChange: vi.fn<(index: number) => void>(),
      onClose: vi.fn<() => void>(),
      onClosed: vi.fn<() => void>(),
    };
    const view = render(<DocumentLightbox {...props} open />);
    fireEvent.load(currentItem());
    const button = screen.getByRole("button", { name: "图片信息" });
    expect(button.getAttribute("aria-pressed")).toBe("false");
    expect(document.querySelector(".image-lightbox-info")).toBeNull();
    fireEvent.click(button);
    expect(button.getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("region", { name: "图片信息" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "放大图片" }));
    fireEvent.click(screen.getByRole("button", { name: "顺时针旋转" }));
    expect(button.getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(button);
    expect(document.querySelector(".image-lightbox-info")).toBeNull();
    fireEvent.click(button);
    view.rerender(<DocumentLightbox {...props} open={false} />);
    view.rerender(<DocumentLightbox {...props} open />);
    expect(
      screen
        .getByRole("button", { name: "图片信息" })
        .getAttribute("aria-pressed"),
    ).toBe("false");
    expect(document.querySelector(".image-lightbox-info")).toBeNull();
  });

  it("shows the full alt text and the intrinsic metadata after the image loads", () => {
    renderLightbox(makeItems(1), 0);
    // The selected resource is unknown until the dialog image loads.
    expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();
    expect(document.querySelector(".image-lightbox-info")).toBeNull();

    const image = currentItem();
    Object.defineProperty(image, "naturalWidth", { value: 1024 });
    Object.defineProperty(image, "naturalHeight", { value: 768 });
    fireEvent.load(image);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));
    expect(infoOf().querySelector(".image-lightbox-alt")?.textContent).toBe(
      "Image 0",
    );

    expect(infoOf().querySelector(".image-lightbox-meta")?.textContent).toBe(
      "1024 × 768 · PNG",
    );
  });

  it("derives the image format from the resource the dialog actually loaded", () => {
    renderLightbox(makeItems(1), 0);

    // A srcset re-selects its candidate in the dialog: whatever the body
    // loaded, the metadata must describe the resource on screen now — the
    // element's currentSrc, not its src attribute.
    const image = currentItem();
    image.src = "/fallback.jpg";
    Object.defineProperty(image, "currentSrc", {
      configurable: true,
      value: "/winner.webp",
    });
    Object.defineProperty(image, "naturalWidth", { value: 3840 });
    Object.defineProperty(image, "naturalHeight", { value: 2160 });
    fireEvent.load(image);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));

    expect(infoOf().querySelector(".image-lightbox-meta")?.textContent).toBe(
      "3840 × 2160 · WEBP",
    );
  });

  it.each(["mermaid"] as const)(
    "hides information for %s while keeping its accessible name",
    (kind) => {
      renderLightbox([{ ...vectorItem, kind }], 0);
      expect(document.querySelector(".image-lightbox-info")).toBeNull();
      expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();
      expect(screen.getByRole("img", { name: vectorItem.alt })).toBeTruthy();
      expect(screen.getByRole("button", { name: "放大图片" })).toBeTruthy();
    },
  );

  it.each(["/diagram.SVG?version=1", "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"])(
    "hides SVG image information before and after loading %s",
    (src) => {
      renderLightbox([{ ...makeItems(1)[0], src }], 0);
      expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();
      fireEvent.load(currentItem());
      expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();
    },
  );

  it("follows the loaded srcset format when deciding whether to show information", () => {
    renderLightbox(makeItems(1), 0);
    const image = currentItem();
    expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();
    Object.defineProperty(image, "currentSrc", {
      configurable: true,
      value: "/diagram.svg",
    });
    fireEvent.load(image);
    expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();

    Object.defineProperty(image, "currentSrc", { value: "/picture.webp" });
    fireEvent.load(image);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));
    expect(
      infoOf().querySelector(".image-lightbox-meta")?.textContent,
    ).toContain("WEBP");
  });

  it("drops the previous image's size and format when the item changes", () => {
    const items = makeItems(2);
    const view = render(
      <DocumentLightbox
        items={items}
        index={0}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={vi.fn<() => void>()}
      />,
    );

    const first = currentItem();
    Object.defineProperty(first, "naturalWidth", {
      configurable: true,
      value: 100,
    });
    Object.defineProperty(first, "naturalHeight", {
      configurable: true,
      value: 200,
    });
    fireEvent.load(first);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));
    expect(infoOf().querySelector(".image-lightbox-meta")?.textContent).toBe(
      "100 × 200 · PNG",
    );

    // The parent feeds the switched index back as a rerender, exactly like
    // App.tsx does: none of the old picture's metadata may survive into the
    // next item's info area while its own picture loads.
    view.rerender(
      <DocumentLightbox
        items={items}
        index={1}
        open
        onIndexChange={() => {}}
        onClose={() => {}}
        onClosed={vi.fn<() => void>()}
      />,
    );

    expect(document.querySelector(".image-lightbox-info")).toBeNull();
    expect(screen.queryByRole("button", { name: "图片信息" })).toBeNull();

    // React reuses the <img> node across items, so this is the same element
    // with a fresh src — re-define its size stub for the second load.
    const second = currentItem();
    Object.defineProperty(second, "naturalWidth", {
      configurable: true,
      value: 300,
    });
    Object.defineProperty(second, "naturalHeight", {
      configurable: true,
      value: 400,
    });
    fireEvent.load(second);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));
    expect(infoOf().querySelector(".image-lightbox-meta")?.textContent).toBe(
      "300 × 400 · PNG",
    );
  });

  it("omits the alt line for an item without alt text", () => {
    const item = { ...makeItems(1)[0], alt: "" };
    renderLightbox([item], 0);

    // Nothing is known yet on either line, so the whole info area waits.
    expect(
      document
        .querySelector(".image-lightbox-footer")
        ?.querySelector(".image-lightbox-info"),
    ).toBeNull();

    const image = currentItem();
    Object.defineProperty(image, "naturalWidth", { value: 16 });
    Object.defineProperty(image, "naturalHeight", { value: 16 });
    fireEvent.load(image);
    fireEvent.click(screen.getByRole("button", { name: "图片信息" }));

    expect(infoOf().querySelector(".image-lightbox-alt")).toBeNull();
    expect(infoOf().querySelector(".image-lightbox-meta")?.textContent).toBe(
      "16 × 16 · PNG",
    );
  });
});
