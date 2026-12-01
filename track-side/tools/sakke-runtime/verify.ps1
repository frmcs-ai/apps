# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$BinaryDirectory,
    [string]$KeyFile,
    [string]$Distro = 'Ubuntu-24.04'
)

$ErrorActionPreference = 'Stop'
function Convert-ToWslPath([string]$Path) {
    $resolved = (Resolve-Path -LiteralPath $Path).Path.Replace('\', '/')
    $converted = & wsl.exe -d $Distro -- wslpath -a $resolved
    if ($LASTEXITCODE -ne 0) { throw "wslpath failed for $Path" }
    return $converted.Trim()
}

$args = @((Convert-ToWslPath (Join-Path $PSScriptRoot 'verify.sh')), '--bin-dir', (Convert-ToWslPath $BinaryDirectory))
if ($KeyFile) { $args += @('--key-file', (Convert-ToWslPath $KeyFile)) }
& wsl.exe -d $Distro -- bash @args
if ($LASTEXITCODE -ne 0) {
    throw "native SAKKE verification failed with exit code $LASTEXITCODE"
}