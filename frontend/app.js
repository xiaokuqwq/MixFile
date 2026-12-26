const state = {
  view: "library",
  folder: "/",
  query: "",
  files: [],
  folders: ["/"],
  selectedFileIds: new Set(),
  selectedFolders: new Set(),
  endpoints: [],
  templates: [],
  settings: {},
  system: {},
  parsedShare: null,
  previewItem: null,
};

const $ = (sel) => document.querySelector(sel);
const $$ = (sel) => Array.from(document.querySelectorAll(sel));

const VIEW_TITLES = {
  library: "文件库",
  transfer: "上传与解析",
  endpoints: "线路",
  webdav: "WebDAV",
  settings: "设置",
};

async function api(path, opts = {}) {
  const res = await fetch(path, opts);
  const ct = res.headers.get("content-type") || "";
  if (!res.ok) {
    let msg = "HTTP " + res.status;
    if (ct.includes("application/json")) {
      const j = await res.json().catch(() => ({}));
      if (j.error) msg = j.error;
    } else {
      const t = await res.text().catch(() => "");
      if (t) msg = t;
    }
    throw new Error(msg);
  }
  if (ct.includes("application/json")) return res.json();
  return res;
}

function toast(msg, isErr = false) {
  const wrap = $("#toastWrap");
  const el = document.createElement("div");
  el.className = "toast" + (isErr ? " err" : "");
  el.textContent = msg;
  wrap.appendChild(el);
  setTimeout(() => {
    el.classList.add("leaving");
    const done = () => el.remove();
    el.addEventListener("animationend", done, { once: true });
    setTimeout(done, 400);
  }, 3000);
}

function fmtBytes(n) {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return (i === 0 ? v : v.toFixed(v < 10 ? 2 : 1)) + " " + units[i];
}

function fmtTime(ms) {
  if (!ms) return "-";
  const d = new Date(ms);
  const p = (x) => String(x).padStart(2, "0");
  return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
}

function escHtml(s) {
  return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

async function copyText(text, label = "已复制") {
  try {
    await navigator.clipboard.writeText(text);
    toast(label);
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand("copy");
    ta.remove();
    toast(label);
  }
}

function parentFolder(f) {
  if (!f || f === "/") return "/";
  const idx = f.lastIndexOf("/");
  return idx <= 0 ? "/" : f.slice(0, idx);
}

function childFoldersOf(dir) {
  const prefix = dir === "/" ? "/" : dir + "/";
  const set = new Set();
  for (const f of state.folders) {
    if (f === "/" || f === dir) continue;
    if (f.startsWith(prefix)) {
      const rest = f.slice(prefix.length);
      const next = rest.split("/")[0];
      if (next) set.add(dir === "/" ? "/" + next : dir + "/" + next);
    }
  }
  return Array.from(set).sort();
}

function switchView(v) {
  state.view = v;
  $$(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.view === v));
  $$(".view").forEach((s) => s.classList.toggle("active", s.id === "view-" + v));
  $("#pageTitle").textContent = VIEW_TITLES[v] || "MixFile";
  $("#topbarActions").style.display = v === "library" ? "flex" : "none";
  if (v === "library") loadFiles();
  if (v === "transfer") { loadEndpoints(); loadTasks(); }
  if (v === "endpoints") loadEndpoints();
  if (v === "webdav" || v === "settings") loadSettings();
}

// --- Theme (system / light / dark, persisted) ---
const THEME_KEY = "mixfile-theme";
function currentThemeChoice() {
  try {
    const t = localStorage.getItem(THEME_KEY);
    if (t === "light" || t === "dark") return t;
  } catch {}
  return "system";
}
function applyTheme(choice) {
  const root = document.documentElement;
  if (choice === "light" || choice === "dark") root.setAttribute("data-theme", choice);
  else root.removeAttribute("data-theme");
  try {
    if (choice === "system") localStorage.removeItem(THEME_KEY);
    else localStorage.setItem(THEME_KEY, choice);
  } catch {}
  $$(".theme-btn").forEach((b) => b.setAttribute("aria-pressed", b.dataset.themeChoice === choice ? "true" : "false"));
}

function skeletonRows(n) {
  let html = "";
  for (let i = 0; i < n; i++) {
    html += '<tr class="skel-row" aria-hidden="true"><td></td><td><div class="file-name-cell"><div class="cds-skeleton skel-icon" style="--cds-skel-i:' + i + '"></div><div class="cds-skeleton skel-line" style="width:' + (42 + (i % 3) * 12) + '%;--cds-skel-i:' + i + '"></div></div></td><td><div class="cds-skeleton skel-line" style="width:56px;--cds-skel-i:' + i + '"></div></td><td><div class="cds-skeleton skel-line" style="width:96px;--cds-skel-i:' + i + '"></div></td><td></td></tr>';
  }
  return html;
}

// --- Library ---
let filesLoadedOnce = false;
async function loadFiles() {
  let skelTimer = 0;
  if (!filesLoadedOnce) {
    skelTimer = setTimeout(() => { $("#fileTableBody").innerHTML = skeletonRows(5); }, 150);
  }
  try {
    const searching = state.query.trim() !== "";
    const params = new URLSearchParams();
    params.set("folder", searching ? "*" : state.folder);
    if (searching) params.set("q", state.query.trim());
    const data = await api("/api/v1/files?" + params.toString());
    state.files = data.files || [];
    state.folders = data.folders || ["/"];
    renderBreadcrumb(searching);
    renderFolderSelects();
    renderFileTable(searching);
    filesLoadedOnce = true;
  } catch (e) {
    toast("加载失败: " + e.message, true);
  } finally {
    clearTimeout(skelTimer);
  }
}

function navigateTo(folder) {
  state.folder = folder || "/";
  state.query = "";
  $("#searchInput").value = "";
  state.selectedFileIds.clear();
  state.selectedFolders.clear();
  loadFiles();
}

