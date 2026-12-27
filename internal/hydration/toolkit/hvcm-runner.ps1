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
    $null = Connect-AzAccount -AccessToken $env:HVCM_AZ_TOKEN -AccountId $env:HVCM_AZ_USER -Tenant $cfg.TenantId -Subscription $cfg.SubscriptionId -ErrorAction Stop
    $env:HVCM_AZ_TOKEN = $null

    Import-Module (Join-Path $root 'AzureLocalVmRegistration.psm1') -Force
    $hostCred = $null
    if ($env:HVCM_HOST_USER) {
        $hostCred = New-Object System.Management.Automation.PSCredential($env:HVCM_HOST_USER, (ConvertTo-SecureString $env:HVCM_HOST_PASS -AsPlainText -Force))
    }
    $guestCred = $null
    if ($env:HVCM_GUEST_USER) {
        $guestCred = New-Object System.Management.Automation.PSCredential($env:HVCM_GUEST_USER, (ConvertTo-SecureString $env:HVCM_GUEST_PASS -AsPlainText -Force))
    }
    $env:HVCM_HOST_PASS = $null
    $env:HVCM_GUEST_PASS = $null

    Write-Output "[hvcm] Connecting to the cluster owner node of VM '$($cfg.LocalVmName)'..."
    $conn = @{ Configuration = $cfg; ClusterName = $env:HVCM_CLUSTER }
    if ($hostCred) { $conn.Credential = $hostCred }
    $session = Connect-AzureLocalVmOwnerNode @conn

    $run = @{ ConfigurationPath = $cfgPath; OwnerNodeSession = $session; TimeoutSeconds = [int]$env:HVCM_TIMEOUT }
    if ($guestCred) { $run.GuestCredential = $guestCred }
    if ($env:HVCM_REPLACE_NIC -eq '1') {
        $run.ReplaceExistingNetworkAdapter = $true
        $run.NetworkInterfaceName = "$($cfg.MachineName)-nic0"
        $run.BackupPath = Join-Path $root 'nic-backup.json'
        if ($env:HVCM_CONVERT_DHCP -eq '1') { $run.ConvertDhcpToStatic = $true }
    }
    $run.ReportPath = Join-Path $root 'report.json'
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
    if ($session) { Remove-PSSession $session -ErrorAction SilentlyContinue }
}
