// Package hydration runs the (unofficial) VMHydrationToolkit that registers failover-cluster VMs as
// Azure Local VMs. The toolkit scripts are embedded and executed by a separate powershell.exe so that
// secrets only travel through environment variables.
package hydration

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed toolkit
var toolkitFS embed.FS

const (
	ModePlan    = "plan"
	ModeWhatIf  = "whatif"
	ModeExecute = "execute"
	maxLines    = 5000
	maxRuns     = 50
)

var (
	guidRe    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	rgRe      = regexp.MustCompile(`^[\w.()-]{1,90}$`)
	vmIDRe    = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`) // Hyper-V VM ids are GUIDs; the mock backend uses short ids
	locRe     = regexp.MustCompile(`^[a-z0-9]{2,30}$`)
	machineRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,53}$`)
	dnsRe     = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,253}$`)
	// ARM IDs are case-insensitive; some providers (e.g. customLocations) return lower-case segments.
	armIDRe = regexp.MustCompile(`(?i)^/subscriptions/[0-9a-f-]{36}/resourceGroups/[\w.()-]{1,90}/providers/[\w.]+/[\w.]+/[\w.()-]{1,90}$`)
)

// Params describe one run. Secrets are never logged or saved.
type Params struct {
	Mode             string `json:"mode"`
	TenantID         string `json:"tenantId"`
	SubscriptionID   string `json:"subscriptionId"`
	ResourceGroup    string `json:"resourceGroup"`
	MachineName      string `json:"machineName"`
	Location         string `json:"location"`
	ClusterID        string `json:"clusterId"`
	CustomLocationID string `json:"customLocationId"`
	LogicalNetworkID string `json:"logicalNetworkId"`
	LocalVMName      string `json:"localVmName"`
	ExpectedVMID     string `json:"expectedVmId"`
	ClusterName      string `json:"clusterName"` // cluster or node DNS name used to reach the VM owner node
	ReplaceNIC       bool   `json:"replaceNic"`
	PrivateIP        string `json:"privateIp"` // IPv4 for the Azure NIC; empty = keep the guest's address
	ConvertDHCP      bool   `json:"convertDhcp"`
	MoveStorage      bool   `json:"moveStorage"` // live-migrate disks into a storage path before registration
	CleanFailed      bool   `json:"cleanFailed"` // delete a failed earlier registration before retrying
	TimeoutSeconds   int    `json:"timeoutSeconds"`

	HostUser      string `json:"hostUser"`
	HostPassword  string `json:"hostPassword"`
	GuestUser     string `json:"guestUser"`
	GuestPassword string `json:"guestPassword"`
	AzureUser     string `json:"-"`
	AccessToken   string `json:"-"`
}

func (p *Params) Validate() error {
	switch p.Mode {
	case ModePlan, ModeWhatIf, ModeExecute:
	default:
		return errors.New("mode は plan / whatif / execute のいずれかです")
	}
	if !guidRe.MatchString(p.TenantID) || !guidRe.MatchString(p.SubscriptionID) {
		return errors.New("テナント ID / サブスクリプション ID が正しくありません (Azure 設定を確認してください)")
	}
	if !rgRe.MatchString(p.ResourceGroup) {
		return errors.New("リソース グループ名が正しくありません")
	}
	if !machineRe.MatchString(p.MachineName) {
		return errors.New("Azure 上のマシン名は英数字・ハイフン・アンダースコアで 54 文字以内にしてください")
	}
	if !locRe.MatchString(p.Location) {
		return errors.New("リージョンが正しくありません")
	}
	for name, id := range map[string]string{"クラスター": p.ClusterID, "カスタムの場所": p.CustomLocationID} {
		if !armIDRe.MatchString(id) {
			return fmt.Errorf("%s のリソース ID が正しくありません", name)
		}
	}
	if p.LogicalNetworkID != "" && !armIDRe.MatchString(p.LogicalNetworkID) {
		return errors.New("論理ネットワークのリソース ID が正しくありません")
	}
	if p.ReplaceNIC && p.LogicalNetworkID == "" {
		return errors.New("NIC の置き換えには論理ネットワークが必要です")
	}
	if p.PrivateIP != "" {
		if a, err := netip.ParseAddr(p.PrivateIP); err != nil || !a.Is4() {
			return errors.New("IP アドレスは IPv4 の形式で入力してください")
		}
	}
	if n := strings.TrimSpace(p.LocalVMName); n == "" || len(n) > 100 || strings.ContainsAny(n, "\x00\r\n") {
		return errors.New("VM 名が正しくありません")
	}
	if p.ExpectedVMID != "" && !vmIDRe.MatchString(p.ExpectedVMID) {
		return errors.New("VM ID が正しくありません")
	}
	if !dnsRe.MatchString(p.ClusterName) {
		return errors.New("クラスター名 (接続先) が正しくありません。接続設定でクラスター名を指定してください")
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = 900
	}
	if p.TimeoutSeconds < 60 || p.TimeoutSeconds > 3600 {
		return errors.New("タイムアウトは 60〜3600 秒で指定してください")
	}
	if p.HostUser != "" && p.HostPassword == "" {
		return errors.New("ホスト ユーザーを指定する場合は、ホスト パスワードも入力してください")
	}
	if p.Mode == ModeExecute && (p.GuestUser == "" || p.GuestPassword == "") {
		return errors.New("実行にはゲスト OS の管理者資格情報が必要です")
	}
	if p.AccessToken == "" {
		return errors.New("Azure にサインインしていません")
	}
	return nil
}

// Secrets returns every secret value of the run, for log redaction.
func (p *Params) secrets() []string {
	var out []string
	for _, s := range []string{p.AccessToken, p.HostPassword, p.GuestPassword} {
		if len(s) >= 4 {
			out = append(out, s)
		}
	}
	return out
}

// Runner executes one hydration run, sending output lines to out.
type Runner interface {
	Run(ctx context.Context, p Params, out func(line string)) error
}

// ConfigJSON renders the toolkit's registration JSON.
func (p *Params) ConfigJSON() ([]byte, error) {
	m := map[string]any{
		"TenantId": p.TenantID, "SubscriptionId": p.SubscriptionID, "ResourceGroup": p.ResourceGroup,
		"MachineName": p.MachineName, "Location": p.Location, "ClusterId": p.ClusterID,
		"CustomLocationId": p.CustomLocationID, "LocalVmName": p.LocalVMName, "OsType": "Windows",
		"StackHciApiVersion": "2026-07-01-preview", "NetworkInterfaceIds": []string{}, "DataDiskIds": []string{},
	}
	if p.LogicalNetworkID != "" {
		m["LogicalNetworkId"] = p.LogicalNetworkID
	}
	if p.ExpectedVMID != "" {
		m["ExpectedVmId"] = p.ExpectedVMID
	}
	return json.MarshalIndent(m, "", "  ")
}

// PowerShellRunner runs the embedded toolkit with powershell.exe (Windows PowerShell 5.1).
type PowerShellRunner struct {
	WorkDir string // parent of the per-run temp directories; empty = os temp dir
}

func extract(dst string) error {
	return fs.WalkDir(toolkitFS, "toolkit", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := toolkitFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, filepath.Base(path)), b, 0o600)
	})
}

func (r PowerShellRunner) Run(ctx context.Context, p Params, out func(string)) error {
	dir, err := os.MkdirTemp(r.WorkDir, "hvcm-hydration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := extract(dir); err != nil {
		return err
	}
	cfg, err := p.ConfigJSON()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(dir, "hvcm-runner.ps1"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HVCM_MODE="+p.Mode, "HVCM_CLUSTER="+p.ClusterName, "HVCM_AZ_USER="+p.AzureUser, "HVCM_AZ_TOKEN="+p.AccessToken,
		"HVCM_HOST_USER="+p.HostUser, "HVCM_HOST_PASS="+p.HostPassword,
		"HVCM_GUEST_USER="+p.GuestUser, "HVCM_GUEST_PASS="+p.GuestPassword,
		"HVCM_TIMEOUT="+strconv.Itoa(p.TimeoutSeconds), "HVCM_REPLACE_NIC="+b2s(p.ReplaceNIC), "HVCM_CONVERT_DHCP="+b2s(p.ConvertDHCP), "HVCM_PRIVATE_IP="+p.PrivateIP, "HVCM_MOVE_STORAGE="+b2s(p.MoveStorage), "HVCM_CLEAN_FAILED="+b2s(p.CleanFailed))
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("powershell.exe を起動できません: %w", err)
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			out(sc.Text())
		}
		close(done)
	}()
	werr := cmd.Wait()
	pw.Close()
	<-done
	if werr != nil {
		return fmt.Errorf("ツールキットが失敗しました (%v)", werr)
	}
	return nil
}

func b2s(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// MockRunner simulates a run without PowerShell or Azure.
type MockRunner struct{ Delay time.Duration }

func (m MockRunner) Run(ctx context.Context, p Params, out func(string)) error {
	steps := []string{
		"[mock] Azure にサインイン済み: " + p.AzureUser,
		"[mock] VM '" + p.LocalVMName + "' の所有ノードに接続しました",
		"[mock] ステージ 1/3: Azure Local VM として登録 (" + p.MachineName + ")",
		"[mock] ステージ 2/3: NIC の処理",
		"[mock] ステージ 3/3: Azure Arc エージェントの登録",
	}
	if p.Mode == ModeWhatIf {
		steps = append(steps, "[mock] WhatIf: 変更は行いません")
	}
	for _, s := range steps {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.Delay):
		}
		out(s)
	}
	return nil
}

// Run is one tracked execution.
type Run struct {
	ID       string    `json:"id"`
	VM       string    `json:"vm"`
	Mode     string    `json:"mode"`
	Status   string    `json:"status"` // running | done | failed
	Error    string    `json:"error,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	lines    []string
	dropped  int
}

