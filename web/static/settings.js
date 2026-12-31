/* 仮想マシンの設定: Hyper-V マネージャーと同じ構成 (左に項目、右に詳細)。変更した項目だけを送る。 */
// Reading every setting takes some seconds, so the last result of each VM is kept and shown at once.
const CFG_CACHE = "hvcmVmConfig";
const cfgCache = (() => { try { return JSON.parse(localStorage.getItem(CFG_CACHE)) || {}; } catch (e) { return {}; } })();
const cfgAt = new Map(), cfgReading = new Map();
function readConfig(id, force) {
  if (!force && cfgCache[id] && Date.now() - (cfgAt.get(id) || 0) < 30000) return Promise.resolve(cfgCache[id]);
  if (!force && cfgReading.has(id)) return cfgReading.get(id);
  const p = api("GET", `/api/vms/${encodeURIComponent(id)}/config`).then((c) => {
    if (cfgReading.get(id) !== p) return c; // a newer read is on its way
    cfgCache[id] = c; cfgAt.set(id, Date.now());
    try { localStorage.setItem(CFG_CACHE, JSON.stringify(cfgCache)); } catch (e) {}
    return c;
  }).finally(() => { if (cfgReading.get(id) === p) cfgReading.delete(id); });
  cfgReading.set(id, p);
  return p;
}
// Start reading as soon as the VM menu is built.
const prefetchVMSettings = (vm) => readConfig(vm.id);
// Read the VMs one after another in the background, so that even the first opening is quick.
const cfgAhead = setInterval(async () => {
  const vms = state.data.vms || [];
  if (!vms.length) return;
  clearInterval(cfgAhead);
  for (const v of vms.filter((x) => !x.offline).slice(0, 50)) await readConfig(v.id).catch(() => {});
}, 2000);

// What the VM list already knows, shown until the settings of a VM have been read once.
function partialConfig(vm) {
  const c = vm.cfg || {};
  return { id: vm.id, name: vm.name, node: vm.node, state: vm.state, generation: 2, notes: c.notes || "",
    processor: { count: vm.cpuCount }, memory: { startupMB: c.startupMB || vm.memoryMB, dynamic: !!c.dynamicMemory, minMB: c.minMB || 0, maxMB: c.maxMB || 0 },
    firmware: { boot: [], biosOrder: [] }, security: {}, management: { autoStart: c.autoStart || "Nothing", autoStop: c.autoStop || "Save", checkpointType: "" },
    integration: [], com: [], scsi: [], drives: [], nics: [] };
}
const copyOf = (v) => JSON.parse(JSON.stringify(v));
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const fileName = (p) => (p ? p.slice(p.lastIndexOf("\\") + 1) : "");
const slot = (d) => `${d.controllerType} ${d.number}:${d.location}`;
const INTEGRATION_JA = { "Operating System Shutdown": "オペレーティング システムのシャットダウン", Shutdown: "オペレーティング システムのシャットダウン", "Time Synchronization": "時刻の同期", "Data Exchange": "データ交換", "Key-Value Pair Exchange": "データ交換", Heartbeat: "ハートビート", VSS: "バックアップ (ボリューム スナップショット)", "Backup (volume shadow copy)": "バックアップ (ボリューム スナップショット)", "Guest Service Interface": "ゲスト サービス" };

function vmSettings(vm) {
  const known = cfgCache[vm.id];
  openSettings(vm, known ? { ...known, name: vm.name, node: vm.node, state: vm.state } : partialConfig(vm), !known);
}
// Adds the bookkeeping the editor needs to the settings read from the host.
function draftOf(cfg) {
  const d = copyOf(cfg);
  d.drives.forEach((x) => { x._orig = { controllerType: x.controllerType, number: x.number, location: x.location }; });
  d.addScsi = 0;
  d.removeScsi = [];
  return d;
}

