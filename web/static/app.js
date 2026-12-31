"use strict";
// Vanilla JS UI. All dynamic text is set via textContent (no innerHTML) to avoid XSS.
const $ = (s) => document.querySelector(s);
const state = { data: {}, nodeNames: [], pending: {} };

function h(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v);
  }
  for (const c of kids.flat()) if (c != null) e.append(c.nodeType ? c : String(c));
  return e;
}
const JA = { Draining: "ドレイン中…", DrainFailed: "ドレイン失敗", Resuming: "再開中…", Running: "実行中", Off: "停止", Paused: "一時停止", Saved: "保存済み", Starting: "起動中…", Stopping: "停止中…", Restarting: "再起動中…",

  Pausing: "一時停止中…", Migrating: "移行中…", Deleting: "削除中…", Up: "稼働", Down: "停止", Online: "オンライン", Offline: "オフライン",

  Unreachable: "到達不可", Healthy: "正常", Degraded: "低下", enabled: "有効", disabled: "無効" };

const nodeState = (n) => (n.state === "Paused" && n.drainStatus === "InProgress") ? "Draining" : (n.state === "Paused" && n.drainStatus === "Failed") ? "DrainFailed" : n.state;
const st = (s) => h("span", { class: "st " + s }, JA[s] || s);
const bar = (pct) => h("div", { class: "bar" }, h("i", { style: `width:${Math.min(100, Math.max(0, pct))}%` }));

function toast(msg, err) {
  const t = h("div", { class: err ? "err" : "ok" }, h("span", { class: "msg" }, msg),
    h("button", { class: "x", title: "閉じる", onclick: () => t.remove() }, "×"));
  $("#toast").append(t);
  if (!err) setTimeout(() => t.remove(), 8000);
}

async function api(method, url, body) {
  const r = await fetch(url, {
    method,
    headers: body ? { "Content-Type": "application/json", "X-Hvcm-Request": "1" } : { "X-Hvcm-Request": "1" },
    body: body ? JSON.stringify(body) : undefined,
  });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || j.status || r.statusText);
  return j;
}

// Turns raw PowerShell errors into a short message with a hint where the cause is known.
function friendlyErr(m) {
  m = String(m || "");
  const hints = [
    [/Access is denied|Access Denied|アクセスが拒否/i, "アクセスが拒否されました。実行ユーザーの権限(クラスター管理者・Hyper-V 管理者)と二段階認証(CredSSP/Kerberos 委任)を確認してください"],
    [/does not have sufficient eligible resources|Not Supported Extended information/i, "ストレージ プールの空き容量が足りません。サイズを小さくするか「可変 (シン)」を選んでください"],
    [/The file exists|0x80070050/i, "同名のファイルが既に存在します"],
    [/DynamicAllocationBlocked/i, "動的 IP が使えないため固定 IP を自動割り当てします。再度お試しください"],
    [/WinRM|cannot connect to the remote|RPC server is unavailable/i, "リモート接続に失敗しました。ノード/管理ホストの状態と名前解決を確認してください"],
  ];
  for (const [re, t] of hints) if (re.test(m)) return t;
  const cut = m.search(/\s+At line:|\s+\+ CategoryInfo/);
  m = (cut > 0 ? m.slice(0, cut) : m).replace(/^powershell: exit status \d+:\s*/, "").trim();
  return m.length > 600 ? m.slice(0, 600) + "…" : m;
}

// Re-reads everything after a change; the delayed repeats catch state that settles a few seconds later
// (a new VM registering with the cluster, a volume appearing as CSV).
function afterOp() {
  const go = () => { api("POST", "/api/refresh").catch(() => {}); if (typeof loadPerf === "function") loadPerf(); };
  go();
  setTimeout(go, 3000);
  setTimeout(go, 10000);
}

// Runs a mutating call, follows the async job until it finishes.
async function op(method, url, body, label) {
  try {
    const { jobId } = await api(method, url, body);
    toast(label + " 実行中…");
    for (;;) {
      const j = await api("GET", "/api/jobs/" + jobId);
      if (j.status === "done") { toast(label + " 完了"); afterOp(); return true; }
      if (j.status === "failed") { toast(label + " できませんでした: " + friendlyErr(j.error), true); afterOp(); return false; }
      await new Promise((r) => setTimeout(r, 300));
    }
  } catch (e) { toast(label + " できませんでした: " + friendlyErr(e.message), true); return false; }
}

// Optimistic VM operation: show the transitional state at once, then the expected one; the next refresh reconciles.
state.busy = {};
const vmShow = () => renderers.vms(state.data.vms || []);
async function vmop(vm, busy, expected, method, url, body, label) {
  state.busy[vm.id] = busy;
  vmShow();
  const ok = await op(method, url, body, label);
  delete state.busy[vm.id];
  if (ok && expected) vm.state = expected;
  vmShow();
  api("POST", "/api/refresh").catch(() => {});
  return ok;
}

function table(cols, rows, rowFn) {
  if (!rows || !rows.length) return h("div", { class: "empty" }, "項目がありません");
  return h("table", {}, h("thead", {}, h("tr", {}, cols.map((c) => typeof c === "string" ? h("th", {}, c) : h("th", { class: "sortable", title: "クリックで並べ替え", onclick: c.onSort }, c.label + (c.mark || ""))))),
    h("tbody", {}, rows.map(rowFn)));
}

const renderers = {};

// In-page replacement for confirm(): shown in the middle of the page instead of the browser's top bar.
function ask(message, opts) {
  opts = opts || {};
  return new Promise((resolve) => {
    let result = false;
    const dlg = h("dialog", { class: "askdlg" },
      h("div", { class: "askmsg" }, message),
      h("div", { class: "row" },
        h("button", { type: "button", onclick: () => dlg.close() }, opts.cancel || "キャンセル"),
        h("button", { type: "button", class: opts.danger === false ? "" : "danger", onclick: () => { result = true; dlg.close(); } }, opts.ok || "削除")));
    dlg.addEventListener("close", () => { dlg.remove(); resolve(result); });
    document.body.append(dlg);
    dlg.showModal();
  });
}

async function deleteVM(vm) {
  if (!(await ask(`${vm.node} 上の仮想マシン "${vm.name}" を削除しますか?\n電源を切り、クラスターから削除されます。`, { ok: "削除する" }))) return;
  const files = await ask(`VM のディスクファイル (VHDX) とフォルダーも削除しますか?\n「ファイルも削除」は元に戻せません。`, { ok: "ファイルも削除", cancel: "ファイルは残す" });
  vmop(vm, "Deleting", null, "DELETE", `/api/vms/${encodeURIComponent(vm.id)}${files ? "?deleteFiles=1" : ""}`, null, `VM 削除: ${vm.name}`)
    .then((ok) => { if (ok) { state.data.vms = (state.data.vms || []).filter((v) => v.id !== vm.id); vmShow(); } });
}

function console_(vm) {
  api("POST", `/api/vms/${encodeURIComponent(vm.id)}/console`).then(() => toast("コンソールを開きました: " + vm.name)).catch((e) => toast("コンソール失敗: " + e.message, true));
}

function quickMigrateSelect(vm) {
  const sel = h("select", { onchange: () => {
    if (sel.value) { const dest = sel.value; vmop(vm, "Migrating", null, "POST", `/api/vms/${encodeURIComponent(vm.id)}/migrate`, { destination: dest, type: "quick" }, `クイックマイグレーション: ${vm.name} → ${dest}`); }
    sel.value = "";
  } }, h("option", { value: "" }, "クイックマイグレーション…"),
    state.nodeNames.filter((n) => n !== vm.node).map((n) => h("option", { value: n }, n)));
  return sel;
}


