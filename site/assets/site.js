/* Kite 官网交互脚本：无第三方依赖，可离线运行；接入官网在线服务后自动增强账号区与下载区 */
(function () {
  "use strict";

  var $ = function (sel, root) { return (root || document).querySelector(sel); };
  var $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
  }
  function fmtSize(n) {
    n = Number(n) || 0;
    if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
    if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
    return n + " B";
  }
  function fmtDate(sec) {
    if (!sec) return "-";
    var d = new Date(sec * 1000);
    var p = function (x) { return String(x).padStart(2, "0"); };
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }
  var hasBackend = /^https?:$/.test(location.protocol);

  // 统一 API 助手：同源 Cookie 会话 + X-Kite-Site 请求头（写操作要求）
  function api(path, opts) {
    opts = opts || {};
    var init = { method: opts.method || "GET", headers: { "X-Kite-Site": "1" }, credentials: "same-origin" };
    if (opts.body !== undefined && opts.body !== null) {
      if (typeof FormData !== "undefined" && opts.body instanceof FormData) {
        init.body = opts.body;
      } else {
        init.headers["Content-Type"] = "application/json";
        init.body = JSON.stringify(opts.body);
      }
    }
    return fetch(path, init).then(function (res) {
      return res.text().then(function (text) {
        var data = null;
        try { data = text ? JSON.parse(text) : null; } catch (_) {}
        if (!res.ok) {
          var msg = (data && data.error) || ("请求失败（HTTP " + res.status + "）");
          var err = new Error(msg);
          err.status = res.status;
          err.data = data;
          throw err;
        }
        return data;
      });
    });
  }

  var toastTimer = 0;
  function toast(msg, isError) {
    var el = $("#siteToast");
    if (!el) {
      el = document.createElement("div");
      el.id = "siteToast";
      el.className = "site-toast";
      el.setAttribute("role", "status");
      document.body.appendChild(el);
    }
    el.textContent = msg;
    el.className = "site-toast show" + (isError ? " error" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.className = "site-toast"; }, 2600);
  }

  window.KiteSite = {
    api: api, esc: esc, fmtSize: fmtSize, fmtDate: fmtDate, toast: toast, hasBackend: hasBackend,
    refreshAuth: function () {
      if (!hasBackend) return Promise.resolve(null);
      return api("/api/auth/me").then(function (r) {
        var u = r && r.user ? r.user : null;
        renderAuthSlot(u);
        return u;
      }).catch(function () { return null; });
    }
  };

  /* ---------- 顶部导航：滚动状态 / 移动端菜单 ---------- */
  var head = $(".site-head");
  if (head) {
    var onScroll = function () { head.classList.toggle("scrolled", window.scrollY > 24); };
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
  }
  var navToggle = $(".nav-toggle");
  var nav = $(".nav");
  if (navToggle && nav) {
    navToggle.addEventListener("click", function (e) {
      e.stopPropagation();
      var open = nav.classList.toggle("open");
      navToggle.setAttribute("aria-expanded", open ? "true" : "false");
    });
    document.addEventListener("click", function (e) {
      if (nav.classList.contains("open") && !nav.contains(e.target) && e.target !== navToggle) {
        nav.classList.remove("open");
        navToggle.setAttribute("aria-expanded", "false");
      }
    });
    $$("a", nav).forEach(function (a) {
      a.addEventListener("click", function () {
        nav.classList.remove("open");
        navToggle.setAttribute("aria-expanded", "false");
      });
    });
  }

  /* ---------- 顶栏账号区（官网服务可用时） ---------- */
  function renderAuthSlot(user) {
    var slot = $("#authSlot");
    if (!slot) return;
    if (!user) {
      slot.innerHTML = '<a class="auth-link" href="account.html">登录 / 注册</a>';
      return;
    }
    var name = user.displayName || user.username;
    slot.innerHTML = '<a class="auth-user" href="account.html" title="账号中心">' + esc(name) + "</a>" +
      (user.role === "admin" ? '<a class="auth-link admin auth-admin" href="admin.html">管理后台</a>' : "") +
      '<button type="button" class="auth-btn auth-logout" data-logout>退出</button>';
  }
  if (hasBackend) {
    api("/api/auth/me").then(function (r) {
      renderAuthSlot(r && r.user ? r.user : null);
    }).catch(function () {
      renderAuthSlot(null);
    });
  }
  document.addEventListener("click", function (e) {
    var btn = e.target.closest && e.target.closest("[data-logout]");
    if (!btn) return;
    btn.disabled = true;
    api("/api/auth/logout", { method: "POST", body: {} }).then(function () {
      if (/account\.html$/.test(location.pathname)) location.reload();
      else location.href = "account.html";
    }).catch(function (err) {
      toast(err.message || "退出失败", true);
      btn.disabled = false;
    });
  });

  /* ---------- 首页下载区：从官网服务同步最新安装包 ---------- */
  var dlLinks = $$("[data-dl-link]");
  if (hasBackend && dlLinks.length) {
    api("/api/installers").then(function (data) {
      var it = data && data.latest;
      if (!it) return;
      $$("[data-dl-version]").forEach(function (el) { el.textContent = "v" + it.version; });
      $$("[data-dl-filename]").forEach(function (el) { el.textContent = it.filename; });
      $$("[data-dl-size]").forEach(function (el) { el.textContent = Number(it.size).toLocaleString("en-US") + " 字节（约 " + (it.size / 1048576).toFixed(1) + " MB）"; });
      $$("[data-dl-size-short]").forEach(function (el) { el.textContent = "安装包 " + (it.size / 1048576).toFixed(1) + " MB"; });
      $$("[data-dl-sha]").forEach(function (el) { el.textContent = it.sha256; });
      $$("[data-dl-link]").forEach(function (a) { a.setAttribute("href", "/api/installers/latest/download"); a.setAttribute("download", it.filename); });
    }).catch(function () { /* 静态部署无在线服务：保留静态下载链接 */ });
  }

  /* ---------- 滚动显现 ---------- */
  var revealEls = $$(".reveal");
  if (revealEls.length) {
    if (!("IntersectionObserver" in window)) {
      revealEls.forEach(function (el) { el.classList.add("in"); });
    } else {
      var revealIO = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            entry.target.classList.add("in");
            revealIO.unobserve(entry.target);
          }
        });
      }, { rootMargin: "0px 0px -8% 0px", threshold: 0.06 });
      revealEls.forEach(function (el) { revealIO.observe(el); });
    }
  }

  /* ---------- 代码块复制按钮 ---------- */
  function fallbackCopy(text) {
    var ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "-1000px";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand("copy"); } catch (_) {}
    document.body.removeChild(ta);
    return ok;
  }
  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).then(function () { return true; }, function () { return fallbackCopy(text); });
    }
    return Promise.resolve(fallbackCopy(text));
  }
  $$(".code-block").forEach(function (block) {
    var pre = $("pre", block);
    if (!pre) return;
    var bar = $(".code-bar", block);
    if (!bar) {
      bar = document.createElement("div");
      bar.className = "code-bar";
      var label = document.createElement("span");
      label.textContent = "code";
      bar.appendChild(label);
      block.insertBefore(bar, block.firstChild);
    }
    if ($(".copy-btn", bar)) return;
    var btn = document.createElement("button");
    btn.type = "button";
    btn.className = "copy-btn";
    btn.textContent = "复制";
    btn.setAttribute("aria-label", "复制代码");
    btn.addEventListener("click", function () {
      var raw = pre.textContent || "";
      copyText(raw).then(function (ok) {
        btn.textContent = ok ? "已复制" : "复制失败";
        btn.classList.toggle("copied", ok);
        setTimeout(function () { btn.textContent = "复制"; btn.classList.remove("copied"); }, 1600);
      });
    });
    bar.appendChild(btn);
  });

  /* ---------- 文档目录高亮 ---------- */
  var proseHeads = $$(".prose h2[id], .prose h3[id]");
  var tocLinks = $$(".toc a[href^='#']");
  if (proseHeads.length && tocLinks.length && "IntersectionObserver" in window) {
    var linkById = {};
    tocLinks.forEach(function (a) { linkById[a.getAttribute("href").slice(1)] = a; });
    var setActive = function (id) {
      tocLinks.forEach(function (a) { a.classList.toggle("active", a === linkById[id]); });
    };
    setActive(proseHeads[0].id);
    var headIO = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) setActive(entry.target.id);
      });
    }, { rootMargin: "-92px 0px -68% 0px", threshold: 0 });
    proseHeads.forEach(function (h) { headIO.observe(h); });
  }

  /* ---------- 年份 ---------- */
  $$("[data-year]").forEach(function (el) { el.textContent = String(new Date().getFullYear()); });
})();
