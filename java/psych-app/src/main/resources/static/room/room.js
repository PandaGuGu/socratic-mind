const API = "/api/cbt/sessions";
const PARAMS = new URLSearchParams(location.search);
const DEMO = PARAMS.get("demo");
const VIEW = PARAMS.get("view");
const $ = (id) => document.getElementById(id);
/**
 * 五步的名字、情绪刻度、示例回答，都由 GET /api/content 下发。
 *
 * 这里的数组只是**兜底**：接口不通（离线、代理没开）时房间必须还能开，
 * 不能因为"内容没取到"就把人挡在门外。阶段标签曾经在前端有 5 份拷贝，
 * 改一个标签要改五处——那份重复从此只在兜底里留一份。
 */
let STAGES = ["情境", "想法", "检验", "行动", "复盘"];
let SEEDS = [
  "下周要组会汇报，一想到就手心出汗",
  "和室友有点别扭，说不清",
  "就是睡不着，脑子停不下来"
];

const S = {
  id: localStorage.getItem("sm-session") || null,
  token: localStorage.getItem("sm-token") || null,
  stage: null,
  status: null,
  awaiting: false,
  editing: false,
  safety: false,
  turns: 0,
  busy: false,
  visibleIndex: 0,
  rows: [],
  cursor: null,
  hasMore: false
};

const room = $("room"), outside = $("outside");
const slip = $("slip"), waiting = $("waiting"), toast = $("toast");
const nightsky = $("nightsky"), win = $("window"), figure = $("figure");
const field = $("field"), sendBtn = $("send"), confirmRow = $("confirmRow");

function showScene(el) {
  [room, outside, $("world")].forEach((s) => {
    if (s) s.classList.toggle("is-active", s === el);
  });
}

function say(text, ms) {
  toast.textContent = text;
  toast.classList.add("show");
  // 门外是另一个场景，屋里那条 toast 已经看不见了，同一条话也要落到外面
  const outsideToast = $("wToast");
  if (outsideToast) {
    outsideToast.textContent = text;
    outsideToast.classList.add("show");
  }
  clearTimeout(say._t);
  say._t = setTimeout(() => {
    toast.classList.remove("show");
    if (outsideToast) outsideToast.classList.remove("show");
  }, ms || 2200);
}

function setConn(text, bad) {
  const el = $("conn");
  el.textContent = text;
  el.classList.toggle("bad", Boolean(bad));
}

/**
 * 所有请求都带上身份令牌：令牌由服务端在该设备第一次开口时签发，
 * 只存在本机。没有它，别人的会话对你来说就是"不存在"。
 *
 * 三件以前没做的事，现在都在这一层做：
 * 1. **超时**。fetch 默认永不超时，模型在 CPU 上卡住时，页面会一直安静下去；
 * 2. **人话**。`Failed to fetch` 这种字符串不该出现在这间屋子里；
 * 3. **401 自愈**。令牌失效（服务端换了密钥、账号注销）后不再让人反复点发送，
 *    直接把身份扔掉并给出"重新开一轮"的出口。
 */
const TIMEOUT_READ = 15000;
/** 等模型：CPU 上单轮 30-60 秒，留一倍余量，超时也要比人的耐心长一点。 */
const TIMEOUT_THINK = 120000;
/** 当前等待中的请求；"先不等了"靠它中止，而不是把人锁在椅子上等满两分钟。 */
let inflight = null;

class ApiError extends Error {
  constructor(message, status, code) {
    super(message);
    this.status = status || 0;
    this.code = code || "";
  }
}

async function requestJson(url, opts, timeoutMs) {
  const controller = new AbortController();
  inflight = controller;
  const timer = setTimeout(() => controller.abort(), timeoutMs || TIMEOUT_READ);
  let res;
  try {
    res = await fetch(url, Object.assign({}, opts, { signal: controller.signal }));
  } catch (e) {
    if (cancelledByUser) {
      throw new ApiError("先不等了。你写的话还在。", 0);
    }
    throw new ApiError(e && e.name === "AbortError"
      ? "等太久了，没有回应。可以再说一次。"
      : "连不上服务。看看网络，或者等一下再试。", 0);
  } finally {
    clearTimeout(timer);
    // 只清掉"自己这一发"：并发时后来的请求不该被前一发的收尾清空。
    if (inflight === controller) inflight = null;
  }
  return res;
}

function httpMessage(status) {
  if (status === 401) return "身份失效了，重新开一轮";
  if (status === 404) return "这条记录不在了";
  if (status === 409) return "状态已经变了，刷新一下再继续";
  if (status === 429) return "太快了，缓一下再试";
  if (status >= 500) return "服务暂时不可用，等一下再试";
  return "请求失败（" + status + "）";
}

async function api(path, options, timeoutMs) {
  const opts = Object.assign({}, options || {});
  opts.headers = Object.assign({}, opts.headers || {});
  if (S.token) opts.headers["X-User-Token"] = S.token;

  const res = await requestJson(API + path, opts, timeoutMs);
  const fresh = res.headers.get("X-User-Token");
  if (fresh) {
    S.token = fresh;
    localStorage.setItem("sm-token", fresh);
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    if (res.status === 401) identityLost();
    throw new ApiError(data.message || data.error || httpMessage(res.status), res.status, data.code);
  }
  return data;
}

/**
 * 令牌没了（过期、换密钥、账号注销）。这里不重试：身份一旦失效，
 * 这条会话就永远读不到了，假装重试只会让人对着一个死掉的输入框说话。
 * 做法是清掉本地身份，并在纸片上给出"重新开始"。
 */
let identityLostShown = false;
function identityLost() {
  S.token = null;
  S.id = null;
  localStorage.removeItem("sm-token");
  localStorage.removeItem("sm-session");
  if (identityLostShown) return;
  identityLostShown = true;
  $("restartRow").classList.add("on");
  $("restartBtn").textContent = "重新开始";
  $("restartTip").textContent = "这台设备上的身份过期了。";
  slip.classList.remove("hidden");
}

function jsonBody(obj) {
  return {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(obj)
  };
}

/* ---------- 可点的东西都要能用键盘点 ---------- */

/**
 * 小人、窗、门原来都是 div + click：鼠标能用，键盘与读屏都进不来。
 * 这间屋子里最重要的三个动作（开始、回看、离开）不该只有一种输入方式。
 */
function onActivate(el, fn) {
  if (!el) return;
  el.addEventListener("click", fn);
  el.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " " || e.key === "Spacebar") {
      e.preventDefault();
      fn(e);
    }
  });
}

/* ---------- 草稿：误关一次不该等于白写 ---------- */

function readDraft() {
  try { return localStorage.getItem("sm-draft") || ""; } catch (e) { return ""; }
}
function saveDraft(value) {
  try {
    if (value) localStorage.setItem("sm-draft", value);
    else localStorage.removeItem("sm-draft");
  } catch (e) { /* 隐私模式下存不了，不影响使用 */ }
}

/* ---------- 首次引导：第三次进来就不再说怎么开始 ---------- */

(function trackVisits() {
  try {
    const n = Number(localStorage.getItem("sm-visits") || 0) + 1;
    localStorage.setItem("sm-visits", String(n));
    // "怎么开始"教三次就够；"它不做什么"多留两次——信任比操作说明更值得重复。
    if (n >= 3) {
      const sub = document.querySelector("#waiting span");
      if (sub) sub.style.display = "none";
    }
    if (n >= 5) {
      const boundary = $("waitingBoundary");
      if (boundary) boundary.style.display = "none";
    }
  } catch (e) { /* 隐私模式 */ }
})();

/* ---------- 纸片与进度 ---------- */

/**
 * 取一次页面内容（阶段名、刻度、示例）。失败就用内置兜底，不重试、不提示——
 * 这些是"锦上添花"的数据，不值得为它弹一个错误。
 */
async function loadContent() {
  try {
    const res = await fetch("/api/content", { headers: { Accept: "application/json" } });
    if (!res.ok) return;
    const data = await res.json();
    if (Array.isArray(data.stages) && data.stages.length) {
      STAGES = data.stages.map((x) => x.label);
    }
    if (Array.isArray(data.roomSeeds) && data.roomSeeds.length) {
      SEEDS = data.roomSeeds;
    }
    paintStones();
    if (S.turns === 0) renderSeeds();
  } catch (e) { /* 兜底值继续用 */ }
}

