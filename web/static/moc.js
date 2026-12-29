// Records that exist only in MOC (left over from hydration tests): list them and let the user decide.
"use strict";

const MOC_KIND = { vm: "VM", nic: "NIC", disk: "ディスク" };

function mocShort(name) { return name.replace(/-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}-.+$/i, ""); }

// Adds a notice to `after` when leftovers are found; stays silent otherwise.
function mocNotice(after) {
  api("GET", "/api/moc/leftovers").then((r) => {
    if (!r.items.length || !after.isConnected) return;
    after.after(h("div", { class: "wide cfgnote mocnote" },
      `🧹 MOC にだけ残っている記録が ${r.items.length} 件あります。削除するか確認してください。 `,
      h("button", { type: "button", onclick: () => mocDialog() }, "確認する")));
  }).catch(() => {});
}

function mocDialog() {
  const body = h("div", { class: "warnbody" });
  const agree = h("input", { type: "checkbox" });
  const del = h("button", { type: "button", class: "danger", disabled: "disabled" }, "選んだ記録を削除");
  const again = h("button", { type: "button" }, "再確認");
  const dlg = h("dialog", { class: "warndlg mocdlg" },
    h("h3", {}, "🧹 MOC に残った記録"),
    h("p", {}, "Azure にリソースがないのに、MOC (Azure Local の VM 管理) に残っている記録です。削除するかどうかを選んでください。"),
    body,
    h("label", { class: "chk" }, agree, " 選んだ記録を削除します。元に戻せないことを理解しました (サポート外の操作)"),
    h("div", { class: "row" }, h("button", { type: "button", onclick: () => dlg.close() }, "閉じる (何もしない)"), again, del));
  let boxes = [];
  const gate = () => { del.disabled = !agree.checked || !boxes.some((b) => b.el.checked); };
  agree.addEventListener("change", gate);
  const load = async (message) => {
    boxes = [];
    agree.checked = false;
    gate();
    again.disabled = true;
    body.replaceChildren(h("p", {}, "確認中… (1〜2 分かかることがあります)"));
    try {
      const { items } = await api("GET", "/api/moc/leftovers");
      const rows = items.map((it) => {
        const el = h("input", { type: "checkbox" });
        if (!it.deletable) el.disabled = true;
        else boxes.push({ el, item: it });
        el.addEventListener("change", gate);
        return h("label", { class: "mocrow" + (it.deletable ? "" : " locked"), title: it.name }, el,
          h("span", {}, h("b", {}, `${MOC_KIND[it.kind] || it.kind}: ${mocShort(it.name)}`),
            h("small", {}, (it.deletable ? "削除できます — " : "🔒 削除できません — ") + it.note),
            it.path ? h("small", {}, it.path) : null));
      });
      body.replaceChildren(...(message ? [h("div", { class: "azstat" }, message)] : []),
        ...(rows.length ? rows : [h("p", {}, "✅ MOC にだけ残っている記録はありません。")]));
    } catch (e) { body.replaceChildren(h("div", { class: "azstat err" }, "確認できませんでした: " + friendlyErr(e.message))); }
    again.disabled = false;
  };
  again.addEventListener("click", () => load());
  del.addEventListener("click", async () => {
    const chosen = boxes.filter((b) => b.el.checked).map((b) => ({ kind: b.item.kind, name: b.item.name }));
    del.disabled = again.disabled = true;
    body.replaceChildren(h("p", {}, "削除中…"));
    try {
      const { results } = await api("POST", "/api/moc/leftovers/delete", { items: chosen, acknowledged: true });
      const failed = results.filter((r) => r.error);
      await load(failed.length ? "⚠ 削除できなかった記録: " + failed.map((r) => mocShort(r.name) + " — " + friendlyErr(r.error)).join(" / ") : `✅ ${results.length} 件を削除しました。`);
    } catch (e) { await load("⚠ 削除できませんでした: " + friendlyErr(e.message)); }
  });
  dlg.addEventListener("close", () => dlg.remove());
  document.body.append(dlg);
  dlg.showModal();
  load();
}
