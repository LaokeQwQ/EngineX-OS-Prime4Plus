# Turn this Windows PC into the Stems renderer for EngineX decks on the same
# LAN / Wi-Fi. Decks find it automatically (UDP 17891 / mDNS) and render on the
# deck again once it is switched off. Set your home Wi-Fi network profile to
# Private in Windows Settings (inbound firewall rules default to Domain,Private
# + LocalSubnet; pass -AllowPublicFirewall only on a trusted home Wi-Fi marked Public).
#
#   powershell -ExecutionPolicy Bypass -File tools\stems\run-home-worker.ps1          # default: install demucs (htdemucs, NVIDIA CUDA or CPU)
#   powershell -ExecutionPolicy Bypass -File tools\stems\run-home-worker.ps1 hpss     # fast spectral split, numpy + scipy only
#   powershell -ExecutionPolicy Bypass -File tools\stems\run-home-worker.ps1 -Drive E:\   # #576: the Stems of the songs on a drive that is
#                                                          # plugged into this PC, without a deck (-Better, -Quality high|standard,
#                                                          # -Part 1/2, -Playlists 12,15, -Join F:\, -List: see drive_stems.py)
# Started by hand with such a drive plugged in and no argument, it asks which of the two it shall do.
#   powershell -ExecutionPolicy Bypass -File tools\stems\run-home-worker.ps1 -WithTunnel   # also for a unit that is somewhere else, over
#                                                          # the internet: it shows an address (https://*.trycloudflare.com) and a password
#
# Needs Python 3 (python.org or the py launcher) and enginex-stemsd.exe (in
# PATH, next to this script, or $env:ENGINEX_STEMSD). Packages go into
# %USERPROFILE%\.enginex-stems\venv.
param(
    [ValidateSet('auto', 'hpss', 'demucs', 'htdemucs', 'engine', 'official')][string]$Backend = $(if ($env:ENGINEX_STEMS_BACKEND) { $env:ENGINEX_STEMS_BACKEND } else { 'demucs' }),
    [ValidateSet('auto', 'torch')][string]$Engine = $(if ($env:ENGINEX_STEMS_ENGINE) { $env:ENGINEX_STEMS_ENGINE } elseif ($env:STEMS_DEMUCS_ENGINE) { $env:STEMS_DEMUCS_ENGINE } else { 'auto' }),
    [Alias('OfficialBin')][string]$EngineStemsBin = $(if ($env:ENGINEX_ENGINE_STEMS_BIN) { $env:ENGINEX_ENGINE_STEMS_BIN } elseif ($env:ENGINEX_STEMS_OFFICIAL_BIN) { $env:ENGINEX_STEMS_OFFICIAL_BIN } elseif ($env:ENGINEX_NATIVE_STEMS_BIN) { $env:ENGINEX_NATIVE_STEMS_BIN } else { '' }),
    [Alias('FromEngineInstaller', 'FromEngineImg', 'EngineUrl')][string]$EngineStemsPackage = $(if ($env:ENGINEX_ENGINE_STEMS_PACKAGE) { $env:ENGINEX_ENGINE_STEMS_PACKAGE } elseif ($env:ENGINEX_OFFICIAL_STEMS_PACKAGE) { $env:ENGINEX_OFFICIAL_STEMS_PACKAGE } else { '' }),
    [switch]$Switch,
    [switch]$AllowPublicFirewall,
    [Alias('Tunnel')][switch]$WithTunnel = ($env:ENGINEX_WITH_TUNNEL -eq '1'),
    # #507: also fetch htdemucs_ft (Demucs' four-model bag; same terms as the htdemucs weights) for decks set to High.
    [switch]$HighQuality = ($env:ENGINEX_STEMS_HIGH_QUALITY -eq '1'),
    [string]$Drive = '',
    [switch]$Better,
    [ValidateSet('', 'high', 'standard')][string]$Quality = '',
    [string]$Part = '',
    [string]$Playlists = '', # 12,15 without quotes arrives as "12 15"
    [string]$Join = '',
    [switch]$List
)
$env:PIP_DISABLE_PIP_VERSION_CHECK = '1'
if (-not $env:HF_HUB_VERBOSITY) { $env:HF_HUB_VERBOSITY = 'error' } # the place the model comes from asks everybody for an account that nobody needs
# Not 'Stop': Windows PowerShell 5.1 would turn a probe's stderr (2>$null) into an error. Failures throw.
$ErrorActionPreference = 'Continue'
$here = $PSScriptRoot
$home_ = if ($env:ENGINEX_STEMS_HOME) { $env:ENGINEX_STEMS_HOME } else { Join-Path $env:USERPROFILE '.enginex-stems' }
$venv = Join-Path $home_ 'venv'
$py = Join-Path $venv 'Scripts\python.exe'
if (-not $Drive -and ($PSBoundParameters.Count -eq 0 -or ($PSBoundParameters.Count -eq 1 -and $Switch)) -and -not [Console]::IsInputRedirected) {
    # #576: somebody sits here. A drive with an Engine library is plugged in: its Stems now, or the decks as always?
    $offer = Join-Path $here 'drive_stems.py'
    $asked = if (Get-Command py.exe -ErrorAction SilentlyContinue) { @(& py.exe -3 $offer --offer) } else { @(& python.exe $offer --offer) }
    if ($LASTEXITCODE -eq 130) { exit 130 } # Ctrl+C: that is the end of all of it
    if ($asked.Count -ge 2 -and $asked[0] -eq '--drive') {
        $Drive = $asked[1]
        if ($asked -contains '--better') { $Better = [switch]$true }
        $at = [array]::IndexOf($asked, '--playlists')
        if ($at -ge 2) { $Playlists = $asked[$at + 1] }
        $Switch = [switch]$false
        $Backend = 'demucs'
    }
}
if ($Drive -and $Backend -notin 'auto', 'demucs', 'htdemucs') { throw "Stems for a drive are made with demucs, not with $Backend" }
if (-not $Drive -and ($Better -or $Quality -or $Part -or $Playlists -or $Join -or $List)) { throw '-Better, -Quality, -Part, -Playlists, -Join and -List need -Drive' }
if ($Drive) { $Backend = 'demucs' }
if ($Switch) {
    $modeFile = Join-Path $home_ 'mode.conf'
    $saved = if (Test-Path $modeFile) { (Get-Content $modeFile -Raw).Trim() } else { 'demucs' }
    Write-Host '[1] Official Engine DJ Stems (engine)'
    Write-Host '[2] HTDemucs Neural (demucs)'
    Write-Host '[3] HPSS Lightweight (hpss)'
    Write-Host '[4] HTDemucs for a unit that is somewhere else, over the internet'
    $choice = Read-Host "Choose Stems mode [$saved]"
    if (-not $choice) { $choice = $saved }
    switch ($choice.ToLower()) {
        '1' { $Backend = 'engine' }
        'engine' { $Backend = 'engine' }
        'official' { $Backend = 'engine' }
        '2' { $Backend = 'demucs' }
        'demucs' { $Backend = 'demucs' }
        '3' { $Backend = 'hpss' }
        'hpss' { $Backend = 'hpss' }
        '4' { $Backend = 'demucs'; $WithTunnel = [switch]$true } # for today: the next start does not open it by itself
        default { throw 'invalid Switch Mode selection' }
    }
    New-Item -ItemType Directory -Force -Path $home_ | Out-Null
    if ($choice -ne '4') { Set-Content -Path $modeFile -Value $Backend }
}
if ($Backend -eq 'official') { $Backend = 'engine' }