// View is a run plus the log lines after cursor `since`.
type View struct {
	Run
	Lines []string `json:"lines"`
	Next  int      `json:"next"`
}

// Manager tracks runs; only one runs at a time because a run changes the VM and the Azure resources.
type Manager struct {
	Runner Runner

	mu     sync.Mutex
	runs   map[string]*Run
	order  []string
	active string
	seq    int
}

func NewManager(r Runner) *Manager { return &Manager{Runner: r, runs: map[string]*Run{}} }

var ErrBusy = errors.New("別のハイドレーションが実行中です。完了してから再実行してください")

func redact(line string, secrets []string) string {
	for _, s := range secrets {
		line = strings.ReplaceAll(line, s, "********")
	}
	return line
}

// Start validates p and runs it in the background.
func (m *Manager) Start(p Params, onDone ...func(run Run, tail []string)) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.active != "" {
		m.mu.Unlock()
		return "", ErrBusy
	}
	m.seq++
	id := fmt.Sprintf("h%d-%d", time.Now().Unix(), m.seq)
	run := &Run{ID: id, VM: p.LocalVMName, Mode: p.Mode, Status: "running", Started: time.Now()}
	m.runs[id], m.active = run, id
	m.order = append(m.order, id)
	for len(m.order) > maxRuns {
		delete(m.runs, m.order[0])
		m.order = m.order[1:]
	}
	m.mu.Unlock()

	secrets := p.secrets()
	add := func(line string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		run.lines = append(run.lines, redact(line, secrets))
		if len(run.lines) > maxLines {
			run.lines = run.lines[1:]
			run.dropped++
		}
	}
	go func() {
		limit := time.Duration(p.TimeoutSeconds+600) * time.Second
		if p.MoveStorage {
			limit += 6 * time.Hour // copying large disks must not be interrupted
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		err := m.Runner.Run(ctx, p, add)
		m.mu.Lock()
		run.Finished = time.Now()
		run.Status = "done"
		if err != nil {
			run.Status, run.Error = "failed", redact(err.Error(), secrets)
		}
		m.active = ""
		result, tail := *run, append([]string(nil), run.lines[max(0, len(run.lines)-40):]...)
		m.mu.Unlock()
		for _, f := range onDone {
			f(result, tail)
		}
	}()
	return id, nil
}

// Get returns the run and its log lines from absolute cursor since.
func (m *Manager) Get(id string, since int) (View, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return View{}, false
	}
	v := View{Run: *r, Lines: []string{}}
	v.Run.lines = nil
	start := since - r.dropped
	if start < 0 {
		start = 0
	}
	if start < len(r.lines) {
		v.Lines = append(v.Lines, r.lines[start:]...)
	}
	v.Next = r.dropped + len(r.lines)
	return v, true
}

// Active returns the id of the running run, if any.
func (m *Manager) Active() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}
