/**
 * 作答页：一屏一题。
 *
 * 每一题点完立刻落库（不是攒到提交再发）：中途关掉浏览器只丢当前这一题。
 * 自由描述只给"像哪一档"的建议，用户点了"就用这个"才算答——量表的前提是自己判断。
 */
(function () {
  var API = SM.API;
  var $ = function (id) { return document.getElementById(id); };

  var S = { instrument: null, run: null, index: 0, answers: {}, submitted: false };

  function currentItem() {
    return S.instrument.items[S.index];
  }

  function renderQuestion() {
    var item = currentItem();
    var total = S.instrument.items.length;
    $("progressText").textContent = "第 " + (S.index + 1) + " / " + total + " 题";
    $("progressBar").style.width = (S.index / total * 100) + "%";
    $("stem").textContent = item.text;

    var chosen = S.answers[item.linkId];
    $("options").innerHTML = item.options.map(function (opt, i) {
      var on = chosen === opt.ordinal;
      return "<button class='opt' type='button' data-ordinal='" + opt.ordinal + "'" +
        " aria-pressed='" + (on ? "true" : "false") + "'><span class='k'>" + (i + 1) +
        "</span><span>" + SM.esc(opt.label) + "</span></button>";
    }).join("");

    Array.prototype.forEach.call($("options").querySelectorAll(".opt"), function (btn) {
      btn.addEventListener("click", function () {
        choose(Number(btn.getAttribute("data-ordinal")));
      });
    });

    $("btnPrev").hidden = S.index === 0;
    $("btnSubmit").hidden = S.index !== total - 1;
    $("btnSubmit").disabled = false;
    $("suggest").hidden = true;
    $("suggest").innerHTML = "";
    $("freeText").value = "";
    $("askHint").textContent = "选一个最接近的选项。";
    $("askHint").style.color = "";
  }

  function choose(ordinal, extra) {
    var item = currentItem();
    S.answers[item.linkId] = ordinal;

    var body = { linkId: item.linkId, ordinal: ordinal, source: "manual" };
    if (extra && extra.source === "conversation") {
      body.source = "conversation";
      body.rawAnswer = extra.raw;
      body.evidenceSpan = extra.span;
    }
    SM.request(API + "/runs/" + encodeURIComponent(S.run.runId) + "/answers", {
      method: "POST", body: body
    }).catch(function (err) {
      $("askHint").textContent = err.message;
      $("askHint").style.color = "var(--refer)";
    });

    if (S.index < S.instrument.items.length - 1) S.index++;
    renderQuestion();
  }

  function interpret() {
    var text = $("freeText").value.trim();
    if (!text) {
      $("askHint").textContent = "先写一句，比如：几乎每天，晚上最明显";
      $("askHint").style.color = "var(--refer)";
      return;
    }
    $("btnInterpret").disabled = true;
    SM.request(API + "/runs/" + encodeURIComponent(S.run.runId) + "/interpret", {
      method: "POST", body: { linkId: currentItem().linkId, text: text }
    }).then(function (s) {
      var box = $("suggest");
      box.hidden = false;
      var label = SM.esc(s.label);
      var head = s.confident
        ? "这句话听起来接近 <b>" + label + "</b>（依据「" + SM.esc(s.span) + "」）"
        : SM.esc(s.ask || "这句话里出现了两种频率。") + " 更重的一面是 <b>" + label + "</b>";
      box.innerHTML = head + "<button type='button' id='useSuggest'>" +
        (s.confident ? "就用这个" : "按这个填") + "</button>";
      $("useSuggest").addEventListener("click", function () {
        choose(s.ordinal, { source: "conversation", raw: text, span: s.span });
      });
    }).catch(function (err) {
      $("askHint").textContent = err.message;
      $("askHint").style.color = "var(--refer)";
    }).then(function () {
      $("btnInterpret").disabled = false;
    });
  }

  function submit() {
    $("btnSubmit").disabled = true;
    SM.request(API + "/runs/" + encodeURIComponent(S.run.runId) + "/submit", { method: "POST" })
      .then(function (run) {
        S.submitted = true;
        location.href = "record.html?id=" + encodeURIComponent(run.runId);
      })
      .catch(function (err) {
        $("btnSubmit").disabled = false;
        $("askHint").textContent = err.message;
        $("askHint").style.color = "var(--refer)";
      });
  }

  function pickUp() {
    var code = SM.param("instrument");
    var purpose = SM.param("purpose") || "standalone";
    if (!code) { location.replace("./index.html"); return; }

    SM.request(API + "/instruments").then(function (list) {
      S.instrument = (list || []).filter(function (i) { return i.code === code; })[0];
      if (!S.instrument) throw new Error("没有这个量表：" + code);
      $("title").textContent = S.instrument.title;
      return SM.request(API + "/runs", { method: "POST", body: { instrument: code, purpose: purpose } });
    }).then(function (run) {
      S.run = run;
      S.index = 0;
      S.answers = {};
      renderQuestion();
    }).catch(function (err) {
      $("stem").textContent = "开不了这一轮：" + err.message;
      $("stem").style.color = "var(--refer)";
    });
  }

  function bind() {
    $("btnPrev").addEventListener("click", function () {
      if (S.index > 0) { S.index--; renderQuestion(); }
    });
    $("btnSubmit").addEventListener("click", submit);
    $("btnInterpret").addEventListener("click", interpret);
    $("freeText").addEventListener("keydown", function (e) {
      if (e.key === "Enter") { e.preventDefault(); interpret(); }
    });
    document.addEventListener("keydown", function (e) {
      var tag = (e.target && e.target.tagName) || "";
      if (tag === "INPUT" || tag === "TEXTAREA") return;
      var n = Number(e.key);
      if (n >= 1 && n <= 4 && S.instrument) {
        var item = currentItem();
        if (item && item.options[n - 1]) choose(item.options[n - 1].ordinal);
      }
    });
  }

  bind();
  pickUp();
})();