function renderBreadcrumb(searching) {
  const nav = $("#breadcrumb");
  const btnParent = $("#btnParentDir");
  if (searching) {
    nav.innerHTML = '<button class="crumb-btn" data-path="/">根目录</button><span class="crumb-sep">/</span><span class="crumb-btn current">搜索结果</span>';
    btnParent.style.display = "inline-flex";
    btnParent.textContent = "返回根目录";
    btnParent.onclick = () => navigateTo("/");
  } else {
    const parts = state.folder === "/" ? [] : state.folder.slice(1).split("/");
    let html = '<button class="crumb-btn' + (parts.length === 0 ? " current" : "") + '" data-path="/">根目录</button>';
    let acc = "";
    parts.forEach((p, idx) => {
      acc += "/" + p;
      const isLast = idx === parts.length - 1;
      html += '<span class="crumb-sep">/</span><button class="crumb-btn' + (isLast ? " current" : "") + '" data-path="' + escHtml(acc) + '">' + escHtml(p) + "</button>";
    });
    nav.innerHTML = html;
    if (state.folder !== "/") {
      btnParent.style.display = "inline-flex";
      btnParent.textContent = "返回上级";
      btnParent.onclick = () => navigateTo(parentFolder(state.folder));
    } else {
      btnParent.style.display = "none";
    }
  }
  nav.querySelectorAll(".crumb-btn[data-path]").forEach((b) => {
    b.onclick = () => navigateTo(b.dataset.path);
  });
}

function renderFolderSelects() {
  const opts = state.folders.map((f) => '<option value="' + escHtml(f) + '">' + escHtml(f === "/" ? "根目录" : f) + "</option>").join("");
  $("#batchTargetFolder").innerHTML = opts;
  $("#uploadFolderSelect").innerHTML = opts;
  if (state.folders.includes(state.folder)) {
    $("#uploadFolderSelect").value = state.folder;
  }
}

function renderFileTable(searching) {
  const tbody = $("#fileTableBody");
  $("#colThirdHead").textContent = searching ? "位置" : "添加时间";
  const subdirs = searching ? [] : childFoldersOf(state.folder);
  updateBatchBar();

  if (!subdirs.length && !state.files.length) {
    tbody.innerHTML =
      '<tr><td colspan="5"><div class="empty-state">' +
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>' +
      "<div><strong>空目录</strong></div>" +
      "</div></td></tr>";
    return;
  }

  const folderRows = subdirs
    .map((dir) => {
      const name = dir.split("/").pop();
      const checked = state.selectedFolders.has(dir) ? " checked" : "";
      return (
        '<tr class="folder-row" data-open-dir="' + escHtml(dir) + '">' +
        '<td><input type="checkbox" class="folder-check" data-dir="' + escHtml(dir) + '"' + checked + " /></td>" +
        '<td><div class="file-name-cell">' +
        '<div class="folder-icon"><svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg></div>' +
        '<span class="file-name-text">' + escHtml(name) + "</span>" +
        "</div></td>" +
        '<td class="muted">文件夹</td>' +
        '<td class="muted">-</td>' +
        '<td><div class="row-actions">' +
        '<button class="icon-btn danger" data-del-dir="' + escHtml(dir) + '" title="删除文件夹"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/></svg></button>' +
        "</div></td></tr>"
      );
    })
    .join("");

  const fileRows = state.files
    .map((f) => {
      const checked = state.selectedFileIds.has(f.id) ? " checked" : "";
      const starCls = f.favorite ? " starred" : "";
      const thirdCol = searching
        ? '<span class="badge badge-mint">' + escHtml(f.folder === "/" ? "根目录" : f.folder) + "</span>"
        : '<span class="muted tabular">' + fmtTime(f.created_at) + "</span>";
      return (
        "<tr>" +
        '<td><input type="checkbox" class="row-check" data-id="' + escHtml(f.id) + '"' + checked + " /></td>" +
        '<td><div class="file-name-cell">' +
        '<div class="file-icon"><svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg></div>' +
        '<span class="file-name-text" title="' + escHtml(f.name) + '">' + escHtml(f.name) + "</span>" +
        "</div></td>" +
        '<td class="tabular">' + fmtBytes(f.size) + "</td>" +
        "<td>" + thirdCol + "</td>" +
        '<td><div class="row-actions">' +
        '<button class="icon-btn' + starCls + '" data-act="fav" data-id="' + escHtml(f.id) + '" title="收藏"><svg viewBox="0 0 24 24" fill="' + (f.favorite ? "currentColor" : "none") + '" stroke="currentColor" stroke-width="1.8"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg></button>' +
        '<button class="icon-btn" data-act="preview" data-id="' + escHtml(f.id) + '" title="预览"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/></svg></button>' +
        '<button class="icon-btn" data-act="copy" data-id="' + escHtml(f.id) + '" title="复制分享码"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg></button>' +
        '<button class="icon-btn" data-act="download" data-id="' + escHtml(f.id) + '" title="下载"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg></button>' +
        '<button class="icon-btn danger" data-act="delete" data-id="' + escHtml(f.id) + '" title="删除"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/></svg></button>' +
        "</div></td></tr>"
      );
    })
    .join("");

  tbody.innerHTML = folderRows + fileRows;

  tbody.querySelectorAll(".folder-row").forEach((tr) => {
    tr.onclick = (e) => {
      if (e.target.closest("input, button")) return;
      navigateTo(tr.dataset.openDir);
    };
  });
  tbody.querySelectorAll(".folder-check").forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) state.selectedFolders.add(cb.dataset.dir);
      else state.selectedFolders.delete(cb.dataset.dir);
      updateBatchBar();
    };
  });
  tbody.querySelectorAll("[data-del-dir]").forEach((btn) => {
    btn.onclick = async (e) => {
      e.stopPropagation();
      await api("/api/v1/folders", { method: "DELETE", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ folder: btn.dataset.delDir }) });
      state.selectedFolders.delete(btn.dataset.delDir);
      toast("已删除文件夹");
      loadFiles();
    };
  });
  tbody.querySelectorAll(".row-check").forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) state.selectedFileIds.add(cb.dataset.id);
      else state.selectedFileIds.delete(cb.dataset.id);
      updateBatchBar();
    };
  });
  tbody.querySelectorAll("[data-act]").forEach((btn) => {
    btn.onclick = () => handleFileAction(btn.dataset.act, btn.dataset.id);
  });
}

function updateBatchBar() {
  const n = state.selectedFileIds.size + state.selectedFolders.size;
  $("#batchBar").classList.toggle("show", n > 0);
  $("#batchCount").textContent = "已选 " + n + " 项";
}

