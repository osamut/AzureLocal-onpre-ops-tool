package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// MOC (the Azure Local VM management layer) keeps its own ledger. Failed or repeated hydration tests can
// leave records there that neither Azure nor Hyper-V knows about.

const (
	MocVM   = "vm"
	MocNIC  = "nic"
	MocDisk = "disk"
)

// MocRecord is one record of the MOC group that holds the user VMs.
type MocRecord struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Container  string `json:"container,omitempty"`
	Path       string `json:"path,omitempty"`
	FileExists bool   `json:"fileExists,omitempty"`
	UsedBy     string `json:"usedBy,omitempty"` // MOC VM record that references this record
}

// MocState is the ledger plus the Hyper-V VM names of every cluster node.
type MocState struct {
	Records   []MocRecord `json:"records"`
	HyperVVMs []string    `json:"hyperVVms"`
}

// MocHost is implemented by backends that can read and clean the MOC ledger.
type MocHost interface {
	MocState(ctx context.Context) (MocState, error)
	MocRemove(ctx context.Context, r MocRecord) error
}

// AzureNames are the Azure resources a MOC record can belong to.
type AzureNames struct {
	SubscriptionID string
	Machines       []AzureName
	NICs           []AzureName
	Disks          []AzureName
}

type AzureName struct{ Name, ResourceGroup string }

// MocLeftover is a record that exists only in MOC.
type MocLeftover struct {
	MocRecord
	Deletable bool   `json:"deletable"`
	Note      string `json:"note"`
}

var mocSuffix = regexp.MustCompile(`(?i)^(.+?)-([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})-(.+)$`)

