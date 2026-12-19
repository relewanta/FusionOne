// Telegram-compatible formatting only. A detached template never becomes live;
// nodes and attributes are reconstructed rather than filtering dangerous strings.
export function sanitizeRichText(input) {
  const template = document.createElement("template");
  template.innerHTML = String(input || "");
  const output = document.createElement("div"),
    allowed = new Set([
      "B",
      "STRONG",
      "I",
      "EM",
      "U",
      "S",
      "DEL",
      "CODE",
      "PRE",
      "A",
      "BR",
    ]),
    drop = new Set([
      "SCRIPT",
      "STYLE",
      "IFRAME",
      "OBJECT",
      "EMBED",
      "SVG",
      "MATH",
      "FORM",
      "INPUT",
      "BUTTON",
      "IMG",
      "VIDEO",
      "AUDIO",
      "LINK",
      "BASE",
      "TEMPLATE",
    ]);
  function append(node, target) {
    if (node.nodeType === Node.TEXT_NODE) {
      target.appendChild(document.createTextNode(node.textContent));
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE || drop.has(node.tagName)) return;
    let destination = target;
    if (allowed.has(node.tagName)) {
      const element = document.createElement(node.tagName.toLowerCase());
      if (node.tagName === "A") {
        try {
          const url = new URL(node.getAttribute("href") || "");
          if (["https:", "http:", "tg:", "mailto:"].includes(url.protocol)) {
            element.setAttribute("href", url.href);
            element.setAttribute("target", "_blank");
            element.setAttribute("rel", "noopener noreferrer");
          }
        } catch {}
      }
      if (node.tagName !== "A" || element.hasAttribute("href")) {
        target.appendChild(element);
        destination = element;
      }
    }
    for (const child of node.childNodes) append(child, destination);
  }
  for (const node of template.content.childNodes) append(node, output);
  return output.innerHTML;
}
