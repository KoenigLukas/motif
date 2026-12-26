# Run a command in the node agent toolchain container (ADR 0027, ADR 0036),
# in node-agent/ of this checkout. Needs only Docker Desktop and git on the host.
#
#   .\toolchain.ps1 go tool task test     # any command
#   .\toolchain.ps1                        # a shell
#
# PowerShell. Git Bash, Linux and macOS: toolchain.sh does the same.
$ErrorActionPreference = 'Stop'

function Invoke-Checked {
    $out = & $args[0] @($args | Select-Object -Skip 1)
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $out
}

Push-Location $PSScriptRoot
try {
    $root = Invoke-Checked git rev-parse --show-toplevel   # C:/Users/...
    $common = Invoke-Checked git rev-parse --path-format=absolute --git-common-dir
    $gitdir = Invoke-Checked git rev-parse --path-format=absolute --git-dir
    $rel = '.'
    if ($gitdir -ne $common) { $rel = $gitdir.Substring($common.Length + 1) }

    $image = 'motif-node-toolchain:local'
    Invoke-Checked docker build --quiet -t $image toolchain | Out-Null

    # The path under which the Docker Engine knows the checkout: the container
    # mounts it there, so the paths that Compose and testcontainers-go pass to
    # the engine resolve. Docker Desktop for Windows (WSL 2) knows drive X: as
    # /run/desktop/mnt/host/x; elsewhere it is the host path.
    function ConvertTo-EnginePath([string]$path) {
        if ($path -match '^([A-Za-z]):/(.*)$') {
            return "/run/desktop/mnt/host/$($Matches[1].ToLower())/$($Matches[2])"
        }
        return $path
    }
    $engine = ConvertTo-EnginePath $root
    if ($root -match '^([A-Za-z]):/(.*)$') {
        & docker run --rm --entrypoint test -v "${engine}:/probe" $image -f /probe/node-agent/go.mod
        if ($LASTEXITCODE -ne 0) {
            Write-Error "the Docker Engine does not see $root as $engine (Docker Desktop with the WSL 2 backend expected)"
        }
    }

    # The cache volumes and the scratch space (TMPDIR), which is mounted at the
    # engine's own path for the volume.
    foreach ($v in 'motif-go-mod', 'motif-go-cache', 'motif-go-tmp') { Invoke-Checked docker volume create $v | Out-Null }
    $tmp = Invoke-Checked docker volume inspect -f '{{.Mountpoint}}' motif-go-tmp

    $env:MOTIF_REPO = $engine
    $env:MOTIF_TMP = $tmp
    $env:MOTIF_GIT_COMMON_DIR = $common
    $env:MOTIF_GIT_DIR_REL = $rel

    # The lab Pi's key and known_hosts for the hardware checks (FEAT-035),
    # each file alone and read-only: no other key of ~/.ssh enters the
    # container. They are mounted only for the tasks that need them
    # (test:hardware, lab:*) or with MOTIF_LAB_SSH=1 set on the host; every
    # other command runs without the key.
    $sshMounts = @()
    $sshDir = Join-Path $HOME '.ssh'
    $key = Join-Path $sshDir 'motif_pi_ed25519'
    $knownHosts = Join-Path $sshDir 'known_hosts'
    $wantLab = ($env:MOTIF_LAB_SSH -eq '1') -or ($args | Where-Object { $_ -eq 'test:hardware' -or $_ -like 'lab:*' })
    if ($wantLab -and (Test-Path -LiteralPath $key -PathType Leaf) -and (Test-Path -LiteralPath $knownHosts -PathType Leaf)) {
        $sshEngine = ConvertTo-EnginePath ($sshDir -replace '\\', '/')
        $sshMounts = @(
            '-v', "${sshEngine}/motif_pi_ed25519:/run/motif-ssh/motif_pi_ed25519:ro",
            '-v', "${sshEngine}/known_hosts:/run/motif-ssh/known_hosts:ro"
        )
    }
    & docker compose -f toolchain/compose.yaml run --rm @sshMounts go @args
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
