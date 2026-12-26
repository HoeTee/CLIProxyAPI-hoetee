const quickStartStrings = [
  ["title", "Quick Start", "快速开始", "快速開始", "Быстрый старт"],
  ["description", "Choose a model and copy a runnable request for your client.", "选择模型并复制可运行的调用示例。", "選擇模型並複製可執行的呼叫範例。", "Выберите модель и скопируйте готовый запрос."],
  ["steps", "Setup steps", "接入步骤", "接入步驟", "Подключение"],
  ["keyStep", "Get a user API key", "获取用户 API Key", "取得使用者 API Key", "Получите ключ пользователя"],
  ["quotaStep", "Assign {{provider}} quota", "分配 {{provider}} 额度", "分配 {{provider}} 額度", "Назначьте квоту {{provider}}"],
  ["copyStep", "Set the endpoint and run the example", "配置地址并运行示例", "設定網址並執行範例", "Укажите адрес и запустите пример"],
  ["views", "Quick Start views", "快速开始视图", "快速開始檢視", "Разделы быстрого старта"],
  ["api", "API examples", "API 调用示例", "API 呼叫範例", "Примеры API"],
  ["client", "Client configuration", "客户端配置", "用戶端設定", "Настройка клиента"],
  ["settings", "Connection", "连接设置", "連線設定", "Подключение"],
  ["provider", "Provider", "供应商", "供應商", "Провайдер"],
  ["model", "Model ID", "模型 ID", "模型 ID", "ID модели"],
  ["operation", "API capability", "接口类型", "介面類型", "Тип API"],
  ["opChat", "Chat Completions", "对话补全", "對話補全", "Чат (Chat Completions)"],
  ["opEmbeddings", "Text Embeddings", "文本向量", "文字向量", "Текстовые эмбеддинги"],
  ["opMultimodalEmbeddings", "Multimodal Embeddings", "多模态向量", "多模態向量", "Мультимодальные эмбеддинги"],
  ["opImageGeneration", "Image Generation", "图像生成", "圖像生成", "Генерация изображений"],
  ["opVideoGeneration", "Video Tasks", "视频生成任务", "影片生成任務", "Видеозадачи"],
  ["opSpeech", "Audio Speech (TTS)", "语音合成 (TTS)", "語音合成 (TTS)", "Синтез речи (TTS)"],
  ["opTranscriptions", "Audio Transcriptions (ASR)", "语音转写 (ASR)", "語音轉寫 (ASR)", "Распознавание речи (ASR)"],
  ["opRealtime", "Realtime Audio (WebSocket)", "实时语音 (WebSocket)", "即時語音 (WebSocket)", "Аудио в реальном времени (WebSocket)"],
  ["modelPlaceholder", "Choose or enter a configured model", "选择或填写已配置的模型", "選擇或輸入已設定的模型", "Выберите или введите настроенную модель"],
  ["customModelOption", "Enter custom model ID…", "手动输入模型 ID…", "手動輸入模型 ID…", "Ввести ID модели вручную…"],
  ["customModelLabel", "Custom model ID", "自定义模型 ID", "自訂模型 ID", "Свой ID модели"],
  ["customModelPlaceholder", "Enter a configured model ID", "填写已配置的模型 ID", "輸入已設定的模型 ID", "Введите ID настроенной модели"],
  ["groupChat", "Chat", "对话", "對話", "Чат"],
  ["groupImageGeneration", "Image Generation", "图片生成", "圖片生成", "Генерация изображений"],
  ["groupVideoGeneration", "Video Generation", "视频生成", "影片生成", "Генерация видео"],
  ["groupEmbeddings", "Embeddings", "向量", "向量", "Эмбеддинги"],
  ["groupSpeech", "Speech (TTS)", "语音合成", "語音合成", "Синтез речи (TTS)"],
  ["groupTranscriptions", "Transcriptions (ASR)", "语音转写", "語音轉寫", "Распознавание речи (ASR)"],
  ["groupRealtime", "Realtime Audio", "实时语音", "即時語音", "Аудио в реальном времени"],
  ["endpointNoteEmbeddings", "OpenAI-compatible SDKs use the same Base URL ({{baseURL}}) and call /embeddings for text vectors.", "OpenAI 兼容 SDK 复用同一个 Base URL（{{baseURL}}），调用 /embeddings 获取文本向量。", "OpenAI 相容 SDK 共用同一個 Base URL（{{baseURL}}），呼叫 /embeddings 取得文字向量。", "Совместимые с OpenAI SDK используют общий Base URL ({{baseURL}}) и вызывают /embeddings для текстовых векторов."],
  ["endpointNoteEmbeddingsMultimodal", "OpenAI-compatible SDKs use the same Base URL ({{baseURL}}) and call /embeddings for text vectors. For joint text+image inputs, switch API capability above to /embeddings/multimodal.", "OpenAI 兼容 SDK 复用同一个 Base URL（{{baseURL}}）调用 /embeddings 获取文本向量；如需图文联合向量，请在上方“接口类型”切换至 /embeddings/multimodal。", "OpenAI 相容 SDK 共用同一個 Base URL（{{baseURL}}）呼叫 /embeddings 取得文字向量；如需圖文聯合向量，請在上方「介面類型」切換至 /embeddings/multimodal。", "Совместимые с OpenAI SDK используют общий Base URL ({{baseURL}}) и вызывают /embeddings для текста. Для текста и изображений переключите тип API выше на /embeddings/multimodal."],
  ["endpointNoteMultimodalEmbeddings", "Joint text+image embeddings call POST {{baseURL}}/embeddings/multimodal using the same /v1 Base URL.", "图文联合向量共用同一个 /v1 Base URL，调用 POST {{baseURL}}/embeddings/multimodal。", "圖文聯合向量共用同一個 /v1 Base URL，呼叫 POST {{baseURL}}/embeddings/multimodal。", "Мультимодальные эмбеддинги (текст+изображение) вызывают POST {{baseURL}}/embeddings/multimodal по общему Base URL /v1."],
  ["endpointNoteImage", "OpenAI-compatible image generation uses POST {{baseURL}}/images/generations.", "OpenAI 兼容图像生成接口，调用 POST {{baseURL}}/images/generations。", "OpenAI 相容圖像生成介面，呼叫 POST {{baseURL}}/images/generations。", "Совместимая с OpenAI генерация изображений использует POST {{baseURL}}/images/generations."],
  ["endpointNoteVideo", "Include a unique Idempotency-Key header when creating a task, then follow up with the returned task id:", "创建任务时必须携带唯一的 Idempotency-Key 请求头，拿到返回的任务 id 后可使用以下端点：", "建立任務時必須攜帶唯一的 Idempotency-Key 請求標頭，取得回傳的任務 id 後可使用以下端點：", "Передайте уникальный заголовок Idempotency-Key при создании задачи, затем используйте полученный id:"],
  ["videoPollHint", "Poll task status & video URL", "轮询任务状态与视频地址", "輪詢任務狀態與影片網址", "Проверить статус и URL видео"],
  ["videoCancelHint", "Cancel or delete task", "取消或删除任务", "取消或刪除任務", "Отменить или удалить задачу"],
  ["endpointNoteSpeech", "POST {{baseURL}}/audio/speech returns binary audio bytes (the example saves directly to speech.mp3).", "POST {{baseURL}}/audio/speech 返回二进制音频数据（示例会直接保存为 speech.mp3）。", "POST {{baseURL}}/audio/speech 回傳二進位音訊資料（範例會直接儲存為 speech.mp3）。", "POST {{baseURL}}/audio/speech возвращает бинарное аудио (пример сохраняет ответ в speech.mp3)."],
  ["endpointNoteTranscriptions", "POST {{baseURL}}/audio/transcriptions accepts multipart/form-data with a 16 kHz mono WAV upload.", "POST {{baseURL}}/audio/transcriptions 接收 multipart/form-data 表单，上传 16 kHz 单声道 WAV 音频文件。", "POST {{baseURL}}/audio/transcriptions 接收 multipart/form-data 表單，上傳 16 kHz 單聲道 WAV 音訊檔案。", "POST {{baseURL}}/audio/transcriptions принимает multipart/form-data с WAV-файлом 16 кГц моно."],
  ["endpointNoteRealtime", "WebSocket upgrade at GET ws(s)://.../v1/audio/realtime with an Authorization: Bearer header.", "通过 WebSocket 升级连接 GET ws(s)://.../v1/audio/realtime，并携带 Authorization: Bearer 请求头。", "透過 WebSocket 升級連線 GET ws(s)://.../v1/audio/realtime，並攜帶 Authorization: Bearer 請求標頭。", "Подключение WebSocket по GET ws(s)://.../v1/audio/realtime с заголовком Authorization: Bearer."],
  ["modelLoading", "Loading available models…", "正在读取可用模型…", "正在讀取可用模型…", "Загрузка доступных моделей…"],
  ["modelReadError", "Could not load the provider list. Retry or enter a configured model ID.", "无法读取供应商列表。请重试，或手动填写已配置的模型 ID。", "無法讀取供應商清單。請重試，或手動輸入已設定的模型 ID。", "Не удалось загрузить список провайдеров. Повторите попытку или введите ID настроенной модели."],
  ["retry", "Retry", "重试", "重試", "Повторить"],
  ["noProviders", "No providers connected. Connect a provider, then return here to choose a model and copy an example.", "尚未接入供应商。接入后返回这里，选择模型并复制调用示例。", "尚未接入供應商。接入後回到這裡，選擇模型並複製呼叫範例。", "Провайдеры ещё не подключены. Подключите провайдера и вернитесь сюда, чтобы выбрать модель и скопировать пример."],
  ["configureUpstream", "Configure an API upstream", "配置 API 上游", "設定 API 上游", "Настроить API провайдера"],
  ["noModels", "{{provider}} has no available models. Check the connection and model settings.", "{{provider}} 暂无可用模型。请检查连接和模型设置。", "{{provider}} 暫無可用模型。請檢查連線和模型設定。", "У провайдера {{provider}} нет доступных моделей. Проверьте подключение и настройки моделей."],
  ["requiredModel", "Choose or enter the model ID to generate an example.", "选择或填写模型 ID 后生成示例。", "選擇或輸入模型 ID 後產生範例。", "Укажите ID модели, чтобы получить пример."],
  ["invalidModel", "Use a model ID without control characters.", "模型 ID 不能包含控制字符。", "模型 ID 不可包含控制字元。", "ID модели не должен содержать управляющих символов."],
  ["baseHint", "Always enter the shared gateway /v1 Base URL (for example http://127.0.0.1:8317/v1). The Request endpoint below automatically appends the exact path for the selected capability (/chat/completions, /embeddings, /embeddings/multimodal, /images/generations, /video/tasks, /audio/speech, /audio/transcriptions, or /audio/realtime). The prefilled management address is unverified.", "请统一填写网关共享的 /v1 Base URL（例如 http://127.0.0.1:8317/v1）。下方的“请求端点”会根据当前模型的接口类型自动拼接对应路径（/chat/completions、/embeddings、/embeddings/multimodal、/images/generations、/video/tasks、/audio/speech、/audio/transcriptions 或 /audio/realtime）。预填的管理页面地址未经验证。", "請統一填寫閘道共用的 /v1 Base URL（例如 http://127.0.0.1:8317/v1）。下方的「請求端點」會依目前模型的介面類型自動拼接對應路徑（/chat/completions、/embeddings、/embeddings/multimodal、/images/generations、/video/tasks、/audio/speech、/audio/transcriptions 或 /audio/realtime）。預填的管理頁面網址未經驗證。", "Всегда указывайте общий Base URL шлюза /v1 (например, http://127.0.0.1:8317/v1). Поле «Адрес запроса» ниже автоматически добавляет нужный путь для выбранного интерфейса (/chat/completions, /embeddings, /embeddings/multimodal, /images/generations, /video/tasks, /audio/speech, /audio/transcriptions или /audio/realtime). Подставленный адрес панели не проверялся."],
  ["invalidBase", "Enter an HTTP or HTTPS Base URL without credentials, a query, a fragment or a request endpoint.", "填写 HTTP 或 HTTPS Base URL，去掉凭据、查询参数、片段和具体接口路径。", "填寫 HTTP 或 HTTPS Base URL，移除憑證、查詢參數、片段及具體端點路徑。", "Введите Base URL HTTP или HTTPS без учётных данных, параметров, фрагмента или пути запроса."],
  ["endpoint", "Request endpoint", "请求端点", "請求端點", "Адрес запроса"],
  ["stream", "Stream responses", "流式返回", "串流回傳", "Потоковый ответ"],
  ["connectionHelp", "Find your API address", "如何填写 API 地址", "如何填寫 API 網址", "Как найти адрес API"],
  ["addressHelp", "On the server, use http://127.0.0.1:8317/v1. On your computer, use an exposed model API or the local port of an SSH tunnel. Your reverse proxy must route /v1.", "在服务器上可用 http://127.0.0.1:8317/v1。从自己电脑调用时，填写已配置的模型 API 公网地址或 SSH 隧道的本地端口。反向代理需转发 /v1。", "在伺服器上可用 http://127.0.0.1:8317/v1。從自己的電腦呼叫時，填寫已設定的模型 API 公開網址或 SSH 通道的本機連接埠。反向代理需轉送 /v1。", "На сервере используйте http://127.0.0.1:8317/v1. На своём компьютере укажите внешний адрес API или локальный порт SSH-туннеля. Прокси должен перенаправлять /v1."],
  ["languages", "Example language", "示例语言", "範例語言", "Язык примера"],
  ["streamHelp", "The example prints SSE events as they arrive.", "示例会实时输出收到的 SSE 事件。", "範例會即時輸出收到的 SSE 事件。", "Пример выводит события SSE по мере поступления."],
  ["copy", "Copy", "复制", "複製", "Копировать"],
  ["download", "Download", "下载", "下載", "Скачать"],
  ["copied", "Copied to clipboard.", "已复制到剪贴板。", "已複製到剪貼簿。", "Скопировано в буфер обмена."],
  ["copyFailed", "Clipboard unavailable. Select the code and copy it manually.", "无法访问剪贴板，请选中代码并手动复制。", "無法存取剪貼簿，請選取程式碼並手動複製。", "Буфер обмена недоступен. Выделите и скопируйте код вручную."],
  ["downloadReady", "Download prepared.", "已生成下载文件。", "已產生下載檔案。", "Файл подготовлен к скачиванию."],
  ["clientChatOnly", "WorkBuddy / CodeBuddy models.json only supports Chat Completions models. Switch to API examples for this capability.", "WorkBuddy / CodeBuddy 的 models.json 仅适用于对话补全（Chat Completions）模型。请切换到“API 调用示例”查看当前接口的调用方式。", "WorkBuddy / CodeBuddy 的 models.json 僅適用於對話補全（Chat Completions）模型。請切換到「API 呼叫範例」查看目前介面的呼叫方式。", "Файл models.json для WorkBuddy / CodeBuddy поддерживает только модели Chat Completions. Переключитесь на «Примеры API» для этого интерфейса."],
  ["protocol", "Protocol details", "协议说明", "通訊協定說明", "Подробности протокола"],
  ["chatDetail", "Send the model ID shown in the gateway model list to /v1/chat/completions.", "使用网关模型列表中显示的模型 ID 调用 /v1/chat/completions。", "使用閘道模型清單中顯示的模型 ID 呼叫 /v1/chat/completions。", "Отправьте ID модели из списка шлюза на /v1/chat/completions."],
  ["embeddingsDetail", "All capabilities share the same /v1 Base URL. Send text strings to /v1/embeddings, or switch to /v1/embeddings/multimodal for joint text and image inputs.", "所有接口共用同一个 /v1 Base URL。纯文本向量请调用 /v1/embeddings；多模态图文联合向量可切换到 /v1/embeddings/multimodal。", "所有介面共用同一個 /v1 Base URL。純文字向量請呼叫 /v1/embeddings；多模態圖文聯合向量可切換到 /v1/embeddings/multimodal。", "Все интерфейсы используют общий Base URL /v1. Отправляйте тексты на /v1/embeddings или переключитесь на /v1/embeddings/multimodal для текста и изображений."],
  ["multimodalEmbeddingsDetail", "Send an array of typed text or image_url parts to /v1/embeddings/multimodal. For plain text batches, you can also switch to /v1/embeddings.", "向 /v1/embeddings/multimodal 发送包含 text 或 image_url 类型的数组。若仅需纯文本向量，也可切换到 /v1/embeddings。", "向 /v1/embeddings/multimodal 傳送包含 text 或 image_url 類型的陣列。若僅需純文字向量，也可切換到 /v1/embeddings。", "Отправляйте массив элементов text или image_url на /v1/embeddings/multimodal. Для обычного текста можно переключиться на /v1/embeddings."],
  ["imageDetail", "Send the configured public model ID and prompt to /v1/images/generations using the shared /v1 Base URL.", "使用同一个 /v1 Base URL 向 /v1/images/generations 发送已配置的公开模型 ID 和提示词。", "使用同一個 /v1 Base URL 向 /v1/images/generations 傳送已設定的公開模型 ID 與提示詞。", "Отправьте публичный ID модели и промпт на /v1/images/generations по общему Base URL /v1."],
  ["videoDetail", "Video generation is asynchronous: include a unique Idempotency-Key header on POST /v1/video/tasks, then poll GET /v1/video/tasks/{id} with the returned task ID.", "视频生成为异步任务：POST /v1/video/tasks 必须携带唯一的 Idempotency-Key 请求头，随后使用返回的任务 ID 轮询 GET /v1/video/tasks/{id}。", "影片生成為非同步任務：POST /v1/video/tasks 必須攜帶唯一的 Idempotency-Key 請求標頭，隨後使用回傳的任務 ID 輪詢 GET /v1/video/tasks/{id}。", "Генерация видео асинхронна: передайте уникальный заголовок Idempotency-Key в POST /v1/video/tasks, затем опрашивайте GET /v1/video/tasks/{id} по ID задачи."],
  ["speechDetail", "POST /v1/audio/speech returns binary audio bytes (mp3, wav, pcm, or opus). Save the response body directly to a file rather than printing it as UTF-8 text.", "POST /v1/audio/speech 返回二进制音频数据（支持 mp3、wav、pcm、opus），请将响应体直接写入音频文件，不要按文本输出。", "POST /v1/audio/speech 回傳二進位音訊資料（支援 mp3、wav、pcm、opus），請將回應內容直接寫入音訊檔案，不要以文字輸出。", "POST /v1/audio/speech возвращает бинарное аудио (mp3, wav, pcm или opus). Сохраните тело ответа в файл вместо вывода в консоль."],
  ["transcriptionsDetail", "POST /v1/audio/transcriptions expects multipart/form-data with model and a 16 kHz mono PCM16 WAV file (up to 60 seconds) in the file field.", "POST /v1/audio/transcriptions 需要使用 multipart/form-data 上传 model 字段以及 16 kHz 单声道 PCM16 格式的 WAV 文件（最长 60 秒）到 file 字段。", "POST /v1/audio/transcriptions 需要使用 multipart/form-data 上傳 model 欄位以及 16 kHz 單聲道 PCM16 格式的 WAV 檔案（最長 60 秒）到 file 欄位。", "POST /v1/audio/transcriptions принимает multipart/form-data с полем model и WAV-файлом 16 кГц моно PCM16 (до 60 с) в поле file."],
  ["realtimeDetail", "Connect over WebSocket (ws:// or wss://) to /v1/audio/realtime with model and max_duration_ms query parameters and an Authorization: Bearer header. Stream 16 kHz mono PCM16 binary frames, then send {\"type\":\"finish\"}.", "通过 WebSocket（ws:// 或 wss://）连接 /v1/audio/realtime，携带 model 和 max_duration_ms 查询参数以及 Authorization: Bearer 请求头。发送 16 kHz 单声道 PCM16 二进制音频帧后，发送 {\"type\":\"finish\"} 结束会话。", "透過 WebSocket（ws:// 或 wss://）連線 /v1/audio/realtime，攜帶 model 與 max_duration_ms 查詢參數以及 Authorization: Bearer 請求標頭。傳送 16 kHz 單聲道 PCM16 二進位音訊幀後，傳送 {\"type\":\"finish\"} 結束工作階段。", "Подключитесь по WebSocket (ws:// или wss://) к /v1/audio/realtime с параметрами model и max_duration_ms и заголовком Authorization: Bearer. Отправьте бинарные фреймы PCM16 16 кГц моно, затем {\"type\":\"finish\"}."],
  ["unavailableMissingRate", "{{count}} additional configured model(s) are currently unavailable (no verified rate in the official rate table): {{preview}}.", "另有 {{count}} 个已配置模型暂不可调用（缺少官方费率表中已验证的费率）：{{preview}}。", "另有 {{count}} 個已設定模型暫不可呼叫（缺少官方費率表中已驗證的費率）：{{preview}}。", "Ещё {{count}} настроенных моделей временно недоступны (нет подтверждённого тарифа в официальной таблице): {{preview}}."],
  ["unavailableMissingRateAll", "{{count}} configured model(s) are currently unavailable (no verified rate in the official rate table): {{preview}}.", "当前 {{count}} 个已配置模型暂不可调用（缺少官方费率表中已验证的费率）：{{preview}}。", "目前 {{count}} 個已設定模型暫不可呼叫（缺少官方費率表中已驗證的費率）：{{preview}}。", "Сейчас {{count}} настроенных моделей временно недоступны (нет подтверждённого тарифа в официальной таблице): {{preview}}."],
  ["unavailableNotRegistered", "{{count}} additional configured model(s) are not currently registered: {{preview}}.", "另有 {{count}} 个已配置模型尚未注册，暂不可调用：{{preview}}。", "另有 {{count}} 個已設定模型尚未註冊，暫不可呼叫：{{preview}}。", "Ещё {{count}} настроенных моделей сейчас не зарегистрированы и недоступны: {{preview}}."],
  ["unavailableNotRegisteredAll", "{{count}} configured model(s) are not currently registered: {{preview}}.", "当前 {{count}} 个已配置模型尚未注册，暂不可调用：{{preview}}。", "目前 {{count}} 個已設定模型尚未註冊，暫不可呼叫：{{preview}}。", "Сейчас {{count}} настроенных моделей не зарегистрированы и недоступны: {{preview}}."],
  ["unavailableShowAll", "Show all {{count}} unavailable models", "查看全部 {{count}} 个暂不可调用的模型", "檢視全部 {{count}} 個暫不可呼叫的模型", "Показать все {{count}} недоступных моделей"],
  ["viewOfficialRates", "View official rates", "查看官方费率", "檢視官方費率", "Официальные тарифы"],
  ["manageModels", "Manage models", "管理模型", "管理模型", "Управление моделями"],
];