async function handleFileAction(act, id) {
  const f = state.files.find((x) => x.id === id);
  if (!f) return;
  if (act === "fav") {
    await api("/api/v1/files/favorite", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ id }) });
    loadFiles();
  } else if (act === "copy") {
    const code = state.settings.short_code_default && f.short_code ? f.short_code : f.share_code;
    copyText(code, "已复制分享码");
  } else if (act === "preview") {
    openPreview(f.name, f.share_code, f.short_code);
  } else if (act === "download") {
    try {
      toast("正在下载 " + f.name);
      const res = await api("/api/v1/download/disk", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code: f.share_code }),
      });
      toast("已保存: " + res.path);
    } catch (e) {
      toast("下载失败: " + e.message, true);
    }
  } else if (act === "delete") {
    await api("/api/v1/files", { method: "DELETE", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ids: [id] }) });
    state.selectedFileIds.delete(id);
    toast("已删除");
    loadFiles();
  }
}

function openPreview(name, longCode, shortCode) {
  state.previewItem = { name, longCode, shortCode };
  $("#previewTitle").textContent = name;
  $("#previewCodeBox").textContent = longCode;
  const stage = $("#previewStage");
  const url = "/api/download?inline=1&s=" + encodeURIComponent(longCode);
  const ext = (name.split(".").pop() || "").toLowerCase();
  if (["mp4", "webm", "mkv", "mov"].includes(ext)) {
    stage.innerHTML = '<video controls preload="metadata" src="' + url + '"></video>';
  } else if (["mp3", "wav", "flac", "ogg", "m4a"].includes(ext)) {
    stage.innerHTML = '<audio controls src="' + url + '"></audio>';
  } else if (["png", "jpg", "jpeg", "gif", "webp", "svg"].includes(ext)) {
    stage.innerHTML = '<img src="' + url + '" alt="' + escHtml(name) + '" />';
  } else {
    stage.innerHTML = '<div class="empty-state"><strong>' + escHtml(name) + "</strong></div>";
  }
  $("#previewDrawer").classList.add("open");
  $("#btnClosePreview").focus({ preventScroll: true });
}

function closePreview() {
  $("#previewDrawer").classList.remove("open");
  setTimeout(() => {
    if (!$("#previewDrawer").classList.contains("open")) $("#previewStage").innerHTML = "";
  }, 320);
}

// --- New folder dialog (replaces window.prompt) ---
let folderDialogReturn = null;
function openFolderDialog() {
  folderDialogReturn = document.activeElement;
  const dlg = $("#folderDialog");
  $("#folderNameInput").value = "";
  dlg.classList.add("open");
  setTimeout(() => $("#folderNameInput").focus(), 30);
}
function closeFolderDialog() {
  $("#folderDialog").classList.remove("open");
  if (folderDialogReturn && folderDialogReturn.focus) folderDialogReturn.focus({ preventScroll: true });
}
async function submitFolderDialog() {
  const name = $("#folderNameInput").value;
  if (!name || !name.trim()) return;
  const clean = name.trim().replace(/^\/+|\/+$/g, "");
  const target = state.folder === "/" ? "/" + clean : state.folder + "/" + clean;
  try {
    await api("/api/v1/folders", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ folder: target }) });
    closeFolderDialog();
    toast("已创建文件夹");
    loadFiles();
  } catch (e) {
    toast("创建失败: " + e.message, true);
  }
}

// --- Upload & Tasks ---
async function uploadFiles(fileList) {
  const folder = $("#uploadFolderSelect").value || "/";
  const ep = $("#uploadEndpointSelect").value || "";
  for (const file of fileList) {
    const fd = new FormData();
    fd.append("file", file);
    toast("正在上传 " + file.name);
    try {
      await api("/api/v1/upload?folder=" + encodeURIComponent(folder) + "&endpoint=" + encodeURIComponent(ep), {
        method: "POST",
        body: fd,
      });
      toast("上传完成: " + file.name);
      loadTasks();
      loadFiles();
    } catch (e) {
      toast("上传失败: " + e.message, true);
      loadTasks();
    }
  }
}

async function loadTasks() {
  try {
    const data = await api("/api/v1/tasks");
    const list = $("#taskList");
    const tasks = data.tasks || [];
    if (!tasks.length) {
      list.innerHTML = '<p class="muted" style="margin:4px 0;">暂无任务</p>';
      return;
    }
    list.innerHTML = tasks
      .slice(0, 12)
      .map((t) => {
        const pct = t.total_bytes > 0 ? Math.min(100, Math.round((t.done_bytes * 100) / t.total_bytes)) : t.status === "completed" ? 100 : 15;
        const active = t.status !== "completed" && t.status !== "failed";
        const badge =
          t.status === "completed"
            ? '<span class="badge badge-success">' + (t.dedup_hit ? "秒传" : "完成") + "</span>"
            : t.status === "failed"
            ? '<span class="badge badge-danger">失败</span>'
            : '<span class="badge badge-mint">' + fmtBytes(t.speed_bps) + "/s</span>";
        return (
          '<div class="task-item">' +
          '<div class="task-top"><strong style="font-size:13px;">' + escHtml(t.file_name) + "</strong>" + badge + "</div>" +
          '<div class="progress-track"><div class="progress-fill' + (active ? " active" : "") + '" style="width:' + pct + '%"></div></div>' +
          (t.error ? '<div class="muted" style="color:var(--color-danger);margin-top:4px;">' + escHtml(t.error) + "</div>" : "") +
          "</div>"
        );
      })
      .join("");
  } catch {}
}

// --- Endpoints ---
let endpointsLoadedOnce = false;
async function loadEndpoints() {
  let skelTimer = 0;
  if (!endpointsLoadedOnce && state.view === "endpoints") {
    skelTimer = setTimeout(() => {
      $("#endpointList").innerHTML = '<div class="ep-list" style="margin-top:8px;"><div class="cds-skeleton skel-card" style="--cds-skel-i:0"></div><div class="cds-skeleton skel-card" style="--cds-skel-i:1"></div><div class="cds-skeleton skel-card" style="--cds-skel-i:2"></div></div>';
    }, 150);
  }
  try {
    const data = await api("/api/v1/endpoints");
    state.endpoints = data.endpoints || [];
    state.templates = data.templates || [];
    renderEndpoints();
    const sel = $("#uploadEndpointSelect");
    const enabled = state.endpoints.filter((e) => e.enabled);
    if (!enabled.length) {
      sel.innerHTML = '<option value="">无可用线路</option>';
    } else {
      sel.innerHTML = enabled.map((e) => '<option value="' + escHtml(e.id) + '">' + escHtml(e.name) + "</option>").join("");
    }
    endpointsLoadedOnce = true;
  } catch (e) {
    toast("加载线路失败: " + e.message, true);
  } finally {
    clearTimeout(skelTimer);
  }
}