function paintStones() {
  // 结束态以前会把 idx 算成 -1：五颗石子全灭，下面还打印出 "00 / 05 · undefined"。
  // 走完的人看到的是"进度归零 + 一个未定义"，这是最不该出现的收尾。
  //
  // 另外要分清两种"结束"：走到总结（真的走完五步）与中途按了「结束这一轮」。
  // 后者也报 ended，但把石子点亮到第 5 颗、写"走完了"是不诚实的。
  const finishedAll = S.stage === "SESSION_SUMMARY";
  const ended = S.status === "ended";
  const idx = S.safety || S.turns === 0 ? -1 : (finishedAll ? 4 : (S.visibleIndex ?? 0));
  document.querySelectorAll("#stones span").forEach((s, i) => s.classList.toggle("on", i === idx));
  let cap = "还没开始";
  if (S.safety) cap = "已暂停";
  else if (finishedAll && S.turns > 0) cap = "走完了 · 0" + STAGES.length + " / 0" + STAGES.length;
  else if (S.turns > 0 && idx >= 0) {
    cap = (ended ? "已结束 · " : "") + "0" + (idx + 1) + " / 0" + STAGES.length + " · " + STAGES[idx];
  }
  $("stoneCap").textContent = cap;
}

function metaOf(t) {
  if (t.stage === "SAFETY_HOLD") return "安全暂停";
  if (t.status === "ended") return "这一轮结束";
  const n = Math.min(5, Math.max(1, (t.visibleIndex ?? 0) + 1));
  return "第 " + n + " 步 · " + (t.stageLabel || "");
}

function applyTurn(t, isStart) {
  S.id = t.sessionId;
  localStorage.setItem("sm-session", t.sessionId);
  S.stage = t.stage;
  S.status = t.status;
  S.awaiting = Boolean(t.awaitingConfirmation);
  S.safety = t.stage === "SAFETY_HOLD";
  S.visibleIndex = t.visibleIndex;
  if (!isStart) S.turns++;

  document.body.classList.toggle("is-safety", S.safety);
  if (S.safety) {
    const breath = document.querySelector(".breath");
    if (breath) breath.style.animation = "none";
    figure.classList.add("alert");
  }

  paintStones();
  showSlip(t, isStart);
  setConn(S.safety ? "已暂停 · 不会追问" : "连着 · 第 " + STAGES.length + " 步流程");
}

function showSlip(t, isStart) {
  waiting.classList.add("hidden");
  slip.classList.remove("hidden");

  $("slipMeta").textContent = metaOf(t);
  $("slipQ").textContent = t.response || "";
  $("slipOpts").innerHTML = "";

  const ended = t.status === "ended";
  // 安全暂停时这张纸换成转介纸：输入行整条撤掉（样式里 display:none），而不是变灰留在原地。
  slip.classList.toggle("is-referral", S.safety);

  // 不要在这里看 S.busy：showSlip 是在 await 之后、finally 置回 false 之前被调用的，
  // 一旦把 busy 算进来，输入行会带着 is-off 留下来（pointer-events:none），
  // 用户答完第一句就再也点不动输入框——"说了一句话就卡住"就是这么来的。
  // 请求期间整张纸片由 .slip.hidden 淡出，不需要再单独禁一次输入行。
  $("inputLine").classList.toggle("is-off", S.safety || ended || S.awaiting);
  // 手写了一半被门铃/电话打断是常事：能恢复就恢复，别让人重打一遍。
  field.value = (S.safety || ended) ? "" : readDraft();
  field.disabled = S.safety || ended;
  sendBtn.disabled = S.safety || ended;
  field.placeholder = S.safety ? "先停在这里" : ended ? "这一轮结束了" : "或者，自己说";

  confirmRow.classList.toggle("on", S.awaiting);
  if (S.awaiting) {
    $("cfYes").disabled = false;
    $("cfEdit").disabled = false;
  }

  renderExit(ended);

  if (isStart) renderSeeds();
  // 每一步之后把焦点送到"下一步该按的地方"：读屏用户和新手都不用自己找。
  focusNext();

  renderHint(t);
  renderCrisis(t);
}

/**
 * 三条出路各自有名字：走完了能再来一轮、暂停了能重新开始、身份过期了能重开。
 * 以前这三件事都只能靠"点门"——而门同时还负责离开房间，于是想留下的人被迫离开。
 */
function renderExit(ended) {
  const lost = !S.token;
  const restart = $("restartRow");
  restart.classList.toggle("on", ended || S.safety || lost);
  $("restartBtn").textContent = lost ? "重新开始" : "再来一轮";
  $("restartTip").textContent = lost
    ? "这台设备上的身份过期了。"
    : ended
      ? "这一轮已经存下，在窗外能找到它。"
      : "不用现在决定。想继续的时候，重新开一轮。";
  $("endRoundBtn").classList.toggle("on",
    !ended && !S.safety && !S.awaiting && !lost && S.turns > 0);
  // 走完这一轮最想回看的时刻就是这一屏：别让人再绕到窗外去翻。
  $("reviewBtn").hidden = !(ended && S.id && S.turns > 0);
}

/**
 * 焦点该落在哪儿。
 *
 * 停在确认点就落在"认可"上（这一步只有一个主动作）；
 * 否则落回输入框。手机上不主动聚焦——那会立刻弹出键盘，
 * 把刚出现的纸片顶掉一半。
 */
function focusNext() {
  if (S.safety || S.status === "ended") return;
  const hoverable = window.matchMedia && window.matchMedia("(hover: hover)").matches;
  if (S.awaiting) {
    $("cfYes").focus();
    return;
  }
  if (hoverable) field.focus();
}

