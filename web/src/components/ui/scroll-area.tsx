import { ScrollArea as ScrollAreaPrimitive } from "@base-ui/react/scroll-area";
import { useEffect, useRef } from "react";

import { cn } from "@/lib/utils";

interface ScrollAreaProps extends ScrollAreaPrimitive.Root.Props {
  // Content observes size changes even when the viewport stays the same size.
  contentProps?: ScrollAreaPrimitive.Content.Props;
  // Visibility while the viewport overflows. Base UI normally removes the
  // track when content fits. The file tree keeps it mounted across toggles.
  scrollbarVisibility?: "always" | "scrolling";
  keepScrollbarMounted?: boolean;
}

// How long the scrollbar stays up after the last scroll event.
const SCROLLING_GRACE_MS = 700;

function ScrollArea({
  className,
  children,
  contentProps,
  scrollbarVisibility = "always",
  keepScrollbarMounted,
  ...props
}: ScrollAreaProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const timerRef = useRef(0);
  const transient = scrollbarVisibility === "scrolling";

  // Base UI owns data-scrolling. Track the fade delay separately without
  // updating React state on every scroll event.
  const handleScroll = transient
    ? () => {
        const root = rootRef.current;
        if (root === null) {
          return;
        }
        root.dataset.m2hScrolling = "true";
        window.clearTimeout(timerRef.current);
        timerRef.current = window.setTimeout(() => {
          delete root.dataset.m2hScrolling;
        }, SCROLLING_GRACE_MS);
      }
    : undefined;

  useEffect(() => {
    if (!transient) {
      return;
    }
    // Clearing the pending timer on unmount keeps the timeout from firing
    // on a detached root (harmless, but noisy in tests).
    return () => {
      window.clearTimeout(timerRef.current);
    };
  }, [transient]);

  return (
    <ScrollAreaPrimitive.Root
      ref={rootRef}
      data-slot="scroll-area"
      data-scrollbar-visibility={scrollbarVisibility}
      className={cn("relative", className)}
      {...props}
    >
      <ScrollAreaPrimitive.Viewport
        data-slot="scroll-area-viewport"
        className="size-full rounded-[inherit] transition-[color,box-shadow] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-1"
        onScroll={handleScroll}
      >
        <ScrollAreaPrimitive.Content
          data-slot="scroll-area-content"
          {...contentProps}
        >
          {children}
        </ScrollAreaPrimitive.Content>
      </ScrollAreaPrimitive.Viewport>
      <ScrollBar keepMounted={keepScrollbarMounted} />
      <ScrollAreaPrimitive.Corner />
    </ScrollAreaPrimitive.Root>
  );
}

function ScrollBar({
  className,
  orientation = "vertical",
  ...props
}: ScrollAreaPrimitive.Scrollbar.Props) {
  return (
    <ScrollAreaPrimitive.Scrollbar
      data-slot="scroll-area-scrollbar"
      data-orientation={orientation}
      orientation={orientation}
      className={cn(
        "flex touch-none p-px transition-colors select-none data-horizontal:h-2.5 data-horizontal:flex-col data-horizontal:border-t data-horizontal:border-t-transparent data-vertical:h-full data-vertical:w-2.5 data-vertical:border-l data-vertical:border-l-transparent",
        className,
      )}
      {...props}
    >
      <ScrollAreaPrimitive.Thumb
        data-slot="scroll-area-thumb"
        className="relative flex-1 rounded-full bg-border"
      />
    </ScrollAreaPrimitive.Scrollbar>
  );
}

export { ScrollArea, ScrollBar };
