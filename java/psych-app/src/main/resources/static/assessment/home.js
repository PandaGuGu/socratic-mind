/**
 * 量表首页：开始一份、我的记录、最近 30 天。
 *
 * 趋势图从房间里搬到这里，理由和用户说的一致：
 * 房间要的是"这一轮此刻怎么样"，跨会话的曲线属于记录模块——
 * 放在房间里，它既不参与流程，又和"窗外"的记录混在一起。
 */
(function () {
  var API = SM.API;
  var $ = function (id) { return document.getElementById(id); };

  var S = { instruments: [], pick: null, runs: [] };

  /* ---------------- 开始一份 ---------------- */

  function renderPicks() {
    var box = $("picks");
    if (!S.instruments.length) {
      box.innerHTML = "<p class='hint'>还没有可用的量表。请联系运营在后台发布一份。</p>";
      $("btnStart").disabled = true;
      return;
    }
    box.innerHTML = S.instruments.map(function (inst) {
      var on = S.pick && S.pick.code === inst.code;
      return "<button class='pick' type='button' data-code='" + SM.esc(inst.code) + "'" +
        " aria-pressed='" + (on ? "true" : "false") + "'>" +
        "<b>" + SM.esc(inst.title) + "</b>" +
        "<span>" + SM.esc(inst.code) + " v" + SM.esc(inst.version) + " · " +
        inst.itemCount + " 题 · 满分 " + inst.maxTotal + "</span></button>";
    }).join("");

    Array.prototype.forEach.call(box.querySelectorAll(".pick"), function (btn) {
      btn.addEventListener("click", function () {
        var code = btn.getAttribute("data-code");
        S.pick = S.instruments.filter(function (i) { return i.code === code; })[0] || null;
        renderPicks();
      });
    });
    $("btnStart").disabled = !S.pick;
  }

  function start() {
    if (!S.pick) return;
    var purpose = document.querySelector("input[name=purpose]:checked");
    location.href = "run.html?instrument=" + encodeURIComponent(S.pick.code) +
      "&purpose=" + encodeURIComponent(purpose ? purpose.value : "standalone");
  }

  /* ---------------- 我的记录 ---------------- */

  function renderRecords() {
    var items = S.runs.filter(function (r) { return r.status === "submitted"; });
    $("recordsNote").hidden = items.length > 0;
    $("records").innerHTML = items.map(function (r) {
      // 差值只跟"同一量表的上一份"比：跨量表的总分不可比。
      var older = items.filter(function (o) {
        return o.instrument === r.instrument && o.total != null && o.submittedAt &&
          r.submittedAt && o.submittedAt < r.submittedAt;
      })[0];
      var delta = (older && older.total != null && r.total != null) ? r.total - older.total : null;
      var deltaText = delta == null ? "" :
        "<span class='delta'>" + (delta === 0 ? "±0" : (delta > 0 ? "+" + delta : String(delta))) + "</span>";
      var safety = r.safetyStatus === "hold" ? "<span class='flag'>已转介</span>" : "";
      return "<li><a href='record.html?id=" + encodeURIComponent(r.runId) + "'>" +
        "<span class='when'>" + SM.esc(SM.date(r.submittedAt)) + "</span>" +
        "<span class='what'>" + SM.esc(r.instrument) + " v" + SM.esc(r.instrumentVersion) +
        " · " + SM.esc(r.bandLabel || "—") + "</span>" +
        "<span class='score'>" + (r.total == null ? "—" : r.total) +
        "<i>/" + (r.maxTotal || "—") + "</i></span>" + deltaText + safety + "</a></li>";
    }).join("");
  }

  /* ---------------- 此刻的状态 ---------------- */

  function renderMoodScale() {
    var box = $("moodScale");
    var html = "";
    for (var v = 0; v <= 10; v++) {
      html += "<button type='button' data-score='" + v + "'>" + v + "</button>";
    }
    box.innerHTML = html;

    Array.prototype.forEach.call(box.querySelectorAll("button"), function (btn) {
      btn.addEventListener("click", function () {
        var score = Number(btn.getAttribute("data-score"));
        SM.request(API + "/mood", { method: "POST", body: { score: score } })
          .then(function () {
            Array.prototype.forEach.call(box.querySelectorAll("button"), function (b) {
              b.classList.toggle("on", Number(b.getAttribute("data-score")) === score);
            });
            SM.note($("moodNote"), "记下了 · " + score + " 分。");
            loadTrend();
          })
          .catch(function (err) {
            SM.note($("moodNote"), err.message);
          });
      });
    });
  }

  /* ---------------- 最近 30 天 ---------------- */

  function dayKey(v) {
    var d = new Date(v);
    if (isNaN(d.getTime())) return String(v).slice(0, 10);
    var p = function (n) { return (n < 10 ? "0" : "") + n; };
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate());
  }

  function ms(key) {
    var parts = key.split("-");
    return Date.UTC(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
  }

  function draw(mood, scores) {
    var box = $("chart");
    var moodPoints = (mood || []).map(function (d) {
      // 新接口给 value（MoodDay），旧接口给 average；两个都认，免得一处改名整条线消失。
      var raw = d.value != null ? d.value : d.average;
      return { day: d.date, v: raw / 10 };
    });
    var marks = (scores || []).map(function (s) {
      return { day: dayKey(s.date), ratio: s.max ? s.total / s.max : 0, total: s.total };
    });

    if (!moodPoints.length && !marks.length) {
      box.innerHTML = "<p class='hint'>这 30 天还没有记录。点一次情绪刻度，或者填一份量表，这里就会有一条线。</p>";
      return;
    }

    var days = moodPoints.map(function (p) { return p.day; })
      .concat(marks.map(function (m) { return m.day; })).sort();
    var min = ms(days[0]);
    var max = ms(days[days.length - 1]);
    var span = Math.max(max - min, 86400000);

    var W = 640, H = 160, PAD = 24;
    var x = function (d) { return PAD + (ms(d) - min) / span * (W - PAD * 2); };
    var yOf = function (ratio) { return H - PAD - ratio * (H - PAD * 2); };

    var out = "<line x1='" + PAD + "' y1='" + (H - PAD) + "' x2='" + (W - PAD) + "' y2='" +
      (H - PAD) + "' stroke='var(--rule)' stroke-width='1'/>";

    // 情绪线：只连相邻的日子，中间断了就断开。
    var segment = [];
    var flush = function () {
      if (segment.length > 1) {
        out += "<polyline points='" + segment.join(" ") + "' fill='none' stroke='var(--ink-3)' " +
          "stroke-width='1.3' stroke-linejoin='round'/>";
      }
      segment = [];
    };
    var prev = null;
    moodPoints.forEach(function (p) {
      if (prev && (ms(p.day) - ms(prev)) / 86400000 > 1.5) flush();
      segment.push(x(p.day) + "," + yOf(p.v));
      prev = p.day;
      out += "<circle cx='" + x(p.day) + "' cy='" + yOf(p.v) + "' r='2' fill='var(--ink-3)'/>";
    });
    flush();

    // 量表：短竖线，按满分归一化；不连线，因为测量是离散事件。
    marks.forEach(function (m) {
      var cx = x(m.day);
      var cy = yOf(m.ratio);
      out += "<line x1='" + cx + "' y1='" + (cy - 4) + "' x2='" + cx + "' y2='" + (cy + 4) +
        "' stroke='var(--accent)' stroke-width='2' stroke-linecap='round'/>";
    });

    var first = days[0].slice(5), last = days[days.length - 1].slice(5);
    out += "<text x='" + PAD + "' y='" + (H - 6) + "' font-size='9' fill='var(--ink-3)' " +
      "font-family='var(--mono)'>" + SM.esc(first) + "</text>" +
      "<text x='" + (W - PAD) + "' y='" + (H - 6) + "' text-anchor='end' font-size='9' " +
      "fill='var(--ink-3)' font-family='var(--mono)'>" + SM.esc(last) + "</text>";

    box.innerHTML = "<svg viewBox='0 0 " + W + " " + H + "' role='img' " +
      "aria-label='情绪自评与量表总分的时间序列'>" + out + "</svg>";
  }

  function loadTrend() {
    SM.request(API + "/trend?days=30").then(function (trend) {
      draw((trend && trend.mood) || [], (trend && trend.points) || []);
    }).catch(function () {
      draw([], []);
    });
  }

  /* ---------------- 启动 ---------------- */

  function boot() {
    $("btnStart").addEventListener("click", start);
    renderMoodScale();

    SM.request(API + "/instruments").then(function (list) {
      S.instruments = list || [];
      if (S.instruments.length === 1) S.pick = S.instruments[0];
      renderPicks();
    }).catch(function (err) {
      $("picks").innerHTML = "<p class='hint'>" + SM.esc(err.message) + "</p>";
    });

    SM.request(API + "/runs?limit=30").then(function (list) {
      S.runs = (list || []).slice();
      renderRecords();
    }).catch(function () {
      $("recordsNote").hidden = false;
      $("recordsNote").textContent = "读不到记录：这一页需要同一台设备上的身份令牌。";
    });

    loadTrend();
  }

  boot();
})();