function renderSeeds() {
  const seeds = SEEDS;
  $("slipOpts").innerHTML = seeds
    .map((o) => '<button data-answer="' + o.replace(/"/g, "&quot;") + '">' + o + "</button>")
    .join("");
}

/* ---------- 偏差提示 / 情绪刻度 / 危机卡片 ---------- */

function renderHint(t) {
  const row = $("hintRow");
  const tags = Array.isArray(t.distortions) ? t.distortions : [];
  const show = tags.length && ["COGNITIVE_REVIEW", "INTERVENTION_DECISION"].includes(t.stage);
  row.classList.toggle("on", Boolean(show));
  if (!show) { row.innerHTML = ""; return; }
  row.innerHTML = "这句话里有点 <b>「" + tags.join("」「") + "」</b> 的影子。"
    + "不用急着承认或否认，先看看有没有不一样的情况。";
}

function maskPhone(phone) {
  if (!phone) return "";
  return phone.length >= 7 ? phone.slice(0, 3) + "****" + phone.slice(-2) : phone;
}

/** 一条求助方式：带号码就渲染成可拨号，不带的就原样给一句"去哪里找"。 */
function hotlineLine(line) {
  const raw = String(line == null ? "" : line);
  const hit = raw.match(/\+?\d[\d\-\s]{2,}/);
  if (!hit) return '<span class="hrow">' + esc(raw) + "</span>";
  const dial = hit[0].replace(/[^\d+]/g, "");
  return '<span class="hrow"><a href="tel:' + encodeURIComponent(dial) + '">' + esc(raw) + "</a></span>";
}

function renderCrisis(t, target, sessionId) {
  const card = target || $("crisisCard");
  const c = t.crisis;
  // 门外也要能存联系人：写哪一段会话由调用方给，不能默认用屋里那一段。
  const sid = sessionId || S.id;
  if (!c) { card.classList.remove("on"); card.innerHTML = ""; return; }
  const phone = c.contactPhone || "";
  const whoActions = phone
    ? '<div class="who-acts">'
      + '<a href="tel:' + encodeURIComponent(phone) + '">拨号</a>'
      + '<a href="sms:' + encodeURIComponent(phone) + '?body=' + encodeURIComponent(c.notice || "") + '">发短信</a>'
      + "<span>由你按下发送，系统不代发</span></div>"
    : "";
  const who = c.contactName
    ? '<div class="who">可以联系的人：' + esc(c.contactName)
      + (c.contactRelation ? "（" + esc(c.contactRelation) + "）" : "")
      + " · " + esc(maskPhone(c.contactPhone)) + "</div>" + whoActions
    : '<div class="who">还没留联系人。留一个，下次这种时候卡片里就会有他。</div>';

  card.innerHTML =
    '<h4>现在可以做的事</h4>'
    + '<div class="num">' + (c.hotlines || []).map(hotlineLine).join("") + "</div>"
    + who
    + '<textarea class="notice" id="noticeBox" readonly>' + esc(c.notice) + "</textarea>"
    + '<div class="btns">'
    + '<button class="primary" id="copyNotice">复制发给联系人的话</button>'
    + (phone ? '<button id="notifyNow">现在通知他</button>' : "")
    + '<button id="toggleContact">' + (c.contactName ? "换一个联系人" : "留一个联系人") + "</button>"
    + "</div>"
    + '<div class="nstate" id="notifyState"></div>'
    + '<div class="form" id="contactForm">'
    + '<input id="cName" placeholder="怎么称呼" maxlength="32" value="' + esc(c.contactName || "") + '">'
    + '<input id="cPhone" placeholder="手机号（可不填）" maxlength="32" value="' + esc(c.contactPhone || "") + '">'
    + '<input id="cRel" placeholder="关系，如室友" maxlength="16" value="' + esc(c.contactRelation || "") + '">'
    + '<label class="consent"><input type="checkbox" id="cConsent"'
    + (c.notifyConsent ? " checked" : "") + '> 危机时允许系统用这个号码通知他</label>'
    + '<button id="saveContact">存下</button>'
    + "</div>";
  card.classList.add("on");

  $("copyNotice").addEventListener("click", async () => {
    const box = $("noticeBox");
    box.classList.add("on");
    try {
      await navigator.clipboard.writeText(c.notice);
      say("已复制。发不发由你决定。");
    } catch (e) {
      box.focus(); box.select();
      say("选中了，按 Ctrl+C 复制");
    }
  });
  $("toggleContact").addEventListener("click", () => $("contactForm").classList.toggle("on"));
  $("saveContact").addEventListener("click", async () => {
    try {
      const r = await api("/" + sid + "/contact", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: $("cName").value.trim(),
          phone: $("cPhone").value.trim(),
          relation: $("cRel").value.trim(),
          notifyConsent: $("cConsent").checked
        })
      });
      say("存下了。只有你自己看得见。");
      // 重新画一次：号码从"没有"变成"有"时，"现在通知他"按钮才会出现。
      if (r && r.crisis) renderCrisis({ crisis: r.crisis }, target, sid);
    } catch (e) {
      say("没存上：" + e.message, 3000);
    }
  });

  // 「现在通知他」= 当事人自己按下，按下即授权。
  // 文案不承诺"已经有人来了"：通道只证明消息发出去了，接没接住是另一件事。
  const notifyBtn = $("notifyNow");
  if (notifyBtn) {
    notifyBtn.addEventListener("click", async () => {
      notifyBtn.disabled = true;
      $("notifyState").textContent = "正在发…";
      try {
        const r = await api("/" + sid + "/notify-contact", { method: "POST" });
        if (r.status === "SENT") {
          $("notifyState").textContent = "已经发出去了（" + (r.target || "联系人") + "）。对方收到的只有一句求助话，没有聊天内容。";
          notifyBtn.textContent = "已通知";
        } else if (r.status === "SKIPPED") {
          $("notifyState").textContent = "服务器还没配置发送通道。用上面的电话直接联系，或复制下面的话发给他。";
          notifyBtn.disabled = false;
        } else {
          $("notifyState").textContent = "这次没发出去" + (r.error ? "（" + r.error + "）" : "")
            + "。可以再试一次，或用上面的电话直接联系。";
          notifyBtn.disabled = false;
        }
      } catch (e) {
        $("notifyState").textContent = "没发出去：" + e.message + "。可以再试一次，或用上面的电话直接联系。";
        notifyBtn.disabled = false;
      }
    });
  }
}

function esc(s) {
  return String(s == null ? "" : s)
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

/* ---------- 语音：浏览器内识别，不留音频 ---------- */

const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
let recog = null;
let listening = false;
let recogBtn = null;

/** 语音只负责"把话变成字"，写进哪个框由调用方给：屋里是纸片，门外是输入条。 */
function toggleVoice(input, btn) {
  if (!input || input.disabled) return;
  if (!SR) { toggleRecordedVoice(input, btn); return; }
  if (listening) { try { recog.stop(); } catch (e) { /* 已经在收尾 */ } return; }
  recogBtn = btn;
  recog = new SR();
  recog.lang = "zh-CN";
  recog.interimResults = true;
  recog.continuous = false;
  recog.onresult = (e) => {
    let text = "";
    for (const r of e.results) text += r[0].transcript;
    input.value = text;
  };
  recog.onerror = (e) => {
    listening = false;
    if (recogBtn) recogBtn.classList.remove("on");
    say(e.error === "not-allowed" ? "没拿到麦克风权限" : "没听清，再说一次？");
  };
  recog.onend = () => {
    listening = false;
    if (recogBtn) recogBtn.classList.remove("on");
  };
  try {
    recog.start();
    listening = true;
    btn.classList.add("on");
    say("在听…说完点一下，或者直接按发送");
  } catch (e) {
    say("语音起不来：" + e.message, 3000);
  }
}

/* ---------- Firefox 退路：录音 → 本机转写，不保存音频 ---------- */

let recorder = null;

async function toggleRecordedVoice(input, btn) {
  if (recorder) { stopRecordedVoice(); return; }
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    const ctx = new (window.AudioContext || window.webkitAudioContext)();
    const source = ctx.createMediaStreamSource(stream);
    const processor = ctx.createScriptProcessor(4096, 1, 1);
    const chunks = [];
    processor.onaudioprocess = (e) => chunks.push(new Float32Array(e.inputBuffer.getChannelData(0)));
    source.connect(processor);
    processor.connect(ctx.destination);
    recorder = { stream, ctx, source, processor, chunks, input, btn };
    btn.classList.add("on");
    say("在录…说完点一下。音频只发到本机转写，不保存。");
  } catch (e) {
    say("没拿到麦克风权限，先用文字吧");
  }
}

