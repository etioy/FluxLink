[CmdletBinding()]
param()

$ErrorActionPreference = 'Continue'

function Invoke-Checked {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [Parameter(Mandatory = $true)][string[]]$Arguments
    )

    & $FilePath @Arguments
    $code = $LASTEXITCODE
    if ($code -ne 0) {
        throw "$FilePath failed with exit code $code"
    }
}

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$buildRoot = Join-Path $env:LOCALAPPDATA 'FluxLinkBuild'
$toolsRoot = Join-Path $buildRoot 'tools'
$env:GOROOT = Join-Path $toolsRoot 'go1.27.5\go'
$env:GOPATH = Join-Path $buildRoot 'gopath'
$env:GOMODCACHE = Join-Path $env:GOPATH 'pkg\mod'
$env:GOCACHE = Join-Path $buildRoot 'cache\go-build'
$env:GOBIN = Join-Path $toolsRoot 'go1.27.5\mobile-bin'
$env:GOTOOLCHAIN = 'local'
$env:GOFLAGS = '-mod=readonly'
$env:GOSUMDB = 'sum.golang.org'
$env:GOPROXY = 'https://proxy.golang.org'
$env:GONOSUMDB = ''
$env:GOINSECURE = ''
$env:ANDROID_HOME = Join-Path $env:LOCALAPPDATA 'Android\Sdk'
$env:ANDROID_SDK_ROOT = $env:ANDROID_HOME
$env:ANDROID_NDK_HOME = Join-Path $env:ANDROID_HOME 'ndk\27.2.12479018'
$env:ANDROID_NDK_ROOT = $env:ANDROID_NDK_HOME
$env:GONOPROXY = ''

$java = Get-Command java.exe -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $java) {
    throw 'JDK 17 is missing from PATH.'
}
$env:JAVA_HOME = Split-Path -Parent (Split-Path -Parent $java.Source)
$javaVersion = & $java.Source -version 2>&1
if ($LASTEXITCODE -ne 0 -or ($javaVersion -join "`n") -notmatch 'version "17\.') {
    throw "Expected JDK 17; found $($javaVersion -join ' ')"
}

$node = Get-Command node.exe -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $node) {
    throw 'Node.js is missing from PATH.'
}
$env:NODE_HOME = Split-Path -Parent $node.Source
$env:npm_config_userconfig = Join-Path $buildRoot 'config\npmrc-empty'
$env:npm_config_globalconfig = Join-Path $buildRoot 'config\npmrc-global-empty'
$env:npm_config_cache = Join-Path $buildRoot 'cache\npm'
$env:npm_config_registry = 'https://registry.npmjs.org/'
$env:npm_config_ignore_scripts = 'true'
$env:npm_config_audit = 'false'
$env:npm_config_fund = 'false'
$env:NODE_OPTIONS = ''
$env:JAVA_TOOL_OPTIONS = ''
$env:JDK_JAVA_OPTIONS = ''
$env:JAVA_OPTS = ''
$env:GRADLE_OPTS = ''
$env:MAVEN_OPTS = ''
$env:GRADLE_USER_HOME = Join-Path $buildRoot 'cache\gradle'
$env:HTTP_PROXY = $null
$env:HTTPS_PROXY = $null
$env:ALL_PROXY = $null
$env:http_proxy = $null
$env:https_proxy = $null
$env:all_proxy = $null
$env:GIT_CONFIG_GLOBAL = $null
$env:GIT_ASKPASS = $null
$env:SSH_AUTH_SOCK = $null
foreach ($name in @('NODE_AUTH_TOKEN', 'NPM_TOKEN')) {
    Remove-Item -Path "Env:\$name" -ErrorAction SilentlyContinue
}
$env:PATH = @(
    $env:GOBIN
    (Join-Path $env:GOROOT 'bin')
    $env:NODE_HOME
    (Join-Path $env:JAVA_HOME 'bin')
    (Join-Path $env:ANDROID_HOME 'cmdline-tools\latest\bin')
    (Join-Path $env:ANDROID_HOME 'platform-tools')
    (Join-Path $env:WINDIR 'System32')
    $env:WINDIR
) -join ';'

