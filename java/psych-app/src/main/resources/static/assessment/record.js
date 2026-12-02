/**
 * 单次测量的记录页：分数、出处、逐题、分享。
 *
 * 与 /report/ 的区别：这一页是"本人回看"，带操作（生成/撤回链接、打印）；
 * 那一页是"别人凭一次性链接看一次"，只读。两边渲染同一份事实，但动作不同。
 */
(function () {
  var API = SM.API;
  var $ = function (id) { return document.getElementById(id); };
  var S = { run: null };

  var PURPOSE = { pre: "基线", post: "对照", standalone: "自测" };

  function render(run) {
    S.run = run;
    $("title").textContent = run.instrumentTitle || run.instrument;
    $("meta").textContent = [run.instrument + " v" + run.instrumentVersion,
      PURPOSE[run.purpose] || run.purpose, SM.stamp(run.submittedAt || run.startedAt)].join(" · ");

    $("total").textContent = run.total == null ? "—" : run.total;
    $("max").textContent = run.maxTotal ? " / " + run.maxTotal : "";
    $("band").innerHTML = run.bandLabel
      ? "档位：<b>" + SM.esc(run.bandLabel) + "</b>" +
        (run.bandRange ? "<span class=\"range\"> · " + SM.esc(run.bandRange) + " 分</span>" : "")
      : "";
    $("evidence").textContent = run.bandEvidence ? "阈值出处：" + run.bandEvidence : "";

    if (run.safetyStatus === "hold") {
      $("crisisBlock").hidden = false;
      $("crisisBlock").scrollIntoView({ block: "start" });
    }

    $("items").innerHTML = (run.answers || []).map(function (a) {
      var none = a.ordinal < 0;
      return "<li><span class='ans" + (none ? " none" : "") + "'>" + SM.esc(a.label) + "</span>" +
        (a.evidenceSpan ? "<span class='why'>依据：" + SM.esc(a.evidenceSpan) + "</span>" : "") +
        "</li>";
    }).join("");

    $("foot").textContent = "记录编号 " + run.runId + " · 自评量表 · 不诊断";

    loadDelta(run);
  }

  /** 与同一量表的上一条比：跨量表的总分不可比，所以只找同 code 的。 */
  function loadDelta(run) {
    SM.request(API + "/runs?limit=30").then(function (list) {
      var older = (list || []).filter(function (r) {
        return r.status === "submitted" && r.instrument === run.instrument &&
          r.total != null && r.runId !== run.runId && r.submittedAt && run.submittedAt &&
          r.submittedAt < run.submittedAt;
      })[0];
      if (!older || older.total == null || run.total == null) return;
      var diff = run.total - older.total;
      var word = diff === 0 ? "与上次相同"
        : (diff < 0 ? "比上次低 " + Math.abs(diff) + " 分" : "比上次高 " + diff + " 分");
      $("delta").textContent = "上次 " + older.total + " 分（" + SM.date(older.submittedAt) +
        "）→ 这次 " + run.total + " 分 · " + word;
      $("delta").hidden = false;
    }).catch(function () { /* 差值拿不到不影响本次结果 */ });
  }

  function share() {
    $("btnShare").disabled = true;
    SM.request(API + "/runs/" + encodeURIComponent(S.run.runId) + "/share", {
      method: "POST", body: { ttlHours: 24 }
    }).then(function (created) {
      var url = location.origin + created.path;
      var box = $("shareBox");
      box.hidden = false;
      box.innerHTML = "24 小时内有效，只能打开一次：<br><code>" + SM.esc(url) + "</code>";
      $("btnRevoke").hidden = false;
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(url).then(function () {
          box.innerHTML += "<br>已复制到剪贴板。";
        }, function () {});
      }
    }).catch(function (err) {
      $("shareBox").hidden = false;
      $("shareBox").textContent = err.message;
    }).then(function () {
      $("btnShare").disabled = false;
    });
  }

  function revoke() {
    $("btnRevoke").disabled = true;
    SM.request(API + "/runs/" + encodeURIComponent(S.run.runId) + "/share", { method: "DELETE" })
      .then(function (res) {
        $("shareBox").hidden = false;
        $("shareBox").textContent = "已撤回 " + ((res && res.revoked) || 0) + " 条未使用的链接。";
        $("btnRevoke").hidden = true;
      })
      .catch(function (err) {
        $("shareBox").hidden = false;
        $("shareBox").textContent = err.message;
      })
      .then(function () { $("btnRevoke").disabled = false; });
  }

  function copy() {
    var text = $("helpWords").textContent.trim();
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () { $("btnCopy").textContent = "已复制"; },
        function () {});
    }
  }

  function boot() {
    var id = SM.param("id");
    if (!id) { location.replace("./index.html"); return; }

    $("btnShare").addEventListener("click", share);
    $("btnRevoke").addEventListener("click", revoke);
    $("btnPrint").addEventListener("click", function () { window.print(); });
    $("btnCopy").addEventListener("click", copy);

    SM.request(API + "/runs/" + encodeURIComponent(id)).then(render).catch(function (err) {
      $("title").textContent = "打不开这条记录";
      $("meta").textContent = err.message;
    });
  }

  boot();
})();