function migrateSelect(vm) {
  const sel = h("select", { onchange: () => {
    if (sel.value) { const dest = sel.value; vmop(vm, "Migrating", null, "POST", `/api/vms/${encodeURIComponent(vm.id)}/migrate`, { destination: dest }, `ライブマイグレーション: ${vm.name} → ${dest}`); }
    sel.value = "";
  } }, h("option", { value: "" }, "ライブマイグレーション…"),
    state.nodeNames.filter((n) => n !== vm.node).map((n) => h("option", { value: n }, n)));
  return sel;
}

const refresh = () => api("POST", "/api/refresh").then(() => { toast("更新しています…"); if (typeof loadPerf === "function") loadPerf(); }).catch((e) => toast(e.message, true));

// ISO files of all cluster shared volumes. The volumes are shared, so one list serves every node.
// The previous result is shown at once while a new search runs.
let isoCache = null, isoLoading = null;
function loadISOs(node) {
  if (!isoLoading) isoLoading = api("GET", "/api/isos")
    .then((r) => (isoCache = r.isos.map((i) => ({ name: i.path, sizeMB: i.sizeMB })))).finally(() => { isoLoading = null; });
  return isoLoading;
}

// Server-side file browser: lists folders and ISO files under C:\ClusterStorage on the node.
function pickFile(node, onPick) {
  if (!node) { toast("先にノードを選択してください", true); return; }
  if (!isoCache && imgState.isoLib) isoCache = imgState.isoLib.isos.map((i) => ({ name: i.path, sizeMB: i.sizeMB }));
  const list = h("div", { class: "filelist" }, "読み込み中…");
  const pathEl = h("div", { class: "filepath" });
  const filter = h("input", { type: "text", placeholder: "名前で絞り込み" });
  const size = (e) => h("span", { class: "fsize" }, ` ${(e.sizeMB / 1024).toFixed(1)} GB`);
  const pick = (full) => { onPick(full); dlg.close(); };
  let folders = false;
  // all ISO files in one list; folder browsing stays available
  const showAll = () => {
    folders = false;
    filter.hidden = false;
    const word = filter.value.trim().toLowerCase();
    pathEl.textContent = "イメージ管理で指定したフォルダーの ISO" + (isoLoading ? "（最新の一覧を確認中…）" : "");
    if (!isoCache) { list.replaceChildren(h("div", { class: "empty" }, "ISO を検索中…")); return; }
    const rows = isoCache.filter((e) => e.name.toLowerCase().includes(word)).map((e) =>
      h("div", { class: "fitem file", title: e.name, onclick: () => pick(e.name) }, "💿 " + e.name.split("\\").pop(), size(e),
        h("div", { class: "fsize" }, e.name.replace("C:\\ClusterStorage\\", ""))));
    list.replaceChildren(...(rows.length ? rows : [h("div", { class: "empty" }, "ISO ファイルがありません。「イメージ管理」でフォルダーを指定するか、「フォルダーから選ぶ」を使ってください")]));
  };
  const search = () => {
    const done = loadISOs(node);
    showAll();
    done.then(() => { if (!folders && dlg.isConnected) showAll(); })
      .catch((e) => { if (!folders && dlg.isConnected) { pathEl.textContent = "検索できませんでした: " + friendlyErr(e.message); if (!isoCache) list.replaceChildren(); } });
  };
  filter.addEventListener("input", showAll);
  filter.addEventListener("keydown", (e) => { if (e.key === "Enter") e.preventDefault(); });
  const dlg = h("dialog", {}, h("form", { method: "dialog", class: "cfg" }, h("h3", {}, "ISO ファイルの選択"), pathEl, filter, list,
    h("div", { class: "row" }, h("button", { type: "button", onclick: search }, "再検索"),
      h("button", { type: "button", onclick: () => browse() }, "フォルダーから選ぶ"), h("button", { type: "submit" }, "閉じる"))));
  dlg.addEventListener("close", () => dlg.remove());
  const browse = () => {
    folders = true;
    filter.hidden = true;
    treeBrowser(list, pathEl, { ext: /\.iso$/i, empty: "フォルダーまたは ISO ファイルがありません",
      row: (e, full, open) => e.dir ? h("div", { class: "fitem dir", onclick: () => open(full) }, "📁 " + e.name)
        : h("div", { class: "fitem file", onclick: () => pick(full) }, "💿 " + e.name, size(e)) });
  };
  document.body.append(dlg);
  dlg.showModal();
  search();
}

// Browsers fill saved passwords into password fields and offer to keep what is typed there.
// A masked text field gets neither.
function noAutofill(el) {
  if (window.CSS && CSS.supports("-webkit-text-security", "disc")) { el.type = "text"; el.classList.add("secret"); el.setAttribute("autocomplete", "off"); }
  else el.setAttribute("autocomplete", "new-password");
  el.setAttribute("spellcheck", "false");
  el.setAttribute("autocapitalize", "off");
  el.value = "";
}
document.querySelectorAll('input[type="password"]').forEach(noAutofill);
document.querySelectorAll('input[name="remoteUser"], input[name="ncUser"]').forEach((el) => el.setAttribute("autocomplete", "off"));

// Explorer-like picker of a virtual hard disk file on the cluster shared volumes.
function pickDisk(start, onPick) {
  const list = h("div", { class: "filelist" }), pathEl = h("div", { class: "filepath" });
  let browser;
  const dlg = h("dialog", {}, h("form", { method: "dialog", class: "cfg" }, h("h3", {}, "ディスク ファイルの選択"), pathEl, list,
    h("div", { class: "row" }, h("button", { type: "button", onclick: () => browser.refresh() }, "↻ 再読み込み"), h("button", { type: "button", onclick: () => dlg.close() }, "閉じる"))));
  browser = treeBrowser(list, pathEl, { start, ext: /\.vhdx?$/i, empty: "フォルダーまたは VHD / VHDX ファイルがありません",
    row: (e, full, open) => e.dir ? h("div", { class: "fitem dir", onclick: () => open(full) }, "📁 " + e.name)
      : h("div", { class: "fitem file", onclick: () => { onPick(full); dlg.close(); } }, "💽 " + e.name, h("span", { class: "fsize" }, ` ${gb(e.sizeMB)}`)) });
  dlg.addEventListener("close", () => dlg.remove());
  document.body.append(dlg);
  dlg.showModal();
}
function formDialog(title, fields, onSubmit, okLabel, waitForResult) {
  const form = h("form", { method: "dialog", class: "cfg" + (fields.some((f) => f.section) ? " two" : "") }, h("h3", {}, title));
  const inputs = {};
  for (const f of fields) {
    let el;
    if (f.type === "select") el = h("select", {}, (f.options || []).map((o) => typeof o === "string" ? h("option", { value: o }, o) : h("option", { value: o.value }, o.label)));
    else if (f.type === "multiselect") el = h("select", { multiple: "multiple", size: "4" }, (f.options || []).map((o) => h("option", { value: o.value }, o.label)));
    else if (f.type === "textarea") el = h("textarea", { rows: "3" });
    else if (f.type === "radio") {
      el = h("div", { class: "radios" }, f.options.map((o) => h("label", {}, h("input", { type: "radio", name: f.key, value: o.value }), o.label)));
      Object.defineProperty(el, "value", { get: () => (el.querySelector("input:checked") || {}).value || "", set: (v) => el.querySelectorAll("input").forEach((i) => { i.checked = i.value === v; }) });
    }
    else el = h("input", { type: f.type || "text", placeholder: f.placeholder || "" });
    if (f.type === "password") noAutofill(el);
    if (f.type === "checkbox") el.checked = !!f.value;
    else if (f.value != null) el.value = f.value;
    if (f.required) el.required = true;
    if (f.readonly) el.disabled = true;
    if (f.min != null) el.min = f.min;
    if (f.max != null) el.max = f.max;
    inputs[f.key] = el;
    if (f.section) form.append(h("h4", { class: "fsec" }, f.section));
    form.append(h(f.type === "radio" ? "div" : "label", { class: (f.wide ? "wide " : "") + (f.type === "checkbox" ? "chk" : "") }, f.label + (f.required ? " *" : ""),
      f.browse ? h("div", { class: "browserow" }, el, h("button", { type: "button", class: "browse", onclick: () => { const node = inputs.node && inputs.node.value, set = (p) => { el.value = p; }; if (f.browse === "disk") pickDisk(inputs.path && inputs.path.value, set); else pickFile(node, set); } }, "参照…")) : el));
  }
  if (fields.some((f) => f.browse) && inputs.node && inputs.node.value) loadISOs(inputs.node.value).catch(() => {});
  for (const f of fields) if (f.onchangeOf) inputs[f.onchangeOf].addEventListener("change", () => f.onParent(inputs[f.key], inputs[f.onchangeOf]));
  for (const f of fields) if (f.onchangeOf) f.onParent(inputs[f.key], inputs[f.onchangeOf]);
  const dlg = h("dialog", {}, form);
  const ok = h("button", { type: "submit", value: "ok" }, okLabel || "作成");
  const errorLine = h("div", { class: "formerr", role: "alert" });
  form.append(errorLine, h("div", { class: "row" }, h("button", { type: "button", onclick: () => dlg.close() }, "キャンセル"), ok));
  form.addEventListener("submit", (e) => {
    const v = {};
    for (const f of fields) {
      const el = inputs[f.key];
      v[f.key] = f.type === "checkbox" ? el.checked : f.type === "multiselect" ? [...el.selectedOptions].map((o) => o.value) : f.type === "number" ? (el.value === "" ? null : Number(el.value)) : f.type === "textarea" ? el.value : el.value.trim();
    }
    const fail = (err) => { errorLine.textContent = "⚠ " + err.message; errorLine.scrollIntoView({ block: "nearest" }); };
    // A thrown error keeps the dialog open. With waitForResult it also stays open until the promise succeeds.
    try {
      const result = onSubmit(v);
      if (waitForResult && result) {
        e.preventDefault();
        ok.disabled = true;
        errorLine.textContent = "";
        result.then(() => dlg.close(), (err) => { ok.disabled = false; fail(err); });
      }
    } catch (err) { e.preventDefault(); fail(err); }
  });
  dlg.addEventListener("close", () => dlg.remove());
  document.body.append(dlg);
  dlg.showModal();
  return inputs;
}

