package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ConsistencyHost collects, read-only, the configuration that the cluster, Hyper-V, MOC, the update
// service and ECE each hold, so it can be compared with Azure.
type ConsistencyHost interface {
	ConsistencyData(ctx context.Context) (json.RawMessage, error)
}

// Each source is read separately: a failed one is reported in "errors" and is not judged.
const psConsistency = `$WarningPreference='SilentlyContinue';$VerbosePreference='SilentlyContinue';$ProgressPreference='SilentlyContinue';` + psUpNodes + `$r=@{errors=@();time=[DateTime]::UtcNow.ToString('s')}
function Src($k,[scriptblock]$b){try{$r[$k]=@(& $b)}catch{$r.errors+="${k}: $($_.Exception.Message)"}}
Src nodes {Get-ClusterNode @cp | ForEach-Object {@{n="$($_.Name)";s="$($_.State)"}}}
Src roles {Get-ClusterGroup @cp | Where-Object {$_.GroupType -eq 'VirtualMachine'} | ForEach-Object {$p=$_ | Get-ClusterResource | Where-Object {"$($_.ResourceType)" -like 'Virtual Machine Config*'} | Get-ClusterParameter;@{n="$($_.Name)";o="$($_.OwnerNode)";s="$($_.State)";id="$(($p | Where-Object Name -eq VmID).Value)";path="$(($p | Where-Object Name -eq VmStoreRootPath).Value)"}}}
Src services {Get-ClusterResource @cp | Where-Object {$_.Name -match 'MOC Cloud|Azure Stack HCI'} | ForEach-Object {@{n="$($_.Name)";s="$($_.State)";o="$($_.OwnerNode)"}}}
Src localVms {$j=Invoke-Command -ComputerName $nodes -ScriptBlock{$ErrorActionPreference='Stop';ConvertTo-Json -Depth 4 -Compress -InputObject @(Get-VM | ForEach-Object {@{n="$($_.Name)";node=$env:COMPUTERNAME;id="$($_.Id)";s="$($_.State)";macs=@($_ | Get-VMNetworkAdapter | ForEach-Object {"$($_.MacAddress)"});disks=@($_ | Get-VMHardDiskDrive | ForEach-Object {"$($_.Path)"})}})}
$j | ForEach-Object {$_ | ConvertFrom-Json} | ForEach-Object {$_}}
try{$j=Invoke-Command -ComputerName $nodes[0] -WarningAction SilentlyContinue -ScriptBlock{
$ErrorActionPreference='Stop';$WarningPreference='SilentlyContinue';$VerbosePreference='SilentlyContinue';$ProgressPreference='SilentlyContinue'
$r=@{errors=@()}
function Src($k,[scriptblock]$b){try{$r[$k]=@(& $b)}catch{$r.errors+="${k}: $($_.Exception.Message)"}}
function Each($x){$x | ForEach-Object {$_}}
$g='Default_Group'
Src hci {Get-AzureStackHCI | ForEach-Object {@{reg="$($_.RegistrationStatus)";conn="$($_.ConnectionStatus)";name="$($_.AzureResourceName)"}}}
Src stamp {Get-StampInformation | ForEach-Object {@{stamp="$($_.StampVersion)"}}}
Src env {Get-SolutionUpdateEnvironment | ForEach-Object {@{version="$($_.CurrentVersion)";state="$($_.State)"}}}
Src plans {Get-ActionPlanInstances | Where-Object {$_.StartDateTime -gt (Get-Date).AddDays(-3) -and "$($_.Status)" -ne 'Completed'} | Select-Object -First 8 | ForEach-Object {@{n="$($_.ActionPlanName)";s="$($_.Status)";t="$($_.StartDateTime)"}}}
Src mocNodes {Each (Get-MocNode -location MocLocation) | ForEach-Object {@{n="$($_.name)";s="$($_.properties.statuses.HealthState)"}}}
Src mocContainers {Each (Get-MocContainer -location MocLocation) | ForEach-Object {@{n="$($_.name)";path="$($_.properties.path)";exists=[bool]($_.properties.path -and (Test-Path -LiteralPath $_.properties.path))}}}
Src mocVms {Each (Get-MocVirtualMachine -group $g) | ForEach-Object {$j=$_ | ConvertTo-Json -Depth 8 -Compress;@{n="$($_.name)";refs=@([regex]::Matches($j,'"([^"\\]+(?:-nic\d+-[0-9a-f\-]{36}-[^"\\]+|-OsDisk))"','IgnoreCase') | ForEach-Object {$_.Groups[1].Value} | Select-Object -Unique)}}}
Src mocNics {Each (Get-MocNetworkInterface -group $g) | ForEach-Object {$j=$_ | ConvertTo-Json -Depth 8 -Compress;@{n="$($_.name)";mac="$([regex]::Match($j,'"macaddress":"([^"]*)"','IgnoreCase').Groups[1].Value)"}}}
Src mocDisks {Each (Get-MocVirtualHardDisk -group $g) | ForEach-Object {$p=$_.properties;@{n="$($_.name)";path="$($p.path)";vm="$($p.virtualmachinename)";exists=[bool]($p.path -and (Test-Path -LiteralPath $p.path))}}}
$r.node=$env:COMPUTERNAME
$r | ConvertTo-Json -Depth 6 -Compress} | ConvertFrom-Json
foreach($p in $j.PSObject.Properties){if($p.Name -eq 'errors'){$r.errors+=@($p.Value)}elseif($p.Name -notlike 'PS*' -and $p.Name -ne 'RunspaceId'){$r[$p.Name]=$p.Value}}
}catch{$m=$_.Exception.Message;$r.errors+=@('hci','stamp','env','plans','mocNodes','mocContainers','mocVms','mocNics','mocDisks' | ForEach-Object {"${_}: $m"})}
$r` + jsonTail

