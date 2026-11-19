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
