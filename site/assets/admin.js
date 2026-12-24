/* 管理后台：插件审核、版本管理（撤回 / 恢复）、安装包管理、用户管理、市场配置与审计 */
(function () {
  "use strict";
  var K = window.KiteSite || {};
  var $ = function (s) { return document.querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var esc = K.esc || function (s) { return String(s == null ? "" : s); };
  var fmtSize = K.fmtSize || function (n) { return n + " B"; };
  var fmtDate = K.fmtDate || function () { return "-"; };
  var STATUS_LABEL = { pending: "待审核", approved: "已发布", rejected: "已拒绝", yanked: "已撤回" };

  var state = { user: null, tab: "review", stats: {}, plugins: [], installers: [], users: [], audit: [], market: {} };
  var guard = $("#adminGuard");
  var content = $("#adminContent");

  function showGuard(title, text, linkText) {
    guard.hidden = false;
    content.hidden = true;
    $("#guardTitle").textContent = title;
    $("#guardText").textContent = text;
    var link = $("#guardLink");
    if (linkText) { link.hidden = false; link.textContent = linkText; }
    else link.hidden = true;
  }
  function setMsg(el, text, kind) {
    if (!el) return;
    el.textContent = text || "";
    el.className = "form-msg" + (text ? " show " + (kind || "error") : "");
  }
  function setBusy(btn, busy, label) {
    if (!btn) return;
    btn.disabled = !!busy;
    if (!btn.dataset.label) btn.dataset.label = btn.textContent;
    btn.textContent = busy ? (label || "处理中…") : btn.dataset.label;
  }
  function setGuardBusy(btn, busy, label) { setBusy(btn, busy, label); }

  function switchTab(tab) {
    state.tab = tab;
    $$(".admin-tab").forEach(function (b) { b.classList.toggle("active", b.getAttribute("data-tab") === tab); });
    $$(".admin-pane").forEach(function (p) { p.hidden = p.id !== "pane-" + tab; });
  }
  $$(".admin-tab").forEach(function (b) {
    b.addEventListener("click", function () { switchTab(b.getAttribute("data-tab")); });
  });

  function init() {
    showGuard("正在检查管理员权限…", "请稍候。", "");
    if (!K.api) {
      showGuard("需要官网后端", "当前是纯静态页面，无法使用管理后台。请通过官网后端（cmd/site）访问，并使用管理员账号登录。", "前往账号中心");
      return;
    }
    K.api("/api/auth/me").then(function (r) {
      var u = r && r.user;
      if (!u) {
        showGuard("请先登录管理员账号", "管理后台仅对管理员开放。请先在账号中心登录，再返回这里。", "去登录账号");
        return;
      }
      if (u.role !== "admin") {
        showGuard("没有访问权限", "当前账号「" + (u.displayName || u.username) + "」是普通用户，管理后台仅管理员可访问。", "返回账号中心");
        return;
      }
      state.user = u;
      guard.hidden = true;
      content.hidden = false;
      loadAll();
    }).catch(function (err) {
      showGuard("无法连接官网后端", (err && err.message) || "请检查后端服务是否运行。", "前往账号中心");
    });
  }

  function loadAll() {
    return Promise.all([
      K.api("/api/admin/stats"),
      K.api("/api/admin/plugins"),
      K.api("/api/installers"),
      K.api("/api/admin/users"),
      K.api("/api/admin/audit?limit=80"),
      K.api("/api/market/public-key")
    ]).then(function (res) {
      state.stats = (res[0] && res[0].stats) || {};
      state.plugins = (res[1] && res[1].plugins) || [];
      state.installers = (res[2] && res[2].installers) || [];
      state.users = (res[3] && res[3].users) || [];
      state.audit = (res[4] && res[4].logs) || [];
      state.market = res[5] || {};
      renderAll();
    }).catch(function (err) {
      if (err.status === 401 || err.status === 403) { init(); return; }
      K.toast((err && err.message) || "加载失败", true);
    });
  }

  function pendingList() {
    var out = [];
    state.plugins.forEach(function (p) {
      (p.versions || []).forEach(function (v) {
        if (v.status === "pending") out.push({ plugin: p, version: v });
      });
    });
    out.sort(function (a, b) { return (b.version.createdAt || 0) - (a.version.createdAt || 0); });
    return out;
  }

  function renderStats() {
    var s = state.stats || {};
    var x = function (v) { var n = Number(v) || 0; return n.toLocaleString("en-US"); };
    var cards = [
      { label: "待审核版本", value: x(s.pendingVersions), cls: Number(s.pendingVersions) > 0 ? "warn" : "" },
      { label: "已发布插件", value: x(s.approvedPlugins), cls: Number(s.approvedPlugins) > 0 ? "good" : "" },
      { label: "注册用户", value: x(s.users), cls: "" },
      { label: "安装包版本", value: x(s.installers), cls: "" },
      { label: "插件累计下载", value: x(s.pluginDownloads), cls: "" }
    ];
    $("#statGrid").innerHTML = cards.map(function (c) {
      return '<div class="stat-card ' + c.cls + '"><b>' + esc(c.value) + "</b><span>" + esc(c.label) + "</span></div>";
    }).join("");
    var cnt = $("#cntPending");
    var n = Number(s.pendingVersions) || 0;
    cnt.textContent = String(n);
    cnt.classList.toggle("zero", n === 0);
  }

  function renderReview() {
    var list = pendingList();
    var box = $("#reviewList");
    var empty = $("#reviewEmpty");
    if (!list.length) {
      box.innerHTML = "";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;
    box.innerHTML = list.map(function (entry) {
      var p = entry.plugin, v = entry.version;
      var perms = (v.permissions && v.permissions.length)
        ? '<span class="pill-list">' + v.permissions.map(function (x) { return "<span>" + esc(x) + "</span>"; }).join("") + "</span>"
        : '<span class="muted">无（纯静态插件）</span>';
      var manifest = "";
      try { manifest = JSON.stringify(v.manifest, null, 2); } catch (_) { manifest = String(v.manifest || ""); }
      return '<div class="review-card" data-vid="' + esc(v.id) + '">' +
        '<div class="review-top">' +
          '<div><h3>' + esc(p.name) + ' <span class="ver">v' + esc(v.version) + '</span> <span class="status-pill pending">待审核</span></h3>' +
          '<div class="review-meta">' +
            '<span>插件 id：<code>' + esc(p.id) + "</code></span>" +
            '<span>所有者：' + esc(p.ownerName) + "</span>" +
            '<span>提交者：' + esc(v.submittedByName) + "</span>" +
            "<span>提交于 " + esc(fmtDate(v.createdAt)) + "</span>" +
            "<span>大小 " + esc(fmtSize(v.size)) + "</span>" +
            '<span>SHA-256 ' + esc(String(v.sha256 || "").slice(0, 16)) + "…</span>" +
          "</div></div>" +
          '<a class="btn btn-ghost btn-sm" href="' + esc(v.downloadUrl) + '" download>下载 zip 审查</a>' +
        "</div>" +
        '<p class="review-desc">' + esc(v.description || p.description || "（没有填写简介）") + "</p>" +
        '<div class="review-meta"><span>声明权限：' + perms + "</span><span>minAppVersion：" + esc(v.minAppVersion || "未声明") + "</span><span>分类：" + esc(v.category || "other") + "</span></div>" +
        (v.changelog ? '<div class="review-changelog"><b>更新说明：</b>' + esc(v.changelog) + "</div>" : "") +
        '<details class="review-manifest"><summary>查看完整 plugin.json 清单</summary><pre>' + esc(manifest) + "</pre></details>" +
        '<div class="review-actions">' +
          '<textarea class="textarea" data-reject-reason maxlength="500" placeholder="拒绝原因（拒绝时必填，作者会在账号中心看到）"></textarea>' +
          '<button class="btn btn-success btn-sm" type="button" data-approve="' + esc(v.id) + '">通过并签名发布</button>' +
          '<button class="btn btn-danger btn-sm" type="button" data-reject="' + esc(v.id) + '">拒绝</button>' +
        "</div>" +
      "</div>";
    }).join("");
  }

  function renderAdminPlugins() {
    var box = $("#adminPlugins");
    var empty = $("#adminPluginsEmpty");
    if (!state.plugins.length) {
      box.innerHTML = "";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;
    box.innerHTML = state.plugins.map(function (p) {
      var pub = p.latestApprovedVersion
        ? '<span class="status-pill approved">已发布 v' + esc(p.latestApprovedVersion) + "</span>"
        : '<span class="status-pill pending">未发布</span>';
      var rows = (p.versions || []).map(function (v) {
        var actions = '<a class="btn btn-ghost btn-xs" href="' + esc(v.downloadUrl) + '" download>下载</a>';
        if (v.status === "approved") {
          actions += '<button class="btn btn-outline-danger btn-xs" type="button" data-yank="' + esc(v.id) + '">撤回</button>';
        } else if (v.status === "yanked") {
          actions += '<button class="btn btn-ghost btn-xs" type="button" data-restore="' + esc(v.id) + '">恢复发布</button>';
        } else if (v.status === "pending") {
          actions += '<span class="muted small">到审核队列处理</span>';
        }
        var note = v.status === "rejected" && v.reviewNote ? '<span class="review-note">原因：' + esc(v.reviewNote) + "</span>" : "";
        return "<tr>" +
          '<td class="nowrap"><b>v' + esc(v.version) + "</b>" + note + "</td>" +
          '<td><span class="status-pill ' + esc(v.status) + '">' + esc(STATUS_LABEL[v.status] || v.status) + "</span></td>" +
          '<td>' + (v.changelog ? esc(v.changelog) : '<span class="muted">—</span>') + "</td>" +
          '<td class="nowrap">' + esc(fmtSize(v.size)) + "</td>" +
          '<td class="nowrap">' + esc(v.submittedByName || "—") + "<br><span class=\"muted small\">" + esc(fmtDate(v.createdAt)) + "</span></td>" +
          '<td class="nowrap">' + (v.reviewedAt ? esc(v.reviewedByName || "—") + "<br><span class=\"muted small\">" + esc(fmtDate(v.reviewedAt)) + "</span>" : '<span class="muted">—</span>') + "</td>" +
          '<td class="nowrap">' + esc(v.downloads || 0) + "</td>" +
          '<td><div class="actions">' + actions + "</div></td>" +
          "</tr>";
      }).join("");
      return '<div class="own-plugin">' +
        '<div class="own-head"><div><h3>' + esc(p.name) + ' <span class="pid">' + esc(p.id) + "</span> " + pub + "</h3>" +
        "<p>" + esc(p.description || "暂无简介") + "</p></div>" +
        '<div class="own-meta"><span>所有者：' + esc(p.ownerName) + "（" + esc(p.ownerEmail || "") + "）</span><span>共 " + esc((p.versions || []).length) + " 个版本</span></div></div>" +
        '<div class="own-versions"><table class="table-simple">' +
          "<thead><tr><th>版本</th><th>状态</th><th>更新说明</th><th>大小</th><th>提交</th><th>审核</th><th>下载</th><th>操作</th></tr></thead>" +
          "<tbody>" + rows + "</tbody>" +
        "</table></div>" +
      "</div>";
    }).join("");
  }

  function renderInstallers() {
    var body = $("#installersBody");
    var empty = $("#installersEmpty");
    if (!state.installers.length) {
      body.innerHTML = "";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;
    body.innerHTML = state.installers.map(function (it) {
      var actions = "";
      if (!it.current) actions += '<button class="btn btn-ghost btn-xs" type="button" data-inst-current="' + esc(it.id) + '">设为当前</button>';
      actions += '<button class="btn btn-outline-danger btn-xs" type="button" data-inst-del="' + esc(it.id) + '">删除</button>';
      return "<tr>" +
        '<td class="nowrap"><b>v' + esc(it.version) + "</b> " + (it.current ? '<span class="status-pill approved">当前</span>' : "") + "</td>" +
        '<td class="break">' + esc(it.filename) + "</td>" +
        '<td class="nowrap">' + esc(fmtSize(it.size)) + "</td>" +
        '<td class="mono" title="' + esc(it.sha256) + '">' + esc(String(it.sha256 || "").slice(0, 16)) + "…</td>" +
        '<td class="nowrap">' + esc(it.downloads || 0) + "</td>" +
        '<td class="nowrap">' + esc(it.uploadedBy || "—") + "</td>" +
        '<td class="nowrap">' + esc(fmtDate(it.createdAt)) + "</td>" +
        '<td><div class="actions">' + actions + "</div></td>" +
        "</tr>";
    }).join("");
  }

  function renderUsers() {
    var body = $("#usersBody");
    body.innerHTML = state.users.map(function (u) {
      var me = state.user && u.id === state.user.id;
      var rolePill = '<span class="status-pill role' + (u.role === "admin" ? " admin" : "") + '">' + (u.role === "admin" ? "管理员" : "普通用户") + "</span>";
      var status = u.disabled ? '<span class="status-pill rejected">已停用</span>' : '<span class="status-pill approved">正常</span>';
      var actions;
      if (me) {
        actions = '<span class="muted small">当前登录账号</span>';
      } else {
        var nextRole = u.role === "admin" ? "user" : "admin";
        actions = '<div class="actions">' +
          '<button class="btn btn-ghost btn-xs" type="button" data-user-role="' + esc(u.id) + '" data-role="' + nextRole + '">' + (nextRole === "admin" ? "设为管理员" : "取消管理员") + "</button>" +
          '<button class="btn ' + (u.disabled ? "btn-ghost" : "btn-outline-danger") + ' btn-xs" type="button" data-user-disable="' + esc(u.id) + '" data-disabled="' + (u.disabled ? "0" : "1") + '">' + (u.disabled ? "启用账号" : "停用账号") + "</button>" +
          '<button class="btn btn-ghost btn-xs" type="button" data-user-reset="' + esc(u.id) + '">重置密码</button>' +
        "</div>";
      }
      return "<tr>" +
        '<td class="nowrap">#' + esc(u.id) + "</td>" +
        "<td><b>" + esc(u.username) + "</b>" + (u.displayName ? '<br><span class="muted small">' + esc(u.displayName) + "</span>" : "") + "</td>" +
        '<td class="break">' + esc(u.email) + "</td>" +
        "<td>" + rolePill + "</td>" +
        "<td>" + status + "</td>" +
        '<td class="nowrap">' + esc(u.plugins || 0) + "</td>" +
        '<td class="nowrap">' + esc(fmtDate(u.createdAt)) + "</td>" +
        "<td>" + actions + "</td>" +
        "</tr>";
    }).join("");
  }

  function renderSystem() {
    $("#registryUrl").textContent = state.market.registryUrl || (location.origin + "/api/market/registry.json");
    $("#publicKey").textContent = state.market.publicKey || "—";
    var body = $("#auditBody");
    if (!state.audit.length) {
      body.innerHTML = '<tr><td colspan="5" class="muted">暂无操作记录</td></tr>';
      return;
    }
    body.innerHTML = state.audit.map(function (l) {
      return "<tr>" +
        '<td class="nowrap">' + esc(fmtDate(l.createdAt)) + "</td>" +
        "<td>" + esc(l.actorName || "系统") + "</td>" +
        '<td><code>' + esc(l.action) + "</code></td>" +
        '<td class="break">' + esc(l.target || "—") + "</td>" +
        '<td class="break">' + esc(l.detail || "—") + "</td>" +
        "</tr>";
    }).join("");
  }

  function renderAll() {
    renderStats();
    renderReview();
    renderAdminPlugins();
    renderInstallers();
    renderUsers();
    renderSystem();
  }

  // 审核队列动作
  $("#reviewList").addEventListener("click", function (e) {
    var approve = e.target.closest && e.target.closest("[data-approve]");
    var reject = e.target.closest && e.target.closest("[data-reject]");
    if (approve) {
      var vid = approve.getAttribute("data-approve");
      if (!window.confirm("通过后将生成 Ed25519 签名并立即公开到插件市场，确定通过吗？")) return;
      approve.disabled = true;
      K.api("/api/admin/versions/" + encodeURIComponent(vid) + "/approve", { method: "POST", body: {} }).then(function () {
        K.toast("已通过审核并签名发布");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); approve.disabled = false; });
    } else if (reject) {
      var rv = reject.getAttribute("data-reject");
      var card = reject.closest(".review-card");
      var ta = card ? card.querySelector("[data-reject-reason]") : null;
      var reason = ta ? ta.value.trim() : "";
      if (!reason) { K.toast("请先填写拒绝原因", true); if (ta) ta.focus(); return; }
      reject.disabled = true;
      K.api("/api/admin/versions/" + encodeURIComponent(rv) + "/reject", { method: "POST", body: { reason: reason } }).then(function () {
        K.toast("已拒绝该版本");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); reject.disabled = false; });
    }
  });

  // 版本撤回 / 恢复
  $("#adminPlugins").addEventListener("click", function (e) {
    var yank = e.target.closest && e.target.closest("[data-yank]");
    var restore = e.target.closest && e.target.closest("[data-restore]");
    if (yank) {
      if (!window.confirm("撤回后该版本将不再出现在插件市场与 registry（可恢复），确定撤回吗？")) return;
      yank.disabled = true;
      K.api("/api/admin/versions/" + encodeURIComponent(yank.getAttribute("data-yank")) + "/yank", { method: "POST", body: {} }).then(function () {
        K.toast("已撤回该版本");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); yank.disabled = false; });
    } else if (restore) {
      restore.disabled = true;
      K.api("/api/admin/versions/" + encodeURIComponent(restore.getAttribute("data-restore")) + "/restore", { method: "POST", body: {} }).then(function () {
        K.toast("已恢复该版本");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); restore.disabled = false; });
    }
  });

  // 安装包上传
  $("#installerForm").addEventListener("submit", function (e) {
    e.preventDefault();
    setMsg($("#instMsg"), "");
    var version = $("#instVersion").value.trim();
    var file = $("#instFile").files && $("#instFile").files[0];
    if (!version) { setMsg($("#instMsg"), "请填写版本号（如 0.16.3）"); return; }
    if (!/^\d+\.\d+\.\d+/.test(version)) { setMsg($("#instMsg"), "版本号需为 x.y.z 形式"); return; }
    if (!file) { setMsg($("#instMsg"), "请选择安装包文件"); return; }
    var fd = new FormData();
    fd.append("version", version);
    fd.append("notes", $("#instNotes").value.trim());
    fd.append("file", file, file.name);
    if ($("#instCurrent").checked) fd.append("current", "1");
    var btn = $("#btnInstaller");
    setBusy(btn, true, "上传中…");
    K.api("/api/admin/installers", { method: "POST", body: fd }).then(function (r) {
      setMsg($("#instMsg"), "上传成功：v" + r.installer.version + "（" + r.installer.filename + "）", "ok");
      K.toast("安装包已上传");
      $("#installerForm").reset();
      $("#instCurrent").checked = true;
      return loadAll();
    }).catch(function (err) {
      setMsg($("#instMsg"), err.message || "上传失败");
    }).then(function () { setBusy(btn, false); });
  });

  // 安装包操作
  $("#installersBody").addEventListener("click", function (e) {
    var cur = e.target.closest && e.target.closest("[data-inst-current]");
    var del = e.target.closest && e.target.closest("[data-inst-del]");
    if (cur) {
      cur.disabled = true;
      K.api("/api/admin/installers/" + encodeURIComponent(cur.getAttribute("data-inst-current")) + "/current", { method: "POST", body: {} }).then(function () {
        K.toast("已设为当前下载版本");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); cur.disabled = false; });
    } else if (del) {
      if (!window.confirm("确定删除该安装包版本吗？磁盘上的文件也会被删除。")) return;
      del.disabled = true;
      K.api("/api/admin/installers/" + encodeURIComponent(del.getAttribute("data-inst-del")), { method: "DELETE" }).then(function () {
        K.toast("安装包已删除");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "删除失败", true); del.disabled = false; });
    }
  });

  // 用户操作
  $("#usersBody").addEventListener("click", function (e) {
    var roleBtn = e.target.closest && e.target.closest("[data-user-role]");
    var disBtn = e.target.closest && e.target.closest("[data-user-disable]");
    var resetBtn = e.target.closest && e.target.closest("[data-user-reset]");
    if (roleBtn) {
      var nextRole = roleBtn.getAttribute("data-role");
      if (!window.confirm("确定把该用户的角色改为「" + (nextRole === "admin" ? "管理员" : "普通用户") + "」吗？")) return;
      roleBtn.disabled = true;
      K.api("/api/admin/users/" + encodeURIComponent(roleBtn.getAttribute("data-user-role")), { method: "PATCH", body: { role: nextRole } }).then(function () {
        K.toast("角色已更新");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); roleBtn.disabled = false; });
    } else if (disBtn) {
      var disabled = disBtn.getAttribute("data-disabled") === "1";
      if (!window.confirm(disabled ? "停用后该用户会立即被强制下线且无法登录，确定停用吗？" : "确定重新启用该账号吗？")) return;
      disBtn.disabled = true;
      K.api("/api/admin/users/" + encodeURIComponent(disBtn.getAttribute("data-user-disable")), { method: "PATCH", body: { disabled: disabled } }).then(function () {
        K.toast(disabled ? "账号已停用" : "账号已启用");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); disBtn.disabled = false; });
    } else if (resetBtn) {
      var pw = window.prompt("输入新密码（至少 8 个字符）：");
      if (pw === null) return;
      if (pw.length < 8) { K.toast("新密码至少 8 个字符", true); return; }
      resetBtn.disabled = true;
      K.api("/api/admin/users/" + encodeURIComponent(resetBtn.getAttribute("data-user-reset")) + "/reset-password", { method: "POST", body: { newPassword: pw } }).then(function () {
        K.toast("密码已重置，该用户的登录会话已失效");
        return loadAll();
      }).catch(function (err) { K.toast(err.message || "操作失败", true); resetBtn.disabled = false; });
    }
  });

  // 复制配置
  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).then(function () { return true; }, function () { return fallbackCopy(text); });
    }
    return Promise.resolve(fallbackCopy(text));
  }
  function fallbackCopy(text) {
    var ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand("copy"); } catch (_) {}
    document.body.removeChild(ta);
    return ok;
  }
  document.addEventListener("click", function (e) {
    var copyBtn = e.target.closest && e.target.closest("[data-copy-target]");
    var reloadBtn = e.target.closest && e.target.closest("[data-reload]");
    if (copyBtn) {
      var el = document.getElementById(copyBtn.getAttribute("data-copy-target"));
      if (!el) return;
      copyText(el.textContent || "").then(function (ok) { K.toast(ok ? "已复制到剪贴板" : "复制失败，请手动选择复制", !ok); });
    } else if (reloadBtn) {
      loadAll().then(function () { K.toast("已刷新"); });
    }
  });

  init();
})();
