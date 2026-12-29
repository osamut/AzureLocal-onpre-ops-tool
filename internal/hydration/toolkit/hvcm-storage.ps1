# MOC (the Azure Local VM management layer) keeps its own ledger. A disk record left behind by an earlier
# registration, not attached to any VM, makes MOC treat the file on the same path as already hydrated.

# Runs on the owner node.
$HvcmReadMocLedger = {
    $ErrorActionPreference = 'Stop'
    $WarningPreference = 'SilentlyContinue'
    [pscustomobject]@{
        Disks = @(Get-MocVirtualHardDisk -group Default_Group | ForEach-Object { $_ } | ForEach-Object {
                [pscustomobject]@{ Name = "$($_.name)"; Path = "$($_.properties.path)"; Vm = "$($_.properties.virtualmachinename)" } })
        Vms   = @(Get-MocVirtualMachine -group Default_Group | ForEach-Object { $_ } | ForEach-Object { "$($_.name)" })
    }
}

function Get-HvcmStaleDisks([string[]]$Disks, $Records) {
    @($Disks | Where-Object { $disk = $_; @($Records | Where-Object { $_.Path -ieq $disk -and -not $_.Vm }).Count })
}

# <root>\<name>, or <name>-h2, -h3 ... while a MOC record still points into the folder.
function Get-HvcmDestination([string]$Root, [string]$Name, $Records) {
    foreach ($i in 1..20) {
        $folder = Join-Path $Root $(if ($i -eq 1) { $Name } else { "$Name-h$i" })
        if (-not @($Records | Where-Object { $_.Path -and $_.Path.StartsWith("$folder\", [StringComparison]::OrdinalIgnoreCase) }).Count) { return $folder }
    }
    throw "No free destination folder for $Name under $Root."
}
