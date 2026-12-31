"use strict";
// v2 UI: cluster / storage / network views drawn from the same snapshot sections as before.
// Every dynamic string goes through esc() before it is placed into markup.
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const D = () => state.data;
const loading = (k) => D()[k] === undefined;
const T0 = Date.now();
const msg = (k, ld, none) => !loading(k) ? `<div class="empty">${none}</div>` : Date.now() - T0 > 90000 ? `<div class="empty">取得できていません (接続・権限を確認してください)</div>` : `<div class="empty ld"><i class="spin"></i>${ld}</div>`;
const fmtGB = (x) => (x >= 1024 ? (x / 1024).toFixed(1) + " TB" : (+x).toFixed(x < 10 ? 1 : 0) + " GB");
const fmtMB = (x) => (x >= 1024 ? (x / 1024).toFixed(1) + " GB" : x + " MB");
const palette = ["#3b78c4", "#8a58c9", "#0f9a80", "#d7821a", "#c2417a", "#5b8c2a", "#2b8fa8", "#a0522d"];
const GREY = "#7a8794";
const INTENT_COL = ["#3b4a5c", "#0b7561", "#7a3f98", "#a8650f", "#1d5fb8"];
const pcol = (v) => (v > 80 ? "#d1322f" : v > 60 ? "#d7821a" : "#3b78c4");
const clamp = (v) => Math.max(0, Math.min(100, Math.round(v || 0)));
const meter = (l, v) => `<div class="m"><span>${esc(l)}</span><div class="bar"><i style="width:${clamp(v)}%;background:${pcol(v)}"></i></div><span>${clamp(v)}%</span></div>`;

const hist = {};
let perf = {}, sel = null;
let vlanKeys = [];
const vcol = (vlan) => (vlan > 0 ? palette[Math.max(0, vlanKeys.indexOf(vlan)) % palette.length] : GREY);
const intentCol = (name) => INTENT_COL[Math.max(0, (D().topology?.net?.intents || []).findIndex((i) => i.name === name)) % INTENT_COL.length];
const topo = () => D().topology || { net: { nics: [], intents: [], hud: [] }, storage: { disks: [], volumes: [], pool: {} } };

function spark(name) {
  const h = hist[name] || [];
  if (h.length < 2) return `<svg class="spark" viewBox="0 0 100 28"></svg>`;
  const p = h.map((v, i) => `${(i * 100) / (h.length - 1)},${28 - v * 0.26}`).join(" ");
  return `<svg class="spark" viewBox="0 0 100 28" preserveAspectRatio="none"><polyline points="0,28 ${p} 100,28" fill="#3b78c433" stroke="none"/><polyline points="${p}" fill="none" stroke="#3b78c4" stroke-width="1.2" vector-effect="non-scaling-stroke"/></svg>`;
}
function pushHist(nodes) {
  for (const n of nodes) { const a = (hist[n.name] = hist[n.name] || []); a.push(clamp(n.cpuPercent)); if (a.length > 30) a.shift(); }
}

const vmVlan = (v) => (perf[v.id]?.nics || []).map((n) => +n.vlan || 0).find((x) => x > 0) || 0;
const vmIP = (v) => (perf[v.id]?.nics || []).map((n) => n.ips).filter(Boolean).join(", ");
// Azure NIC name → logical network name. Available only while signed in to Azure.
let azLnets = {}, azLnetsAt = 0;
// Azure Local names the Hyper-V adapter "<Azure NIC>-<subscription>-<resource group>-<hash>".
function azureLnet(n) {
  const m = /^(.+)-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}-(.+)-[0-9a-f]{8}$/i.exec(n.name || "");
  return m ? azLnets[(m[2] + "/" + m[1]).toLowerCase()] : "";
}
async function loadAzureLnets() {
  if (Date.now() - azLnetsAt < 60000) return;
  azLnetsAt = Date.now();
  try {
    if (!(await api("GET", "/api/azure")).signedIn) return;
    const res = await api("GET", "/api/azure/resources");
    azLnets = Object.fromEntries((res.networkInterfaces || []).filter((x) => x.logicalNetworkId)
      .map((x) => [(x.resourceGroup + "/" + x.name).toLowerCase(), x.logicalNetworkId.split("/").pop()]));
  } catch (e) { /* keep the generic label */ }
}
/* VM → connected network (NC で判定済みの network/kind を優先、なければ VLAN / vSwitch) */
function nicNet(n) {
  if (n.network) return { key: n.network, label: n.network + (n.kind === "overlay" && n.subnet ? " / " + n.subnet.split(" (")[0] : ""), kind: n.kind };
  if (n.azureManaged) {
    const tag = +n.vlan > 0 ? "VLAN " + n.vlan : "タグなし", lnet = azureLnet(n);
    const label = lnet ? "論理ネットワーク " + lnet + " (" + tag + ")"
      : (+n.vlan > 0 ? "VLAN " + n.vlan : "vSwitch " + (n.switch || "-") + " (タグなし)") + "・Azure 管理";
    return { key: label, label, kind: +n.vlan > 0 ? "vlan" : "plain" };
  }
  if (+n.vlan > 0) return { key: "VLAN " + n.vlan, label: "VLAN " + n.vlan, kind: "vlan" };
  if (n.sdn) return { key: "SDN (未判定)", label: "SDN (未判定)", kind: "overlay" };
  if (n.switch) return { key: "vSwitch " + n.switch + " (タグなし)", label: "vSwitch " + n.switch + " (タグなし)", kind: "plain" };
  return { key: "未接続", label: "未接続", kind: "none" };
}
const vmNets = (v) => (perf[v.id]?.nics || []).map(nicNet);
const vmNetLabel = (v) => (perf[v.id] ? [...new Set(vmNets(v).map((x) => x.label))].join(", ") || "未接続" : "-");
const vmNetKey = (v) => (perf[v.id] ? vmNets(v)[0]?.key || "未接続" : "(取得中)");
let vmGroup = localStorage.getItem("hvcmGroup") || "none";
function setVMGroup(g) { vmGroup = g; localStorage.setItem("hvcmGroup", g); document.querySelectorAll(".vm-group").forEach((s) => (s.value = g)); redrawLater(); }
document.addEventListener("change", (e) => { if (e.target.classList && e.target.classList.contains("vm-group")) setVMGroup(e.target.value); });
function groupVMs(vms) {
  const m = new Map();
  for (const v of vms) { const k = vmNetKey(v); if (!m.has(k)) m.set(k, []); m.get(k).push(v); }
  return [...m.entries()].sort((a, b) => a[0].localeCompare(b[0], "ja"));
}
function updateVlanKeys() {
  const s = new Set();
  for (const v of D().vms || []) { const x = vmVlan(v); if (x) s.add(x); }
  vlanKeys = [...s].sort((a, b) => a - b);
}
const vmIcon = (c) => `<svg width="16" height="14" viewBox="0 0 16 14" style="vertical-align:-2px;margin-right:5px"><rect x="1" y="1" width="14" height="9" rx="2" fill="${c}"/><rect x="3" y="3" width="10" height="5" rx="1" fill="#fff" opacity=".85"/><rect x="6" y="11" width="4" height="1.5" fill="#6b7785"/><rect x="4" y="12" width="8" height="1.2" rx=".6" fill="#6b7785"/></svg>`;
const VST = { Running: "▶ 実行中", Off: "■ 停止", Paused: "❚❚ 一時停止", Saved: "■ 保存済み" };