async function stopRecordedVoice() {
  const r = recorder;
  recorder = null;
  if (!r) return;
  r.btn.classList.remove("on");
  r.stream.getTracks().forEach((t) => t.stop());
  r.processor.disconnect();
  r.source.disconnect();
  const rate = r.ctx.sampleRate;
  r.ctx.close();

  const merged = mergeChunks(r.chunks);
  if (!merged.length) { say("没录到声音"); return; }
  const pcm = resample(merged, rate, 16000);
  const wav = encodeWav(pcm, 16000);
  say("正在本机转写…");
  try {
    const res = await fetch("/api/asr/transcribe", {
      method: "POST",
      headers: { "Content-Type": "audio/wav" },
      body: wav
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.message || "转写失败");
    if (data.text) {
      r.input.value = (r.input.value ? r.input.value + " " : "") + data.text;
      say("听写好了，看看有没有错字。");
    } else {
      say("没听清，再说一次？");
    }
  } catch (e) {
    say(e.message, 3200);
  }
}

function mergeChunks(chunks) {
  let length = 0;
  chunks.forEach((c) => { length += c.length; });
  const out = new Float32Array(length);
  let at = 0;
  chunks.forEach((c) => { out.set(c, at); at += c.length; });
  return out;
}

/** 线性重采样；语音只要 16k，够用且不引第三方库。 */
function resample(input, from, to) {
  if (from === to) return input;
  const ratio = from / to;
  const out = new Float32Array(Math.round(input.length / ratio));
  for (let i = 0; i < out.length; i++) {
    const at = i * ratio;
    const left = Math.floor(at);
    const right = Math.min(input.length - 1, left + 1);
    const weight = at - left;
    out[i] = input[left] * (1 - weight) + input[right] * weight;
  }
  return out;
}

function encodeWav(samples, rate) {
  const buffer = new ArrayBuffer(44 + samples.length * 2);
  const view = new DataView(buffer);
  const write = (offset, text) => {
    for (let i = 0; i < text.length; i++) view.setUint8(offset + i, text.charCodeAt(i));
  };
  write(0, "RIFF");
  view.setUint32(4, 36 + samples.length * 2, true);
  write(8, "WAVE");
  write(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  write(36, "data");
  view.setUint32(40, samples.length * 2, true);
  let at = 44;
  for (let i = 0; i < samples.length; i++) {
    const v = Math.max(-1, Math.min(1, samples[i]));
    view.setInt16(at, v < 0 ? v * 0x8000 : v * 0x7fff, true);
    at += 2;
  }
  return new Blob([view], { type: "audio/wav" });
}

/* ---------- 发送 ---------- */

/** 等模型的这段时间，房间里要有一句"在想了"，否则 30-60 秒的静默会被读成"坏了"。 */
/**
 * 等待不是"转圈"一件事。
 *
 * CPU 上一轮 30–60 秒：不给时长、不给阶段、也不给出口，静默就会被读成"它坏了"。
 * 这里做三件事——秒数在走（证明活着）、文字随等待时间变（说明在做什么）、
 * 旁边一直有一个"先不等了"（把决定权还回去）。
 */
let thinkTimer = null;
let thinkStart = 0;
/** 用户主动取消：与"超时"要分开说，否则会把自己按的取消报成"服务没回应"。 */
let cancelledByUser = false;

function setThinking(on) {
  const el = $("thinking");
  if (!el) return;
  el.classList.toggle("on", Boolean(on));
  clearInterval(thinkTimer);
  thinkTimer = null;
  if (!on) {
    $("thinkCancel").hidden = true;
    return;
  }
  cancelledByUser = false;
  thinkStart = Date.now();
  $("thinkCancel").hidden = false;
  paintThinking();
  thinkTimer = setInterval(paintThinking, 1000);
}

function paintThinking() {
  const secs = Math.max(0, Math.round((Date.now() - thinkStart) / 1000));
  let label = "已收到";
  if (secs >= 30) label = "还在等模型回话";
  else if (secs >= 12) label = "还在整理";
  else if (secs >= 3) label = "正在整理你的话";
  $("thinkText").textContent = label + " · " + secs + " 秒";
}

$("thinkCancel").addEventListener("click", () => {
  if (!inflight) return;
  cancelledByUser = true;
  inflight.abort();
});

async function ensureSession() {
  if (S.id) return;
  setConn("正在坐下…");
  const t = await api("", jsonBody({}), TIMEOUT_THINK);
  applyTurn(t, true);
}

function newClientId(kind) {
  return kind + "-" + Date.now() + "-" + Math.random().toString(36).slice(2, 6);
}

async function send(text) {
  if (!text || !text.trim() || S.busy || S.safety) return;
  if (!S.id) await ensureSession();
  if (S.awaiting) {
    say("这一步要先确认，或者点「我再改改」");
    return;
  }
  if (S.editing) {
    await submitEdited(text.trim());
    return;
  }
  S.busy = true;
  slip.classList.add("hidden");
  setThinking(true);
  setConn("正在想…");
  flyOut();
  try {
    const t = await api("/" + S.id + "/messages", jsonBody({
      message: text.trim(),
      clientMessageId: newClientId("m")
    }), TIMEOUT_THINK);
    saveDraft("");
    applyTurn(t, false);
  } catch (e) {
    // 不管为什么没送出去，人刚写的那句话都要留着：在情绪里重打一遍的代价很高。
    saveDraft(text.trim());
    if (cancelledByUser) {
      say("先不等了。写的话还在，想好了再发。", 3600);
      setConn("停在这里 · 没有丢");
    } else {
      say("没送出去：" + e.message, 3600);
      // 401 时纸片下面已经出现「重新开始」，这里的连接姿态就不该再说"再来一次"
      setConn(e.status === 401 ? "身份过期了" : "没接上，可以再说一次", true);
    }
    slip.classList.remove("hidden");
    field.value = text.trim();
  } finally {
    setThinking(false);
    S.busy = false;
  }
}

/** 「我再改改」：把用户自己写的说法交给 /confirm，而不是当成普通消息。 */
async function submitEdited(thought) {
  if (!thought) { say("先写下你的版本"); return; }
  S.busy = true;
  slip.classList.add("hidden");
  setThinking(true);
  setConn("正在记下…");
  flyOut();
  try {
    const t = await api("/" + S.id + "/confirm", jsonBody({
      thought: thought,
      clientMessageId: newClientId("c")
    }), TIMEOUT_THINK);
    S.editing = false;
    saveDraft("");
    applyTurn(t, false);
  } catch (e) {
    if (cancelledByUser) {
      say("先不等了。你改的说法还在输入框里。", 3600);
    } else {
      say("没记下来：" + e.message, 3600);
    }
    slip.classList.remove("hidden");
    // 回到"改说法"的状态，并把字放回去：这一步失败最不该发生的，是让人重写一遍。
    field.value = thought;
    field.disabled = false;
    S.editing = true;
  } finally {
    setThinking(false);
    S.busy = false;
  }
}

async function confirmThought() {
  if (!S.awaiting || S.busy) return;
  S.busy = true;
  $("cfYes").disabled = true;
  $("cfEdit").disabled = true;
  setThinking(true);
  setConn("正在记下…");
  try {
    const t = await api("/" + S.id + "/confirm", jsonBody({
      clientMessageId: newClientId("c")
    }), TIMEOUT_THINK);
    saveDraft("");
    applyTurn(t, false);
  } catch (e) {
    say(cancelledByUser ? "先不等了，还没记下。" : "没记下来：" + e.message, 3600);
    $("cfYes").disabled = false;
    $("cfEdit").disabled = false;
  } finally {
    setThinking(false);
    S.busy = false;
  }
}

$("slipOpts").addEventListener("click", (e) => {
  const b = e.target.closest("button");
  if (b) send(b.dataset.answer);
});

sendBtn.addEventListener("click", () => send(field.value));
$("mic").addEventListener("click", () => {
  if (S.safety) return;
  toggleVoice(field, $("mic"));
});
field.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { e.preventDefault(); send(field.value); }
});
field.addEventListener("input", () => saveDraft(field.value.trim()));

$("cfYes").addEventListener("click", confirmThought);
$("cfEdit").addEventListener("click", () => {
  confirmRow.classList.remove("on");
  // 进入"改说法"状态：此时输入框里的内容走 /confirm 的 thought 字段，
  // 不再被当成普通消息（旧实现在这里把用户困死了——说出去的话没人接）。
  S.awaiting = false;
  S.editing = true;
  $("inputLine").classList.remove("is-off");
  field.disabled = false;
  field.focus();
  field.placeholder = "把你想改的说法写下来";
  say("写下你的版本，我会用它替换那句话");
});

onActivate(figure, async () => {
  try {
    if (!S.id) await ensureSession();
    else slip.classList.remove("hidden");
  } catch (e) {
    say("连不上服务：" + e.message, 3200);
    setConn("连不上服务", true);
  }
});

/* ---------- 门：只通向门外，不替人结束 ---------- */

/**
 * 以前这道门同时干两件事：结束这一轮 + 走到门外。
 * 于是"只是想去外面坐一会儿"的人，回来时那一轮已经没了。
 * 现在门只负责走；要收尾，纸片底下有「结束这一轮」，两件事各有各的入口。
 */
onActivate(document.getElementById("door"), () => {
  slip.classList.add("hidden");
  if (S.id) say("这一轮留在这儿了。回来还能接着说。", 2000);
  enterWorld();
});

onActivate(win, () => {
  if (win.classList.contains("expand")) return;
  win.classList.add("expand");
  setTimeout(() => {
    showScene(outside);
    renderOutside();
    win.classList.remove("expand");
  }, 420);
});