function renderEndpointCard(ep) {
  return (
    '<div class="ep-row" data-ep-id="' + escHtml(ep.id) + '">' +
    '<div class="ep-meta">' +
    '<div class="ep-name-line">' +
    '<span class="ep-name">' + escHtml(ep.name) + "</span>" +
    (ep.encrypt ? '<span class="badge badge-mint">AES-256</span>' : "") +
        "</div>" +
    '<div class="ep-url">' + escHtml(ep.type === "js" ? "JS 脚本" : ep.upload_url || "-") + "</div>" +
    '<div class="ep-test-slot" id="test-slot-' + escHtml(ep.id) + '"></div>' +
    "</div>" +
    '<div style="display:flex;gap:8px;flex-shrink:0;">' +
    '<button class="btn btn-sm" data-ep-act="toggle" data-id="' + escHtml(ep.id) + '">' + (ep.enabled ? "停用" : "启用") + "</button>" +
    '<button class="btn btn-sm" data-ep-act="test" data-id="' + escHtml(ep.id) + '">测速</button>' +
    '<button class="btn btn-sm" data-ep-act="edit" data-id="' + escHtml(ep.id) + '">编辑</button>' +
    (ep.builtin ? "" : '<button class="btn btn-sm btn-danger" data-ep-act="del" data-id="' + escHtml(ep.id) + '">删除</button>') +
    "</div></div>"
  );
}

function renderEndpoints() {
  const wrap = $("#endpointList");
  const builtins = state.endpoints.filter((e) => e.builtin);
  const customs = state.endpoints.filter((e) => !e.builtin);

  let html = "";
  if (builtins.length) {
    html += '<div class="group-label">内置线路</div><div class="ep-list">' + builtins.map(renderEndpointCard).join("") + "</div>";
  }
  html += '<div class="group-label">自定义线路</div>';
  if (customs.length) {
    html += '<div class="ep-list">' + customs.map(renderEndpointCard).join("") + "</div>";
  } else {
    html += '<div class="surface empty-state" style="padding:32px 20px;"><p>点击右上角添加自定义 HTTP 或 JS 线路</p></div>';
  }
  wrap.innerHTML = html;

  wrap.querySelectorAll("[data-ep-act]").forEach((btn) => {
    btn.onclick = async () => {
      const ep = state.endpoints.find((x) => x.id === btn.dataset.id);
      if (!ep) return;
      if (btn.dataset.epAct === "toggle") {
        await api("/api/v1/endpoints", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ...ep, enabled: !ep.enabled }),
        });
        loadEndpoints();
      }
      if (btn.dataset.epAct === "edit") openEndpointEditor(ep);
      if (btn.dataset.epAct === "del") {
        await api("/api/v1/endpoints?id=" + encodeURIComponent(ep.id), { method: "DELETE" });
        toast("已删除");
        loadEndpoints();
      }
      if (btn.dataset.epAct === "test") {
        const slot = $("#test-slot-" + ep.id);
        slot.innerHTML = '<div class="ep-test-banner">测速中...</div>';
        try {
          const r = await api("/api/v1/endpoints/test", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(ep),
          });
          slot.innerHTML = r.ok
            ? '<div class="ep-test-banner ok tabular">通过 · 上传 ' + r.upload_ms + "ms · 下载 " + r.download_ms + "ms</div>"
            : '<div class="ep-test-banner err">失败: ' + escHtml(r.error) + "</div>";
        } catch (e) {
          slot.innerHTML = '<div class="ep-test-banner err">' + escHtml(e.message) + "</div>";
        }
      }
    };
  });
}

let epModalReturn = null;
function setEndpointEditorOpen(open) {
  const m = $("#epModal");
  if (open) {
    epModalReturn = document.activeElement;
    m.classList.add("open");
    setTimeout(() => { if (m.classList.contains("open")) $("#epName").focus({ preventScroll: true }); }, 60);
  } else {
    if (!m.classList.contains("open")) return;
    m.classList.remove("open");
    if (typeof closePop === "function" && cdsOpen) closePop(false);
    if (epModalReturn && epModalReturn.focus) epModalReturn.focus({ preventScroll: true });
    epModalReturn = null;
  }
}
function endpointEditorOpen() {
  return $("#epModal").classList.contains("open");
}

function openEndpointEditor(ep = null, isNew = false) {
  const ed = $("#endpointEditor");
  setEndpointEditorOpen(true);
  $("#epEditorTitle").textContent = isNew ? "新建线路" : "编辑线路";
  $("#epId").value = isNew ? "" : ep?.id || "";
  $("#epName").value = ep?.name || "";
  $("#epType").value = ep?.type || "http";
  $("#epDisguise").value = ep?.disguise || "gif";
  $("#epChunkKB").value = ep?.chunk_size_kb || 1024;
  $("#epConcurrency").value = ep?.concurrency || 6;
  $("#epUploadURL").value = ep?.upload_url || "";
  $("#epMethod").value = ep?.method || "POST";
  $("#epBodyMode").value = ep?.body_mode || "multipart";
  $("#epFileField").value = ep?.file_field || "file";
  $("#epFileName").value = ep?.file_name || "1.gif";
  $("#epJsonPath").value = ep?.response_json_path || "";
  $("#epRegex").value = ep?.response_regex || "";
  $("#epUrlTpl").value = ep?.url_template || "";
  $("#epHeaders").value = ep?.headers ? JSON.stringify(ep.headers, null, 2) : "";
  $("#epScript").value = ep?.script || "";
  $("#epReferer").value = ep?.referer || "";
  $("#epProxy").value = ep?.proxy_url || "";
  $("#epEncrypt").checked = ep ? ep.encrypt !== false : true;
  $("#epAutoExtract").checked = ep ? ep.auto_extract_url !== false : true;
  $("#epStripQuery").checked = !!ep?.strip_query;
  $("#epInsecureTLS").checked = !!ep?.insecure_tls;
  $("#epEnabled").checked = ep ? ep.enabled !== false : true;
  $("#epEditorTestOut").style.display = "none";
  toggleEpMode();
}

