const state = {
  view: "library",
  folder: "*",
  query: "",
  files: [],
  folders: ["/"],
  selectedIds: new Set(),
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
  endpoints: "自定义线路",
  webdav: "WebDAV 与备份",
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
  setTimeout(() => el.remove(), 3200);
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

// --- Library ---
async function loadFiles() {
  try {
    const params = new URLSearchParams();
    if (state.folder && state.folder !== "*") params.set("folder", state.folder);
    if (state.query) params.set("q", state.query);
    const data = await api("/api/v1/files?" + params.toString());
    state.files = data.files || [];
    state.folders = data.folders || ["/"];
    renderFolders();
    renderFileTable();
  } catch (e) {
    toast("加载文件库失败: " + e.message, true);
  }
}

function renderFolders() {
  const bar = $("#folderBar");
  const chips = [{ label: "全部文件", val: "*" }, ...state.folders.map((f) => ({ label: f === "/" ? "根目录" : f, val: f }))];
  bar.innerHTML = chips
    .map((c) => '<button class="folder-chip' + (state.folder === c.val ? " active" : "") + '" data-folder="' + escHtml(c.val) + '">' + escHtml(c.label) + "</button>")
    .join("");
  bar.querySelectorAll(".folder-chip").forEach((btn) => {
    btn.onclick = () => {
      state.folder = btn.dataset.folder;
      state.selectedIds.clear();
      loadFiles();
    };
  });

  const opts = state.folders.map((f) => '<option value="' + escHtml(f) + '">' + escHtml(f === "/" ? "根目录 (/)" : f) + "</option>").join("");
  $("#batchTargetFolder").innerHTML = opts;
  $("#uploadFolderSelect").innerHTML = opts;
}

function renderFileTable() {
  const tbody = $("#fileTableBody");
  updateBatchBar();
  if (!state.files.length) {
    tbody.innerHTML =
      '<tr><td colspan="6"><div class="empty-state">' +
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>' +
      '<div><strong>当前目录还没有文件</strong></div>' +
      '<p>点击右上角「上传文件」，或在「上传与解析」中粘贴 mf:// 分享码即可开始</p>' +
      "</div></td></tr>";
    return;
  }

  tbody.innerHTML = state.files
    .map((f) => {
      const checked = state.selectedIds.has(f.id) ? " checked" : "";
      const starCls = f.favorite ? " starred" : "";
      return (
        "<tr>" +
        '<td><input type="checkbox" class="row-check" data-id="' + escHtml(f.id) + '"' + checked + " /></td>" +
        '<td><div class="file-name-cell">' +
        '<div class="file-icon"><svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg></div>' +
        '<span class="file-name-text" title="' + escHtml(f.name) + '">' + escHtml(f.name) + "</span>" +
        "</div></td>" +
        '<td class="tabular">' + fmtBytes(f.size) + "</td>" +
        '<td><span class="badge badge-mint">' + escHtml(f.folder === "/" ? "根目录" : f.folder) + "</span></td>" +
        '<td class="muted tabular">' + fmtTime(f.created_at) + "</td>" +
        '<td><div class="row-actions">' +
        '<button class="icon-btn' + starCls + '" data-act="fav" data-id="' + escHtml(f.id) + '" title="收藏"><svg viewBox="0 0 24 24" fill="' + (f.favorite ? "currentColor" : "none") + '" stroke="currentColor" stroke-width="1.8"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg></button>' +
        '<button class="icon-btn" data-act="preview" data-id="' + escHtml(f.id) + '" title="在线预览"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"/><circle cx="12" cy="12" r="3"/></svg></button>' +
        '<button class="icon-btn" data-act="copy" data-id="' + escHtml(f.id) + '" title="复制分享码"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg></button>' +
        '<button class="icon-btn" data-act="download" data-id="' + escHtml(f.id) + '" title="下载到本地"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg></button>' +
        '<button class="icon-btn danger" data-act="delete" data-id="' + escHtml(f.id) + '" title="删除"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/></svg></button>' +
        "</div></td></tr>"
      );
    })
    .join("");

  tbody.querySelectorAll(".row-check").forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) state.selectedIds.add(cb.dataset.id);
      else state.selectedIds.delete(cb.dataset.id);
      updateBatchBar();
    };
  });

  tbody.querySelectorAll("[data-act]").forEach((btn) => {
    btn.onclick = () => handleFileAction(btn.dataset.act, btn.dataset.id);
  });
}

