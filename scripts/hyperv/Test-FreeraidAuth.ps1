# Web UI login checks from the Windows host (a LAN client of the test VM).
# Step "setup": no session -> 401, first password, session works.
# Step "after-restart": the saved session still works after freeraidd restarted,
#   wrong passwords are throttled, logout ends the session.
param([Parameter(Mandatory)][string]$Ip, [Parameter(Mandatory)][string]$Step,
      [string]$User = 'nasadmin', [string]$Password = 'Admin-Pass-2026', [string]$CookieFile = "$PSScriptRoot\auth-cookie.txt",
      [string]$KeyFile = "$PSScriptRoot\auth-recovery.txt")
$ErrorActionPreference = 'Stop'
$base = "http://$Ip"

function Req($Method, $Path, $Body, $Session) {
    $a = @{ Uri = "$base$Path"; Method = $Method; UseBasicParsing = $true }
    if ($Body) { $a.Body = [Text.Encoding]::UTF8.GetBytes($Body); $a.ContentType = 'application/json' }
    if ($Session) { $a.WebSession = $Session }
    try { $r = Invoke-WebRequest @a; return @{ Code = [int]$r.StatusCode; Body = $r.Content } }
    catch { return @{ Code = [int]$_.Exception.Response.StatusCode; Body = "$($_.ErrorDetails.Message)" } }
}
function Show($label, $r) {
    # A 204 has no text body (PowerShell 5.1 then returns bytes or nothing).
    $b = if ($r.Body -is [string]) { $r.Body -replace '\s+', ' ' } else { '' }
    "  {0,-38} HTTP {1} {2}" -f $label, $r.Code, $b.Substring(0, [Math]::Min(110, $b.Length))
}
function SessionWith($cookie) {
    $s = New-Object Microsoft.PowerShell.Commands.WebRequestSession
    $s.Cookies.Add((New-Object Net.Cookie('freeraid_session', $cookie, '/', $Ip)))
    $s
}

if ($Step -eq 'setup') {
    Show 'GET /disks without login' (Req GET /api/v1/disks)
    Show 'GET /auth/status' (Req GET /api/v1/auth/status)
    Show 'GET / (web page) without login' (Req GET / | ForEach-Object { $_.Body = ''; $_ })
    Show 'setup with a short password' (Req POST /api/v1/auth/setup "{`"username`":`"$User`",`"password`":`"short`"}")
    Show 'setup with the name root' (Req POST /api/v1/auth/setup '{"username":"root","password":"long-enough-1"}')
    $s = New-Object Microsoft.PowerShell.Commands.WebRequestSession
    $r = Req POST /api/v1/auth/setup "{`"username`":`"$User`",`"password`":`"$Password`"}" $s
    Show 'setup' $r
    Set-Content -Path $KeyFile -Value (($r.Body | ConvertFrom-Json).recoveryKey) -NoNewline
    Show 'setup again (must be refused)' (Req POST /api/v1/auth/setup '{"username":"intruder","password":"someone-else-1"}')
    $c = $s.Cookies.GetCookies($base)['freeraid_session']
    "  cookie: HttpOnly=$($c.HttpOnly) expires=$($c.Expires.ToString('yyyy-MM-dd'))"
    Show 'GET /disks with the session' (Req GET /api/v1/disks $null $s | ForEach-Object { $_.Body = "$($_.Body.Length) bytes"; $_ })
    Show 'GET /system' (Req GET /api/v1/system $null $s | ForEach-Object { $_.Body = ($_.Body -replace '.*("writable":\w+).*', '$1'); $_ })
    Show 'POST with a foreign Origin (CSRF)' (Invoke-Command { try { $r = Invoke-WebRequest -UseBasicParsing -Method Post -Uri "$base/api/v1/storage/refresh" -WebSession $s -Headers @{ Origin = 'http://evil.example' }; @{ Code = [int]$r.StatusCode; Body = $r.Content } } catch { @{ Code = [int]$_.Exception.Response.StatusCode; Body = "$($_.ErrorDetails.Message)" } } })
    Set-Content -Path $CookieFile -Value $c.Value -NoNewline
}
if ($Step -eq 'after-restart') {
    $s = SessionWith (Get-Content $CookieFile -Raw)
    Show 'GET /disks, same session, after restart' (Req GET /api/v1/disks $null $s | ForEach-Object { $_.Body = "$($_.Body.Length) bytes"; $_ })
    Show 'login with a wrong user name' (Req POST /api/v1/auth/login "{`"username`":`"admin`",`"password`":`"$Password`"}")
    foreach ($i in 1..4) { $null = Req POST /api/v1/auth/login "{`"username`":`"$User`",`"password`":`"guess-guess-1`"}" }
    Show 'right password after 5 wrong ones' (Req POST /api/v1/auth/login "{`"username`":`"$User`",`"password`":`"$Password`"}")
    Show 'logout' (Req POST /api/v1/auth/logout $null $s)
    Show 'GET /disks after logout' (Req GET /api/v1/disks $null $s)
    "  waiting 31 s for the lockout..."; Start-Sleep 31
    $s2 = New-Object Microsoft.PowerShell.Commands.WebRequestSession
    Show 'login after the wait' (Req POST /api/v1/auth/login "{`"username`":`"$User`",`"password`":`"$Password`"}" $s2)
    Show 'GET /array with the new session' (Req GET /api/v1/array $null $s2 | ForEach-Object { $_.Body = "$($_.Body.Length) bytes"; $_ })
    # Forgot password: the recovery key from setup, typed sloppily (lowercase, spaces).
    $key = (Get-Content $KeyFile -Raw).ToLower().Replace('-', ' ')
    $s3 = New-Object Microsoft.PowerShell.Commands.WebRequestSession
    $r = Req POST /api/v1/auth/recover "{`"username`":`"$User`",`"recoveryKey`":`"$key`",`"newPassword`":`"Recovered-Pass-1`"}" $s3
    Show 'recover with the recovery key' ($r | ForEach-Object { $_.Body = ($_.Body -replace '"recoveryKey":"[^"]+"', '"recoveryKey":"<new>"'); $_ })
    Show 'GET /disks, old session after recovery' (Req GET /api/v1/disks $null $s2)
    Show 'same recovery key again' (Req POST /api/v1/auth/recover "{`"username`":`"$User`",`"recoveryKey`":`"$key`",`"newPassword`":`"Another-Pass-1`"}")
    Show 'login with the new password' (Req POST /api/v1/auth/login "{`"username`":`"$User`",`"password`":`"Recovered-Pass-1`"}")
    Remove-Item $CookieFile, $KeyFile -ErrorAction SilentlyContinue
}