function toggleEpMode() {
  const isJs = $("#epType").value === "js";
  $("#epHttpFields").style.display = isJs ? "none" : "block";
  $("#epJsFields").style.display = isJs ? "block" : "none";
}

function readEndpointForm() {
  let headers = {};
  const rawHdr = $("#epHeaders").value.trim();
  if (rawHdr) headers = JSON.parse(rawHdr);
  const existing = state.endpoints.find((x) => x.id === $("#epId").value.trim());
  return {
    id: $("#epId").value.trim(),
    builtin: existing ? !!existing.builtin : false,
    extra_form_fields: existing ? existing.extra_form_fields : undefined,
    name: $("#epName").value.trim() || "未命名线路",
    type: $("#epType").value,
    enabled: $("#epEnabled").checked,
    encrypt: $("#epEncrypt").checked,
    disguise: $("#epDisguise").value,
    chunk_size_kb: parseInt($("#epChunkKB").value, 10) || 1024,
    concurrency: parseInt($("#epConcurrency").value, 10) || 6,
    upload_url: $("#epUploadURL").value.trim(),
    method: $("#epMethod").value,
    body_mode: $("#epBodyMode").value,
    file_field: $("#epFileField").value.trim() || "file",
    file_name: $("#epFileName").value.trim(),
    response_json_path: $("#epJsonPath").value.trim(),
    response_regex: $("#epRegex").value.trim(),
    url_template: $("#epUrlTpl").value.trim(),
    headers,
    script: $("#epScript").value,
    referer: $("#epReferer").value.trim(),
    proxy_url: $("#epProxy").value.trim(),
    auto_extract_url: $("#epAutoExtract").checked,
    strip_query: $("#epStripQuery").checked,
    insecure_tls: $("#epInsecureTLS").checked,
  };
}

// --- Settings & WebDAV ---
async function loadSettings() {
  try {
    const [st, sys] = await Promise.all([api("/api/v1/settings"), api("/api/v1/system")]);
    state.settings = st;
    state.system = sys;
    $("#davUrlBox").textContent = sys.webdav_url || "http://127.0.0.1:4719/webdav/";
    $("#davEnabled").checked = !!st.webdav_enabled;
    $("#davUser").value = st.webdav_user || "";
    $("#davPass").value = st.webdav_pass || "";
    $("#davDot").classList.toggle("off", !st.webdav_enabled);
    $("#davStatusText").textContent = st.webdav_enabled ? "WebDAV 运行中" : "WebDAV 已关闭";

    $("#setDownloadDir").value = st.download_dir || "";
    $("#setChunkKB").value = st.default_chunk_kb || 1024;
    $("#setConcurrency").value = st.default_concurrency || 6;
    $("#setProxy").value = st.proxy_url || "";
    $("#setPort").value = st.http_port || 4719;
    $("#setDedup").checked = !!st.enable_md5_dedup;
    $("#setShortDefault").checked = !!st.short_code_default;
  } catch {}
}