function updateBatchBar() {
  const n = state.selectedIds.size;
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
      toast("开始下载 " + f.name + "...");
      const res = await api("/api/v1/download/disk", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code: f.share_code }),
      });
      toast("已保存到: " + res.path);
    } catch (e) {
      toast("下载失败: " + e.message, true);
    }
  } else if (act === "delete") {
    await api("/api/v1/files", { method: "DELETE", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ids: [id] }) });
    state.selectedIds.delete(id);
    toast("已移除记录");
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
    stage.innerHTML = '<div class="empty-state"><div><strong>' + escHtml(name) + '</strong></div><p>该文件类型请下载到本地打开</p></div>';
  }
  $("#previewDrawer").classList.add("open");
}

// --- Upload & Tasks ---
async function uploadFiles(fileList) {
  const folder = $("#uploadFolderSelect").value || "/";
  const ep = $("#uploadEndpointSelect").value || "";
  for (const file of fileList) {
    const fd = new FormData();
    fd.append("file", file);
    toast("正在加密上传 " + file.name + "...");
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
      list.innerHTML = '<p class="muted" style="margin:4px 0;">暂无传输任务</p>';
      return;
    }
    list.innerHTML = tasks
      .slice(0, 12)
      .map((t) => {
        const pct = t.total_bytes > 0 ? Math.min(100, Math.round((t.done_bytes * 100) / t.total_bytes)) : t.status === "completed" ? 100 : 15;
        const badge =
          t.status === "completed"
            ? '<span class="badge badge-success">' + (t.dedup_hit ? "MD5 秒传" : "已完成") + "</span>"
            : t.status === "failed"
            ? '<span class="badge badge-danger">失败</span>'
            : '<span class="badge badge-mint">' + fmtBytes(t.speed_bps) + "/s</span>";
        return (
          '<div class="task-item">' +
          '<div class="task-top"><strong style="font-size:13px;">' + escHtml(t.file_name) + "</strong>" + badge + "</div>" +
          '<div class="progress-track"><div class="progress-fill" style="width:' + pct + '%"></div></div>' +
          (t.error ? '<div class="muted" style="color:var(--color-danger);margin-top:4px;">' + escHtml(t.error) + "</div>" : "") +
          "</div>"
        );
      })
      .join("");
  } catch {}
}

// --- Endpoints ---
async function loadEndpoints() {
  try {
    const data = await api("/api/v1/endpoints");
    state.endpoints = data.endpoints || [];
    state.templates = data.templates || [];
    renderEndpoints();
    const sel = $("#uploadEndpointSelect");
    const enabled = state.endpoints.filter((e) => e.enabled);
    if (!enabled.length) {
      sel.innerHTML = '<option value="">请先在「自定义线路」添加线路</option>';
    } else {
      sel.innerHTML = enabled.map((e) => '<option value="' + escHtml(e.id) + '">' + escHtml(e.name) + " (" + e.type.toUpperCase() + ")</option>").join("");
    }
  } catch (e) {
    toast("加载线路失败: " + e.message, true);
  }
}

