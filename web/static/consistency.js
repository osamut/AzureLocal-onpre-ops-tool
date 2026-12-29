// 整合性チェック: what Azure, MOC, the cluster / Hyper-V, the update service and ECE each hold, side by side.
"use strict";

(() => {
  const SOURCE_NAME = { azure: "Azure", arb: "リソースブリッジ", moc: "MOC", cluster: "クラスター / ノード", update: "更新サービス", ece: "ECE" };
  const low = (s) => String(s || "").toLowerCase();
  const arr = (x) => (Array.isArray(x) ? x : x ? [x] : []);
  // MOC names are <name>-<subscription>-<resource group>
  const mocBase = (n) => String(n).replace(/-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}-.+$/i, "");
  const hex = (m) => low(m).replace(/[^0-9a-f]/g, "");
  const mark = { ok: "✅ ", ng: "❌ ", warn: "⚠ ", info: "－ " };
  const cell = (state, text, sub) => h("td", {}, h("span", { class: "cc-" + state }, mark[state] + text), sub ? h("small", {}, sub) : null);
  const table = (head, rows) => {
    for (const tr of rows) [...tr.children].forEach((td, i) => {
      td.dataset.label = head[i];
      if (td.firstElementChild && td.firstElementChild.className === "cc-none") td.classList.add("cc-empty");
      for (const n of [...td.childNodes]) if (n.nodeType === 3) n.replaceWith(h("span", {}, n.textContent));
    });
    return h("table", {}, h("tr", {}, head.map((x) => h("th", {}, x))), rows);
  };

  function analyze({ azure: az, node }) {
    const f = [];
    const add = (sev, layer, target, title, evidence, next) => f.push({ sev, layer, target, title, evidence, next });
    // a source that could not be read is shown as such and never judged
    const failed = new Set(arr(node.errors).map((e) => String(e).split(":")[0]));
    const has = (k) => !failed.has(k) && node[k] != null;
    const UNREAD = "取得できず";
    const unread = () => cell("info", UNREAD);
    const cl = arr(az.customLocations)[0];
    const here = (x) => cl && low(x.extendedLocation && x.extendedLocation.name) === low(cl.id);
    const inst = arr(az.instances).filter(here), nics = arr(az.nics).filter(here), conts = arr(az.containers).filter(here);
    const isArb = (r) => /-control-plane-/.test(r.n);
    const roles = arr(node.roles).filter((r) => !isArb(r));
    const arbRole = arr(node.roles).find(isArb);
    const mocVms = arr(node.mocVms), mocNics = arr(node.mocNics), mocDisks = arr(node.mocDisks), local = arr(node.localVms);

    // ---- virtual machines
    const names = new Map();
    for (const n of [...inst.map((i) => i.machine), ...mocVms.map((v) => mocBase(v.n)), ...roles.map((r) => r.n)]) names.set(low(n), n);
    const vmRows = [...names.entries()].sort().map(([key, name]) => {
      const i = inst.find((x) => low(x.machine) === key);
      const m = mocVms.find((x) => low(mocBase(x.n)) === key);
      const r = roles.find((x) => low(x.n) === key);
      const hv = local.find((x) => (r && low(x.id) === low(r.id)) || low(x.n) === key);
      const disk = mocDisks.find((d) => low(d.n) === key + "-osdisk");
      const state = i && i.properties.provisioningState;
      const power = i && i.properties.status && i.properties.status.powerState;
      const bad = [];
      const ng = (sev, layer, title, evidence, next) => { bad.push(sev); add(sev, layer, name, title, evidence, next); };
      if (i && state !== "Succeeded") ng("ng", "Azure", `Azure の VM が ${state}`, (i.properties.status && i.properties.status.errorMessage) || "", r ? "Hyper-V の VM は残っています。Azure のリソースを削除すると VM が消える場合があるので、先にバックアップしてください。" : "Azure の操作履歴を確認してください。");
      if (has("mocVms")) {
        if (i && !m) ng("ng", "MOC", "Azure にはあるが MOC に記録がない", "Azure: " + state, "Azure からの電源操作などが失敗します。");
        if (m && !i) ng("ng", "MOC", "MOC にだけ VM の記録がある", m.n, "不要な記録か確認してください (MOC の記録を確認)。");
        if (m && !r && has("roles")) ng("ng", "Hyper-V", "MOC に記録があるがクラスターに VM がない", m.n, "Get-VM で実体を確認してください。");
      }
      if (r && !i && !m && has("mocVms")) ng("info", "Hyper-V", "Hyper-V だけの VM (Azure 管理外)", "", "Azure で管理しない VM なら問題ありません。");
      if (r && i && has("roles") && r.s !== "Online" && power === "Running") ng("warn", "Azure", "Azure は実行中、クラスターは停止", r.s, "状態の反映を待ってから再確認してください。");
      const hvid = i && i.properties.hyperVVmId;
      if (hvid && r && r.id && low(hvid) !== low(r.id)) ng("ng", "Azure", "Azure が指す Hyper-V VM の ID が違う", `Azure: ${hvid} / クラスター: ${r.id}`, "VM を作り直した可能性があります。");
      if (disk) {
        if (!disk.exists) ng("ng", "MOC", "MOC のディスク記録が指すファイルがない", disk.path, "古い記録です。VM 化の失敗や MOC の異常終了につながります。");
        else if (hv && has("localVms") && !arr(hv.disks).some((d) => low(d) === low(disk.path))) ng("warn", "MOC", "MOC のディスクが VM に接続されていない", `MOC: ${disk.path} / Hyper-V: ${arr(hv.disks).join(", ")}`, "ストレージ移行が MOC に反映されていない可能性があります。");
        if (!disk.vm && m) ng("warn", "MOC", "ディスク記録が VM に関連付いていない", disk.n, "MOC の VM 記録とディスク記録を確認してください。");
      }
      const worst = bad.includes("ng") ? "ng" : bad.includes("warn") ? "warn" : bad.length ? "info" : "ok";
      return h("tr", {}, h("td", {}, h("b", {}, name)),
        i ? cell(state === "Succeeded" ? "ok" : "ng", state, power) : cell("info", "なし"),
        !has("mocVms") ? unread() : m ? cell("ok", "記録あり") : cell(i ? "ng" : "info", "なし"),
        !has("mocDisks") ? unread() : disk ? cell(disk.exists ? "ok" : "ng", disk.exists ? "ファイルあり" : "ファイルなし", disk.path) : cell("info", "記録なし"),
        !has("roles") ? unread() : r ? cell(r.s === "Online" ? "ok" : "warn", `${r.s} (${r.o})`, r.path) : cell(m ? "ng" : "info", "なし"),
        !has("localVms") ? unread() : hv ? cell("ok", `${hv.s} (${hv.node})`, arr(hv.disks).join(" / ")) : cell("info", "なし"),
        cell(worst, { ok: "一致", ng: "不整合", warn: "注意", info: "参考" }[worst]));
    });
    for (const d of mocDisks) {
      const owner = low(d.n).replace(/-osdisk$/, "");
      if (!names.has(owner) && !d.vm) add(d.exists ? "warn" : "ng", "MOC", d.n, "持ち主の VM がないディスク記録", d.path, "不要な記録か確認してください。");
    }

    // ---- adapters and storage paths
    const nicNames = new Set([...nics.map((n) => low(n.name)), ...mocNics.map((n) => low(mocBase(n.n)))]);
    const localMacs = local.flatMap((v) => arr(v.macs).map((m) => ({ mac: hex(m), vm: v.n })));
    const nicRows = [...nicNames].sort().map((key) => {
      const a = nics.find((n) => low(n.name) === key), m = mocNics.find((n) => low(mocBase(n.n)) === key);
      const am = a && low(a.properties.macAddress), mm = m && low(m.mac);
      const used = localMacs.find((x) => x.mac && x.mac === hex(am || mm));
      const mocOk = !has("mocNics") || (a && m && am === mm);
      if (!mocOk) add("ng", a ? "MOC" : "Azure", key, !a ? "MOC にだけ NIC の記録がある" : !m ? "Azure の NIC が MOC にない" : "MAC アドレスが違う", `Azure: ${am || "なし"} / MOC: ${mm || "なし"}`, "NIC を使う VM を確認してください。");
      return h("tr", {}, h("td", {}, "NIC " + ((a && a.name) || mocBase(m.n))),
        a ? cell("ok", am || "MAC 未割り当て") : cell("ng", "なし"),
        !has("mocNics") ? unread() : m ? cell(mocOk ? "ok" : "ng", mm) : cell("ng", "なし"),
        !has("localVms") ? unread() : used ? cell("ok", "接続: " + used.vm) : cell("info", "接続している VM なし"),
        cell(mocOk ? "ok" : "ng", mocOk ? "一致" : "不整合"));
    });
    const contRows = conts.map((c) => {
      const m = arr(node.mocContainers).find((x) => low(mocBase(x.n)) === low(c.name));
      const ok = !has("mocContainers") || (m && m.exists && low(c.properties.path).startsWith(low(m.path)));
      if (!ok) add("ng", "MOC", c.name, "ストレージ パスが MOC と一致しない", `Azure: ${c.properties.path} / MOC: ${m ? m.path : "なし"}`, "ボリュームとストレージ パスを確認してください。");
      return h("tr", {}, h("td", {}, "ストレージ パス " + c.name.replace(/-.*/, "")), cell("ok", "あり", c.properties.path),
        !has("mocContainers") ? unread() : m ? cell(ok ? "ok" : "ng", "あり", m.path) : cell("ng", "なし"),
        h("td", {}, h("span", { class: "cc-none" }, "－")), cell(ok ? "ok" : "ng", ok ? "一致" : "不整合"));
    });

    // ---- platform: one column per data source
    const base = [];
    const row = (label, cells, bad, layer, next, unknown) => {
      const ok = !bad.length;
      const sources = Object.keys(cells).filter((k) => k !== "arb" && cells[k].join() !== UNREAD);
      base.push(h("tr", {}, h("td", {}, h("b", {}, label)),
        Object.keys(SOURCE_NAME).map((s) => h("td", bad.includes(s) ? { class: "cc-bad" } : {}, cells[s] ? cells[s].map((v) => h("div", {}, v)) : h("span", { class: "cc-none" }, "－"))),
        !ok ? cell("ng", "要確認") : unknown ? cell("info", "未判定") : cell("ok", sources.length > 1 ? "一致" : "正常")));
      if (!ok) add("ng", layer, label, "値が食い違う、または正常ではない", Object.entries(cells).map(([k, v]) => SOURCE_NAME[k] + ": " + v.join(", ")).join(" / "), next || "");
    };
    const bads = (o) => Object.keys(o).filter((k) => o[k]);
    const c = az.cluster.properties;
    const list = (a) => arr(a).map(low).sort();
    const same = (a, b) => a.join() === b.join();
    const cn = list(arr(node.nodes).map((n) => n.n)), an = list(arr(c.reportedProperties && c.reportedProperties.nodes).map((n) => n.name)), mn = list(arr(node.mocNodes).map((n) => n.n));
    row("ノードの一覧", { azure: an, moc: has("mocNodes") ? mn : [UNREAD], cluster: cn },
      bads({ azure: has("nodes") && !same(an, cn), moc: has("mocNodes") && !same(mn, cn) }), "MOC", "ノード追加や交換の途中ではないか確認してください。", !has("nodes"));
    for (const n of arr(node.nodes)) {
      const a = arr(az.machines).find((m) => m.kind !== "HCI" && low(m.name) === low(n.n));
      const m = arr(node.mocNodes).find((x) => low(x.n) === low(n.n));
      const ms = !has("mocNodes") ? UNREAD : m ? m.s.replace(/currentState:(\w+).*/, "$1") : "記録なし";
      row("ノード " + n.n, { azure: a ? ["Arc: " + a.properties.status, "エージェント " + a.properties.agentVersion] : ["Arc マシンなし"], moc: [ms], cluster: [n.s] },
        bads({ azure: !(a && a.properties.status === "Connected"), moc: has("mocNodes") && ms !== "OK", cluster: n.s !== "Up" }), "Hyper-V");
    }
    const azVer = az.updates && az.updates.properties && az.updates.properties.currentVersion;
    const sv = arr(node.stamp)[0] && node.stamp[0].stamp, ev = arr(node.env)[0] && node.env[0].version;
    row("ソリューションの版", { azure: [azVer || UNREAD], update: [ev || UNREAD], ece: [sv || UNREAD] },
      bads({ ece: azVer && sv && sv !== azVer, update: azVer && ev && ev !== azVer }), "LCM / ECE", "更新の途中か、Azure への報告が遅れていないか確認してください。", !(azVer && (sv || ev)));
    const lcm = arr(az.extensions).filter((e) => e.name === "AzureEdgeLifecycleManager");
    const lcmOk = lcm.length === cn.length && lcm.every((e) => e.state === "Succeeded" && e.version === lcm[0].version);
    row("LCM Controller 拡張機能", { azure: lcm.length ? lcm.map((e) => `${e.machine}: ${e.version} (${e.state})`) : ["なし"] }, lcmOk ? [] : ["azure"], "LCM / ECE");
    const byExt = {};
    for (const e of arr(az.extensions)) (byExt[e.name] = byExt[e.name] || []).push(e);
    const diff = Object.entries(byExt).filter(([, l]) => l.length !== cn.length || l.some((e) => e.version !== l[0].version || e.state !== "Succeeded"));
    row("ノード間の拡張機能", { azure: diff.length ? diff.map(([k, l]) => k + ": " + l.map((e) => `${e.machine} ${e.version} ${e.state}`).join(", ")) : [Object.keys(byExt).length + " 種類が全ノードで同じ版"] }, diff.length ? ["azure"] : [], "Azure");
    const arb = arr(az.appliances)[0];
    const azArb = !!arb && arb.properties.status === "Running", azCl = !!cl && cl.properties.provisioningState === "Succeeded";
    row("リソースブリッジ", {
      azure: [arb ? `${arb.properties.status} (版 ${arb.properties.version})` : "なし", "カスタムの場所: " + (cl ? cl.properties.provisioningState : "なし")],
      arb: ["中身は未取得"],
      cluster: [!has("roles") ? UNREAD : arbRole ? `VM ${arbRole.s} (${arbRole.o})` : "VM なし"],
    }, bads({ azure: !(azArb && azCl), cluster: has("roles") && !(arbRole && arbRole.s === "Online") }), "リソースブリッジ");
    for (const s of arr(node.services)) row(s.n.replace("Azure Stack HCI ", ""), { cluster: [`${s.s} (${s.o})`] }, s.s === "Online" ? [] : ["cluster"], "LCM / ECE");
    const hci = arr(node.hci)[0];
    row("クラスターの Azure 登録", { azure: [`${c.connectivityStatus} / ${c.status}`], cluster: [hci ? `${hci.reg} / ${hci.conn}` : UNREAD] },
      bads({ azure: c.connectivityStatus !== "Connected", cluster: hci && !(hci.reg === "Registered" && hci.conn === "Connected") }), "Azure", "", !hci);
    const plans = arr(node.plans);
    row("直近 3 日の未完了アクション プラン", { ece: !has("plans") ? [UNREAD] : plans.length ? plans.map((p) => `${p.n || "(名前なし)"}: ${p.s} (${p.t})`) : ["なし"] },
      plans.some((p) => /fail/i.test(p.s)) ? ["ece"] : [], "LCM / ECE", "Get-ActionPlanInstances で失敗した手順を確認してください。", !has("plans"));
    for (const e of arr(node.errors)) add("warn", "取得", String(e).split(":")[0], "取得できなかったため、この項目は判定していません", String(e).slice(0, 300));

    const rgPath = "/resourcegroups/" + low(az.resourceGroup) + "/";
    const orphan = arr(az.machines).filter((m) => m.kind === "HCI" && low(m.id).includes(rgPath) && !arr(az.instances).some((i) => low(i.machine) === low(m.name)));
    if (orphan.length) add("info", "Azure", orphan.map((m) => m.name).join(", "), "VM インスタンスがない HCI マシンがある", "", "不要なら整理を検討してください。");
    const otherRg = inst.filter((i) => !low(i.id).includes(rgPath));
    if (otherRg.length) add("info", "Azure", otherRg.map((i) => i.machine).join(", "), "クラスターと別のリソース グループに登録された VM", otherRg.map((i) => i.id.split("/")[4]).join(", "), "意図した配置なら問題ありません。");
    return { f, vmRows, nicRows, contRows, base, failed };
  }

  function render(root, data) {
    const r = analyze(data);
    const order = { ng: 0, warn: 1, info: 2 };
    r.f.sort((a, b) => order[a.sev] - order[b.sev]);
    const count = (s) => r.f.filter((x) => x.sev === s).length;
    const layers = [["Azure", "ARM のリソース"], ["リソースブリッジ", "状態のみ (中身は未取得)"], ["MOC", "VM・NIC・ディスクの台帳"], ["Hyper-V", "クラスターと実ファイル"], ["LCM / ECE", "版・拡張機能・サービス"]];
    const unread = { MOC: [...r.failed].some((k) => k.startsWith("moc")), "Hyper-V": ["nodes", "roles", "localVms"].some((k) => r.failed.has(k)), "LCM / ECE": ["stamp", "env", "plans", "services"].some((k) => r.failed.has(k)) };
    const card = (title, ...body) => h("div", { class: "cc-card" }, h("h3", {}, title), ...body);
    const flow = h("div", { class: "cc-flow" }, layers.map(([name, desc]) => {
      const mine = r.f.filter((x) => x.layer === name && x.sev !== "info");
      const state = mine.some((x) => x.sev === "ng") ? "ng" : mine.length || unread[name] ? "warn" : "ok";
      return h("div", { class: "cc-layer is-" + state }, h("b", {}, name), h("small", {}, desc), h("span", { class: "cc-" + state }, mine.length ? `${mine.length} 件` : unread[name] ? "一部が未取得" : "問題なし"));
    }));
    const findings = r.f.length ? r.f.map((x) => h("div", { class: "cc-finding is-" + x.sev }, h("b", {}, `[${x.layer}] ${x.target} — ${x.title}`), x.evidence ? h("small", {}, "根拠: " + x.evidence) : null, x.next ? h("small", {}, "次の確認: " + x.next) : null)) : [h("p", {}, "食い違いは見つかりませんでした。")];
    const moc = r.f.some((x) => x.layer === "MOC") && typeof mocDialog === "function" ? h("button", { type: "button", class: "tbtn", onclick: () => mocDialog() }, "🧹 MOC の記録を確認") : null;
    root.replaceChildren(
      card("どの層で食い違っているか", flow),
      card("見つかったこと", h("div", { class: "cc-sum" }, h("span", { class: "cc-ng" }, `不整合 ${count("ng")}`), h("span", { class: "cc-warn" }, `注意 ${count("warn")}`), h("span", { class: "cc-info" }, `参考 ${count("info")}`)), ...findings, moc),
      card("仮想マシン", table(["VM", "Azure", "MOC の VM", "MOC の OS ディスク", "クラスター", "Hyper-V", "判定"], r.vmRows)),
      card("ネットワーク アダプターとストレージ パス", table(["対象", "Azure", "MOC", "Hyper-V", "判定"], [...r.nicRows, ...r.contRows])),
      card("基盤 (ノード、版、サービス)", h("div", { class: "cc-base" }, table(["項目", ...Object.values(SOURCE_NAME), "判定"], r.base))),
    );
  }

  const sec = $("#tab-consistency");
  const body = h("div", {});
  const status = h("span", { class: "legend" }, "Azure へのサインイン (接続設定) が必要です。読み取りだけで、何も変更しません。");
  const run = h("button", { type: "button", class: "primary" }, "チェックを実行");
  run.addEventListener("click", async () => {
    run.disabled = true;
    status.textContent = "取得中… (数分かかることがあります)";
    body.replaceChildren(h("div", { class: "empty ld" }, h("i", { class: "spin" }), "クラスター、MOC、Azure から情報を集めています…"));
    try {
      const data = await api("GET", "/api/consistency");
      render(body, data);
      status.textContent = "取得日時: " + new Date().toLocaleString("ja-JP");
    } catch (e) {
      body.replaceChildren(h("div", { class: "cc-finding is-ng" }, h("b", {}, "取得できませんでした"), h("small", {}, friendlyErr(e.message))));
      status.textContent = "";
    }
    run.disabled = false;
    run.textContent = "もう一度チェック";
  });
  sec.append(h("div", { class: "v3head" }, h("h2", {}, "整合性チェック"), run, status), body);
})();