// --- Wire Events ---
function init() {
  $$(".nav-item").forEach((b) => (b.onclick = () => switchView(b.dataset.view)));

  $("#searchInput").oninput = (e) => {
    state.query = e.target.value;
    loadFiles();
  };

  $("#btnQuickUpload").onclick = () => switchView("transfer");
  $("#btnNewFolder").onclick = () => openFolderDialog();
  $("#btnFolderCancel").onclick = () => closeFolderDialog();
  $("#btnFolderCreate").onclick = () => submitFolderDialog();
  $("#folderDialog").onclick = (e) => {
    if (e.target.id === "folderDialog") closeFolderDialog();
  };
  $("#folderNameInput").onkeydown = (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      submitFolderDialog();
    }
  };
  $$(".theme-btn").forEach((b) => (b.onclick = () => applyTheme(b.dataset.themeChoice)));
  applyTheme(currentThemeChoice());

  document.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key !== "Escape") return;
    if ($("#folderDialog").classList.contains("open")) {
      closeFolderDialog();
    } else if ($("#previewDrawer").classList.contains("open")) {
      closePreview();
    } else if (endpointEditorOpen()) {
      setEndpointEditorOpen(false);
    }
  });

  $("#checkAll").onchange = (e) => {
    state.selectedFileIds.clear();
    state.selectedFolders.clear();
    if (e.target.checked) {
      state.files.forEach((f) => state.selectedFileIds.add(f.id));
      if (!state.query.trim()) childFoldersOf(state.folder).forEach((d) => state.selectedFolders.add(d));
    }
    renderFileTable(state.query.trim() !== "");
  };

  $("#btnBatchMove").onclick = async () => {
    const target = $("#batchTargetFolder").value;
    await api("/api/v1/batch-move", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        file_ids: Array.from(state.selectedFileIds),
        folders: Array.from(state.selectedFolders),
        target,
      }),
    });
    state.selectedFileIds.clear();
    state.selectedFolders.clear();
    toast("移动成功");
    loadFiles();
  };

  $("#btnBatchDelete").onclick = async () => {
    if (state.selectedFileIds.size) {
      await api("/api/v1/files", {
        method: "DELETE",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ids: Array.from(state.selectedFileIds) }),
      });
    }
    for (const dir of state.selectedFolders) {
      await api("/api/v1/folders", { method: "DELETE", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ folder: dir }) });
    }
    state.selectedFileIds.clear();
    state.selectedFolders.clear();
    toast("已删除");
    loadFiles();
  };

  $("#btnBatchExport").onclick = () => {
    const ids = Array.from(state.selectedFileIds).join(",");
    window.location.href = "/api/v1/mixlist/export?ids=" + encodeURIComponent(ids);
  };
  $("#btnExportAllMixList").onclick = () => (window.location.href = "/api/v1/mixlist/export");
  $("#btnImportMixList").onclick = () => $("#mixListImportInput").click();
  $("#mixListImportInput").onchange = async (e) => {
    const f = e.target.files[0];
    if (!f) return;
    const text = await f.text();
    const res = await api("/api/v1/mixlist/import", { method: "POST", body: text });
    toast("已导入 " + res.imported + " 项");
    loadFiles();
  };

  // Dropzone
  const dz = $("#dropzone");
  const fi = $("#fileInput");
  dz.onclick = () => fi.click();
  dz.ondragover = (e) => { e.preventDefault(); dz.classList.add("dragover"); };
  dz.ondragleave = () => dz.classList.remove("dragover");
  dz.ondrop = (e) => {
    e.preventDefault();
    dz.classList.remove("dragover");
    if (e.dataTransfer.files.length) uploadFiles(e.dataTransfer.files);
  };
  fi.onchange = () => {
    if (fi.files.length) uploadFiles(fi.files);
    fi.value = "";
  };
  $("#btnClearTasks").onclick = async () => {
    await api("/api/v1/tasks", { method: "DELETE" });
    loadTasks();
  };

  // Share parse
  $("#btnParseShare").onclick = async () => {
    const code = $("#shareCodeInput").value.trim();
    if (!code) return;
    try {
      const res = await api("/api/v1/share/parse", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code }),
      });
      state.parsedShare = res;
      $("#srName").textContent = res.info.f;
      $("#srSize").textContent = fmtBytes(res.info.s);
      $("#shareResultBox").style.display = "block";
    } catch (e) {
      toast("解析失败: " + e.message, true);
    }
  };
  $("#btnClearShare").onclick = () => {
    $("#shareCodeInput").value = "";
    $("#shareResultBox").style.display = "none";
  };
  $("#btnSharePreview").onclick = () => {
    if (!state.parsedShare) return;
    openPreview(state.parsedShare.info.f, state.parsedShare.long_code, state.parsedShare.short_code);
  };
  $("#btnShareSave").onclick = async () => {
    if (!state.parsedShare) return;
    await api("/api/v1/share/save", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: state.parsedShare.long_code, folder: state.folder }),
    });
    toast("已存入文件库");
  };
  $("#btnShareDownload").onclick = async () => {
    if (!state.parsedShare) return;
    toast("正在下载");
    const res = await api("/api/v1/download/disk", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: state.parsedShare.long_code }),
    });
    toast("已保存: " + res.path);
  };

  // Endpoints
  $("#epType").onchange = toggleEpMode;
  $("#btnNewEndpoint").onclick = () => openEndpointEditor(null, true);
  $("#btnCloseEpEditor").onclick = () => setEndpointEditorOpen(false);
  $("#btnCancelEpEditor").onclick = () => setEndpointEditorOpen(false);
  $("#epModal").onclick = (e) => {
    if (e.target.id === "epModal") setEndpointEditorOpen(false);
  };
  $$("[data-tpl]").forEach((btn) => {
    btn.onclick = () => {
      const tpl = state.templates.find((t) => t.id === btn.dataset.tpl);
      if (tpl) openEndpointEditor(tpl, true);
    };
  });
  $("#btnSaveEndpoint").onclick = async () => {
    try {
      const cfg = readEndpointForm();
      await api("/api/v1/endpoints", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cfg) });
      toast("已保存");
      setEndpointEditorOpen(false);
      loadEndpoints();
    } catch (e) {
      toast("保存失败: " + e.message, true);
    }
  };
  $("#btnTestEditorEndpoint").onclick = async () => {
    const out = $("#epEditorTestOut");
    out.style.display = "block";
    out.innerHTML = '<div class="ep-test-banner">测速中...</div>';
    try {
      const cfg = readEndpointForm();
      const r = await api("/api/v1/endpoints/test", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cfg) });
      out.innerHTML = r.ok
        ? '<div class="ep-test-banner ok tabular">通过 · 上传 ' + r.upload_ms + "ms · 下载 " + r.download_ms + "ms</div>"
        : '<div class="ep-test-banner err">失败: ' + escHtml(r.error) + "</div>";
    } catch (e) {
      out.innerHTML = '<div class="ep-test-banner err">' + escHtml(e.message) + "</div>";
    }
  };

  // WebDAV & Backup
  $("#btnCopyDavUrl").onclick = () => copyText($("#davUrlBox").textContent, "已复制");
  $("#btnSaveDav").onclick = async () => {
    const st = { ...state.settings, webdav_enabled: $("#davEnabled").checked, webdav_user: $("#davUser").value.trim(), webdav_pass: $("#davPass").value };
    await api("/api/v1/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(st) });
    toast("已保存");
    loadSettings();
  };
  $("#btnExportBackup").onclick = () => {
    const pass = $("#backupPass").value.trim();
    if (!pass) return toast("请输入密码", true);
    window.location.href = "/api/v1/backup/export?pass=" + encodeURIComponent(pass);
  };
  $("#btnImportBackup").onclick = () => {
    if (!$("#backupPass").value.trim()) return toast("请输入密码", true);
    $("#backupImportInput").click();
  };
  $("#backupImportInput").onchange = async (e) => {
    const f = e.target.files[0];
    if (!f) return;
    try {
      const buf = await f.arrayBuffer();
      const res = await api("/api/v1/backup/import?pass=" + encodeURIComponent($("#backupPass").value.trim()), { method: "POST", body: buf });
      toast("已恢复 " + res.imported + " 项");
      loadFiles();
    } catch (err) {
      toast("恢复失败: " + err.message, true);
    }
  };

  // Settings
  $("#btnSaveSettings").onclick = async () => {
    const st = {
      ...state.settings,
      download_dir: $("#setDownloadDir").value.trim(),
      default_chunk_kb: parseInt($("#setChunkKB").value, 10) || 1024,
      default_concurrency: parseInt($("#setConcurrency").value, 10) || 6,
      proxy_url: $("#setProxy").value.trim(),
      http_port: parseInt($("#setPort").value, 10) || 4719,
      enable_md5_dedup: $("#setDedup").checked,
      short_code_default: $("#setShortDefault").checked,
    };
    await api("/api/v1/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(st) });
    toast("已保存");
    loadSettings();
  };

  // Preview drawer
  $("#btnClosePreview").onclick = () => closePreview();
  $("#previewDrawer").onclick = (e) => {
    if (e.target.id === "previewDrawer") closePreview();
  };
  $("#btnPreviewCopyLong").onclick = () => state.previewItem && copyText(state.previewItem.longCode, "已复制长码");
  $("#btnPreviewCopyShort").onclick = () => state.previewItem && copyText(state.previewItem.shortCode || state.previewItem.longCode, "已复制短码");
  $("#btnPreviewDownload").onclick = async () => {
    if (!state.previewItem) return;
    toast("正在下载");
    const res = await api("/api/v1/download/disk", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: state.previewItem.longCode }),
    });
    toast("已保存: " + res.path);
  };

  loadSettings();
  loadFiles();
  loadEndpoints();
  const h = (location.hash || "").replace(/^#/, "");
  if (h && VIEW_TITLES[h]) switchView(h);
}


