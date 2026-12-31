// Azure sign-in (Settings) and the unofficial "Azure Local VM 化 (hydration)" tool.
"use strict";

const AZ_RE = { guid: /^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/ };
let azTimer = null;

function azureCard() {
  const inp = (name, ph) => h("input", { name, placeholder: ph || "", autocomplete: "off", spellcheck: "false" });
  const f = h("form", { class: "cfg cfgform", id: "azcfg" });
  const status = h("div", { class: "azstat", id: "az-status" }, "読み込み中…");
  const out = h("pre", { id: "az-result" });
  const btn = (label, fn, id) => h("button", { type: "button", id, onclick: fn }, label);
  f.append(
    h("h4", { class: "fsec" }, "🔑 サインイン状態"), status,
    h("div", { class: "row wide" },
      btn("🌐 ブラウザーでサインイン", () => azAction("signin-browser"), "az-browser"),
      btn("🔢 デバイス コードでサインイン", () => azAction("signin-device"), "az-device"),
      btn("サインアウト", () => azAction("signout"), "az-signout")),
    h("div", { class: "cfgnote wide", id: "az-device-box", hidden: "hidden" }),
    h("h4", { class: "fsec" }, "☁ Azure の接続先"),
    h("div", { class: "cfgnote wide" }, "「ノードから自動検出」は、クラスターのノードで azcmagent (Azure Arc) の情報を読み取ります。手入力も可能です。"),
    h("div", { class: "row wide" }, btn("🔍 ノードから自動検出", azDiscover, "az-discover"), btn("🧹 MOC の記録を確認", () => mocDialog(), "az-moc")),
    h("label", { class: "wide" }, "テナント ID ", inp("tenant", "00000000-0000-0000-0000-000000000000")),
    h("label", { class: "wide" }, "サブスクリプション ID ", inp("subscription", "00000000-0000-0000-0000-000000000000")),
    h("label", {}, "リソース グループ ", inp("resourceGroup", "rg-azurelocal")),
    h("label", {}, "リージョン ", inp("location", "japaneast")),
    h("div", { class: "row" }, btn("保存", azSave, "az-save")),
    out);
  return h("div", { class: "cfgcard", id: "az-card" },
    h("div", { class: "cfghead" }, h("span", { class: "cfgico" }, "☁"),
      h("div", {}, h("h2", {}, "Azure 登録 (Azure Local VM 化・非公式ツール用)"),
        h("p", { class: "hint" }, "Azure Local VM 化 (ハイドレーション) で使う Azure のサインインと接続先です。トークンはメモリ上のみで保存されません。テナント/サブスクリプション/RG/リージョンは azure.json に保存されます (秘密情報なし)。"))),
    f);
}

function azFill(s) {
  const f = $("#azcfg");
  const c = s.config || {};
  for (const k of ["tenant", "subscription", "resourceGroup", "location"]) if (document.activeElement !== f.elements[k]) f.elements[k].value = c[k] || "";
  const st = $("#az-status");
  st.className = "azstat " + (s.signedIn ? "ok" : s.error ? "err" : "");
  st.textContent = s.signedIn ? "✅ サインイン済み: " + s.user : s.pending ? "⏳ サインイン待ち…" : "未サインイン" + (s.error ? " — " + s.error : "");
  const box = $("#az-device-box");
  if (s.pending && s.userCode) {
    box.hidden = false;
    box.replaceChildren(h("b", {}, "デバイス コード: "), h("code", { class: "azcode" }, s.userCode), " ",
      h("a", { href: s.verifyUrl, target: "_blank", rel: "noopener noreferrer" }, s.verifyUrl), h("div", {}, "ブラウザーで上のページを開き、コードを入力してサインインしてください。"));
  } else box.hidden = true;
  $("#az-signout").disabled = !s.signedIn;
}

async function azRefresh() {
  try {
    const s = await api("GET", "/api/azure");
    azFill(s);
    return s;
  } catch (e) { $("#az-status").textContent = "取得失敗: " + e.message; }
}

