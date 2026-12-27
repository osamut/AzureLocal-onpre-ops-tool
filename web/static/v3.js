"use strict";
// v3 UI: tree menu + list pages (home / hosts / maintenance / CSV / VMs). Network and storage pages are the v2 ones.
const ico = (c) => { const s = h("span", {}); s.innerHTML = vmIcon(c); return s; };
const hico = () => { const s = h("span", { style: "margin-right:6px;vertical-align:middle" }); s.innerHTML = icoSrv.replace('width="26" height="22"', 'width="19" height="16"'); return s; };
const cell = (...k) => h("td", {}, ...k);
const dense = (cols, rows, rowFn, empty) => {
  if (!rows.length) { const d = h("div", {}); d.innerHTML = empty; return d; }
  const t = table(cols, rows, rowFn); t.classList.add("v3t"); return t;
};
const vmsOn = (n) => (D().vms || []).filter((v) => v.node === n);
const pctBar = (p) => h("span", { class: "v3m", title: clamp(p) + "%" }, h("span", { class: "tr" }, h("i", { style: `width:${clamp(p)}%;background:${pcol(p)}` })), h("b", {}, clamp(p) + "%"));
const mkBtn = (label, fn, cls) => h("button", { class: "v3b " + (cls || ""), onclick: (e) => { e.stopPropagation(); fn(e); } }, label);

function drawHome() {
  const el = $("#home-body"), nodes = D().nodes || [], vms = D().vms || [], csvs = (D().csvs || []);
  if (loading("nodes") && loading("vms")) { el.innerHTML = msg("nodes", "クラスター情報を取得中…", ""); return; }
  const up = nodes.filter((n) => n.state === "Up").length, run = vms.filter((v) => v.state === "Running").length;
  const cpu = nodes.length ? nodes.reduce((a, n) => a + (n.cpuPercent || 0), 0) / nodes.length : 0;
  const mt = nodes.reduce((a, n) => a + (n.memTotalGB || 0), 0), mu = nodes.reduce((a, n) => a + (n.memUsedGB || 0), 0);
  const user = csvs.filter((c) => !/infrastructure/i.test(c.path || c.name || ""));
  const cs = user.reduce((a, c) => a + c.sizeGB, 0), cf = user.reduce((a, c) => a + c.freeGB, 0);
  const card = (t, v, s, bad) => h("div", { class: "v3card" + (bad ? " bad" : "") }, h("small", {}, t), h("b", {}, v), h("span", {}, s));
  const alerts = [];
  for (const n of nodes) if (n.state !== "Up") alerts.push(["🔴", `ノード ${n.name} が ${JA[n.state] || n.state} です`, "maint"]);
  for (const c of csvs) if (c.state && c.state !== "Online") alerts.push(["🔴", `ボリューム ${c.name} が ${JA[c.state] || c.state} です`, "csv"]);
  const t = topo();
  for (const n of t.net.nics) if (n.link !== "Up") alerts.push(["🟠", `物理 NIC ${n.node}:${n.name} がダウンしています`, "network"]);
  for (const i of t.net.intents) if (i.status !== "ok") alerts.push(["🟠", `Network ATC intent ${i.name} に問題があります`, "network"]);
  for (const x of t.net.hud) if (x.status !== "ok") alerts.push(["🟠", `Network HUD ${x.name}: ${x.detail}`, "network"]);
  for (const d of t.storage.disks) if (d.health !== "Healthy") alerts.push(["🟠", `物理ディスク ${d.node}:${d.name} の正常性 ${d.health}`, "storage"]);
  if (t.storage.pool?.health && t.storage.pool.health !== "Healthy") alerts.push(["🟠", `記憶域プールの正常性 ${t.storage.pool.health}`, "storage"]);
  for (const c of user) if (c.sizeGB && c.freeGB / c.sizeGB < 0.1) alerts.push(["🟡", `ボリューム ${c.name} の空きが 10% 未満です`, "csv"]);
  el.replaceChildren(
    h("div", { class: "v3cards" },
      card("ノード", `${up} / ${nodes.length}`, "稼働中 / 全体", nodes.length && up < nodes.length),
      card("仮想マシン", `${run} / ${vms.length}`, "実行中 / 全体"),
      card("CPU 使用率 (平均)", clamp(cpu) + "%", "全ノード"),
      card("メモリ", `${mu.toFixed(0)} / ${mt.toFixed(0)} GB`, mt ? clamp((mu / mt) * 100) + "% 使用" : ""),
      card("CSV (ユーザー)", `${fmtGB(cs - cf)} / ${fmtGB(cs)}`, cs ? clamp(((cs - cf) / cs) * 100) + "% 使用" : "")),
    h("h3", {}, `要確認 (${alerts.length})`),
    alerts.length ? h("div", { class: "v3alerts" }, alerts.map(([i, m, go]) => h("a", { onclick: () => showTab(go) }, `${i} ${m}`)))
      : h("div", { class: "empty" }, loading("topology") ? "ネットワーク/ストレージの状態を取得中…" : "✔ 問題は見つかっていません"),
    h("h3", {}, "ノード"),
    dense(["ノード", "状態", "CPU", "メモリ", "VM (実行/全体)"], nodes, (n) => h("tr", {}, cell(hico(), n.name), cell(st(nodeState(n))), cell(pctBar(n.cpuPercent)),
      cell(`${n.memUsedGB} / ${n.memTotalGB} GB`), cell(`${vmsOn(n.name).filter((v) => v.state === "Running").length} / ${vmsOn(n.name).length}`)), msg("nodes", "取得中…", "ノードがありません")));
}