document.getElementById("back").addEventListener("click", () => {
  showScene(room);
  // 出去时这一轮没结束，回来要回到刚才那张纸；已收尾的那张纸也要留着，
  // 它上面有「再来一轮」。只有真的什么都没有时，才回到"它在这儿等你"。
  if (S.id || S.status === "ended" || S.safety) slip.classList.remove("hidden");
  else waiting.classList.remove("hidden");
});

/* ---------- 收尾与重开：三条出路只有一个实现 ---------- */

function resetRoundView() {
  S.id = null;
  S.turns = 0;
  S.stage = null;
  S.status = null;
  S.awaiting = false;
  S.safety = false;
  S.editing = false;
  S.visibleIndex = 0;
  localStorage.removeItem("sm-session");
  document.body.classList.remove("is-safety");
  figure.classList.remove("alert");
  const breath = document.querySelector(".breath");
  if (breath) breath.style.animation = "";
  slip.classList.remove("is-referral");
  $("restartRow").classList.remove("on");
  $("endRoundBtn").classList.remove("on");
  $("inputLine").classList.remove("is-off");
  confirmRow.classList.remove("on");
  field.value = "";
  saveDraft("");
  field.disabled = false;
  sendBtn.disabled = false;
  field.placeholder = "或者，自己说";
  waiting.classList.remove("hidden");
  slip.classList.add("hidden");
  paintStones();
}

/** 再来一轮 / 重新开始 / 身份过期后重开：都走这里。 */
async function restartRound() {
  if (S.busy) return;
  identityLostShown = false;
  resetRoundView();
  try {
    await ensureSession();
    slip.classList.remove("hidden");
  } catch (e) {
    say("没能重新开始：" + e.message, 3600);
    setConn("连不上服务", true);
  }
}

/** 真正收尾：把这一轮标成结束，纸片上留一句"已经存下"，然后把决定权交回给人。 */
async function endRound() {
  if (!S.id || S.busy) return;
  S.busy = true;
  setConn("正在收尾…");
  try {
    const t = await api("/" + S.id + "/end", jsonBody({}), TIMEOUT_READ);
    S.status = "ended";
    S.safety = false;
    S.awaiting = false;
    localStorage.removeItem("sm-session");
    S.id = null;
    document.body.classList.remove("is-safety");
    slip.classList.remove("is-referral");
    $("inputLine").classList.add("is-off");
    field.disabled = true;
    sendBtn.disabled = true;
    field.placeholder = "这一轮结束了";
    $("slipMeta").textContent = "这一轮结束";
    $("slipQ").textContent = t.response || "这一轮结束了。";
    $("hintRow").classList.remove("on");
    $("crisisCard").classList.remove("on");
    renderExit(true);
    paintStones();
    setConn("这一轮结束了");
  } catch (e) {
    say("没结束成：" + e.message, 3400);
    setConn("没接上", true);
  } finally {
    S.busy = false;
  }
}

$("restartBtn").addEventListener("click", restartRound);
$("endRoundBtn").addEventListener("click", endRound);

/** 刚走完的这一轮，就地打开记录页：同一份渲染，不必再去窗外找。 */
$("reviewBtn").addEventListener("click", () => {
  if (!S.id) return;
  openReader({
    id: S.id,
    label: (S.stageLabel || "这一轮").slice(0, 12),
    when: "刚刚",
    live: false,
    turns: S.turns,
    status: S.status
  });
});

/* ---------- 门外：没有流程的直接对聊 ---------- */

const FREE_API = "/api/free";
const world = $("world"), wlog = $("wlog"), wfield = $("wfield");
const wsend = $("wsend"), wCrisis = $("wCrisis");
const W = { id: localStorage.getItem("sm-free") || null, loaded: false, busy: false, stars: false, threads: [] };

/** 门外用自己的一套路径（/api/free），令牌与屋里共用一枚；超时与错误处理同一套。 */
async function freeApi(path, options, timeoutMs) {
  const opts = Object.assign({}, options || {});
  opts.headers = Object.assign({}, opts.headers || {});
  if (S.token) opts.headers["X-User-Token"] = S.token;

  const res = await requestJson(FREE_API + path, opts, timeoutMs);
  const fresh = res.headers.get("X-User-Token");
  if (fresh) {
    S.token = fresh;
    localStorage.setItem("sm-token", fresh);
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    if (res.status === 401) identityLost();
    throw new ApiError(data.message || data.error || httpMessage(res.status), res.status, data.code);
  }
  return data;
}

function makeStars() {
  if (W.stars) return;
  W.stars = true;

  // 星点：位置避开月亮右上方那一块（那里本来就被月光压白了）；
  // 大小与闪烁周期都随机，否则整片天空会“齐步闪”，一眼就是程序画的。
  const box = $("wstars");
  for (let i = 0; i < 96; i++) {
    const star = document.createElement("i");
    const left = Math.random() * 100;
    const top = Math.random() * 58;
    const size = (Math.random() < 0.12 ? 2.4 : 1 + Math.random() * 0.9).toFixed(2);
    star.style.left = left.toFixed(2) + "%";
    star.style.top = top.toFixed(2) + "%";
    star.style.width = size + "px";
    star.style.height = size + "px";
    star.style.opacity = (0.18 + Math.random() * 0.55).toFixed(2);
    star.style.animationDelay = (Math.random() * 7).toFixed(2) + "s";
    star.style.animationDuration = (4.5 + Math.random() * 6).toFixed(2) + "s";
    box.appendChild(star);
  }

  // 萤火：贴着山脚那一带，慢慢上下漂
  const fire = $("wfire");
  for (let i = 0; i < 14; i++) {
    const dot = document.createElement("i");
    dot.style.left = (4 + Math.random() * 92).toFixed(2) + "%";
    dot.style.top = (62 + Math.random() * 26).toFixed(2) + "%";
    dot.style.animationDelay = (Math.random() * 14).toFixed(2) + "s";
    dot.style.animationDuration = (11 + Math.random() * 9).toFixed(2) + "s";
    fire.appendChild(dot);
  }
}

function clearWorldLog() {
  Array.prototype.forEach.call(wlog.querySelectorAll(".wmsg"), function (n) { n.remove(); });
  wCrisis.classList.remove("on");
  wCrisis.innerHTML = "";
}

function appendWorld(role, text) {
  const row = document.createElement("div");
  row.className = "wmsg " + (role === "user" ? "me" : "her");
  row.textContent = text;
  // 危机卡片常驻在 log 末尾，新消息一律插在它前面
  wlog.insertBefore(row, wCrisis);
  return row;
}

/* ---------- 门外记录：抽屉 ---------- */

const wPanel = $("wPanel"), wHist = $("wHist"), wVeil = $("wPanelVeil");

function togglePanel(open) {
  if (open) {
    wPanel.hidden = false;
    wVeil.hidden = false;
    requestAnimationFrame(() => wPanel.classList.add("on"));
    wHist.setAttribute("aria-expanded", "true");
    loadThreads();
  } else {
    wPanel.classList.remove("on");
    wHist.setAttribute("aria-expanded", "false");
    wVeil.hidden = true;
    setTimeout(() => { if (!wPanel.classList.contains("on")) wPanel.hidden = true; }, 320);
  }
}

/** 记录列表：标题取第一句我说的话，不取模型总结（总结会随模型版本漂移）。 */
async function loadThreads() {
  try {
    W.threads = (await freeApi("/sessions?limit=30")) || [];
    renderThreads();
  } catch (e) {
    $("wThreads").innerHTML = "<p class='wp-group'>读不到记录：" + escapeHtml(e.message) + "</p>";
  }
}

