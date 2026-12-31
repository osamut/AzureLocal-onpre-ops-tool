/* シンプル (リスト) 表示。名前の空間は IIFE で分離し、drawSimple だけを公開する。 */
const drawSimple = (() => {
  const SIMPLE_TABS = new Set(["scluster", "sstorage", "snetwork"]);
  const svg = (inner) => { const s = document.createElement("span"); s.className = "ico1"; s.innerHTML = `<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">${inner}</svg>`; return s; };
  // ホスト (物理サーバー) と仮想マシン (モニター) のアイコン
  const hostIco = () => { const s = document.createElement("span"); s.className = "ico1"; s.innerHTML = icoSrv.replace('width="26" height="22"', 'width="19" height="16"'); return s; };
  const vmIco = (c) => { const s = document.createElement("span"); s.className = "ico1"; s.innerHTML = vmIcon(c).replace("margin-right:5px", "margin-right:0"); return s; };
  const vmCol = (state) => state === "Running" ? "#2f9e5b" : state === "Off" || state === "Stopped" ? "#7a8794" : "#d7821a";
  const named = (ico, name) => h("span", { class: "nm1", title: name }, ico(), name);

  let vmMode = "simple";
  const sort = { cur: null };
  const perfExp = {};
  const fmtGB = (x) => (x >= 1024 ? (x / 1024).toFixed(1) + " TB" : x.toFixed(1) + " GB");
  const fmtMB = (x) => (x >= 1024 ? (x / 1024).toFixed(1) + " GB" : x + " MB");
  const fmtBps = (x) => (x >= 1048576 ? (x / 1048576).toFixed(1) + " MB/s" : (x / 1024).toFixed(0) + " KB/s");
  const meter = (pct, label) => h("div", { class: "meter" }, bar(pct), h("span", {}, label));

  const perfHist = {};
  function pushHist(id, k, v) {
    const o = (perfHist[id] = perfHist[id] || {});
    const a = (o[k] = o[k] || []);
    a.push(v);
    if (a.length > 60) a.shift();
  }
  function spark(vals, max, color) {
    const NS = "http://www.w3.org/2000/svg", W = 140, H = 32;
    const s = document.createElementNS(NS, "svg");
    s.setAttribute("viewBox", `0 0 ${W} ${H}`);
    s.setAttribute("class", "spark1");
    const m = max || Math.max(1, ...vals);
    const pts = vals.map((v, i) => `${vals.length > 1 ? (i * W) / (vals.length - 1) : W},${(H - 1 - (Math.min(v, m) / m) * (H - 3)).toFixed(1)}`);
    if (pts.length > 1) {
      const area = document.createElementNS(NS, "polygon");
      area.setAttribute("points", `0,${H} ${pts.join(" ")} ${W},${H}`);
      area.setAttribute("fill", color); area.setAttribute("opacity", "0.18");
      const line = document.createElementNS(NS, "polyline");
      line.setAttribute("points", pts.join(" "));
      line.setAttribute("fill", "none"); line.setAttribute("stroke", color); line.setAttribute("stroke-width", "1.5");
      s.append(area, line);
    }
    return s;
  }

  const VM_BUSY = { start: "Starting", shutdown: "Stopping", stop: "Stopping", restart: "Restarting", pause: "Pausing" };
  const VM_EXP = { start: "Running", shutdown: "Off", stop: "Off", restart: "Running", pause: "Paused" };
  const VM_AJA = { start: "起動", shutdown: "シャットダウン", stop: "電源オフ", restart: "再起動", pause: "一時停止" };
  const powerBtn = (vm, a, label) => h("button", { onclick: () => vmop(vm, VM_BUSY[a], VM_EXP[a], "POST", `/api/vms/${encodeURIComponent(vm.id)}/power`, { action: a }, `${VM_AJA[a]}: ${vm.name}`) }, label);
  const vmActions = (vm) => vmOps(vm).filter((x) => x !== "");
  function cmp(p, q) { return typeof p === "number" ? p - q : String(p).localeCompare(String(q), "ja", { numeric: true }); }

  function drawNodes(d) {
    $("#s-nodes").replaceChildren(table(["名前", "状態", "CPU", "メモリ", "操作"], d, (n) =>
      h("tr", {}, h("td", {}, named(hostIco, n.name)), h("td", {}, st(nodeState(n))),
        h("td", {}, bar(n.cpuPercent), `${n.cpuPercent.toFixed(0)}%`),
        h("td", {}, bar(n.memTotalGB ? (n.memUsedGB / n.memTotalGB) * 100 : 0), `${n.memUsedGB} / ${n.memTotalGB} GB`),
        h("td", { class: "act" }, n.state === "Up" ? h("button", { onclick: () => hostSettings(n.name) }, "ホスト設定") : null))));
  }

  function pendingList() {
    const names = new Set((state.data.vms || []).map((v) => v.name));
    for (const [k, p] of Object.entries(state.pending)) if (names.has(p.name) && !p.failed && p.done) delete state.pending[k];
    return Object.values(state.pending).filter((p) => !names.has(p.name) || p.failed);
  }

  function drawVMs(d) {
    if (vmMode === "detail") { drawPerf(); return; }
    const pend = pendingList().map((p) => ({ pending: p }));
    const prow = (p) => h("tr", { class: "pending" }, h("td", {}, named(() => vmIco("#9aa5b1"), p.name)), h("td", {}, p.node), h("td", { title: p.error || "" }, st(p.failed ? "作成失敗" : "作成中…")), h("td", {}, p.cpuCount),
      h("td", {}, `${p.memoryMB} MB`), h("td", {}, "-"), h("td", { class: "act" }, p.failed ? h("button", { onclick: () => { delete state.pending[p.name]; drawVMs(state.data.vms || []); } }, "閉じる") : h("span", { class: "muted" }, "処理中…")));
    const vrow = (vm) => state.busy[vm.id] ?
      h("tr", { class: "pending" }, h("td", {}, named(() => vmIco(vmCol(vm.state)), vmLabel(vm))), h("td", {}, vm.node), h("td", {}, st(state.busy[vm.id])), h("td", {}, vm.cpuCount),
        h("td", {}, `${vm.memoryMB} MB`), h("td", {}, "-"), h("td", { class: "act" }, h("span", { class: "muted" }, "処理中…"))) :
      h("tr", {}, h("td", {}, named(() => vmIco(vmCol(vm.state)), vmLabel(vm))), h("td", {}, vm.node), h("td", {}, st(vm.state)), h("td", {}, vm.cpuCount),
        h("td", {}, `${vm.memoryMB} MB`), h("td", {}, vmNetLabel(vm)), h("td", { class: "act" }, ...vmActions(vm)));
    const sk = sort.cur, sv = { name: (v) => vmLabel(v), node: (v) => v.node, state: (v) => v.state, cpu: (v) => v.cpuCount, mem: (v) => v.memoryMB };
    let sorted = sk ? [...d].sort((x, y) => cmp(sv[sk.key](x), sv[sk.key](y)) * sk.dir) : d;
    if (vmGroup === "net") sorted = groupVMs(sorted).flatMap(([k, g]) => [{ grp: k, n: g.length }, ...g]);
    const sc = (key, label) => ({ label, mark: sk && sk.key === key ? (sk.dir > 0 ? " ▲" : " ▼") : "", onSort: () => { sort.cur = sk && sk.key === key ? { key, dir: -sk.dir } : { key, dir: 1 }; drawVMs(state.data.vms || []); } });
    $("#s-vms").replaceChildren(table([sc("name", "名前"), sc("node", "ノード"), sc("state", "状態"), sc("cpu", "vCPU"), sc("mem", "メモリ"), "ネットワーク", "操作"], [...pend, ...sorted], (r) => r.pending ? prow(r.pending) : r.grp ? h("tr", { class: "grp" }, h("td", { colspan: 7 }, `🌐 ${r.grp}  (${r.n} 台)`)) : vrow(r)));
  }

  function drawCSVs(d) {
    $("#s-csvs").replaceChildren(table(["名前", "パス", "所有ノード", "状態", "使用量"], d, (c) =>
      h("tr", {}, h("td", {}, c.name), h("td", {}, c.path), h("td", {}, c.owner), h("td", {}, st(c.state)),
        h("td", {}, bar(c.sizeGB ? ((c.sizeGB - c.freeGB) / c.sizeGB) * 100 : 0), `${(c.sizeGB - c.freeGB).toFixed(0)} / ${c.sizeGB} GB`))));
  }

  function drawVSwitches(d) {
    $("#s-vswitches").replaceChildren(table(["スイッチ", "ノード", "種類", "アップリンク", "SET", "操作"], d, (s) =>
      h("tr", {}, h("td", {}, s.name), h("td", {}, s.node), h("td", {}, s.type), h("td", {}, s.uplink || "-"),
        h("td", {}, s.set ? "はい" : "いいえ"),
        h("td", { class: "act" }, h("button", { class: "danger", onclick: () => deleteVSwitch(s) }, "削除")))));
  }

  /* 詳細表示 (性能) */
  let perfData = [], perfLoaded = false, perfBusy = false, perfAtMs = 0, perfSort = { key: "name", dir: 1 };
  const PERF_COLS = [
    { key: "name", label: "名前", w: 190, val: (v) => vmLabel(v) },
    { key: "node", label: "ノード", w: 110, val: (v) => v.node },
    { key: "state", label: "状態", w: 90, val: (v) => v.state },
    { key: "cpu", label: "vCPU / 使用率", w: 160, val: (v) => v.cpuPercent },
    { key: "mem", label: "メモリ (割り当て / 需要)", w: 190, val: (v) => (v.memAssignedMB ? v.memDemandMB / v.memAssignedMB : 0) },
    { key: "disk", label: "ディスク (使用 / 最大)", w: 190, val: (v) => v.disks.reduce((a, x) => a + x.usedGB, 0) },
    { key: "io", label: "ディスク I/O (読み / 書き)", w: 160, val: (v) => v.disks.reduce((a, x) => a + x.readBps + x.writeBps, 0) },
    { key: "net", label: "ネットワーク (スイッチ / VLAN / IP)", w: 320, val: (v) => v.nics.map((n) => n.switch).join(",") },
    { key: "ops", label: "操作", w: 420, nosort: true, val: () => "" },
  ];
  try { const sw = JSON.parse(localStorage.getItem("perfWidths4") || "{}"); for (const c of PERF_COLS) if (sw[c.key] >= 40) c.w = sw[c.key]; } catch (e) {}
  const savePerfWidths = () => localStorage.setItem("perfWidths4", JSON.stringify(Object.fromEntries(PERF_COLS.map((c) => [c.key, c.w]))));
  const perfActive = () => curTab === "scluster" && vmMode === "detail";

  function nicCell(n) {
    const info = ["🌐 " + nicNet(n).label, "vSwitch " + (n.switch || "-"), n.vlan ? "VLAN " + n.vlan : "", n.ips && "IP " + n.ips].filter(Boolean);
    return h("div", { class: "nic1", title: [...info, n.mac && "MAC " + n.mac].filter(Boolean).join("\n") }, info.map((x) => h("div", { class: "sub" }, x)));
  }
  const DISK_SHOW = 2;
  function diskCell(v) {
    const typ = (x) => (x.type === "Dynamic" ? "可変" : x.type === "Fixed" ? "固定" : x.type || "-");
    const line = (x, i) => {
      const t = `${x.path.split("\\").pop()}: ${fmtGB(x.usedGB)} / ${fmtGB(x.sizeGB)} (${typ(x)})`;
      return h("div", { class: "sub", title: `${t}\n${x.path}\n読み ${fmtBps(x.readBps)} / 書き ${fmtBps(x.writeBps)}` }, `#${i + 1} ${t}`);
    };
    const total = v.disks.reduce((a, x) => a + x.sizeGB, 0), used = v.disks.reduce((a, x) => a + x.usedGB, 0);
    if (v.disks.length <= DISK_SHOW) return v.disks.map(line);
    const open = !!perfExp[v.id];
    return [h("div", { class: "sub dsum" }, `${v.disks.length} 台: ${fmtGB(used)} / ${fmtGB(total)}`),
      ...(open ? v.disks : v.disks.slice(0, DISK_SHOW)).map(line),
      h("a", { class: "more", onclick: () => { perfExp[v.id] = !open; drawPerf(); } }, open ? "▲ 折りたたむ" : `▼ 他 ${v.disks.length - DISK_SHOW} 台を表示`)];
  }

  const perfSkeleton = () => (state.data.vms || []).map((v) => ({ id: v.id, name: v.name, node: v.node, state: v.state, cpuCount: v.cpuCount, cpuPercent: 0, memStartupMB: v.memoryMB, memAssignedMB: 0, memDemandMB: 0, disks: [], nics: [], loading: true }));
  function drawPerf() {
    const box = $("#s-vms");
    const have = new Set((perfLoaded ? perfData : []).map((v) => v.id));
    const d = perfLoaded ? [...perfData, ...perfSkeleton().filter((v) => !have.has(v.id))] : perfSkeleton();
    const pend = pendingList();
    if (!d.length && !pend.length) { box.replaceChildren(h("div", { class: "empty" }, "仮想マシンがありません")); return; }
    const sc = PERF_COLS.find((c) => c.key === perfSort.key);
    let rows = [...d].sort((x, y) => cmp(sc.val(x), sc.val(y)) * perfSort.dir);
    if (vmGroup === "net") rows = groupVMs(rows).flatMap(([k, g]) => [{ grp: k, n: g.length }, ...g]);
    const cols = PERF_COLS.map((c) => h("col", { style: `width:${c.w}px` }));
    const tbl = h("table", { class: "perf1" });
    const fit = () => { tbl.style.width = PERF_COLS.reduce((a, c) => a + c.w, 0) + "px"; };
    const ths = PERF_COLS.map((c, i) => {
      const grip = h("span", { class: "grip", title: "ドラッグで幅を調整" });
      grip.addEventListener("click", (e) => e.stopPropagation());
      grip.addEventListener("mousedown", (e) => {
        e.preventDefault(); e.stopPropagation();
        const x0 = e.clientX, w0 = c.w;
        const mv = (ev) => { c.w = Math.max(40, w0 + ev.clientX - x0); cols[i].style.width = c.w + "px"; fit(); };
        const up = () => { document.removeEventListener("mousemove", mv); document.removeEventListener("mouseup", up); savePerfWidths(); };
        document.addEventListener("mousemove", mv); document.addEventListener("mouseup", up);
      });
      if (c.nosort) return h("th", {}, c.label);
      return h("th", { class: "sortable", title: "クリックで並べ替え", onclick: () => { perfSort = perfSort.key === c.key ? { key: c.key, dir: -perfSort.dir } : { key: c.key, dir: 1 }; drawPerf(); } },
        c.label + (perfSort.key === c.key ? (perfSort.dir > 0 ? " ▲" : " ▼") : ""), grip);
    });
    const pendRows = pend.map((p) => h("tr", { class: "pending" }, h("td", { title: p.name }, named(() => vmIco("#9aa5b1"), p.name)), h("td", {}, p.node), h("td", {}, st(p.failed ? "作成失敗" : "作成中…")),
      h("td", { colSpan: PERF_COLS.length - 4, class: "muted" }, p.failed ? (p.error || "") : `${p.cpuCount} vCPU / ${p.memoryMB} MB`),
      h("td", { class: "act" }, p.failed ? h("button", { onclick: () => { delete state.pending[p.name]; drawPerf(); } }, "閉じる") : h("span", { class: "muted" }, "処理中…"))));
    const body = rows.map((v) => {
      if (v.grp) return h("tr", { class: "grp" }, h("td", { colSpan: PERF_COLS.length }, `🌐 ${v.grp}  (${v.n} 台)`));
      const run = v.state === "Running";
      const rd = v.disks.reduce((a, x) => a + x.readBps, 0), wr = v.disks.reduce((a, x) => a + x.writeBps, 0);
      const hs = perfHist[v.id] || {};
      const mx = Math.max(1e6, ...(hs.rd || []), ...(hs.wr || []));
      return h("tr", {},
        h("td", { title: v.name }, named(() => vmIco(vmCol(v.state)), vmLabel(v))), h("td", {}, v.node), h("td", {}, st(state.busy[v.id] || v.state)),
        ...(v.loading ? [h("td", {}, `${v.cpuCount} vCPU `, h("span", { class: "muted" }, "読み込み中…")), h("td", {}, fmtMB(v.memStartupMB) + " ", h("span", { class: "muted" }, "読み込み中…")), h("td", { class: "muted" }, "読み込み中…"), h("td", { class: "muted" }, "…"), h("td", { class: "muted" }, "…")] : [h("td", {}, run ? [meter(v.cpuPercent, `${v.cpuCount} vCPU / ${v.cpuPercent.toFixed(0)}%`), spark(hs.cpu || [], 100, "#2b7de9")] : `${v.cpuCount} vCPU`),
        h("td", {}, run ? [meter(v.memAssignedMB ? v.memDemandMB * 100 / v.memAssignedMB : 0, `${fmtMB(v.memAssignedMB)} / ${fmtMB(v.memDemandMB)}${v.dynamicMemory ? " (動的)" : ""}`), spark(hs.mem || [], 100, "#8e44ad")] : fmtMB(v.memStartupMB)),
        h("td", {}, diskCell(v)),
        h("td", {}, run ? [`${fmtBps(rd)} / ${fmtBps(wr)}`, spark(hs.rd || [], mx, "#27ae60"), spark(hs.wr || [], mx, "#e67e22")] : "-"),
        h("td", {}, v.nics.length ? v.nics.map(nicCell) : h("div", { class: "sub" }, "-"))]),
        h("td", { class: "act" }, state.busy[v.id] ? h("span", { class: "muted" }, "処理中…") : vmActions(v, h("button", { onclick: () => addDisk(v) }, "+ ディスク"), h("button", { onclick: () => cloneVM(v) }, "複製"))));
    });
    tbl.append(h("colgroup", {}, cols), h("thead", {}, h("tr", {}, ths)), h("tbody", {}, [...pendRows, ...body]));
    fit();
    box.replaceChildren(tbl);
  }

  async function loadPerf() {
    if (perfBusy) return;
    perfBusy = true; perfHint();
    try {
      const d = await api("GET", "/api/vmperf");
      for (const v of d) {
        if (v.state !== "Running") continue;
        pushHist(v.id, "cpu", v.cpuPercent);
        pushHist(v.id, "mem", v.memAssignedMB ? (v.memDemandMB * 100) / v.memAssignedMB : 0);
        pushHist(v.id, "rd", v.disks.reduce((a, x) => a + x.readBps, 0));
        pushHist(v.id, "wr", v.disks.reduce((a, x) => a + x.writeBps, 0));
      }
      perfData = d; perfLoaded = true;
      if (perfActive()) drawPerf();
    } catch (e) { if (perfActive()) $("#s-vms").replaceChildren(h("div", { class: "empty" }, "取得できませんでした: " + friendlyErr(e.message))); }
    perfBusy = false; perfAtMs = Date.now(); perfHint();
  }
  function perfHint() {
    const hint = $("#s-vm-hint");
    if (vmMode !== "detail") { hint.textContent = ""; hint.classList.remove("busy"); return; }
    const t = new Date(perfAtMs).toLocaleTimeString("ja-JP");
    hint.textContent = perfBusy ? (perfLoaded ? "⟳ 情報を更新中…" : "⟳ 詳細情報を取得中…") : `最終更新 ${t} (5 秒ごとに自動更新。グラフは直近 5 分・ディスク I/O は緑=読み / 橙=書き)`;
    hint.classList.toggle("busy", perfBusy);
    const tb = document.querySelector("#s-vms table.perf1"); if (tb) tb.classList.toggle("refreshing", perfBusy);
  }
  setInterval(() => { if (perfActive() && !document.hidden) loadPerf(); }, 5000);

  function setVMMode(m) {
    vmMode = m;
    document.querySelectorAll("#s-vm-mode button").forEach((b) => b.classList.toggle("active", b.dataset.mode === m));
    perfHint();
    if (m === "detail") { drawPerf(); loadPerf(); } else drawVMs(state.data.vms || []);
  }
  $("#s-vm-mode").addEventListener("click", (e) => { if (e.target.dataset.mode) setVMMode(e.target.dataset.mode); });
  document.querySelectorAll("#s-vm-mode button").forEach((b) => b.classList.toggle("active", b.dataset.mode === vmMode));
  document.querySelectorAll(".js-refresh").forEach((b) => b.addEventListener("click", refresh));

  document.querySelectorAll(".s1nav a").forEach((a) => a.addEventListener("click", () => document.getElementById(a.dataset.go).scrollIntoView({ behavior: "smooth", block: "start" })));
  function counts() {
    const d = state.data, set = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v == null ? "…" : v; };
    set("sn-nodes", d.nodes && `${d.nodes.filter((n) => n.state === "Up").length}/${d.nodes.length}`);
    set("sn-vms", d.vms && `${d.vms.filter((v) => v.state === "Running").length}/${d.vms.length}`);
    set("sn-res", d.roles && d.roles.length);
  }

  return (t) => {
    if (!SIMPLE_TABS.has(t)) return false;
    const d = state.data;
    if (t === "scluster") counts();
    if (t === "scluster") {
      if (d.nodes) drawNodes(d.nodes);
      if (vmMode === "detail") { drawPerf(); if (!perfLoaded && !perfBusy) loadPerf(); } else if (d.vms) drawVMs(d.vms);
    } else if (t === "sstorage") { if (d.csvs) drawCSVs(d.csvs); }
    else if (d.vswitches) drawVSwitches(d.vswitches);
    return true;
  };
})();