function drawHosts() {
  const nodes = D().nodes || [];
  $("#hosts-body").replaceChildren(dense(["ホスト", "状態", "CPU", "メモリ", "VM", "物理 NIC", "操作"], nodes, (n) => h("tr", {}, cell(hico(), n.name), cell(st(nodeState(n))), cell(pctBar(n.cpuPercent)),
    cell(`${n.memUsedGB} / ${n.memTotalGB} GB`), cell(vmsOn(n.name).length), cell(nicsOf(n.name).length || "-"),
    h("td", { class: "act" }, mkBtn("ホスト設定…", () => hostSettings(n.name)))), msg("nodes", "取得中…", "ホストがありません")));
}

const nodeBusy = {};
async function nodeAction(n, action) {
  const pause = action === "pause", label = `${pause ? "一時停止 (ドレイン)" : "再開"}: ${n.name}`;
  if (pause && !(await ask(`${n.name} を一時停止し、実行中の VM を他のノードへ退避します。よろしいですか?`, { ok: "一時停止する", danger: false }))) return;
  nodeBusy[n.name] = pause ? "Draining" : "Resuming";
  drawMaint();
  const poll = setInterval(() => api("POST", "/api/refresh").catch(() => {}), 3000);
  try { await op("POST", `/api/nodes/${encodeURIComponent(n.name)}/action`, { action }, label); }
  finally { clearInterval(poll); delete nodeBusy[n.name]; drawMaint(); }
}
function drawMaint() {
  const nodes = D().nodes || [];
  $("#maint-body").replaceChildren(dense(["ノード", "状態", "VM (実行/全体)", "操作"], nodes, (n) => {
    const s = nodeBusy[n.name] || nodeState(n), busy = !!nodeBusy[n.name] || s === "Draining";
    return h("tr", {}, cell(hico(), n.name), cell(st(s)),
      cell(`${vmsOn(n.name).filter((v) => v.state === "Running").length} / ${vmsOn(n.name).length}`),
      h("td", { class: "act" }, n.state === "Paused" ? mkBtn("再開 (フェイルバック)", () => nodeAction(n, "resume"), busy ? "off" : "") : mkBtn("一時停止 (ドレイン)", () => nodeAction(n, "pause"), n.state === "Up" && !busy ? "" : "off")));
  }, msg("nodes", "取得中…", "ノードがありません")));
}

