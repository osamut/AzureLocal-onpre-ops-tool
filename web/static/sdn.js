const sp = (s) => s.properties || s;
const sname = (s) => s.resourceId || s.name || "?";
const refName = (x) => { const v = x && (x.resourceRef || x); return typeof v === "string" ? v.split("/").pop() : ""; };
const clone = (o) => JSON.parse(JSON.stringify(o));
const del = async (kind, r) => { if (await ask(`${r.id} を削除しますか?`)) op("DELETE", `/api/sdn/${kind}/${encodeURIComponent(r.id)}`, null, `削除: ${r.id}`); };
const put = (kind, r, label) => op("PUT", `/api/sdn/${kind}/${encodeURIComponent(r.id)}`, r, label);
const nsgIDs = () => (state.data["sdn/nsgs"] || []).map((r) => r.id);

/* ネットワークに接続中の VM 一覧 */
function vmChips(list, withSub) {
  if (!perfReady()) return h("div", { class: "vmlist" }, h("b", {}, "接続中の仮想マシン"), h("span", { class: "muted" }, "取得中…"));
  return h("div", { class: "vmlist" }, h("b", {}, `接続中の仮想マシン (${list.length})`),
    list.length ? list.map((x) => h("span", { class: "chip" + (x.vm.state === "Running" ? "" : " off"), title: `${x.vm.node} / ${x.ip || "-"}` }, "🖥 " + vmLabel(x.vm) + (withSub && x.sub ? ` (${x.sub})` : "") + (x.ip ? " " + x.ip : ""))) : h("span", { class: "muted" }, "なし"));
}
const perfReady = () => Object.keys(perf).length > 0 || (state.data.vms || []).length === 0;
function vmsWhere(match) {
  const out = [];
  for (const vm of state.data.vms || []) for (const n of perf[vm.id]?.nics || []) if (match(n)) { out.push({ vm, sub: n.subnet ? n.subnet.split(" (")[0] : "", ip: n.ips }); break; }
  return out;
}
const vmsOfNet = (id) => vmsWhere((n) => n.network === id);
const vmsOfProvider = (id) => {
  const ids = new Set((state.data["sdn/virtualnetworks"] || []).filter((v) => refName(v.logicalNetwork) === id).map((v) => v.id));
  return vmsWhere((n) => ids.has(n.network)).map((x, i, a) => x);
};
function redrawSDN() {
  for (const k of ["virtualnetworks", "logicalnetworks", "loadbalancers"]) if (state.data["sdn/" + k] && $("#sdn-kinds")) renderSDN(k, state.data["sdn/" + k]);
}

function sdnCard(r, kind, meta, cols, rows, addLabel, onAdd, extra) {
  return h("div", { class: "card" },
    h("div", { class: "card-h" }, h("b", {}, r.id), " ", meta,
      h("span", { class: "act" },
        onAdd ? h("button", { onclick: onAdd }, addLabel) : null, " ",
        h("button", { onclick: () => edit(kind, r, false) }, "JSON"), " ",
        h("button", { class: "danger", onclick: () => del(kind, r) }, "削除"))),
    rows.length ? table(cols, rows, (x) => x) : h("div", { class: "empty" }, "サブネットがありません"), extra || null);
}

function subnetRow(i, cells, onEdit, onDel) {
  return h("tr", {}, h("td", {}, `サブネット ${i + 1}`), cells.map((c) => h("td", {}, c)),
    h("td", { class: "act" }, h("button", { onclick: onEdit }, "編集"), " ", h("button", { class: "danger", onclick: onDel }, "削除")));
}

function vnetCard(r) {
  const prefixes = (r.addressSpace && r.addressSpace.addressPrefixes) || [];
  const subs = r.subnets || [];
  const rows = subs.map((s, i) => subnetRow(i, [sname(s), sp(s).addressPrefix || "", refName(sp(s).accessControlList) || "-"],
    () => vnetSubnetForm(r, i), async () => { if (await ask(`サブネット ${sname(s)} を削除しますか?`)) { const n = clone(r); n.subnets.splice(i, 1); put("virtualnetworks", n, `サブネット削除: ${sname(s)}`); } }));
  const edit_ = () => formDialog(`仮想ネットワークの編集: ${r.id}`, [
    { key: "name", label: "名前", value: r.id, readonly: true },
    { key: "prefix", label: "アドレス空間 (カンマ区切り)", required: true, value: prefixes.join(", ") },
  ], (v) => { const n = clone(r); n.addressSpace = { ...(n.addressSpace || {}), addressPrefixes: v.prefix.split(",").map((x) => x.trim()).filter(Boolean) }; put("virtualnetworks", n, `更新: ${r.id}`); }, "保存");
  const c = sdnCard(r, "virtualnetworks", h("span", { class: "meta" }, `アドレス空間: ${prefixes.join(", ") || "-"} · プロバイダーネットワーク: ${refName(r.logicalNetwork) || "-"} `, h("button", { onclick: edit_ }, "編集")),
    ["#", "サブネット", "プレフィックス", "NSG", ""], rows, "+ サブネット", () => vnetSubnetForm(r, -1), vmChips(vmsOfNet(r.id), true));
  return c;
}