consoleRegister(Object.fromEntries(["en", "zh-CN", "zh-TW", "ru"].map((locale, index) => [locale,
  Object.fromEntries(quickStartStrings.map(row => ["quick." + row[0], row[index + 1]]))])));

const quickStartLanguages = [
  {id: "curl", label: "curl", filename: "request.sh"},
  {id: "python", label: "Python", filename: "request.py"},
  {id: "typescript", label: "TypeScript", filename: "request.ts"},
  {id: "go", label: "Go", filename: "request.go"},
];

const quickStartCustomModelValue = "__custom__";

const quickStartModalityOrder = [
  "chat",
  "image-generation",
  "video-generation",
  "embeddings",
  "speech",
  "transcriptions",
  "realtime",
];

const quickStartOperationMeta = {
  "chat": {path: "/chat/completions", labelKey: "opChat", groupKey: "groupChat", detailKey: "chatDetail"},
  "embeddings": {path: "/embeddings", labelKey: "opEmbeddings", groupKey: "groupEmbeddings", detailKey: "embeddingsDetail"},
  "multimodal-embeddings": {path: "/embeddings/multimodal", labelKey: "opMultimodalEmbeddings", groupKey: "groupEmbeddings", detailKey: "multimodalEmbeddingsDetail"},
  "image-generation": {path: "/images/generations", labelKey: "opImageGeneration", groupKey: "groupImageGeneration", detailKey: "imageDetail"},
  "video-generation": {path: "/video/tasks", labelKey: "opVideoGeneration", groupKey: "groupVideoGeneration", detailKey: "videoDetail"},
  "speech": {path: "/audio/speech", labelKey: "opSpeech", groupKey: "groupSpeech", detailKey: "speechDetail"},
  "transcriptions": {path: "/audio/transcriptions", labelKey: "opTranscriptions", groupKey: "groupTranscriptions", detailKey: "transcriptionsDetail"},
  "realtime": {path: "/audio/realtime", labelKey: "opRealtime", groupKey: "groupRealtime", detailKey: "realtimeDetail"},
};