const need = (c, m) => { if (!c) throw new Error(m); };
function newVM(preset) {
  const hasNets = () => (state.data["sdn/virtualnetworks"] || []).length || (state.data["sdn/logicalnetworks"] || []).length;
  const nets = sdnOn ? netOptions(hasNets() ? "" : "SDN ネットワークを読み込み中…") : [{ value: "", label: "(なし)" }];
  const switches = [{ value: "", label: "(ノードの最初のスイッチ)" }, ...[...new Set((state.data.vswitches || []).map((s) => s.name))].map((n) => ({ value: n, label: n }))];
  const isInfra = (c) => /infrastructure/i.test(c.path || c.name || "");
  const userCsvs = (state.data.csvs || []).filter((c) => !isInfra(c));
  const csvOpts = userCsvs.length
    ? userCsvs.map((c) => ({ value: c.path, label: `${c.path} (所有: ${c.owner}, 空き ${c.freeGB} GB)` }))
    : [{ value: "", label: "(自動: Infrastructure 以外の最初の CSV)" }];
  const defaultCsv = (node) => {
    const i = state.nodeNames.indexOf(node);
    const c = userCsvs.find((x) => new RegExp("UserStorage_" + (i + 1) + "$", "i").test(x.path)) || userCsvs.find((x) => x.owner === node) || userCsvs[0];
    return c ? c.path : "";
  };
  const inputs = formDialog("仮想マシンの作成", [
    { section: "🖥 基本", key: "name", label: "名前", required: true },
    { key: "node", label: "ノード", type: "select", options: state.nodeNames },
    { key: "cpuCount", label: "vCPU", type: "number", min: 1, max: 64, value: 2, required: true },
    { key: "memoryMB", label: "メモリ (MB)", type: "number", min: 256, value: 4096, required: true },
    { section: "🌐 ネットワーク", key: "net", label: "ネットワーク (SDN / VLAN)", type: "select", options: nets, wide: true },
    { key: "nvName", label: "新しい仮想ネットワーク名", placeholder: "vnet1" },
    { key: "nvPrefix", label: "アドレス空間", placeholder: "192.168.0.0/16" },
    { key: "nvSubnet", label: "最初のサブネット名", value: "subnet1" },
    { key: "nvSubnetPrefix", label: "最初のサブネットのプレフィックス", placeholder: "192.168.1.0/24" },
    { key: "nvLn", label: "HNV プロバイダーネットワーク", type: "select", options: lnIDs(true) },
    { key: "switch", label: "仮想スイッチ", type: "select", options: switches, wide: true },
    { key: "vlanId", label: "VLAN ID (0 = タグなし)", type: "number", min: 0, max: 4094, value: 0 },
    { key: "ipAddress", label: "固定 IP (仮想ネットワークのみ・任意)" },
    { section: "💾 ストレージ", key: "path", label: "保存先ストレージ (CSV、Infrastructure は除外)", wide: true, type: "select", options: csvOpts, onchangeOf: "node", onParent: (el, node) => { el.value = defaultCsv(node.value); } },
    { key: "diskSource", label: "OS ディスク", type: "radio", wide: true, value: "new", options: [{ value: "new", label: "🆕 新規ディスクを作成" }, { value: "existing", label: "💽 既存のディスクを使う" }, { value: "image", label: "💿 イメージから作成" }] },
    { key: "diskGB", label: "ディスク (GB)", type: "number", min: 1, value: 60, required: true, wide: true },
    { key: "existingDisk", label: "既存のディスク (VHD / VHDX ファイル)", wide: true, placeholder: "C:\\ClusterStorage\\UserStorage_1\\vm\\disk.vhdx", browse: "disk" },
    { key: "imageDisk", label: "イメージ (VM のフォルダーにコピーして使用)", type: "select", options: [], wide: true },
    { key: "iso", label: "ISO ファイル (任意)", wide: true, placeholder: "C:\\ClusterStorage\\UserStorage_1\\iso\\os.iso", browse: true },
    { section: "⚙ オプション", key: "start", label: "作成後に起動する", type: "checkbox", value: true, wide: true },
  ], (v) => {
    need(v.name && v.node, "名前とノードは必須です");
    if (v.diskSource !== "new") {
      v.diskPath = v.diskSource === "image" ? v.imageDisk : v.existingDisk;
      need(v.diskPath, v.diskSource === "image" ? "イメージを選択してください" : "「参照…」で VHD / VHDX ファイルを選択してください");
      v.diskGB = 0;
    }
    delete v.existingDisk; delete v.imageDisk;
    v.vlanId = v.vlanId || 0;
    const [kind, a, b] = (v.net || "").split("|");
    if (kind === "new") {
      need(v.nvName && v.nvPrefix && v.nvSubnet && v.nvSubnetPrefix, "新しい仮想ネットワークの名前・アドレス空間・サブネットは必須です");
      need(v.nvLn, "HNV プロバイダーネットワークを選択してください");
      const vn = { id: v.nvName, addressSpace: { addressPrefixes: [v.nvPrefix] }, logicalNetwork: { resourceRef: "/logicalNetworks/" + v.nvLn },
        subnets: [{ resourceId: v.nvSubnet, properties: { addressPrefix: v.nvSubnetPrefix } }] };
      v.vnet = v.nvName; v.vsubnet = v.nvSubnet; v.vlanId = 0;
      for (const k of ["net", "nvName", "nvPrefix", "nvSubnet", "nvSubnetPrefix", "nvLn"]) delete v[k];
      op("POST", "/api/sdn/virtualnetworks", vn, "仮想ネットワーク作成: " + vn.id).then((ok) => { if (ok) createVM(v); });
      return;
    }
    for (const k of ["nvName", "nvPrefix", "nvSubnet", "nvSubnetPrefix", "nvLn"]) delete v[k];
    if (kind === "vnet") { v.vnet = a; v.vsubnet = b; v.vlanId = 0; } else v.ipAddress = "";
    if (kind === "vlan") v.vlanId = Number(b) || 0;
    delete v.net;
    createVM(v);
  });
  if (preset && preset.image) { inputs.diskSource.value = "image"; inputs.imageDisk.dataset.want = preset.image; }
  if (preset && preset.iso) inputs.iso.value = preset.iso;
  diskChoices(inputs);
  if (!sdnOn) {
    for (const k of ["net", "nvName", "nvPrefix", "nvSubnet", "nvSubnetPrefix", "nvLn", "ipAddress"]) inputs[k].parentElement.hidden = true;
    return;
  }
  const sel = inputs.net;
  const nvKeys = ["nvName", "nvPrefix", "nvSubnet", "nvSubnetPrefix", "nvLn"];
  const toggleNew = () => nvKeys.forEach((k) => { inputs[k].parentElement.hidden = sel.value !== "new||"; });
  sel.addEventListener("change", toggleNew);
  toggleNew();
  const refill = (note) => {
    const cur = sel.value;
    sel.replaceChildren(...netOptions(note).map((o) => h("option", { value: o.value }, o.label)));
    sel.value = cur;
    const ln = inputs.nvLn, curLn = ln.value;
    ln.replaceChildren(...lnIDs(true).map((x) => h("option", { value: x }, x)));
    if (curLn) ln.value = curLn;
  };
  let ncErr = "";
  Promise.all(["virtualnetworks", "logicalnetworks"].map((k) => api("GET", "/api/sdn/" + k).then((d) => { state.data["sdn/" + k] = d; }, (e) => { ncErr = friendlyErr(e.message); })))
    .then(() => refill(ncErr ? "SDN ネットワークを取得できませんでした: " + ncErr : hasNets() ? "" : "Network Controller にネットワークがありません"));
}