function vnetSubnetForm(r, idx) {
  const cur = idx >= 0 ? r.subnets[idx] : null;
  const nsgs = ["", ...nsgIDs()].map((x) => ({ value: x, label: x || "(なし)" }));
  formDialog(cur ? `サブネットの編集: ${sname(cur)}` : `サブネットの追加: ${r.id}`, [
    { key: "name", label: "サブネット名", required: true, value: cur ? sname(cur) : `subnet${(r.subnets || []).length + 1}`, readonly: !!cur },
    { key: "prefix", label: "サブネットプレフィックス", required: true, placeholder: "192.168.2.0/24", value: cur ? sp(cur).addressPrefix : "" },
    { key: "nsg", label: "ネットワークセキュリティグループ", type: "select", options: nsgs, value: cur ? refName(sp(cur).accessControlList) : "" },
  ], (v) => {
    need(v.name && v.prefix, "名前とプレフィックスは必須です");
    const n = clone(r);
    n.subnets = n.subnets || [];
    if (!cur && n.subnets.some((s) => sname(s) === v.name)) throw new Error("同じ名前のサブネットが既にあります");
    const props = cur ? sp(n.subnets[idx]) : {};
    props.addressPrefix = v.prefix;
    if (v.nsg) props.accessControlList = { resourceRef: "/accessControlLists/" + v.nsg }; else delete props.accessControlList;
    if (cur) n.subnets[idx] = { ...n.subnets[idx], properties: props };
    else n.subnets.push({ resourceId: v.name, properties: props });
    put("virtualnetworks", n, `サブネット${cur ? "更新" : "追加"}: ${v.name}`);
  }, cur ? "保存" : "追加");
}

function lnCard(r) {
  const subs = r.subnets || [];
  const hnv = !!r.networkVirtualizationEnabled;
  const rows = subs.map((s, i) => subnetRow(i, [sname(s), sp(s).vlanID != null ? sp(s).vlanID : sp(s).vlanId, sp(s).addressPrefix || "", (sp(s).defaultGateways || []).join(", ") || "-"],
    () => lnSubnetForm(r, i), async () => { if (await ask(`サブネット ${sname(s)} を削除しますか?`)) { const n = clone(r); n.subnets.splice(i, 1); put("logicalnetworks", n, `サブネット削除: ${sname(s)}`); } }));
  return sdnCard(r, "logicalnetworks", h("span", { class: "meta" }, hnv ? "種類: HNV プロバイダーネットワーク (オーバーレイ)" : "種類: オーバーレイなし VLAN ネットワーク"),
    ["#", "サブネット", "VLAN ID", "プレフィックス", "ゲートウェイ", ""], rows, "+ サブネット", () => lnSubnetForm(r, -1), vmChips(hnv ? vmsOfProvider(r.id) : vmsOfNet(r.id), true));
}

function lnSubnetForm(r, idx) {
  const cur = idx >= 0 ? r.subnets[idx] : null;
  formDialog(cur ? `サブネットの編集: ${sname(cur)}` : `サブネットの追加: ${r.id}`, [
    { key: "name", label: "サブネット名", required: true, value: cur ? sname(cur) : `${r.id}-subnet${(r.subnets || []).length + 1}`, readonly: !!cur },
    { key: "vlan", label: "VLAN ID", type: "number", min: 0, max: 4094, required: true, value: cur ? (sp(cur).vlanID != null ? sp(cur).vlanID : sp(cur).vlanId) : 0 },
    { key: "prefix", label: "アドレスプレフィックス", required: true, placeholder: "10.1.44.0/24", value: cur ? sp(cur).addressPrefix : "" },
    { key: "gw", label: "デフォルトゲートウェイ", value: cur ? (sp(cur).defaultGateways || [])[0] || "" : "" },
  ], (v) => {
    need(v.name && v.prefix && v.vlan != null, "名前、VLAN ID、プレフィックスは必須です");
    const n = clone(r);
    n.subnets = n.subnets || [];
    if (!cur && n.subnets.some((s) => sname(s) === v.name)) throw new Error("同じ名前のサブネットが既にあります");
    const props = cur ? sp(n.subnets[idx]) : {};
    Object.assign(props, { addressPrefix: v.prefix, vlanID: v.vlan, defaultGateways: v.gw ? [v.gw] : [] });
    if (cur) n.subnets[idx] = { ...n.subnets[idx], properties: props };
    else n.subnets.push({ resourceId: v.name, properties: props });
    put("logicalnetworks", n, `サブネット${cur ? "更新" : "追加"}: ${v.name}`);
  }, cur ? "保存" : "追加");
}