function azPoll() {
  clearInterval(azTimer);
  azTimer = setInterval(async () => {
    const s = await azRefresh();
    if (!s || !s.pending) clearInterval(azTimer);
  }, 2000);
}

async function azAction(action) {
  const out = $("#az-result");
  try {
    const r = await api("POST", "/api/azure", { action });
    if (action === "signin-browser") { location.href = r.url; return; }
    if (action === "signin-device") { out.textContent = ""; await azRefresh(); azPoll(); return; }
    azFill(r);
  } catch (e) { out.textContent = "エラー: " + e.message; }
}

async function azDiscover() {
  const out = $("#az-result"), f = $("#azcfg");
  out.textContent = "ノードから検出中…";
  try {
    const r = await api("POST", "/api/azure", { action: "discover" });
    f.elements.tenant.value = r.tenantId || r.tenant || "";
    f.elements.subscription.value = r.subscriptionId || r.subscription || "";
    f.elements.resourceGroup.value = r.resourceGroup || "";
    f.elements.location.value = r.location || "";
    out.textContent = "検出しました。内容を確認して「保存」を押してください。" + (r.cluster ? "\nクラスター: " + r.cluster : "");
  } catch (e) { out.textContent = "検出失敗: " + e.message; }
}

async function azSave() {
  const out = $("#az-result"), f = $("#azcfg");
  const config = {};
  for (const k of ["tenant", "subscription", "resourceGroup", "location"]) config[k] = f.elements[k].value.trim();
  try {
    azFill(await api("POST", "/api/azure", { action: "save", config }));
    out.textContent = "保存しました。";
  } catch (e) { out.textContent = "エラー: " + e.message; }
}

function initAzure() {
  const sec = $("#tab-settings");
  if (!sec) return;
  sec.append(azureCard());
  azRefresh().then((s) => { if (s && s.pending) azPoll(); });
}

// Warning popup shown every time the hydration tool is used.
function hydrationWarning() {
  return new Promise((resolve) => {
    const agree = h("input", { type: "checkbox" });
    const go = h("button", { type: "button", disabled: "disabled" }, "理解して続行");
    agree.addEventListener("change", () => { go.disabled = !agree.checked; });
    const dlg = h("dialog", { class: "warndlg" },
      h("h3", {}, "⚠ 非公式ツールの注意"),
      h("div", { class: "warnbody" },
        h("p", {}, h("b", {}, "「Azure Local VM 化」は Microsoft の公式機能ではありません。"), " 個人が作成した VMHydrationToolkit (osamut_microsoft/VMHydrationToolkit) を組み込んだ実験的な機能です。"),
        h("ul", {},
          h("li", {}, "プレビュー API (2026-07-01-preview) を使用しており、仕様変更・サポート対象外です。"),
          h("li", {}, "検証/テスト用途のみ。本番環境の VM には使用しないでください。"),
          h("li", {}, "VM の NIC やネットワーク設定を変更し、通信が一時的に切断される場合があります。"),
          h("li", {}, "Azure 上にリソース (Azure Local VM / NIC 等) が作成・変更されます。"),
          h("li", {}, "実行前に必ずバックアップを取得し、まず「計画のみ」「WhatIf」で内容を確認してください。")),
        h("label", { class: "chk" }, agree, " 上記を理解し、自己責任で使用します")),
      h("div", { class: "row" }, h("button", { type: "button", onclick: () => { dlg.close(); resolve(false); } }, "キャンセル"), go));
    go.addEventListener("click", () => { dlg.close(); resolve(true); });
    dlg.addEventListener("cancel", () => resolve(false));
    dlg.addEventListener("close", () => dlg.remove());
    document.body.append(dlg);
    dlg.showModal();
  });
}