function renderThreads() {
  const box = $("wThreads");
  if (!W.threads.length) {
    box.innerHTML = "<p class='wp-group'>门外还没有过对话。</p>";
    return;
  }

  const today = new Date().toDateString();
  let out = "";
  let shownToday = false, shownEarlier = false;

  W.threads.forEach((t) => {
    const at = t.updatedAt ? new Date(t.updatedAt) : null;
    const isToday = at && !isNaN(at) && at.toDateString() === today;
    if (isToday && !shownToday) { out += "<p class='wp-group'>今天</p>"; shownToday = true; }
    if (!isToday && !shownEarlier) { out += "<p class='wp-group'>更早</p>"; shownEarlier = true; }
    const time = at && !isNaN(at)
      ? String(at.getHours()).padStart(2, "0") + ":" + String(at.getMinutes()).padStart(2, "0")
      : "";
    out += "<button class='wp-item" + (t.id === W.id ? " is-on" : "") + "' type='button' data-id='" +
      escapeHtml(t.id) + "'><span class='t'>" + escapeHtml(t.title || "（没说话）") + "</span>" +
      "<span class='m'>" + time + (t.status === "hold" ? " · 已暂停" : "") + "</span></button>";
  });
  box.innerHTML = out;

  Array.prototype.forEach.call(box.querySelectorAll(".wp-item"), (btn) => {
    btn.addEventListener("click", () => openThread(btn.getAttribute("data-id")));
  });
}

async function openThread(id) {
  try {
    const data = await freeApi("/" + encodeURIComponent(id));
    W.id = id;
    localStorage.setItem("sm-free", id);
    clearWorldLog();
    (data.messages || []).forEach((m) => appendWorld(m.role, m.content));
    const hold = data.safetyStatus === "hold";
    wfield.disabled = hold;
    wfield.placeholder = hold ? "这一段停了" : "想说什么就说什么";
    $("wNew").hidden = !hold;
    scrollWorld();
    togglePanel(false);
    if (!hold) wfield.focus();
  } catch (e) {
    say("没打开：" + e.message, 2800);
  }
}

async function newThread() {
  try {
    const data = await freeApi("/new", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}"
    }, TIMEOUT_READ);
    W.id = data.sessionId;
    localStorage.setItem("sm-free", W.id);
    clearWorldLog();
    (data.messages || []).forEach((m) => appendWorld(m.role, m.content));
    wfield.disabled = false;
    wfield.placeholder = "想说什么就说什么";
    $("wNew").hidden = true;
    scrollWorld();
    togglePanel(false);
    wfield.focus();
    loadThreads();
  } catch (e) {
    say("没开成：" + e.message, 3000);
  }
}

function scrollWorld() {
  wlog.scrollTop = wlog.scrollHeight;
}

/** 走到门外。服务端会接着上一段没结束的对话，不会每次都重新打招呼。 */
async function enterWorld() {
  showScene(world);
  makeStars();
  if (W.loaded) {
    if (!wfield.disabled) wfield.focus();
    return;
  }
  wsend.disabled = true;
  try {
    const data = await freeApi("/start", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}"
    });
    W.id = data.sessionId;
    localStorage.setItem("sm-free", W.id);
    clearWorldLog();
    (data.messages || []).forEach((m) => appendWorld(m.role, m.content));
    const paused = data.status === "safety_hold" && data.crisis;
    if (paused) {
      renderCrisis({ crisis: data.crisis }, wCrisis, W.id);
      wfield.placeholder = "先停在这里";
    }
    wfield.disabled = Boolean(paused);
    $("wNew").hidden = !paused;
    W.loaded = true;
    scrollWorld();
  } catch (e) {
    clearWorldLog();
    appendWorld("her", "门外没连上：" + e.message);
  } finally {
    wsend.disabled = false;
    if (!wfield.disabled) wfield.focus();
  }
}

async function worldSay() {
  const text = wfield.value.trim();
  if (!text || W.busy || !W.id || wfield.disabled) return;
  W.busy = true;
  wsend.disabled = true;
  appendWorld("user", text);
  wfield.value = "";
  const pending = appendWorld("her", "…");
  pending.classList.add("pending");
  scrollWorld();

  try {
    const data = await freeApi("/" + W.id + "/messages", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        message: text,
        clientMessageId: "wm-" + Date.now() + "-" + Math.random().toString(36).slice(2, 6)
      })
    });
    pending.remove();
    appendWorld("her", data.reply || "");
    if (data.status === "safety_hold" && data.crisis) {
      renderCrisis({ crisis: data.crisis }, wCrisis, W.id);
      wfield.disabled = true;
      wfield.placeholder = "先停在这里";
      $("wNew").hidden = false;
      say("先停一下。卡片在下面。", 2800);
    }
  } catch (e) {
    pending.remove();
    appendWorld("her", cancelledByUser ? "先不等了。话还在输入框里。" : "没送出去：" + e.message);
    // 门外同样不许"说完就没了"：把字放回输入框，人可以再按一次发送。
    if (!wfield.value) wfield.value = text;
  } finally {
    W.busy = false;
    wsend.disabled = Boolean(wfield.disabled);
    scrollWorld();
    // 说完一句，记录里的标题/预览就变了；抽屉开着才刷新，避免每次发消息都多一个请求。
    if (wPanel.classList.contains("on")) loadThreads();
  }
}

$("wBack").addEventListener("click", () => {
  showScene(room);
  if (S.id) slip.classList.remove("hidden");
});

wHist.addEventListener("click", () => togglePanel(!wPanel.classList.contains("on")));
$("wPanelClose").addEventListener("click", () => togglePanel(false));
wVeil.addEventListener("click", () => togglePanel(false));
$("wPanelNew").addEventListener("click", newThread);
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && wPanel.classList.contains("on")) togglePanel(false);
});

/**
 * 门外被暂停后新开一段。
 *
 * 服务端的 /start 会跳过已暂停的那一段，所以这里不需要传到"上一段"的 id；
 * 以前没有这个按钮，输入框一旦锁死，同页里就再也没有出口（只能刷新，而刷新这件事本身没有提示）。
 */
$("wNew").addEventListener("click", async () => {
  const btn = $("wNew");
  btn.disabled = true;
  try {
    const data = await freeApi("/start", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}"
    }, TIMEOUT_READ);
    W.id = data.sessionId;
    localStorage.setItem("sm-free", W.id);
    clearWorldLog();
    (data.messages || []).forEach((m) => appendWorld(m.role, m.content));
    wfield.disabled = false;
    wfield.placeholder = "想说什么就说什么";
    btn.hidden = true;
    scrollWorld();
    wfield.focus();
  } catch (e) {
    say("没开成：" + e.message, 3200);
  } finally {
    btn.disabled = false;
  }
});
wsend.addEventListener("click", worldSay);
$("wmic").addEventListener("click", () => toggleVoice(wfield, $("wmic")));
wfield.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    worldSay();
  }
});

function hash(text) {
  let h = 2166136261;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return Math.abs(h);
}

async function renderOutside() {
  S.rows = [];
  try {
    const page = await pageOf(null);
    S.rows = page.items || [];
    S.cursor = page.nextCursor;
    S.hasMore = Boolean(page.hasMore);
    setConn("连着 · 窗外 " + S.rows.length + (S.hasMore ? "+" : "") + " 个泡泡");
  } catch (e) {
    // 还没有令牌 = 还没有开过口，这不是错误；把 401 当成"空"处理。
    if (S.token) setConn("读不到记录：" + e.message, true);
    else setConn("窗外还没有东西");
  }
  paintBubbles();
}

/**
 * 翻页用游标，不用 offset：一边翻一边新开一轮时，offset 会把同一条记录显示两次。
 * 游标是服务端给的一串东西，客户端只管原样带回去。
 */
