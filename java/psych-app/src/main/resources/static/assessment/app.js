/**
 * 量表模块的公共部分：请求、转义、时间格式、令牌。
 *
 * 令牌沿用房间那一枚（localStorage: sm-token）：同一台设备上的会话与量表
 * 属于同一个人，没有必要为量表再发一枚——两枚令牌会带来"登录后只认其中一枚"的怪状态。
 */
(function () {
  var API = "/api/assessments";
  var KEY_TOKEN = "sm-token";

  function token() {
    try { return localStorage.getItem(KEY_TOKEN); } catch (e) { return null; }
  }

  function saveToken(value) {
    try {
      if (value) localStorage.setItem(KEY_TOKEN, value);
      else localStorage.removeItem(KEY_TOKEN);
    } catch (e) { /* 隐私模式 */ }
  }

  function request(path, options) {
    var opts = options || {};
    var headers = { Accept: "application/json" };
    if (opts.body !== undefined) headers["Content-Type"] = "application/json";
    var t = token();
    if (t) headers["X-User-Token"] = t;

    return fetch(path, {
      method: opts.method || "GET",
      headers: headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body)
    }).then(function (res) {
      var fresh = res.headers.get("X-User-Token");
      if (fresh) saveToken(fresh);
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

  function esc(v) {
    return String(v == null ? "" : v)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function date(v) {
    if (!v) return "—";
    var d = new Date(v);
    if (isNaN(d.getTime())) return String(v).slice(0, 10);
    var p = function (n) { return (n < 10 ? "0" : "") + n; };
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate());
  }

  function stamp(v) {
    if (!v) return "—";
    var d = new Date(v);
    if (isNaN(d.getTime())) return String(v);
    var p = function (n) { return (n < 10 ? "0" : "") + n; };
    return date(v) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }

  function param(name) {
    var m = location.search.match(new RegExp("[?&]" + name + "=([^&]*)"));
    return m ? decodeURIComponent(m[1]) : null;
  }

  function note(el, text) {
    if (!el) return;
    el.textContent = text;
    el.hidden = false;
  }

  window.SM = {
    API: API,
    request: request,
    esc: esc,
    date: date,
    stamp: stamp,
    param: param,
    note: note,
    token: token,
    saveToken: saveToken
  };
})();