$bin = $env:ENGINEX_STEMSD
if (-not $bin) { $bin = (Get-Command enginex-stemsd.exe -ErrorAction SilentlyContinue).Source }
if (-not $bin) { $bin = Join-Path $here 'enginex-stemsd.exe' }
if (-not $Drive) {
    if (-not (Test-Path $bin)) {
        throw "enginex-stemsd.exe not found: put the release binary next to this script or build it with 'go build ./cmd/enginex-stemsd'"
    }
    $bin = (Resolve-Path $bin).Path
}

# Two windows at once (somebody clicked twice): the second one waits until the first has everything ready. Windows hands the turn on by itself
# when a window is closed in the middle.
$turn = New-Object System.Threading.Mutex($false, 'Local\EngineXStemsHelper')
trap { try { $turn.ReleaseMutex() } catch {}; break }
$waits = $false
while ($true) {
    try { if ($turn.WaitOne(500)) { break } } catch { break }
    if (-not $waits) { Write-Host 'EngineX OS: another window is getting everything ready; this one waits for it'; $waits = $true }
}

function Invoke-Checked { & $args[0] $args[1..($args.Count - 1)]; if ($LASTEXITCODE) { throw "failed: $args" } }

function Add-Basics {
    if ($Backend -eq 'engine') {
        & $py -c 'import numpy' 2>$null
        if ($LASTEXITCODE) { Invoke-Checked $py -m pip install -q numpy }
    } else {
        & $py -c 'import numpy, scipy' 2>$null
        if ($LASTEXITCODE) { Invoke-Checked $py -m pip install -q numpy scipy }
    }
    # #197: PyAV lets this computer also encode the stems for the deck; without it the deck encodes them as before.
    & $py -c 'import av' 2>$null
    if ($LASTEXITCODE) { & $py -m pip install -q av; if ($LASTEXITCODE) { Write-Warning 'EngineX OS: PyAV unavailable; the deck encodes the stems itself' } }
}
# The CUDA builds this PC's NVIDIA card runs on: an RTX 50 series (Blackwell) needs CUDA 12.8.
function Get-TorchIndexes {
    if (-not $hasNvidia) { return }
    $caps = (& $smi --query-gpu=compute_cap --format=csv,noheader 2>$null) -join ' '
    # One token: Windows PowerShell drops an empty argument to a program.
    (& $py $worker "--torch-index=$caps") -split ' ' | Where-Object { $_ }
}
# Demucs also asks for two packages that read and write sound files. This helper has PyAV for that and never loads them, and they are
# ready-made for some versions of Python only: with a newer one (3.15 at the end of 2026) pip tried to build them, and the helper could
# not be installed at all. So: Demucs as it is where both are ready-made, else Demucs without the two.
function Add-Demucs {
    & $py -c 'import demucs, torch, julius' 2>$null
    if (-not $LASTEXITCODE) { return $true }
    Write-Host 'EngineX OS: this is the first start: the Stems model and what it needs are fetched now. That can take several minutes.'
    # pip's default Windows torch is CPU-only; an NVIDIA card wants the CUDA build.
    foreach ($index in @(Get-TorchIndexes)) {
        & $py -m pip install -q torch torchaudio --index-url "https://download.pytorch.org/whl/$index" 2>$null | Out-Host
        if (-not $LASTEXITCODE) { break }
    }
    & $py -m pip install -q demucs --only-binary sphn,lameenc 2>$null | Out-Host
    if ($LASTEXITCODE) {
        & $py -m pip install -q torch einops huggingface-hub julius pyyaml safetensors tqdm | Out-Host
        if (-not $LASTEXITCODE) { & $py -m pip install -q demucs --no-deps | Out-Host }
    }
    return (-not $LASTEXITCODE)
}

