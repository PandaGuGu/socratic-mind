/**
 * 施测记录页：完成率、档位分布、最近施测、逐题明细。
 *
 * 只读。改题与签字在「量表与审核」，这一页不开任何写入口——
 * 看数据的人与改量表的人可以是同一个，但不该在同一屏上顺手做掉。
 */
(function () {
  var API = "/api/internal/assessments";
  var $ = function (id) { return document.getElementById(id); };

  var S = { limit: 50, overview: null, selected: null };

  var STATUS_LABEL = { open: "未提交", partial: "答到一半", submitted: "已提交", expired: "已过期", cancelled: "已取消" };
  var PURPOSE_LABEL = { pre: "基线", post: "对照", standalone: "自测" };

  function esc(v) {
    return String(v == null ? "" : v)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function pct(v) { return (Math.round((v || 0) * 1000) / 10).toFixed(1) + "%"; }

  function date(v) {
    if (!v) return "—";
    var d = new Date(v);
    if (isNaN(d.getTime())) return String(v);
    var p = function (n) { return (n < 10 ? "0" : "") + n; };
    return p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }

  function get(path) {
    return fetch(path, { headers: { Accept: "application/json" } }).then(function (res) {
      return res.text().then(function (text) {
        var data = null;
        try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
        if (!res.ok) {
          var err = new Error((data && data.message) || ("请求失败（" + res.status + "）"));
          err.status = res.status;
          throw err;
        }
        return data;
      });
    });
  }

  function renderStats(ov) {
    var items = [
      ["施测数", ov.total, "窗口内最近 " + S.limit + " 条"],
      ["已提交", ov.submitted, "完成一轮才算"],
      ["完成率", pct(ov.completionRate), "答到一半的计入未完成"],
      ["安全命中", ov.safetyHolds, "安全条目非零即计数"]
    ];
    $("stats").innerHTML = items.map(function (it) {
      return "<div class='stat'><dt>" + esc(it[0]) + "</dt><dd>" + esc(it[1]) + "</dd>" +
        "<div class='sub'>" + esc(it[2]) + "</div></div>";
    }).join("");
  }

  function renderBars(ov) {
    var bands = ov.bands || [];
    var total = bands.reduce(function (sum, b) { return sum + b.count; }, 0);
    $("emptyBars").hidden = total > 0;
    $("bars").innerHTML = bands.map(function (b) {
      var width = total === 0 ? 0 : Math.round(b.count / total * 100);
      return "<div class='bar-row'><span>" + esc(b.label || b.code) + "</span>" +
        "<span class='bar-track'><i class='bar-fill' style='width:" + width + "%'></i></span>" +
        "<span class='mono'>" + b.count + "</span></div>";
    }).join("");
  }

  function renderRows(ov) {
    var rows = ov.rows || [];
    $("emptyRows").hidden = rows.length > 0;
    $("rows").innerHTML = rows.map(function (r) {
      var status = "<span class='pill " + (r.status === "submitted" ? "ok" : "wait") + "'>" +
        esc(STATUS_LABEL[r.status] || r.status) + "</span>";
      var safety = r.safetyStatus === "hold" ? "<span class='pill safety'>已转介</span>" : "—";
      return "<tr class='row" + (S.selected === r.runId ? " is-on" : "") + "' data-id='" + esc(r.runId) + "'>" +
        "<td class='mono'>" + esc(date(r.startedAt)) + "</td>" +
        "<td>" + esc(r.instrument) + " v" + esc(r.instrumentVersion) + "</td>" +
        "<td>" + esc(PURPOSE_LABEL[r.purpose] || r.purpose) + "</td>" +
        "<td>" + status + "</td>" +
        "<td class='mono'>" + (r.total == null ? "—" : r.total) + "</td>" +
        "<td>" + esc(r.bandLabel || "—") + "</td>" +
        "<td>" + safety + "</td></tr>";
    }).join("");

    Array.prototype.forEach.call($("rows").querySelectorAll(".row"), function (tr) {
      tr.addEventListener("click", function () { openDetail(tr.getAttribute("data-id")); });
    });
  }

  function openDetail(runId) {
    S.selected = runId;
    renderRows(S.overview);
    $("detailBox").hidden = false;
    $("detailId").textContent = runId;
    $("detailBody").innerHTML = "<p class='empty2'>读取中…</p>";

    get(API + "/" + encodeURIComponent(runId)).then(function (d) {
      var head = "<p class='mono'>" + esc(d.instrument) + " v" + esc(d.instrumentVersion) + " · " +
        esc(STATUS_LABEL[d.status] || d.status) + " · 总分 " +
        (d.total == null ? "—" : d.total) + (d.maxTotal ? " / " + d.maxTotal : "") +
        (d.bandLabel ? " · " + esc(d.bandLabel) : "") + "</p>";
      var evidence = d.bandEvidence
        ? "<p class='evidence'>档位出处：" + esc(d.bandEvidence) + "</p>" : "";
      var safety = d.safetyStatus === "hold"
        ? "<p class='evidence'>安全条目命中：" + esc(d.safetyItem || "") + "（已按转介流程处理，不自动外呼）</p>" : "";
      var rows = (d.answers || []).map(function (a, i) {
        var none = a.ordinal < 0;
        return "<li><span class='n'>" + (i + 1) + "</span>" + esc(a.itemText) + "<br>" +
          "<span class='ans" + (none ? " none" : "") + "'>" + esc(a.label) + "</span>" +
          (a.evidenceSpan ? "<div class='evidence'>依据片段：" + esc(a.evidenceSpan) + "</div>" : "") +
          "</li>";
      }).join("");
      $("detailBody").innerHTML = head + evidence + safety + "<ul class='q-list'>" + rows + "</ul>";
    }).catch(function (err) {
      if (err.status === 403) {
        $("detailBody").innerHTML = "<div class='lock'>逐题明细只对管理员可见。" +
          "列表里的总分与档位不涉及题目内容，所以审核者与运营可以看；" +
          "每一题答了什么属于会话原文等级，需要更高的身份。</div>";
      } else {
        $("detailBody").innerHTML = "<div class='lock'>" + esc(err.message) + "</div>";
      }
    });
  }

  function load() {
    return get(API + "?limit=" + S.limit).then(function (ov) {
      S.overview = ov;
      $("rangeNote").textContent = "最近 " + ov.total + " 条 · 其中 " + ov.submitted + " 条已提交";
      renderStats(ov);
      renderBars(ov);
      renderRows(ov);
      if (S.selected) {
        var still = (ov.rows || []).some(function (r) { return r.runId === S.selected; });
        if (!still) { $("detailBox").hidden = true; S.selected = null; }
      }
    }).catch(function (err) {
      $("rows").innerHTML = "";
      $("emptyRows").hidden = false;
      $("emptyRows").textContent = err.status === 403
        ? "当前身份没有查看施测列表的权限。"
        : ("读取失败：" + err.message);
    });
  }

  function bind() {
    $("refreshBtn").addEventListener("click", load);
    $("limitBtn").addEventListener("click", function () {
      S.limit = S.limit === 50 ? 200 : 50;
      $("limitBtn").textContent = S.limit === 50 ? "只看 50 条" : "看 200 条";
      load();
    });
  }

  bind();
  load();
})();