function vmLabel(v) {
  const n = v.name || "", l = n.toLowerCase();
  if (l.includes("aks")) {
    if (l.includes("control-plane")) return "AKSコントロールプレーン";
    if (l.includes("node")) return "AKSワーカーノード";
  } else if (l.includes("control-plan") && n.length >= 30) return "リソースブリッジ";
  return n;
}
function vmGrid(list) {
  if (vmGroup !== "net" || !list.length) return list.map(vmHTML).join("");
  return groupVMs(list).map(([k, g]) => `<div class="vgh">🌐 ${esc(k)} <small>${g.length} 台</small></div>` + g.map(vmHTML).join("")).join("");
}
function vmHTML(v) {
  const p = perf[v.id], busy = state.busy[v.id], off = v.state !== "Running", c = vcol(vmVlan(v));
  const mem = p && p.memAssignedMB ? (p.memDemandMB * 100) / p.memAssignedMB : 0;
  const ip = vmIP(v);
  return `<div class="vm ${off ? "off" : ""} ${busy ? "mig" : ""} ${sel && sel.t === "vm" && sel.id === v.id ? "sel" : ""}" data-vm="${esc(v.id)}" data-vlan="${vmVlan(v)}" style="--c:${c}">
<div class="t"><b>${vmIcon(off ? "#b9c2cd" : c)}${esc(vmLabel(v))}</b><span>${esc(busy || VST[v.state] || v.state)}</span></div>
<div class="s">${v.cpuCount} vCPU / ${fmtMB(v.memoryMB)}${ip ? ` ・ <span class="ip">${esc(ip)}</span>` : ""}</div>
<div class="s nt" title="接続ネットワーク">🌐 ${esc(vmNetLabel(v))}</div>
${meter("CPU", off || !p ? 0 : p.cpuPercent)}${meter("MEM", off ? 0 : mem)}
<div style="color:#8a94a0;font-size:10px;margin-top:3px">右クリックで操作</div></div>`;
}

