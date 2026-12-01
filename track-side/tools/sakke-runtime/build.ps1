# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$OutputDirectory,
    [string]$Distro = 'Ubuntu-24.04'
)

$ErrorActionPreference = 'Stop'
if (-not (Test-Path -LiteralPath $OutputDirectory)) {
    New-Item -ItemType Directory -Path $OutputDirectory | Out-Null
}

function Convert-ToWslPath([string]$Path) {
    $resolved = (Resolve-Path -LiteralPath $Path).Path.Replace('\', '/')
    $converted = & wsl.exe -d $Distro -- wslpath -a $resolved
    if ($LASTEXITCODE -ne 0) { throw "wslpath failed for $Path" }
    return $converted.Trim()
}

$script = Convert-ToWslPath (Join-Path $PSScriptRoot 'build.sh')
$output = Convert-ToWslPath $OutputDirectory
& wsl.exe -d $Distro -- bash $script --output $output
if ($LASTEXITCODE -ne 0) {
    throw "native SAKKE runtime build failed with exit code $LASTEXITCODE"
}