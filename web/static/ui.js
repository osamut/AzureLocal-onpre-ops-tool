/* 表示モード (階層ビュー / シンプル / ツリーメニュー) の切り替え。内部の動作 (API・バックエンド) は共通。 */
const UI_TABS = [["cluster", "クラスター管理"], ["images", "イメージ管理"], ["storage", "ストレージ"], ["network", "ネットワーク (ATC / HUD)"], ["dns", "DNS"], ["sdn", "SDN"], ["settings", "接続設定"], ["consistency", "整合性チェック"], ["oplog", "操作ログ"]];
const UI_NAMES = ["hier", "simple", "tree"];

function setUI(mode, keepTab) {
  if (!UI_NAMES.includes(mode)) mode = "hier";
  uiMode = mode;
  localStorage.setItem("hvcmUI", mode);
  document.body.dataset.ui = mode;
  $("#ui-mode").value = mode;
  const nav = $("#tabs2");
  nav.replaceChildren(...UI_TABS.filter(([id]) => mode !== "tree" || id === "cluster" || id === "settings").map(([id, label]) => h("button", { "data-tab": id }, label)));
  // クラスター管理以外のタブは現在の画面を保つ。クラスター管理はモードごとのホームへ。
  showTab(keepTab && !CLUSTER_PAGES.includes(curTab) ? curTab : homeTabId());
}
$("#ui-mode").addEventListener("change", (e) => setUI(e.target.value, true));
setUI(localStorage.getItem("hvcmUI") || "hier", true);

// URL ハッシュで表示を指定できます (例: #ui=tree&tab=dns)。ドキュメント用スクリーンショットや画面の共有に使えます。
(() => {
  const q = new URLSearchParams(location.hash.slice(1));
  if (q.get("ui")) setUI(q.get("ui"), false);
  // 設定の読み込み後でないと SDN / DNS タブが有効にならないため、少し待ってから切り替える
  if (q.get("tab")) { window.hashForce = true; showTab(q.get("tab")); setTimeout(() => (window.hashForce = false), 4000); }
  if (q.get("vm") === "detail") document.querySelector("#s-vm-mode [data-mode=detail]").click();
  if (q.get("act") === "newvm") setTimeout(() => document.querySelector(".js-newvm").click(), 2500);
})();