function nsgCard(r) {
  const rules = r.aclRules || [];
  const rows = rules.map((x, i) => h("tr", {}, h("td", {}, `ルール ${i + 1}`), [sname(x), sp(x).priority, sp(x).type, sp(x).action, sp(x).protocol,
    `${sp(x).sourceAddressPrefix || "*"} → ${sp(x).destinationAddressPrefix || "*"}:${sp(x).destinationPortRange || "*"}`].map((c) => h("td", {}, c)),
    h("td", { class: "act" }, h("button", { class: "danger", onclick: async () => { if (await ask(`ルール ${sname(x)} を削除しますか?`)) { const n = clone(r); n.aclRules.splice(i, 1); put("nsgs", n, `ルール削除: ${sname(x)}`); } } }, "削除"))));
  return sdnCard(r, "nsgs", h("span", { class: "meta" }, `${rules.length} 件のルール`),
    ["#", "ルール", "優先度", "方向", "動作", "プロトコル", "送信元 → 宛先"].concat([""]), rows, "+ ルール", () => nsgRuleForm(r));
}

function nsgRuleForm(r) {
  const f = nsgRuleFields(`rule${(r.aclRules || []).length + 1}`);
  formDialog(`ルールの追加: ${r.id}`, f, (v) => {
    need(v.rule, "ルール名は必須です");
    const n = clone(r);
    n.aclRules = n.aclRules || [];
    if (n.aclRules.some((x) => sname(x) === v.rule)) throw new Error("同じ名前のルールが既にあります");
    n.aclRules.push(nsgRule(v));
    put("nsgs", n, `ルール追加: ${v.rule}`);
  }, "Add");
}

function renderSDN(kind, d) {
  if (kind === "logicalnetworks") {
    const fill = (id, list) => { const b = $("#" + id); if (b) b.replaceChildren(list.length ? h("div", {}, list.map(lnCard)) : h("div", { class: "empty" }, "項目がありません")); };
    fill("sdn-vlan", (d || []).filter((r) => !r.networkVirtualizationEnabled));
    fill("sdn-logicalnetworks", (d || []).filter((r) => r.networkVirtualizationEnabled));
    return;
  }
  const box = $("#sdn-" + kind);
  if (!box) return;
  const cards = { virtualnetworks: vnetCard, nsgs: nsgCard }[kind];
  if (cards) {
    box.replaceChildren(d && d.length ? h("div", {}, d.map(cards)) : h("div", { class: "empty" }, "項目がありません"));
    return;
  }
  box.replaceChildren(table(["ID", "定義", ...(kind === "loadbalancers" ? ["バックエンドの仮想マシン"] : []), "操作"], d, (r) =>
    h("tr", {}, h("td", {}, r.id), h("td", {}, h("pre", {}, JSON.stringify(strip(r), null, 1))), ...(kind === "loadbalancers" ? [h("td", {}, lbVMs(r))] : []),
      h("td", { class: "act" },
        h("button", { onclick: () => edit(kind, r, false) }, "編集"), " ",
        h("button", { class: "danger", onclick: () => del(kind, r) }, "削除")))));
}
function lbVMs(r) {
  if (!perfReady()) return h("span", { class: "muted" }, "取得中…");
  const ips = new Set(JSON.stringify(strip(r)).match(/\b\d{1,3}(?:\.\d{1,3}){3}\b/g) || []);
  const list = vmsWhere((n) => String(n.ips || "").split(/[,\s]+/).some((i) => ips.has(i)));
  return list.length ? list.map((x) => h("span", { class: "chip" }, "🖥 " + vmLabel(x.vm) + " " + x.ip)) : h("span", { class: "muted" }, "なし");
}
const strip = (r) => { const c = { ...r }; delete c.id; return c; };
const lnIDs = (hnvOnly) => (state.data["sdn/logicalnetworks"] || []).filter((r) => !hnvOnly || r.networkVirtualizationEnabled).map((r) => r.id);