function quickStartGroupModels(providerRow, models) {
  const buckets = new Map();
  for (const id of models) {
    const ops = quickStartModelOperations(providerRow, id);
    const primary = ops[0] === "multimodal-embeddings" ? "embeddings" : ops[0];
    const bucket = buckets.get(primary);
    if (bucket) {
      bucket.push(id);
    } else {
      buckets.set(primary, [id]);
    }
  }
  const ordered = [];
  for (const op of quickStartModalityOrder) {
    const items = buckets.get(op);
    if (items && items.length) {
      ordered.push({operation: op, groupKey: (quickStartOperationMeta[op] || quickStartOperationMeta.chat).groupKey, models: items});
      buckets.delete(op);
    }
  }
  for (const [op, items] of buckets.entries()) {
    if (items.length) {
      ordered.push({operation: op, groupKey: (quickStartOperationMeta[op] || quickStartOperationMeta.chat).groupKey, models: items});
    }
  }
  return {grouped: ordered.length > 1, groups: ordered};
}

function quickStartNormalizeOperation(raw) {
  const value = String(raw || "").trim().toLowerCase();
  switch (value) {
    case "chat":
      return "chat";
    case "embedding":
    case "embeddings":
      return "embeddings";
    case "multimodal-embeddings":
      return "multimodal-embeddings";
    case "image-generation":
    case "image-edit":
    case "images":
      return "image-generation";
    case "video-generation":
      return "video-generation";
    case "speech":
      return "speech";
    case "transcription":
    case "transcriptions":
      return "transcriptions";
    case "realtime":
    case "realtime-audio":
      return "realtime";
    default:
      return "chat";
  }
}