function Move-Folder($from, $to) { # a virus scanner may still read a file that was just written, and Windows refuses for that moment
    foreach ($n in 1..20) {
        try { Move-Item $from $to -ErrorAction Stop; return } catch { $why = $_; Start-Sleep -Milliseconds 500 }
    }
    throw $why
}
# The newest Python is not always one that the packages exist for: another one that is installed here may do. What is there stays until the
# other one is ready.
function Use-OtherPython([bool]$model) {
    if (-not (Get-Command py.exe -ErrorAction SilentlyContinue)) { return $false }
    & $py -m pip index versions demucs 2>$null | Out-Null
    if ($LASTEXITCODE) { throw 'What the helper needs has to be fetched once, and this PC cannot reach pypi.org now' }
    $tried = (& $py -c "import sys; print('%d.%d' % sys.version_info[:2])")
    $have = (& py.exe -0p 2>$null) -join ' '
    foreach ($v in '3.14', '3.13', '3.12', '3.11', '3.10') {
        if ($v -eq $tried -or $have -notmatch [regex]::Escape($v)) { continue }
        Write-Host "EngineX OS: what the helper needs could not be installed with Python $tried; trying Python $v"
        if (Test-Path "$venv.new") { Remove-Item -Recurse -Force "$venv.new" }
        & py.exe "-$v" -m venv "$venv.new" | Out-Host
        $py = Join-Path "$venv.new" 'Scripts\python.exe' # for what is called from here
        try {
            Add-Basics | Out-Host
            if ($model -and -not (Add-Demucs)) { continue }
        } catch { Write-Host $_; continue }
        if (Test-Path "$venv.old") { Remove-Item -Recurse -Force "$venv.old" }
        Move-Folder $venv "$venv.old"
        try { Move-Folder "$venv.new" $venv } catch { Move-Folder "$venv.old" $venv; throw }
        Remove-Item -Recurse -Force "$venv.old"
        return $true
    }
    if (Test-Path "$venv.new") { Remove-Item -Recurse -Force "$venv.new" }
    return $false
}

