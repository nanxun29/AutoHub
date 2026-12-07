$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$cache = Join-Path $root '.cache'
$archivePath = Join-Path $cache 'maa-android-v5.15.0.zip'
$expected = '2B880F372833CAD314A54B1316252162C3F66C4F20A4FCAB40EB04CDB6C7A31E'
New-Item -Path $cache -ItemType Directory -Force | Out-Null
if (!(Test-Path -LiteralPath $archivePath)) {
    $partial = "$archivePath.part"
    curl.exe -fsSL --retry 2 'https://github.com/MaaXYZ/MaaFramework/releases/download/v5.15.0/MAA-android-aarch64-v5.15.0.zip' -o $partial
    if ($LASTEXITCODE -ne 0) { throw 'MaaFramework 下载失败' }
    if ((Get-FileHash -LiteralPath $partial -Algorithm SHA256).Hash -ne $expected) { throw 'MaaFramework SHA-256 不匹配' }
    Move-Item -LiteralPath $partial -Destination $archivePath
}
if ((Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash -ne $expected) { throw 'MaaFramework SHA-256 不匹配' }
$libraries = Join-Path $root 'android/app/src/main/jniLibs/arm64-v8a'
New-Item -Path $libraries -ItemType Directory -Force | Out-Null
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [IO.Compression.ZipFile]::OpenRead($archivePath)
try {
    $entries = $zip.Entries | Where-Object { $_.FullName -match '(^|/)bin/[^/]+\.so$' }
    foreach ($entry in $entries) { [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, (Join-Path $libraries $entry.Name), $true) }
    foreach ($name in @('libMaaFramework.so', 'libMaaAndroidNativeControlUnit.so')) {
        if (!(Test-Path -LiteralPath (Join-Path $libraries $name))) { throw "原生包缺少 $name" }
    }
} finally { $zip.Dispose() }

$ocrRef = 'dabcd4681ac990dc4361de26416d986abd80e4aa'
$ocrCache = Join-Path $cache 'ocr-v5-zh-cn'
$ocrAssets = Join-Path $root 'android/app/src/main/assets/maa-ocr'
New-Item -Path $ocrCache, $ocrAssets -ItemType Directory -Force | Out-Null
$hashes = [ordered]@{
    'det.onnx' = '8C3B7EE97913A7942B8565669DC9ACBE8846FBBAF4B63E1D7FDB339005574A33'
    'rec.onnx' = '31FB844CE3A4AAF13E4BEA62AE35F43BD9A509966061980C30DB9B248C542A6B'
    'keys.txt' = 'D1979E9F794C464C0D2E0B70A7FE14DD978E9DC644C0E71F14158CDF8342AF1B'
    'LICENSE' = '2F8AB70FFD1BD53863A27835BE02757A657DE693E2A2AEF9111DBBFA2C5737F0'
}
foreach ($name in $hashes.Keys) {
    $file = Join-Path $ocrCache $name
    if (!(Test-Path -LiteralPath $file)) {
        $relative = if ($name -eq 'LICENSE') { $name } else { "OCR/ppocr_v5/zh_cn/$name" }
        curl.exe -fsSL --retry 2 "https://raw.githubusercontent.com/MaaXYZ/MaaCommonAssets/$ocrRef/$relative" -o "$file.part"
        if ($LASTEXITCODE -ne 0) { throw "OCR 资源下载失败：$name" }
        if ((Get-FileHash -LiteralPath "$file.part" -Algorithm SHA256).Hash -ne $hashes[$name]) { throw "OCR 资源校验失败：$name" }
        Move-Item -LiteralPath "$file.part" -Destination $file
    }
    if ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $hashes[$name]) { throw "OCR 资源校验失败：$name" }
}
$pack = Join-Path $ocrAssets 'zh-cn.ocrpack'
$temporaryPack = "$pack.$([guid]::NewGuid().ToString('N')).part"
$zip = [IO.Compression.ZipFile]::Open($temporaryPack, [IO.Compression.ZipArchiveMode]::Create)
try {
    foreach ($name in 'det.onnx', 'rec.onnx', 'keys.txt') {
        [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, (Join-Path $ocrCache $name), $name)
    }
} finally { $zip.Dispose() }
Move-Item -LiteralPath $temporaryPack -Destination $pack -Force
Copy-Item -LiteralPath (Join-Path $ocrCache 'LICENSE') -Destination (Join-Path $ocrAssets 'LICENSE.txt') -Force