func (p *PowerShell) ConsistencyData(ctx context.Context) (json.RawMessage, error) {
	b, err := p.run(ctx, psConsistency, nil)
	if err != nil {
		return nil, err
	}
	return consistencyJSON(b)
}

// consistencyJSON takes the JSON line from the output; modules may print other text before it.
func consistencyJSON(b []byte) (json.RawMessage, error) {
	lines := bytes.Split(b, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		l := bytes.TrimSpace(lines[i])
		if bytes.HasPrefix(l, []byte("{")) && json.Valid(l) {
			return l, nil
		}
	}
	s := []rune(strings.ToValidUTF8(string(bytes.TrimSpace(b)), "?"))
	if len(s) > 500 {
		s = s[:500]
	}
	return nil, fmt.Errorf("decode consistency data (%d bytes): %q", len(b), string(s))
}

// The mock cluster has one failed VM with a stale MOC disk record, so the tab shows a finding.
func (m *Mock) ConsistencyData(context.Context) (json.RawMessage, error) {
	const s = "-22222222-2222-2222-2222-222222222222-rg-azurelocal-lab"
	type o = map[string]any
	vm := func(n, id string) o {
		return o{"n": n, "o": "HV01", "s": "Online", "id": id, "path": `C:\ClusterStorage\UserStorage_1\` + n}
	}
	local := func(n, id, mac string) o {
		return o{"n": n, "node": "HV01", "id": id, "s": "Running", "macs": []string{mac}, "disks": []string{`C:\ClusterStorage\UserStorage_1\` + n + `\os.vhdx`}}
	}
	moc := func(n string) o { return o{"n": n + s, "refs": []string{n + "-nic0" + s, n + "-OsDisk"}} }
	disk := func(n, folder string, exists bool) o {
		return o{"n": n + "-OsDisk", "path": `c:\clusterstorage\userstorage_1\` + folder + `\os.vhdx`, "vm": n + s, "exists": exists}
	}
	return json.Marshal(o{"errors": []string{}, "time": "2026-01-01T00:00:00", "node": "HV01",
		"nodes":    []o{{"n": "HV01", "s": "Up"}, {"n": "HV02", "s": "Up"}},
		"roles":    []o{vm("app01", "a1"), vm("app02", "a2"), {"n": "0abc-control-plane-0-1", "o": "HV02", "s": "Online", "id": "cp"}},
		"services": []o{{"n": "MOC Cloud Agent Service", "s": "Online", "o": "HV01"}},
		"localVms": []o{local("app01", "a1", "02EC00000001"), local("app02", "a2", "02EC00000002")},
		"hci":      []o{{"reg": "Registered", "conn": "Connected", "name": "HV-CLUSTER"}},
		"stamp":    []o{{"stamp": "12.0.0.1"}}, "env": []o{{"version": "12.0.0.1", "state": "AppliedSuccessfully"}}, "plans": []o{},
		"mocNodes":      []o{{"n": "hv01", "s": "currentState:OK"}, {"n": "hv02", "s": "currentState:OK"}},
		"mocContainers": []o{{"n": "UserStorage1" + s, "path": `C:\ClusterStorage\UserStorage_1`, "exists": true}},
		"mocVms":        []o{moc("app01"), moc("app02")},
		"mocNics":       []o{{"n": "app01-nic0" + s, "mac": "02:ec:00:00:00:01"}, {"n": "app02-nic0" + s, "mac": "02:ec:00:00:00:02"}},
		"mocDisks":      []o{disk("app01", "app01", true), disk("app02", "old", false)},
	})
}