function quickStartModelOperations(providerRow, model) {
  const target = String(model || "").trim();
  if (!target) return ["chat"];
  const matchedRoutes = (providerRow?.credentials ?? [])
    .filter(cred => !cred.disabled)
    .flatMap(cred => cred.model_routes ?? [])
    .filter(route => route && route.public === target);
  const explicit = matchedRoutes.flatMap(route => route.operations ?? []);
  if (explicit.length) return [...new Set(explicit.map(quickStartNormalizeOperation))];
  const probe = matchedRoutes.map(route => String(route.upstream || "").trim()).filter(Boolean).join(" ") || target;
  if (/embedding/i.test(probe)) {
    return /vision|multimodal/i.test(probe) ? ["embeddings", "multimodal-embeddings"] : ["embeddings"];
  }
  if (/seedream|dall-e|imagen|imagine/i.test(probe)) return ["image-generation"];
  if (/seedance|sora|veo/i.test(probe)) return ["video-generation"];
  if (/tts|speech/i.test(probe)) return ["speech"];
  if (/realtime/i.test(probe)) return ["realtime"];
  if (/asr|whisper|transcri/i.test(probe)) return ["transcriptions"];
  return ["chat"];
}

function quickStartBase(rawBase) {
  const input = rawBase.trim();
  const absolute = /^https?:\/\/([^/]+)/i.exec(input);
  if (!absolute || absolute[1].includes("@") || /[?#\\\p{Cc}]/u.test(input)) return null;
  let url;
  try { url = new URL(input); } catch { return null; }
  if (!url.hostname || url.username || url.password) return null;
  const path = url.pathname.replace(/\/+$/, "").replace(/[\[\]{}]/g, char => "%" + char.charCodeAt(0).toString(16).toUpperCase());
  if (/\/(?:chat\/completions|responses|models|embeddings(?:\/multimodal)?|images\/(?:generations|edits)|video\/tasks|audio\/(?:speech|transcriptions|realtime)|management\.html|v0\/management)$/.test(path)) return null;
  return url.origin + (path.endsWith("/v1") ? path : path + "/v1");
}

function quickStartRequest(providerID, rawBase, model, useStream, operation = "chat") {
  const op = quickStartNormalizeOperation(operation);
  if (!providerID && !model) return {operation: op, error: "requiredModel"};
  const baseURL = quickStartBase(rawBase);
  if (!baseURL) return {operation: op, error: "invalidBase"};
  const wsBaseURL = baseURL.replace(/^http/i, "ws");
  const trimmedModel = model.trim();
  const isChat = op === "chat";
  const isRealtime = op === "realtime";
  const method = isRealtime ? "GET" : "POST";
  const endpoint = isRealtime
    ? wsBaseURL + "/audio/realtime" + (trimmedModel ? "?model=" + encodeURIComponent(trimmedModel) + "&max_duration_ms=10000" : "")
    : baseURL + quickStartOperationMeta[op].path;
  const supportsStream = isChat;
  const supportsClientConfig = isChat;
  if (!trimmedModel) {
    return {baseURL, endpoint, method, operation: op, supportsStream, supportsClientConfig, error: "requiredModel"};
  }
  if (/[\p{Cc}\p{Cs}]/u.test(trimmedModel)) {
    return {baseURL, endpoint, method, operation: op, supportsStream, supportsClientConfig, error: "invalidModel"};
  }
  switch (op) {
    case "embeddings":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Embeddings", stream: false, supportsStream: false, supportsClientConfig: false,
        body: {model: trimmedModel, input: "Hello world"},
        headers: {"Content-Type": "application/json", Accept: "application/json"},
        multipart: false, binaryOutput: "",
      };
    case "multimodal-embeddings":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Multimodal Embeddings", stream: false, supportsStream: false, supportsClientConfig: false,
        body: {model: trimmedModel, input: [{type: "text", text: "Hello world"}]},
        headers: {"Content-Type": "application/json", Accept: "application/json"},
        multipart: false, binaryOutput: "",
      };
    case "image-generation":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Image Generation", stream: false, supportsStream: false, supportsClientConfig: false,
        body: {model: trimmedModel, prompt: "A minimalist ceramic cup on a wooden desk"},
        headers: {"Content-Type": "application/json", Accept: "application/json"},
        multipart: false, binaryOutput: "",
      };
    case "video-generation":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Video Tasks", stream: false, supportsStream: false, supportsClientConfig: false,
        body: {model: trimmedModel, content: [{type: "text", text: "A calm ocean wave at sunrise"}], resolution: "720p"},
        headers: {"Content-Type": "application/json", Accept: "application/json", "Idempotency-Key": "video-task-example-001"},
        multipart: false, binaryOutput: "",
      };
    case "speech":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Audio Speech (TTS)", stream: false, supportsStream: false, supportsClientConfig: false,
        body: {model: trimmedModel, input: "Hello from CLIProxyAPI.", voice: "zh_female_vv_uranus_bigtts", response_format: "mp3"},
        headers: {"Content-Type": "application/json", Accept: "audio/mpeg"},
        multipart: false, binaryOutput: "speech.mp3",
      };
    case "transcriptions":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Audio Transcriptions (ASR)", stream: false, supportsStream: false, supportsClientConfig: false,
        body: null,
        headers: {Accept: "application/json"},
        multipart: true, binaryOutput: "",
      };
    case "realtime":
      return {
        baseURL, endpoint, method, operation: op, model: trimmedModel,
        protocol: "Realtime Audio (WebSocket)", stream: false, supportsStream: false, supportsClientConfig: false,
        body: null,
        headers: {},
        multipart: false, binaryOutput: "",
      };
    default: {
      const stream = Boolean(useStream);
      const body = {
        model: trimmedModel, messages: [{role: "user", content: "Hello"}], stream,
        ...(stream ? {stream_options: {include_usage: true}} : {}),
      };
      const headers = {"Content-Type": "application/json", Accept: stream ? "text/event-stream" : "application/json"};
      return {
        baseURL, endpoint, method, operation: "chat", model: trimmedModel,
        protocol: "Chat Completions", stream, supportsStream: true, supportsClientConfig: true,
        body, headers, multipart: false, binaryOutput: "",
      };
    }
  }
}

