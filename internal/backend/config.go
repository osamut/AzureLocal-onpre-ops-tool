package backend

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// userPattern allows DOMAIN\user or user@domain with ASCII characters only.
var userPattern = regexp.MustCompile(`^([A-Za-z0-9._-]{1,64}\\[A-Za-z0-9._-]{1,64}|[A-Za-z0-9._-]{1,64}@[A-Za-z0-9.-]{1,255}|[A-Za-z0-9._-]{1,64})$`)

// ErrNotConfigured is returned while no cluster/Network Controller has been chosen in the UI yet.
var ErrNotConfigured = errors.New("not configured: choose the cluster and Network Controller in the Settings tab")

// Readiness is implemented by backends that stay idle until they have been configured.
type Readiness interface {
	Configured() bool
	SetConfigured(bool)
}

// CacheKey identifies the target (cluster, jump host, user) so cached data is only reused for the same one.
func (c Config) CacheKey() string {
	if c.Cluster == "" && c.RemoteHost == "" {
		return ""
	}
	return strings.ToLower(c.Cluster + "|" + c.RemoteHost + "|" + c.RemoteUser + "|" + c.NCUser)
}

// LoadConfig reads a saved configuration; ok is false when the file does not exist.
func LoadConfig(path string) (c Config, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, false, err
	}
	// Files written before the SDN switch existed: a saved Network Controller URI meant SDN was on.
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) == nil {
		if _, has := raw["sdn"]; !has && c.NCURI != "" {
			c.SDN = true
		}
	}
	return c, true, c.Validate()
}

// SaveConfig stores the configuration (never the password).
func SaveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// Config is the runtime-changeable connection configuration of a backend.
type Config struct {
	Backend    string `json:"backend"`    // read-only: "mock" or "powershell"
	Cluster    string `json:"cluster"`    // failover cluster name/FQDN; empty = the cluster of the machine running the cmdlets
	RemoteHost string `json:"remoteHost"` // jump host for Invoke-Command; empty = run locally
	RemoteUser string `json:"remoteUser"` // optional DOMAIN\user for the jump host
	SDN        bool   `json:"sdn"`        // manage SDN (Network Controller); false = plain Hyper-V cluster tool
	NCURI      string `json:"ncUri"`      // Network Controller REST URI (used only when SDN is on)
	NCUser     string `json:"ncUser"`     // optional DOMAIN\user for the Network Controller REST/cmdlet calls (empty = executing identity)
	// NCPassword is input-only: Config() never fills it, so it is neither returned nor saved.
	NCPassword string `json:"ncPassword,omitempty"`
	DNS        bool   `json:"dns"`        // read DNS information from DNSServer
	DNSServer  string `json:"dnsServer"`  // DNS server host name (used only when DNS is on)
}

// Configurable is implemented by backends whose connection can be changed at runtime.
// A non-empty password replaces the stored one; it is never returned by Config.
type Configurable interface {
	Config() Config
	HasPassword() bool
	SetConfig(c Config, password string) error
}

// Validate checks the user-editable fields.
func (c Config) Validate() error {
	if c.Cluster != "" && !nodePattern.MatchString(c.Cluster) {
		return badRequest("invalid cluster name %q", c.Cluster)
	}
	if c.RemoteHost != "" && !nodePattern.MatchString(c.RemoteHost) {
		return badRequest("invalid remote host %q", c.RemoteHost)
	}
	if c.RemoteUser != "" && !userPattern.MatchString(c.RemoteUser) {
		return badRequest("invalid remote user")
	}
	if c.NCUser != "" && !userPattern.MatchString(c.NCUser) {
		return badRequest("invalid network controller user")
	}
	if c.DNS && c.DNSServer == "" {
		return badRequest("DNS server is required when DNS is enabled")
	}
	if c.DNSServer != "" && !nodePattern.MatchString(c.DNSServer) {
		return badRequest("invalid DNS server %q", c.DNSServer)
	}
	if c.SDN && c.NCURI == "" {
		return badRequest("network controller URI is required when SDN is enabled")
	}
	if c.NCURI != "" {
		u, err := url.Parse(c.NCURI)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return badRequest("network controller URI must be an http(s) URL without credentials")
		}
		if u.Scheme == "http" {
			if h := strings.ToLower(u.Hostname()); h != "localhost" && h != "127.0.0.1" && h != "::1" {
				return badRequest("network controller URI must use https")
			}
		}
	}
	return nil
}
