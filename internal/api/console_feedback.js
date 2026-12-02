// Store message keys in the host queue so visible notices follow language changes.
function consoleNotify(key, params = {}, tone = "info") {
  const type = ["success", "warning", "error"].includes(tone) ? tone : "info";
  const identity = JSON.stringify([key, Object.entries(params).sort(), type]);
  Kc.setState(state => {
    if (state.notifications.some(item => item.consoleMessage?.identity === identity)) return state;
    return {notifications: [...state.notifications, {
      id: wc(),
      type,
      message: consoleText(key, params),
      duration: type === "warning" || type === "error" ? 10000 : 3500,
      consoleMessage: {key, params, identity}
    }]};
  });
}

function useConsoleReadNotice(error, key) {
  const previous = y.useRef(null);
  y.useEffect(() => {
    const next = error ? key : null;
    if (next && next !== previous.current) consoleNotify(next, {}, "error");
    previous.current = next;
  }, [error, key]);
}

let consoleButtonTitleObserver;

function consoleButtonHasAccessibleName(node) {
  if (node.nodeType === 3) return Boolean(node.textContent?.trim());
  if (node.nodeType !== 1 || node.getAttribute("aria-hidden") === "true" || node.hasAttribute("hidden")) return false;
  if (node.getAttribute("aria-label")?.trim() || node.getAttribute("aria-labelledby")?.trim()) return true;
  if (node.tagName === "IMG" && node.getAttribute("alt")?.trim()) return true;
  return Array.from(node.childNodes || []).some(consoleButtonHasAccessibleName);
}

function consoleRemoveButtonTitle(button) {
  if (!button?.matches?.("button[title]")) return;
  const title = button.getAttribute("title");
  if (title?.trim() && !consoleButtonHasAccessibleName(button)) button.setAttribute("aria-label", title);
  button.removeAttribute("title");
}

function consoleRemoveButtonTitles(root) {
  consoleRemoveButtonTitle(root);
  root?.querySelectorAll?.("button[title]").forEach(consoleRemoveButtonTitle);
}

function installConsoleButtonTitleSuppression() {
  if (consoleButtonTitleObserver || typeof document === "undefined" || !document.documentElement || typeof MutationObserver === "undefined") return;
  consoleRemoveButtonTitles(document.documentElement);
  consoleButtonTitleObserver = new MutationObserver(changes => {
    for (const change of changes) {
      if (change.type === "attributes") consoleRemoveButtonTitle(change.target);
      else for (const node of change.addedNodes) consoleRemoveButtonTitles(node);
    }
  });
  consoleButtonTitleObserver.observe(document.documentElement, {subtree: true, childList: true, attributes: true, attributeFilter: ["title"]});
}

installConsoleButtonTitleSuppression();