foreach ($directory in @(
    $buildRoot
    $env:GOPATH
    $env:GOMODCACHE
    $env:GOCACHE
    $env:GOBIN
    $env:GRADLE_USER_HOME
    $env:npm_config_cache
    (Split-Path -Parent $env:npm_config_userconfig)
)) {
    if (-not (Test-Path -LiteralPath $directory -PathType Container)) {
        New-Item -ItemType Directory -Path $directory -Force | Out-Null
    }
}

foreach ($config in @($env:npm_config_userconfig, $env:npm_config_globalconfig)) {
    if (Test-Path -LiteralPath $config -PathType Leaf) {
        if ((Get-Item -LiteralPath $config).Length -ne 0) {
            throw "Expected an empty isolated npm config: $config"
        }
    }
    else {
        New-Item -ItemType File -Path $config | Out-Null
    }
}

$requiredFiles = @(
    (Join-Path $env:GOROOT 'bin\go.exe')
    (Join-Path $env:GOBIN 'gomobile.exe')
    (Join-Path $env:GOBIN 'gobind.exe')
    (Join-Path $env:JAVA_HOME 'bin\java.exe')
    (Join-Path $env:ANDROID_HOME 'platforms\android-35\android.jar')
    (Join-Path $env:ANDROID_HOME 'build-tools\35.0.0\aapt2.exe')
    (Join-Path $env:ANDROID_NDK_HOME 'ndk-build.cmd')
    (Join-Path $env:ANDROID_NDK_HOME 'source.properties')
    (Join-Path $env:NODE_HOME 'npm.cmd')
    (Join-Path $repoRoot 'android\gradlew.bat')
    (Join-Path $repoRoot 'frontend\package-lock.json')
)
foreach ($path in $requiredFiles) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "Required build input is missing: $path"
    }
}

$go = Join-Path $env:GOROOT 'bin\go.exe'
$goVersion = & $go version
if ($LASTEXITCODE -ne 0 -or $goVersion -notlike 'go version go1.27.5 *') {
    throw "Expected Go 1.27.5; found $goVersion"
}
$nodeVersion = & (Join-Path $env:NODE_HOME 'node.exe') --version
if ($LASTEXITCODE -ne 0 -or $nodeVersion -ne 'v24.14.0') {
    throw "Expected Node.js v24.14.0; found $nodeVersion"
}
$ndkProperties = Get-Content -LiteralPath (Join-Path $env:ANDROID_NDK_HOME 'source.properties') -Raw
if ($ndkProperties -notmatch 'Pkg\.Revision\s*=\s*27\.2\.12479018') {
    throw 'Expected Android NDK 27.2.12479018.'
}

foreach ($tool in @('gomobile.exe', 'gobind.exe')) {
    $toolPath = Join-Path $env:GOBIN $tool
    $metadata = & $go version -m $toolPath
    if ($metadata[0] -notmatch ': go1\.27\.5$') {
        throw "$tool must be built with Go 1.27.5."
    }
    if ($LASTEXITCODE -ne 0 -or ($metadata -join "`n") -notmatch 'golang\.org/x/mobile\s+v0\.0\.0-20260908204917-8b95e45f8d3e\s+h1:zYnHsDmxfxKH/x9DjYNAdoIdMsP8enB1Ncb10b3pdHk=') {
        throw "$tool does not match the pinned x/mobile module and checksum."
    }
}

$verificationMetadata = Join-Path $repoRoot 'android\gradle\verification-metadata.xml'
if (-not (Test-Path -LiteralPath $verificationMetadata -PathType Leaf)) {
    throw 'Gradle dependency verification metadata is required before running the build.'
}
[xml]$verificationXml = Get-Content -LiteralPath $verificationMetadata -Raw
$verificationNamespaces = New-Object System.Xml.XmlNamespaceManager($verificationXml.NameTable)
$verificationNamespaces.AddNamespace('g', 'https://schema.gradle.org/dependency-verification')
$metadataVerified = $verificationXml.SelectSingleNode('//g:verify-metadata', $verificationNamespaces)
$verificationHashes = $verificationXml.SelectNodes('//g:sha256', $verificationNamespaces)
if (-not $metadataVerified -or $metadataVerified.InnerText -ne 'true' -or $verificationHashes.Count -eq 0) {
    throw 'Gradle verification metadata must verify metadata and contain SHA-256 checksums.'
}
$wrapperProperties = Join-Path $repoRoot 'android\gradle\wrapper\gradle-wrapper.properties'
if (-not (Select-String -LiteralPath $wrapperProperties -SimpleMatch 'distributionSha256Sum=f1771298a70f6db5a29daf62378c4e18a17fc33c9ba6b14362e0cdf40610380d' -Quiet)) {
    throw 'Gradle wrapper distribution SHA-256 pin is missing or incorrect.'
}

