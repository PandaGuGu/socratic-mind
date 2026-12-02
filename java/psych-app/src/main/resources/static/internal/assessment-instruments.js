/**
 * 量表库页：版本状态与签字。
 *
 * 与「施测记录」分开的理由：那一页回答"有没有人用完"，这一页回答"这份题能不能给人做"。
 * 两个问题对应两种权限（读数据 / 改内容 / 签字），挤在一个页面里，
 * 看数据的人会顺手点掉一个发布按钮。
 */
(function () {
  var API = "/api/internal/assessments";
  var $ = function (id) { return document.getElementById(id); };

  function esc(v) {
    return String(v == null ? "" : v)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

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

  function renderCandidates(ov) {
    var list = ov.candidates || [];
    var role = document.documentElement.dataset.role || "";
    var canSign = role === "admin" || role === "reviewer";

    if (!list.length) {
      $("reviewList").innerHTML = "";
      $("reviewNote").hidden = false;
      $("reviewNote").textContent = "目录里没有可审核的量表配置。";
      return;
    }
    $("reviewNote").hidden = true;

    $("reviewList").innerHTML = list.map(function (c) {
      var state = c.published ? "已发布"
        : (c.decision === "approve" ? "已签字待发布"
          : (c.decision === "reject" ? "已驳回" : "待签字"));
      var cls = c.published ? "ok" : (c.decision === "reject" ? "safety" : "wait");
      var who = c.reviewer ? " · " + esc(c.reviewer) : "";
      var stamp = c.reviewedAt ? " · " + esc(date(c.reviewedAt)) : "";
      var actions = canSign && !c.published
        ? "<div style='margin-top:6px'><button class='btn' data-code='" + esc(c.code) +
          "' data-version='" + esc(c.version) + "' data-decision='approve' type='button'>通过并发布</button> " +
          "<button class='btn' data-code='" + esc(c.code) + "' data-version='" + esc(c.version) +
          "' data-decision='reject' type='button'>驳回</button></div>"
        : (c.published ? "" : "<div class='evidence'>需要审核者或管理员签字才能发布</div>");
      return "<li><span class='pill " + cls + "'>" + state + "</span> <span class='mono'>" +
        esc(c.code) + " v" + esc(c.version) + who + stamp + "</span><br>" + esc(c.title) +
        " · " + c.itemCount + " 题 · 满分 " + c.maxTotal + actions + "</li>";
    }).join("");

    Array.prototype.forEach.call($("reviewList").querySelectorAll("button[data-decision]"), function (btn) {
      btn.addEventListener("click", function () {
        sign(btn.getAttribute("data-code"), btn.getAttribute("data-version"),
          btn.getAttribute("data-decision"), btn);
      });
    });
  }

  function renderPublished(ov) {
    var list = ov.instruments || [];
    $("instruments").innerHTML = list.map(function (i) {
      return "<li><span class='mono'>" + esc(i.code) + " v" + esc(i.version) + "</span><br>" +
        esc(i.title) + " · " + i.itemCount + " 题 · 满分 " + i.maxTotal + "</li>";
    }).join("") || "<li class='mono'>还没有已发布的量表</li>";
  }

  function sign(code, version, decision, button) {
    button.disabled = true;
    fetch(API + "/instruments/" + encodeURIComponent(code) + "/" + encodeURIComponent(version) + "/review", {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({
        decision: decision,
        note: decision === "approve" ? "后台核对题干、计分与阈值出处" : "退回修改"
      })
    }).then(function (res) {
      return res.text().then(function (text) {
        if (!res.ok) {
          var data = null;
          try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
          throw new Error((data && data.message) || ("签字失败（" + res.status + "）"));
        }
        return load();
      });
    }).catch(function (err) {
      button.disabled = false;
      $("reviewNote").hidden = false;
      $("reviewNote").textContent = /操作者令牌|OPERATOR_REQUIRED/.test(err.message)
        ? "签字要用审核者身份：先在「登录」页以审核者或管理员登录，再来签。"
        : err.message;
    });
  }

  function load() {
    return get(API + "?limit=1").then(function (ov) {
      renderCandidates(ov);
      renderPublished(ov);
    }).catch(function (err) {
      $("reviewNote").hidden = false;
      $("reviewNote").textContent = err.status === 403
        ? "当前身份看不到量表库。"
        : ("读取失败：" + err.message);
    });
  }

  $("refreshBtn").addEventListener("click", function () {
    load();
    // 编辑器有自己的刷新入口：这里只重渲染列表，不动正在编辑的内容。
  });
  load();
})();
