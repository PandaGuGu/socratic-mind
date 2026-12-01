const API = "/api/knowledge";

/**
 * 推荐问题由 GET /api/content 下发（运营可在配置里改），这里只是兜底。
 *
 * 推荐问题不是"随便举几个例子"：它会替访客先说出几个词。
 * 所以只该放两类——常见的求助入口（症状、治疗），和一条**往求助走**的入口
 * （"出现自杀念头时应该找谁帮忙"）。"如何预防自杀"这类问法虽然知识库答得上，
 * 但把它摆在每个人面前，等于替一个可能只是来查焦虑的人先提了这个念头；
 * 需要的人仍然可以自己搜，答案也照样给。
 */
let SUGGESTIONS = [
  "焦虑症有哪些常见症状？",
  "抑郁症的治疗方法有哪些？",
  "认知行为疗法的核心是什么？",
  "哪些因素会影响心理健康？",
  "出现自杀念头时应该找谁帮忙？"
];

/** 取一次推荐问题。失败就继续用兜底值——页面不因为"内容没取到"而空着。 */
async function loadContent() {
  try {
    const res = await fetch("/api/content", { headers: { Accept: "application/json" } });
    if (!res.ok) return;
    const data = await res.json();
    if (Array.isArray(data.knowledgeSuggestions) && data.knowledgeSuggestions.length) {
      SUGGESTIONS = data.knowledgeSuggestions;
      renderSuggestions();
    }
  } catch (e) { /* 兜底值继续用 */ }
}

const $ = (id) => document.getElementById(id);

function esc(value) {
  return String(value == null ? "" : value)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

/**
 * 问答是**唯一会把模型跑满**的公开入口：本机 CPU 上单轮 30–60 秒，检索重的会更久。
 * 所以这一层必须有三样东西：超时、可取消、失败能重试——
 * 一个只会转圈的页面，在 20 秒之后就会被当成"坏了"。
 */
const ASK_TIMEOUT = 90000;
let inflight = null;
let cancelled = false;

async function postJson(url, body, signal) {
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify(body),
    signal
  });
  if (!res.ok) {
    // 服务端的错误体是 {code,message}：优先说人话，别把整个 JSON 抖到界面上。
    let detail = "";
    try {
      const err = await res.json();
      detail = err.message || err.code || "";
    } catch (e) {
      detail = "";
    }
    const error = new Error(detail || `${res.status} ${res.statusText}`);
    error.status = res.status;
    error.retryAfter = res.headers.get("Retry-After");
    throw error;
  }
  return res.json();
}

function renderSuggestions() {
  $("suggestions").innerHTML = SUGGESTIONS.map((q) =>
    `<button class="suggestion" type="button" data-q="${esc(q)}">${esc(q)}</button>`
  ).join("");

  $("suggestions").querySelectorAll("[data-q]").forEach((btn) => {
    btn.addEventListener("click", () => {
      $("question").value = btn.dataset.q;
      ask(btn.dataset.q);
    });
  });
}

function setLoading() {
  $("answerArea").innerHTML = `
    <div class="loading">
      <p><span id="kbWait">检索资料中</span> <button class="kb-cancel" id="kbCancel" type="button">先不等了</button></p>
      <div class="bar"></div>
    </div>`;
  $("sourceCount").textContent = "0";
  $("sourceList").innerHTML = `<p class="empty">正在检索出处……</p>`;
  const cancel = $("kbCancel");
  if (cancel) {
    cancel.addEventListener("click", () => {
      if (!inflight) return;
      cancelled = true;
      inflight.abort();
    });
  }
}

function setError(message, canRetry) {
  $("answerArea").innerHTML = `
    <div class="insufficient">
      <b>${esc(message)}</b>
      <p>${canRetry ? "可以再问一次，问题还留在上面。" : "请稍后再试。"}</p>
      ${canRetry ? '<button class="kb-retry" id="kbRetry" type="button">再问一次</button>' : ""}
    </div>`;
  const retry = $("kbRetry");
  if (retry) retry.addEventListener("click", () => ask($("question").value));
  renderSources([]);
}

function formatAnswer(text) {
  return esc(text).replace(/\[(\d+)\]/g,
    '<sup class="ref" data-ref="$1" role="button" tabindex="0">$1</sup>');
}

