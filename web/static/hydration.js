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
    h("div", { class: "row wide" }, btn("🔍 ノードから自動検出", azDiscover, "az-discover")),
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
          h("li", {}, "プレビュー API (2026-04-01-preview) を使用しており、仕様変更・サポート対象外です。"),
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
  formDialog("Azure Local VM 化 (非公式): " + vm.name, [
    { section: "☁ Azure", key: "clusterId", label: "Azure Local クラスター", type: "select", options: opts(res.clusters, "(見つかりません)"), wide: true },
    { key: "customLocationId", label: "カスタムの場所", type: "select", options: opts(res.customLocations, "(見つかりません)"), wide: true },
    { key: "machineName", label: "Azure 上のマシン名", value: vm.name, required: true },
    { key: "mode", label: "モード", type: "select", options: [{ value: "plan", label: "計画のみ (何も変更しない)" }, { value: "whatif", label: "WhatIf (変更せず動作確認)" }, { value: "execute", label: "実行 (実際に変更する)" }] },
    { section: "🌐 ネットワーク", key: "replaceNic", label: "NIC を Azure の論理ネットワークへ置き換える", type: "checkbox", value: true, wide: true },
    { key: "logicalNetworkId", label: "論理ネットワーク", type: "select", options: opts(res.logicalNetworks, "(なし)"), wide: true },
    { key: "convertDhcp", label: "DHCP の IP を静的 IP に変換する", type: "checkbox", wide: true },
    { section: "🔐 ゲスト OS 資格情報", key: "guestUser", label: "ゲスト管理者ユーザー", value: "Administrator" },
    { key: "guestPassword", label: "ゲスト パスワード", type: "password" },
    { section: "🖥 ホスト接続 (任意・空欄 = 接続設定を使用)", key: "hostUser", label: "ホスト ユーザー" },
    { key: "hostPassword", label: "ホスト パスワード", type: "password" },
    { key: "timeoutSeconds", label: "タイムアウト (秒)", type: "number", min: 60, max: 3600, value: 900 },
    { key: "ack", label: "実行モードでは VM / ネットワークが変更され通信が切れることを理解した", type: "checkbox", wide: true },
  ], async (v) => {
    need(v.clusterId && v.customLocationId, "クラスターとカスタムの場所を選択してください" + (warn ? " (" + warn + ")" : ""));
    if (v.mode === "execute") need(v.ack, "実行モードでは確認のチェックが必要です");
    const body = { vmId: vm.id, acknowledged: true, mode: v.mode, machineName: v.machineName, clusterId: v.clusterId, customLocationId: v.customLocationId,
      replaceNic: v.replaceNic, logicalNetworkId: v.replaceNic ? v.logicalNetworkId : "", convertDhcp: v.convertDhcp,
      guestUser: v.guestUser, guestPassword: v.guestPassword, hostUser: v.hostUser, hostPassword: v.hostPassword, timeoutSeconds: v.timeoutSeconds || 900 };
    api("POST", "/api/hydration/run", body).then((r) => hydrationLog(r.runId, vm.name, v.mode)).catch((e) => toast("開始失敗: " + e.message, true));
  }, "開始");
}

function hydrationLog(id, name, mode) {
  const pre = h("pre", { class: "hydlog" });
  const stat = h("div", { class: "azstat" }, "実行中…");
  const close = h("button", { type: "button", onclick: () => { stop(); dlg.close(); } }, "閉じる");
  const dlg = h("dialog", { class: "warndlg" }, h("h3", {}, `Azure Local VM 化 (${mode}): ${name}`), stat, pre, h("div", { class: "row" }, close));
  let since = 0, timer = null, done = false;
  const stop = () => { done = true; clearTimeout(timer); };
  const tick = async () => {
    try {
      const v = await api("GET", `/api/hydration/runs/${encodeURIComponent(id)}?since=${since}`);
      if (v.lines && v.lines.length) { pre.append(document.createTextNode(v.lines.join("\n") + "\n")); pre.scrollTop = pre.scrollHeight; }
      since = v.next;
      if (v.status !== "running") {
        stat.className = "azstat " + (v.status === "done" ? "ok" : "err");
        stat.textContent = v.status === "done" ? "✅ 完了" : "❌ 失敗: " + (v.error || "");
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