async function hydrateVM(vm) {
  if (!(await hydrationWarning())) return;
  let st, res;
  try {
    st = await api("GET", "/api/azure");
    if (!st.signedIn) { toast("先に設定画面で Azure にサインインしてください", true); showTab("settings"); return; }
    if (!st.config.tenant || !st.config.subscription || !st.config.resourceGroup || !st.config.location) { toast("設定画面で Azure の接続先を保存してください", true); showTab("settings"); return; }
    toast("Azure のリソースを取得中…");
    res = await api("GET", "/api/azure/resources");
  } catch (e) { toast("Azure の情報取得に失敗: " + e.message, true); return; }
  const opts = (a, none) => a && a.length ? a.map((x) => ({ value: x.id, label: `${x.name} (${x.resourceGroup})` })) : [{ value: "", label: none }];
  const warn = (res.warnings || []).join(" / ");
  // The VM lives in the connected cluster, so cluster and custom location are decided, not chosen.
  const connected = String((await api("GET", "/api/config").catch(() => ({}))).cluster || "").split(".")[0].toLowerCase();
  const same = (a, b) => String(a || "").toLowerCase() === String(b || "").toLowerCase();
  const cluster = (res.clusters || []).find((c) => same(c.name, connected)) || (!connected && (res.clusters || []).length === 1 ? res.clusters[0] : null);
  const place = cluster && (res.customLocations || []).find((x) => same(x.clusterId, cluster.id));
  const networks = place ? (res.logicalNetworks || []).filter((x) => same(x.customLocationId, place.id)).sort((a, b) => Number(/infra/i.test(a.name)) - Number(/infra/i.test(b.name))) : [];
  const problem = !cluster ? "接続中のクラスター " + connected + " が、Azure のサブスクリプションに見つかりません" : !place ? "クラスター " + cluster.name + " のカスタムの場所が見つかりません" : "";  const poolsOf = (id) => (networks.find((x) => x.id === id) || {}).pools || [];
  const num = (ip) => /^(\d{1,3}\.){3}\d{1,3}$/.test(ip) ? ip.split(".").reduce((n, x) => n * 256 + Number(x), 0) : NaN;
  const inPool = (ip, pools) => !isNaN(num(ip)) && (!pools.length || pools.some((p) => { const [a, b] = p.split("-"); return num(ip) >= num(a) && num(ip) <= num(b); }));
  const current = (typeof vmIP === "function" ? vmIP(vm) : "").split(/[,\s]+/).find((ip) => !isNaN(num(ip))) || "";
  const inputs = formDialog("Azure Local VM 化 (非公式): " + vm.name, [
    { section: "☁ Azure", key: "clusterId", label: "Azure Local クラスター (自動)", type: "select", readonly: true, options: opts(cluster ? [cluster] : [], "(見つかりません)"), wide: true },
    { key: "customLocationId", label: "カスタムの場所 (自動)", type: "select", readonly: true, options: opts(place ? [place] : [], "(見つかりません)"), wide: true },
    { key: "resourceGroup", label: "登録先のリソース グループ", value: (cluster && cluster.resourceGroup) || st.config.resourceGroup, required: true },
    { key: "machineName", label: "Azure 上のマシン名", value: vm.name, required: true },
    { key: "mode", label: "モード", type: "select", options: [{ value: "plan", label: "計画のみ (何も変更しない)" }, { value: "whatif", label: "WhatIf (変更せず動作確認)" }, { value: "execute", label: "実行 (実際に変更する)" }] },
    { section: "🌐 ネットワーク (NIC は Azure の NIC に置き換わります)", key: "logicalNetworkId", label: "論理ネットワーク", type: "select", options: opts(networks, "(なし)"), wide: true },
    { key: "privateIp", label: "置き換え後の IP アドレス (任意)", wide: true },
    { section: "💾 ストレージ", key: "moveStorage", label: "ディスクがストレージ パスの外にある場合や、古い管理記録が残っている場合は、先にストレージのライブ マイグレーションで移動する (同じボリューム内)", type: "checkbox", value: true, wide: true },
    { key: "cleanFailed", label: "前回失敗した Azure の登録が残っている場合は、削除してからやり直す (念のため VM のバックアップを推奨)", type: "checkbox", value: false, wide: true },
    { section: "🔐 ゲスト OS 資格情報", key: "guestUser", label: "ゲスト管理者ユーザー", value: "Administrator" },
    { key: "guestPassword", label: "ゲスト パスワード", type: "password" },
    { section: "🖥 ホスト接続 (任意・空欄 = このツールを起動したユーザー。毎回入力)", key: "hostUser", label: "ホスト ユーザー" },
    { key: "hostPassword", label: "ホスト パスワード", type: "password" },
    { key: "timeoutSeconds", label: "タイムアウト (秒)", type: "number", min: 60, max: 3600, value: 900 },
    { key: "ack", label: "VM の NIC と IP 設定が変更され、通信が一時的に切れることを理解しました", type: "checkbox", wide: true },
  ], (v) => {
    need(v.clusterId && v.customLocationId, problem + (warn ? " (" + warn + ")" : ""));
    need(v.logicalNetworkId, "論理ネットワークがありません。Azure でこのクラスターの論理ネットワークを作成してください");
    need(!v.privateIp || inPool(v.privateIp, poolsOf(v.logicalNetworkId)), "IP アドレスは論理ネットワークの範囲内で指定してください: " + poolsOf(v.logicalNetworkId).join(", "));
    if (v.mode === "execute") need(v.ack, "実行モードでは確認のチェックが必要です");
    const body = { vmId: vm.id, acknowledged: true, mode: v.mode, resourceGroup: v.resourceGroup, machineName: v.machineName, clusterId: v.clusterId, customLocationId: v.customLocationId,
      logicalNetworkId: v.logicalNetworkId, privateIp: v.privateIp, moveStorage: v.moveStorage, cleanFailed: v.cleanFailed,
      guestUser: v.guestUser, guestPassword: v.guestPassword, hostUser: v.hostUser, hostPassword: v.hostPassword, timeoutSeconds: v.timeoutSeconds || 900 };
    return api("POST", "/api/hydration/run", body).then((r) => hydrationLog(r.runId, vm.name, v.mode), (e) => { throw new Error("開始できませんでした: " + e.message); });
  }, "開始", true);
  // "execute" changes the VM, so it can only be started after the confirmation is checked
  const start = inputs.ack.closest("form").querySelector("button[type=submit]");
  const gate = () => {
    const mode = inputs.mode.value;
    start.textContent = mode === "execute" ? "実行する (変更あり)" : mode === "whatif" ? "WhatIf で確認 (変更なし)" : "計画を確認 (変更なし)";
    start.disabled = mode === "execute" && !inputs.ack.checked;
    start.title = start.disabled ? "下の確認にチェックすると押せます" : "";
    ackBox.hidden = mode !== "execute";
    ackBox.classList.toggle("on", inputs.ack.checked);
    ackHint.textContent = inputs.ack.checked ? "✅ 確認しました。「実行する」を押せます" : "👉 ここにチェックすると「実行する」ボタンが押せます";
  };
  const ackBox = inputs.ack.closest("label"), ackHint = h("small", {});
  ackBox.classList.add("ackbox");
  const ackText = h("span", {}, ackBox.firstChild.textContent, ackHint);
  ackBox.firstChild.replaceWith(ackText);
  const nicNote = h("div", { class: "wide cfgnote prewrap" });
  inputs.privateIp.closest("label").after(nicNote);
  const suggestIp = () => {
    const pools = poolsOf(inputs.logicalNetworkId.value);
    inputs.privateIp.placeholder = "空欄 = 自動割り当て";
    nicNote.textContent = [
      "現在の IP: " + (current || "不明"),
      "IP プール: " + (pools.map((p) => p.replace("-", " 〜 ")).join(" / ") || "不明"),
      "",
      "・空欄の場合: Azure がプールから自動で割り当てます",
      "・指定する場合: プールの範囲内の IP を入力します",
    ].concat(current && !inPool(current, pools) ? ["", "⚠ 現在の IP はプールの範囲外なので、VM の IP は変わります"] : []).join("\n");
  };
  inputs.logicalNetworkId.addEventListener("change", suggestIp);
  suggestIp();
  start.classList.add("primary");
  mocNotice(inputs.machineName.closest("label"));
  if (problem) {
    const line = h("div", { class: "wide formerr" }, "⚠ " + problem + (warn ? " (" + warn + ")" : ""));
    inputs.customLocationId.closest("label").after(line);
  }
  inputs.mode.addEventListener("change", gate);
  inputs.ack.addEventListener("change", gate);
  gate();
}
const MODE_NAME = { plan: "計画のみ", whatif: "WhatIf", execute: "実行" };
const HINTS = [
  [/outside the Azure Local storage paths|not located within any configured container/, "VM のディスクが、Azure Local のストレージ パスの外にあります。「先にストレージのライブ マイグレーションで移動する」にチェックして、もう一度実行してください。"],
  [/leftover MOC disk record named/, "以前の登録のディスク記録が MOC に残っています。「MOC の記録を確認」から削除して、もう一度実行してください。"],
  [/Destination already exists/, "Azure に同じ名前のマシンが残っています (前回失敗した分など)。Azure 上の状態を確認して、整理してから実行してください。"],
  [/Replacement NIC already exists/, "前回作成した Azure の NIC が残っています。VM に接続されていないことを確認して削除してから、もう一度実行してください。"],
  [/already has an Azure NIC/, "この VM は登録済みで、Azure の NIC も接続されています。NIC の置き換えは繰り返せないので、ゲスト OS のネットワーク設定を確認してください。"],
  [/explicitly approve -ConvertDhcpToStatic/, "VM の NIC が DHCP のため、固定 IP への変換が必要です。画面を F5 で再読み込みして、もう一度実行してください。"],
  [/outside the logical network VM IP pool/, "指定した IP アドレスが、論理ネットワークの IP プールの範囲外です。範囲内の IP を指定してください。"],
];