function moveCSV(c) {
  formDialog(`所有ノードの移動: ${c.name}`, [{ key: "node", label: "移動先ノード", type: "select", options: state.nodeNames.filter((n) => n !== c.owner) }],
    (v) => op("POST", "/api/csvs/move", { name: c.name, node: v.node }, `ボリューム所有ノード移動: ${c.name} → ${v.node}`), "移動");
}
function drawCSV() {
  const csvs = D().csvs || [];
  $("#csv-body").replaceChildren(dense(["名前", "パス", "状態", "所有ノード", "使用率", "容量 (空き / 全体)", "操作"], csvs, (c) => {
    const p = c.sizeGB ? ((c.sizeGB - c.freeGB) / c.sizeGB) * 100 : 0;
    return h("tr", {}, cell(c.name), cell(c.path), cell(st(c.state)), cell(c.owner), cell(pctBar(p)), cell(`${fmtGB(c.freeGB)} / ${fmtGB(c.sizeGB)}`),
      h("td", { class: "act" }, mkBtn("所有ノードを移動…", () => moveCSV(c))));
  }, msg("csvs", "取得中…", "CSV がありません")));
}

const vmSort = { k: "name", d: 1 };
const vmKey = { name: (v) => vmLabel(v).toLowerCase(), state: (v) => v.state, node: (v) => v.node, cpu: (v) => v.cpuCount, mem: (v) => v.memoryMB, load: (v) => perf[v.id]?.cpuPercent || 0, ip: (v) => vmIP(v), net: (v) => vmNetLabel(v) };
function drawVMs() {
  const q = ($("#vm-q").value || "").trim().toLowerCase();
  const real = D().vms || [], names = new Set(real.map((v) => v.name));
  let rows = real.filter((v) => !q || [v.name, vmLabel(v), v.node, vmIP(v)].some((s) => String(s).toLowerCase().includes(q)));
  const key = vmKey[vmSort.k];
  rows.sort((a, b) => (key(a) > key(b) ? 1 : key(a) < key(b) ? -1 : 0) * vmSort.d);
  if (vmGroup === "net") rows = groupVMs(rows).flatMap(([k, g]) => [{ grp: k, n: g.length }, ...g]);
  const pend = Object.values(state.pending).filter((p) => !names.has(p.name));
  $("#vm-cnt").textContent = `${real.length} 台${rows.length !== real.length ? ` (表示 ${rows.length})` : ""}`;
  const col = (label, k) => ({ label, mark: vmSort.k === k ? (vmSort.d > 0 ? " ▲" : " ▼") : "", onSort: () => { vmSort.d = vmSort.k === k ? -vmSort.d : 1; vmSort.k = k; drawVMs(); } });
  const body = $("#vms-body");
  if (!rows.length && !pend.length) { body.innerHTML = real.length ? '<div class="empty">該当する仮想マシンがありません</div>' : msg("vms", "仮想マシンを取得中…", "仮想マシンがありません"); return; }
  const pendRow = (p) => h("tr", { class: "pend" }, cell(ico("#9aa5b1"), p.name), cell(h("span", { class: "st" }, p.failed ? "✖ 作成失敗" : "作成中…")), cell(p.node), cell(p.cpuCount), cell(fmtMB(p.memoryMB)), cell(""), cell(""), cell(""), cell(p.failed ? p.error || "" : ""));
  const t = table([col("名前", "name"), col("状態", "state"), col("ノード", "node"), col("vCPU", "cpu"), col("メモリ", "mem"), col("CPU 使用率", "load"), col("IP アドレス", "ip"), col("ネットワーク", "net"), "VLAN", "操作"], rows, (v) => {
    if (v.grp) return h("tr", { class: "grp" }, h("td", { colspan: 10 }, `🌐 ${v.grp}  (${v.n} 台)`));
    const pf = perf[v.id], run = v.state === "Running", off = v.state === "Off" || v.state === "Saved";

    return h("tr", { oncontextmenu: (e) => { e.preventDefault(); showMenu({ t: "vm", id: v.id }, e.clientX, e.clientY); } },
      h("td", { title: v.name }, ico(run ? "#2f9e5b" : off ? "#7a8794" : "#d7821a"), vmLabel(v)), cell(st(v.state)), cell(v.node), cell(v.cpuCount), cell(fmtMB(v.memoryMB)),
      cell(run && pf ? pctBar(pf.cpuPercent) : "-"), cell(vmIP(v) || "-"), cell(vmNetLabel(v)), cell(vmVlan(v) || "-"),
      h("td", { class: "act" }, ...vmOps(v)));
  });
  t.classList.add("v3t");
  if (pend.length) t.tBodies[0].prepend(...pend.map(pendRow));
  body.replaceChildren(t);
}
$("#vm-q").addEventListener("input", drawVMs);
$("#side").classList.add("off");