// Shows the field that belongs to the chosen disk source and loads its list on first use.
function diskChoices(inputs) {
  const loaded = {};
  const fill = async (key, url, empty, toOptions, cached) => {
    if (loaded[key]) return;
    loaded[key] = true;
    const sel = inputs[key];
    const show = (list) => { const was = sel.value || sel.dataset.want; sel.replaceChildren(...list.map((o) => h("option", { value: o.value }, o.label))); if (list.some((o) => o.value === was)) sel.value = was; };
    const offer = (data) => { const opts = toOptions(data); show(opts.length ? [{ value: "", label: "(選択してください)" }, ...opts] : [{ value: "", label: empty }]); };
    if (cached) offer(cached); else show([{ value: "", label: "読み込み中…" }]);
    try {
      offer(await api("GET", url));
    } catch (e) { loaded[key] = false; show([{ value: "", label: "取得できませんでした: " + friendlyErr(e.message) }]); }
  };
  const toggle = () => {
    const src = inputs.diskSource.value;
    inputs.diskGB.parentElement.hidden = src !== "new";
    inputs.diskGB.required = src === "new";
    inputs.existingDisk.closest("label").hidden = src !== "existing";
    inputs.imageDisk.parentElement.hidden = src !== "image";
    if (src === "image") fill("imageDisk", "/api/images", "イメージがありません (停止中の VM の「イメージ化…」で作成します)", (l) => l.images.map((i) => ({ value: i.path, label: `${i.name} [${OS_LABEL[i.os]}] (${gb(i.sizeMB)}・${shortPath(i.folder)})` })), imgState.lib);
  };
  inputs.diskSource.addEventListener("change", toggle);
  toggle();
}
const gb = (mb) => (mb / 1024).toFixed(1) + " GB";
const userVolumes = () => (state.data.csvs || []).filter((c) => !/infrastructure/i.test(c.path || ""));

function imageVM(vm) {
  if (vm.state !== "Off") { toast(`${vm.name} をイメージ化するには、先にシャットダウンしてください`, true); return; }
  const folders = [{ value: "", label: "(この VM と同じボリュームの hvcm-images)" }];
  const inputs = formDialog(`仮想マシンのイメージ化: ${vm.name}`, [
    { key: "name", label: "イメージ名", required: true, value: vm.name + "-image", wide: true },
    { key: "folder", label: "保存先のイメージ管理フォルダー", type: "select", options: folders, wide: true },
    { key: "os", label: "OS", type: "select", options: [{ value: "windows", label: "Windows" }, { value: "linux", label: "Linux (ディスクのコピーのみ。一般化はゲスト内で済ませてください)" }], wide: true },
    { key: "sysprepped", label: "この VM は Sysprep 済み", type: "checkbox", wide: true },
    { key: "guestUser", label: "ゲスト OS のローカル管理者名 (Sysprep に使います)", value: "Administrator" },
    { key: "guestPassword", label: "パスワード (保存しません)", type: "password" },
  ], (v) => {
    need(v.name, "イメージ名を入力してください");
    need(v.sysprepped || (v.guestUser && v.guestPassword), "Sysprep を実行するため、ゲストの管理者名とパスワードを入力してください");
    const spec = { name: v.name, folder: v.folder, os: v.os, sysprepped: v.sysprepped };
    if (!v.sysprepped) Object.assign(spec, { guestUser: v.guestUser, guestPassword: v.guestPassword });
    volumeOp(v.name, v.sysprepped ? "イメージの保存中" : "Sysprep とイメージの保存中", `/api/vms/${encodeURIComponent(vm.id)}/image`, spec, `VM のイメージ化: ${vm.name} → ${v.name}`);
  }, "イメージ化する");
  const note = h("div", { class: "legend wide" }, "起動ディスクだけをイメージにします。複製したディスクをネットワークに接続しない一時 VM で起動し、Azure Arc エージェントをアンインストールして Sysprep を実行し、ディスク (VHD / VHDX は元の形式のまま) だけを保存します。この VM は変更しません。完了までこの VM は停止したままにしてください。");
  inputs.sysprepped.parentElement.after(note);
  const toggle = () => { inputs.guestUser.parentElement.hidden = inputs.guestPassword.parentElement.hidden = note.hidden = inputs.sysprepped.checked; };
  inputs.sysprepped.addEventListener("change", toggle);
  // Linux has no Sysprep here: the disk is only copied
  inputs.os.addEventListener("change", () => {
    const linux = inputs.os.value === "linux";
    inputs.sysprepped.checked = linux;
    inputs.sysprepped.parentElement.hidden = linux;
    toggle();
  });
  toggle();
  const offer = (l) => {
    const was = inputs.folder.value;
    inputs.folder.replaceChildren(inputs.folder.options[0], ...l.folders.map((f) => h("option", { value: f.path }, shortPath(f.path))));
    inputs.folder.value = was;
  };
  if (imgState.lib) offer(imgState.lib);
  api("GET", "/api/images").then(offer).catch((e) => toast("イメージ管理フォルダーを取得できませんでした: " + friendlyErr(e.message), true));
}

