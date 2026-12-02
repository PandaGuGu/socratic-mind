/**
 * 量表编辑器：表单改题、手填档位、粘贴导入。
 *
 * 三条与后端约定一致的规则，界面上也要看得见：
 * 1. 保存 = 新版本，不是原地改。历史作答钉在旧版本上，改了就复算不出来。
 * 2. 保存不等于发布，还要一个人签字。
 * 3. 题目的 linkId 一旦存在就不能变——作答是按 linkId 存的，换了 id 等于换了题。
 */
(function () {
  var API = "/api/internal/assessments";
  var $ = function (id) { return document.getElementById(id); };
  var D = null;

  function esc(v) {
    return String(v == null ? "" : v)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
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

  function say(text) {
    $("editMsg").textContent = text || "";
  }

  /* ---------------- 载入 ---------------- */

  function loadList() {
    get(API + "?limit=1").then(function (ov) {
      var codes = [];
      (ov.candidates || []).forEach(function (c) {
        if (codes.indexOf(c.code) < 0) codes.push(c.code);
      });
      var select = $("editCode");
      var kept = select.value;
      select.innerHTML = codes.map(function (c) {
        return "<option value='" + esc(c) + "'>" + esc(c) + "</option>";
      }).join("");
      if (kept && codes.indexOf(kept) >= 0) select.value = kept;
      if (codes.length) loadDraft(select.value || codes[0]);
    }).catch(function (err) {
      say(err.status === 403 ? "需要运营或管理员身份。" : err.message);
    });
  }

  function loadDraft(code) {
    if (!code) return;
    get(API + "/instruments/" + encodeURIComponent(code) + "/draft").then(function (d) {
      D = JSON.parse(d.json);
      $("editForm").hidden = false;
      render();
      say("");
    }).catch(function (err) {
      $("editForm").hidden = true;
      say(err.status === 403 ? "改内容要用运营身份登录后再来。" : ("读不到：" + err.message));
    });
  }

  /* ---------------- 渲染 ---------------- */

  function maxTotal() {
    var scored = (D.items || []).filter(function (i) { return i.scored !== false; }).length;
    var span = Math.max(0, (D.answerOptions || []).length - 1);
    return scored * span;
  }

  function render() {
    $("fTitle").value = D.title || "";
    $("fSource").value = D.source || "";
    renderOptions();
    renderItems();
    renderBands();
    hint();
  }

  function renderOptions() {
    $("optList").innerHTML = (D.answerOptions || []).map(function (o, i) {
      return "<div class='erow'><span class='idx'>" + i + "</span><div class='fields'>" +
        "<div class='row3'>" +
        "<input type='text' class='o-label' placeholder='文案，如：好几天' value='" + esc(o.label) + "'>" +
        "<input type='text' class='o-code' placeholder='LOINC 编码（可空）' value='" + esc(o.code) + "'>" +
        "</div>" +
        "<input type='text' class='o-cues' placeholder='同义说法，用 / 分隔（自由描述映射用）' value='" +
        esc((o.cues || []).join("/")) + "'>" +
        "<button class='del' type='button' data-kind='opt' data-i='" + i + "'>删掉这一档</button>" +
        "</div></div>";
    }).join("");
  }

  function renderItems() {
    $("itemList").innerHTML = (D.items || []).map(function (it, i) {
      return "<div class='erow'><span class='idx'>" + (i + 1) + "</span><div class='fields'>" +
        "<input type='hidden' class='i-link' value='" + esc(it.linkId) + "'>" +
        "<input type='text' class='i-text' placeholder='题干' value='" + esc(it.text) + "'>" +
        "<div class='row3'>" +
        "<input type='text' class='i-code' placeholder='条目编码，如 44250-9 或 local:q1' value='" +
        esc(it.itemCode || "") + "'>" +
        "<span class='mono' style='align-self:center'>" + esc(it.linkId) + "</span>" +
        "</div>" +
        "<div class='flags'>" +
        "<label><input type='checkbox' class='i-req' " + (it.required ? "checked" : "") + ">必答</label>" +
        "<label><input type='checkbox' class='i-score' " + (it.scored !== false ? "checked" : "") + ">计分</label>" +
        "<label><input type='checkbox' class='i-rev' " + (it.reverse ? "checked" : "") + ">反向计分</label>" +
        "<label><input type='checkbox' class='i-safe' " + (it.safety ? "checked" : "") + ">安全题（答出即转介）</label>" +
        "</div>" +
        "<button class='del' type='button' data-kind='item' data-i='" + i + "'>删掉这题</button>" +
        "</div></div>";
    }).join("");
  }

  function renderBands() {
    $("bandList").innerHTML = (D.bands || []).map(function (b, i) {
      return "<div class='erow'><span class='idx'>" + (i + 1) + "</span><div class='fields'>" +
        "<div class='row4'>" +
        "<input type='text' class='b-label' placeholder='档名，如：中度' value='" + esc(b.label) + "'>" +
        "<input type='number' class='b-max' min='0' placeholder='上限' value='" + esc(b.max) + "'>" +
        "<input type='text' class='b-ev' placeholder='阈值出处（必填）' value='" + esc(b.evidence) + "'>" +
        "</div>" +
        "<div class='row3'>" +
        "<input type='text' class='b-code' placeholder='档位代码，如 moderate' value='" + esc(b.code) + "'>" +
        "<span class='mono' style='align-self:center' data-range='" + i + "'></span>" +
        "</div>" +
        "<button class='del' type='button' data-kind='band' data-i='" + i + "'>删掉这一档</button>" +
        "</div></div>";
    }).join("");
    paintRanges();
  }

  function paintRanges() {
    var bands = readBands();
    bands.forEach(function (b, i) {
      var lower = i === 0 ? 0 : Number(bands[i - 1].max) + 1;
      var cell = document.querySelector("[data-range='" + i + "']");
      if (cell) cell.textContent = "覆盖 " + lower + "–" + (isNaN(b.max) ? "?" : b.max);
    });
  }

  function hint() {
    var total = maxTotal();
    $("bandHint").textContent = "满分 " + total + "；上限必须递增，末档等于满分";
  }

  /* ---------------- 读回表单 ---------------- */

  function readOptions() {
    return [].map.call($("optList").querySelectorAll(".erow"), function (row, i) {
      return {
        code: row.querySelector(".o-code").value.trim(),
        label: row.querySelector(".o-label").value.trim(),
        ordinal: i,
        cues: row.querySelector(".o-cues").value.split("/").map(function (s) { return s.trim(); })
          .filter(function (s) { return s; })
      };
    });
  }

  function readItems() {
    return [].map.call($("itemList").querySelectorAll(".erow"), function (row, i) {
      var link = row.querySelector(".i-link").value.trim() || ("q" + (i + 1));
      return {
        linkId: link,
        itemCode: row.querySelector(".i-code").value.trim() || ("local:" + link),
        text: row.querySelector(".i-text").value.trim(),
        required: row.querySelector(".i-req").checked,
        scored: row.querySelector(".i-score").checked,
        reverse: row.querySelector(".i-rev").checked,
        safety: row.querySelector(".i-safe").checked ? "hold" : null
      };
    });
  }

  function readBands() {
    return [].map.call($("bandList").querySelectorAll(".erow"), function (row, i) {
      return {
        code: row.querySelector(".b-code").value.trim() || ("band" + (i + 1)),
        label: row.querySelector(".b-label").value.trim(),
        max: Number(row.querySelector(".b-max").value),
        evidence: row.querySelector(".b-ev").value.trim()
      };
    });
  }

  function collect() {
    D.title = $("fTitle").value.trim();
    D.source = $("fSource").value.trim();
    D.answerOptions = readOptions();
    D.items = readItems();
    D.bands = readBands();
    return D;
  }

  function localErrors() {
    var errors = [];
    if (!D.title) errors.push("标题不能为空");
    if (!D.source) errors.push("来源不能为空");
    if (D.items.length === 0) errors.push("至少要有一道题");
    if (D.answerOptions.length < 2) errors.push("至少要有两个选项");
    D.items.forEach(function (it) {
      if (!it.text) errors.push("有一道题没写题干");
    });
    var prev = -1;
    D.bands.forEach(function (b) {
      if (!b.label) errors.push("有一档没写名字");
      if (!b.evidence) errors.push("「" + (b.label || "未命名") + "」缺少阈值出处");
      if (!(b.max > prev)) errors.push("分档上限必须递进：" + b.label + " = " + b.max);
      prev = b.max;
    });
    if (D.bands.length && D.bands[D.bands.length - 1].max !== maxTotal()) {
      errors.push("末档上限应等于满分 " + maxTotal());
    }
    return errors;
  }

  /* ---------------- 保存 ---------------- */

  function save() {
    collect();
    var errors = localErrors();
    if (errors.length) { say(errors[0] + (errors.length > 1 ? "（还有 " + (errors.length - 1) + " 处）" : "")); return; }

    $("btnSaveForm").disabled = true;
    say("保存中…");
    fetch(API + "/instruments/draft", {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ json: JSON.stringify(D) })
    }).then(function (res) {
      return res.text().then(function (text) {
        var data = null;
        try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
        if (!res.ok) throw new Error((data && data.message) || ("保存失败（" + res.status + "）"));
        return data;
      });
    }).then(function (candidate) {
      say("已存为 v" + candidate.version + "，等签字后发布。");
      loadList();
    }).catch(function (err) {
      say(/操作者令牌|OPERATOR_REQUIRED/.test(err.message) ? "保存要用运营身份登录。" : err.message);
    }).then(function () {
      $("btnSaveForm").disabled = false;
    });
  }

  /* ---------------- 粘贴导入 ---------------- */

  function parse(text) {
    var items = [];
    var options = [];
    text.split(/\r?\n/).forEach(function (line) {
      var s = line.trim();
      if (!s) return;

      var opt = s.match(/^(?:选项|答案)\s*[:：]\s*(.+)$/);
      if (opt) {
        options = opt[1].split(/[\/|、]/).map(function (x) { return x.trim(); })
          .filter(function (x) { return x; });
        return;
      }
      var numbered = s.match(/^(?:\d+[.、)．]|[-•·])\s*(.+)$/);
      items.push(numbered ? numbered[1].trim() : s);
    });
    return { items: items, options: options };
  }

  function doImport() {
    var text = $("importText").value;
    var parsed = parse(text);
    if (!parsed.items.length) { $("importMsg").textContent = "没解析出题目"; return; }

    var next = D.items.length + 1;
    D.items = parsed.items.map(function (t, i) {
      return {
        linkId: "q" + (next + i),
        itemCode: "local:q" + (next + i),
        text: t,
        required: true,
        scored: true,
        reverse: false,
        safety: null
      };
    });

    if (parsed.options.length >= 2) {
      D.answerOptions = parsed.options.map(function (label, i) {
        return { code: "", label: label, ordinal: i, cues: [] };
      });
    }

    // 题变了，旧的末档上限就不对了：给一个能直接保存的默认分档，让人再核对。
    var total = maxTotal();
    if (!D.bands.length) {
      D.bands = [{ code: "band1", label: "全部", max: total, evidence: "" }];
    } else {
      D.bands[D.bands.length - 1].max = total;
    }

    render();
    $("importMsg").textContent = "已填入 " + parsed.items.length + " 题" +
      (parsed.options.length >= 2 ? "、" + parsed.options.length + " 个选项" : "") +
      "；请核对题干与分档后保存。";
  }

  /* ---------------- 绑定 ---------------- */

  function bind() {
    $("editCode").addEventListener("change", function () { loadDraft($("editCode").value); });

    $("btnAddOpt").addEventListener("click", function () {
      collect();
      D.answerOptions.push({ code: "", label: "", ordinal: D.answerOptions.length, cues: [] });
      render();
    });

    $("btnAddItem").addEventListener("click", function () {
      collect();
      var n = D.items.length + 1;
      D.items.push({
        linkId: "q" + n, itemCode: "local:q" + n, text: "",
        required: true, scored: true, reverse: false, safety: null
      });
      render();
    });

    $("btnAddBand").addEventListener("click", function () {
      collect();
      var last = D.bands.length ? D.bands[D.bands.length - 1].max : 0;
      D.bands.push({ code: "band" + (D.bands.length + 1), label: "", max: last, evidence: "" });
      render();
    });

    $("btnFitBands").addEventListener("click", function () {
      collect();
      if (!D.bands.length) { say("先加一档"); return; }
      D.bands[D.bands.length - 1].max = maxTotal();
      render();
      say("末档已对齐到满分 " + maxTotal() + "，请检查中间几档。");
    });

    ["optList", "itemList", "bandList"].forEach(function (id) {
      $(id).addEventListener("click", function (e) {
        var btn = e.target.closest ? e.target.closest(".del") : null;
        if (!btn) return;
        collect();
        var i = Number(btn.getAttribute("data-i"));
        var kind = btn.getAttribute("data-kind");
        if (kind === "opt") D.answerOptions.splice(i, 1);
        if (kind === "item") D.items.splice(i, 1);
        if (kind === "band") D.bands.splice(i, 1);
        render();
      });
    });

    ["bandList"].forEach(function (id) {
      $(id).addEventListener("input", function () { collect(); paintRanges(); hint(); });
    });

    $("btnSaveForm").addEventListener("click", save);
    $("btnResetForm").addEventListener("click", function () { loadDraft($("editCode").value); });
    $("btnImport").addEventListener("click", doImport);
  }

  bind();
  loadList();
})();
