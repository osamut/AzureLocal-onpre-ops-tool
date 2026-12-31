/* イメージ管理タブ: VM イメージ (VHD / VHDX) と ISO イメージを縦に並べて管理する。 */
const OS_LABEL = { windows: "Windows", linux: "Linux", "": "未設定" };
const OS_ICON = { windows: "🪟", linux: "🐧", "": "❔" };
const imgState = { lib: null, isoLib: null };
const shortPath = (p) => p.replace("C:\\ClusterStorage\\", "");
const parentDir = (p) => shortPath(p.slice(0, p.lastIndexOf("\\")));
const guessOS = (name) => (/ubuntu|debian|rhel|red.?hat|centos|rocky|alma|suse|linux|fedora|mariner/i.test(name) ? "linux" : /windows|win\d|ws\d|server|2016|2019|2022|2025/i.test(name) ? "windows" : "");

// The two sections share their look and tools and differ in what is listed here.
const KINDS = {
  vm: { icon: "💿", title: "VM イメージ", sub: "作成済みの OS から展開", cache: "hvcmImages", url: "/api/images", items: () => imgState.lib?.images, folders: () => imgState.lib?.folders,
    other: "未設定", placeholder: "gold-images", empty: "VM イメージはまだありません。停止中の VM の「イメージ化…」で作成します。",
    use(d) { d.images.forEach((i) => { i.format = i.path.split(".").pop().toUpperCase(); }); imgState.lib = d; } },
  iso: { icon: "📀", title: "ISO イメージ", sub: "OS の新規インストール", cache: "hvcmISOLibrary", url: "/api/isos", items: () => imgState.isoLib?.isos, folders: () => imgState.isoLib?.folders,
    other: "その他", placeholder: "iso", empty: "指定したフォルダーに ISO ファイルがありません。",
    use(d) { d.isos.forEach((i) => { i.os = guessOS(i.name); }); imgState.isoLib = d; } },
};
for (const k of Object.values(KINDS)) Object.assign(k, { os: "all", sort: "name", q: "" });

function imagePage() {
  const sec = $("#tab-images");
  if (sec.firstChild) return;
  sec.append(h("div", { class: "imghero" },
    h("div", {}, h("h2", {}, "イメージ管理"), h("p", {}, "仮想マシンの作成や OS の新規インストールに使うイメージを管理します。")),
    h("div", { id: "img-stats", class: "imgstats" })),
    h("div", { class: "imgbar" }, h("span", { id: "img-state", class: "legend" }), h("button", { class: "tbtn", onclick: loadImages }, "↻ 再読み込み")),
    ...Object.keys(KINDS).map((k) => h("div", { id: "img-" + k, class: "imgsec" })));
  for (const k of Object.values(KINDS)) try { const c = JSON.parse(localStorage.getItem(k.cache)); if (c) k.use(c); } catch (e) {}
  drawImages();
}
// The list of the last time is shown at once while the current one is read from the cluster.
let imgReading = null;
function loadImages() {
  imagePage();
  if (imgReading) return imgReading;
  $("#img-state").textContent = imgState.lib || imgState.isoLib ? "前回の一覧を表示中。最新の状態を確認しています…" : "";
  const failed = [];
  imgReading = Promise.all(Object.values(KINDS).map((k) => api("GET", k.url).then((d) => {
    try { localStorage.setItem(k.cache, JSON.stringify(d)); } catch (e) {}
    k.use(d); drawImages();
  }).catch((e) => { failed.push(k.title + ": " + friendlyErr(e.message)); })))
    .then(() => { $("#img-state").textContent = failed.length ? "取得できませんでした。" + failed.join(" / ") : ""; })
    .finally(() => { imgReading = null; });
  return imgReading;
}
// read once in the background so the tab opens without waiting
setTimeout(loadImages, 4000);

const imageOp = async (url, body, label) => { await op("POST", url, body, label); tree.at = 0; readTree().catch(() => {}); await imgReading; await loadImages(); };

function drawImages() {
  const vms = KINDS.vm.items(), isos = KINDS.iso.items();
  const stat = (label, value) => h("div", {}, h("b", {}, value), h("small", {}, label));
  $("#img-stats").replaceChildren(stat("VM イメージ", vms ? String(vms.length) : "…"), stat("ISO イメージ", isos ? String(isos.length) : "…"),
    stat("合計容量", vms && isos ? gb([...vms, ...isos].reduce((n, i) => n + i.sizeMB, 0)) : "…"));
  Object.keys(KINDS).forEach(drawSection);
}