async function createVM(v) {
  const label = "VM 作成: " + v.name;
  const fail = (msg) => { const p = state.pending[v.name]; if (p) { p.failed = true; p.error = msg; } vmShow(); toast(label + " できませんでした: " + msg, true); };
  state.pending[v.name] = { name: v.name, node: v.node, cpuCount: v.cpuCount, memoryMB: v.memoryMB };
  vmShow();
  try {
    const { jobId } = await api("POST", "/api/vms", v);
    toast(label + " 実行中…");
    for (;;) {
      const j = await api("GET", "/api/jobs/" + jobId);
      if (j.status === "done") {
        state.pending[v.name] && (state.pending[v.name].done = true);
        // the placeholder row stays until the VM shows up in the list (see renderers.vms)
        afterOp();
        setTimeout(() => { delete state.pending[v.name]; vmShow(); }, 60000);
        toast(label + " 完了");
        return;
      }
      if (j.status === "failed") {
        const m = /STORAGE_EXISTS:\s*(.+)$/m.exec(j.error || "");
        if (m && !v.overwrite) {
          const dir = m[1].trim();
          if ((await ask(`ストレージフォルダーが既に存在します:\n${dir}\n\n削除して VM を作り直しますか?`, { ok: "削除して作り直す" })) &&
              (await ask(`最終確認\n\n"${dir}" とその中身がすべて完全に削除されます。\n元に戻せません。本当に削除しますか?`, { ok: "完全に削除する" }))) {
            return createVM({ ...v, overwrite: true });
          }
          delete state.pending[v.name]; vmShow();
          toast(label + ": キャンセルしました (フォルダーは残しています)", true);
          return;
        }
        fail(friendlyErr(j.error));
        return;
      }
      await new Promise((r) => setTimeout(r, 300));
    }
  } catch (e) { fail(friendlyErr(e.message)); }
}

function newVolume() {
  let warn = () => "";
  const inputs = formDialog("ボリュームの作成 (記憶域スペースダイレクト)", [
    { key: "name", label: "ボリューム名", required: true, placeholder: "UserStorage_3" },
    { key: "sizeGB", label: "サイズ (GB)", type: "number", min: 1, value: 100, required: true },
    { key: "resiliency", label: "回復性", type: "select", options: [{ value: "Mirror", label: "ミラー" }, { value: "Parity", label: "パリティ" }, { value: "Simple", label: "シンプル (冗長性なし)" }] },
    { key: "fileSystem", label: "ファイルシステム", type: "select", options: [{ value: "CSVFS_ReFS", label: "CSVFS_ReFS (推奨)" }, { value: "CSVFS_NTFS", label: "CSVFS_NTFS" }] },
    { key: "provisioning", label: "プロビジョニング", type: "select", options: [{ value: "thin", label: "可変 (シン: 使った分だけ消費。プールの空きより大きくも可)" }, { value: "fixed", label: "固定 (作成時に全容量を確保)" }], value: "thin" },
    { key: "owner", label: "所有ノード", type: "select", options: [{ value: "", label: "(自動)" }, ...state.nodeNames.map((n) => ({ value: n, label: n }))] },
    { key: "over", label: "プールの 70% を超える警告が出ても作成する", type: "checkbox", wide: true },
  ], (v) => {
    need(v.name && v.sizeGB, "名前とサイズは必須です");
    need(v.over || !warn(), warn());
    delete v.over;
    v.thin = v.provisioning === "thin"; delete v.provisioning;
    volumeOp(v.name, "作成中", "/api/volumes", v, "ボリューム作成: " + v.name);
  });
  warn = poolWarning(inputs, () => poolShare(Number(inputs.sizeGB.value) || 0, inputs.resiliency.value === "Simple" ? 1 : poolCopies()));
}

// The pool alerts above 70 %; a full pool stops updates and repairs.
const POOL_LIMIT = 70;
function poolShare(addGB, copies) {
  const p = (((state.data.topology || {}).storage || {}).pool) || {};
  return p.sizeGB ? Math.round(((p.allocGB || 0) + Math.max(0, addGB) * copies) / p.sizeGB * 100) : null;
}
function poolCopies() {
  const p = (((state.data.topology || {}).storage || {}).pool) || {};
  const m = /(\d)-way/.exec(p.resiliency || "");
  return m ? Number(m[1]) : (state.nodeNames.length >= 3 ? 3 : 2);
}
// Adds a live warning under the fields; returns the text to show when the limit is exceeded without consent.
function poolWarning(inputs, projected) {
  const form = inputs.sizeGB.closest("form"), box = h("div", { class: "formerr wide", role: "status" });
  form.querySelector(".formerr").before(box);
  const text = () => {
    const share = projected();
    if (share === null) return "記憶域プールの容量を取得できないため、70% を超えるか確認できません。";
    return share > POOL_LIMIT ? `⚠ 警告: このサイズを使い切るとプールの ${share}% になり、${POOL_LIMIT}% を超えます。更新ができなくなります。` : "";
  };
  const draw = () => { const share = projected(); box.textContent = text() || `このサイズを使い切った場合のプール使用率: ${share}% (上限の目安 ${POOL_LIMIT}%)`; };
  form.addEventListener("input", draw); form.addEventListener("change", draw); draw();
  return text;
}

// Keeps "削除中" etc. on screen until a volume operation has really finished.
const busyVols = {};
function drawBusy() {
  let bar = document.getElementById("volbusy");
  const items = Object.entries(busyVols);
  if (!items.length) { if (bar) bar.remove(); return; }
  if (!bar) { bar = h("div", { id: "volbusy", role: "status" }); document.body.append(bar); }
  bar.replaceChildren(...items.map(([name, b]) => h("div", {}, h("i", { class: "spin" }), `${b.label}: ${name} （経過 ${Math.round((Date.now() - b.start) / 1000)} 秒）`)));
}
async function volumeOp(name, label, url, body, title, gone) {
  if (busyVols[name]) { toast(`${name} は${busyVols[name].label}です`, true); return; }
  busyVols[name] = { label, start: Date.now() };
  const redraw = () => { drawBusy(); if (typeof drawSto === "function") try { drawSto(); } catch (e) {} };
  redraw();
  const timer = setInterval(drawBusy, 1000);
  try {
    if (await op("POST", url, body, title) && gone) {
      // the list is refreshed a little later; keep the message until the volume is gone
      const listed = () => (state.data.csvs || []).some((c) => c.path.split("\\").filter(Boolean).pop() === name);
      for (let i = 0; i < 60 && listed(); i++) await new Promise((r) => setTimeout(r, 500));
    }
  } finally { clearInterval(timer); delete busyVols[name]; redraw(); }
}

// Maintenance that keeps the data. name is "" for the pool.
const MAINTAIN = {
  optimize: { title: "空き領域の回収 (Optimize-Volume)", busy: "回収中", ok: "回収する", note: "削除したファイルの領域をプールへ返します (ReTrim とスラブ統合)。データは消えません。数分から数十分かかります。可変 (シン) のボリュームで効果があります。" },
  repair: { title: "仮想ディスクの修復 (Repair-VirtualDisk)", busy: "修復中", ok: "修復する", note: "正常でない仮想ディスクの冗長性を作り直します。データは消えません。容量やノードの状態によっては長時間かかります。" },
  thin: { title: "可変 (シン) に変換", busy: "変換中", ok: "変換する", note: "固定のボリュームを可変にして、使っていない領域をプールへ返せるようにします。反映のため所有ノードを一度移動して戻します。変換後に「空き領域の回収」を実行してください。固定へ戻す操作はこのツールにはありません。" },
  rebalance: { title: "プールの再配置 (Optimize-StoragePool)", busy: "再配置中", ok: "再配置する", note: "ディスクを追加・交換した後に、データを全ディスクへ均等に配置し直します。空き容量は増えません。長時間かかり、その間は性能が下がることがあります。" },
};
function maintain(action, csvName) {
  const m = MAINTAIN[action];
  let name = "";
  if (csvName) {
    const c = (state.data.csvs || []).find((x) => x.name === csvName);
    if (!c) return;
    name = c.path.split("\\").filter(Boolean).pop();
  }
  const target = name || "記憶域プール";
  formDialog(`${m.title}: ${target}`, [
    { key: "note", label: m.note, value: target, readonly: true, wide: true },
  ], () => { volumeOp(name || "記憶域プール", m.busy, "/api/storage/maintain", { action, name }, `${m.title}: ${target}`); }, m.ok);
}

