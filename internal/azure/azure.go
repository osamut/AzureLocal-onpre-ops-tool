// Package azure signs the user in to Azure (device code or browser + PKCE) and reads ARM resources.
// Tokens are kept in memory only; only tenant / subscription / resource group / location are saved.
package azure

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Public client id of the Azure CLI, the same one the Update Assistant uses.
const (
	ClientID   = "04b07795-8ddb-461a-bbee-02f9e1bf7b46"
	Scope      = "https://management.azure.com/.default offline_access openid profile"
	defLogin   = "https://login.microsoftonline.com"
	defARM     = "https://management.azure.com"
	refreshAt  = 40 * time.Minute
	stateTTL   = 10 * time.Minute
	maxBody    = 4 << 20
	maxPages   = 10
	deviceWait = 15 * time.Minute
)

var (
	guidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	rgRe   = regexp.MustCompile(`^[\w.()-]{1,90}$`)
	locRe  = regexp.MustCompile(`^[a-z0-9]{2,30}$`)
)

// Config is what is persisted (no secrets).
type Config struct {
	Tenant        string `json:"tenant"`
	Subscription  string `json:"subscription"`
	ResourceGroup string `json:"resourceGroup"`
	Location      string `json:"location"`
}

func (c Config) Validate() error {
	if c.Tenant != "" && !guidRe.MatchString(c.Tenant) {
		return errors.New("テナント ID は GUID で指定してください")
	}
	if c.Subscription != "" && !guidRe.MatchString(c.Subscription) {
		return errors.New("サブスクリプション ID は GUID で指定してください")
	}
	if c.ResourceGroup != "" && !rgRe.MatchString(c.ResourceGroup) {
		return errors.New("リソース グループ名が正しくありません")
	}
	if c.Location != "" && !locRe.MatchString(c.Location) {
		return errors.New("リージョンは japaneast のような小文字の名前で指定してください")
	}
	return nil
}

// Status is the state shown in the UI.
type Status struct {
	Config    Config `json:"config"`
	SignedIn  bool   `json:"signedIn"`
	User      string `json:"user,omitempty"`
	Pending   bool   `json:"pending"`
	UserCode  string `json:"userCode,omitempty"`
	VerifyURL string `json:"verifyUrl,omitempty"`
	Error     string `json:"error,omitempty"`
}

type token struct {
	access, refresh, user string
	expires               time.Time
}

type browserState struct {
	verifier, redirect, ret string
	tenant                  string
	at                      time.Time
}

// Manager holds the sign-in state.
type Manager struct {
	LoginBase string
	ARMBase   string
	HTTP      *http.Client
	Mock      bool // no network: sign-in succeeds immediately and Resources returns sample data

	path string
	mu   sync.Mutex
	cfg  Config
	tok  token
	err  string

	dev     *devicePending
	states  map[string]browserState
	refresh sync.Mutex
}

type devicePending struct {
	userCode, url string
	cancel        context.CancelFunc
}

// NewManager loads the saved settings from path (empty = no persistence).
func NewManager(path string) *Manager {
	m := &Manager{LoginBase: defLogin, ARMBase: defARM, HTTP: &http.Client{Timeout: 30 * time.Second}, path: path, states: map[string]browserState{}}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &m.cfg)
			if m.cfg.Validate() != nil {
				m.cfg = Config{}
			}
		}
	}
	return m
}

func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetConfig validates and saves the settings. Changing the tenant signs the user out.
func (m *Manager) SetConfig(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	if !strings.EqualFold(c.Tenant, m.cfg.Tenant) {
		m.tok = token{}
	}
	m.cfg = c
	path := m.path
	m.mu.Unlock()
	if path == "" {
		return nil
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(path, b, 0o600)
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Status{Config: m.cfg, SignedIn: m.tok.access != "" || m.tok.refresh != "", User: m.tok.user, Error: m.err}
	if m.dev != nil {
		s.Pending, s.UserCode, s.VerifyURL = true, m.dev.userCode, m.dev.url
	}
	return s
}

func (m *Manager) SignOut() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dev != nil {
		m.dev.cancel()
		m.dev = nil
	}
	m.tok, m.err = token{}, ""
}

func tenantPath(tenant string) string {
	if tenant == "" {
		return "organizations"
	}
	return url.PathEscape(tenant)
}

func (m *Manager) form(ctx context.Context, endpoint string, v url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("unexpected response (%d)", resp.StatusCode)
	}
	return nil
}

type tokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func (m *Manager) store(t tokenResp) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok.access = t.AccessToken
	if t.RefreshToken != "" {
		m.tok.refresh = t.RefreshToken
	}
	m.tok.expires = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	if u := userFromIDToken(t.IDToken); u != "" {
		m.tok.user = u
	}
	m.err = ""
}

