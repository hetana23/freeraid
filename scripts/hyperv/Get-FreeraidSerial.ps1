<#
.SYNOPSIS
  Capture a Hyper-V VM's COM1 output (named pipe) for a number of seconds.

.DESCRIPTION
  Connects to the pipe configured by New-FreeraidVM.ps1 and writes everything
  received to stdout (and optionally a file). Connect before or right after
  Start-VM to see the whole boot.

.EXAMPLE
  .\Get-FreeraidSerial.ps1 -Seconds 90 -OutFile C:\freeraid-dev\serial.log
#>
[CmdletBinding()]
param(
    [string] $Name = 'freeraid-dev',
    [int]    $Seconds = 60,
    [string] $OutFile
)
$ErrorActionPreference = 'Stop'

$client = New-Object System.IO.Pipes.NamedPipeClientStream('.', "$Name-com1", [System.IO.Pipes.PipeDirection]::In)
$client.Connect(10000)
$buffer = New-Object byte[] 4096
$text = New-Object System.Text.StringBuilder
$deadline = (Get-Date).AddSeconds($Seconds)

while ((Get-Date) -lt $deadline) {
    $task = $client.ReadAsync($buffer, 0, $buffer.Length)
    if (-not $task.Wait([Math]::Max(1, ($deadline - (Get-Date)).TotalMilliseconds))) { break }
    $n = $task.Result
    if ($n -le 0) { break }
    $chunk = [System.Text.Encoding]::UTF8.GetString($buffer, 0, $n)
    [void]$text.Append($chunk)
    [Console]::Out.Write($chunk)
}
$client.Dispose()

if ($OutFile) { $text.ToString() | Set-Content -Path $OutFile -Encoding UTF8 }