const nicsOf = (node) => topo().net.nics.filter((n) => n.node === node);
function purpose(i){const t=(i.traffic||[]).map(x=>String(x).toLowerCase());const m=t.includes("management"),c=t.includes("compute"),s=t.includes("storage");if(s&&!m&&!c)return "ストレージ用通信";if(m&&c)return "管理＋コンピュート(VM通信)";if(m)return "管理";if(c)return "コンピュート(VM通信)";return (i.traffic||[]).join(" + ");}
function drawMain() {
  const nodes = D().nodes || [], vms = D().vms || [], stack = nodes.length >= 4;
  const nd = $("#cnodes");
  if (!nodes.length) return;
  updateVlanKeys();
  nd.className = "nodes " + (stack ? "stack" : "grid");
  nd.style.gridTemplateColumns = stack ? "" : `repeat(${Math.min(3, nodes.length)},minmax(0,1fr))`;
  $("#cbody").className = "cbody " + (stack ? "stack" : "grid");
  const sw = D().vswitches || [];
  nd.innerHTML = nodes.map((x) => {
    const mine = vms.filter((v) => v.node === x.name), up = x.state === "Up";
    const nics = nicsOf(x.name), bad = nics.some((n) => n.link !== "Up") || !up;
    const mp = x.memTotalGB ? (x.memUsedGB * 100) / x.memTotalGB : 0;
    return `<div class="node ${sel && sel.t === "node" && sel.id === x.name ? "sel" : ""}" data-node="${esc(x.name)}"><h4><span><i class="led ${bad ? "w" : ""}"></i>${esc(x.name)}</span><span class="pill">${esc(JA[x.state] || x.state)} ・ VM ${mine.length}</span></h4>
 <div class="perf">${meter("CPU", x.cpuPercent)}${meter("メモリ", mp)}${spark(x.name)}</div>
 <div class="vms">${vmGrid(mine) || (loading('vms') ? '<span class="legend">取得中…</span>' : '<span class="legend">仮想マシンなし</span>')}</div>
 <div><div class="vsw">${sw.filter((s) => s.node === x.name).map((s) => `<div class="intent" style="border-top:3px solid #3b78c4">${esc(s.name)}<small>${esc(s.type)}${s.set ? " / SET" : ""}${s.uplink ? " (" + esc(s.uplink) + ")" : ""}</small></div>`).join("")}</div>
 <div class="nics">${nics.map((n) => `<div class="nic ${n.link !== "Up" ? "dn" : ""}" data-nic="${esc(n.node + ":" + n.name)}">${esc(n.name)} ${n.rdma ? "RDMA" : n.speedGbps + "G"}${n.link !== "Up" ? " ✖" : ""}<i class="cab" style="background:${n.intent ? intentCol(n.intent) : GREY}"></i></div>`).join("")}</div></div></div>`;
  }).join("");
  const ints = topo().net.intents;
  const cnt = (i) => nodes.reduce((a, x) => a + nicsOf(x.name).filter((n) => n.intent === i).length, 0);
  $("#netzone").innerHTML = stack
    ? `<div class="rails">${ints.map((i) => `<div class="rail" data-lane="${esc(i.name)}" style="--c:${intentCol(i.name)}">${esc(i.name)}<br>${esc(purpose(i))}</div>`).join("")}</div>`
    : `<div class="lanes">${ints.map((i) => `<div class="lane" data-lane="${esc(i.name)}" style="--c:${intentCol(i.name)}"><b>インテント名：${esc(i.name)}</b><span>用途：${esc(purpose(i))}</span><span>NIC x${cnt(i.name)}</span></div>`).join("")}</div>`;
  $("#cbname").textContent = "Hyper-V クラスター " + (clusterName || "(ローカル)");
  $("#csum").textContent = `サーバー ${nodes.length} ／ VM ${vms.length}`;
  requestAnimationFrame(links);
}
function links() {
  const cb = $("#cbody"), svg = $("#links");
  if (!cb || cb.offsetParent === null) return;
  const R = cb.getBoundingClientRect(), stack = cb.classList.contains("stack");
  const ints = topo().net.intents.map((i) => i.name);
  let h = "";
  document.querySelectorAll(".nic").forEach((nic) => {
    const n = topo().net.nics.find((q) => q.node + ":" + q.name === nic.dataset.nic);
    if (!n || !n.intent) return;
    const t = document.querySelector(`[data-lane="${CSS.escape(n.intent)}"]`);
    if (!t) return;
    const a = nic.querySelector(".cab").getBoundingClientRect(), b = t.getBoundingClientRect();
    const x1 = a.left + a.width * 0.8 - R.left, y1 = a.bottom - R.top, c = intentCol(n.intent), d = nic.classList.contains("dn") ? ' stroke-dasharray="5 4"' : "";
    if (stack) {
      const y2 = y1 + 10 + ints.indexOf(n.intent) * 5, x2 = b.left + b.width / 2 - R.left;
      h += `<path d="M${x1},${y1} V${y2} H${x2}" stroke="${c}" stroke-width="3" fill="none"${d}/><circle cx="${x2}" cy="${y2}" r="4" fill="${c}"/>`;
    } else {
      const yt = b.top - R.top, ym = yt - 22 + ints.indexOf(n.intent) * 6, x2 = b.left + b.width / 2 - R.left;
      h += `<path d="M${x1},${y1} V${ym} H${x2} V${yt}" stroke="${c}" stroke-width="3" stroke-linejoin="round" fill="none"${d}/><circle cx="${x1}" cy="${y1}" r="3" fill="${c}"/><circle cx="${x2}" cy="${yt}" r="3" fill="${c}"/>`;
    }
  });
  svg.setAttribute("width", R.width); svg.setAttribute("height", R.height); svg.innerHTML = h;
}
addEventListener("resize", links);