func userFromIDToken(id string) string {
	parts := strings.Split(id, ".")
	if len(parts) < 2 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Preferred string `json:"preferred_username"`
		UPN       string `json:"upn"`
		Email     string `json:"email"`
	}
	_ = json.Unmarshal(b, &c)
	for _, s := range []string{c.Preferred, c.UPN, c.Email} {
		if s != "" {
			return s
		}
	}
	return ""
}

func (m *Manager) setErr(msg string) {
	m.mu.Lock()
	m.err = msg
	m.mu.Unlock()
}

// StartDevice begins the device code flow and returns the code to show the user.
func (m *Manager) StartDevice(ctx context.Context) (userCode, verifyURL string, err error) {
	if m.Mock {
		m.MockSignIn("admin@contoso.onmicrosoft.com")
		return "", "", nil
	}
	cfg := m.Config()
	var dc struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		VerifyURI  string `json:"verification_uri"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
		Error      string `json:"error"`
		Desc       string `json:"error_description"`
	}
	base := m.LoginBase + "/" + tenantPath(cfg.Tenant) + "/oauth2/v2.0/"
	if err := m.form(ctx, base+"devicecode", url.Values{"client_id": {ClientID}, "scope": {Scope}}, &dc); err != nil {
		return "", "", err
	}
	if dc.Error != "" || dc.DeviceCode == "" {
		return "", "", fmt.Errorf("デバイス コードを取得できません: %s", firstLine(dc.Desc, dc.Error))
	}
	pctx, cancel := context.WithTimeout(context.Background(), deviceWait)
	m.mu.Lock()
	if m.dev != nil {
		m.dev.cancel()
	}
	m.dev = &devicePending{userCode: dc.UserCode, url: dc.VerifyURI, cancel: cancel}
	me := m.dev
	m.err = ""
	m.mu.Unlock()
	interval := time.Duration(dc.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	go m.pollDevice(pctx, me, base, dc.DeviceCode, interval)
	return dc.UserCode, dc.VerifyURI, nil
}

func (m *Manager) pollDevice(ctx context.Context, me *devicePending, base, code string, interval time.Duration) {
	finish := func(msg string) {
		m.mu.Lock()
		if m.dev == me {
			m.dev = nil
			if msg != "" {
				m.err = msg
			}
		}
		m.mu.Unlock()
		me.cancel()
	}
	for {
		select {
		case <-ctx.Done():
			finish("サインインがキャンセルまたはタイムアウトしました")
			return
		case <-time.After(interval):
		}
		var t tokenResp
		err := m.form(ctx, base+"token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "client_id": {ClientID}, "device_code": {code}}, &t)
		if err != nil {
			continue
		}
		switch t.Error {
		case "":
			m.store(t)
			finish("")
			return
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		default:
			finish("サインインに失敗しました: " + firstLine(t.Description, t.Error))
			return
		}
	}
}

func firstLine(parts ...string) string {
	for _, s := range parts {
		if s != "" {
			if i := strings.IndexAny(s, "\r\n"); i > 0 {
				s = s[:i]
			}
			return s
		}
	}
	return ""
}

func randStr(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// StartBrowser returns the Microsoft sign-in URL. redirect is http://localhost:<port>; ret is where to
// send the browser after the callback (the origin the user is using).
func (m *Manager) StartBrowser(redirect, ret string) string {
	if m.Mock {
		m.MockSignIn("admin@contoso.onmicrosoft.com")
		return ret + "/#tab=settings"
	}
	cfg := m.Config()
	verifier := randStr(48)
	sum := sha256.Sum256([]byte(verifier))
	state := randStr(24)
	m.mu.Lock()
	for k, v := range m.states {
		if time.Since(v.at) > stateTTL {
			delete(m.states, k)
		}
	}
	m.states[state] = browserState{verifier: verifier, redirect: redirect, ret: ret, tenant: cfg.Tenant, at: time.Now()}
	m.mu.Unlock()
	q := url.Values{"client_id": {ClientID}, "response_type": {"code"}, "redirect_uri": {redirect}, "response_mode": {"query"},
		"scope": {Scope}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "prompt": {"select_account"}}
	return m.LoginBase + "/" + tenantPath(cfg.Tenant) + "/oauth2/v2.0/authorize?" + q.Encode()
}

// HasState reports whether state belongs to a sign-in started by this process.
func (m *Manager) HasState(state string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[state]
	return ok && time.Since(s.at) <= stateTTL
}

// HandleCallback completes the browser flow and returns the URL to redirect the browser to.
func (m *Manager) HandleCallback(ctx context.Context, code, state, errParam string) string {
	m.mu.Lock()
	s, ok := m.states[state]
	delete(m.states, state)
	m.mu.Unlock()
	if !ok || time.Since(s.at) > stateTTL {
		return "/"
	}
	back := s.ret + "/#tab=settings"
	if errParam != "" || code == "" {
		m.setErr("サインインに失敗しました: " + firstLine(errParam, "cancelled"))
		return back
	}
	var t tokenResp
	base := m.LoginBase + "/" + tenantPath(s.tenant) + "/oauth2/v2.0/"
	err := m.form(ctx, base+"token", url.Values{"grant_type": {"authorization_code"}, "client_id": {ClientID}, "code": {code},
		"redirect_uri": {s.redirect}, "code_verifier": {s.verifier}, "scope": {Scope}}, &t)
	switch {
	case err != nil:
		m.setErr("サインインに失敗しました: " + err.Error())
	case t.Error != "":
		m.setErr("サインインに失敗しました: " + firstLine(t.Description, t.Error))
	default:
		m.store(t)
	}
	return back
}

// AccessToken returns a valid ARM token, refreshing it when it expires soon.
func (m *Manager) AccessToken(ctx context.Context) (tok, user string, err error) {
	m.mu.Lock()
	t := m.tok
	tenant := m.cfg.Tenant
	m.mu.Unlock()
	if t.access == "" && t.refresh == "" {
		return "", "", errors.New("Azure にサインインしていません")
	}
	if t.access != "" && time.Until(t.expires) > refreshAt {
		return t.access, t.user, nil
	}
	m.refresh.Lock()
	defer m.refresh.Unlock()
	m.mu.Lock()
	t = m.tok
	m.mu.Unlock()
	if t.access != "" && time.Until(t.expires) > refreshAt {
		return t.access, t.user, nil
	}
	if t.refresh == "" {
		if t.access != "" && time.Until(t.expires) > 2*time.Minute {
			return t.access, t.user, nil
		}
		return "", "", errors.New("サインインの有効期限が切れました。再度サインインしてください")
	}
	var r tokenResp
	err = m.form(ctx, m.LoginBase+"/"+tenantPath(tenant)+"/oauth2/v2.0/token",
		url.Values{"grant_type": {"refresh_token"}, "client_id": {ClientID}, "refresh_token": {t.refresh}, "scope": {Scope}}, &r)
	if err != nil || r.Error != "" || r.AccessToken == "" {
		if t.access != "" && time.Until(t.expires) > 2*time.Minute {
			return t.access, t.user, nil
		}
		m.mu.Lock()
		m.tok = token{}
		m.mu.Unlock()
		return "", "", errors.New("サインインの有効期限が切れました。再度サインインしてください")
	}
	m.store(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tok.access, m.tok.user, nil
}

// Item is one ARM resource shown in a dropdown.
type Item struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Location      string `json:"location"`
	ResourceGroup string `json:"resourceGroup"`
	// ClusterID: the HCI cluster a custom location belongs to. CustomLocationID: where a logical network is.
	ClusterID        string `json:"clusterId,omitempty"`
	CustomLocationID string `json:"customLocationId,omitempty"`
	// Pools are the VM IP ranges ("start-end") of a logical network.
	Pools []string `json:"pools,omitempty"`
	// LogicalNetworkID is the logical network a network interface is connected to.
	LogicalNetworkID string `json:"logicalNetworkId,omitempty"`
	extensions       []string
}

var (
	errInvalidID = errors.New("invalid resource id")
	errNotRead   = errors.New("resource could not be read")
)

// Resources are the registration targets the hydration dialog offers.
type Resources struct {
	Clusters        []Item `json:"clusters"`
	CustomLocations []Item `json:"customLocations"`
	LogicalNetworks []Item `json:"logicalNetworks"`
	// NetworkInterfaces name the logical network of Azure-managed VM adapters in the VM list.
	NetworkInterfaces []Item   `json:"networkInterfaces"`
	Warnings          []string `json:"warnings,omitempty"`
}

func rgOf(id string) string {
	p := strings.Split(id, "/")
	for i := 0; i+1 < len(p); i++ {
		if strings.EqualFold(p[i], "resourceGroups") {
			return p[i+1]
		}
	}
	return ""
}

func (m *Manager) list(ctx context.Context, tok, sub, provider, api string) ([]Item, error) {
	next := fmt.Sprintf("%s/subscriptions/%s/providers/%s?api-version=%s", m.ARMBase, sub, provider, api)
	var out []Item
	for page := 0; next != "" && page < maxPages; page++ {
		if !strings.HasPrefix(next, m.ARMBase+"/") {
			return nil, errors.New("unexpected nextLink")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := m.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			var e struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal(b, &e)
			return nil, fmt.Errorf("%s: HTTP %d %s", provider, resp.StatusCode, firstLine(e.Error.Message))
		}
		var v struct {
			Value []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Location string `json:"location"`
				Extended struct {
					Name string `json:"name"`
				} `json:"extendedLocation"`
				Properties struct {
					Extensions []string `json:"clusterExtensionIds"`
					Subnets    []struct {
						Properties struct {
							IPPools []struct {
								Start string `json:"start"`
								End   string `json:"end"`
								Type  string `json:"ipPoolType"`
							} `json:"ipPools"`
						} `json:"properties"`
					} `json:"subnets"`
					IPConfigurations []struct {
						Properties struct {
							Subnet struct {
								ID string `json:"id"`
							} `json:"subnet"`
						} `json:"properties"`
					} `json:"ipConfigurations"`
				} `json:"properties"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		for _, r := range v.Value {
			var pools []string
			for _, s := range r.Properties.Subnets {
				for _, p := range s.Properties.IPPools {
					if !strings.EqualFold(p.Type, "vippool") {
						pools = append(pools, p.Start+"-"+p.End)
					}
				}
			}
			lnet := ""
			if c := r.Properties.IPConfigurations; len(c) > 0 {
				lnet = c[0].Properties.Subnet.ID
			}
			out = append(out, Item{ID: r.ID, Name: r.Name, Location: r.Location, ResourceGroup: rgOf(r.ID), CustomLocationID: r.Extended.Name, Pools: pools, LogicalNetworkID: lnet, extensions: r.Properties.Extensions})
		}
		next = v.NextLink
	}
	return out, nil
}

