<#
.SYNOPSIS
  Log in on the VM's serial console (COM1 named pipe) and run commands.

.DESCRIPTION
  For automated checks of development images only (root/freeraid). Sends a
  login, then each command, and prints everything the console returns.
  The pipe is opened in asynchronous mode and exactly one read is kept
  outstanding, so a quiet console never blocks the script; a hard deadline
  ends the session regardless.

.EXAMPLE
  .\Invoke-FreeraidConsole.ps1 -Commands 'findmnt /', 'free -m'
#>
[CmdletBinding()]
param(
    [string]   $Name = 'freeraid-dev',
    [string[]] $Commands = @('uname -a'),
    [string]   $User = 'root',
    [string]   $Password = 'freeraid',
    [int]      $WaitSeconds = 3,
    [int]      $MaxSeconds = 90
)
$ErrorActionPreference = 'Stop'

$pipe = New-Object System.IO.Pipes.NamedPipeClientStream('.', "$Name-com1",
    [System.IO.Pipes.PipeDirection]::InOut, [System.IO.Pipes.PipeOptions]::Asynchronous)
$pipe.Connect(10000)
$enc = [System.Text.Encoding]::UTF8
$buf = New-Object byte[] 8192
$script:pending = $null
$hardStop = (Get-Date).AddSeconds($MaxSeconds)

function Send([string] $line) {
    $b = $enc.GetBytes($line + "`r")
    $pipe.Write($b, 0, $b.Length); $pipe.Flush()
}

# Collect output for up to $seconds, reusing a single outstanding read.
function Drain([int] $seconds) {
    $out = New-Object System.Text.StringBuilder
    $deadline = (Get-Date).AddSeconds($seconds)
    if ($deadline -gt $hardStop) { $deadline = $hardStop }
    while ((Get-Date) -lt $deadline) {
        if ($null -eq $script:pending) { $script:pending = $pipe.ReadAsync($buf, 0, $buf.Length) }
        if (-not $script:pending.Wait(250)) { continue }
        $n = $script:pending.Result
        $script:pending = $null
        if ($n -le 0) { break }
        $chunk = $enc.GetString($buf, 0, $n)
        # systemd/agetty probe the terminal size with "ESC[6n" (cursor position
        # report) and wait for an answer; reply like a 50x200 terminal would.
        $esc = [char]27
        $q = ([regex]::Matches($chunk, [regex]::Escape("$esc[6n"))).Count
        for ($i = 0; $i -lt $q; $i++) {
            $r = $enc.GetBytes("$esc[50;200R"); $pipe.Write($r, 0, $r.Length); $pipe.Flush()
        }
        [void]$out.Append($chunk)
    }
    $out.ToString()
}

# Read until $pattern (regex) shows up or $seconds pass; returns the text.
function Expect([string] $pattern, [int] $seconds) {
    $seen = New-Object System.Text.StringBuilder
    $deadline = (Get-Date).AddSeconds($seconds)
    while ((Get-Date) -lt $deadline) {
        [void]$seen.Append((Drain 1))
        if ($seen.ToString() -match $pattern) { return $seen.ToString() }
    }
    throw "timed out waiting for /$pattern/ — last output: $($seen.ToString() | Select-Object -Last 1)"
}

$marker = '__FR_DONE__'
try {
    # Get to a clean login prompt whatever state the console is in: Ctrl-C,
    # Ctrl-D (log out a leftover shell), then Enter until "login:" appears.
    $b = [byte[]](3, 4); $pipe.Write($b, 0, 2); $pipe.Flush()
    [void](Drain 1)
    Send ''
    [void](Expect 'login:\s*$' 30)
    Send $User
    [void](Expect '[Pp]assword:\s*$' 30)
    Send $Password
    [void](Expect '[#$]\s*$' 30)
    # Plain output: no pager, no colors, no echo, wide lines.
    Send 'export PAGER=cat SYSTEMD_PAGER=cat SYSTEMD_COLORS=0 TERM=dumb PS1="# "; stty cols 200 -echo'
    [void](Drain 1)
    foreach ($c in $Commands) {
        if ((Get-Date) -ge $hardStop) { Write-Warning 'MaxSeconds reached'; break }
        "### $c"
        # Each command ends by printing a marker, so we wait exactly as long as needed.
        Send "$c; echo $marker"
        $text = Expect $marker ([Math]::Max($WaitSeconds, 20))
        ($text -replace [regex]::Escape($marker), '').TrimEnd()
    }
    Send 'exit'
    [void](Drain 1)
}
finally {
    $pipe.Dispose()
}
