<#
.SYNOPSIS
  Run on ALNODE01 (elevated, logged on as a domain admin). Prompts once for the password,
  validates it against both nodes, then runs SDN Express with a transcript.
#>
param(
    [string]$Config = 'C:\SDN\ALCLAB01-NC.psd1',
    [string]$UserName = 'OSAMUT\labadmin',
    [string[]]$Nodes = @('ALNODE01', 'ALNODE02')
)
$ErrorActionPreference = 'Stop'
$d = Get-Credential $UserName

foreach ($n in $Nodes) {
    try {
        $s = New-PSSession -ComputerName $n -Credential $d
        Remove-PSSession $s
        Write-Host "Credential OK on $n" -ForegroundColor Green
    }
    catch {
        throw "Credential check failed on $n (wrong password?): $($_.Exception.Message)"
    }
}

$log = "C:\SDN\run-$(Get-Date -Format yyyyMMdd-HHmmss).log"
Start-Transcript $log | Out-Null
try {
    & (Join-Path $PSScriptRoot 'SDNExpress.ps1') -ConfigurationDataFile $Config `
        -DomainJoinCredential $d -NCCredential $d -LocalAdminCredential $d -Verbose
}
finally {
    Stop-Transcript | Out-Null
    Write-Host "Log: $log"
}
