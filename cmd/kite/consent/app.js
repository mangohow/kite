const params = new URLSearchParams(location.hash.slice(1) || location.search.slice(1));
const TOKEN = params.get("token") || "";
const PLUGIN_ID = params.get("plugin") || "";

const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

function showError(msg) {
  $("#loading").hidden = true;
  $("#content").hidden = true;
  $("#actions").hidden = true;
  $("#error").hidden = false;
  $("#error").textContent = msg;
}

async function api(path, body) {
  const opts = { method: body !== undefined ? "POST" : "GET", headers: { "X-Kite-Token": TOKEN } };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  let data = null;
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
  return data;
}

function render(info) {
  $("#loading").hidden = true;
  $("#content").hidden = false;
  $("#actions").hidden = false;

  $("#plugName").textContent = info.name || info.id;
  $("#plugVer").textContent = "v" + (info.version || "0.0.0");
  $("#plugId").textContent = info.id;
  $("#plugAuthor").textContent = info.author ? "by " + info.author : "";
  $("#plugAuthor").hidden = !info.author;
  $("#plugDesc").textContent = info.description || "";
  $("#plugDesc").hidden = !info.description;
  $("#plugIcon").classList.add(info.id === "mysql" ? "mysql" : info.id === "redis" ? "redis" : info.id === "docker" ? "docker" : "generic");
  if (info.icon) {
    $("#plugIcon").classList.add("has-img");
    $("#plugIcon").innerHTML = `<img class="plug-img" src="${esc(info.icon)}" alt="" />`;
  }
  $("#dataDir").textContent = info.dataDir || "plugin-data/" + info.id;

  const perms = info.permissions || [];
  $("#permCount").textContent = perms.length + " 项";
  $("#permList").innerHTML = perms
    .map(
      (p) => `
    <li class="perm-item">
      <span class="perm-check">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5 10 17.5 19 7.5"/></svg>
      </span>
      <div class="perm-main">
        <div class="perm-title">${esc(p.title)} <code>${esc(p.scope)}</code></div>
        <div class="perm-desc">${esc(p.desc)}</div>
      </div>
    </li>`,
    )
    .join("");

  $("#prevDenied").hidden = info.state !== "denied";
  if (!perms.length) {
    $("#permList").innerHTML = `<li class="perm-item"><div class="perm-main"><div class="perm-title">该插件未声明额外权限</div><div class="perm-desc">它只能使用自己的存储空间与基础运行环境。</div></div></li>`;
  }
}

async function decide(approve) {
  const btnDeny = $("#btnDeny");
  const btnAllow = $("#btnAllow");
  btnDeny.disabled = true;
  btnAllow.disabled = true;
  $("#allowLabel").textContent = approve ? "正在打开…" : "正在处理…";
  try {
    await api("/api/plugins/consent", { id: PLUGIN_ID, approve, open: approve });
    // 允许时宿主会接管并关闭本窗口；拒绝时窗口也会关闭。
    if (!approve) {
      $("#allowLabel").textContent = "已拒绝";
    }
  } catch (e) {
    btnDeny.disabled = false;
    btnAllow.disabled = false;
    $("#allowLabel").textContent = "允许并打开";
    const prev = $("#prevDenied");
    prev.hidden = false;
    prev.textContent = e.message;
  }
}

$("#btnDeny").addEventListener("click", () => decide(false));
$("#btnAllow").addEventListener("click", () => decide(true));

(async () => {
  if (!PLUGIN_ID || !TOKEN) {
    showError("缺少插件参数或授权令牌");
    return;
  }
  try {
    const info = await api("/api/plugins/consent?id=" + encodeURIComponent(PLUGIN_ID));
    render(info);
    document.title = "授权 " + (info.name || info.id) + " · Kite";
  } catch (e) {
    showError(e.message);
  }
})();
