param(
    [Parameter(Mandatory)]
    [ValidatePattern('^[0-9a-f]{40}$')]
    [string]$Candidate,
    [ValidateRange(1024, 65535)]
    [int]$Port = 18437,
    [switch]$PrepareOnly,
    [switch]$KeepRunning
)

$ErrorActionPreference = 'Stop'
if ($env:CPA_CODEX_RESPONSES_PROBE_AUTH) {
    throw 'Unset CPA_CODEX_RESPONSES_PROBE_AUTH before a controlled acceptance run.'
}
if ($Port -eq 8317) {
    throw 'The acceptance port must differ from the existing gateway port.'
}

function Invoke-Checked([string]$Executable, [string[]]$Arguments) {
    & $Executable @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Executable exited with code $LASTEXITCODE."
    }
}

$repo = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$stamp = [guid]::NewGuid().ToString('N').Substring(0, 8)
$project = "cpa-codex-acceptance-$($Candidate.Substring(0, 12))-$stamp"
$image = "cliproxyapi:${project}"
$root = Join-Path ([IO.Path]::GetTempPath()) $project
$source = Join-Path $root 'source'
$archive = Join-Path $root 'candidate.tar'
$runtime = Join-Path $root 'runtime'
$fixture = Join-Path $source 'test/fixtures/native_codex_responses'
$compose = Join-Path $runtime 'compose.yaml'
$overlay = Join-Path $runtime 'compose.acceptance.yaml'
$envFile = Join-Path $runtime 'acceptance.env'

New-Item -ItemType Directory -Path $source | Out-Null
Invoke-Checked git @('-C', $repo, 'archive', '--format=tar', "--output=$archive", $Candidate)
Invoke-Checked tar @('-xf', $archive, '-C', $source)
Invoke-Checked python @((Join-Path $fixture 'seed.py'), $runtime)
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'acceptance_relay.py') -Destination $runtime
@"
services:
  gateway:
    image: $image
    ports: !reset []
  mock:
    image: python:3.12-slim-bookworm
  relay:
    image: python:3.12-slim-bookworm
    command: [python, -u, /acceptance_relay.py]
    depends_on: [gateway]
    ports:
      - "127.0.0.1:${Port}:8317"
    volumes:
      - "./acceptance_relay.py:/acceptance_relay.py:ro"
    networks: [default, ingress]
networks:
  default:
    internal: true
  ingress: {}
"@ | Set-Content -Encoding ascii $overlay
Set-Content -Encoding ascii $envFile -Value '# This run uses only synthetic configuration.'
$composeArgs = @('compose', '--env-file', $envFile, '-p', $project, '-f', $compose, '-f', $overlay)

Write-Host "Candidate $Candidate"
Write-Host "Project $project"
Write-Host "Runtime $runtime"
Write-Host "Gateway http://127.0.0.1:$Port"
Invoke-Checked docker ($composeArgs + @('config', '--quiet'))
if ($PrepareOnly) {
    return
}

Push-Location $source
try {
    Invoke-Checked go @('test', './internal/api', './internal/runtime/executor', '-run', '^(TestManagedCodexCompatibility|TestManagedCodex(Chat|Responses)HTTPContract$|TestOfficialPlanVerifiedFlowSettlesCreditsAndDeniesNextAttempt$)', '-count=1')
    Invoke-Checked docker @('build', '--build-arg', "COMMIT=$Candidate", '--build-arg', "CLI_PROXY_IMAGE=$image", '--build-arg', "VERSION=$project", '--label', "org.opencontainers.image.revision=$Candidate", '-t', $image, '.')
} finally {
    Pop-Location
}

$passed = $false
try {
    Invoke-Checked docker ($composeArgs + @('up', '-d', 'gateway', 'mock', 'relay'))
    $container = docker @composeArgs ps -q gateway
    if ($LASTEXITCODE -ne 0 -or -not $container) {
        throw 'The isolated gateway container was not found.'
    }
    $inspection = Invoke-Checked docker @('inspect', $container) | ConvertFrom-Json
    $revision = $inspection.Config.Labels.'org.opencontainers.image.revision'
    if ($revision -ne $Candidate -or $inspection.Config.Image -ne $image) {
        throw 'The running gateway image revision does not match the requested candidate.'
    }
    Write-Host "Running image $image ($($inspection.Image))"
    Write-Host "Running revision $revision"

    $ready = $false
    for ($attempt = 0; $attempt -lt 30; $attempt++) {
        try {
            $response = Invoke-RestMethod -Uri "http://127.0.0.1:$Port/v1/models" -Headers @{ Authorization = 'Bearer fixture-17-key' } -TimeoutSec 2
            $ready = @($response.data.id) -contains 'business-gpt-6.2-sol'
            if ($ready) { break }
        } catch {
            $ready = $false
        }
        Start-Sleep -Seconds 1
    }
    if (-not $ready) {
        throw 'The isolated gateway did not publish the synthetic model alias.'
    }
    Invoke-Checked python @((Join-Path $fixture 'drive.py'), $runtime, '--port', "$Port")
    $passed = $true
} finally {
    docker @composeArgs logs --no-color gateway mock relay | Set-Content (Join-Path $root 'compose.log')
    if ($KeepRunning -and $passed) {
        Write-Host "Stop this project with docker compose --env-file '$envFile' -p $project -f '$compose' -f '$overlay' down"
    } else {
        Invoke-Checked docker ($composeArgs + @('down'))
    }
}