function quickStartShellQuote(value) {
  return "'" + value.replace(/'/g, "'\"'\"'") + "'";
}

function quickStartExample(language, spec) {
  if (spec.error || !spec.endpoint) return "";
  const endpoint = JSON.stringify(spec.endpoint);
  const headers = Object.entries(spec.headers || {});
  const quote = quickStartShellQuote;

  if (spec.operation === "realtime") {
    const realtimePrograms = {
      curl: () => [
        '# Realtime audio uses WebSocket (requires websocat or another WebSocket client).',
        'websocat \\',
        '  -H "Authorization: Bearer YOUR_API_KEY" \\',
        '  ' + quote(spec.endpoint),
      ],
      python: () => [
        'import asyncio',
        'import json',
        'import websockets',
        '',
        'async def main():',
        '    uri = ' + endpoint,
        '    headers = {"Authorization": "Bearer YOUR_API_KEY"}',
        '    async with websockets.connect(uri, additional_headers=headers) as ws:',
        '        print(await ws.recv())',
        '        # Send 16 kHz mono PCM16 binary frames, then finish:',
        '        # await ws.send(pcm_bytes)',
        '        await ws.send(json.dumps({"type": "finish"}))',
        '        async for message in ws:',
        '            print(message)',
        '',
        'asyncio.run(main())',
      ],
      typescript: () => [
        'import { WebSocket } from "ws";',
        '',
        'const socket = new WebSocket(' + endpoint + ', {',
        '  headers: { Authorization: "Bearer YOUR_API_KEY" },',
        '});',
        'socket.on("message", data => {',
        '  console.log(data.toString());',
        '});',
        'socket.on("open", () => {',
        '  // Send 16 kHz mono PCM16 binary frames, then finish:',
        '  // socket.send(pcmBuffer);',
        '  socket.send(JSON.stringify({ type: "finish" }));',
        '});',
      ],
      go: () => [
        'package main',
        '',
        'import (',
        '\t"fmt"',
        '\t"net/http"',
        '\t"os"',
        '',
        '\t"github.com/gorilla/websocket"',
        ')',
        '',
        'func main() {',
        '\tif err := run(); err != nil {',
        '\t\tfmt.Fprintln(os.Stderr, err)',
        '\t\tos.Exit(1)',
        '\t}',
        '}',
        '',
        'func run() error {',
        '\theaders := http.Header{"Authorization": {"Bearer YOUR_API_KEY"}}',
        '\tconn, _, err := websocket.DefaultDialer.Dial(' + endpoint + ', headers)',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\tdefer func() { _ = conn.Close() }()',
        '\t// Send 16 kHz mono PCM16 binary frames, then send {"type":"finish"}.',
        '\tif err := conn.WriteJSON(map[string]string{"type": "finish"}); err != nil {',
        '\t\treturn err',
        '\t}',
        '\tfor {',
        '\t\t_, message, err := conn.ReadMessage()',
        '\t\tif err != nil {',
        '\t\t\treturn err',
        '\t\t}',
        '\t\tfmt.Println(string(message))',
        '\t}',
        '}',
      ],
    };
    return realtimePrograms[language]().join("\n") + "\n";
  }

  if (spec.multipart) {
    const modelLiteral = JSON.stringify(spec.model);
    const multipartPrograms = {
      curl: () => [
        '',
        'curl -X POST --fail-with-body \\',
        '  ' + quote(spec.endpoint) + ' \\',
        '  -H "Authorization: Bearer YOUR_API_KEY" \\',
        ...headers.map(([name, value]) => '  -H ' + quote(name + ': ' + value) + ' \\'),
        '  --form-string ' + quote('model=' + spec.model) + ' \\',
        '  -F \'file=@sample.wav;type=audio/wav\'',
      ],
      python: () => [
        'import requests',
        '',
        'with open("sample.wav", "rb") as audio_file:',
        '    with requests.post(',
        '        ' + endpoint + ',',
        '        data={"model": ' + modelLiteral + '},',
        '        files={"file": ("sample.wav", audio_file, "audio/wav")},',
        '        headers={',
        '            "Authorization": "Bearer YOUR_API_KEY",',
        ...headers.map(([name, value]) => '            ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
        '        },',
        '        allow_redirects=False,',
        '    ) as response:',
        '        if not 200 <= response.status_code < 300:',
        '            raise SystemExit(f"HTTP {response.status_code}: {response.text}")',
        '        print(response.text)',
      ],
      typescript: () => [
        'import { openAsBlob } from "node:fs";',
        'import { stdout } from "node:process";',
        '',
        'const form = new FormData();',
        'form.append("model", ' + modelLiteral + ');',
        'form.append("file", await openAsBlob("sample.wav", { type: "audio/wav" }), "sample.wav");',
        '',
        'const response: Response = await fetch(' + endpoint + ', {',
        '  method: "POST",',
        '  redirect: "manual",',
        '  headers: {',
        '    Authorization: "Bearer YOUR_API_KEY",',
        ...headers.map(([name, value]) => '    ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
        '  },',
        '  body: form,',
        '});',
        'if (!response.ok) {',
        '  throw new Error("HTTP " + response.status + ": " + await response.text());',
        '}',
        'stdout.write(await response.text());',
      ],
      go: () => [
        'package main',
        '',
        'import (',
        '\t"bytes"',
        '\t"fmt"',
        '\t"io"',
        '\t"mime/multipart"',
        '\t"net/http"',
        '\t"os"',
        ')',
        '',
        'func main() {',
        '\tif err := run(); err != nil {',
        '\t\tfmt.Fprintln(os.Stderr, err)',
        '\t\tos.Exit(1)',
        '\t}',
        '}',
        '',
        'func run() error {',
        '\tvar body bytes.Buffer',
        '\twriter := multipart.NewWriter(&body)',
        '\tif err := writer.WriteField("model", ' + modelLiteral + '); err != nil {',
        '\t\treturn err',
        '\t}',
        '\tpart, err := writer.CreateFormFile("file", "sample.wav")',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\taudio, err := os.Open("sample.wav")',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\tdefer func() { _ = audio.Close() }()',
        '\tif _, err := io.Copy(part, audio); err != nil {',
        '\t\treturn err',
        '\t}',
        '\tif err := writer.Close(); err != nil {',
        '\t\treturn err',
        '\t}',
        '\trequest, err := http.NewRequest(http.MethodPost, ' + endpoint + ', &body)',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\trequest.Header.Set("Authorization", "Bearer YOUR_API_KEY")',
        ...headers.map(([name, value]) => '\trequest.Header.Set(' + JSON.stringify(name) + ', ' + JSON.stringify(value) + ')'),
        '\trequest.Header.Set("Content-Type", writer.FormDataContentType())',
        '\tclient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {',
        '\t\treturn http.ErrUseLastResponse',
        '\t}}',
        '\tresponse, err := client.Do(request)',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\tdefer func() { _ = response.Body.Close() }()',
        '\tif response.StatusCode < 200 || response.StatusCode >= 300 {',
        '\t\tfmt.Fprintln(os.Stderr, response.Status)',
        '\t\t_, _ = io.Copy(os.Stderr, response.Body)',
        '\t\treturn fmt.Errorf("request failed")',
        '\t}',
        '\t_, err = io.Copy(os.Stdout, response.Body)',
        '\treturn err',
        '}',
      ],
    };
    return multipartPrograms[language]().join("\n") + "\n";
  }

  const body = JSON.stringify(spec.body);
  const bodyLiteral = JSON.stringify(body);
  // ASCII JSON survives command-line code pages when Bash invokes Windows curl.
  const shellBody = body.replace(/[\u007f-\uffff]/g, char => "\\u" + char.charCodeAt(0).toString(16).padStart(4, "0"));
  const binaryFile = spec.binaryOutput || "";
  const binaryLiteral = JSON.stringify(binaryFile);
  const videoComment = spec.operation === "video-generation"
    ? "The response returns a task id; poll GET " + spec.baseURL + "/video/tasks/{id} for status and video URL (or DELETE to cancel)."
    : "";

  const programs = {
    curl: () => [
      ...(videoComment ? ["# " + videoComment] : ['']),
      'curl -X POST --fail-with-body' + (spec.stream ? ' --no-buffer' : '') + ' \\',
      '  ' + quote(spec.endpoint) + ' \\',
      '  -H "Authorization: Bearer YOUR_API_KEY" \\',
      ...headers.map(([name, value]) => '  -H ' + quote(name + ': ' + value) + ' \\'),
      ...(binaryFile
        ? ['  -d ' + quote(shellBody) + ' \\', '  -o ' + quote(binaryFile) + ' && echo ' + quote("Saved " + binaryFile)]
        : ['  -d ' + quote(shellBody)]),
    ],
    python: () => [
      ...(videoComment ? ["# " + videoComment] : []),
      'import requests',
      '',
      'with requests.post(',
      '    ' + endpoint + ',',
      '    data=' + bodyLiteral + '.encode("utf-8"),',
      '    headers={',
      '        "Authorization": "Bearer YOUR_API_KEY",',
      ...headers.map(([name, value]) => '        ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
      '    },',
      '    allow_redirects=False,',
      ...(spec.stream ? ['    stream=True,'] : []),
      ') as response:',
      '    if not 200 <= response.status_code < 300:',
      '        raise SystemExit(f"HTTP {response.status_code}: {response.text}")',
      ...(binaryFile ? [
        '    with open(' + binaryLiteral + ', "wb") as output:',
        '        output.write(response.content)',
        '    print("Saved " + ' + binaryLiteral + ')',
      ] : spec.stream ? [
        '    for line in response.iter_lines(decode_unicode=True):',
        '        print(line if isinstance(line, str) else line.decode("utf-8"), flush=True)',
      ] : ['    print(response.text)']),
    ],
    typescript: () => [
      ...(videoComment ? ["// " + videoComment] : []),
      ...(binaryFile ? ['import { writeFile } from "node:fs/promises";'] : []),
      'import { stdout } from "node:process";',
      '',
      '',
      'const response: Response = await fetch(' + endpoint + ', {',
      '  method: "POST",',
      '  redirect: "manual",',
      '  headers: {',
      '    Authorization: "Bearer YOUR_API_KEY",',
      ...headers.map(([name, value]) => '    ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
      '  },',
      '  body: ' + bodyLiteral + ',',
      '});',
      'if (!response.ok) {',
      '  throw new Error("HTTP " + response.status + ": " + await response.text());',
      '}',
      ...(binaryFile ? [
        'await writeFile(' + binaryLiteral + ', Buffer.from(await response.arrayBuffer()));',
        'stdout.write("Saved " + ' + binaryLiteral + ' + "\\n");',
      ] : spec.stream ? [
        'if (!response.body) throw new Error("Missing response stream");',
        'const reader = response.body.getReader();',
        'while (true) {',
        '  const { done, value } = await reader.read();',
        '  if (done) break;',
        '  stdout.write(value);',
        '}',
      ] : ['stdout.write(await response.text());']),
    ],
    go: () => [
      ...(videoComment ? ["// " + videoComment] : []),
      'package main',
      '',
      'import (',
      '\t"fmt"',
      '\t"io"',
      '\t"net/http"',
      '\t"os"',
      '\t"strings"',
      ')',
      '',
      'func main() {',
      '\tif err := run(); err != nil {',
      '\t\tfmt.Fprintln(os.Stderr, err)',
      '\t\tos.Exit(1)',
      '\t}',
      '}',
      '',
      'func run() error {',
      '\tbody := strings.NewReader(' + bodyLiteral + ')',
      '\trequest, err := http.NewRequest(http.MethodPost, ' + endpoint + ', body)',
      '\tif err != nil {',
      '\t\treturn err',
      '\t}',
      '\trequest.Header.Set("Authorization", "Bearer YOUR_API_KEY")',
      ...headers.map(([name, value]) => '\trequest.Header.Set(' + JSON.stringify(name) + ', ' + JSON.stringify(value) + ')'),
      '\tclient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {',
      '\t\treturn http.ErrUseLastResponse',
      '\t}}',
      '\tresponse, err := client.Do(request)',
      '\tif err != nil {',
      '\t\treturn err',
      '\t}',
      '\tdefer func() { _ = response.Body.Close() }()',
      '\tif response.StatusCode < 200 || response.StatusCode >= 300 {',
      '\t\tfmt.Fprintln(os.Stderr, response.Status)',
      '\t\t_, _ = io.Copy(os.Stderr, response.Body)',
      '\t\treturn fmt.Errorf("request failed")',
      '\t}',
      ...(binaryFile ? [
        '\tdata, err := io.ReadAll(response.Body)',
        '\tif err != nil {',
        '\t\treturn err',
        '\t}',
        '\tif err := os.WriteFile(' + binaryLiteral + ', data, 0o600); err != nil {',
        '\t\treturn err',
        '\t}',
        '\tfmt.Println("Saved " + ' + binaryLiteral + ')',
        '\treturn nil',
      ] : ['\t_, err = io.Copy(os.Stdout, response.Body)', '\treturn err']),
      '}',
    ],
  };
  return programs[language]().join("\n") + "\n";
}

function quickStartClientConfig(spec, providerID, providerName = providerID) {
  if (spec.error || !spec.endpoint || !spec.supportsClientConfig) return "";
  const provider = providerName;
  return JSON.stringify({models: [{id: spec.model, name: provider + " · " + spec.model, vendor: provider,
    url: spec.endpoint, apiKey: "YOUR_API_KEY", supportsToolCall: true}], availableModels: [spec.model]}, null, 2) + "\n";
}

function quickStartDefaultModel(providerID, models, providerRow) {
  const list = Array.isArray(models) ? models : [];
  const callable = list.filter(model => !/(?:^|[-/])auto-review(?:$|[-/])/.test(model));
  const candidates = callable.length ? callable : list;
  const codex = providerID === "codex" || String(providerID || "").startsWith("codex-pool-");
  if (codex) {
    const preferred = candidates.find(model => model === "gpt-6.2-sol" || model.endsWith("-gpt-6.2-sol")) ||
      candidates.find(model => /(?:^|-)gpt-/.test(model));
    if (preferred) return preferred;
  }
  if (providerRow) {
    const chatModel = candidates.find(model => quickStartModelOperations(providerRow, model).includes("chat"));
    if (chatModel) return chatModel;
  }
  return candidates[0] || "";
}

function quickStartFormatUnavailablePreview(items, limit = 5) {
  const names = (items ?? []).map(item => String(item?.public || item?.upstream || "").trim()).filter(Boolean);
  if (!names.length) return {names: [], preview: "", overflow: 0};
  const overflow = Math.max(0, names.length - limit);
  const shown = names.slice(0, limit).join(", ");
  return {names, preview: overflow > 0 ? shown + " +" + overflow : shown, overflow};
}

function PanelQuickStart() {
  const h = y.createElement;
  useConsoleLocale();
  const t = (key, params) => consoleText("quick." + key, params);
  const connected = Om(state => state.connectionStatus) === "connected";
  const configuredBase = Om(state => state.apiBase);
  const inventory = usePanelRead(panelOverviewPath, connected);
  const location = dr();
  const navigate = mr();
  const [selection, setSelection] = y.useState(location.state?.quickStart ?? {});
  const [view, setView] = y.useState("api");
  const [languageID, setLanguageID] = y.useState("curl");
  const [stream, setStream] = y.useState(false);
  const [baseInput, setBaseInput] = y.useState(() => {
    const origin = (configuredBase || window.location.origin).replace(/\/v0\/management\/?$/, "");
    return quickStartBase(origin) || origin;
  });

  const directory = inventory.data?.providers;
  const providers = Array.isArray(directory) ? directory : [];
  const providerRow = providers.find(row => row.id === selection.provider) ||
    providers.find(row => row.credentials?.some(item => !item.disabled && item.models?.length)) || providers[0];
  const providerID = providerRow?.id || "";
  const providerName = providerRow?.name || providerID;
  const credentials = providerRow?.credentials ?? [];
  const managePath = credentials.length && credentials.every(item => item.kind === "oauth") ? "/auth-files" : "/ai-providers";
  const models = [...new Set(credentials
    .filter(row => !row.disabled).flatMap(row => row.models ?? []))].sort();
  const unavailableModels = (providerRow?.unavailable_models ?? []).filter(item => item && (item.public || item.upstream));
  const missingRateModels = unavailableModels.filter(item => item.reason === "missing_verified_rate");
  const otherUnavailableModels = unavailableModels.filter(item => item.reason !== "missing_verified_rate");
  const missingRatePreview = quickStartFormatUnavailablePreview(missingRateModels);
  const otherUnavailablePreview = quickStartFormatUnavailablePreview(otherUnavailableModels);
  const allUnavailableNames = quickStartFormatUnavailablePreview(unavailableModels).names;
  const hasModelChoices = models.length > 0;
  const modelCatalog = quickStartGroupModels(providerRow, models);
  const defaultModel = quickStartDefaultModel(providerID, models, providerRow);
  const isClient = view === "client";
  const custom = selection.custom;
  const restored = selection.provider === providerID && models.includes(selection.model);
  const model = custom?.model ?? (restored ? selection.model : defaultModel);
  const modelSelectValue = custom ? quickStartCustomModelValue : model;
  const operations = quickStartModelOperations(providerRow, model);
  const selectedOperation = custom ? custom.operation : restored && selection.operation;
  const operation = operations.includes(selectedOperation) ? selectedOperation : operations[0];
  const spec = quickStartRequest(providerID, baseInput, model, !isClient && stream, operation);
  const language = quickStartLanguages.find(row => row.id === languageID);
  const filename = isClient ? "models.json" : language.filename;
  const content = isClient ? quickStartClientConfig(spec, providerID, providerName || "CLIProxyAPI") : quickStartExample(languageID, spec);
  const invalidBase = spec.error === "invalidBase";
  const operationMeta = quickStartOperationMeta[spec.operation] || quickStartOperationMeta.chat;
  const formatTag = spec.operation === "realtime" ? "WebSocket"
    : spec.binaryOutput ? "MP3"
    : spec.multipart ? "multipart/form-data"
    : spec.stream ? "SSE" : "JSON";

  const endpointNote = (() => {
    if (!spec.baseURL || spec.operation === "chat") return "";
    switch (spec.operation) {
      case "embeddings":
        return t(operations.includes("multimodal-embeddings")
          ? "endpointNoteEmbeddingsMultimodal"
          : "endpointNoteEmbeddings", {baseURL: spec.baseURL});
      case "multimodal-embeddings":
        return t("endpointNoteMultimodalEmbeddings", {baseURL: spec.baseURL});
      case "image-generation":
        return t("endpointNoteImage", {baseURL: spec.baseURL});
      case "video-generation":
        return t("endpointNoteVideo");
      case "speech":
        return t("endpointNoteSpeech", {baseURL: spec.baseURL});
      case "transcriptions":
        return t("endpointNoteTranscriptions", {baseURL: spec.baseURL});
      case "realtime":
        return t("endpointNoteRealtime");
      default:
        return "";
    }
  })();

  // Only catalog selections belong in history. Keep typed model IDs and addresses local.
  function select(provider, model, operation) {
    const quickStart = {provider, model, operation};
    setSelection(quickStart);
    navigate(location.pathname + location.search, {
      replace: true, state: {...location.state, quickStart},
    });
  }

  function setCustom(model, operation) {
    setSelection({provider: providerID, custom: {model, operation}});
  }

  y.useEffect(() => {
    if (!connected || typeof window === "undefined" || typeof window.addEventListener !== "function") return;
    const onProvidersUpdated = () => {
      if (typeof inventory.refresh === "function") void inventory.refresh();
    };
    window.addEventListener("console:providers-updated", onProvidersUpdated);
    return () => {
      window.removeEventListener("console:providers-updated", onProvidersUpdated);
    };
  }, [connected, inventory.refresh]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(content);
      consoleNotify("quick.copied", {}, "success");
    } catch {
      consoleNotify("quick.copyFailed", {}, "error");
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([content], {type: "text/plain;charset=utf-8"}));
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    consoleNotify("quick.downloadReady", {}, "success");
  }

  const oauth = h(Yi, {to: "/oauth", className: "console-button console-connect-oauth"}, consoleText("oauth.connect"));
  let description = t("description");
  let action = oauth;
  if (inventory.pending && !inventory.data) {
    description = t("modelLoading");
    action = null;
  } else if (inventory.error || !Array.isArray(directory)) {
    description = t("modelReadError");
    action = h("button", {type: "button", className: "console-button", disabled: !connected || inventory.pending,
      onClick: () => void inventory.refresh()}, t("retry"));
  } else if (!providerRow) {
    description = t("noProviders");
    action = h("nav", {className: "quick-start-connections", "aria-label": t("settings")}, oauth,
      h(Yi, {to: "/ai-providers", className: "console-button"}, t("configureUpstream")));
  } else if (!hasModelChoices) {
    description = t("noModels", {provider: providerName});
    action = !unavailableModels.length && h(Yi, {to: managePath, className: "console-button"}, t("manageModels"));
  }

  return h("div", {className: E9.page + " console-page quick-start"},
    h("header", {className: "console-page-header quick-start-header"}, h("div", null,
      h("h1", null, t("title")), h("p", {className: "console-subtitle", role: "status"}, description)), action),
    hasModelChoices && h("ol", {className: "quick-start-steps", "aria-label": t("steps")},
      h("li", null, h(Yi, {to: "/clients"}, t("keyStep"))),
      providerRow.unit && h("li", null, h(Yi, {to: quotaProviderURL(providerID, {view: "users"})},
        t("quotaStep", {provider: providerName}))),
      h("li", null, h("span", null, t("copyStep")))),
    h("nav", {className: "console-tabs quick-start-tabs", "aria-label": t("views")},
      ["api", "client"].map(id => h("button", {key: id, type: "button", "aria-pressed": view === id, onClick: () => setView(id)}, t(id)))),
    h("div", {className: "quick-start-grid"},
      h("section", {className: "console-section quick-start-settings", "aria-label": t("settings")},
        h("h2", null, t("settings")),
        providerRow && h("label", {className: "console-field"}, t("provider"),
          h("select", {value: providerID, onChange: event => select(event.target.value)},
            providers.map(({id, name}) => h("option", {key: id, value: id}, name || id)))),
        hasModelChoices
          ? h("div", {className: "console-field quick-start-model-field"},
            h("label", {htmlFor: "quick-start-model-select"}, t("model")),
            h("select", {
              id: "quick-start-model-select",
              value: modelSelectValue,
              onChange: event => {
                const next = event.target.value;
                if (next === quickStartCustomModelValue) setCustom("");
                else select(providerID, next);
              },
            },
              modelCatalog.grouped
                ? modelCatalog.groups.map(group => h("optgroup", {key: group.operation, label: t(group.groupKey)},
                  group.models.map(id => h("option", {key: id, value: id}, id))))
                : models.map(id => h("option", {key: id, value: id}, id)),
              h("option", {key: quickStartCustomModelValue, value: quickStartCustomModelValue}, t("customModelOption"))),
            custom && h("input", {
              id: "quick-start-custom-model",
              className: "quick-start-custom-model",
              value: model,
              placeholder: t("customModelPlaceholder"),
              "aria-label": t("customModelLabel"),
              spellCheck: false,
              "aria-invalid": spec.error === "invalidModel" || undefined,
              onChange: event => setCustom(event.target.value),
            }))
          : h("label", {className: "console-field"}, t("model"),
            h("input", {
              value: model,
              placeholder: t("customModelPlaceholder"),
              spellCheck: false,
              "aria-invalid": spec.error === "invalidModel" || undefined,
              onChange: event => setCustom(event.target.value),
            })),
        unavailableModels.length > 0 && h("div", {className: "quick-start-unavailable-models", role: "status"},
          missingRatePreview.names.length > 0 && h("p", {className: "quick-start-unavailable-text"},
            t(hasModelChoices ? "unavailableMissingRate" : "unavailableMissingRateAll", {
              count: missingRatePreview.names.length,
              preview: missingRatePreview.preview,
            })),
          otherUnavailablePreview.names.length > 0 && h("p", {className: "quick-start-unavailable-text"},
            t(hasModelChoices ? "unavailableNotRegistered" : "unavailableNotRegisteredAll", {
              count: otherUnavailablePreview.names.length,
              preview: otherUnavailablePreview.preview,
            })),
          allUnavailableNames.length > 5 && h("details", {className: "quick-start-unavailable-more"},
            h("summary", null, t("unavailableShowAll", {count: allUnavailableNames.length})),
            h("ul", {className: "quick-start-unavailable-list"},
              allUnavailableNames.map(name => h("li", {key: name}, h("code", null, name))))),
          h("div", {className: "quick-start-unavailable-links"},
            missingRatePreview.names.length > 0 && h(Yi, {
              to: quotaProviderURL(providerID),
            }, t("viewOfficialRates")),
            h(Yi, {to: managePath}, t("manageModels")))),
        operations.length > 1
          ? h("label", {className: "console-field"}, t("operation"),
            h("select", {value: operation, onChange: event => custom
              ? setCustom(model, event.target.value)
              : select(providerID, model, event.target.value)},
              operations.map(op => {
                const meta = quickStartOperationMeta[op] || quickStartOperationMeta.chat;
                return h("option", {key: op, value: op}, t(meta.labelKey) + " (/v1" + meta.path + ")");
              })))
          : h("div", {className: "console-field"}, h("span", null, t("operation")),
            h("div", {className: "quick-start-operation-value"},
              h("span", null, t(operationMeta.labelKey)),
              h("code", null, "/v1" + operationMeta.path))),
        h("label", {className: "console-field"}, "API Base URL",
          h("input", {type: "url", value: baseInput, spellCheck: false, "aria-invalid": invalidBase || undefined,
            "aria-describedby": invalidBase ? "quick-base-hint quick-base-error" : "quick-base-hint",
            onChange: event => setBaseInput(event.target.value)})),
        h("p", {id: "quick-base-hint", className: "console-help"}, t("baseHint")),
        invalidBase && h("p", {className: "console-inline-error", id: "quick-base-error"}, t("invalidBase")),
        spec.endpoint && h("div", {className: "quick-start-endpoint"},
          h("span", {className: "quick-start-endpoint-label console-help"}, t("endpoint")),
          h("div", {className: "quick-start-endpoint-row"},
            h("span", {className: "quick-start-method", "data-method": spec.method || "POST"}, spec.method || "POST"),
            h("code", {className: "quick-start-endpoint-url"}, spec.endpoint)),
          endpointNote && h("p", {className: "quick-start-endpoint-note"}, endpointNote),
          spec.operation === "video-generation" && spec.baseURL && h("ul", {className: "quick-start-followup-list"},
            h("li", null,
              h("span", {className: "quick-start-method", "data-method": "GET"}, "GET"),
              h("code", null, spec.baseURL + "/video/tasks/{id}"),
              h("span", {className: "quick-start-followup-hint"}, t("videoPollHint"))),
            h("li", null,
              h("span", {className: "quick-start-method", "data-method": "DELETE"}, "DELETE"),
              h("code", null, spec.baseURL + "/video/tasks/{id}"),
              h("span", {className: "quick-start-followup-hint"}, t("videoCancelHint"))))),
        !isClient && spec.supportsStream && h("label", {className: "quick-start-stream"},
          h("input", {type: "checkbox", checked: stream, onChange: event => setStream(event.target.checked)}), t("stream")),
        h("details", {className: "console-diagnostics quick-start-details"},
          h("summary", null, t("connectionHelp")), h("p", {className: "console-help"}, t("addressHelp")),
          h("code", null, "ssh -N -L 18317:127.0.0.1:8317 user@server"), " → ", h("code", null, "http://127.0.0.1:18317/v1"))),
      h("section", {className: "console-section quick-start-example", "aria-label": t(view)},
        h("div", {className: "quick-start-example-header"},
          isClient ? h("h2", null, "WorkBuddy / CodeBuddy") : h("div", {className: "quick-start-languages", role: "group", "aria-label": t("languages")},
            quickStartLanguages.map(row => h("button", {key: row.id, type: "button", className: "console-button",
              "aria-pressed": row.id === languageID, onClick: () => setLanguageID(row.id)}, row.label))),
          h("div", {className: "quick-start-actions"},
            h("button", {type: "button", className: "console-primary", disabled: !content, onClick: copy}, t("copy")),
            h("button", {type: "button", className: "console-button", disabled: !content, onClick: download}, t("download")))),
        content ? h("div", {className: "quick-start-code"},
          h("div", {className: "quick-start-code-header"},
            h("code", null, isClient ? ".codebuddy/" + filename : filename),
            !isClient && h("span", {className: "console-help"}, spec.protocol + " · " + formatTag)),
          h("pre", {tabIndex: 0, "aria-label": filename}, h("code", null, content)),
          !isClient && (languageID === "typescript" || spec.stream) && h("footer", {className: "quick-start-code-footer"},
            languageID === "typescript" && h("span", {className: "console-help"}, "Node.js 22.18+"),
            spec.stream && h("span", {className: "console-help"}, t("streamHelp")))) :
          h("div", {className: "console-empty quick-start-empty", role: "status"}, t(spec.error || "clientChatOnly")),
        h("details", {className: "console-diagnostics quick-start-details"},
          h("summary", null, t("protocol")), h("p", {className: "console-help"}, t(operationMeta.detailKey))))));
}