function drawPage(t) {
  if (t === "home") drawVMs();
  ({ home: drawHome, hosts: drawHosts, maint: drawMaint, csv: drawCSV, vms: drawVMs })[t]?.();
}

function vmOps(v) {
  const run = v.state === "Running", off = v.state === "Off" || v.state === "Saved";
  const quick = run ? mkBtn("シャットダウン", () => power(v, "shutdown", "シャットダウン", "Stopping", "Off")()) : (off || v.state === "Paused") ? mkBtn(v.state === "Paused" ? "再開" : "起動", () => power(v, "start", "起動", "Starting", "Running")()) : "";
  return [quick, Object.assign(mkBtn("操作 ▾", (e) => { const r = e.currentTarget.getBoundingClientRect(); showMenu({ t: "vm", id: v.id }, r.left, r.bottom); }),
    { onmouseenter: () => { if (v.state !== "Offline") prefetchVMSettings(v).catch(() => {}); } })];
}


const ldBox = (txt) => `<div class="ldbox"><i class="spin"></i>${txt}</div>`;
// クラスターの役割 (VM 以外): ビジュアル / シンプル / ツリーの各画面にある .js-roles へ同じ表を描く
function drawRoles() {
  const rs = state.data.roles;
  const sr = document.getElementById("sn-res"); if (sr) sr.textContent = rs ? rs.length : "…";
  document.querySelectorAll(".js-roles").forEach((el) => {
    if (!rs) { el.innerHTML = ldBox("クラスターの役割を読み込み中…"); return; }
    el.replaceChildren(dense(["役割 (グループ)", "種類", "状態", "所有ノード", "リソース"], rs, (r) =>
      h("tr", {}, cell(r.name), cell(r.type), cell(st(r.state)), cell(r.owner || "-"), h("td", { class: "rlist", title: (r.resources || []).join("\n") }, (r.resources || []).join(", ") || "-")),
      `<div class="empty">VM 以外の役割はありません</div>`));
  });
}

