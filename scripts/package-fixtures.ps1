$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$destination = Join-Path $root 'examples/dist'
New-Item -Path $destination -ItemType Directory -Force | Out-Null
foreach ($id in @('fixture-a', 'fixture-b')) {
    $contents = Join-Path $root "examples/$id"
    $manifest = Get-Content -LiteralPath (Join-Path $contents 'plugin.json') -Raw | ConvertFrom-Json
    $archive = Join-Path $destination "$($manifest.id)-$($manifest.version).zip"
    Compress-Archive -Path (Join-Path $contents '*') -DestinationPath $archive -Force
    Write-Output $archive
}
