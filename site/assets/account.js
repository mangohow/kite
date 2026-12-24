/* 账号中心：登录 / 注册、资料与密码、上传插件、我的插件版本状态 */
(function () {
  "use strict";
  var K = window.KiteSite || {};
  var $ = function (s) { return document.querySelector(s); };
  var esc = K.esc || function (s) { return String(s == null ? "" : s); };
  var fmtSize = K.fmtSize || function (n) { return n + " B"; };
  var fmtDate = K.fmtDate || function () { return "-"; };
  var STATUS_LABEL = { pending: "待审核", approved: "已发布", rejected: "已拒绝", yanked: "已撤回" };

  var state = { user: null, plugins: [] };
  var loading = $("#accountLoading");
  var authSection = $("#authSection");
  var accountSection = $("#accountSection");
  var tabLogin = $("#tabLogin");
  var tabRegister = $("#tabRegister");
  var loginForm = $("#loginForm");
  var registerForm = $("#registerForm");
  var uploadForm = $("#uploadForm");
  var fileInput = $("#pluginFile");
  var dzFile = $("#dzFile");
  var dropzone = $("#dropzone");
  var btnUpload = $("#btnUpload");

  function show(el, on) { if (el) el.hidden = !on; }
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

  function switchTab(which) {
    var login = which === "login";
    tabLogin.classList.toggle("active", login);
    tabRegister.classList.toggle("active", !login);
    tabLogin.setAttribute("aria-selected", login ? "true" : "false");
    tabRegister.setAttribute("aria-selected", login ? "false" : "true");
    show(loginForm, login);
    show(registerForm, !login);
    setMsg($("#loginMsg"), "");
    setMsg($("#registerMsg"), "");
  }
  tabLogin.addEventListener("click", function () { switchTab("login"); });
  tabRegister.addEventListener("click", function () { switchTab("register"); });

  function showAuth() {
    show(loading, false);
    show(accountSection, false);
    show(authSection, true);
    if (!K.hasBackend || !K.api) {
      show($("#authOfflineNote"), true);
      setMsg($("#loginMsg"), "当前为纯静态页面，未连接官网后端。", "error");
    }
  }

  function fillProfile() {
    var u = state.user;
    if (!u) return;
    var name = u.displayName || u.username;
    $("#avatar").textContent = String(name).trim().charAt(0).toUpperCase() || "K";
    $("#userDisplay").textContent = name;
    var badge = $("#roleBadge");
    badge.textContent = u.role === "admin" ? "管理员" : "普通用户";
    badge.className = "role-pill" + (u.role === "admin" ? " admin" : "");
    $("#userMeta").textContent = "@" + u.username + " · " + u.email + " · 注册于 " + fmtDate(u.createdAt);
    show($("#linkAdmin"), u.role === "admin");
    $("#pfDisplay").value = u.displayName || "";
    $("#pfEmail").value = u.email || "";
  }

  function enterAccount(user) {
    state.user = user;
    show(loading, false);
    show(authSection, false);
    show(accountSection, true);
    fillProfile();
    loadPlugins();
  }

  function init() {
    show(loading, true);
    if (!K.api) { showAuth(); return; }
    K.api("/api/auth/me").then(function (r) {
      if (r && r.user) enterAccount(r.user);
      else showAuth();
    }).catch(function (err) {
      showAuth();
      setMsg($("#loginMsg"), err && err.message ? err.message : "连接官网后端失败", "error");
    });
  }

  // 登录
  loginForm.addEventListener("submit", function (e) {
    e.preventDefault();
    var login = $("#loginAccount").value.trim();
    var password = $("#loginPassword").value;
    setMsg($("#loginMsg"), "");
    if (!login || !password) { setMsg($("#loginMsg"), "请输入账号和密码"); return; }
    var btn = $("#btnLogin");
    setBusy(btn, true, "登录中…");
    K.api("/api/auth/login", { method: "POST", body: { login: login, password: password } }).then(function (r) {
      $("#loginPassword").value = "";
      if (K.refreshAuth) K.refreshAuth();
      enterAccount(r.user);
    }).catch(function (err) {
      setMsg($("#loginMsg"), err.message || "登录失败");
    }).then(function () { setBusy(btn, false); });
  });

  // 注册
  registerForm.addEventListener("submit", function (e) {
    e.preventDefault();
    var body = {
      username: $("#regUsername").value.trim(),
      email: $("#regEmail").value.trim(),
      displayName: $("#regDisplayName").value.trim(),
      password: $("#regPassword").value
    };
    setMsg($("#registerMsg"), "");
    if (!body.username || !body.email || !body.password) { setMsg($("#registerMsg"), "请填写用户名、邮箱和密码"); return; }
    if (body.password.length < 8) { setMsg($("#registerMsg"), "密码至少需要 8 个字符"); return; }
    var btn = $("#btnRegister");
    setBusy(btn, true, "注册中…");
    K.api("/api/auth/register", { method: "POST", body: body }).then(function (r) {
      $("#regPassword").value = "";
      K.toast("注册成功，欢迎加入 Kite");
      if (K.refreshAuth) K.refreshAuth();
      enterAccount(r.user);
    }).catch(function (err) {
      setMsg($("#registerMsg"), err.message || "注册失败");
    }).then(function () { setBusy(btn, false); });
  });

  // 个人资料
  $("#profileForm").addEventListener("submit", function (e) {
    e.preventDefault();
    setMsg($("#profileMsg"), "");
    var btn = $("#btnProfile");
    setBusy(btn, true, "保存中…");
    K.api("/api/auth/me", { method: "PATCH", body: { displayName: $("#pfDisplay").value.trim(), email: $("#pfEmail").value.trim() } }).then(function (r) {
      state.user = r.user;
      fillProfile();
      if (K.refreshAuth) K.refreshAuth();
      setMsg($("#profileMsg"), "资料已保存", "ok");
      K.toast("资料已保存");
    }).catch(function (err) {
      setMsg($("#profileMsg"), err.message || "保存失败");
    }).then(function () { setBusy(btn, false); });
  });

  // 修改密码
  $("#passwordForm").addEventListener("submit", function (e) {
    e.preventDefault();
    setMsg($("#pwMsg"), "");
    var cur = $("#pwCurrent").value, next = $("#pwNew").value;
    if (!cur || !next) { setMsg($("#pwMsg"), "请填写当前密码和新密码"); return; }
    if (next.length < 8) { setMsg($("#pwMsg"), "新密码至少需要 8 个字符"); return; }
    var btn = $("#btnPassword");
    setBusy(btn, true, "更新中…");
    K.api("/api/auth/password", { method: "POST", body: { currentPassword: cur, newPassword: next } }).then(function () {
      $("#pwCurrent").value = "";
      $("#pwNew").value = "";
      setMsg($("#pwMsg"), "密码已更新，其它设备上的会话已失效", "ok");
      K.toast("密码已更新");
    }).catch(function (err) {
      setMsg($("#pwMsg"), err.message || "修改失败");
    }).then(function () { setBusy(btn, false); });
  });

  // 选择 / 拖拽文件
  function showPickedFile() {
    var f = fileInput.files && fileInput.files[0];
    if (!f) { show(dzFile, false); dzFile.textContent = ""; return; }
    show(dzFile, true);
    dzFile.textContent = "已选择：" + f.name + "（" + fmtSize(f.size) + "）";
  }
  fileInput.addEventListener("change", showPickedFile);
  ["dragenter", "dragover"].forEach(function (ev) {
    dropzone.addEventListener(ev, function (e) { e.preventDefault(); dropzone.classList.add("drag"); });
  });
  ["dragleave", "drop"].forEach(function (ev) {
    dropzone.addEventListener(ev, function (e) { e.preventDefault(); dropzone.classList.remove("drag"); });
  });
  dropzone.addEventListener("drop", function (e) {
    var files = e.dataTransfer && e.dataTransfer.files;
    if (!files || !files.length) return;
    try {
      var dt = new DataTransfer();
      dt.items.add(files[0]);
      fileInput.files = dt.files;
      showPickedFile();
    } catch (_) {
      setMsg($("#uploadMsg"), "浏览器不支持拖拽设置文件，请点击选择文件");
    }
  });

  // 上传插件
  uploadForm.addEventListener("submit", function (e) {
    e.preventDefault();
    setMsg($("#uploadMsg"), "");
    var f = fileInput.files && fileInput.files[0];
    if (!f) { setMsg($("#uploadMsg"), "请先选择插件 zip 文件"); return; }
    if (!/\.zip$/i.test(f.name)) { setMsg($("#uploadMsg"), "插件包必须是 .zip 文件（可用 pluginpack 打包）"); return; }
    if (f.size > 60 * 1024 * 1024) { setMsg($("#uploadMsg"), "插件包不能超过 60 MB"); return; }
    var fd = new FormData();
    fd.append("file", f, f.name);
    fd.append("changelog", $("#changelog").value.trim());
    setBusy(btnUpload, true, "上传并校验中…");
    K.api("/api/plugins/upload", { method: "POST", body: fd }).then(function (r) {
      setMsg($("#uploadMsg"), (r.message || "已提交审核") + "（" + r.pluginId + " v" + r.version + "，SHA-256 " + String(r.sha256 || "").slice(0, 12) + "…）", "ok");
      K.toast("已提交审核：" + r.pluginId + " v" + r.version);
      uploadForm.reset();
      showPickedFile();
      loadPlugins();
    }).catch(function (err) {
      setMsg($("#uploadMsg"), err.message || "上传失败");
      K.toast("上传失败，请看提示", true);
    }).then(function () { setBusy(btnUpload, false); });
  });

  function versionRow(p, v) {
    var statusLabel = STATUS_LABEL[v.status] || v.status;
    var actions = '<a class="btn btn-ghost btn-xs" href="' + esc(v.downloadUrl) + '" download>下载 zip</a>';
    if (v.deletable) {
      actions += '<button class="btn btn-outline-danger btn-xs" type="button" data-del-plugin="' + esc(p.id) + '" data-del-version="' + esc(v.version) + '">删除</button>';
    }
    var note = v.status === "rejected" && v.reviewNote ? '<span class="review-note">拒绝原因：' + esc(v.reviewNote) + "</span>" : "";
    if (v.status === "yanked" && v.reviewNote) note = '<span class="review-note">' + esc(v.reviewNote) + "</span>";
    var reviewInfo = v.reviewedAt ? (v.reviewedByName ? esc(v.reviewedByName) + " · " : "") + esc(fmtDate(v.reviewedAt)) : "—";
    return "<tr>" +
      '<td class="nowrap"><b>v' + esc(v.version) + "</b>" + note + "</td>" +
      '<td><span class="status-pill ' + esc(v.status) + '">' + esc(statusLabel) + "</span></td>" +
      '<td>' + (v.changelog ? esc(v.changelog) : '<span class="muted">—</span>') + "</td>" +
      '<td class="nowrap">' + esc(fmtSize(v.size)) + '</td>' +
      '<td class="nowrap">' + esc(fmtDate(v.createdAt)) + "</td>" +
      '<td class="nowrap">' + reviewInfo + "</td>" +
      '<td class="nowrap">' + esc(v.downloads || 0) + "</td>" +
      '<td><div class="actions">' + actions + "</div></td>" +
      "</tr>";
  }

  function renderPlugins() {
    var box = $("#myPlugins");
    var empty = $("#myPluginsEmpty");
    show($("#pluginsLoading"), false);
    var plugins = state.plugins || [];
    if (!plugins.length) {
      box.innerHTML = "";
      show(empty, true);
      return;
    }
    show(empty, false);
    box.innerHTML = plugins.map(function (p) {
      var pub = p.latestApprovedVersion
        ? '<span class="status-pill approved">已发布 v' + esc(p.latestApprovedVersion) + "</span>"
        : '<span class="status-pill pending">尚未发布</span>';
      var pending = p.pendingCount ? '<span class="status-pill pending">' + esc(p.pendingCount) + " 个待审核</span>" : "";
      var rows = (p.versions || []).map(function (v) { return versionRow(p, v); }).join("");
      return '<div class="own-plugin">' +
        '<div class="own-head">' +
          "<div><h3>" + esc(p.name) + ' <span class="pid">' + esc(p.id) + "</span> " + pub + " " + pending + "</h3>" +
          "<p>" + esc(p.description || "暂无简介") + "</p></div>" +
          '<div class="own-meta"><span>更新于 ' + esc(fmtDate(p.updatedAt)) + "</span>" + (p.homepage ? '<a href="' + esc(p.homepage) + '" target="_blank" rel="noopener noreferrer">插件主页 ↗</a>' : "") + "</div>" +
        "</div>" +
        '<div class="own-versions"><table class="table-simple">' +
          "<thead><tr><th>版本</th><th>状态</th><th>更新说明</th><th>大小</th><th>提交时间</th><th>审核</th><th>下载</th><th>操作</th></tr></thead>" +
          "<tbody>" + rows + "</tbody>" +
        "</table></div>" +
      "</div>";
    }).join("");
  }

  function loadPlugins() {
    show($("#pluginsLoading"), true);
    return K.api("/api/me/plugins").then(function (r) {
      state.plugins = (r && r.plugins) || [];
      renderPlugins();
    }).catch(function (err) {
      show($("#pluginsLoading"), false);
      if (err.status === 401) { showAuth(); return; }
      K.toast(err.message || "读取我的插件失败", true);
    });
  }

  $("#btnReloadPlugins").addEventListener("click", function () { loadPlugins(); });

  $("#myPlugins").addEventListener("click", function (e) {
    var btn = e.target.closest && e.target.closest("[data-del-version]");
    if (!btn) return;
    var id = btn.getAttribute("data-del-plugin");
    var ver = btn.getAttribute("data-del-version");
    if (!window.confirm("确定删除插件 " + id + " 的版本 v" + ver + " 吗？删除后无法恢复。")) return;
    btn.disabled = true;
    K.api("/api/me/plugins/" + encodeURIComponent(id) + "/versions/" + encodeURIComponent(ver), { method: "DELETE" }).then(function () {
      K.toast("已删除 v" + ver);
      loadPlugins();
    }).catch(function (err) {
      K.toast(err.message || "删除失败", true);
      btn.disabled = false;
    });
  });

  init();
})();