$worker = Join-Path $here 'worker.py'
$smi = (Get-Command nvidia-smi.exe -ErrorAction SilentlyContinue).Source
if (-not $smi -and (Test-Path (Join-Path $env:SystemRoot 'System32\nvidia-smi.exe'))) { $smi = Join-Path $env:SystemRoot 'System32\nvidia-smi.exe' }
$hasNvidia = [bool]$smi
# The helper's own Python: made again when it was left half-made, or when the Python it belongs to is gone from this PC.
$works = $false
if (Test-Path $py) { & $py -c 'import pip' 2>$null; $works = -not $LASTEXITCODE }
if (-not $works) {
    if (Test-Path $venv) { Remove-Item -Recurse -Force $venv }
    if (Get-Command py.exe -ErrorAction SilentlyContinue) { Invoke-Checked py.exe -3 -m venv $venv }
    else { Invoke-Checked python.exe -m venv $venv }
}
# What there is to do on a drive is read with Python alone: nothing is fetched for that.
$model = (-not $List) -and ($Backend -in 'auto', 'demucs', 'htdemucs')
$basics = $true
if (-not $List) { try { Add-Basics } catch { Write-Host $_; $basics = $false } }
$ready = $basics -and (-not $model -or (Add-Demucs))
if (-not $ready) { $ready = Use-OtherPython $model }
if (-not $ready -and -not ($basics -and $Backend -eq 'auto')) { # auto falls back to hpss
    throw 'What the helper needs could not be installed; the lines above say why. If they speak of a version or of building something, install Python 3.13 from https://www.python.org beside the Python you have, and start this again.'
}
if ($Backend -eq 'engine') {
    $officialDest = Join-Path $home_ 'official'
    if ($EngineStemsPackage) {
        Write-Host "EngineX OS: extracting official Engine Stems processor into $officialDest ..."
        $extractedBin = (& $py $worker --extract-official $EngineStemsPackage --official-dest $officialDest) | Select-Object -Last 1
        if ($LASTEXITCODE -or -not $extractedBin) { throw 'Failed to extract official Engine Stems processor from the supplied package/URL.' }
        $EngineStemsBin = $extractedBin.Trim()
    }
    $engineArgs = @('--backend', 'engine', '--print-engine-bin')
    if ($EngineStemsBin) { $engineArgs += @('--engine-stems-bin', $EngineStemsBin) }
    $resolvedEngineBin = (& $py $worker @engineArgs 2>$null) | Select-Object -Last 1
    if (($LASTEXITCODE -or -not $resolvedEngineBin) -and -not $EngineStemsBin -and $Switch) {
        Write-Host 'EngineX OS: no locally installed official Engine DJ Stems processor was found.'
        $pkgInput = Read-Host 'Path to official Engine DJ installer/package or official download URL (Enter to cancel)'
        if ($pkgInput) {
            $extractedBin = (& $py $worker --extract-official $pkgInput --official-dest $officialDest) | Select-Object -Last 1
            if (-not $LASTEXITCODE -and $extractedBin) {
                $EngineStemsBin = $extractedBin.Trim()
                $resolvedEngineBin = (& $py $worker --backend engine --engine-stems-bin $EngineStemsBin --print-engine-bin 2>$null) | Select-Object -Last 1
            }
        }
    }
    if ($LASTEXITCODE -or -not $resolvedEngineBin) {
        throw 'Official Engine Stems processor not found. Install Engine DJ Desktop and enable/download Stems, pass -EngineStemsBin, or extract a user-supplied official package/URL with -EngineStemsPackage.'
    }
    $EngineStemsBin = $resolvedEngineBin.Trim()
    $env:ENGINEX_ENGINE_STEMS_BIN = $EngineStemsBin
}
$env:STEMS_DEMUCS_ENGINE = $Engine
$resolvedBackend = (& $py $worker --backend $Backend --engine $Engine --print-backend)
if ($resolvedBackend -eq 'htdemucs') {
    # Fetch the model weights now, not during a deck's first session.
    Invoke-Checked $py -c "from demucs.pretrained import get_model; get_model('htdemucs')"
    if ($HighQuality) {
        & $py -c "from demucs.pretrained import get_model; get_model('htdemucs_ft')"
        if ($LASTEXITCODE -eq 0) { Write-Host 'EngineX OS: High Stems quality (htdemucs_ft) is ready' }
        else { Write-Host 'EngineX OS: High Stems quality (htdemucs_ft) could not be prepared; decks get Standard' -ForegroundColor Yellow }
    }
    $resolvedEngine = (& $py $worker --backend $Backend --engine $Engine --print-engine)
    Write-Host "EngineX OS: HTDemucs engine: $resolvedEngine"
    # An NVIDIA GPU that PyTorch cannot use means rendering on the CPU: say so.
    if ($hasNvidia) {
        $cuda = (& $py $worker --cuda-check) | Select-Object -Last 1
        if (-not $cuda) { $cuda = 'the CUDA check failed' }
        if ($cuda -ne 'ok') {
            Write-Host "EngineX OS: WARNING: this PC has an NVIDIA GPU, but PyTorch cannot use it: $cuda" -ForegroundColor Red
            Write-Host "EngineX OS: Stems will not use the GPU: they render on the CPU, many times slower, or fail. Fix: delete $venv and run this script again, or install torch torchaudio from https://download.pytorch.org/whl/$(@(Get-TorchIndexes)[0]) into it." -ForegroundColor Red
        }
    }
}