// The change request: only what differs from the settings read from the host.
function settingsChange(orig, d) {
  const c = {};
  if (d.name !== orig.name) c.name = d.name;
  if (d.notes !== orig.notes) c.notes = d.notes;
  for (const g of ["processor", "memory", "security", "management"]) {
    const m = {};
    for (const [k, v] of Object.entries(d[g])) if (!same(v, orig[g][k])) m[k] = v;
    if (g === "memory" && m.dynamic === true) Object.assign(m, { startupMB: d.memory.startupMB, minMB: d.memory.minMB, maxMB: d.memory.maxMB });
    if (Object.keys(m).length) c[g] = m;
  }
  const fw = {};
  for (const k of ["secureBoot", "template", "numLock", "biosOrder"]) if (!same(d.firmware[k], orig.firmware[k])) fw[k] = d.firmware[k];
  if (!same(d.firmware.boot, orig.firmware.boot)) fw.order = d.firmware.boot.map((b) => b.index);
  if (Object.keys(fw).length) c.firmware = fw;
  const services = d.integration.filter((s, i) => s.enabled !== orig.integration[i].enabled);
  if (services.length) c.integration = services;
  const com = d.com.filter((p, i) => p.path !== orig.com[i].path);
  if (com.length) c.com = com;
  if (d.addScsi) c.addScsi = d.addScsi;
  if (d.removeScsi.length) c.removeScsi = d.removeScsi;

  const drives = [], at = (x) => ({ kind: x.kind, controllerType: x.controllerType, number: x.number, location: x.location });
  const extra = (x) => (x.kind === "disk" ? { minIOPS: x.minIOPS || 0, maxIOPS: x.maxIOPS || 0 } : {});
  for (const x of d.drives) {
    const before = x._orig && orig.drives.find((o) => same([o.controllerType, o.number, o.location], [x._orig.controllerType, x._orig.number, x._orig.location]));
    if (x._removed) { if (before) drives.push({ op: "remove", ...at(before) }); continue; }
    if (!before) { drives.push({ op: "add", ...at(x), path: x.path, ...(x.kind === "disk" && (x.minIOPS || x.maxIOPS) ? extra(x) : {}) }); continue; }
    if (!same(at(before), at(x))) { // moved to another position
      drives.push({ op: "remove", ...at(before) }, { op: "add", ...at(x), path: x.path, ...(x.kind === "disk" ? extra(x) : {}) });
      continue;
    }
    const s = {};
    if (x.path !== before.path) s.path = x.path;
    if (x.kind === "disk") for (const k of ["minIOPS", "maxIOPS"]) if ((x[k] || 0) !== (before[k] || 0)) s[k] = x[k] || 0;
    if (Object.keys(s).length) drives.push({ op: "set", ...at(x), ...s });
  }
  if (drives.length) c.drives = drives;

  const nics = [], keys = ["switch", "vlanId", "maxMbps", "minMbps", "mac", "dynamicMac", "vmq", "ipsec", "sriov", "macSpoofing", "dhcpGuard", "routerGuard", "mirroring", "teaming", "deviceNaming", "protected"];
  for (const n of d.nics) {
    const before = orig.nics.find((o) => o.id === n.id);
    if (n._removed) { if (before) nics.push({ op: "remove", id: n.id }); continue; }
    const base = before || NEW_NIC, set = {};
    for (const k of keys) if (!same(n[k], base[k])) set[k] = n[k];
    if (set.dynamicMac === false) set.mac = n.mac;
    if (set.mac !== undefined) set.dynamicMac = n.dynamicMac;
    if (!before) nics.push({ op: "add", set });
    else if (Object.keys(set).length) nics.push({ op: "set", id: n.id, set });
  }
  if (nics.length) c.nics = nics;
  return c;
}
const NEW_NIC = { switch: "", vlanId: 0, maxMbps: 0, minMbps: 0, mac: "", dynamicMac: true, vmq: true, ipsec: true, sriov: false, macSpoofing: false, dhcpGuard: false, routerGuard: false, mirroring: "None", teaming: false, deviceNaming: false, protected: true };