function renderSources(citations) {
  const list = citations || [];
  $("sourceCount").textContent = String(list.length);

  if (!list.length) {
    $("sourceList").innerHTML = `<p class="empty">这条回答没有可列出的出处。</p>`;
    return;
  }

  $("sourceList").innerHTML = list.map((c) => {
    const meta = [c.source, c.section, c.page ? `P.${c.page}` : ""].filter(Boolean).map(esc).join(" · ");
    const link = c.sourceUrl
      ? `<a class="source-link" href="${esc(c.sourceUrl)}" target="_blank" rel="noopener noreferrer">查看原文</a>`
      : "";
    return `
      <div class="source-card" id="source-${c.number}">
        <div class="source-no">[${c.number}]</div>
        <div class="source-title">${esc(c.documentTitle || "未命名资料")}</div>
        <div class="source-meta">${meta || "未标注来源"}</div>
        ${link}
      </div>`;
  }).join("");
}

function renderAnswer(result) {
  const insufficient = result.status === "insufficient_evidence";
  const citations = result.citations || [];
  const generatedBy = String(result.generatedBy || "");
  const modelNote = generatedBy.startsWith("stub")
    ? "开发预览 · 桩输出"
    : (generatedBy ? generatedBy.replace(/^http:/, "模型 ") : "");

  if (insufficient) {
    $("answerArea").innerHTML = `
      <div class="insufficient">
        <b>现有资料不足以回答这一点。</b>
        <p>${esc(result.answer || "知识库里没有能支持这个结论的资料。")}</p>
      </div>`;
    renderSources([]);
    return;
  }

  const invalid = result.verification && result.verification.allCitationsValid === false;
  const note = invalid
    ? "引用校验未完全通过，请以原文为准。"
    : (citations.length ? "每条引用都可以在右侧出处里核对。" : "这条回答没有标注出处。");

  $("answerArea").innerHTML = `
    <article class="answer-card">
      <div class="answer-head">
        <i></i>
        <span>来自知识库的回答</span>
        ${modelNote ? `<span class="model">${esc(modelNote)}</span>` : ""}
      </div>
      <div class="answer">${formatAnswer(result.answer || "")}</div>
      <div class="answer-note">${esc(note)}</div>
    </article>`;

  renderSources(citations);

  $("answerArea").querySelectorAll("sup.ref").forEach((ref) => {
    const jump = () => {
      const target = document.getElementById(`source-${ref.dataset.ref}`);
      if (!target) return;
      target.scrollIntoView({ block: "center", behavior: "smooth" });
      target.classList.add("is-on");
      setTimeout(() => target.classList.remove("is-on"), 1800);
    };
    ref.addEventListener("click", jump);
    ref.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") { e.preventDefault(); jump(); }
    });
  });
}

async function ask(question) {
  const q = String(question || "").trim();
  if (!q) return;

  $("question").value = q;
  const button = document.querySelector(".ask .btn-primary");
  if (button) button.disabled = true;

  // 连点两下推荐问题不该发两份请求：后一次顶掉前一次。
  if (inflight) {
    cancelled = true;
    inflight.abort();
  }
  cancelled = false;
  setLoading();

  const controller = new AbortController();
  inflight = controller;
  const gate = setTimeout(() => controller.abort(), ASK_TIMEOUT);
  const started = Date.now();
  const tick = setInterval(() => {
    const el = $("kbWait");
    if (!el) return;
    const secs = Math.round((Date.now() - started) / 1000);
    const label = secs < 5 ? "检索资料中" : secs < 20 ? "正在组织回答" : secs < 45 ? "还在处理" : "模型有点慢，还在等";
    el.textContent = label + " · " + secs + " 秒";
  }, 1000);

  try {
    const result = await postJson(`${API}/chat`, { message: q }, controller.signal);
    renderAnswer(result);
    const url = new URL(location.href);
    url.searchParams.set("q", q);
    history.replaceState(null, "", url);
  } catch (e) {
    if (e.name === "AbortError") {
      setError(cancelled ? "先不等了。" : "等了太久，没有回应。", true);
    } else if (e.status === 429) {
      setError("问得有点快" + (e.retryAfter ? "，约 " + e.retryAfter + " 秒后再问" : "，缓一分钟再问"), false);
    } else if (e.status === 422) {
      setError("这个问题太长了，删短一点再问。", false);
    } else if (e.status >= 500) {
      setError("知识库暂时不可用。", true);
    } else {
      setError("暂时读不到知识库。", true);
    }
  } finally {
    clearTimeout(gate);
    clearInterval(tick);
    if (inflight === controller) inflight = null;
    if (button) button.disabled = false;
  }
}

$("askForm").addEventListener("submit", (e) => {
  e.preventDefault();
  ask($("question").value);
});

renderSuggestions();
loadContent();

const params = new URLSearchParams(location.search);
const initial = params.get("q");
if (initial) {
  ask(initial);
} else {
  $("question").focus();
}