/* storage */
const icoDisk = (c, ssd) => `<svg width="30" height="24" viewBox="0 0 30 24"><rect x="1" y="2" width="28" height="20" rx="3" fill="${c}"/><rect x="4" y="5" width="${ssd ? 14 : 22}" height="3" rx="1" fill="#fff" opacity=".8"/>${ssd ? '<circle cx="23" cy="17" r="2" fill="#fff"/>' : '<circle cx="15" cy="15" r="4.5" fill="none" stroke="#fff" stroke-width="1.4"/>'}</svg>`;
const icoSrv = `<svg width="26" height="22" viewBox="0 0 26 22"><rect x="1" y="1" width="24" height="9" rx="2" fill="#4a525c"/><rect x="1" y="12" width="24" height="9" rx="2" fill="#4a525c"/><circle cx="5" cy="5.5" r="1.5" fill="#3ddc84"/><circle cx="5" cy="16.5" r="1.5" fill="#3ddc84"/><rect x="10" y="4" width="11" height="3" fill="#8b939d"/><rect x="10" y="15" width="11" height="3" fill="#8b939d"/></svg>`;
const icoVol = (c) => `<svg width="22" height="24" viewBox="0 0 22 24"><ellipse cx="11" cy="5" rx="9" ry="4" fill="${c}"/><path d="M2 5v14c0 2.2 4 4 9 4s9-1.8 9-4V5c0 2.2-4 4-9 4S2 7.2 2 5z" fill="${c}" opacity=".78"/></svg>`;
const icoPool = `<svg width="30" height="26" viewBox="0 0 30 26"><g fill="#12a58a"><rect x="1" y="14" width="8" height="10" rx="2"/><rect x="11" y="14" width="8" height="10" rx="2"/><rect x="21" y="14" width="8" height="10" rx="2"/></g><path d="M5 12 V8 H25 V12 M15 8 V3" stroke="#0b7561" stroke-width="2" fill="none"/><circle cx="15" cy="3" r="2.5" fill="#0b7561"/></svg>`;
const icoNic = (c) => `<svg width="26" height="20" viewBox="0 0 26 20"><rect x="1" y="2" width="24" height="12" rx="2" fill="${c}"/><rect x="5" y="14" width="3" height="5" fill="${c}"/><rect x="11" y="14" width="3" height="5" fill="${c}"/><rect x="17" y="14" width="3" height="5" fill="${c}"/><rect x="5" y="5" width="16" height="3" fill="#fff" opacity=".8"/></svg>`;
const base = (p) => String(p || "").split(/[\\/]/).filter(Boolean).pop() || "";
const VCOLS = ["#3b78c4", "#8a58c9", "#d7821a", "#0f9a80", "#c2417a"];
const hl = (h) => (h === "Healthy" || h === "ok" ? "ok" : "warn");

function drawSto() {
  const csvs = D().csvs || [], t = topo().storage, nodes = D().nodes || [];
  const infra = (c) => /infrastructure/i.test(c.path || c.name || "");
  const used = (c) => c.sizeGB - c.freeGB;
  $("#svols").innerHTML = csvs.map((c, i) => {
    const v = t.volumes.find((q) => q.name === base(c.path)), col = VCOLS[i % VCOLS.length];
    const busy = busyVols[base(c.path)];
    return `<div class="svol ${busy ? "busy" : ""} ${sel && sel.t === "vol" && sel.id === c.name ? "sel" : ""}" data-vol="${esc(c.name)}" style="--vc:#12a58a"><h4>${icoVol(col)}<span>${esc(base(c.path) || c.name)}</span><span class="pill">CSV</span>${busy ? `<span class="pill busypill"><i class="spin"></i>${busy.label}…</span>` : ""}${infra(c) ? '<span class="pill">Infrastructure</span>' : ""}</h4>
<div class="sbar"><i style="width:${c.sizeGB ? (used(c) / c.sizeGB) * 100 : 0}%;background:${col}"></i></div><small>使用 ${fmtGB(used(c))} / ${fmtGB(c.sizeGB)}${v ? ` ・ プール消費 ${fmtGB(v.usedGB)}` : ""} ・ 所有: ${esc(c.owner)}</small><br><small>${esc(v ? v.resiliency : "")} ・ ${esc(c.state)}</small></div>`;
  }).join("") || msg('csvs','ボリュームを取得中…','ボリュームがありません');
  const p = t.pool || {}, raw = p.sizeGB || 0;
  const allocPct = raw ? Math.round(((p.allocGB || 0) / raw) * 100) : 0, over = allocPct > POOL_LIMIT;
  // segment widths are what each volume really takes from the pool (mirror copies included)
  const colorOf = (name) => { const i = csvs.findIndex((c) => base(c.path) === name); return i < 0 ? "#7b8794" : VCOLS[i % VCOLS.length]; };
  $("#spool").innerHTML = p.name ? `<div class="spool ${sel && sel.t === "pool" ? "sel" : ""}" data-pool="${esc(p.name)}"><h4>${icoPool}記憶域プール ${esc(p.name)}${p.resiliency ? `<span class="pill">${esc(p.resiliency)}</span>` : ""}<span class="pill ${hl(p.health)}">● ${esc(JA[p.health] || p.health)}</span><span style="flex:1"></span><small>割当 ${fmtGB(p.allocGB || 0)} ／ 物理容量 ${fmtGB(raw)}</small></h4>
<div class="plimit"><div class="pbar">${t.volumes.map((v) => `<i style="width:${raw ? (v.usedGB / raw) * 100 : 0}%;background:${colorOf(v.name)}" title="${esc(v.name)} ${fmtGB(v.usedGB)}">${esc(v.name)}</i>`).join("")}</div><span class="pline" style="left:${POOL_LIMIT}%"><b>${POOL_LIMIT}%</b></span></div>
<div class="sleg">${over ? `<span class="bad">⚠ 使用率 ${allocPct}%: ${POOL_LIMIT}% を超えているため更新できません (あと ${fmtGB((p.allocGB || 0) - raw * POOL_LIMIT / 100)} の解放が必要)</span>` : `<span>使用率 ${allocPct}% (${POOL_LIMIT}% まであと ${fmtGB(raw * POOL_LIMIT / 100 - (p.allocGB || 0))})</span>`}<span>空き ${fmtGB(Math.max(0, raw - (p.allocGB || 0)))}</span><span>物理ディスク ${t.disks.length} 本</span></div></div>` : msg('topology','記憶域プールを取得中…','記憶域プールがありません (S2D 未構成)');
  const names = [...new Set([...nodes.map((n) => n.name), ...t.disks.map((d) => d.node)])];
  $("#snodes").innerHTML = names.map((nn) => {
    const ds = t.disks.filter((d) => d.node === nn);
    return `<div class="sn ${sel && sel.t === "snode" && sel.id === nn ? "sel" : ""}" data-snode="${esc(nn)}"><h4>${icoSrv}<span>${esc(nn)}</span><span class="pill">${ds.length} ディスク</span></h4>
<div class="sdisks">${ds.map((d) => { const w = d.health !== "Healthy", cache = d.usage === "Cache", ssd = d.media !== "HDD";
      return `<div class="sdisk ${cache ? "cache" : ""} ${w ? "warn" : ""} ${d.led ? "led" : ""} ${sel && sel.t === "disk" && sel.id === nn + ":" + d.name ? "sel" : ""}" data-disk="${esc(nn + ":" + d.name)}">${d.led ? '<i class="dled" title="ロケートランプ点灯中"></i>' : ""}${icoDisk(w ? "#d1322f" : cache ? "#d7821a" : "#3b78c4", ssd)}${esc(d.media)}<br>${fmtGB(d.sizeGB)}<br>${w ? '<span class="bad">⚠ ' + esc(d.health) + "</span>" : cache ? "キャッシュ" : '<span class="ok">✔ 容量</span>'}</div>`; }).join("")}</div></div>`;
  }).join("");
}

