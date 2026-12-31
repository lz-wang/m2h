// Read the rendered note without copying links, controls or markup into the popup.
function noteText(node) {
  if (node.nodeType === Node.TEXT_NODE) return node.data;
  if (
    !(node instanceof Element) ||
    node.matches(".footnote-backref, [data-m2h-decor], script, style, [aria-hidden=true]")
  ) {
    return "";
  }
  const text = Array.from(node.childNodes, noteText).join("");
  return node.matches("p, li, br, pre, tr") ? text + " " : text;
}

export function enhanceFootnotes(root, signal) {
  const refs = root.querySelectorAll('a.footnote-ref[href^="#"]');
  if (!refs.length) return;

  let timer;
  let tip;
  function hide() {
    clearTimeout(timer);
    tip?.remove();
    tip = undefined;
  }

  function show(ref) {
    const note = document.getElementById(ref.hash.slice(1));
    if (!root.contains(note) || !note?.matches(".footnotes li")) return;
    const text = noteText(note).trim();
    if (!text) return;

    tip = document.createElement("div");
    tip.className = "m2h-footnote-tooltip";
    tip.setAttribute("role", "tooltip");
    const content = document.createElement("div");
    content.textContent = text;
    tip.append(content);
    document.body.append(tip);

    const rect = ref.getBoundingClientRect();
    const center = rect.left + rect.width / 2;
    const { offsetWidth: width, offsetHeight: height } = tip;
    const left = Math.max(
      8,
      Math.min(center - width / 2, document.documentElement.clientWidth - width - 8),
    );
    const below = rect.top < height + 18;
    tip.classList.toggle("below", below);
    tip.style.left = left + "px";
    tip.style.top = (below ? rect.bottom + 10 : rect.top - height - 10) + "px";
    tip.style.setProperty("--arrow-x", Math.max(10, Math.min(width - 10, center - left)) + "px");
  }

  function schedule(ref) {
    hide();
    timer = setTimeout(() => show(ref), 200);
  }

  for (const ref of refs) {
    ref.addEventListener(
      "pointerenter",
      (event) => {
        if (event.pointerType === "mouse") schedule(ref);
      },
      { signal },
    );
    ref.addEventListener(
      "focus",
      () => {
        if (ref.matches(":focus-visible")) schedule(ref);
      },
      { signal },
    );
    for (const event of ["pointerleave", "blur", "click"]) {
      ref.addEventListener(event, hide, { signal });
    }
  }
  window.addEventListener("scroll", hide, { capture: true, signal });
  window.addEventListener("resize", hide, { signal });
  root.addEventListener(
    "keydown",
    (event) => {
      if (event.key === "Escape") hide();
    },
    { signal },
  );
  signal?.addEventListener("abort", hide, { once: true });
}
