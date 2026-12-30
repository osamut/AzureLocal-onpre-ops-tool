package backend

import "context"

// Refuses system volumes, volumes used by a VM and (unless deleteData) volumes that still hold files.
const psDeleteVolume = psUpNodes + `
if(-not $nodes.Count){throw "NOTFOUND: no node available"}
if(@(Get-ClusterNode @cp | Where-Object {"$($_.State)" -ne 'Up'}).Count){throw "CONFLICT: all nodes must be up before a volume is deleted"}
$csv=Get-ClusterSharedVolume @cp | Where-Object {$_.Name -like "*($($a.name))*"} | Select-Object -First 1
if(-not $csv){throw "NOTFOUND: cluster shared volume $($a.name)"}
$path="$($csv.SharedVolumeInfo[0].FriendlyVolumeName)"
if($path -notlike '?:\ClusterStorage\*'){throw "CONFLICT: unexpected volume path $path"}
$used=@(Invoke-Command -ComputerName $nodes -ErrorAction Stop -ScriptBlock{param($prefix)
 foreach($vm in Get-VM -ErrorAction Stop){
  $paths=@($vm.ConfigurationLocation,$vm.SnapshotFileLocation,$vm.SmartPagingFilePath)+@($vm.HardDrives.Path)+@($vm.DVDDrives.Path)
  foreach($disk in @($vm.HardDrives.Path)){$p=$disk;for($i=0;$p -and $i -lt 20;$i++){$p=(Get-VHD -Path $p -ErrorAction SilentlyContinue).ParentPath;$paths+=$p}}
  if(@($paths | Where-Object {$_ -and ("$_\").StartsWith($prefix,[StringComparison]::OrdinalIgnoreCase)}).Count){"$($vm.Name)"}
 }
} -ArgumentList "$path\")
if($used.Count){throw "CONFLICT: the volume is used by virtual machines: $(($used | Sort-Object -Unique) -join ', ')"}
Invoke-Command -ComputerName "$($csv.OwnerNode.Name)" -ScriptBlock{param($name,$path,$csvName,$force)
$ErrorActionPreference='Stop'
$vd=Get-VirtualDisk -FriendlyName $name
$files=@(Get-ChildItem -LiteralPath $path -Force | Where-Object {$_.Name -ne 'System Volume Information'} | ForEach-Object {if($_.PSIsContainer){Get-ChildItem -LiteralPath $_.FullName -Recurse -Force -File}else{$_}})
if($files.Count -and -not $force){throw "CONFLICT: the volume still has $($files.Count) files ($([math]::Round(($files | Measure-Object Length -Sum).Sum/1GB,1)) GB). Move them first, or check 'delete even if files remain'"}
if(@(Get-StorageJob | Where-Object {"$($_.JobState)" -eq 'Running'}).Count){throw "CONFLICT: a storage job is running; wait until it finishes"}
Remove-ClusterSharedVolume -Name $csvName | Out-Null
Remove-ClusterResource -Name $csvName -Force -ErrorAction SilentlyContinue | Out-Null
$vd | Remove-VirtualDisk -Confirm:$false
} -ArgumentList $a.name,$path,"$($csv.Name)",([bool]$a.deleteData)
return '{}'`

func (p *PowerShell) DeleteVolume(ctx context.Context, name string, deleteData bool) error {
	if err := ValidateVolumeTarget(name); err != nil {
		return err
	}
	_, err := p.run(ctx, psDeleteVolume, map[string]any{"name": name, "deleteData": deleteData})
	return err
}
