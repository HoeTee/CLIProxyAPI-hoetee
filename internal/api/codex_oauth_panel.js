consoleRegisterRows({
  "oauth.codexCallbackHint": [
    "If the browser cannot open localhost:1455 after authorization, copy the full URL from its address bar, including everything after ?, and submit it here.",
    "授权后，如果浏览器打不开 localhost:1455，请从地址栏复制完整 URL，保留问号后的所有参数，然后粘贴到这里提交。",
    "授權後，如果瀏覽器無法開啟 localhost:1455，請從網址列複製完整 URL，保留問號後的所有參數，再貼到這裡送出。",
    "Если после авторизации браузер не открывает localhost:1455, скопируйте полный URL из адресной строки вместе со всем после ? и отправьте его здесь."
  ],
  "oauth.codexCallbackIncomplete": [
    "Paste the full callback URL from the browser address bar. It must include state and a code or an authorization error.",
    "请粘贴浏览器地址栏中的完整回调 URL。地址必须包含 state，以及 code 或授权错误。",
    "請貼上瀏覽器網址列中的完整回呼 URL。網址須包含 state，以及 code 或授權錯誤。",
    "Вставьте полный URL из адресной строки. Он должен содержать state и код или ошибку авторизации."
  ],
  "oauth.codexCallbackDifferentSession": [
    "This callback is for a different Codex sign-in. Use the authorization link from the current attempt and copy the new callback URL.",
    "此回调属于另一次 Codex 登录。请使用当前的授权链接登录，再复制新的回调 URL。",
    "此回呼屬於另一次 Codex 登入。請使用目前的授權連結登入，再複製新的回呼 URL。",
    "Этот URL относится к другой попытке входа в Codex. Используйте ссылку авторизации из текущей попытки и скопируйте новый URL."
  ],
  "oauth.codexCallbackExpired": [
    "This Codex sign-in has expired or could not be found. Start Codex sign-in again and use the new callback URL.",
    "本次 Codex 登录已过期或找不到。请重新开始 Codex 登录，并使用新的回调 URL。",
    "這次 Codex 登入已逾期或找不到。請重新開始 Codex 登入，並使用新的回呼 URL。",
    "Эта попытка входа в Codex истекла или не найдена. Начните вход снова и используйте новый URL."
  ]
});

function codexOAuthCallbackProblem(input, activeState) {
  let params;
  try {
    params = new URL(input, "http://localhost:1455/auth/callback").searchParams;
  } catch {
    return "oauth.codexCallbackIncomplete";
  }
  const state = params.get("state")?.trim();
  const hasResult = ["code", "error", "error_description"].some(key => params.get(key)?.trim());
  if (!state || !hasResult) return "oauth.codexCallbackIncomplete";
  if (state !== activeState) return "oauth.codexCallbackDifferentSession";
}

function codexOAuthSessionMessage(provider, message) {
  if (provider === "codex" && (message === "unknown or expired state" || message === "Timeout waiting for OAuth callback")) {
    return consoleText("oauth.codexCallbackExpired");
  }
  return message;
}
