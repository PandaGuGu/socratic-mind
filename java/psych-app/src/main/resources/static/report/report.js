/**
 * 报告页：一次施测的四个段落。
 *
 * 这里没有任何"生成"动作：数字、档位、逐题都由后端算好，
 * 页面只负责排版与画两根线。所以这份报告可以打印、可以贴在病历里，
 * 也可以被人指着问"这个 12 分怎么来的"——答案是逐题列表，不是模型。
 */
(function () {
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
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate());
  }

  function token() {
    var m = location.search.match(/[?&]t=([^&]+)/);
    return m ? decodeURIComponent(m[1]) : null;
  }

  function dead() {
    $("page").hidden = true;
    $("dead").hidden = false;
  }

  function render(r) {
    $("title").textContent = r.title;
    var purpose = { pre: "基线", post: "对照", standalone: "自测" }[r.purpose] || r.purpose;
    $("meta").textContent = [r.instrument + " v" + r.instrumentVersion, purpose, date(r.submittedAt)]
      .filter(Boolean).join(" · ");
    $("foot").textContent = "报告编号 " + r.runId + " · 一次性链接 · 打开即失效";

    $("total").textContent = r.total == null ? "—" : r.total;
    $("max").textContent = r.maxTotal ? " / " + r.maxTotal : "";
    $("band").innerHTML = r.bandLabel
      ? "档位：<b>" + esc(r.bandLabel) + "</b>" +
        (r.bandRange ? "　" + esc(r.bandRange) + " 分" : "")
      : "";
    $("evidence").textContent = r.bandEvidence ? "阈值出处：" + r.bandEvidence : "";

    if (r.previousTotal != null && r.delta != null) {
      var diff = r.delta;
      var word = diff === 0 ? "与上次相同"
        : (diff < 0 ? "比上次低 " + Math.abs(diff) + " 分" : "比上次高 " + diff + " 分");
      $("delta").textContent = "上次 " + r.previousTotal + " 分（" + date(r.previousAt) + "）→ 这次 " +
        r.total + " 分 · " + word;
      $("delta").hidden = false;
    }

    $("items").innerHTML = (r.answers || []).map(function (a) {
      var none = a.ordinal < 0;
      return "<li>" + esc(a.text) + "<br><span class='ans" + (none ? " none" : "") + "'>" +
        esc(a.label) + "</span>" +
        (a.evidenceSpan ? "<span class='why'>依据：" + esc(a.evidenceSpan) + "</span>" : "") +
        "</li>";
    }).join("");

    drawChart(r);

    if (r.safetyStatus === "hold") {
      var note = document.createElement("p");
      note.className = "fine";
      note.style.color = "var(--refer)";
      note.textContent = "本次作答中有一条安全条目被勾选（" + (r.safetyItem || "") +
        "），当事人已按转介流程获得求助路径。该条目不改变总分。";
      $("measureBlock").appendChild(note);
    }
  }

  /* ---------------- 图 ---------------- */

  function dayKey(value) {
    var d = new Date(value);
    if (isNaN(d.getTime())) return String(value).slice(0, 10);
    var p = function (n) { return (n < 10 ? "0" : "") + n; };
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate());
  }

  function ms(key) {
    var parts = key.split("-");
    return Date.UTC(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
  }

  function drawChart(r) {
    var mood = (r.mood || []).map(function (m) { return { day: m.date, v: m.value / 10 }; });
    var scores = (r.scores || []).map(function (s) {
      return { day: dayKey(s.date), v: s.max ? s.total / s.max : 0, total: s.total };
    });
    var all = mood.concat(scores);
    if (all.length < 2) {
      $("chart").innerHTML = "<p class='hint'>还不够画一条线：至少要有两次记录（量表或情绪刻度）。</p>";
      return;
    }

    var days = all.map(function (p) { return p.day; }).sort();
    var min = ms(days[0]);
    var max = ms(days[days.length - 1]);
    var span = Math.max(max - min, 86400000);

    var W = 640, H = 170, PAD = 26;
    var x = function (day) { return PAD + (ms(day) - min) / span * (W - PAD * 2); };
    var y = function (ratio) { return H - PAD - ratio * (H - PAD * 2); };

    function line(points, color, width) {
      var d = points.map(function (p, i) {
        return (i === 0 ? "M" : "L") + x(p.day).toFixed(1) + " " + y(p.v).toFixed(1);
      }).join(" ");
      return "<path d='" + d + "' fill='none' stroke='" + color + "' stroke-width='" + width +
        "' stroke-linejoin='round' stroke-linecap='round'></path>";
    }

    var dots = scores.map(function (p) {
      return "<circle cx='" + x(p.day).toFixed(1) + "' cy='" + y(p.v).toFixed(1) +
        "' r='3' fill='var(--accent)'></circle>";
    }).join("");

    var axis = "<line x1='" + PAD + "' y1='" + (H - PAD) + "' x2='" + (W - PAD) + "' y2='" +
      (H - PAD) + "' stroke='var(--rule)' stroke-width='1'></line>";

    var labels = "<text x='" + PAD + "' y='" + (H - 6) + "' font-size='9' fill='var(--ink-3)' " +
      "font-family='var(--mono)'>" + esc(days[0].slice(5)) + "</text>" +
      "<text x='" + (W - PAD) + "' y='" + (H - 6) + "' text-anchor='end' font-size='9' " +
      "fill='var(--ink-3)' font-family='var(--mono)'>" + esc(days[days.length - 1].slice(5)) + "</text>";

    $("chart").innerHTML = "<svg viewBox='0 0 " + W + " " + H + "' role='img' " +
      "aria-label='量表总分与情绪刻度的时间序列'>" + axis +
      (mood.length > 1 ? line(mood, "var(--ink-3)", 1.4) : "") +
      (scores.length > 1 ? line(scores, "var(--accent)", 1.8) : "") + dots + labels + "</svg>";
  }

  function boot() {
    var t = token();
    if (!t) { dead(); return; }

    fetch("/api/share/assessment/" + encodeURIComponent(t), { headers: { Accept: "application/json" } })
      .then(function (res) {
        if (!res.ok) throw new Error(String(res.status));
        return res.json();
      })
      .then(render)
      .catch(dead);
  }

  boot();
})();