// FindMocLeftovers lists the records without an Azure resource. A record is only deletable when removing
// it cannot take a VM or a disk file with it.
func FindMocLeftovers(st MocState, az AzureNames) []MocLeftover {
	hyperv := map[string]bool{}
	for _, n := range st.HyperVVMs {
		hyperv[strings.ToLower(n)] = true
	}
	has := func(list []AzureName, name, rg string) bool {
		for _, a := range list {
			if strings.EqualFold(a.Name, name) && (rg == "" || strings.EqualFold(a.ResourceGroup, rg)) {
				return true
			}
		}
		return false
	}
	// records used by a VM that Azure knows are healthy
	inUse := map[string]bool{}
	for _, r := range st.Records {
		if m := mocSuffix.FindStringSubmatch(r.Name); r.Kind == MocVM && m != nil && has(az.Machines, m[1], m[3]) {
			inUse[strings.ToLower(r.Name)] = true
		}
	}
	out := []MocLeftover{}
	for _, r := range st.Records {
		if r.UsedBy != "" && inUse[strings.ToLower(r.UsedBy)] {
			continue
		}
		base, sub, rg := r.Name, "", ""
		if m := mocSuffix.FindStringSubmatch(r.Name); m != nil {
			base, sub, rg = m[1], m[2], m[3]
		}
		// records of another subscription cannot be verified
		if sub != "" && !strings.EqualFold(sub, az.SubscriptionID) {
			continue
		}
		l := MocLeftover{MocRecord: r}
		switch r.Kind {
		case MocVM:
			if sub == "" || has(az.Machines, base, rg) {
				continue
			}
			if hyperv[strings.ToLower(base)] || hyperv[strings.ToLower(r.Name)] {
				l.Note = "Hyper-V に同じ名前の VM があります。記録を削除すると VM も消える恐れがあります"
			} else {
				l.Deletable, l.Note = true, "Azure と Hyper-V のどちらにも VM がありません"
			}
		case MocNIC:
			if sub == "" || has(az.NICs, base, rg) {
				continue
			}
			if r.UsedBy != "" {
				l.Note = "MOC の VM 記録 " + r.UsedBy + " が参照しています"
			} else if i := strings.LastIndex(strings.ToLower(base), "-nic"); i > 0 && has(az.Machines, base[:i], rg) {
				l.Note = "Azure に同じ名前のマシンがあります"
			} else {
				l.Deletable, l.Note = true, "Azure に NIC がなく、どの VM からも参照されていません"
			}
		case MocDisk:
			if has(az.Disks, base, rg) {
				continue
			}
			switch {
			case r.UsedBy != "":
				l.Note = "MOC の VM 記録 " + r.UsedBy + " が参照しています"
			case r.FileExists:
				l.Note = "記録が指す場所に実ファイルがあります。記録を削除するとファイルも消える恐れがあります"
			case !strings.HasPrefix(strings.ToLower(r.Path), `c:\clusterstorage\`):
				l.Note = "パスを確認できません"
			default:
				l.Deletable, l.Note = true, "Azure にディスクがなく、記録が指すファイルもありません"
			}
		default:
			continue
		}
		out = append(out, l)
	}
	return out
}

const psMocState = `$cp=@{};if($a.cluster){$cp.Cluster=$a.cluster};$all=@(Get-ClusterNode @cp);if(@($all | Where-Object {"$($_.State)" -ne 'Up'}).Count){throw 'CONFLICT: すべてのノードが稼働していないため、判定できません'};$nodes=@($all | ForEach-Object {$_.Name});$hv=@(Invoke-Command -ComputerName $nodes -ScriptBlock{$ErrorActionPreference='Stop';Get-VM | ForEach-Object {$_.Name}});
$rec=@(Invoke-Command -ComputerName $nodes[0] -WarningAction SilentlyContinue -ScriptBlock{$ErrorActionPreference='Stop';$WarningPreference='SilentlyContinue';Import-Module Moc -DisableNameChecking;$g='Default_Group';
$vms=@(Get-MocVirtualMachine -group $g | ForEach-Object {$_} | ForEach-Object {[pscustomobject]@{name="$($_.name)";json=($_ | ConvertTo-Json -Depth 8 -Compress)}});
function used($n){$q='"'+$n+'"';foreach($v in $vms){if($v.json.IndexOf($q,[StringComparison]::OrdinalIgnoreCase) -ge 0 -and $v.name -ne $n){return $v.name}};''}
foreach($v in $vms){@{kind='vm';name=$v.name}}
Get-MocNetworkInterface -group $g | ForEach-Object {$_} | ForEach-Object {@{kind='nic';name="$($_.name)";usedBy="$(used $_.name)"}}
Get-MocVirtualHardDisk -group $g | ForEach-Object {$_} | ForEach-Object {$p=$_.properties;$u="$($p.virtualmachinename)";if(-not $u){$u="$(used $_.name)"};@{kind='disk';name="$($_.name)";container="$($p.containername)";path="$($p.path)";fileExists=[bool]($p.path -and (Test-Path -LiteralPath $p.path));usedBy=$u}}});
[pscustomobject]@{records=@($rec | ForEach-Object {[pscustomobject]@{kind=$_.kind;name=$_.name;container=$_.container;path=$_.path;fileExists=[bool]$_.fileExists;usedBy=$_.usedBy}});hyperVVms=@($hv | ForEach-Object {"$_"})}` + jsonTail

const psMocRemove = psUpNodes + `Invoke-Command -ComputerName $nodes[0] -WarningAction SilentlyContinue -ArgumentList $a.kind,$a.name,$a.container -ScriptBlock{param($kind,$name,$container)
$ErrorActionPreference='Stop';$WarningPreference='SilentlyContinue';Import-Module Moc -DisableNameChecking;$g='Default_Group';
function find{$(switch($kind){'vm'{Get-MocVirtualMachine -group $g}'nic'{Get-MocNetworkInterface -group $g}'disk'{Get-MocVirtualHardDisk -group $g}}) | ForEach-Object {$_} | Where-Object {$_.name -eq $name}}
$r=find;if(-not $r){return}
$dir=Join-Path $env:ProgramData 'hvcm\moc-backup';$null=New-Item -ItemType Directory -Force -Path $dir;$r | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath (Join-Path $dir "$(Get-Date -Format yyyyMMdd-HHmmss)-$kind-$name.json") -Encoding UTF8
switch($kind){
'vm'{$null=Remove-MocVirtualMachine -name $name -group $g -timeoutSeconds 240}
'nic'{$null=Remove-MocNetworkInterface -name $name -group $g -timeoutSeconds 240}
'disk'{if($r.properties.path -and (Test-Path -LiteralPath $r.properties.path)){throw 'CONFLICT: 記録が指す場所にファイルがあるため削除しません'};$null=Remove-MocVirtualHardDisk -name $name -group $g -containerName $container -timeoutSeconds 240}}
if(find){throw "記録が残っています: $name"}};@{ok=$true}` + jsonTail

var mocName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.\- ]{0,200}$`)

func (p *PowerShell) MocState(ctx context.Context) (MocState, error) {
	b, err := p.run(ctx, psMocState, nil)
	if err != nil {
		return MocState{}, err
	}
	var st MocState
	if err := json.Unmarshal(b, &st); err != nil {
		return MocState{}, fmt.Errorf("decode MOC records: %w", err)
	}
	return st, nil
}

func (p *PowerShell) MocRemove(ctx context.Context, r MocRecord) error {
	if !mocName.MatchString(r.Name) || (r.Container != "" && !mocName.MatchString(r.Container)) {
		return fmt.Errorf("%w: invalid record name", ErrBadRequest)
	}
	_, err := p.run(ctx, psMocRemove, map[string]any{"kind": r.Kind, "name": r.Name, "container": r.Container})
	return err
}

// The mock ledger has one removable and one protected leftover.
var mockMoc = struct {
	sync.Mutex
	removed map[*Mock]map[string]bool
}{removed: map[*Mock]map[string]bool{}}

func (m *Mock) MocState(context.Context) (MocState, error) {
	const suffix = "-22222222-2222-2222-2222-222222222222-rg-azurelocal-lab"
	all := []MocRecord{
		{Kind: MocVM, Name: "test-old" + suffix},
		{Kind: MocDisk, Name: "test-old-OsDisk", Container: "UserStorage1", Path: `c:\clusterstorage\userstorage_1\test-old\os.vhdx`},
		{Kind: MocDisk, Name: "test-moved-OsDisk", Container: "UserStorage1", Path: `c:\clusterstorage\userstorage_1\moved\os.vhdx`, FileExists: true},
	}
	mockMoc.Lock()
	defer mockMoc.Unlock()
	st := MocState{Records: []MocRecord{}, HyperVVMs: []string{}}
	for _, r := range all {
		if !mockMoc.removed[m][r.Kind+"/"+r.Name] {
			st.Records = append(st.Records, r)
		}
	}
	return st, nil
}

func (m *Mock) MocRemove(_ context.Context, r MocRecord) error {
	mockMoc.Lock()
	defer mockMoc.Unlock()
	if mockMoc.removed[m] == nil {
		mockMoc.removed[m] = map[string]bool{}
	}
	mockMoc.removed[m][r.Kind+"/"+r.Name] = true
	return nil
}