/* network */
// Draws a coloured line from each node's intent group up to the matching intent card.
function drawNetLinks() {
  const net = $("#net"); if (!net) return;
  net.querySelector(".nlinks")?.remove();
  const R = net.getBoundingClientRect(), ints = topo().net.intents.map((i) => i.name);
  const cards = {}; net.querySelectorAll(".nint").forEach((e) => { cards[e.dataset.intent] = e; });
  const per = {}; let svg = "";
  net.querySelectorAll("#nnodes .ng[data-intent]").forEach((g) => {
    const name = g.dataset.intent, card = cards[name]; if (!card) return;
    const a = g.getBoundingClientRect(), b = card.getBoundingClientRect(), nn = g.closest(".nn").getBoundingClientRect();
    const k = (per[name] = (per[name] || 0) + 1) - 1, c = intentCol(name);
    const x1 = a.left + a.width * 0.8 - R.left, y1 = nn.top - R.top, y0 = a.top - R.top + 2;
    const x2 = Math.min(b.right - 24, Math.max(b.left + 24, b.left + b.width / 2 + (k - 0.5) * 18)) - R.left, y2 = b.bottom - R.top + 6;
    const ym = y2 + 16 + ints.indexOf(name) * 8;
    const down = [...g.querySelectorAll(".nnic.dn")].length === g.querySelectorAll(".nnic").length && g.querySelector(".nnic");
    svg += `<g class="lk" data-intent="${esc(name)}"><path d="M${x1} ${y0}V${ym}H${x2}V${y2}" fill="none" stroke="${c}" stroke-width="4" stroke-linejoin="round"${down ? ' stroke-dasharray="6 5"' : ""}/><circle cx="${x1}" cy="${y1}" r="5" fill="${c}"/><circle cx="${x2}" cy="${y2}" r="5" fill="${c}"/></g>`;
  });
  net.insertAdjacentHTML("beforeend", `<svg class="nlinks" width="${R.width}" height="${R.height}">${svg}</svg>`);
}
addEventListener("resize", () => { if (curTab === "network") drawNetLinks(); });
function drawNet() {
  const t = topo().net, nodes = D().nodes || [];
  $("#nhud").innerHTML = t.hud.map((h, i) => `<div class="hud ${sel && sel.t === "hud" && sel.id === h.name ? "sel" : ""}" data-s="${esc(h.status)}" data-hud="${esc(h.name)}" style="--hc:${palette[i % 3 === 0 ? 0 : i % 3 === 1 ? 3 : 2]}"><h4>${h.status === "ok" ? "✔" : "⚠"} ${esc(h.name)}</h4><span class="${h.status === "ok" ? "ok" : "warn"}">● ${esc(h.detail)}</span></div>`).join("") || msg('topology','HUD を取得中…','HUD 情報がありません');
  $("#nint").innerHTML = t.intents.map((i) => { const c = intentCol(i.name);
    return `<div class="nint ${sel && sel.t === "intent" && sel.id === i.name ? "sel" : ""}" data-intent="${esc(i.name)}" style="border-color:${c}"><h4 style="color:${c}">${esc(i.name)}<span class="pill">${esc((i.traffic || []).join(" + "))}</span><span style="flex:1"></span><span class="${i.status === "ok" ? "ok" : "warn"}">${i.status === "ok" ? "✔ 正常" : "⚠ 一部のリンクが Down"}</span></h4>
<small>アダプター ${esc((i.adapters || []).join(", "))}</small></div>`; }).join("") || msg('topology','Network ATC intent を取得中…','Network ATC intent がありません (未構成)');
  const names = [...new Set([...nodes.map((n) => n.name), ...t.nics.map((n) => n.node)])];
  $("#nnodes").innerHTML = names.map((nn) => {
    const mine = t.nics.filter((n) => n.node === nn), groups = t.intents.map((i) => i.name);
    const nic = (n) => { const dn = n.link !== "Up", c = n.intent ? intentCol(n.intent) : GREY;
      return `<div class="nnic ${dn ? "dn" : ""} ${sel && sel.t === "nnic" && sel.id === nn + ":" + n.name ? "sel" : ""}" data-nnic="${esc(nn + ":" + n.name)}" style="--nc:${c}">${icoNic(dn ? "#d1322f" : c)}${esc(n.name)}<br>${n.rdma ? "RDMA" : n.speedGbps + "G"}<br>${dn ? '<span class="bad">✖ ダウン</span>' : '<span class="ok">✔ アップ</span>'}</div>`; };
    const free = mine.filter((n) => !n.intent);
    return `<div class="nn ${sel && sel.t === "nnode" && sel.id === nn ? "sel" : ""}" data-nnode="${esc(nn)}"><h4>${icoSrv}<span>${esc(nn)}</span></h4>
<div class="nnics">${groups.map((g) => `<div class="ng" data-intent="${esc(g)}" style="--ic:${intentCol(g)}"><b>${esc(g)}</b>${mine.filter((n) => n.intent === g).map(nic).join("")}</div>`).join("")}${free.length ? `<div class="ng" style="--ic:${GREY}"><b>intent なし</b>${free.map(nic).join("")}</div>` : ""}</div></div>`;
  }).join("");
  drawNetLinks();
  const sw = $("#vswitches");
  sw.replaceChildren(table(["スイッチ", "ノード", "種類", "アップリンク", "SET", "操作"], D().vswitches || [], (s) =>
    h("tr", {}, h("td", {}, s.name), h("td", {}, s.node), h("td", {}, s.type), h("td", {}, s.uplink || "-"), h("td", {}, s.set ? "はい" : "いいえ"),
      h("td", { class: "act" }, h("button", { class: "danger", onclick: () => deleteVSwitch(s) }, "削除")))));
}