function settingsProblem(d) {
  const m = d.memory;
  if (!d.name.trim()) return "名前を入力してください";
  if (m.dynamic && !(m.minMB <= m.startupMB && m.startupMB <= m.maxMB)) return "メモリは 最小 ≦ 起動 ≦ 最大 にしてください";
  const used = new Set();
  for (const x of d.drives.filter((x) => !x._removed)) {
    if (used.has(slot(x))) return `${slot(x)} に複数のドライブがあります`;
    used.add(slot(x));
    if (x.kind === "disk" && !x.path) return `ハード ドライブ (${slot(x)}) のディスク ファイルを指定してください`;
  }
  for (const n of d.nics.filter((n) => !n._removed && !n.dynamicMac)) if (!/^[0-9a-f]{2}([-:]?[0-9a-f]{2}){5}$/i.test(n.mac)) return "静的 MAC アドレスは 16 進 12 桁で指定してください";
  return "";
}

function openSettings(vm, cfg, partial) {
  let orig = cfg, d = draftOf(cfg), page = "memory";
  let busy = true; // nothing can be changed until the current settings are here
  const gen2 = () => d.generation === 2, off = () => d.state === "Off";
  const nav = h("div", { class: "vmnav" }), body = h("div", { class: "vmbody" }), msg = h("div", { class: "formerr", role: "alert" }), title = h("h3", {});
  const apply = h("button", { type: "button", onclick: () => save(false) }, "適用");
  const ok = h("button", { type: "button", class: "primary", onclick: () => save(true) }, "OK");

  const changed = () => Object.keys(settingsChange(orig, d)).length > 0;
  const status = h("span", { class: "vminfo" });
  const lockAll = (on, text) => { busy = on; body.toggleAttribute("inert", on); ok.disabled = on; apply.disabled = on || !changed(); status.textContent = text || ""; };
  const touch = () => { apply.disabled = busy || !changed(); msg.textContent = ""; drawNav(); };
  const redraw = () => { touch(); drawPage(); };

  async function save(close) {
    const problem = settingsProblem(d);
    if (problem) { msg.textContent = "⚠ " + problem; return; }
    const c = settingsChange(orig, d);
    if (!Object.keys(c).length) { dlg.close(); return; }
    apply.disabled = ok.disabled = true;
    lockAll(true, "適用中…");
    const done = await op("PUT", `/api/vms/${encodeURIComponent(vm.id)}/config`, c, "VM 設定: " + orig.name);
    tree.at = 0; cfgAt.delete(vm.id);
    if (done && close) { dlg.close(); readConfig(vm.id, true).catch(() => {}); return; }
    try { // show what the host has now, also after a partial failure
      status.textContent = "適用後の設定を確認中…";
      const fresh = await readConfig(vm.id, true);
      if (done) { orig = fresh; d = draftOf(fresh); } else { msg.textContent = "⚠ 適用できませんでした。表示されたメッセージを確認し、「再読み込み」で現在の設定を表示してください。"; }
    } catch (e) { msg.textContent = "⚠ 再読み込みできませんでした: " + friendlyErr(e.message); }
    lockAll(false);
    drawNav(); drawPage();
  }
  const load = async (force) => {
    lockAll(true, partial ? "設定を読み込み中…" : "前回の内容を表示中。最新の状態を確認しています…");
    try {
      const fresh = await readConfig(vm.id, force);
      orig = fresh; d = draftOf(fresh); partial = false; msg.textContent = "";
      lockAll(false);
      drawNav(); drawPage();
    } catch (e) { status.textContent = ""; msg.textContent = "⚠ 設定を読み込めませんでした: " + friendlyErr(e.message); }
  };
  const reload = () => load(true);
  /* ---- controls ---- */
  const lock = (el, locked) => { if (locked) el.disabled = true; return el; };
  const row = (label, control, note) => h("label", { class: "vmrow" }, h("span", {}, label), control, note ? h("small", {}, note) : null);
  const num = (o, k, min, max, locked) => { const el = h("input", { type: "number", min, max, oninput: () => { o[k] = Math.max(0, Number(el.value) || 0); touch(); } }); el.value = o[k] ?? 0; return lock(el, locked); };
  const txt = (o, k, locked, placeholder) => { const el = h("input", { type: "text", placeholder: placeholder || "", spellcheck: "false", oninput: () => { o[k] = el.value.trim(); touch(); } }); el.value = o[k] || ""; return lock(el, locked); };
  const sel = (o, k, options, locked, after) => { const el = h("select", { onchange: () => { o[k] = typeof o[k] === "number" ? Number(el.value) : el.value; (after || touch)(); } }, options.map(([v, l]) => h("option", { value: v }, l))); el.value = o[k]; return lock(el, locked); };
  const chk = (o, k, label, locked, after) => { const el = h("input", { type: "checkbox", onchange: () => { o[k] = el.checked; (after || touch)(); } }); el.checked = !!o[k]; lock(el, locked); return h("label", { class: "vmchk" }, el, label); };
  const sect = (name, ...kids) => h("fieldset", {}, h("legend", {}, name), ...kids);
  const offNote = (locked) => (locked ? h("div", { class: "vmnote" }, "🔒 灰色の項目は、仮想マシンの停止中にだけ変更できます。") : null);
  const browse = (o, pick) => h("button", { type: "button", onclick: () => pick((p) => { o.path = p; redraw(); }) }, "参照…");

  /* ---- navigation ---- */
  const nics = () => d.nics.filter((n) => !n._removed);
  const drivesOn = (type, n) => d.drives.filter((x) => !x._removed && x.controllerType === type && x.number === n).sort((a, b) => a.location - b.location);
  const scsiList = () => [...d.scsi.filter((n) => !d.removeScsi.includes(n)), ...Array.from({ length: d.addScsi }, (_, i) => (d.scsi.length ? Math.max(...d.scsi) + 1 : 0) + i)];
  const controllers = () => [...(gen2() ? [] : [["IDE", 0], ["IDE", 1]]), ...scsiList().map((n) => ["SCSI", n])];
  function drawNav() {
    const item = (id, icon, label, sub, level) => h("button", { type: "button", class: "vmitem" + (page === id ? " active" : "") + (level ? " sub" : ""), onclick: () => { page = id; drawNav(); drawPage(); } },
      h("i", {}, icon), h("span", {}, h("b", {}, label), sub ? h("small", {}, sub) : null));
    const items = [h("div", { class: "vmgroup" }, "ハードウェア"), item("add", "➕", "ハードウェアの追加")];
    items.push(item("firmware", "⚙", gen2() ? "ファームウェア" : "BIOS", gen2() ? (d.firmware.boot[0] ? "起動: " + d.firmware.boot[0].label : "") : "起動: " + (d.firmware.biosOrder[0] || "")));
    if (gen2()) items.push(item("security", "🛡", "セキュリティ", d.security.tpm ? "TPM 有効" : d.firmware.secureBoot ? "セキュア ブート有効" : "無効"));
    items.push(item("memory", "🧠", "メモリ", `${d.memory.startupMB} MB${d.memory.dynamic ? " (動的)" : ""}`), item("processor", "🔲", "プロセッサ", `${d.processor.count} 個の仮想プロセッサ`));
    for (const [type, n] of controllers()) {
      items.push(item(`ctl:${type}:${n}`, "🧩", `${type} コントローラー ${n}`));
      for (const x of drivesOn(type, n)) items.push(item("drv:" + d.drives.indexOf(x), x.kind === "dvd" ? "💿" : "💽", x.kind === "dvd" ? "DVD ドライブ" : "ハード ドライブ", fileName(x.path) || "(なし)", true));
    }
    for (const n of nics()) {
      const i = d.nics.indexOf(n);
      items.push(item("nic:" + i, "🌐", "ネットワーク アダプター", n.switch || "未接続"), item("acc:" + i, "⚡", "ハードウェア アクセラレータ", "", true), item("adv:" + i, "🧰", "高度な機能", "", true));
    }
    d.com.forEach((p, i) => items.push(item("com:" + i, "🔌", "COM " + p.number, p.path || "なし")));
    items.push(h("div", { class: "vmgroup" }, "管理"), item("name", "🏷", "名前", d.name), item("integration", "🤝", "統合サービス", `${d.integration.filter((s) => s.enabled).length} 個のサービスが有効`),
      item("checkpoint", "📸", "チェックポイント", d.management.checkpointType), item("paging", "📄", "スマート ページング ファイル"),
      item("autostart", "▶", "自動開始アクション", { Nothing: "何もしない", StartIfRunning: "実行中だった場合は再起動", Start: "常に起動" }[d.management.autoStart]),
      item("autostop", "⏹", "自動停止アクション", { Save: "保存", TurnOff: "電源オフ", ShutDown: "シャットダウン" }[d.management.autoStop]));
    const top = nav.scrollTop;
    // until the first read only what the VM list knows is offered
    if (partial) items.splice(0, items.length, ...items.filter((e) => e.matches(".vmgroup") || /メモリ|プロセッサ|名前|自動開始|自動停止/.test(e.querySelector("b").textContent)), h("div", { class: "vminfo" }, "ほかの項目を読み込み中…"));
    nav.replaceChildren(...items);
    nav.scrollTop = top;
  }

  /* ---- pages ---- */
  function freeSlot(type) {
    for (const [t, n] of controllers()) {
      if (t !== type) continue;
      const used = new Set(drivesOn(t, n).map((x) => x.location));
      for (let l = 0; l < (t === "IDE" ? 2 : 64); l++) if (!used.has(l)) return [n, l];
    }
    return null;
  }
  function addDrive(kind, type, number) {
    let at = number === undefined ? freeSlot(type) : null;
    if (number !== undefined) {
      const used = new Set(drivesOn(type, number).map((x) => x.location));
      for (let l = 0; l < (type === "IDE" ? 2 : 64) && !at; l++) if (!used.has(l)) at = [number, l];
    }
    if (!at) { toast("空いている場所がありません", true); return; }
    d.drives.push({ kind, controllerType: type, number: at[0], location: at[1], path: "", minIOPS: 0, maxIOPS: 0 });
    page = "drv:" + (d.drives.length - 1);
    redraw();
  }
  const newDiskButton = () => h("button", { type: "button", onclick: async () => {
    if (changed() && !(await ask("適用していない変更は破棄されます。続けますか?", { ok: "続ける", danger: false }))) return;
    dlg.close(); addDisk(vm);
  } }, "新しいディスクを作成して接続…");

  function pages() {
    const [kind, a, b] = page.split(":"), p = d.processor, m = d.memory, mg = d.management, locked = !off();
    switch (kind) {
      case "add": {
        const hot = locked && !gen2();
        return ["ハードウェアの追加", offNote(locked), h("p", {}, "追加するデバイスを選んでください。「適用」または「OK」で反映します。"),
          h("div", { class: "vmadd" },
            lock(h("button", { type: "button", onclick: () => { d.addScsi++; redraw(); } }, "🧩 SCSI コントローラー"), locked || scsiList().length >= 4),
            lock(h("button", { type: "button", onclick: () => { d.nics.push({ ...NEW_NIC, id: "", name: "ネットワーク アダプター" }); page = "nic:" + (d.nics.length - 1); redraw(); } }, "🌐 ネットワーク アダプター"), hot),
            h("button", { type: "button", onclick: () => addDrive("disk", "SCSI") }, "💽 ハード ドライブ (SCSI)"),
            h("button", { type: "button", onclick: () => addDrive("dvd", gen2() ? "SCSI" : "IDE") }, "💿 DVD ドライブ")),
          newDiskButton()];
      }
      case "firmware": {
        const f = d.firmware, list = gen2() ? f.boot : f.biosOrder;
        const move = (i, by) => { const j = i + by; if (j < 0 || j >= list.length) return; [list[i], list[j]] = [list[j], list[i]]; redraw(); };
        const order = sect("スタートアップ順序", h("ol", { class: "vmboot" }, list.map((e, i) => h("li", {}, h("span", {}, gen2() ? `${{ Network: "🌐", Drive: "💽", File: "📄" }[e.type] || "•"} ${e.label}` : e),
          lock(h("button", { type: "button", title: "上へ", onclick: () => move(i, -1) }, "▲"), locked || i === 0), lock(h("button", { type: "button", title: "下へ", onclick: () => move(i, 1) }, "▼"), locked || i === list.length - 1)))));
        return [gen2() ? "ファームウェア" : "BIOS", offNote(locked), order, gen2() ? null : chk(f, "numLock", "起動時に NumLock を有効にする", locked)];
      }
      case "security":
        return ["セキュリティ", offNote(locked),
          sect("セキュア ブート", chk(d.firmware, "secureBoot", "セキュア ブートを有効にする", locked, redraw),
            row("テンプレート", sel(d.firmware, "template", [["MicrosoftWindows", "Microsoft Windows"], ["MicrosoftUEFICertificateAuthority", "Microsoft UEFI 証明機関 (Linux)"], ["OpenSourceShieldedVM", "オープンソースのシールドされた VM"]], locked || !d.firmware.secureBoot))),
          sect("暗号化のサポート", chk(d.security, "tpm", "トラステッド プラットフォーム モジュールを有効にする", locked, redraw), chk(d.security, "encrypt", "状態と仮想マシンの移行トラフィックを暗号化する", locked))];
      case "memory":
        return ["メモリ", offNote(locked),
          row("起動 RAM (MB)", num(m, "startupMB", 32, 12582912, locked && m.dynamic)),
          sect("動的メモリ", chk(m, "dynamic", "動的メモリを有効にする", locked, redraw),
            row("最小 RAM (MB)", num(m, "minMB", 32, 12582912, !m.dynamic), "実行中は減らすことだけできます"),
            row("最大 RAM (MB)", num(m, "maxMB", 32, 12582912, !m.dynamic), "実行中は増やすことだけできます"),
            row("メモリ バッファー (%)", num(m, "buffer", 5, 2000, !m.dynamic))),
          sect("メモリの重み", row("優先度 (0 低 ～ 100 高)", num(m, "priority", 0, 100)))];
      case "processor":
        return ["プロセッサ", offNote(locked),
          row("仮想プロセッサの数", num(p, "count", 1, 2048, locked)),
          sect("リソースの制御", row("仮想マシンの予約 (%)", num(p, "reserve", 0, 100)), row("仮想マシンの限度 (%)", num(p, "limit", 0, 100)), row("相対的な重み", num(p, "weight", 1, 10000))),
          sect("互換性", chk(p, "compatibility", "プロセッサ バージョンが異なる物理コンピューターへ移行する (互換性モード)", locked)),
          sect("仮想化", chk(p, "nested", "入れ子になった仮想化を有効にする", locked)),
          sect("NUMA", row("NUMA ノードあたりの最大プロセッサ数", num(p, "numaMax", 1, 2048, locked)))];
      case "ctl": {
        const n = Number(b), used = drivesOn(a, n).length;
        return [`${a} コントローラー ${n}`, offNote(locked && a === "IDE"),
          h("p", {}, `接続中のドライブ: ${used} 台`),
          h("div", { class: "vmadd" },
            lock(h("button", { type: "button", onclick: () => addDrive("disk", a, n) }, "💽 ハード ドライブを追加"), a === "IDE" && locked),
            lock(h("button", { type: "button", onclick: () => addDrive("dvd", a, n) }, "💿 DVD ドライブを追加"), a === "IDE" && locked)),
          a === "SCSI" ? lock(h("button", { type: "button", class: "danger", onclick: () => { if (d.scsi.includes(n) && !d.removeScsi.includes(n)) d.removeScsi.push(n); else d.addScsi--; page = "add"; redraw(); } }, "このコントローラーを削除"), locked || used > 0) : null];
      }
      case "drv": {
        const x = d.drives[Number(a)];
        if (!x || x._removed) return ["ドライブ", h("p", {}, "削除します。")];
        const frozen = x.controllerType === "IDE" && locked && x.kind === "disk";
        const place = { at: `${x.controllerType}:${x.number}` }, loc = { location: x.location };
        const where = row("コントローラー", sel(place, "at", controllers().map(([t, n]) => [`${t}:${n}`, `${t} コントローラー ${n}`]), locked, () => { const [t, n] = place.at.split(":"); x.controllerType = t; x.number = Number(n); redraw(); }));
        const location = row("場所", sel(loc, "location", Array.from({ length: x.controllerType === "IDE" ? 2 : 64 }, (_, i) => [i, String(i)]), locked, () => { x.location = loc.location; redraw(); }));
        const media = x.kind === "dvd"
          ? sect("メディア", row("イメージ ファイル (.iso)", h("div", { class: "browserow" }, txt(x, "path", false, "なし"), browse(x, (set) => pickFile(d.node, set)))),
            h("button", { type: "button", onclick: () => { x.path = ""; redraw(); } }, "取り出す (メディアなし)"))
          : sect("メディア", row("仮想ハード ディスク (.vhd / .vhdx)", h("div", { class: "browserow" }, txt(x, "path", frozen), lock(browse(x, (set) => pickDisk(x.path ? x.path.slice(0, x.path.lastIndexOf("\\")) : "", set)), frozen))),
            x.vhdType ? h("div", { class: "vminfo" }, `${x.format} / ${x.vhdType === "Dynamic" ? "可変" : x.vhdType === "Fixed" ? "固定" : x.vhdType}・最大 ${x.sizeGB} GB・現在のファイル ${x.fileGB} GB`) : null, newDiskButton());
        return [x.kind === "dvd" ? "DVD ドライブ" : "ハード ドライブ", offNote(locked), where, location, media,
          x.kind === "disk" ? sect("サービスの品質 (0 = 制限なし)", row("最小 IOPS", num(x, "minIOPS", 0, 1000000000)), row("最大 IOPS", num(x, "maxIOPS", 0, 1000000000))) : null,
          lock(h("button", { type: "button", class: "danger", onclick: () => { if (x._orig) x._removed = true; else d.drives.splice(Number(a), 1); page = `ctl:${x.controllerType}:${x.number}`; redraw(); } }, "このドライブを削除 (ファイルは残ります)"), x.controllerType === "IDE" && locked)];
      }
      case "nic": case "acc": case "adv": {
        const n = d.nics[Number(a)];
        if (!n || n._removed) return ["ネットワーク アダプター", h("p", {}, "削除します。")];
        if (kind === "acc") return ["ハードウェア アクセラレータ",
          sect("仮想マシン キュー", chk(n, "vmq", "仮想マシン キューを有効にする")), sect("IPsec タスク オフロード", chk(n, "ipsec", "IPsec タスク オフロードを有効にする")), sect("シングルルート I/O 仮想化", chk(n, "sriov", "SR-IOV を有効にする"))];
        if (kind === "adv") return ["高度な機能",
          sect("MAC アドレス", chk(n, "dynamicMac", "動的 (自動割り当て)", locked, redraw), row("静的 MAC アドレス", txt(n, "mac", locked || n.dynamicMac, "00155D000000")), h("small", { class: "vminfo" }, "静的から動的に戻した場合、停止中の VM では次の起動後に「動的」と表示されます。"), chk(n, "macSpoofing", "MAC アドレスのスプーフィングを有効にする")),
          sect("ガード", chk(n, "dhcpGuard", "DHCP ガードを有効にする"), chk(n, "routerGuard", "ルーター アドバタイズ ガードを有効にする")),
          sect("保護されたネットワーク", chk(n, "protected", "保護されたネットワーク (切断時に別のノードへ移動する)")),
          sect("ポート ミラーリング", row("ミラーリング モード", sel(n, "mirroring", [["None", "なし"], ["Source", "ソース"], ["Destination", "宛先"]]))),
          sect("その他", chk(n, "teaming", "NIC チーミングを有効にする"), chk(n, "deviceNaming", "デバイスの名前付けを有効にする"))];
        const switches = [...new Set((state.data.vswitches || []).filter((s) => s.node === d.node).map((s) => s.name))];
        if (n.switch && !switches.includes(n.switch)) switches.push(n.switch);
        const vlan = { on: n.vlanId > 0 };
        return ["ネットワーク アダプター", offNote(locked && !gen2()),
          row("仮想スイッチ", sel(n, "switch", [["", "未接続"], ...switches.map((s) => [s, s])])),
          n.ips ? h("div", { class: "vminfo" }, "IP アドレス: " + n.ips) : null,
          n.sdn ? h("div", { class: "vmnote" }, "このアダプターは SDN で管理されています。VLAN は SDN 側で設定します。") : sect("VLAN ID", chk(vlan, "on", "仮想 LAN ID を有効にする", false, () => { n.vlanId = vlan.on ? n.vlanId || 1 : 0; redraw(); }), row("VLAN ID", num(n, "vlanId", 0, 4094, !vlan.on))),
          sect("帯域幅管理 (0 = 制限なし)", row("最小帯域幅 (Mbps)", num(n, "minMbps", 0, 1000000)), row("最大帯域幅 (Mbps)", num(n, "maxMbps", 0, 1000000))),
          lock(h("button", { type: "button", class: "danger", onclick: () => { if (n.id) n._removed = true; else d.nics.splice(Number(a), 1); page = "add"; redraw(); } }, "このアダプターを削除"), locked && !gen2())];
      }
      case "com": {
        const c = d.com[Number(a)];
        return ["COM " + c.number, row("名前付きパイプ (空欄 = なし)", txt(c, "path", false, "\\\\.\\pipe\\mypipe"))];
      }
      case "name": {
        const notes = h("textarea", { rows: "6", oninput: () => { d.notes = notes.value; touch(); } });
        notes.value = d.notes;
        return ["名前", row("仮想マシン名 (クラスターの役割名も変わります)", txt(d, "name")), row("メモ", notes), h("div", { class: "vminfo" }, `第 ${d.generation} 世代・${d.node}・${JA[d.state] || d.state}`)];
      }
      case "integration":
        return ["統合サービス", sect("提供するサービス", d.integration.map((s) => chk(s, "enabled", INTEGRATION_JA[s.name] || s.name)))];
      case "checkpoint":
        return ["チェックポイント",
          sect("チェックポイントの種類", row("種類", sel(mg, "checkpointType", [["Disabled", "無効"], ["Production", "運用 (失敗時は標準)"], ["ProductionOnly", "運用のみ"], ["Standard", "標準"]])),
            chk(mg, "automaticCheckpoints", "自動チェックポイントを使用する")),
          sect("保存場所", row("フォルダー", txt(mg, "checkpointPath"), "チェックポイントがある間は変更できません"))];
      case "paging":
        return ["スマート ページング ファイル", offNote(locked), row("保存場所", txt(mg, "smartPagingPath", locked))];
      case "autostart":
        return ["自動開始アクション", row("物理コンピューターの起動時", sel(mg, "autoStart", [["Nothing", "何もしない"], ["StartIfRunning", "サービス停止時に実行中だった場合は自動的に起動する"], ["Start", "常に自動的に起動する"]])),
          row("開始の遅延 (秒)", num(mg, "autoStartDelay", 0, 999999999)), h("div", { class: "vmnote" }, "クラスターに登録された VM の起動は、クラスターが管理します。")];
      case "autostop":
        return ["自動停止アクション", offNote(locked), row("物理コンピューターのシャットダウン時", sel(mg, "autoStop", [["Save", "仮想マシンの状態を保存する"], ["TurnOff", "仮想マシンの電源を切る"], ["ShutDown", "ゲスト オペレーティング システムをシャットダウンする"]], locked))];
    }
    return [""];
  }
  function drawPage() {
    const [head, ...kids] = pages();
    const top = body.scrollTop;
    body.replaceChildren(h("h4", {}, head), ...kids.flat().filter(Boolean));
    body.scrollTop = top;
    title.textContent = `仮想マシンの設定: ${orig.name} (${JA[d.state] || d.state}・${d.node})`;
  }

  const close = async () => { if (!changed() || (await ask("適用していない変更は破棄されます。閉じますか?", { ok: "破棄して閉じる" }))) dlg.close(); };
  const dlg = h("dialog", { class: "vmset" }, title, h("div", { class: "vmmain" }, nav, body), msg,
    h("div", { class: "vmfoot" }, h("button", { type: "button", onclick: reload }, "↻ 再読み込み"), status, h("span", {}), ok, h("button", { type: "button", onclick: close }, "キャンセル"), apply));
  dlg.addEventListener("cancel", (e) => { e.preventDefault(); close(); });
  dlg.addEventListener("close", () => dlg.remove());
  document.body.append(dlg);
  dlg.showModal();
  drawNav();
  drawPage();
  load(false);
}
