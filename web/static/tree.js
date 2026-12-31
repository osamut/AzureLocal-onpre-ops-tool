/* フォルダー / ファイルの選択画面の共通部分。クラスターの構成は 1 回でまとめて読み、保持する。
   画面の移動は問い合わせなしで行い、最新の状態は裏で読み直す。 */
const TREE_CACHE = "hvcmTree";
const tree = { list: null, at: 0, reading: null };
try { tree.list = JSON.parse(localStorage.getItem(TREE_CACHE)); } catch (e) {}

// Resolves to true when the structure changed. A recent result is not read again.
function readTree(force) {
  if (tree.reading) return tree.reading;
  if (!force && tree.list && Date.now() - tree.at < 60000) return Promise.resolve(false);
  const node = state.nodeNames[0];
  if (!node) return Promise.reject(new Error("ノードの情報を読み込み中です。少し待ってからお試しください"));
  tree.reading = api("GET", `/api/hosts/${encodeURIComponent(node)}/tree`).then((list) => {
    const changed = JSON.stringify(list) !== JSON.stringify(tree.list);
    tree.list = list; tree.at = Date.now();
    try { localStorage.setItem(TREE_CACHE, JSON.stringify(list)); } catch (e) {}
    return changed;
  }).finally(() => { tree.reading = null; });
  return tree.reading;
}
// read ahead as soon as the nodes are known, so the first picker opens without waiting
const treeAhead = setInterval(() => { if (state.nodeNames.length) { clearInterval(treeAhead); readTree(true).catch(() => {}); } }, 1000);

const TREE_ROOT = "C:\\ClusterStorage";
// Sub folders of dir and the files that match ext, or null when the folder is not known.
function treeDir(dir, ext) {
  const rel = dir === TREE_ROOT ? "" : dir.slice(TREE_ROOT.length + 1).toLowerCase();
  if (rel && !tree.list.some((e) => e.d && e.p.toLowerCase() === rel)) return null;
  const prefix = rel ? rel + "\\" : "";
  return tree.list.filter((e) => e.p.toLowerCase().startsWith(prefix) && !e.p.slice(prefix.length).includes("\\") && (e.d || (ext && ext.test(e.p))))
    .map((e) => ({ name: e.p.slice(prefix.length), dir: e.d, sizeMB: e.s }))
    .sort((a, b) => b.dir - a.dir || a.name.localeCompare(b.name));
}

// Explorer-like list in an element. row(entry, fullPath, open) builds one line; changed() runs
// after every redraw. open(dir) moves to a folder.
function treeBrowser(list, pathEl, { start, ext, row, empty, changed }) {
  const view = { dir: start || TREE_ROOT };
  const draw = () => {
    if (!tree.list) { list.replaceChildren(h("div", { class: "empty" }, "フォルダー構成を読み込み中… (初回のみ)")); return; }
    let entries = treeDir(view.dir, ext);
    if (!entries) { view.dir = TREE_ROOT; entries = treeDir(view.dir, ext); }
    pathEl.textContent = view.dir;
    const up = view.dir === TREE_ROOT ? [] : [h("div", { class: "fitem dir", onclick: () => open(view.dir.slice(0, view.dir.lastIndexOf("\\"))) }, "↑ 上のフォルダー")];
    const rows = entries.map((e) => row(e, view.dir + "\\" + e.name, open));
    list.replaceChildren(...up, ...(rows.length ? rows : [h("div", { class: "empty" }, empty)]));
    if (changed) changed(view.dir);
  };
  const open = (dir) => { view.dir = dir; draw(); list.scrollTop = 0; };
  const refresh = (force) => readTree(force).then((c) => { if (c && list.isConnected) draw(); })
    .catch((e) => { if (!tree.list) list.replaceChildren(h("div", { class: "empty" }, "取得できませんでした: " + friendlyErr(e.message))); else toast("最新の状態を確認できませんでした: " + friendlyErr(e.message), true); });
  draw();
  // the list is attached to the page right after this call
  setTimeout(() => refresh(false), 0);
  return { draw, open, refresh: () => refresh(true) };
}