function deleteVolume(csvName) {
  const c = (state.data.csvs || []).find((x) => x.name === csvName);
  if (!c) return;
  const name = c.path.split("\\").filter(Boolean).pop();
  formDialog(`ボリュームの削除: ${name}`, [
    { key: "info", label: "削除すると元に戻せません。このボリュームを Azure の「ストレージ パス」や VM イメージの保存先にしている場合は、先に Azure ポータルで削除してください", value: `使用 ${Math.round(c.sizeGB - c.freeGB)} GB / ${Math.round(c.sizeGB)} GB ・ ${c.path}`, readonly: true, wide: true },
    { key: "confirm", label: `確認のためボリューム名「${name}」を入力してください`, required: true, wide: true },
    { key: "deleteData", label: "ファイルが残っていても、中身ごと削除する", type: "checkbox", wide: true },
  ], (v) => {
    need(v.confirm === name, "ボリューム名が一致しません");
    volumeOp(name, "削除中", "/api/volumes/delete", { name, confirm: v.confirm, deleteData: v.deleteData }, "ボリューム削除: " + name, true);
  }, "削除する");
}

// Volumes can only be grown (ReFS has no shrink).
function resizeVolume(csvName) {
  const c = (state.data.csvs || []).find((x) => x.name === csvName);
  if (!c) return;
  const name = c.path.split("\\").filter(Boolean).pop();
  const v = (((state.data.topology || {}).storage || {}).volumes || []).find((x) => x.name === name);
  const now = Math.round(c.sizeGB);
  const pool = v ? `${v.thin ? "可変 (シン)" : "固定"}・プールの消費 ${v.usedGB} GB` : "プールの消費量は取得中";
  let warn = () => "";
  const inputs = formDialog(`ボリュームの容量を変更: ${name}`, [
    { key: "current", label: "今のサイズと状態", value: `${now} GB (使用 ${Math.round(c.sizeGB - c.freeGB)} GB・${pool})`, readonly: true, wide: true },
    { key: "sizeGB", label: "新しいサイズ (GB)。今より大きい値だけ指定できます", type: "number", min: 1, value: now, required: true, wide: true },
    { key: "ok", label: "拡張は元に戻せない (縮小できない) ことを理解しました", type: "checkbox", wide: true },
    { key: "over", label: "プールの 70% を超える警告が出ても実行する", type: "checkbox", wide: true },
  ], (f) => {
    need(f.sizeGB > 0, "新しいサイズを入力してください");
    need(f.sizeGB >= now, `縮小はできません (ReFS の制限)。小さくするには、データを退避してボリュームを作り直します。` + (v && v.thin ? `このボリュームはシンのため、プールの消費は ${v.usedGB} GB で、サイズの表示が大きくても空きは減っていません。` : ""));
    need(f.ok, "元に戻せないことの確認にチェックしてください");
    need(f.over || !warn(), warn());
    volumeOp(name, "拡張中", "/api/volumes/resize", { name, sizeGB: f.sizeGB }, "ボリューム拡張: " + name);
  }, "拡張する");
  // a fixed volume is already allocated; a thin one can still grow up to its size
  warn = poolWarning(inputs, () => { const size = Number(inputs.sizeGB.value) || 0; return poolShare(v && v.thin ? size * poolCopies() - v.usedGB : (size - now) * poolCopies(), 1); });
}

async function hostSettings(node) {
  let s;
  const waiting = setTimeout(() => toast("ホスト設定を取得中…"), 400);
  try { s = await api("GET", "/api/hosts/" + encodeURIComponent(node)); } catch (e) { toast("ホスト設定の取得に失敗: " + e.message, true); return; } finally { clearTimeout(waiting); }
  formDialog(`Hyper-V ホスト設定: ${node}`, [
    { key: "vmPath", label: "仮想マシンの既定の保存場所", value: s.vmPath, required: true },
    { key: "vhdPath", label: "仮想ハードディスクの既定の保存場所", value: s.vhdPath, required: true },
    { key: "enhancedSession", label: "拡張セッションモードを許可", type: "checkbox", value: s.enhancedSession },
    { key: "numaSpanning", label: "NUMA スパンを許可", type: "checkbox", value: s.numaSpanning },
    { key: "liveMigrationEnabled", label: "ライブマイグレーションを有効にする", type: "checkbox", value: s.liveMigrationEnabled },
    { key: "maxLiveMigrations", label: "同時ライブマイグレーション数", type: "number", min: 1, max: 32, value: s.maxLiveMigrations, required: true },
    { key: "maxStorageMigrations", label: "同時ストレージ移行数", type: "number", min: 1, max: 32, value: s.maxStorageMigrations, required: true },
    { key: "migrationAuth", label: "移行の認証方式", type: "select", options: ["Kerberos", "CredSSP"], value: s.migrationAuth },
    { key: "migrationPerformance", label: "移行のパフォーマンスオプション", type: "select", options: ["TCPIP", "Compression", "SMB"], value: s.migrationPerformance },
  ], (v) => { op("PUT", "/api/hosts/" + encodeURIComponent(node), { ...v, node }, "ホスト設定: " + node); }, "保存");
}

function cloneVM(vm) {
  if (vm.state !== "Off") { toast(`${vm.name} を複製するには、先にシャットダウンしてください`, true); return; }
  const switches = [{ value: "", label: "(複製元と同じ)" }, ...[...new Set((state.data.vswitches || []).filter((s) => s.node === vm.node).map((s) => s.name))].map((n) => ({ value: n, label: n }))];
  const csvs = [{ value: "", label: "(複製元と同じ CSV)" }, ...(state.data.csvs || []).filter((c) => !/infrastructure/i.test(c.path || "")).map((c) => ({ value: c.path, label: `${c.path} (空き ${c.freeGB} GB)` }))];
  const inputs = formDialog(`仮想マシンの複製: ${vm.name}`, [
    { key: "name", label: "新しい仮想マシン名", required: true, value: vm.name + "-copy", wide: true },
    { key: "net", label: "ネットワーク (SDN / VLAN)", type: "select", options: sdnOn ? netOptions("") : [{ value: "", label: "(なし)" }], wide: true },
    { key: "switch", label: "仮想スイッチ", type: "select", options: switches },
    { key: "vlanId", label: "VLAN ID (空欄 = 複製元と同じ、0 = タグなし)", type: "number", min: 0, max: 4094 },
    { key: "path", label: "保存先ストレージ (CSV)", type: "select", options: csvs, wide: true },
    { key: "sysprepped", label: "複製元は Sysprep 済み", type: "checkbox", wide: true },
    { key: "start", label: "複製後に起動する", type: "checkbox", value: true, wide: true },
    { key: "guestUser", label: "ゲスト OS のローカル管理者名 (Sysprep に使います)", value: "Administrator" },
    { key: "guestPassword", label: "パスワード (保存しません)", type: "password" },
  ], (v) => {
    need(v.name, "新しい仮想マシン名を入力してください");
    need(v.sysprepped || (v.guestUser && v.guestPassword), "Sysprep を実行するため、ゲストの管理者名とパスワードを入力してください");
    const [kind, a, b] = (v.net || "").split("|");
    need(kind !== "new", "新しい仮想ネットワークは、SDN タブで作成してから選んでください");
    const spec = { name: v.name, path: v.path, switch: v.switch, vlanId: v.vlanId == null ? -1 : v.vlanId, sysprepped: v.sysprepped, start: v.start };
    if (kind === "vnet") Object.assign(spec, { vnet: a, vsubnet: b, vlanId: 0 });
    if (kind === "vlan") spec.vlanId = Number(b) || 0;
    if (!v.sysprepped) Object.assign(spec, { guestUser: v.guestUser, guestPassword: v.guestPassword });
    volumeOp(v.name, v.sysprepped ? "複製中" : "複製と Sysprep の実行中", `/api/vms/${encodeURIComponent(vm.id)}/clone`, spec, `VM の複製: ${vm.name} → ${v.name}`);
  }, "複製する");
  if (!sdnOn) inputs.net.parentElement.hidden = true;
  const note = h("div", { class: "legend wide" }, "Sysprep 済みでない場合: 複製先を起動し、Azure Arc エージェントがあればアンインストールしてから Sysprep を実行して再起動します。完了するまで複製先はネットワークに接続しません。複製元は変更しません。");
  inputs.sysprepped.parentElement.after(note);
  const toggle = () => {
    const done = inputs.sysprepped.checked;
    inputs.guestUser.parentElement.hidden = inputs.guestPassword.parentElement.hidden = note.hidden = done;
    inputs.start.parentElement.hidden = !done;
  };
  inputs.sysprepped.addEventListener("change", toggle);
  toggle();
}

