# This probe belongs on an empty hosted Windows image. It uses the published
# installer, the runner account and one temporary standard local account.
param([string]$SecondSid = '')

$ErrorActionPreference = 'Stop'
if (-not $IsWindows -or $env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'Disposable Windows runner required'
}
$second = [bool]$SecondSid
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
if ($second -and $sid -ne $SecondSid) { throw 'Wrong test account' }
$profileRoot = (Get-ItemProperty -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$sid").ProfileImagePath
if (-not $profileRoot -or $profileRoot -ne [Environment]::GetFolderPath('UserProfile')) { throw 'Wrong profile' }
$env:USERPROFILE = $profileRoot
$env:LOCALAPPDATA = Join-Path $profileRoot 'AppData\Local'
$env:APPDATA = Join-Path $profileRoot 'AppData\Roaming'
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
if (-not (Test-Path -LiteralPath $env:TEMP)) { $null = New-Item -ItemType Directory -Path $env:TEMP }
$env:TMP = $env:TEMP
$env:CODEX_HOME = Join-Path $profileRoot 'generated-fold-home'
$programs = Join-Path $env:LOCALAPPDATA 'Programs\CodexFold'
$cli = Join-Path $programs 'codexfold.exe'
$listed = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexFold'
$task = "com.codexfold.fs-$sid"
$work = if ($second) { $PSScriptRoot } else { Join-Path $env:PUBLIC ("fold-pair-" + [guid]::NewGuid().ToString('N')) }
$messages = Join-Path $work 'results'
$role = if ($second) { 'second' } else { 'first' }
$expected = @{}

function Write-ProbeStatus([string]$message) {
    Write-Output "$role $message"
    if ($second) { Add-Content -LiteralPath "$messages\second.log" -Value $message }
}
function Invoke-SetupFile([string]$exe) {
    $p = Start-Process -FilePath $exe -ArgumentList '--quiet' -PassThru -WindowStyle Hidden
    if (-not $p.WaitForExit(150000)) { throw 'Installer timed out' }
    if ($p.ExitCode -ne 0) {
        if (Test-Path -LiteralPath "$env:TEMP\codexfold-setup.log") {
            Get-Content -LiteralPath "$env:TEMP\codexfold-setup.log" -Tail 8 | ForEach-Object { Write-ProbeStatus $_ }
        }
        throw "Installer returned $($p.ExitCode)"
    }
}
function Invoke-FoldCLI {
    $output = & $cli @args 2>&1
    if ($LASTEXITCODE -ne 0) {
        $output | Select-Object -Last 5 | ForEach-Object { Write-ProbeStatus ([string]$_) }
        throw "CLI failed for $($args[0]) $($args[1])"
    }
}
function Confirm-ProbeFiles {
    foreach ($path in $expected.Keys) {
        $actual = [IO.File]::ReadAllBytes($path)
        if ([Convert]::ToBase64String($actual) -cne [Convert]::ToBase64String($expected[$path])) {
            throw "Different bytes in $([IO.Path]::GetFileName($path))"
        }
    }
}
function Add-ProbeBytes([string]$phase) {
    $path = "$env:CODEX_HOME\sessions\same-0.bin"
    $addition = [Text.Encoding]::UTF8.GetBytes("$role $phase")
    $file = [IO.File]::Open($path, 'Append', 'Write', 'ReadWrite')
    try {
        $file.Write($addition, 0, $addition.Length)
        $file.Flush($true)
    } finally { $file.Dispose() }
    $expected[$path] = [byte[]]($expected[$path] + $addition)
    Confirm-ProbeFiles
    Write-ProbeStatus "appended and checked all four files $phase"
}
function Confirm-SharedDriver {
    $driver = Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\WOW6432Node\WinFsp'
    if (-not $driver.InstallDir -or $driver.MountUseMountmgrFromFSD -ne 1) { throw 'Shared driver changed' }
}
function Install-ProbeCopy {
    foreach ($path in @($programs, "$profileRoot\.codexfold", $listed, $env:CODEX_HOME)) {
        if (Test-Path -LiteralPath $path) { throw 'Profile not empty' }
    }
    Confirm-SharedDriver
    $random = [Random]::new($(if ($second) { 21 } else { 77 }))
    foreach ($tree in 'sessions','archived_sessions') {
        $null = New-Item -ItemType Directory -Path "$env:CODEX_HOME\$tree"
        foreach ($i in 0,1) {
            $path = "$env:CODEX_HOME\$tree\same-$i.bin"
            $data = [byte[]]::new(88000 + $i)
            $random.NextBytes($data)
            [IO.File]::WriteAllBytes($path, $data)
            [IO.File]::SetLastWriteTimeUtc($path, [DateTime]::UtcNow.AddHours(-2))
            $expected[$path] = $data
        }
    }
    [IO.File]::WriteAllText("$env:CODEX_HOME\config.toml", "# $role`r`n")
    Invoke-SetupFile "$work\setup.exe"
    if (-not (Test-Path -LiteralPath $listed)) { throw 'Missing uninstall entry' }
    Write-ProbeStatus "installed $(& $cli --version)"
    Confirm-ProbeFiles
    Invoke-FoldCLI setup start --apply --codex-compression-off
    Invoke-FoldCLI fs service install --apply --canonical-namespace --enrollment-interval 2s --enrollment-stable-for 1s --enrollment-batch-size 4
    $limit = [DateTime]::UtcNow.AddMinutes(3)
    do {
        Start-Sleep -Seconds 1
        $count = @(Get-ChildItem -Path "$env:CODEX_HOME\fold-store\fs\sessions\*\state.json" -ErrorAction SilentlyContinue).Count
    } until ($count -eq 4 -or [DateTime]::UtcNow -gt $limit)
    if ($count -ne 4) { throw "Only $count files folded" }
    if (-not (Test-Path -LiteralPath "$env:CODEX_HOME\fold-fs\.codexfold-health")) { throw 'No live mount' }
    $null = Get-ScheduledTask -TaskName $task
    Confirm-ProbeFiles
    Write-ProbeStatus 'four folded, mount and per-user service present'
}
function Remove-ProbeCopy {
    Invoke-SetupFile "$programs\codexfold-uninstall.exe"
    foreach ($path in @($programs, $listed, "$profileRoot\.codexfold", "$env:CODEX_HOME\fold-store", "$env:CODEX_HOME\fold-native")) {
        if (Test-Path -LiteralPath $path) { throw "Not removed: $path" }
    }
    if (Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue) { throw 'Task still present' }
    foreach ($tree in 'sessions','archived_sessions') {
        if ((Get-Item -LiteralPath "$env:CODEX_HOME\$tree").Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw 'Sessions still linked'
        }
    }
    if ([IO.File]::ReadAllText("$env:CODEX_HOME\config.toml") -cne "# $role`r`n") { throw 'Configuration differs' }
    Confirm-ProbeFiles
    Confirm-SharedDriver
    Write-ProbeStatus 'removed, four ordinary files and configuration match, shared driver still installed'
}
function Wait-ProbeFlag([string]$name) {
    $until = [DateTime]::UtcNow.AddMinutes(5)
    while (-not (Test-Path -LiteralPath "$messages\$name")) {
        if (-not $second -and $other.HasExited) { throw "Second account exited $($other.ExitCode)" }
        if ([DateTime]::UtcNow -gt $until) { throw "Timed out waiting for $name" }
        Start-Sleep -Milliseconds 300
    }
}

if ($second) {
    try {
        Write-ProbeStatus 'separate profile opened'
        Install-ProbeCopy
        Add-ProbeBytes 'while both mounted'
        $null = New-Item -ItemType File -Path "$messages\ready"
        Wait-ProbeFlag 'first-removed'
        if (-not (Test-Path -LiteralPath "$env:CODEX_HOME\fold-fs\.codexfold-health")) { throw 'Second mount lost' }
        $null = Get-ScheduledTask -TaskName $task
        Add-ProbeBytes 'after first removal'
        Remove-ProbeCopy
        $null = New-Item -ItemType File -Path "$messages\done"
    } catch {
        Write-ProbeStatus "Failed at line $($_.InvocationInfo.ScriptLineNumber): $($_.Exception.Message)"
        exit 1
    }
    exit 0
}

$null = New-Item -ItemType Directory -Path $work
$null = New-Item -ItemType Directory -Path $messages
Copy-Item -LiteralPath $PSCommandPath -Destination "$work\two.ps1"
Copy-Item -LiteralPath '.tmp\release\setup.exe' -Destination "$work\setup.exe"
Install-ProbeCopy
$name = "Fold$([guid]::NewGuid().ToString('N').Substring(0, 10))"
$password = ConvertTo-SecureString ("Q!5a" + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
$account = New-LocalUser -Name $name -Password $password -AccountExpires (Get-Date).AddHours(1)
try {
    $users = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $users | Where-Object { $_.SID.Value -eq $account.SID.Value })) {
        Add-LocalGroupMember -Group $users -Member $account
    }
    $otherSid = $account.SID.Value
    if ($sid -eq $otherSid) { throw 'Expected two accounts' }
    icacls.exe $work /grant ("*" + $otherSid + ":(OI)(CI)RX") | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not share the fixture' }
    icacls.exe $messages /grant ("*" + $otherSid + ":(OI)(CI)M") | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not share the result markers' }
    $credential = [PSCredential]::new("$env:COMPUTERNAME\$name", $password)
    $other = Start-Process -FilePath "$PSHOME\pwsh.exe" -Credential $credential -LoadUserProfile -WindowStyle Hidden -WorkingDirectory $work -ArgumentList "-NoProfile -NonInteractive -File two.ps1 -SecondSid $otherSid" -PassThru
    Wait-ProbeFlag 'ready'
    Add-ProbeBytes 'while both mounted'
    Remove-ProbeCopy
    $null = New-Item -ItemType File -Path "$messages\first-removed"
    if (-not $other.WaitForExit(300000) -or $other.ExitCode -ne 0 -or -not (Test-Path -LiteralPath "$messages\done")) {
        throw 'Second account did not complete'
    }
    Confirm-ProbeFiles
    Confirm-SharedDriver
    Write-Output 'RESULT two users, eight files, both installations removed'
} finally {
    if (Test-Path -LiteralPath "$messages\second.log") { Get-Content -LiteralPath "$messages\second.log" }
    if ((Get-LocalUser -Name $name).SID.Value -eq $account.SID.Value) {
        Remove-LocalUser -SID $account.SID
    }
    $password.Dispose()
}