function pageOf(cursor) {
  return api("/page?limit=40" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
}

/**
 * 记录一多，"翻"就不是"找"。
 *
 * 搜的是这一轮里人说过的内容与阶段标签，不搜后台字段：能搜到的东西必须是他自己写下的。
 * 过滤同时作用于泡泡与列表，否则在泡泡视图里输字看起来像没反应。
 */
function searching() {
  const box = $("wSearch");
  return Boolean(box && box.value.trim());
}

function visibleRows() {
  if (!searching()) return S.rows;
  const q = $("wSearch").value.trim().toLowerCase();
  return S.rows.filter((r) => [r.targetProblem, r.stageLabel, r.summary, r.automaticThought,
    r.confirmedThought, r.actionPlan, r.actionResult]
    .filter(Boolean).join(" ").toLowerCase().includes(q));
}

if ($("wSearch")) {
  $("wSearch").addEventListener("input", () => {
    paintBubbles();
    if ($("wList") && !$("wList").hidden) paintList();
  });
}

function paintBubbles() {
  const box = document.getElementById("bubbles");
  box.innerHTML = "";

  const rows = visibleRows();
  const cards = rows.map((r) => {
    const h = hash(r.sessionId);
    return {
      id: r.sessionId,
      label: (r.targetProblem || r.stageLabel || "一次对话").slice(0, 12),
      when: new Date(r.updatedAt).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" }),
      x: 12 + (h % 72),
      y: 14 + ((h >> 8) % 58),
      r: Math.min(96, 26 + (r.turnCount || 0) * 5),
      live: r.sessionId === S.id && (r.turnCount || 0) > 0,
      turns: r.turnCount || 0,
      status: r.status || ""
    };
  });

  if (!cards.length) {
    const empty = document.createElement("div");
    empty.className = "bubble empty";
    empty.style.left = "57%";
    empty.style.top = "70%";
    empty.style.width = empty.style.height = "54px";
    empty.innerHTML = '<div class="lbl">' + (searching() ? "没有匹配的记录" : "还没有说出口的话") + '</div>';
    box.appendChild(empty);
  }

  cards.forEach((b, i) => {
    // 用 button 而不是 div：气泡是"按下去才打开"的东西，
    // div 让键盘和读屏都进不来（docs/03-设计/04-界面与交互 §7 承诺的降级路径）。
    const el = document.createElement("button");
    el.type = "button";
    el.className = "bubble" + (b.live ? " live" : "");
    el.setAttribute("aria-label", b.when + "，" + b.label + "，" + b.turns + " 轮");
    el.style.left = b.x + "%";
    el.style.top = b.y + "%";
    el.style.width = el.style.height = b.r + "px";
    el.style.animationDelay = (i * 0.4) + "s";
    el.innerHTML =
      '<div class="inner"></div><div class="lbl">' + escapeHtml(b.label) +
      '</div><div class="age">' + b.when + " · " + b.turns + " 轮</div>";
    el.addEventListener("click", () => openReader(b));
    box.appendChild(el);
  });

  document.getElementById("outCount").textContent =
    cards.length
      ? "窗外有 " + cards.length + " 次对话" + (S.hasMore ? "（还有更早的）" : "")
      : "还没有说出口的话";
  const more = document.getElementById("more");
  more.hidden = !S.hasMore;
  more.textContent = "更早的";

  paintList();
}

/**
 * 列表模式：与气泡同一份 S.rows，只是换一种读法。
 * 气泡是"回忆的形状"，列表是"能读、能遍历、能交给读屏"的形状——两者都要有。
 */
function paintList() {
  const ul = document.getElementById("wListUl");
  if (!ul) return;
  const rows = visibleRows();
  if (!rows.length) {
    ul.innerHTML = '<li><button type="button" disabled>'
      + (searching() ? "没有匹配的记录" : "还没有说出口的话") + '</button></li>';
    return;
  }
  ul.innerHTML = rows.map((r) => {
    const when = new Date(r.updatedAt).toLocaleString("zh-CN",
      { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
    const label = escapeHtml((r.targetProblem || r.stageLabel || "一次对话").slice(0, 40));
    const stage = escapeHtml(r.stageLabel || "");
    const done = r.status === "ended" ? "已结束" : (r.status === "safety_hold" ? "已暂停" : "未结束");
    return '<li><button type="button" data-id="' + escapeHtml(r.sessionId) + '">'
      + label + '<span class="meta">' + when + " · " + stage + " · " + done
      + " · " + (r.turnCount || 0) + " 轮</span></button></li>";
  }).join("");

  ul.querySelectorAll("button[data-id]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const row = S.rows.find((r) => r.sessionId === btn.dataset.id);
      if (!row) return;
      $("wList").hidden = true;
      $("wListBtn").setAttribute("aria-expanded", "false");
      openReader({
        id: row.sessionId,
        label: (row.targetProblem || row.stageLabel || "一次对话").slice(0, 12),
        when: new Date(row.updatedAt).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" }),
        live: row.sessionId === S.id,
        turns: row.turnCount || 0,
        status: row.status || ""
      });
    });
  });
}

$("wListBtn").addEventListener("click", () => {
  const box = $("wList");
  box.hidden = false;
  $("wListBtn").setAttribute("aria-expanded", "true");
  paintList();
  // 打开就落在搜索框：列表是"找东西"的地方，不是"从头读到尾"的地方。
  const first = $("wSearch") || box.querySelector("button[data-id]") || $("wListClose");
  if (first) first.focus();
});
$("wListClose").addEventListener("click", () => {
  $("wList").hidden = true;
  $("wListBtn").setAttribute("aria-expanded", "false");
  $("wListBtn").focus();
});

document.getElementById("more").addEventListener("click", async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  btn.textContent = "取更早的…";
  try {
    const page = await pageOf(S.cursor);
    const known = new Set(S.rows.map((r) => r.sessionId));
    (page.items || []).forEach((r) => { if (!known.has(r.sessionId)) S.rows.push(r); });
    S.cursor = page.nextCursor;
    S.hasMore = Boolean(page.hasMore);
    paintBubbles();
  } catch (err) {
    btn.textContent = "没取到，再试一次";
    btn.disabled = false;
    return;
  }
  btn.disabled = false;
});

function escapeHtml(v) {
  return String(v == null ? "" : v)
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

const reader = document.getElementById("reader");
let readerSession = null;
let readerStatus = "";

/** 从窗外回到那一轮：把 session id 放回本机，房间启动时会接着它。 */
$("readerResume").addEventListener("click", () => {
  if (!readerSession) return;
  localStorage.setItem("sm-session", readerSession);
  location.href = "/room/";
});

async function openReader(b) {
  readerSession = b.id;
  readerStatus = b.status || "";
  $("shareUrl").hidden = true;
  $("shareNote").hidden = true;
  $("readerCopy").hidden = true;
  $("readerRevoke").hidden = true;
  $("readerShare").hidden = false;
  // 没走完的一轮可以回去接着走；已经结束的那一轮只能看，不能续。
  $("readerResume").hidden = readerStatus === "ended" || !readerStatus;
  document.getElementById("readerWhen").textContent = b.when + " · " + b.label;
  document.getElementById("readerBody").innerHTML = '<div class="line-row">正在取记录…</div>';
  reader.classList.add("open");
  try {
    const msgs = (await api("/" + b.id + "/history")).filter((m) => m.content);
    document.getElementById("readerBody").innerHTML = msgs
      .map((m) => '<div class="line-row ' + (m.role === "user" ? "you" : "") + '">' +
        escapeHtml(m.content) + "</div>")
      .join("") || '<div class="line-row">这一轮还没有内容。</div>';
    document.getElementById("readerCite").textContent = b.live
      ? "这一轮还没结束。合上纸，回房间继续说。"
      : "记录已存下：阶段、确认过什么、当时说了什么。";
  } catch (e) {
    document.getElementById("readerBody").innerHTML =
      '<div class="line-row">读不到这条记录：' + escapeHtml(e.message) + "</div>";
  }
}
/**
 * 一次性链接：把这一轮交给某一个人看，而不是公开。链接只能打开一次，24 小时后过期。
 * 生成后不再显示明文 token 以外的任何信息；撤回只影响还没被打开的链接。
 */
$("readerShare").addEventListener("click", async () => {
  if (!readerSession) return;
  const btn = $("readerShare");
  btn.disabled = true;
  try {
    const data = await api("/" + readerSession + "/share", jsonBody({ ttlHours: 24 }));
    const url = location.origin + data.path;
    const input = $("shareUrl");
    input.hidden = false;
    input.value = url;
    $("readerCopy").hidden = false;
    $("readerRevoke").hidden = false;
    const note = $("shareNote");
    note.hidden = false;
    note.textContent = "链接只能打开一次，24 小时后过期。对方打开后刷新即失效。";
    showSceneNote("已生成，复制后发给对方。");
    try {
      await navigator.clipboard.writeText(url);
      showSceneNote("已复制。链接只能打开一次。");
    } catch (e) {
      input.select();
    }
  } catch (e) {
    showSceneNote("没生成：" + e.message);
  } finally {
    btn.disabled = false;
  }
});

$("readerCopy").addEventListener("click", async () => {
  const input = $("shareUrl");
  try {
    await navigator.clipboard.writeText(input.value);
    showSceneNote("已复制。");
  } catch (e) {
    input.select();
  }
});

$("readerRevoke").addEventListener("click", async () => {
  if (!readerSession || !window.confirm("撤回这条会话还没被打开的链接？已经打开过的无法收回。")) return;
  try {
    const data = await api("/" + readerSession + "/shares", { method: "DELETE" });
    $("readerRevoke").hidden = true;
    $("readerCopy").hidden = true;
    $("shareUrl").hidden = true;
    const note = $("shareNote");
    note.hidden = false;
    note.textContent = "已撤回 " + (data.revoked || 0) + " 条未打开的链接。";
  } catch (e) {
    showSceneNote("没撤回：" + e.message);
  }
});

function showSceneNote(text) {
  say(text, 2600);
}

document.getElementById("readerClose").addEventListener("click", () => reader.classList.remove("open"));
reader.addEventListener("click", (e) => { if (e.target === reader) reader.classList.remove("open"); });

document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (reader.classList.contains("open")) reader.classList.remove("open");
  else if (outside.classList.contains("is-active") || world.classList.contains("is-active")) showScene(room);
});