function renderEndpoints() {
  const wrap = $("#endpointList");
  if (!state.endpoints.length) {
    wrap.innerHTML =
      '<div class="surface empty-state">' +
      '<div><strong>还没有自定义线路</strong></div>' +
      '<p>点击上方「+ 通用图床模板」「+ AList 模板」或「+ JS 脚本模板」快速创建，自动获得 AES-256 加密与图像伪装</p>' +
      "</div>";
    return;
  }
  wrap.innerHTML = state.endpoints
    .map((ep) => {
      return (
        '<div class="ep-row" data-ep-id="' + escHtml(ep.id) + '">' +
        '<div class="ep-meta">' +
        '<div class="ep-name-line">' +
        '<span class="ep-name">' + escHtml(ep.name) + "</span>" +
        '<span class="badge badge-sky">' + ep.type.toUpperCase() + "</span>" +
        (ep.encrypt ? '<span class="badge badge-mint">AES-256</span>' : "") +
        '<span class="badge badge-amber">' + escHtml((ep.disguise || "gif").toUpperCase()) + "</span>" +
        (ep.enabled ? '<span class="badge badge-success">启用</span>' : '<span class="badge">已禁用</span>') +
        "</div>" +
        '<div class="ep-url">' + escHtml(ep.type === "js" ? "自定义 JS 脚本（mixfile-scripts 兼容）" : ep.upload_url || "-") + "</div>" +
        '<div class="ep-test-slot" id="test-slot-' + escHtml(ep.id) + '"></div>' +
        "</div>" +
        '<div style="display:flex;gap:8px;flex-shrink:0;">' +
        '<button class="btn btn-sm" data-ep-act="test" data-id="' + escHtml(ep.id) + '">一键测速</button>' +
        '<button class="btn btn-sm" data-ep-act="edit" data-id="' + escHtml(ep.id) + '">编辑</button>' +
        '<button class="btn btn-sm btn-danger" data-ep-act="del" data-id="' + escHtml(ep.id) + '">删除</button>' +
        "</div></div>"
      );
    })
    .join("");

  wrap.querySelectorAll("[data-ep-act]").forEach((btn) => {
    btn.onclick = async () => {
      const ep = state.endpoints.find((x) => x.id === btn.dataset.id);
      if (!ep) return;
      if (btn.dataset.epAct === "edit") openEndpointEditor(ep);
      if (btn.dataset.epAct === "del") {
        await api("/api/v1/endpoints?id=" + encodeURIComponent(ep.id), { method: "DELETE" });
        toast("已删除线路");
        loadEndpoints();
      }
      if (btn.dataset.epAct === "test") {
        const slot = $("#test-slot-" + ep.id);
        slot.innerHTML = '<div class="ep-test-banner">正在执行 AES-256 加密上传 → 回读解密 → SHA-256 校验...</div>';
        try {
          const r = await api("/api/v1/endpoints/test", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(ep),
          });
          if (r.ok) {
            slot.innerHTML = '<div class="ep-test-banner ok tabular">验证通过 · 上传 ' + r.upload_ms + "ms · 回读 " + r.download_ms + "ms · SHA-256 校验一致</div>";
          } else {
            slot.innerHTML = '<div class="ep-test-banner err">验证失败: ' + escHtml(r.error) + "</div>";
          }
        } catch (e) {
          slot.innerHTML = '<div class="ep-test-banner err">测试异常: ' + escHtml(e.message) + "</div>";
        }
      }
    };
  });
}

function openEndpointEditor(ep = null, isNew = false) {
  const ed = $("#endpointEditor");
  ed.style.display = "block";
  $("#epEditorTitle").textContent = isNew ? "新建自定义线路" : "编辑线路 · " + (ep?.name || "");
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
  ed.scrollIntoView({ behavior: "smooth" });
}

function toggleEpMode() {
  const isJs = $("#epType").value === "js";
  $("#epHttpFields").style.display = isJs ? "none" : "block";
  $("#epJsFields").style.display = isJs ? "block" : "none";
}