// DNS: ゾーンごとのツリー (展開/折りたたみ可)。レコードは列見出しで並べ替え、ゾーンは名前順を切り替え。
const dnsSort = { k: "name", d: 1, zd: 1 };
let dnsOpen = null; // null = 初期状態(すべて展開) / Set = 展開中のゾーン
function drawDNS() {
  const el = $("#dns-body"), d = state.data.dns;
  if (!dnsOn) { el.replaceChildren(); return; }
  if (!d) { el.innerHTML = ldBox("DNS サーバーから情報を取得中… (ゾーンが多い場合は時間がかかります)"); return; }
  $("#dns-sub").textContent = `DNS サーバー ${d.server}` + (d.domain ? ` / クラスターのドメイン ${d.domain}` : "");
  const recs = d.records || [], zones = [...(d.zones || [])].sort((a, b) => a.name.localeCompare(b.name) * dnsSort.zd);
  const isOpen = (z) => (dnsOpen ? dnsOpen.has(z) : true);
  const setAll = (on) => { dnsOpen = new Set(on ? zones.map((z) => z.name) : []); drawDNS(); };
  const col = (label, k) => ({ label, mark: dnsSort.k === k ? (dnsSort.d > 0 ? " ▲" : " ▼") : "", onSort: () => { dnsSort.d = dnsSort.k === k ? -dnsSort.d : 1; dnsSort.k = k; drawDNS(); } });
  const val = (r) => String(r[dnsSort.k] ?? "").toLowerCase();
  const tree = zones.map((z) => {
    const rs = recs.filter((r) => r.zone === z.name).sort((a, b) => (val(a) > val(b) ? 1 : val(a) < val(b) ? -1 : 0) * dnsSort.d);
    const det = h("details", { class: "dzone" }, h("summary", {}, `🌐 ${z.name}`, h("small", {}, `${z.type}${z.reverse ? " / 逆引き" : ""} / 動的更新: ${z.dynamic || "-"} / ${rs.length} レコード`)),
      h("div", { class: "dz" }, rs.length ? table([col("名前", "name"), col("種類", "type"), col("データ", "data"), col("TTL", "ttl")], rs, (r) => h("tr", {}, cell(r.name), cell(r.type), cell(r.data), cell(String(r.ttl)))) : h("div", { class: "empty" }, "レコードがありません (逆引きゾーンなどは未取得)")));
    det.open = isOpen(z.name);
    det.addEventListener("toggle", () => { if (!dnsOpen) dnsOpen = new Set(zones.filter((x) => x.name !== z.name || det.open).map((x) => x.name)); det.open ? dnsOpen.add(z.name) : dnsOpen.delete(z.name); });
    return det;
  });
  el.replaceChildren(
    h("div", { class: "dnsum" }, h("span", {}, "ドメイン: " + (d.domain || "不明")), h("span", {}, "ゾーン: " + zones.length), h("span", {}, "レコード: " + recs.length)),
    h("div", { class: "dtool" }, mkBtn("すべて展開", () => setAll(true)), mkBtn("すべて折りたたむ", () => setAll(false)),
      mkBtn(`ゾーン名 ${dnsSort.zd > 0 ? "▲" : "▼"}`, () => { dnsSort.zd = -dnsSort.zd; drawDNS(); }), h("span", { class: "legend" }, "レコードの列見出しクリックで並べ替え")),
    ...(tree.length ? tree : [h("div", { class: "empty" }, "ゾーンがありません")]));
}
// 管理メモ (DNS 画面の下): システム名 / IP 範囲 / メモ を自由に編集してサーバー側に保存
let notes = null;
function drawNotes() {
  const body = $("#notes-body");
  const inp = (i, k, ph) => h("input", { value: notes[i][k] || "", placeholder: ph, oninput: (e) => { notes[i][k] = e.target.value; } });
  const memo = (i) => { const t = h("textarea", { placeholder: "用途・担当・備考など", oninput: (e) => { notes[i].memo = e.target.value; } }); t.value = notes[i].memo || ""; return t; };
  body.replaceChildren(notes.length ? table(["システム", "IP 範囲", "メモ", ""], notes.map((_, i) => i), (i) =>
    h("tr", {}, cell(inp(i, "system", "例: システム A")), cell(inp(i, "range", "例: 10.1.0.0/24")), cell(memo(i)),
      h("td", { class: "act" }, mkBtn("削除", () => { notes.splice(i, 1); drawNotes(); }, "danger")))) : h("div", { class: "empty" }, "メモはまだありません。「＋ 行を追加」で追加できます。"));
}
async function loadNotes() {
  try { notes = await api("GET", "/api/notes"); drawNotes(); } catch (e) { $("#note-msg").textContent = "メモの取得に失敗: " + e.message; }
}
$("#note-add").addEventListener("click", () => { if (!notes) notes = []; notes.push({ system: "", range: "", memo: "" }); drawNotes(); });
$("#note-save").addEventListener("click", async () => {
  try { notes = await api("PUT", "/api/notes", notes || []); drawNotes(); $("#note-msg").textContent = "保存しました " + new Date().toLocaleTimeString("ja-JP"); } catch (e) { $("#note-msg").textContent = "保存に失敗: " + e.message; }
});
loadNotes();