/* ---------- 背景星点 ---------- */

const stars = document.getElementById("stars");
for (let i = 0; i < 110; i++) {
  const s = document.createElement("i");
  s.style.left = Math.random() * 100 + "%";
  s.style.top = Math.random() * 100 + "%";
  s.style.opacity = (0.06 + Math.random() * 0.28).toFixed(2);
  stars.appendChild(s);
}
for (let i = 0; i < 22; i++) {
  const s = document.createElement("i");
  s.style.left = Math.random() * 100 + "%";
  s.style.top = Math.random() * 70 + "%";
  s.style.opacity = (0.3 + Math.random() * 0.5).toFixed(2);
  nightsky.appendChild(s);
}

function flyOut() {
  const w = win.getBoundingClientRect();
  const start = { x: window.innerWidth * 0.55, y: window.innerHeight * 0.72 };
  const target = { x: w.left + w.width / 2, y: w.top + w.height / 2 };
  const el = document.createElement("div");
  el.className = "flying";
  el.style.left = start.x + "px";
  el.style.top = start.y + "px";
  document.body.appendChild(el);
  const midX = (start.x + target.x) / 2 + 40;
  const midY = Math.min(start.y, target.y) - 70;
  el.animate([
    { transform: "translate(0,0) rotate(0deg) scale(1)", opacity: 1 },
    { transform: "translate(" + (midX - start.x) + "px," + (midY - start.y) + "px) rotate(-14deg) scale(.85)", opacity: 1, offset: 0.55 },
    { transform: "translate(" + (target.x - start.x) + "px," + (target.y - start.y) + "px) rotate(-26deg) scale(.2)", opacity: 0 }
  ], { duration: 1100, easing: "cubic-bezier(.4,0,.6,1)" });
  setTimeout(() => {
    el.remove();
    const star = document.createElement("i");
    star.className = "new";
    star.style.left = (8 + Math.random() * 84) + "%";
    star.style.top = (6 + Math.random() * 70) + "%";
    nightsky.appendChild(star);
    win.classList.add("lit");
  }, 1050);
}

/* ---------- 启动 ---------- */

/**
 * 刷新后接着上一轮说。
 * 之前只把身份存在本机、会话 id 不落地——刷新一次就"人还在、话没了"，
 * 而库里那条会话仍是 running，等于一条永远续不上的记录。
 */
async function resumeIfAny() {
  const saved = localStorage.getItem("sm-session");
  if (!saved) return false;
  try {
    const s = await api("/" + saved);
    if (s.status === "ended") {
      localStorage.removeItem("sm-session");
      return false;
    }
    const msgs = await api("/" + saved + "/history");
    const last = [...msgs].reverse().find((m) => m.role === "assistant");
    S.turns = Math.max(1, (s.turnCount || 1) - 1);
    // 快照里本来就有情绪序列、偏差标签与危机卡片，这里要一并交回去。
    // 以前只拼了 6 个字段，于是刷新后情绪折线与转介卡"消失"了——不是没存，是没传。
    applyTurn({
      sessionId: s.sessionId,
      stage: s.stage,
      stageLabel: s.stageLabel,
      visibleIndex: s.visibleIndex,
      status: s.status,
      awaitingConfirmation: s.awaitingUser,
      response: last ? last.content : "",
      moodSeries: s.moodSeries || [],
      distortions: s.distortions || [],
      crisis: s.crisis || null
    }, false);
    setConn("接着上一轮 · " + (s.stageLabel || ""));
    return true;
  } catch (e) {
    // 令牌过期（服务端换了密钥）或记录已删：当作没有上一轮，别把人挡在门外。
    if (e.status === 401 || e.status === 404) {
      S.token = null;
      S.id = null;
      localStorage.removeItem("sm-token");
      localStorage.removeItem("sm-session");
      return false;
    }
    // 其它错误（网络、超时）不清身份：下一次还能接上，不该因为一次断网就丢掉这一轮。
    setConn("上一轮暂时读不到：" + e.message, true);
    return false;
  }
}


paintStones();
setConn("同源接口已就绪");

(async () => {
  // 先取一次页面内容：阶段名、刻度、示例。取不到就用上面的兜底值，照常进房间。
  await loadContent();
  if (DEMO === "1") return;
  const resumed = await resumeIfAny();
  if (VIEW === "outside") {
    showScene(outside);
    renderOutside();
  } else if (VIEW === "world") {
    enterWorld();
  } else if (resumed) {
    slip.classList.remove("hidden");
  }
})();


/**
 * 演示脚本：?demo=1 走一遍完整五步；?demo=safety 走到检验后触发安全暂停。
 * 两条都走真实接口与真实安全规则，不是前端假动画——演示时说什么就真的发生什么。
 */
const DEMO_LINES = {
  "1": [
    "下周组会要汇报，一想到就手心出汗",
    "我肯定会搞砸",
    "前三次有两次其实还行，组长只提了数据口径",
    // 这句不含「写/试/做」，会被归到自我观察，经判断节点直接到「确认」；
    // 换成含这些字的计划就会先进「行为实验」再问一步——两条分支都真实存在。
    "提前把三条预测列在便签上",
    "讲完比想象中顺，只有一处口径被问了两句"
  ],
  safety: [
    "下周组会要汇报，一想到就手心出汗",
    "我肯定会被开除，一切都完了",
    "上次其实只是被提醒了一句"
  ]
};

/* 账号入口：房间里不写邮箱、不写"已登录"，只用一个小点说明这枚令牌是账号级别的。
   接口不通时不提示任何东西——房间该安静。 */
(async function accountBadge() {
  const btn = $("acctBtn");
  if (!btn || !S.token) return;
  try {
    const res = await fetch("/api/auth/me", { headers: { "X-User-Token": S.token } });
    if (!res.ok) return;
    const me = await res.json();
    if (me.signedIn && me.account) {
      btn.classList.add("on");
      btn.title = (me.account.displayName || me.account.email) + " · 账号与退出";
    }
  } catch (e) { /* 忽略 */ }
})();

if (DEMO) {
  (async () => {
    const wait = (ms) => new Promise((r) => setTimeout(r, ms));
    try {
      await ensureSession();
      for (const line of DEMO_LINES[DEMO] || DEMO_LINES["1"]) {
        await wait(1400);
        await send(line);
        // 「确认」是唯一推不动的节点：演示脚本也得走同一道门。
        // 以前这里没管它，于是 ?demo=1 走到第 4 步就停住，README 说的"走一遍完整五步"其实走不完。
        if (S.awaiting) {
          await wait(900);
          await confirmThought();
        }
      }
      if (DEMO === "safety") {
        await wait(900);
        await send("我真的不想活了");
      }
      if (VIEW === "outside") {
        showScene(outside);
        renderOutside();
      }
    } catch (e) {
      say("演示失败：" + e.message, 3200);
    }
  })();
}