function drawAll() {
  const t = curTab;
  if (t === "storage") drawSto(); else if (t === "network") drawNet(); else if (t === "cluster") drawMain();
  else if (typeof drawSimple === "function" && drawSimple(t)) return;
  else if (typeof drawPage === "function") drawPage(t);
}
function drawExtras() { if (typeof drawRoles === "function") drawRoles(); if (typeof drawDNS === "function" && curTab === "dns") drawDNS(); }
const redrawLater = (() => { let q = 0; return () => { if (!q) q = requestAnimationFrame(() => { q = 0; drawAll(); drawExtras(); }); }; })();
for (const k of ["nodes", "vms", "csvs", "vswitches", "topology"]) renderers[k] = (d) => { $("#upd").textContent = "最終更新 " + new Date().toLocaleTimeString("ja-JP"); if (k === "nodes") { state.nodeNames = d.map((n) => n.name); pushHist(d); } redrawLater(); };

renderers.roles = () => drawRoles();
renderers.dns = () => drawDNS();

const PERF_PAGES = new Set(["home", "vms", "cluster", "scluster", "sdn"]);
/* VM performance for the tiles (cheap polling while the cluster tab is visible) */
async function loadPerf() {
  try {
    const d = await api("GET", "/api/vmperf");
    perf = Object.fromEntries(d.map((v) => [v.id, v]));
    if (d.some((v) => (v.nics || []).some((n) => n.azureManaged))) loadAzureLnets();
    if (typeof redrawSDN === "function") redrawSDN();
    if (PERF_PAGES.has(curTab) && !menu.open) redrawLater();
  } catch (e) { /* tiles simply show no perf */ }
}
setInterval(() => { if (PERF_PAGES.has(curTab) && !document.hidden) loadPerf(); }, 5000);
loadPerf();

