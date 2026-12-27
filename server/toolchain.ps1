# Run a command in the milestone A toolchain container (ADR 0036, ADR 0040),
# in server/ of this checkout. Needs only Docker Desktop and git on the host.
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

    $image = 'motif-go-toolchain:local'
    Invoke-Checked docker build --quiet -t $image toolchain | Out-Null

    # The path under which the Docker Engine knows the checkout: the container
    # mounts it there, so the paths that Compose and testcontainers-go pass to
    # the engine resolve. Docker Desktop for Windows (WSL 2) knows drive X: as
    # /run/desktop/mnt/host/x; elsewhere it is the host path.
    $engine = $root
    if ($root -match '^([A-Za-z]):/(.*)$') {
        $engine = "/run/desktop/mnt/host/$($Matches[1].ToLower())/$($Matches[2])"
        & docker run --rm --entrypoint test -v "${engine}:/probe" $image -f /probe/server/go.mod
        if ($LASTEXITCODE -ne 0) {
            Write-Error "the Docker Engine does not see $root as $engine (Docker Desktop with the WSL 2 backend expected)"
        }
    }

    # The cache volumes and the scratch space (TMPDIR), which is mounted at the
    # engine's own path for the volume.
    foreach ($v in 'motif-go-mod', 'motif-go-cache', 'motif-go-tmp') { Invoke-Checked docker volume create $v | Out-Null }
    $tmp = Invoke-Checked docker volume inspect -f '{{.Mountpoint}}' motif-go-tmp
    # The temporary folders of the test tasks, in memory (see toolchain.sh).
    Invoke-Checked docker volume create -o type=tmpfs -o device=tmpfs -o o=size=3g,mode=1777 motif-test-tmp | Out-Null
    $testTmp = Invoke-Checked docker volume inspect -f '{{.Mountpoint}}' motif-test-tmp

    $env:MOTIF_REPO = $engine
    $env:MOTIF_TMP = $tmp
    $env:MOTIF_TEST_TMP = $testTmp
    $env:MOTIF_GIT_COMMON_DIR = $common
    $env:MOTIF_GIT_DIR_REL = $rel
    & docker compose -f toolchain/compose.yaml run --rm go @args
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
