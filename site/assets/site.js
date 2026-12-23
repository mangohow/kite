/* Kite 官网交互脚本：无依赖、可离线运行 */
(function () {
  "use strict";

  var $ = function (sel, root) { return (root || document).querySelector(sel); };
  var $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  /* ---------- 顶部导航：滚动状态 / 移动端菜单 ---------- */
  var head = $(".site-head");
  if (head) {
    var onScroll = function () {
      head.classList.toggle("scrolled", window.scrollY > 24);
    };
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
  var proseHeads = $$(".prose h2[id]");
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

  /* ---------- 市场页：分类筛选 + 搜索 ---------- */
  var mktGrid = $("#mktGrid");
  if (mktGrid) {
    var cards = $$(".mcard", mktGrid);
    var chips = $$(".chip", $("#mktChips") || document);
    var search = $("#mktSearch");
    var empty = $("#mktEmpty");
    var count = $("#mktCount");
    var activeCat = "all";
    var apply = function () {
      var q = search ? search.value.trim().toLowerCase() : "";
      var shown = 0;
      cards.forEach(function (card) {
        var cats = (card.getAttribute("data-cat") || "").split(/\s+/);
        var hay = (card.getAttribute("data-search") || card.textContent || "").toLowerCase();
        var okCat = activeCat === "all" || cats.indexOf(activeCat) !== -1;
        var okQ = !q || hay.indexOf(q) !== -1;
        var show = okCat && okQ;
        card.classList.toggle("is-hidden", !show);
        if (show) shown++;
      });
      if (empty) empty.classList.toggle("show", shown === 0);
      if (count) count.textContent = String(shown);
    };
    chips.forEach(function (chip) {
      chip.addEventListener("click", function () {
        activeCat = chip.getAttribute("data-cat") || "all";
        chips.forEach(function (c) { c.classList.toggle("active", c === chip); });
        apply();
      });
    });
    if (search) search.addEventListener("input", apply);
    apply();
  }

  /* ---------- 年份 ---------- */
  $$("[data-year]").forEach(function (el) { el.textContent = String(new Date().getFullYear()); });
})();