function hydrationLog(id, name, mode) {
  const pre = h("pre", { class: "hydlog" });
  const stat = h("div", { class: "azstat" }, "実行中…");
  const close = h("button", { type: "button", onclick: () => { stop(); dlg.close(); } }, "閉じる");
  const dlg = h("dialog", { class: "warndlg hydrun" }, h("h3", {}, `Azure Local VM 化 (${MODE_NAME[mode] || mode}): ${name}`), stat, pre, h("div", { class: "row" }, close));
  let since = 0, timer = null, done = false;
  const stop = () => { done = true; clearTimeout(timer); };
  const tick = async () => {
    try {
      const v = await api("GET", `/api/hydration/runs/${encodeURIComponent(id)}?since=${since}`);
      if (v.lines && v.lines.length) { pre.append(document.createTextNode(v.lines.join("\n") + "\n")); pre.scrollTop = pre.scrollHeight; }
      since = v.next;
      if (v.status !== "running") {
        stat.className = "azstat " + (v.status === "done" ? "ok" : "err");
        const dry = mode !== "execute";
        stat.textContent = v.status !== "done" ? "❌ 失敗: " + (v.error || "")
          : dry ? "✅ " + (mode === "plan" ? "計画" : "WhatIf ") + "の確認が終わりました。何も変更していません。実際に変更するには、モードで「実行」を選んでください。"
          : "✅ 実行が完了しました" + ((pre.textContent.match(/Azure allocated IPv4 ([\d.]+)/) || [])[1] ? " (VM の新しい IP: " + pre.textContent.match(/Azure allocated IPv4 ([\d.]+)/)[1] + ")" : "");
        const hint = v.status === "done" ? null : HINTS.find(([re]) => re.test(pre.textContent));
        if (hint) stat.after(h("div", { class: "azstat err" }, "💡 " + hint[1]));
        // a failed execution can leave records behind: ask right away
        if (v.status !== "done" && mode === "execute") mocNotice(stat);
        return;
      }
    } catch (e) { stat.textContent = "取得失敗: " + e.message; }
    if (!done) timer = setTimeout(tick, 1500);
  };
  dlg.addEventListener("close", () => { stop(); dlg.remove(); });
  document.body.append(dlg);
  dlg.showModal();
  tick();
}

initAzure();
