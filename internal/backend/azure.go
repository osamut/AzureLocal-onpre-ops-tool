package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// AzureInfo is the Azure Arc registration found on the cluster nodes (azcmagent show).
type AzureInfo struct {
	Tenant        string `json:"tenant"`
	Subscription  string `json:"subscription"`
	ResourceGroup string `json:"resourceGroup"`
	Location      string `json:"location"`
	Cluster       string `json:"cluster"`
}

// HostAccess is how the hydration toolkit reaches the cluster: the cluster (or node) name and the
// optional account configured for the jump host.
type HostAccess struct {
	Cluster  string
	User     string
	Password string
}

// AzureHost is implemented by backends that can read the Azure registration of the cluster nodes.
type AzureHost interface {
	AzureDiscover(ctx context.Context) (AzureInfo, error)
	HostAccess() HostAccess
}

// azcmagent show is read-only. Each node is tried until one reports a registration.
const psAzDiscover = psUpNodes + `$r=$null;foreach($n in $nodes){try{$j=Invoke-Command -ComputerName $n -ScriptBlock{& "$env:ProgramFiles\AzureConnectedMachineAgent\azcmagent.exe" show -j} -ErrorAction Stop | Out-String | ConvertFrom-Json;if($j.subscriptionId){$r=[pscustomobject]@{tenant="$($j.tenantId)";subscription="$($j.subscriptionId)";resourceGroup="$($j.resourceGroup)";location="$($j.location)";cluster="$($a.cluster)"};break}}catch{}};if(-not $r){throw 'NOTFOUND: Azure Arc registration not found on the cluster nodes'};$r` + jsonTail

func (p *PowerShell) AzureDiscover(ctx context.Context) (AzureInfo, error) {
	b, err := p.run(ctx, psAzDiscover, nil)
	if err != nil {
		return AzureInfo{}, err
	}
	var in AzureInfo
	if err := json.Unmarshal(b, &in); err != nil {
		return AzureInfo{}, fmt.Errorf("decode azure info: %w", err)
	}
	return in, nil
}

func (p *PowerShell) HostAccess() HostAccess {
	p.mu.RLock()
	defer p.mu.RUnlock()
	pw := p.remotePassword
	if pw == "" {
		pw = os.Getenv("HVCM_REMOTE_PASSWORD")
	}
	host := p.remoteHost
	if p.Cluster != "" {
		host = p.Cluster
	}
	if host == "" {
		host = p.remoteHost
	}
	user := p.remoteUser
	if pw == "" {
		// a saved user name without its (never saved) password is unusable: connect as the current user
		user = ""
	}
	return HostAccess{Cluster: strings.TrimSpace(host), User: user, Password: pw}
}

func (m *Mock) AzureDiscover(ctx context.Context) (AzureInfo, error) {
	return AzureInfo{Tenant: "11111111-1111-1111-1111-111111111111", Subscription: "22222222-2222-2222-2222-222222222222",
		ResourceGroup: "rg-azurelocal-lab", Location: "japaneast", Cluster: "HV-CLUSTER"}, nil
}

func (m *Mock) HostAccess() HostAccess { return HostAccess{Cluster: "HV-CLUSTER"} }