// ==========================================================================
// CDS custom dropdown (replaces native <select> popups), procedural UI sounds,
// keyboard shortcuts, WebKit IME guard, preview zoom.
// ==========================================================================

// --- WebKit 500ms post-composition guard (manual ch.03 / ch.08) ---
let cdsLastCompositionEnd = -Infinity;
document.addEventListener("compositionend", (e) => { cdsLastCompositionEnd = e.timeStamp; }, true);
function cdsIsComposing(e) {
  if (e.isComposing || e.keyCode === 229) return true;
  const webkit = /Apple/.test(navigator.vendor || "");
  if (webkit && (e.key === "Enter" || e.key === "Escape") && Math.abs(e.timeStamp - cdsLastCompositionEnd) < 500) {
    cdsLastCompositionEnd = -Infinity;
    return true;
  }
  return false;
}

// --- Procedural Web Audio sounds (manual ch.05 / ch.07: oscillator synthesis, ~30% ceiling, kept subtle) ---
const SFX_KEY = "mixfile-sfx";
const sfx = {
  ctx: null,
  enabled() { try { return localStorage.getItem(SFX_KEY) !== "off"; } catch { return true; } },
  unlock() {
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return;
    if (!this.ctx) { try { this.ctx = new AC(); } catch { this.ctx = null; } }
    if (this.ctx && this.ctx.state === "suspended") this.ctx.resume().catch(() => {});
  },
  tone(freq, start, dur, peak, type = "sine", endFreq) {
    const ctx = this.ctx;
    const t = ctx.currentTime + start;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = type;
    osc.frequency.setValueAtTime(freq, t);
    if (endFreq) osc.frequency.exponentialRampToValueAtTime(endFreq, t + dur);
    gain.gain.setValueAtTime(0.0001, t);
    gain.gain.exponentialRampToValueAtTime(peak, t + 0.012);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start(t);
    osc.stop(t + dur + 0.02);
  },
  play(kind) {
    if (!this.enabled()) return;
    this.unlock();
    if (!this.ctx || this.ctx.state !== "running") return;
    try {
      if (kind === "done") { this.tone(660, 0, 0.16, 0.07); this.tone(880, 0.09, 0.26, 0.06); }
      else if (kind === "tick") { this.tone(520, 0, 0.09, 0.045, "triangle"); }
      else if (kind === "error") { this.tone(320, 0, 0.26, 0.07, "sine", 180); }
      else if (kind === "toggle") { this.tone(740, 0, 0.05, 0.03, "triangle"); }
    } catch {}
  },
};
document.addEventListener("pointerdown", () => sfx.unlock(), { capture: true, passive: true });
document.addEventListener("keydown", () => sfx.unlock(), { capture: true, passive: true });

// Sound hooks ride on toast(): completion / copy / error messages already flow through it.
const cdsBaseToast = toast;
toast = function (msg, isErr = false) {
  const m = String(msg || "");
  if (isErr || /失败/.test(m)) sfx.play("error");
  else if (/^已复制/.test(m)) sfx.play("tick");
  else if (/^(上传完成|已保存|已存入|已导入|已恢复|移动成功|已创建)/.test(m)) sfx.play("done");
  return cdsBaseToast(msg, isErr);
};

function initSfxSetting() {
  const box = $("#setSfx");
  if (!box) return;
  box.checked = sfx.enabled();
  box.onchange = () => {
    try { localStorage.setItem(SFX_KEY, box.checked ? "on" : "off"); } catch {}
    if (box.checked) sfx.play("toggle");
  };
}

// --- CDS dropdown ---
const cdsSelects = [];
let cdsOpen = null;
const CDS_CHECK = '<svg class="cds-select-check" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 8.5l3 3 6-6.5"/></svg>';

function enhanceSelect(sel) {
  if (sel.dataset.cdsEnhanced) return;
  sel.dataset.cdsEnhanced = "1";
  const wrap = document.createElement("div");
  wrap.className = "cds-select" + (sel.id === "batchTargetFolder" ? " compact" : "");
  sel.parentNode.insertBefore(wrap, sel);
  wrap.appendChild(sel);
  sel.classList.add("cds-select-native");
  sel.tabIndex = -1;
  sel.setAttribute("aria-hidden", "true");
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = "cds-select-btn";
  btn.id = sel.id + "Btn";
  btn.setAttribute("aria-haspopup", "listbox");
  btn.setAttribute("aria-expanded", "false");
  btn.innerHTML = '<span class="cds-select-label"></span><svg class="cds-select-chevron" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';
  wrap.appendChild(btn);
  const label = document.querySelector('label[for="' + sel.id + '"]');
  if (label) {
    label.htmlFor = btn.id;
    btn.setAttribute("aria-labelledby", "");
    if (!label.id) label.id = sel.id + "Label";
    btn.setAttribute("aria-labelledby", label.id);
  }
  const ui = { sel, wrap, btn, pop: null, active: -1 };
  cdsSelects.push(ui);
  const sync = () => {
    const opt = sel.options[sel.selectedIndex];
    btn.querySelector(".cds-select-label").textContent = opt ? opt.textContent : "";
    btn.disabled = sel.disabled;
    if (ui.pop && !ui.pop.hidden) renderPop(ui);
  };
  ui.sync = sync;
  new MutationObserver(sync).observe(sel, { childList: true, subtree: true, attributes: true, characterData: true });
  sel.addEventListener("change", sync);
  btn.addEventListener("click", () => (cdsOpen === ui ? closePop(true) : openPop(ui)));
  btn.addEventListener("keydown", (e) => onBtnKey(ui, e));
  sync();
}

// Programmatic .value / .selectedIndex writes do not fire events; mirror them to the button label.
for (const prop of ["value", "selectedIndex"]) {
  const d = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, prop);
  Object.defineProperty(HTMLSelectElement.prototype, prop, {
    configurable: true,
    enumerable: d.enumerable,
    get() { return d.get.call(this); },
    set(v) {
      d.set.call(this, v);
      const ui = cdsSelects.find((u) => u.sel === this);
      if (ui) ui.sync();
    },
  });
}