foreach ($privateConfig in @(
    (Join-Path $repoRoot 'android\keystore.properties')
    (Join-Path $repoRoot 'android\local.properties')
    (Join-Path $repoRoot '.npmrc')
    (Join-Path $repoRoot 'frontend\.npmrc')
)) {
    if (Test-Path -LiteralPath $privateConfig -PathType Leaf) {
        throw "Remove private or host-specific configuration from the build checkout: $privateConfig"
    }
}

$frontend = Join-Path $repoRoot 'frontend'
$frontendDist = Join-Path $frontend 'dist'
$mobileDist = Join-Path $repoRoot 'mobile\dist'
$aar = Join-Path $repoRoot 'android\app\libs\admmobile.aar'
if (Test-Path -LiteralPath $aar -PathType Leaf) {
    throw "Refusing to overwrite an existing AAR: $aar"
}
if ((Test-Path -LiteralPath $frontendDist -PathType Container) -and
    @(Get-ChildItem -LiteralPath $frontendDist -Force).Count -gt 0) {
    throw 'frontend\dist contains existing assets; refusing to overwrite them.'
}
if (-not (Test-Path -LiteralPath $mobileDist -PathType Container)) {
    throw 'mobile\dist is missing.'
}
if (@(Get-ChildItem -LiteralPath $mobileDist -Force | Where-Object { $_.Name -ne '.gitkeep' }).Count -gt 0) {
    throw 'mobile\dist contains existing assets; refusing to overwrite them.'
}

$npm = Join-Path $env:NODE_HOME 'npm.cmd'
Invoke-Checked $npm @('--prefix', $frontend, 'audit', '--package-lock-only', '--audit-level=moderate')
Invoke-Checked $npm @('--prefix', $frontend, 'ci', '--ignore-scripts', '--no-audit', '--fund=false')
Invoke-Checked $npm @('--prefix', $frontend, 'run', 'check')
Invoke-Checked $npm @('--prefix', $frontend, 'run', 'build')
if (-not (Test-Path -LiteralPath $frontendDist -PathType Container) -or
    @(Get-ChildItem -LiteralPath $frontendDist -Force).Count -eq 0) {
    throw 'Frontend build did not produce real production assets.'
}
Get-ChildItem -LiteralPath $frontendDist -Force | Copy-Item -Destination $mobileDist -Recurse -Force

if (-not (Test-Path -LiteralPath (Split-Path -Parent $aar) -PathType Container)) {
    New-Item -ItemType Directory -Path (Split-Path -Parent $aar) | Out-Null
}
$gomobile = Join-Path $env:GOBIN 'gomobile.exe'
Invoke-Checked $gomobile @(
    'bind'
    '-target=android/arm64,android/arm,android/amd64'
    '-androidapi'
    '26'
    '-ldflags=-s -w -extldflags=-Wl,-z,max-page-size=16384,-z,common-page-size=16384 -X github.com/StrStark/advance-download-manager/internal/version.Version=1.0.0'
    '-trimpath'
    '-o'
    $aar
    './mobile'
)

$android = Join-Path $repoRoot 'android'
$gradleWrapper = Join-Path $android 'gradlew.bat'
$compileTasks = @(':app:compileDebugKotlin', ':app:compileDebugJavaWithJavac')
$gradleFlags = @('--no-daemon', '--dependency-verification=strict')
Push-Location $android
try {
    $dryRun = & $gradleWrapper ($gradleFlags + @('--dry-run') + $compileTasks) 2>&1
    if ($LASTEXITCODE -ne 0) {
        throw "Gradle compile task graph check failed:`n$($dryRun -join "`n")"
    }
    if (($dryRun -join "`n") -match '(?m)^:app:(assembleDebug|packageDebug|bundleDebug|installDebug)(\s|$)') {
        throw 'Gradle task graph unexpectedly includes APK packaging or installation.'
    }
    Invoke-Checked $gradleWrapper ($gradleFlags + $compileTasks)
}
finally {
    Pop-Location
}
