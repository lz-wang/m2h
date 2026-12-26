import { cleanup } from "@testing-library/react";
import { afterEach, vi } from "vitest";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

// jsdom 30 under newer Node runtimes leaves window.localStorage undefined,
// which breaks tests that clear or read persisted layout. Install an
// in-memory Storage only when the host environment does not provide one.
function ensureLocalStorage(): void {
  const host = window as unknown as { localStorage?: Storage };
  if (host.localStorage && typeof host.localStorage.setItem === "function") {
    return;
  }
  const store = new Map<string, string>();
  const storage: Storage = {
    get length() {
      return store.size;
    },
    clear() {
      store.clear();
    },
    getItem(key) {
      return store.has(key) ? (store.get(key) ?? null) : null;
    },
    key(index) {
      return [...store.keys()][index] ?? null;
    },
    removeItem(key) {
      store.delete(key);
    },
    setItem(key, value) {
      store.set(key, String(value));
    },
  };
  Object.defineProperty(window, "localStorage", {
    configurable: true,
    value: storage,
  });
}
ensureLocalStorage();

Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: vi
    .fn<(query: string) => MediaQueryList>()
    .mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn<() => void>(),
      removeEventListener: vi.fn<() => void>(),
      addListener: vi.fn<() => void>(),
      removeListener: vi.fn<() => void>(),
      dispatchEvent: vi.fn<() => boolean>(),
    })),
});

class ResizeObserverStub implements ResizeObserver {
  disconnect(): void {}
  observe(): void {}
  unobserve(): void {}
}

Object.defineProperty(window, "ResizeObserver", {
  configurable: true,
  value: ResizeObserverStub,
});

export const scrollIntoViewMock =
  vi.fn<typeof Element.prototype.scrollIntoView>();
Object.defineProperty(Element.prototype, "scrollIntoView", {
  configurable: true,
  value: scrollIntoViewMock,
});

Object.defineProperty(Element.prototype, "getAnimations", {
  configurable: true,
  value: vi.fn<() => Animation[]>(() => []),
});

Object.defineProperty(window, "requestAnimationFrame", {
  configurable: true,
  value: (callback: FrameRequestCallback) =>
    window.setTimeout(() => callback(performance.now()), 0),
});

Object.defineProperty(window, "cancelAnimationFrame", {
  configurable: true,
  value: (handle: number) => window.clearTimeout(handle),
});

// <App> opens an SSE stream on mount. jsdom's EventSource would attempt a real
// HTTP connection, so install a harmless no-op by default; focused tests
// re-stub EventSource with a dispatchable mock via vi.stubGlobal.
class EventSourceStub {
  url: string;
  constructor(url: string) {
    this.url = url;
  }
  addEventListener(): void {}
  removeEventListener(): void {}
  close(): void {}
}

Object.defineProperty(window, "EventSource", {
  configurable: true,
  writable: true,
  value: EventSourceStub,
});