function renderPop(ui) {
  const pop = ui.pop;
  pop.innerHTML = "";
  Array.from(ui.sel.options).forEach((o, i) => {
    const el = document.createElement("div");
    el.className = "cds-select-opt";
    el.id = ui.sel.id + "Opt" + i;
    el.setAttribute("role", "option");
    el.setAttribute("aria-selected", i === ui.sel.selectedIndex ? "true" : "false");
    if (o.disabled) el.setAttribute("aria-disabled", "true");
    const t = document.createElement("span");
    t.textContent = o.textContent;
    el.appendChild(t);
    el.insertAdjacentHTML("beforeend", CDS_CHECK);
    el.addEventListener("pointermove", () => setActive(ui, i));
    el.addEventListener("click", () => choose(ui, i));
    pop.appendChild(el);
  });
  setActive(ui, ui.active >= 0 ? ui.active : ui.sel.selectedIndex);
}

function setActive(ui, i) {
  const opts = ui.pop.querySelectorAll(".cds-select-opt");
  if (!opts.length) return;
  i = Math.max(0, Math.min(opts.length - 1, i));
  ui.active = i;
  opts.forEach((o, k) => o.classList.toggle("active", k === i));
  ui.btn.setAttribute("aria-activedescendant", opts[i].id);
  opts[i].scrollIntoView({ block: "nearest" });
}

function placePop(ui) {
  const r = ui.btn.getBoundingClientRect();
  const pop = ui.pop;
  pop.style.minWidth = Math.max(r.width, 140) + "px";
  pop.style.left = "0px";
  pop.style.top = "0px";
  const pw = pop.offsetWidth;
  const ph = pop.offsetHeight;
  let left = Math.min(r.left, window.innerWidth - pw - 8);
  let top = r.bottom + 4;
  pop.classList.remove("above");
  if (top + ph > window.innerHeight - 8) {
    if (r.top - 4 - ph > 8) {
      top = r.top - 4 - ph;
      pop.classList.add("above");
    } else {
      top = window.innerHeight - 8 - ph;
    }
  }
  pop.style.left = Math.max(8, left) + "px";
  pop.style.top = Math.max(8, top) + "px";
}

function openPop(ui) {
  if (ui.btn.disabled) return;
  if (cdsOpen) closePop(false);
  if (!ui.pop) {
    ui.pop = document.createElement("div");
    ui.pop.className = "cds-select-pop";
    ui.pop.setAttribute("role", "listbox");
    ui.pop.hidden = true;
    document.body.appendChild(ui.pop);
  }
  ui.active = -1;
  ui.pop.hidden = false;
  renderPop(ui);
  placePop(ui);
  ui.btn.setAttribute("aria-expanded", "true");
  cdsOpen = ui;
  sfx.play("toggle");
}

function closePop(refocus) {
  if (!cdsOpen) return;
  const ui = cdsOpen;
  cdsOpen = null;
  ui.pop.hidden = true;
  ui.btn.setAttribute("aria-expanded", "false");
  ui.btn.removeAttribute("aria-activedescendant");
  if (refocus) ui.btn.focus({ preventScroll: true });
}

function choose(ui, i) {
  const o = ui.sel.options[i];
  if (!o || o.disabled) return;
  const changed = ui.sel.selectedIndex !== i;
  ui.sel.selectedIndex = i;
  ui.sync();
  closePop(true);
  if (changed) {
    ui.sel.dispatchEvent(new Event("input", { bubbles: true }));
    ui.sel.dispatchEvent(new Event("change", { bubbles: true }));
  }
}

function onBtnKey(ui, e) {
  if (cdsIsComposing(e)) return;
  const open = cdsOpen === ui;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    if (!open) return openPop(ui);
    setActive(ui, ui.active + (e.key === "ArrowDown" ? 1 : -1));
  } else if (e.key === "Home" && open) {
    e.preventDefault(); setActive(ui, 0);
  } else if (e.key === "End" && open) {
    e.preventDefault(); setActive(ui, ui.sel.options.length - 1);
  } else if ((e.key === "Enter" || e.key === " ") && open) {
    e.preventDefault(); choose(ui, ui.active);
  } else if (e.key === "Escape" && open) {
    e.preventDefault(); e.stopPropagation(); closePop(true);
  } else if (e.key === "Tab" && open) {
    closePop(false);
  }
}

document.addEventListener("pointerdown", (e) => {
  if (cdsOpen && !cdsOpen.pop.contains(e.target) && !cdsOpen.btn.contains(e.target)) closePop(false);
}, true);
window.addEventListener("resize", () => closePop(false));
document.addEventListener("scroll", (e) => {
  if (!cdsOpen || (e.target instanceof Node && cdsOpen.pop.contains(e.target))) return;
  const b = cdsOpen.btn.getBoundingClientRect();
  if (b.bottom < 0 || b.top > window.innerHeight) closePop(false);
  else placePop(cdsOpen);
}, true);

function initCdsSelects() {
  document.querySelectorAll("select").forEach(enhanceSelect);
}

// --- Keyboard shortcuts: Ctrl/Cmd+K or "/" focuses library search; Escape clears it ---
function initSearchShortcuts() {
  const input = $("#searchInput");
  if (!input) return;
  document.addEventListener("keydown", (e) => {
    if (cdsIsComposing(e)) return;
    const mod = (e.metaKey || e.ctrlKey) && !e.altKey && (e.key === "k" || e.key === "K");
    const slash = e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey &&
      !/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || "") && !document.activeElement?.isContentEditable;
    if (!mod && !slash) return;
    e.preventDefault();
    if (cdsOpen) closePop(false);
    switchView("library");
    input.focus({ preventScroll: true });
    input.select();
  });
  input.addEventListener("keydown", (e) => {
    if (cdsIsComposing(e)) return;
    if (e.key === "Escape") {
      e.stopPropagation();
      if (input.value) {
        input.value = "";
        input.dispatchEvent(new Event("input", { bubbles: true }));
      } else {
        input.blur();
      }
    }
  });
}

// --- Preview image click zoom (manual ch.05 lightbox zoom, restrained) ---
function initPreviewZoom() {
  const stage = $("#previewStage");
  if (!stage) return;
  stage.addEventListener("click", (e) => {
    if (e.target.tagName === "IMG") e.target.classList.toggle("zoomed");
  });
}

const cdsBaseInit = init;
init = function () {
  cdsBaseInit();
  initCdsSelects();
  initSfxSetting();
  initSearchShortcuts();
  initPreviewZoom();
};

init();