try { $turn.ReleaseMutex() } catch {} # everything is ready: the next window's turn
if ($Drive) { # #576: this PC alone, for the drive; the decks are not asked, and no port is opened
    $driveArgs = @((Join-Path $here 'drive_stems.py'), '--drive', $Drive)
    if ($Better) { $driveArgs += '--better' }
    if ($Quality) { $driveArgs += @('--quality', $Quality) }
    if ($Part) { $driveArgs += @('--part', $Part) }
    if ($Playlists) { $driveArgs += @('--playlists', $Playlists) }
    if ($Join) { $driveArgs += @('--join', $Join) }
    if ($List) { $driveArgs += '--list' }
    & $py @driveArgs
    exit $LASTEXITCODE
}

# Ensure Windows Defender Firewall allows UDP 17891 / TCP 17890 on Domain,Private LocalSubnet (Public requires -AllowPublicFirewall).
try {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $isAdmin = $identity -and ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $ruleName = 'EngineX Stems LAN Worker'
    if ($isAdmin) {
        Remove-NetFirewallRule -DisplayName $ruleName -ErrorAction SilentlyContinue | Out-Null
        if ($AllowPublicFirewall) {
            New-NetFirewallRule -DisplayName $ruleName -Direction Inbound -Action Allow -Program $bin -Profile Domain,Private,Public -RemoteAddress LocalSubnet -Enabled True -ErrorAction SilentlyContinue | Out-Null
        } else {
            New-NetFirewallRule -DisplayName $ruleName -Direction Inbound -Action Allow -Program $bin -Profile Domain,Private -RemoteAddress LocalSubnet -Enabled True -ErrorAction SilentlyContinue | Out-Null
        }
    } else {
        $appRules = Get-NetFirewallApplicationFilter -Program $bin -ErrorAction SilentlyContinue | Get-NetFirewallRule -ErrorAction SilentlyContinue | Where-Object { $_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' }
        if ($appRules | Where-Object { $_.Action -eq 'Block' }) {
            Write-Warning "EngineX OS: Windows Firewall has an active Inbound BLOCK rule for $bin. Decks on Wi-Fi/LAN cannot pair until you allow enginex-stemsd.exe on your Private home network (or run PowerShell as Administrator once; pass -AllowPublicFirewall only on a trusted home Wi-Fi marked Public)."
        } elseif (-not ($appRules | Where-Object { $_.Action -eq 'Allow' -and ($_.Profile -match 'Any|Private|Domain') })) {
            Write-Host "EngineX OS: Set your home Wi-Fi to Private in Windows Settings and allow enginex-stemsd.exe on Private networks when Windows Firewall prompts (pass -AllowPublicFirewall as Administrator only on a trusted home Wi-Fi marked Public)." -ForegroundColor Yellow
        }
    }
} catch {}

try {
    $ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.IPAddress -notlike '127.*' -and $_.IPAddress -notlike '169.254.*' } |
        Select-Object -ExpandProperty IPAddress
    if ($ips) {
        Write-Host ("EngineX OS: LAN Stems listener ({0}) on {1}:17890 (UDP discovery 17891)" -f $resolvedBackend, ($ips -join ', '))
    }
} catch {}

$daemonArgs = @('-listen', '0.0.0.0:17890', '-token-file=', '-python', $py, '-worker', $worker, '-backend', $Backend, '-sessions', '2')
if ($Backend -eq 'engine') { $daemonArgs += @('-engine-stems-bin', $EngineStemsBin) }
if ($WithTunnel) { $daemonArgs += @('-tunnel', $home_) }
& $bin @daemonArgs
exit $LASTEXITCODE