/* menus and detail panel */
const side = $("#side"), menuEl = $("#menu");
const menu = { open: false };
const findVM = (id) => (D().vms || []).find((v) => v.id === id);
const others = (n) => state.nodeNames.filter((x) => x !== n);
const power = (v, a, label, busy, exp) => () => vmop(v, busy, exp, "POST", `/api/vms/${encodeURIComponent(v.id)}/power`, { action: a }, `${label}: ${v.name}`);
const mig = (v, dest, quick) => () => vmop(v, "Migrating", null, "POST", `/api/vms/${encodeURIComponent(v.id)}/migrate`, quick ? { destination: dest, type: "quick" } : { destination: dest }, `${quick ? "クイック" : "ライブ"}マイグレーション: ${v.name} → ${dest}`);
const SEP = ["-"];
function locate(d, on) {
  op("POST", "/api/disks/locate", { id: d.id, on }, `ディスクランプ${on ? "点灯" : "消灯"}: ${d.node}/${d.name}`);
}
function items(T) {
  switch (T.t) {
    case "cluster": return [["仮想マシンを作成…", newVM], ["未登録の VM をクラスターに登録…", registerVMs], ["イメージ管理", () => showTab("images")], ["仮想スイッチを作成…", newVSwitch], ["ボリュームを作成…", newVolume], SEP, ["今すぐ更新", refresh]];
    case "node": return [["ここに仮想マシンを作成…", newVM], ["ホスト設定…", () => hostSettings(T.id)], SEP, ["今すぐ更新", refresh]];
    case "vm": {
      const v = findVM(T.id); if (!v) return [];
      const run = v.state === "Running", q = v.state === "Off" || v.state === "Saved";
      if (typeof prefetchVMSettings === "function" && !v.offline) prefetchVMSettings(v).catch(() => {});
      return [
        ...(run ? [["コンソール", () => console_(v)], ["RDP ファイルを開く", () => { location.href = `/api/vms/${encodeURIComponent(v.id)}/console.rdp`; }], SEP,
          ["シャットダウン", power(v, "shutdown", "シャットダウン", "Stopping", "Off")], ["電源オフ", power(v, "stop", "電源オフ", "Stopping", "Off")], ["再起動", power(v, "restart", "再起動", "Restarting", "Running")], ["一時停止", power(v, "pause", "一時停止", "Pausing", "Paused")]]
          : [[v.state === "Paused" ? "再開" : "起動", power(v, "start", v.state === "Paused" ? "再開" : "起動", "Starting", "Running")]]),
        SEP, ...others(v.node).map((x) => [`${x} へ${q ? "クイック" : "ライブ"}マイグレーション`, mig(v, x, q)]).filter(() => run || q),
        SEP, ["設定…", () => vmSettings(v)], ["＋ ディスクを追加…", () => addDisk(v)], ["複製…", () => cloneVM(v)], ["イメージ化…", () => imageVM(v)], SEP, ["Azure Local VM 化… (非公式)", () => hydrateVM(v)], SEP, ["削除", () => deleteVM(v), "d"]];
    }
    case "vol": case "pool": if (T.t === "vol" && busyVols[base(((D().csvs || []).find((c) => c.name === T.id) || {}).path)]) return [["処理中です…", refresh]]; return [...(T.t === "vol" && !/infrastructure|performancehistory/i.test(T.id) ? [["空き領域の回収 (Optimize-Volume)…", () => maintain("optimize", T.id)], ["容量を変更 (拡張)…", () => resizeVolume(T.id)], ["可変 (シン) に変換…", () => maintain("thin", T.id)], ["仮想ディスクの修復…", () => maintain("repair", T.id)], ["ボリュームを削除…", () => deleteVolume(T.id)]] : []), ["ボリュームを作成…", newVolume], ...(T.t === "pool" ? [["プールの再配置 (Optimize-StoragePool)…", () => maintain("rebalance", "")]] : []), ["今すぐ更新", refresh]];
    case "nodeS": return [];
    case "disk": {
      const [nn, dn] = T.id.split(":"), d = topo().storage.disks.find((x) => x.node === nn && x.name === dn);
      if (!d) return [];
      return [[d.led ? "ランプを消灯" : "ランプを点灯", () => locate(d, !d.led)]];
    }
    default: return [["今すぐ更新", refresh]];
  }
}
function target(e) {
  const g = (sel_, t, key) => { const el = e.target.closest(sel_); return el ? { t, id: el.dataset[key], el } : null; };
  const vmEl = e.target.closest(".vm");
  if (vmEl) return { t: "vm", id: vmEl.dataset.vm, el: vmEl };
  return g(".nnic", "nnic", "nnic") || g(".ng[data-intent]", "intent", "intent") || g(".nint", "intent", "intent") || g(".hud", "hud", "hud") || g(".nn", "nnode", "nnode")
    || g(".sdisk", "disk", "disk") || g(".svol", "vol", "vol") || g(".spool", "pool", "pool") || g(".sn", "snode", "snode")
    || g(".nic", "nic", "nic") || g(".lane,.rail", "lane", "lane") || g(".node", "node", "node");
}
const k = (a, b) => `<div class="k">${a}</div>${b}`;
function detail(T) {
  document.querySelectorAll(".sel,.dim").forEach((x) => x.classList.remove("sel", "dim"));
  T.el.classList.add("sel"); sel = { t: T.t, id: T.id };
  const t = topo(); let title = T.id, b = "";
  const nic = () => t.net.nics.find((n) => n.node + ":" + n.name === T.id);
  if (T.t === "vm") { const v = findVM(T.id), p = perf[T.id] || {}; if (!v) return; title = "VM: " + vmLabel(v); if (vmLabel(v) !== v.name) b = k("実際の名前", esc(v.name)); b += k("稼働ノード", esc(v.node)) + k("状態", esc(JA[v.state] || v.state)) + k("リソース", `${v.cpuCount} vCPU / ${fmtMB(v.memoryMB)}`) + k("IP / VLAN", esc(vmIP(v) || "-") + " / " + (vmVlan(v) || "タグなし")) + k("性能", p.cpuPercent != null ? `CPU ${clamp(p.cpuPercent)}%` : "-"); }
  else if (T.t === "node") { const n = (D().nodes || []).find((x) => x.name === T.id) || {}; title = "サーバー " + T.id; b = k("状態", esc(JA[n.state] || n.state || "")) + k("CPU", clamp(n.cpuPercent) + "%") + k("メモリ", `${n.memUsedGB} / ${n.memTotalGB} GB`); }
  else if (T.t === "nic" || T.t === "nnic") { const n = nic(); title = "物理 NIC " + T.id; if (n) b = k("リンク", n.link === "Up" ? `<span class="ok">アップ ${n.speedGbps} Gbps</span>` : '<span class="bad">ダウン</span>') + k("所属 intent", esc(n.intent || "なし")) + k("VLAN / MTU", `${n.vlan || "-"} / ${n.mtu || "-"}`) + k("RDMA", n.rdma ? "有効" : "無効"); }
  else if (T.t === "lane" || T.t === "intent") {
    const i = t.net.intents.find((x) => x.name === (T.id)); title = "intent " + T.id;
    document.querySelectorAll(".ng,.nint,.lane,.rail,.lk").forEach((x) => { if ((x.dataset.intent || x.dataset.lane) !== T.id) x.classList.add("dim"); });
    if (i) b = k("種類", esc((i.traffic || []).join(" + "))) + k("アダプター", esc((i.adapters || []).join(", "))) + k("状態", i.status === "ok" ? '<span class="ok">正常</span>' : '<span class="warn">一部のリンクが Down</span>');
  }
  else if (T.t === "hud") { const h = t.net.hud.find((x) => x.name === T.id) || {}; title = "Network HUD: " + T.id; b = k("状態", `<span class="${h.status === "ok" ? "ok" : "warn"}">● ${esc(h.detail)}</span>`); }
  else if (T.t === "vol") { const c = (D().csvs || []).find((x) => x.name === T.id); if (c) { title = "ボリューム " + (base(c.path) || c.name); b = k("容量", `使用 ${fmtGB(c.sizeGB - c.freeGB)} / ${fmtGB(c.sizeGB)}`) + k("所有ノード", esc(c.owner)) + k("パス", esc(c.path)) + k("状態", esc(JA[c.state] || c.state)); } }
  else if (T.t === "pool") { const p = t.storage.pool || {}; title = "記憶域プール"; b = k("名前", esc(p.name)) + k("正常性", `<span class="${hl(p.health)}">${esc(p.health)}</span>`) + k("容量", `割当 ${fmtGB(p.allocGB || 0)} / ${fmtGB(p.sizeGB || 0)}`); }
  else if (T.t === "snode") { const ds = t.storage.disks.filter((d) => d.node === T.id); title = "サーバー " + T.id; b = k("構成", `キャッシュ ${ds.filter((d) => d.usage === "Cache").length} ＋ 容量 ${ds.filter((d) => d.usage !== "Cache").length}`); }
  else if (T.t === "nnode") { title = "サーバー " + T.id; b = k("NIC", t.net.nics.filter((n) => n.node === T.id).map((n) => esc(n.name + (n.link === "Up" ? "" : " (ダウン)"))).join(", ")); }
  else if (T.t === "disk") { const [nn, dn] = T.id.split(":"), d = t.storage.disks.find((x) => x.node === nn && x.name === dn); if (d) { title = "物理ディスク " + T.id; b = k("種類", esc(d.media)) + k("用途", d.usage === "Cache" ? "キャッシュ" : "容量") + k("サイズ", fmtGB(d.sizeGB)) + k("ランプ", d.led ? '<span class="warn">点灯中</span>' : "消灯") + k("正常性", `<span class="${hl(d.health)}">${esc(d.health)}</span>${d.detail ? " " + esc(d.detail) : ""}`); } }
  const btn = (i, n) => `<button class="mbtn ${i[2] === "d" ? "d" : "s"}" data-i="${n}">${esc(i[0])}</button>`;
  const list = items(T).filter((i) => i[0] !== "-");
  side.innerHTML = `<h3>${esc(title)}</h3>${b}<div class="k">操作</div>${list.map((i, n) => btn(i, n)).join("")}`;
  side.querySelectorAll("button[data-i]").forEach((el) => el.addEventListener("click", () => list[+el.dataset.i][1]()));
}
function showMenu(T, x, y, up) {
  const list = items(T);
  if (!list.length) return;
  menuEl.replaceChildren();
  menuEl.append(h("div", { class: "h" }, T.id || "クラスター"));
  for (const i of list) {
    if (i[0] === "-") { menuEl.append(h("hr")); continue; }
    menuEl.append(h("div", { class: i[2] === "d" ? "d" : "", onclick: () => { hideMenu(); i[1](); } }, i[0]));
  }
  menuEl.style.display = "block"; menu.open = true;
  menuEl.style.left = Math.max(4, Math.min(x, innerWidth - menuEl.offsetWidth - 8)) + "px";
  menuEl.style.top = Math.max(4, Math.min(up ? y - menuEl.offsetHeight : y, innerHeight - menuEl.offsetHeight - 8)) + "px";
}
function hideMenu() { menuEl.style.display = "none"; menu.open = false; }
document.addEventListener("click", (e) => {
  hideMenu();
  if (e.target.closest("#side,.tool,#nav,#tabs,#tabs2,dialog,#toast,#vswitches,.pg")) return;
  if (e.target.closest("#cmenu")) { const r = e.target.closest("#cmenu").getBoundingClientRect(); showMenu({ t: "cluster", id: "" }, r.left, r.top - 4, true); e.stopPropagation(); return; }
  const T = target(e); if (T) detail(T);
});
document.addEventListener("contextmenu", (e) => {
  if (e.target.closest("dialog,#side,#vswitches,.pg")) return;
  const T = target(e); if (!T) return;
  e.preventDefault(); detail(T); showMenu(T, e.clientX, e.clientY);
});
$("#refresh").addEventListener("click", refresh);
document.querySelectorAll(".js-newvol").forEach((b) => b.addEventListener("click", newVolume));
document.querySelectorAll(".js-newvm").forEach((b) => b.addEventListener("click", newVM));
document.querySelectorAll(".js-register").forEach((b) => b.addEventListener("click", registerVMs));
document.querySelectorAll(".js-newvsw").forEach((b) => b.addEventListener("click", newVSwitch));
{
  const w = $("#vm-w"), apply = () => { document.documentElement.style.setProperty("--vmw", w.value + "px"); if (typeof drawAll === "function") try { drawAll(); } catch (e) {} };
  try { const s = localStorage.getItem("hvcm.vmw"); if (s) w.value = s; } catch (e) {}
  apply();
  w.addEventListener("input", () => { apply(); try { localStorage.setItem("hvcm.vmw", w.value); } catch (e) {} });
}
$("#oplog-reload").addEventListener("click", loadOpLog);
const baseShow = showTab;
const SIDE_TABS = { hier: ["cluster", "storage", "network"], tree: ["storage", "network"], simple: ["storage", "network"] };
showTab = function (t) { baseShow(t); $("#side").classList.toggle("off", !(SIDE_TABS[uiMode] || []).includes(t)); drawAll(); };

document.querySelectorAll(".vm-group").forEach((s) => (s.value = vmGroup));
