package backend

import (
	"context"
	"strings"
)

// ValidateVolumeTarget rejects names that must never be resized or deleted.
func ValidateVolumeTarget(name string) error {
	if !idPattern.MatchString(name) {
		return badRequest("invalid volume name")
	}
	if l := strings.ToLower(name); strings.HasPrefix(l, "infrastructure") || l == "clusterperformancehistory" {
		return badRequest("system volumes cannot be changed here")
	}
	return nil
}

// ResizeVolume only grows a volume: ReFS cannot be shrunk.
func ValidateResize(name string, sizeGB int64) error {
	if err := ValidateVolumeTarget(name); err != nil {
		return err
	}
	if sizeGB < 1 || sizeGB > 64*1024 {
		return badRequest("size must be between 1 GB and 64 TB")
	}
	return nil
}

// Runs on the node that owns the CSV. Running it again with the same size finishes a half-done resize.
const psResizeVolume = psUpNodes + `
if(-not $nodes.Count){throw "NOTFOUND: no node available"}
$csv=Get-ClusterSharedVolume @cp | Where-Object {$_.Name -like "*($($a.name))*"} | Select-Object -First 1
if(-not $csv){throw "NOTFOUND: cluster shared volume $($a.name)"}
Invoke-Command -ComputerName "$($csv.OwnerNode.Name)" -ScriptBlock{param($name,$gb)
$ErrorActionPreference='Stop'
$vd=Get-VirtualDisk -FriendlyName $name
$size=[uint64]$gb*1GB
if($size -lt $vd.Size){throw "CONFLICT: a volume cannot be made smaller (current size $([math]::Round($vd.Size/1GB)) GB)"}
if(@(Get-VirtualDisk | Where-Object {"$($_.HealthStatus)" -ne 'Healthy'}).Count){throw "CONFLICT: a virtual disk is not healthy; fix it before resizing"}
if(@(Get-StorageJob | Where-Object {"$($_.JobState)" -eq 'Running'}).Count){throw "CONFLICT: a storage job is running; wait until it finishes"}
if($size -gt $vd.Size){
 if("$($vd.ProvisioningType)" -ne 'Thin'){
  $pool=$vd | Get-StoragePool | Where-Object {-not $_.IsPrimordial}
  $need=($size-$vd.Size)*[math]::Max(1,[int]$vd.NumberOfDataCopies)
  if($need -gt ($pool.Size-$pool.AllocatedSize)){throw "CONFLICT: pool free space is not enough for this fixed volume"}
 }
 $tiers=@($vd | Get-StorageTier)
 if($tiers.Count -gt 1){throw "CONFLICT: tiered volumes are not supported here"}
 if($tiers.Count){$tiers[0] | Resize-StorageTier -Size $size}else{$vd | Resize-VirtualDisk -Size $size}
}
$part=Get-VirtualDisk -FriendlyName $name | Get-Disk | Get-Partition | Where-Object {"$($_.Type)" -eq 'Basic'} | Select-Object -First 1
if(-not $part){throw "the virtual disk was extended, but its partition was not found"}
$max=($part | Get-PartitionSupportedSize).SizeMax
if($max -gt $part.Size){$part | Resize-Partition -Size $max}
} -ArgumentList $a.name,$a.sizeGB
return '{}'`

func (p *PowerShell) ResizeVolume(ctx context.Context, name string, sizeGB int64) error {
	if err := ValidateResize(name, sizeGB); err != nil {
		return err
	}
	_, err := p.run(ctx, psResizeVolume, map[string]any{"name": name, "sizeGB": sizeGB})
	return err
}
