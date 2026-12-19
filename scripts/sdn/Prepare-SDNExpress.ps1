<#
.SYNOPSIS
  Run on OnpreDC (domain controller, admin) before SDN Express.
  Creates the AD groups used for NC REST auth and fills in ALCLAB01-NC.psd1 placeholders.
  Use -WhatIf to preview.
#>
[CmdletBinding(SupportsShouldProcess)]
param(
    [string]$ConfigPath = (Join-Path $PSScriptRoot 'ALCLAB01-NC.psd1'),
    [string]$AdminUser = 'labadmin'
)
$ErrorActionPreference = 'Stop'
Import-Module ActiveDirectory

$dom = Get-ADDomain
$netbios = $dom.NetBIOSName
$dns = (Get-NetIPAddress -AddressFamily IPv4 |
    Where-Object { $_.IPAddress -like '10.1.*' } | Select-Object -First 1).IPAddress
if (-not $dns) { throw 'Could not detect a 10.1.x.x address on this host; set ManagementDNS manually.' }
Write-Host "NetBIOS=$netbios  DNS=$dns"

foreach ($g in 'SDNMgmt', 'SDNClients') {
    if (-not (Get-ADGroup -Filter "Name -eq '$g'" -ErrorAction SilentlyContinue)) {
        if ($PSCmdlet.ShouldProcess($g, 'New-ADGroup')) {
            New-ADGroup -Name $g -GroupScope Global -Path $dom.UsersContainer
        }
    }
}
# Management group must contain the Hyper-V hosts and the admin.
if ($PSCmdlet.ShouldProcess('SDNMgmt', 'Add members')) {
    $members = @(Get-ADComputer -Filter "Name -like 'ALNODE*'") + (Get-ADUser $AdminUser)
    Add-ADGroupMember -Identity SDNMgmt -Members $members
    Add-ADGroupMember -Identity SDNClients -Members (Get-ADUser $AdminUser)
}

if ($PSCmdlet.ShouldProcess($ConfigPath, 'Fill placeholders')) {
    $t = Get-Content $ConfigPath -Raw
    $t = $t.Replace('REPLACE_WITH_ONPREDC_IP', $dns).Replace('NETBIOS\', "$netbios\")
    Set-Content $ConfigPath $t -Encoding UTF8
}

$name = 'alnc.' + $dom.DNSRoot
if ($PSCmdlet.ShouldProcess($name, 'Add DNS A record')) {
    if (-not (Resolve-DnsName $name -ErrorAction SilentlyContinue)) {
        Add-DnsServerResourceRecordA -ZoneName $dom.DNSRoot -Name 'alnc' -IPv4Address '10.1.44.50'
    }
}
Write-Host 'Done. Next: on ALNODE01 run SDNExpress.ps1 -ConfigurationDataFile <psd1> -Verbose'