// Resources lists clusters, custom locations and logical networks of the configured subscription.
func (m *Manager) Resources(ctx context.Context) (Resources, error) {
	cfg := m.Config()
	if m.Mock {
		return mockResources(), nil
	}
	if cfg.Subscription == "" {
		return Resources{}, errors.New("サブスクリプション ID を設定してください")
	}
	tok, _, err := m.AccessToken(ctx)
	if err != nil {
		return Resources{}, err
	}
	res := Resources{Clusters: []Item{}, CustomLocations: []Item{}, LogicalNetworks: []Item{}, NetworkInterfaces: []Item{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	get := func(dst *[]Item, provider, api string) {
		defer wg.Done()
		items, err := m.list(ctx, tok, cfg.Subscription, provider, api)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			res.Warnings = append(res.Warnings, err.Error())
			return
		}
		if items != nil {
			*dst = items
		}
	}
	wg.Add(4)
	go get(&res.Clusters, "Microsoft.AzureStackHCI/clusters", "2024-04-01")
	go get(&res.CustomLocations, "Microsoft.ExtendedLocation/customLocations", "2021-08-31-preview")
	go get(&res.LogicalNetworks, "Microsoft.AzureStackHCI/logicalNetworks", "2024-01-01")
	go get(&res.NetworkInterfaces, "Microsoft.AzureStackHCI/networkInterfaces", "2024-01-01")
	wg.Wait()
	if failed := m.linkClusters(ctx, tok, res.CustomLocations); len(failed) > 0 {
		res.Warnings = append(res.Warnings, "カスタムの場所のクラスターを確認できません: "+strings.Join(failed, ", "))
	}
	return res, nil
}

func mockResources() Resources {
	sub := "/subscriptions/22222222-2222-2222-2222-222222222222/resourceGroups/rg-azurelocal-lab/providers/"
	return Resources{
		Clusters:        []Item{{ID: sub + "Microsoft.AzureStackHCI/clusters/HV-CLUSTER", Name: "HV-CLUSTER", Location: "japaneast", ResourceGroup: "rg-azurelocal-lab"}},
		CustomLocations: []Item{{ID: sub + "Microsoft.ExtendedLocation/customLocations/cl-lab", Name: "cl-lab", Location: "japaneast", ResourceGroup: "rg-azurelocal-lab", ClusterID: sub + "Microsoft.AzureStackHCI/clusters/HV-CLUSTER"}},
		LogicalNetworks: []Item{{ID: sub + "Microsoft.AzureStackHCI/logicalNetworks/lnet-vm", Name: "lnet-vm", Pools: []string{"10.20.0.100-10.20.0.200"}, Location: "japaneast", ResourceGroup: "rg-azurelocal-lab", CustomLocationID: sub + "Microsoft.ExtendedLocation/customLocations/cl-lab"}},
	}
}

// MockSignIn marks the manager signed in with a fake identity (used by the mock backend and tests).
func (m *Manager) MockSignIn(user string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = token{access: "mock-token", refresh: "", user: user, expires: time.Now().Add(24 * time.Hour)}
	m.err = ""
}