const nsgRuleFields = (name) => [
  { key: "rule", label: "ルール名", required: true, value: name },
  { key: "priority", label: "優先度", type: "number", min: 101, max: 65000, value: 1000, required: true },
  { key: "direction", label: "方向", type: "select", options: [{ value: "Inbound", label: "受信 (Inbound)" }, { value: "Outbound", label: "送信 (Outbound)" }] },
  { key: "action", label: "動作", type: "select", options: [{ value: "Allow", label: "許可 (Allow)" }, { value: "Deny", label: "拒否 (Deny)" }] },
  { key: "protocol", label: "プロトコル", type: "select", options: ["TCP", "UDP", "All"] },
  { key: "src", label: "送信元プレフィックス", value: "*" },
  { key: "dst", label: "宛先プレフィックス", value: "*" },
  { key: "port", label: "宛先ポート / 範囲", placeholder: "443 または 0-65535", value: "443" },
];
const nsgRule = (v) => ({ resourceId: v.rule, properties: { protocol: v.protocol, type: v.direction, action: v.action,
  priority: v.priority, sourceAddressPrefix: v.src || "*", destinationAddressPrefix: v.dst || "*",
  sourcePortRange: "0-65535", destinationPortRange: v.port || "0-65535", logging: "Enabled" } });
const lnBuild = (v, hnv) => {
  need(v.name && v.prefix && v.vlanId != null, "名前、VLAN ID、アドレスプレフィックスは必須です");
  return { id: v.name, networkVirtualizationEnabled: hnv,
    subnets: [{ resourceId: v.name + "-subnet1", properties: { addressPrefix: v.prefix, vlanID: v.vlanId, defaultGateways: v.gateway ? [v.gateway] : [] } }] };
};
const lnFields = () => [
  { key: "name", label: "名前", required: true, placeholder: "vlan100" },
  { key: "vlanId", label: "VLAN ID", type: "number", min: 0, max: 4094, required: true, value: 0 },
  { key: "prefix", label: "アドレスプレフィックス", required: true, placeholder: "10.1.44.0/24" },
  { key: "gateway", label: "デフォルトゲートウェイ", placeholder: "10.1.44.1" },
];

const SDN_FORMS = {
  vlan: () => ({
    title: "VLAN ネットワークの作成 (タグ VLAN のみ・オーバーレイなし)",
    fields: lnFields(),
    build: (v) => lnBuild(v, false),
  }),
  logicalnetworks: () => ({
    title: "HNV プロバイダーネットワークの作成",
    fields: lnFields(),
    build: (v) => lnBuild(v, true),
  }),
  virtualnetworks: () => ({
    title: "仮想ネットワークの作成 (オーバーレイ)",
    fields: [
      { key: "name", label: "名前", required: true, placeholder: "vnet1" },
      { key: "prefix", label: "アドレス空間", required: true, placeholder: "192.168.0.0/16" },
      { key: "subnet", label: "最初のサブネット名", required: true, value: "subnet1" },
      { key: "subnetPrefix", label: "最初のサブネットのプレフィックス", required: true, placeholder: "192.168.1.0/24" },
      { key: "ln", label: "HNV プロバイダーネットワーク", type: "select", options: lnIDs(true) },
    ],
    build: (v) => {
      need(v.name && v.prefix && v.subnet && v.subnetPrefix, "名前、アドレス空間、サブネットは必須です");
      need(v.ln, "先に HNV プロバイダーネットワークを作成してください");
      return { id: v.name, addressSpace: { addressPrefixes: [v.prefix] },
        logicalNetwork: { resourceRef: "/logicalNetworks/" + v.ln },
        subnets: [{ resourceId: v.subnet, properties: { addressPrefix: v.subnetPrefix } }] };
    },
  }),
  nsgs: () => ({
    title: "ネットワークセキュリティグループの作成",
    fields: [{ key: "name", label: "名前", required: true, placeholder: "nsg-web" }, ...nsgRuleFields("allow-https")],
    build: (v) => {
      need(v.name && v.rule, "名前とルール名は必須です");
      return { id: v.name, aclRules: [nsgRule(v)] };
    },
  }),
};

