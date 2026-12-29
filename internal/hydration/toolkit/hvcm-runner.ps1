#Requires -Version 5.1
# hvcm launcher for the VMHydrationToolkit. Parameters arrive as environment variables (never on the command line).
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = $PSScriptRoot
$session = $null
try {
    if (-not (Get-Module -ListAvailable -Name Az.Accounts)) {
        throw 'Az.Accounts module was not found on this machine. Run: Install-Module Az.Accounts -Scope CurrentUser'
    }
    Import-Module Az.Accounts -ErrorAction Stop
    $mode = $env:HVCM_MODE
    $cfgPath = Join-Path $root 'config.json'
    $cfg = [ordered]@{}
    foreach ($p in (Get-Content -LiteralPath $cfgPath -Raw | ConvertFrom-Json).PSObject.Properties) { $cfg[$p.Name] = $p.Value }
    $cfg['NetworkInterfaceIds'] = @()
    $cfg['DataDiskIds'] = @()

    Write-Output "[hvcm] Azure sign-in context: $($env:HVCM_AZ_USER) (tenant $($cfg.TenantId))"
    foreach ($attempt in 1..4) {
        try {
            $null = Connect-AzAccount -AccessToken $env:HVCM_AZ_TOKEN -AccountId $env:HVCM_AZ_USER -Tenant $cfg.TenantId -Subscription $cfg.SubscriptionId -ErrorAction Stop
            break
        } catch {
            if ($attempt -eq 4) { throw "Could not connect to Azure after 4 attempts. Check the network from this machine to management.azure.com. $($_.Exception.Message)" }
            Write-Output "[hvcm] Azure sign-in failed (attempt $attempt of 4), retrying in 20 seconds: $($_.Exception.Message)"
            Start-Sleep -Seconds 20
        }
    }
    $env:HVCM_AZ_TOKEN = $null

    Import-Module (Join-Path $root 'AzureLocalVmRegistration.psm1') -Force
    . (Join-Path $root 'hvcm-storage.ps1')
    $hostCred = $null
    if ($env:HVCM_HOST_USER -and $env:HVCM_HOST_PASS) {
        $hostCred = New-Object System.Management.Automation.PSCredential($env:HVCM_HOST_USER, (ConvertTo-SecureString $env:HVCM_HOST_PASS -AsPlainText -Force))
    }
    $guestCred = $null
    if ($env:HVCM_GUEST_USER -and $env:HVCM_GUEST_PASS) {
        $guestCred = New-Object System.Management.Automation.PSCredential($env:HVCM_GUEST_USER, (ConvertTo-SecureString $env:HVCM_GUEST_PASS -AsPlainText -Force))
    }
    $env:HVCM_HOST_PASS = $null
    $env:HVCM_GUEST_PASS = $null

    Write-Output "[hvcm] Connecting to the cluster owner node of VM '$($cfg.LocalVmName)'..."
    $conn = @{ Configuration = $cfg; ClusterName = $env:HVCM_CLUSTER }
    if ($hostCred) { $conn.Credential = $hostCred }
    $session = Connect-AzureLocalVmOwnerNode @conn

    # Azure Local only manages disks inside a registered storage path. Check before anything is created in Azure.
    $list = Invoke-AzRestMethod -Method GET -Path "/subscriptions/$($cfg.SubscriptionId)/providers/Microsoft.AzureStackHCI/storageContainers?api-version=2024-01-01"
    if ($list.StatusCode -ne 200) { throw "Could not read the Azure Local storage paths (HTTP $($list.StatusCode))." }
    $roots = @(($list.Content | ConvertFrom-Json).value | Where-Object { $_.extendedLocation.name -ieq $cfg.CustomLocationId } | ForEach-Object { $_.properties.path.TrimEnd('\') })
    $disks = @(Invoke-Command -Session $session -ArgumentList $cfg.LocalVmName -ScriptBlock { param($name) Get-VMHardDiskDrive -VMName $name -ErrorAction Stop | ForEach-Object { $_.Path } })
    $outside = @($disks | Where-Object { $disk = $_; -not @($roots | Where-Object { $disk.StartsWith("$_\", [StringComparison]::OrdinalIgnoreCase) }).Count })

    $ledger = $null
    try {
        $job = Invoke-Command -Session $session -ScriptBlock $HvcmReadMocLedger -AsJob
        if (-not (Wait-Job $job -Timeout 300)) { Stop-Job $job; throw 'The MOC query timed out.' }
        $ledger = Receive-Job $job -ErrorAction Stop
    } catch {
        Write-Output "[hvcm] WARNING: Could not read the MOC records, so leftover disk records are not checked: $($_.Exception.Message)"
    }
    $records = @($ledger.Disks | Where-Object { $_ })
    $stale = @(Get-HvcmStaleDisks $disks $records)

    if ($outside.Count -or $stale.Count) {
        $message = if ($outside.Count) { "VM disk is outside the Azure Local storage paths: $($outside -join ', '). Storage paths: $($roots -join ', ')" }
        else { "A leftover MOC disk record from an earlier registration points to: $($stale -join ', ')" }
        if ($stale.Count) { Write-Output "[hvcm] A leftover MOC disk record points to the VM disk. The disk has to move to another folder: $($stale -join ', ')" }
        if ($env:HVCM_MOVE_STORAGE -ne '1') {
            if ($mode -eq 'execute') { throw $message }
            Write-Output "[hvcm] WARNING: $message"
        } else {
            # Move-VMStorage gathers everything into one folder, so stay on the volume the disks are already on.
            $volumes = @($disks | ForEach-Object { ($_ -split '\\')[0..2] -join '\' } | Sort-Object -Unique)
            if ($volumes.Count -ne 1) { throw "$message. The disks are on several volumes; move them manually." }
            $target = $roots | Where-Object { $_.StartsWith("$($volumes[0])\", [StringComparison]::OrdinalIgnoreCase) } | Sort-Object | Select-Object -First 1
            if (-not $target) { throw "$message. There is no storage path on $($volumes[0]); create one first." }
            $destination = Get-HvcmDestination $target $cfg.LocalVmName $records
            if ($mode -ne 'execute') {
                Write-Output "[hvcm] The VM storage will be live-migrated to $destination before registration."
            } else {
                Write-Output "[hvcm] Live-migrating the VM storage to $destination (this can take a long time)..."
                Invoke-Command -Session $session -ArgumentList $cfg.LocalVmName, $destination -ScriptBlock {
                    param($name, $destination)
                    if (Get-ChildItem -LiteralPath $destination -Recurse -File -ErrorAction SilentlyContinue) {
                        throw "The destination folder is not empty: $destination"
                    }
                    try { Move-VMStorage -VMName $name -DestinationStoragePath $destination -ErrorAction Stop }
                    catch {
                        # The cluster configuration refresh can fail after the files have already moved.
                        $left = @(Get-VMHardDiskDrive -VMName $name | Where-Object { -not $_.Path.StartsWith("$destination\", [StringComparison]::OrdinalIgnoreCase) })
                        if ($left.Count) { throw }
                        Write-Warning "The disks were moved, but Move-VMStorage reported: $($_.Exception.Message)"
                    }
                }
                $disks = @(Invoke-Command -Session $session -ArgumentList $cfg.LocalVmName -ScriptBlock { param($name) Get-VMHardDiskDrive -VMName $name -ErrorAction Stop | ForEach-Object { $_.Path } })
                if (@($disks | Where-Object { -not $_.StartsWith("$destination\", [StringComparison]::OrdinalIgnoreCase) }).Count) {
                    throw "The storage migration finished but a disk is still outside ${destination}: $($disks -join ', ')"
                }
                Write-Output "[hvcm] Storage migration completed: $($disks -join ', ')"
            }
        }
    }

    # MOC Cloud Agent crashed when a registration met an old record with the new OS disk's name.
    $sameName = @($records | Where-Object { $_.Name -ieq "$($cfg.MachineName)-OsDisk" -and -not $_.Vm })
    if ($sameName.Count) {
        $message = "A leftover MOC disk record named '$($cfg.MachineName)-OsDisk' exists. Delete it with the MOC cleanup button and run again."
        if ($mode -eq 'execute') { throw $message }
        Write-Output "[hvcm] WARNING: $message"
    }

    $run = @{ ConfigurationPath = $cfgPath; OwnerNodeSession = $session; TimeoutSeconds = [int]$env:HVCM_TIMEOUT }
    if ($guestCred) { $run.GuestCredential = $guestCred }
    if ($env:HVCM_REPLACE_NIC -eq '1') {
        $run.ReplaceExistingNetworkAdapter = $true
        $run.NetworkInterfaceName = "$($cfg.MachineName)-nic0"
        $keep = Join-Path $env:LOCALAPPDATA 'hvcm\hydration'
        $null = New-Item -ItemType Directory -Force -Path $keep
        $stamp = "$($cfg.MachineName)-$(Get-Date -Format yyyyMMdd-HHmmss)"
        $run.BackupPath = Join-Path $keep "$stamp-nic-backup.json"
        if ($env:HVCM_CONVERT_DHCP -eq '1') { $run.ConvertDhcpToStatic = $true }
        if ($env:HVCM_PRIVATE_IP) { $run.PrivateIPAddress = $env:HVCM_PRIVATE_IP }
    }
    $run.ReportPath = Join-Path $root 'report.json'
    # A run that stopped after registration continues with the NIC replacement instead of registering again.
    $vmiPath = "/subscriptions/$($cfg.SubscriptionId)/resourceGroups/$($cfg.ResourceGroup)/providers/Microsoft.HybridCompute/machines/$($cfg.MachineName)/providers/Microsoft.AzureStackHCI/virtualMachineInstances/default?api-version=$($cfg.StackHciApiVersion)"
    $existing = Invoke-AzRestMethod -Method GET -Path $vmiPath
    if ($existing.StatusCode -eq 200) {
        $vmi = $existing.Content | ConvertFrom-Json
        if ($vmi.properties.provisioningState -eq 'Failed' -and $vmi.extendedLocation.name -ieq $cfg.CustomLocationId) {
            $left = "A failed registration of '$($cfg.MachineName)' is left in Azure."
            if ($env:HVCM_CLEAN_FAILED -ne '1') {
                if ($mode -eq 'execute') { throw "$left Select the option to delete it and run again." }
                Write-Output "[hvcm] WARNING: $left"
            } elseif ($mode -ne 'execute') {
                Write-Output "[hvcm] $left It will be deleted before registration."
            } else {
                # Deleting an Azure VM that MOC knows also deletes the Hyper-V VM.
                if (-not $ledger) { throw "$left It was not deleted because the MOC records could not be read." }
                if (@($ledger.Vms | Where-Object { $_ -ieq $cfg.MachineName -or $_ -like "$($cfg.MachineName)-$($cfg.SubscriptionId)-*" }).Count) {
                    throw "$left It was not deleted because MOC still has a VM of this name; deleting could remove the Hyper-V VM."
                }
                $machinePath = ($vmiPath -split '/providers/Microsoft.AzureStackHCI/')[0] + '?api-version=2024-07-10'
                foreach ($path in $vmiPath, $machinePath) {
                    Write-Output "[hvcm] Deleting the failed registration: $(($path -split '\?')[0])"
                    $deleted = Invoke-AzRestMethod -Method DELETE -Path $path
                    if ($deleted.StatusCode -notin 200, 202, 204) { throw "Delete failed (HTTP $($deleted.StatusCode)): $($deleted.Content)" }
                    $clock = [Diagnostics.Stopwatch]::StartNew()
                    while ((Invoke-AzRestMethod -Method GET -Path $path).StatusCode -ne 404) {
                        if ($clock.Elapsed.TotalMinutes -ge 10) { throw "The failed registration was not deleted within 10 minutes: $path" }
                        Start-Sleep -Seconds 15
                    }
                }
            }
        }
        if ($vmi.properties.provisioningState -eq 'Succeeded' -and $vmi.properties.hyperVVmId -ieq $cfg.ExpectedVmId -and
            $vmi.extendedLocation.name -ieq $cfg.CustomLocationId) {
            if (@($vmi.properties.networkProfile.networkInterfaces | Where-Object { $_ }).Count) {
                throw "This VM is already registered and already has an Azure NIC. Check the NIC and the guest network manually; the replacement is never repeated."
            }
            $run.RegistrationAlreadyComplete = $true
            Write-Output '[hvcm] The VM is already registered in Azure. Registration is skipped and the run continues with the NIC replacement.'
        }
    }
    switch ($mode) {
        'plan' { }
        'whatif' { $run.Execute = $true; $run.EnableUnsupportedLabPreview = $true; $run.AcceptNetworkInterruption = $true; $run.WhatIf = $true }
        'execute' { $run.Execute = $true; $run.EnableUnsupportedLabPreview = $true; $run.AcceptNetworkInterruption = $true; $run.Confirm = $false }
        default { throw "Unknown mode: $mode" }
    }
    Write-Output "[hvcm] Running Invoke-AzureLocalVmSetup (mode: $mode)"
    & (Join-Path $root 'Invoke-AzureLocalVmSetup.ps1') @run 2>&1 | ForEach-Object { Write-Output ($_ | Out-String).TrimEnd() }
    if (Test-Path -LiteralPath $run.ReportPath) {
        Write-Output '[hvcm] Report:'
        Write-Output (Get-Content -LiteralPath $run.ReportPath -Raw)
    }
    Write-Output '[hvcm] Completed.'
    exit 0
} catch {
    Write-Output "[hvcm] ERROR: $($_.Exception.Message)"
    exit 1
} finally {
    if ($keep -and $run.ReportPath -and (Test-Path -LiteralPath $run.ReportPath)) {
        Copy-Item -LiteralPath $run.ReportPath -Destination (Join-Path $keep "$stamp-report.json") -ErrorAction SilentlyContinue
    }
    if ($session) { Remove-PSSession $session -ErrorAction SilentlyContinue }
}