function drawSection(kind) {
  const k = KINDS[kind], el = $("#img-" + kind), all = k.items();
  const head = h("div", { class: "imgsechead" }, h("i", {}, k.icon), h("h3", {}, k.title), h("small", {}, k.sub));
  if (!all) { el.replaceChildren(head, h("div", { class: "legend" }, "読み込み中…")); return; }
  const cards = h("div", { class: "imgcards" }), count = h("span", { class: "legend" });
  const chips = h("div", { class: "seg" }, [["all", "すべて"], ["windows", "Windows"], ["linux", "Linux"], ["", k.other]].map(([v, l]) =>
    h("button", { type: "button", class: k.os === v ? "active" : "", onclick: () => { k.os = v; drawSection(kind); } }, l)));
  const sort = h("select", { onchange: () => { k.sort = sort.value; drawCards(kind, cards, count); } },
    [["name", "名前順"], ["os", "OS 順"], ["size", "容量の大きい順"], ["modified", "新しい順"]].map(([v, l]) => h("option", { value: v }, l)));
  sort.value = k.sort;
  const q = h("input", { type: "search", placeholder: "🔍 名前・フォルダーで絞り込み", value: k.q, oninput: () => { k.q = q.value; drawCards(kind, cards, count); } });
  el.replaceChildren(head, folderBar(kind), h("div", { class: "imgtools" }, chips, sort, q, count), cards);
  drawCards(kind, cards, count);
}

function drawCards(kind, el, count) {
  const k = KINDS[kind], vm = kind === "vm", all = k.items() || [], word = k.q.trim().toLowerCase();
  const by = { name: (a, b) => a.name.localeCompare(b.name), os: (a, b) => (b.os || "").localeCompare(a.os || ""), size: (a, b) => b.sizeMB - a.sizeMB, modified: (a, b) => b.modified.localeCompare(a.modified) }[k.sort];
  const rows = all.filter((i) => (k.os === "all" || i.os === k.os) && (i.name + " " + parentDir(i.path)).toLowerCase().includes(word))
    .sort((a, b) => by(a, b) || a.name.localeCompare(b.name));
  count.textContent = `${rows.length} / ${all.length} 件・${gb(rows.reduce((n, i) => n + i.sizeMB, 0))}`;
  const card = (i) => {
    const os = h("select", { title: "OS の区分", onchange: () => imageOp("/api/images/update", { path: i.path, name: i.name, os: os.value }, `OS の設定: ${i.name}`) },
      Object.entries(OS_LABEL).map(([v, l]) => h("option", { value: v }, l)));
    os.value = i.os;
    return h("div", { class: "imgcard os-" + (i.os || "none") },
      h("div", { class: "imghead" }, h("i", {}, vm ? OS_ICON[i.os] : "📀"), h("div", {}, h("b", { title: i.path }, i.name), h("small", {}, "📁 " + parentDir(i.path))),
        h("span", { class: "imgtag" }, vm ? i.format : "ISO")),
      h("dl", {}, h("dt", {}, "ファイル容量"), h("dd", {}, gb(i.sizeMB)),
        vm ? [h("dt", {}, "最大容量"), h("dd", {}, i.maxGB ? i.maxGB + " GB" : "-"), h("dt", {}, "OS"), h("dd", {}, os)] : [h("dt", {}, "OS (名前から推定)"), h("dd", {}, i.os ? OS_LABEL[i.os] : "-")],
        h("dt", {}, "更新日時"), h("dd", {}, i.modified), h("dt", {}, "使用中の VM"), h("dd", {}, i.usedBy || "-")),
      h("div", { class: "imgact" }, mkBtn("＋ VM を作成", () => newVM(vm ? { image: i.path } : { iso: i.path }), "primary"),
        mkBtn("名前の変更", () => renameImage(i, kind)), mkBtn("削除", () => deleteImage(i, kind), "danger")));
  };
  const empty = all.length ? "条件に合うイメージはありません" : k.folders().length ? k.empty : "フォルダーが指定されていません。上の「＋ 新しいフォルダー」か「既存のフォルダーを追加…」で指定してください。";
  el.replaceChildren(...(rows.length ? rows.map(card) : [h("div", { class: "empty" }, empty)]));
}

function renameImage(i, kind) {
  formDialog("名前の変更: " + i.name, [{ key: "name", label: "新しい名前", required: true, value: i.name, wide: true }], (v) => {
    need(v.name && v.name !== i.name, "新しい名前を入力してください");
    imageOp(KINDS[kind].url + "/update", { path: i.path, name: v.name, os: kind === "vm" ? i.os : undefined }, `名前の変更: ${i.name} → ${v.name}`);
  }, "変更する");
}

async function deleteImage(i, kind) {
  if (!(await ask(`"${i.name}" を削除しますか?\n${i.path}\n\n${kind === "vm" ? "このイメージから作成済みの VM には影響しません。" : ""}元に戻せません。`, { ok: "削除する" }))) return;
  imageOp(KINDS[kind].url + "/delete", { path: i.path }, "削除: " + i.name);
}