function netOptions(note) {
  const nets = [{ value: "", label: "(なし)" + (note ? " ※ " + note : "") }];
  for (const v of state.data["sdn/virtualnetworks"] || [])
    for (const s of v.subnets || []) nets.push({ value: `vnet|${v.id}|${sname(s)}`, label: `仮想ネットワーク: ${v.id} / ${sname(s)} ${sp(s).addressPrefix || ""}` });
  for (const l of state.data["sdn/logicalnetworks"] || [])
    for (const s of l.subnets || []) {
      const vid = sp(s).vlanID != null ? sp(s).vlanID : sp(s).vlanId;
      nets.push({ value: `vlan|${l.id}|${vid}`, label: `VLAN ネットワーク: ${l.id} / ${sname(s)} (VLAN ${vid != null ? vid : 0})${l.networkVirtualizationEnabled ? " [プロバイダー]" : ""}` });
    }
  return [...nets, { value: "new||", label: "＋ 新しい仮想ネットワークを作成…" }];
}

function edit(kind, r, create, formKey) {
  const fk = formKey || kind;
  if (create && SDN_FORMS[fk]) {
    const f = SDN_FORMS[fk]();
    formDialog(f.title, f.fields, (v) => { const obj = f.build(v); op("POST", `/api/sdn/${kind}`, obj, `作成: ${obj.id}`); });
    return;
  }
  $("#dlg-title").textContent = (create ? "作成: " : "編集: ") + kind;
  $("#dlg-body").value = JSON.stringify(create ? { id: "" } : r, null, 2);
  const dlg = $("#dlg");
  dlg.onclose = () => {
    if (dlg.returnValue !== "ok") return;
    let obj;
    try { obj = JSON.parse($("#dlg-body").value); } catch (e) { toast("JSON が不正です: " + e.message, true); return; }
    if (create) op("POST", `/api/sdn/${kind}`, obj, `作成: ${obj.id}`);
    else op("PUT", `/api/sdn/${kind}/${encodeURIComponent(r.id)}`, obj, `更新: ${r.id}`);
  };
  dlg.showModal();
}

function buildSDN() {
  const sec = (cls, id, title, desc, btn) => h("div", { class: "sdn-sec " + cls },
    h("div", { class: "sec-h" }, h("div", {}, h("h2", {}, title), h("div", { class: "desc" }, desc)),
      h("div", { class: "sec-act" }, btn ? h("button", { class: "primary", onclick: btn[1] }, btn[0]) : null, h("button", { onclick: refresh }, "↻ 更新"))),
    h("div", { id }, h("div", { class: "empty loading" }, "読み込み中…")));
  $("#sdn-kinds").replaceChildren(
    sec("s-pa", "sdn-logicalnetworks", "HNV プロバイダーネットワーク", "オーバーレイの通信を運ぶアンダーレイ (プロバイダーアドレス) ネットワーク。",
      ["+ プロバイダーネットワークを追加", () => edit("logicalnetworks", null, true)]),
    sec("s-ov", "sdn-virtualnetworks", "オーバーレイネットワーク (仮想ネットワーク)", "VXLAN で仮想化されたテナントネットワーク。仮想ネットワーク → サブネットの階層です。",
      ["+ オーバーレイネットワークを追加", () => edit("virtualnetworks", null, true)]),
    sec("s-lb", "sdn-loadbalancers", "負荷分散 (SLB)", "ソフトウェアロードバランサー。", ["+ ロードバランサーを追加", () => edit("loadbalancers", null, true)]),
    sec("s-vlan", "sdn-vlan", "オーバーレイなしVLANネットワーク", "タグ VLAN のみ (オーバーレイなし)。VM は VLAN タグ付きでスイッチに接続します。",
      ["+ オーバーレイなしVLANネットワークを追加", () => edit("logicalnetworks", null, true, "vlan")]),
    sec("s-nsg", "sdn-nsgs", "ネットワークセキュリティグループ", "サブネットや NIC に適用するファイアウォールルール。", ["+ NSG を追加", () => edit("nsgs", null, true)]));
    }

renderers.nc = (d) => {
  const box = $("#nc");
  if (!box) return;
  box.replaceChildren(h("div", {}, st(d.state), ` ${d.endpoint || ""} ${d.version || ""} `),
    d.nodes && d.nodes.length ? table(["NC ノード", "状態"], d.nodes, (n) => h("tr", {}, h("td", {}, n.name), h("td", {}, st(n.status)))) : "");
};
buildSDN();