async function registerVMs() {
  let list;
  toast("クラスター未登録の VM を確認中…");
  try { list = await api("GET", "/api/vms/unclustered"); } catch (e) { toast("確認できませんでした: " + e.message, true); return; }
  if (!list.length) { toast("クラスター未登録の VM はありません"); return; }
  formDialog("クラスター未登録の仮想マシンを登録", list.map((v, i) => ({ key: "vm" + i, type: "checkbox", wide: true, readonly: !!v.problem, label: `${v.name} (${v.node}・${JA[v.state] || v.state})${v.problem ? " — 登録できません: " + v.problem : ""}` })), (f) => {
    const picked = list.filter((v, i) => !v.problem && f["vm" + i]);
    need(picked.length, "登録する仮想マシンを選んでください");
    for (const v of picked) op("POST", "/api/vms/register", { node: v.node, id: v.id }, "クラスター登録: " + v.name);
  }, "登録する");
}

async function newVSwitch() {
  const adapterOpts = async (node) => {
    try { return (await api("GET", `/api/hosts/${encodeURIComponent(node)}/adapters`)).map((a) => ({ value: a.name, label: `${a.name} (${a.description}${a.speedMbps ? ", " + a.speedMbps + " Mbps" : ""}, ${a.status}${a.inUse ? ", 使用中" : ""})` })); }
    catch (e) { toast("アダプターの取得に失敗: " + e.message, true); return []; }
  };
  formDialog("仮想スイッチの作成", [
    { key: "node", label: "ノード", type: "select", options: state.nodeNames },
    { key: "allNodes", label: "全ノードに同じスイッチを作成 (アダプター名は選択ノードのものを使用)", type: "checkbox" },
    { key: "name", label: "スイッチ名", required: true, placeholder: "ConvergedSwitch" },
    { key: "type", label: "種類", type: "select", options: [{ value: "External", label: "外部 (物理 NIC に接続)" }, { value: "Internal", label: "内部" }, { value: "Private", label: "プライベート" }] },
    { key: "adapters", label: "物理アダプター (外部のみ。複数選択すると SET チーム)", type: "multiselect", options: [], onchangeOf: "node",
      onParent: (el, node) => { el.replaceChildren(); adapterOpts(node.value).then((o) => o.forEach((x) => el.append(h("option", { value: x.value }, x.label)))); } },
    { key: "allowManagementOS", label: "管理 OS にこのネットワークアダプターの共有を許可", type: "checkbox", value: true },
  ], (v) => {
    need(v.name, "スイッチ名は必須です");
    if (v.type === "External") need(v.adapters.length, "外部スイッチには物理アダプターを選択してください");
    else v.adapters = [];
    op("POST", "/api/vswitches", v, "仮想スイッチ作成: " + v.name);
  });
}

async function deleteVSwitch(s) {
  if (!(await ask(`${s.node} の仮想スイッチ "${s.name}" を削除しますか?\n接続中の VM がある場合は失敗します。`))) return;
  if (!(await ask(`本当に削除しますか?\nスイッチを削除するとネットワーク接続が切れる場合があります。(2 回目の確認)`, { ok: "完全に削除する" }))) return;
  op("DELETE", `/api/vswitches/${encodeURIComponent(s.node)}/${encodeURIComponent(s.name)}`, null, `仮想スイッチ削除: ${s.name}`);
}

function apply(section, data) {
  state.data[section] = data;
  if (section.startsWith("sdn/")) renderSDN(section.slice(4), data);
  else if (renderers[section]) renderers[section](data);
}

function setConn(ok, txt) {
  const c = $("#conn");
  c.textContent = txt;
  c.className = "badge " + (ok ? "ok" : "bad");
}

// Cached data (from disk or before a reconnect) is shown at once and flagged until live data arrives.
function setStale(on) {
  const c = $("#stale");
  c.hidden = !on;
}

// Live updates over SSE; falls back to ETag polling if the stream fails.
let pollTimer = null, etag = null;
function startSSE() {
  const es = new EventSource("/api/events");
  es.onopen = () => { setConn(true, "ライブ"); stopPoll(); };
  es.addEventListener("update", (e) => {
    const ev = JSON.parse(e.data);
    if (ev.section === "_meta") { setStale(ev.data.stale); return; }
    apply(ev.section, ev.data);
  });
  es.onerror = () => { setConn(false, "ポーリング"); startPoll(); };
}
function stopPoll() { clearInterval(pollTimer); pollTimer = null; }
function startPoll() {
  if (pollTimer) return;
  const tick = async () => {
    try {
      const r = await fetch("/api/snapshot", { headers: etag ? { "If-None-Match": etag } : {} });
      if (r.status === 304) return;
      etag = r.headers.get("ETag");
      const s = await r.json();
      for (const [k, v] of Object.entries(s.data)) apply(k, v);
    } catch (e) { setConn(false, "オフライン"); }
  };
  tick();
  pollTimer = setInterval(tick, 3000);
}

function showTab(t) {
  if (t === "hosts" || t === "maint") t = "home"; // merged into the home page
  if (!window.hashForce && ((t === "sdn" && !sdnOn) || (t === "dns" && !dnsOn))) t = homeTabId();
  const inCluster = CLUSTER_PAGES.includes(t) || (uiMode === "tree" && ["storage", "network", "sdn", "oplog", "roles", "dns", "consistency", "images"].includes(t));
  document.body.dataset.page = inCluster ? "cluster" : t;
  document.querySelectorAll("#tabs button").forEach((b) => b.classList.toggle("active", b.dataset.tab === t));
  document.querySelectorAll("#tabs2 button").forEach((b) => b.classList.toggle("active", b.dataset.tab === (inCluster ? "cluster" : t)));
  document.querySelectorAll("#canvas > section").forEach((s) => (s.hidden = s.id !== "tab-" + t));
  if (t === "oplog") loadOpLog();
  if (t === "images" && typeof loadImages === "function") loadImages();
  curTab = t;
}
// 上のタブは全モード共通 (Vol2 のタブ)。「クラスター管理」だけ表示モードごとに中身が変わる。
const CLUSTER_PAGES = ["cluster", "scluster", "home", "csv", "vms"];
for (const id of ["#tabs", "#tabs2"]) $(id).addEventListener("click", (e) => {
  const t = e.target.closest("button")?.dataset.tab;
  if (t) showTab(t === "cluster" ? homeTabId() : t);
});

