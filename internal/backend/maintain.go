package backend

import (
	"context"
	"time"
)

// Maintenance actions that keep the data: reclaim (ReTrim + slab consolidation), repair,
// thin conversion of a volume, and rebalancing the pool.
func ValidateMaintenance(action, name string) error {
	switch action {
	case "rebalance":
		return nil
	case "optimize", "repair", "thin":
		return ValidateVolumeTarget(name)
	}
	return badRequest("unknown storage action")
}

const psMaintain = psUpNodes + `
if(-not $nodes.Count){throw "NOTFOUND: no node available"}
$target=$nodes[0];$csv=$null
if($a.action -ne 'rebalance'){
 $csv=Get-ClusterSharedVolume @cp | Where-Object {$_.Name -like "*($($a.name))*"} | Select-Object -First 1
 if(-not $csv){throw "NOTFOUND: cluster shared volume $($a.name)"}
 $target="$($csv.OwnerNode.Name)"
}
Invoke-Command -ComputerName $target -ScriptBlock{param($action,$name)
$ErrorActionPreference='Stop'
if($action -ne 'repair' -and @(Get-StorageJob | Where-Object {"$($_.JobState)" -eq 'Running'}).Count){throw "CONFLICT: a storage job is running; wait until it finishes"}
switch($action){
 'optimize' {Optimize-Volume -FileSystemLabel $name -ReTrim -SlabConsolidate}
 'repair' {Repair-VirtualDisk -FriendlyName $name}
 'rebalance' {Get-StoragePool -IsPrimordial $false | Optimize-StoragePool}
 'thin' {
  $vd=Get-VirtualDisk -FriendlyName $name
  if("$($vd.ProvisioningType)" -eq 'Thin'){throw "CONFLICT: the volume is already thin"}
  if("$($vd.HealthStatus)" -ne 'Healthy'){throw "CONFLICT: the virtual disk is not healthy"}
  if(@($vd | Get-StorageTier).Count){$vd | Get-StorageTier | Set-StorageTier -ProvisioningType Thin}else{$vd | Set-VirtualDisk -ProvisioningType Thin}
 }
}
} -ArgumentList $a.action,$a.name
# ReFS reads the provisioning type at mount time: move the volume away and back to remount it
if($a.action -eq 'thin'){
 $other=$nodes | Where-Object {$_ -ne $target} | Select-Object -First 1
 if($other){
  Move-ClusterSharedVolume @cp -Name $csv.Name -Node $other | Out-Null
  Move-ClusterSharedVolume @cp -Name $csv.Name -Node $target | Out-Null
 }else{throw "converted, but no other node is up to remount the volume; move or remount it later"}
}
return '{}'`

func (p *PowerShell) MaintainStorage(ctx context.Context, action, name string) error {
	if err := ValidateMaintenance(action, name); err != nil {
		return err
	}
	// these can run far longer than the normal job limit
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Hour)
	defer cancel()
	_, err := p.run(ctx, psMaintain, map[string]any{"action": action, "name": name})
	return err
}
