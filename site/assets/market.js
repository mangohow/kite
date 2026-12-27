/* 插件应用市场：出厂内置卡片 + 官网已审核社区插件，统一筛选与搜索 */
(function () {
  "use strict";
  var K = window.KiteSite || {};
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var esc = K.esc || function (s) { return String(s == null ? "" : s); };
  var fmtSize = K.fmtSize || function (n) { return n + " B"; };
  var fmtDate = K.fmtDate || function () { return "-"; };

  var gridBundled = $("#mktGrid");
  var gridLive = $("#mktGridLive");
  var sectionLive = $("#liveSection");
  var liveEmpty = $("#liveEmpty");
  var liveLoading = $("#liveLoading");
  var liveSummary = $("#liveSummary");
  var chips = $$(".chip", $("#mktChips") || document);
  var search = $("#mktSearch");
  var empty = $("#mktEmpty");
  var countEl = $("#mktCount");

  var activeCat = "all";
  var liveLoaded = false;
  var liveTotal = 0;

  function cardsOf(grid) {
    return grid ? $$(".mcard", grid) : [];
  }
  function apply() {
    var q = search ? search.value.trim().toLowerCase() : "";
    var shown = 0;
    var liveVisible = 0;
    [gridBundled, gridLive].forEach(function (grid) {
      cardsOf(grid).forEach(function (card) {
        var cats = (card.getAttribute("data-cat") || "").split(/\s+/);
        var hay = (card.getAttribute("data-search") || card.textContent || "").toLowerCase();
        var okCat = activeCat === "all" || cats.indexOf(activeCat) !== -1;
        var okQ = !q || hay.indexOf(q) !== -1;
        var show = okCat && okQ;
        card.classList.toggle("is-hidden", !show);
        if (show) {
          shown++;
          if (grid === gridLive) liveVisible++;
        }
      });
    });
    if (sectionLive) {
      if (!liveLoaded) {
        sectionLive.hidden = true;
      } else if (liveTotal === 0) {
        var showEmpty = !q && (activeCat === "all" || activeCat === "live");
        sectionLive.hidden = !showEmpty;
        if (liveEmpty) liveEmpty.hidden = false;
        if (gridLive) gridLive.hidden = true;
      } else {
        sectionLive.hidden = liveVisible === 0;
        if (liveEmpty) liveEmpty.hidden = true;
        if (gridLive) gridLive.hidden = false;
      }
    }
    if (liveSummary) liveSummary.textContent = liveTotal > 0 ? "共 " + liveTotal + " 款已发布插件" : "";
    if (empty) empty.classList.toggle("show", shown === 0);
    if (countEl) countEl.textContent = String(shown);
  }

  chips.forEach(function (chip) {
    chip.addEventListener("click", function () {
      activeCat = chip.getAttribute("data-cat") || "all";
      chips.forEach(function (c) { c.classList.toggle("active", c === chip); });
      apply();
    });
  });
  if (search) search.addEventListener("input", apply);
  apply();

  if (!K.hasBackend || !K.api || !gridLive || !sectionLive) return;

  var CAT_LABEL = { dev: "开发工具", efficiency: "效率工具", integration: "扩展集成", other: "其他" };

  function buildLiveCard(p) {
    var article = document.createElement("article");
    article.className = "mcard live";
    var cat = String(p.category || "other").toLowerCase();
    var catLabel = CAT_LABEL[cat] || cat || "其他";
    var perms = Array.isArray(p.permissions) ? p.permissions : [];
    var versions = Array.isArray(p.versions) ? p.versions : [];
    var recent = versions.slice(0, 4).map(function (v) { return "v" + v.version; }).join(" · ");
    var hay = [p.id, p.name, p.description, p.author, catLabel, perms.join(" "), p.category].join(" ").toLowerCase();
    article.setAttribute("data-cat", "live " + cat);
    article.setAttribute("data-search", hay);

    var icon;
    if (p.hasIcon && p.iconUrl) {
      icon = '<span class="pico" style="--c1:#4f6bfe;--c2:#7c5cff"><img src="' + esc(p.iconUrl) + '" alt="" loading="lazy" /></span>';
    } else {
      var letter = String(p.name || p.id || "?").trim().charAt(0).toUpperCase();
      icon = '<span class="pico letter" style="--c1:#4f6bfe;--c2:#7c5cff">' + esc(letter) + "</span>";
    }
    var permHtml = perms.length ? perms.map(function (x) { return "<span>" + esc(x) + "</span>"; }).join("") : "";
    article.innerHTML =
      '<div class="mcard-top">' +
        '<div class="pcard-head">' + icon +
          "<div><h3>" + esc(p.name) + ' <span class="ver">v' + esc(p.version) + "</span></h3>" +
          '<span class="kind">' + esc(catLabel) + " · by " + esc(p.author || p.id) + "</span></div>" +
        "</div>" +
        '<span class="badge live-badge">已审核发布</span>' +
      "</div>" +
      "<p>" + esc(p.description || "作者没有填写插件简介。") + "</p>" +
      '<ul class="feat">' +
        "<li>版本历史：" + (recent ? esc(recent) + (versions.length > 4 ? " …" : "") : "v" + esc(p.version)) + "（" + esc(p.versionCount) + " 个已发布版本）</li>" +
        "<li>声明权限：" + (perms.length ? perms.map(function (x) { return "<code>" + esc(x) + "</code>"; }).join(" / ") : "无（不需要额外权限）") + "</li>" +
        "<li>" + esc(fmtSize(p.size)) + " · 下载 " + esc(p.downloads) + " 次 · 更新于 " + esc(fmtDate(p.updatedAt)) + "</li>" +
      "</ul>" +
      '<div class="mcard-foot">' +
        '<span class="author">' + esc(p.id) + " · Ed25519 已签名</span>" +
        '<span class="live-links"><a href="' + esc(p.downloadUrl) + '" download>下载 zip</a><a href="dev.html#packaging-submit">发布说明 →</a></span>' +
      "</div>";
    if (permHtml) {
      var permsLi = article.querySelectorAll(".feat li")[1];
      if (permsLi) permsLi.innerHTML = '声明权限：<span class="pill-list">' + permHtml + "</span>";
    }
    return article;
  }

  if (liveLoading) liveLoading.hidden = false;
  K.api("/api/market/plugins").then(function (data) {
    if (liveLoading) liveLoading.hidden = true;
    var rawList = (data && data.plugins) || [];
    // 若同一插件已有精心编写的静态卡片（如 SSH Manager），社区列表不再重复展示该卡片
    var staticIds = {};
    cardsOf(gridBundled).forEach(function (card) {
      var cid = (card.id || "").replace(/^plugin-/, "");
      if (cid) { staticIds[cid] = true; if (cid === "json") staticIds["json-editor"] = true; }
    });
    var list = rawList.filter(function (p) { return !(p && p.id && staticIds[p.id]); });
    liveLoaded = true;
    liveTotal = list.length;
    gridLive.innerHTML = "";
    list.forEach(function (p) { gridLive.appendChild(buildLiveCard(p)); });
    apply();
  }).catch(function () {
    // 纯静态部署 / 官网服务不可用：保持原有出厂插件列表，不显示社区区
    if (liveLoading) liveLoading.hidden = true;
    liveLoaded = false;
    if (sectionLive) sectionLive.hidden = true;
    apply();
  });
})();
