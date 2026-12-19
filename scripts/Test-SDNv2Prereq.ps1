<#
.SYNOPSIS
  Read-only pre-flight check for adding SDN v2 (Network Controller) to an existing cluster.
  Run on the jump host (e.g. OnpreDC). Makes NO changes.
.EXAMPLE
  .\Test-SDNv2Prereq.ps1 -ClusterName ALCLAB01
#>
param([Parameter(Mandatory)][string]$ClusterName)

$ErrorActionPreference = 'Continue'
$r = [System.Collections.Generic.List[object]]::new()
function Add-Result($n, $ok, $d) { $r.Add([pscustomobject]@{ Check = $n; OK = [bool]$ok; Detail = "$d" }) }

try {
    $nodes = @(Get-ClusterNode -Cluster $ClusterName -ErrorAction Stop)
    Add-Result 'Cluster reachable' $true "$($nodes.Count) nodes: $($nodes.Name -join ', ')"
    Add-Result 'All nodes Up' (-not ($nodes | Where-Object State -ne 'Up')) (($nodes | ForEach-Object { "$($_.Name)=$($_.State)" }) -join ', ')
} catch { Add-Result 'Cluster reachable' $false $_.Exception.Message; $nodes = @() }

foreach ($n in $nodes.Name) {
    try {
        $i = Invoke-Command -ComputerName $n -ErrorAction Stop -ScriptBlock {
            [pscustomobject]@{
                Os       = (Get-CimInstance Win32_OperatingSystem).Caption
                Switches = @(Get-VMSwitch | ForEach-Object { "$($_.Name)($($_.SwitchType))" }) -join ', '
            }
        }
        Add-Result "[$n] OS / vSwitch" $true "$($i.Os); switches: $($i.Switches)"
    } catch { Add-Result "[$n] remoting" $false $_.Exception.Message }
}

$feat = @(Get-WindowsFeature -Name NetworkController, RSAT-NetworkController -ErrorAction SilentlyContinue)
Add-Result 'NC feature/RSAT visible on this host' ($feat.Count -gt 0) (($feat | ForEach-Object { "$($_.Name)=$($_.InstallState)" }) -join ', ')
Add-Result 'NetworkController module (management)' ([bool](Get-Module -ListAvailable NetworkController)) 'Install-WindowsFeature RSAT-NetworkController'

$r | Format-Table -AutoSize -Wrap
if ($r | Where-Object { -not $_.OK }) { Write-Warning 'Some checks failed. Resolve them before deploying SDN.' }