function folderBar(kind) {
  const k = KINDS[kind];
  const free = (f) => { const c = userVolumes().find((v) => v.path.toLowerCase() === f.volume.toLowerCase()); return c ? `空き ${c.freeGB} GB` : ""; };
  return h("div", { class: "imgfolders" },
    k.folders().map((f) => h("div", { class: "imgfolder", title: f.path }, h("i", {}, "📁"),
      h("div", {}, h("b", {}, shortPath(f.path)), h("small", {}, `${f.count} 件 ${free(f)}`)),
      h("button", { type: "button", class: "x", title: "一覧から外す", onclick: async () => {
        if (!(await ask(`フォルダーを一覧から外しますか?\n${f.path}\n\nフォルダーとファイルは削除しません。`, { ok: "外す", danger: false }))) return;
        imageOp(k.url + "/folders/remove", { path: f.path }, "フォルダーを一覧から外す: " + shortPath(f.path));
      } }, "×"))),
    h("button", { type: "button", class: "imgfolder add", onclick: () => newImageFolder(kind) }, "＋ 新しいフォルダー"),
    h("button", { type: "button", class: "imgfolder add", onclick: () => addExistingFolders(kind) }, "📂 既存のフォルダーを追加…"));
}

function newImageFolder(kind) {
  const k = KINDS[kind];
  formDialog(`${k.title}のフォルダーを作成`, [
    { key: "volume", label: "作成先のボリューム", type: "select", wide: true, options: userVolumes().map((c) => ({ value: c.path, label: `${shortPath(c.path)} (空き ${c.freeGB} GB)` })) },
    { key: "name", label: "フォルダー名", required: true, wide: true, placeholder: k.placeholder },
  ], (v) => {
    need(v.volume && v.name && !/[\\/:*?"<>|]/.test(v.name) && !/^\.|\.$/.test(v.name), "ボリュームを選び、使える文字でフォルダー名を入力してください");
    imageOp(k.url + "/folders", { paths: [v.volume + "\\" + v.name] }, "フォルダーの作成: " + v.name);
  });
}

// A folder can be registered when it is one or two levels below a user volume.
const canBeImageFolder = (p) => { const s = shortPath(p).split("\\"); return p.startsWith("C:\\ClusterStorage\\") && s.length >= 2 && s.length <= 3 && !/infrastructure/i.test(s[0]) && s[s.length - 1] !== "_work"; };

// Explorer-like folder picker over the cluster shared volumes.
function addExistingFolders(kind) {
  const k = KINDS[kind];
  const picked = new Set(), registered = new Set((k.folders() || []).map((f) => f.path.toLowerCase()));
  let current = "", browser;
  const pathEl = h("div", { class: "filepath" }), list = h("div", { class: "filelist" }), chosen = h("div", { class: "legend" });
  const add = h("button", { type: "button", disabled: "disabled", onclick: () => {
    const paths = picked.size ? [...picked] : [current];
    dlg.close();
    imageOp(k.url + "/folders", { paths }, `フォルダーの追加 (${paths.length} 件)`);
  } }, "このフォルダーを追加");
  const update = () => {
    add.textContent = picked.size ? `選択した ${picked.size} 件を追加` : "このフォルダーを追加";
    add.disabled = !picked.size && (!canBeImageFolder(current) || registered.has(current.toLowerCase()));
    chosen.textContent = picked.size ? "選択中: " + [...picked].map(shortPath).join(" / ") : "開いているフォルダーを追加します。複数まとめて追加する場合は、チェックを付けてください。";
  };
  const dlg = h("dialog", {}, h("form", { method: "dialog", class: "cfg" }, h("h3", {}, `${k.title}のフォルダーを追加`), pathEl, list, chosen,
    h("div", { class: "row" }, h("button", { type: "button", onclick: () => browser.refresh() }, "↻ 再読み込み"), h("button", { type: "button", onclick: () => dlg.close() }, "キャンセル"), add)));
  browser = treeBrowser(list, pathEl, { empty: "サブフォルダーはありません", changed: (dir) => { current = dir; update(); },
    row: (e, full, open) => {
      const done = registered.has(full.toLowerCase());
      const box = h("input", { type: "checkbox", onclick: (ev) => ev.stopPropagation(), onchange: () => { box.checked ? picked.add(full) : picked.delete(full); update(); } });
      box.checked = picked.has(full);
      box.disabled = done || !canBeImageFolder(full);
      return h("div", { class: "fitem dir pick", onclick: () => open(full) }, box, "📁 " + e.name, done ? h("span", { class: "fsize" }, " (追加済み)") : null);
    } });
  dlg.addEventListener("close", () => dlg.remove());
  document.body.append(dlg);
  dlg.showModal();
}