function readEndpointForm() {
  let headers = {};
  const rawHdr = $("#epHeaders").value.trim();
  if (rawHdr) {
    headers = JSON.parse(rawHdr);
  }
  return {
    id: $("#epId").value.trim(),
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
    $("#davBadge").textContent = st.webdav_enabled ? "已开启" : "已关闭";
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
  $("#btnNewFolder").onclick = async () => {
    const name = prompt("输入新文件夹路径（如 /影音 或 /文档/项目）");
    if (!name) return;
    await api("/api/v1/folders", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ folder: name }) });
    toast("已创建文件夹");
    loadFiles();
  };

  $("#checkAll").onchange = (e) => {
    state.selectedIds.clear();
    if (e.target.checked) state.files.forEach((f) => state.selectedIds.add(f.id));
    renderFileTable();
  };

  $("#btnBatchMove").onclick = async () => {
    const target = $("#batchTargetFolder").value;
    await api("/api/v1/batch-move", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ file_ids: Array.from(state.selectedIds), target }),
    });
    state.selectedIds.clear();
    toast("批量移动成功");
    loadFiles();
  };

  $("#btnBatchDelete").onclick = async () => {
    await api("/api/v1/files", {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ids: Array.from(state.selectedIds) }),
    });
    state.selectedIds.clear();
    toast("已删除所选文件");
    loadFiles();
  };

  $("#btnBatchExport").onclick = () => {
    const ids = Array.from(state.selectedIds).join(",");
    window.location.href = "/api/v1/mixlist/export?ids=" + encodeURIComponent(ids);
  };
  $("#btnExportAllMixList").onclick = () => (window.location.href = "/api/v1/mixlist/export");
  $("#btnImportMixList").onclick = () => $("#mixListImportInput").click();
  $("#mixListImportInput").onchange = async (e) => {
    const f = e.target.files[0];
    if (!f) return;
    const text = await f.text();
    const res = await api("/api/v1/mixlist/import", { method: "POST", body: text });
    toast("已导入 " + res.imported + " 个分享记录");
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
      $("#srMeta").textContent = "伪装头 " + res.info.h + "B · Referer: " + (res.info.r || "无");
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
      body: JSON.stringify({ code: state.parsedShare.long_code, folder: "/" }),
    });
    toast("已收藏到文件库");
  };
  $("#btnShareDownload").onclick = async () => {
    if (!state.parsedShare) return;
    toast("开始下载...");
    const res = await api("/api/v1/download/disk", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: state.parsedShare.long_code }),
    });
    toast("已保存到: " + res.path);
  };

  // Endpoints
  $("#epType").onchange = toggleEpMode;
  $("#btnNewEndpoint").onclick = () => openEndpointEditor(null, true);
  $("#btnCloseEpEditor").onclick = () => ($("#endpointEditor").style.display = "none");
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
      toast("线路已保存");
      $("#endpointEditor").style.display = "none";
      loadEndpoints();
    } catch (e) {
      toast("保存失败: " + e.message, true);
    }
  };
  $("#btnTestEditorEndpoint").onclick = async () => {
    const out = $("#epEditorTestOut");
    out.style.display = "block";
    out.innerHTML = '<div class="ep-test-banner">正在执行端到端加密回环验证...</div>';
    try {
      const cfg = readEndpointForm();
      const r = await api("/api/v1/endpoints/test", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cfg) });
      out.innerHTML = r.ok
        ? '<div class="ep-test-banner ok tabular">验证通过 · 上传 ' + r.upload_ms + "ms · 回读 " + r.download_ms + "ms · SHA-256 一致</div>"
        : '<div class="ep-test-banner err">验证失败: ' + escHtml(r.error) + "</div>";
    } catch (e) {
      out.innerHTML = '<div class="ep-test-banner err">配置错误: ' + escHtml(e.message) + "</div>";
    }
  };

  // WebDAV & Backup
  $("#btnCopyDavUrl").onclick = () => copyText($("#davUrlBox").textContent, "已复制 WebDAV 地址");
  $("#btnSaveDav").onclick = async () => {
    const st = { ...state.settings, webdav_enabled: $("#davEnabled").checked, webdav_user: $("#davUser").value.trim(), webdav_pass: $("#davPass").value };
    await api("/api/v1/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(st) });
    toast("WebDAV 配置已更新");
    loadSettings();
  };
  $("#btnExportBackup").onclick = () => {
    const pass = $("#backupPass").value.trim();
    if (!pass) return toast("请输入备份加密密码", true);
    window.location.href = "/api/v1/backup/export?pass=" + encodeURIComponent(pass);
  };
  $("#btnImportBackup").onclick = () => {
    if (!$("#backupPass").value.trim()) return toast("请先输入备份解密密码", true);
    $("#backupImportInput").click();
  };
  $("#backupImportInput").onchange = async (e) => {
    const f = e.target.files[0];
    if (!f) return;
    try {
      const buf = await f.arrayBuffer();
      const res = await api("/api/v1/backup/import?pass=" + encodeURIComponent($("#backupPass").value.trim()), { method: "POST", body: buf });
      toast("恢复成功，新增 " + res.imported + " 条文件记录");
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
    toast("设置已保存");
    loadSettings();
  };

  // Preview drawer
  $("#btnClosePreview").onclick = () => {
    $("#previewDrawer").classList.remove("open");
    $("#previewStage").innerHTML = "";
  };
  $("#previewDrawer").onclick = (e) => {
    if (e.target.id === "previewDrawer") {
      $("#previewDrawer").classList.remove("open");
      $("#previewStage").innerHTML = "";
    }
  };
  $("#btnPreviewCopyLong").onclick = () => state.previewItem && copyText(state.previewItem.longCode, "已复制长分享码");
  $("#btnPreviewCopyShort").onclick = () => state.previewItem && copyText(state.previewItem.shortCode || state.previewItem.longCode, "已复制短分享码");
  $("#btnPreviewDownload").onclick = async () => {
    if (!state.previewItem) return;
    toast("开始下载...");
    const res = await api("/api/v1/download/disk", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: state.previewItem.longCode }),
    });
    toast("已保存到: " + res.path);
  };

  loadSettings();
  loadFiles();
  loadEndpoints();
  const h = (location.hash || "").replace(/^#/, "");
  if (h && VIEW_TITLES[h]) switchView(h);
}

init();