let curTab = "home";
let uiMode = "hier";
const homeTabId = () => ({ hier: "cluster", simple: "scluster", tree: "home" })[uiMode];
function addDisk(vm) {
  const userCsvs = (state.data.csvs || []).filter((c) => !/infrastructure/i.test(c.path || c.name || ""));
  const where = [{ value: "", label: "(VM の既存ディスクと同じ場所)" }, ...userCsvs.map((c) => ({ value: c.path, label: `${c.path} (空き ${c.freeGB} GB)` }))];
  const abs = /^([A-Za-z]:\\|\\\\)/;
  formDialog(`ディスクの追加: ${vm.name}`, [
    { key: "name", label: "ディスク名 (任意。空欄 = VM名_diskN)", placeholder: "data01" },
    { key: "sizeGB", label: "サイズ (GB)", type: "number", min: 1, value: 100, required: true },
    { key: "provisioning", label: "種類", type: "select", options: [{ value: "thin", label: "可変 (使った分だけ消費)" }, { value: "fixed", label: "固定 (作成時に全容量を確保)" }], value: "thin" },
    { key: "volume", label: "配置場所 (ボリューム)", type: "select", options: where },
    { key: "folder", label: "フォルダー (任意。ボリューム配下の相対パスまたは絶対パス)", placeholder: "例: " + vm.name + "\\Virtual Hard Disks" },
  ], (v) => {
    const folder = (v.folder || "").trim();
    if (folder && !abs.test(folder) && !v.volume) throw new Error("相対フォルダーを指定する場合はボリュームも選択してください");
    const path = abs.test(folder) ? folder : v.volume ? v.volume.replace(/\\+$/, "") + (folder ? "\\" + folder.replace(/^\\+/, "") : "") : "";
    const body = { sizeGB: Number(v.sizeGB), thin: v.provisioning === "thin", name: (v.name || "").trim(), path };
    vmop(vm, "Updating", null, "POST", `/api/vms/${encodeURIComponent(vm.id)}/disks`, body, `ディスク追加: ${vm.name} (${body.sizeGB} GB)`);
  }, "追加");
}
// SDN の有効/無効。無効なら SDN タブ・メニューを隠し、SDN 関連の API は呼ばない。
let sdnOn = false;
function applySDN(on) {
  sdnOn = !!on;
  document.body.dataset.sdn = sdnOn ? "1" : "0";
  if (!sdnOn && curTab === "sdn") showTab(homeTabId());
}
// DNS の有効/無効。無効なら DNS タブ・メニューを隠す。
let dnsOn = false;
let clusterName = "";
function setClusterName(n) {
  clusterName = (n || "").trim();
  document.querySelectorAll(".js-cname").forEach((e) => { e.textContent = clusterName || "(ローカルのクラスター)"; });
  const b = document.querySelector("#cbname"); if (b) b.textContent = "Hyper-V クラスター " + (clusterName || "(ローカル)");
}
function applyDNS(on) {
  dnsOn = !!on;
  document.body.dataset.dns = dnsOn ? "1" : "0";
  if (!dnsOn && curTab === "dns") showTab(homeTabId());
  if (typeof drawDNS === "function") drawDNS();
}
function initSettings() {
  const f = $("#cfg");
  const syncDNS = () => { $("#dns-row").hidden = !f.elements.dns.checked; };
  f.elements.dns.addEventListener("change", syncDNS);
  const syncNC = () => { for (const id of ["nc-row", "nc-cred", "nc-user-row", "nc-pass-row"]) $("#" + id).hidden = !f.elements.sdn.checked; };
  f.elements.sdn.addEventListener("change", syncNC);
  api("GET", "/api/config").then((c) => {
    for (const k of ["cluster", "remoteHost", "remoteUser", "ncUri", "ncUser"]) f.elements[k].value = c[k] || "";
    setClusterName(c.cluster);
    f.elements.sdn.checked = !!c.sdn;
    f.elements.dns.checked = !!c.dns;
    f.elements.dnsServer.value = c.dnsServer || "";
    syncNC(); syncDNS();
    applyDNS(c.dns);
    applySDN(c.sdn);
    f.elements.password.placeholder = c.hasPassword ? "(保存済み。変更しない場合は空欄)" : "";
    f.elements.ncPassword.placeholder = c.hasNcPassword ? "(保存済み。変更しない場合は空欄)" : "保存されません";
    if (c.configurable && !c.configured) {
      showTab("settings");
      $("#cfg-result").textContent = "最初に、管理するクラスターを指定してください。";
    }
    if (!c.configurable) { $("#cfg-result").textContent = "モックバックエンドでは設定は不要です。"; $("#cfg-save").disabled = true; }
  }).catch(() => {});
  $("#cfg-save").addEventListener("click", async () => {
    const out = $("#cfg-result");
    const body = Object.fromEntries(new FormData(f));
    body.sdn = f.elements.sdn.checked;
    body.dns = f.elements.dns.checked;
    if (body.dns && !(body.dnsServer || "").trim()) { out.textContent = "DNS を取得する場合は DNS サーバーを入力してください。"; return; }
    if (body.sdn && !(body.ncUri || "").trim()) { out.textContent = "SDN を管理する場合は Network Controller URI を入力してください。"; return; }
    out.textContent = "保存中…";
    try {
      await api("PUT", "/api/config", body);
      applySDN(body.sdn);
      applyDNS(body.dns);
      setClusterName(body.cluster);
      f.elements.password.value = "";
      f.elements.ncPassword.value = "";
      f.elements.ncPassword.placeholder = body.ncUser ? "(保存済み。変更しない場合は空欄)" : "保存されません";
      out.textContent = "接続テスト中…";
      const r = await api("POST", "/api/config/test");
      const line = (n, x) => `${n}: ${x.ok ? "OK " + (x.state || "") + (x.nodes != null ? ` (${x.nodes} ノード)` : "") : "失敗 - " + x.error}`;
      out.textContent = line("クラスター", r.cluster) + (r.nc ? "`n" + line("Network Controller", r.nc) : "") + (r.dns ? "`n" + (r.dns.ok ? `DNS: OK (ゾーン ${r.dns.zones} / レコード ${r.dns.records})` : "DNS: 失敗 - " + r.dns.error) : "");
      if (r.cluster.ok) { refresh(); showTab(homeTabId()); toast("接続しました"); }
    } catch (e) { out.textContent = "エラー: " + e.message; }
  });
}

async function loadOpLog() {
  try {
    const d = await api("GET", "/api/oplog");
    const dur = (ms) => (ms < 1000 ? ms + "ms" : (ms / 1000).toFixed(1) + "s");
    $("#oplog-list").replaceChildren(table(["日時", "操作者", "操作", "結果", "所要", "PowerShell"], d, (e) => {
      const det = h("details", {}, h("summary", {}, `${(e.scripts || []).length} 件`),
        ...(e.scripts || []).map((s) => h("div", {}, h("pre", { class: "logmsg" }, (s.args ? "# args: " + s.args + "\n" : "") + s.script))));
      return h("tr", { class: e.result === "error" ? "logerr" : "" },
        h("td", {}, new Date(e.time).toLocaleString("ja-JP")),
        h("td", {}, `${e.operator} (${e.client})`), h("td", {}, e.op),
        h("td", {}, e.result === "ok" ? "成功" : "失敗: " + (e.error || "")),
        h("td", {}, dur(e.durationMs)), h("td", {}, det));
    }));
  } catch (e) { toast("操作ログ取得失敗: " + e.message, true); }
}
$("#oplog-reload").addEventListener("click", loadOpLog);

initSettings();
// after the later scripts are loaded, so the first data reaches their renderers
document.addEventListener("DOMContentLoaded", startSSE);

