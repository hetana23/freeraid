<#
.SYNOPSIS
  Replace only the boot disk of the test VM with a new image, keeping the
  data disks (and the array on them).

.DESCRIPTION
  New-FreeraidVM.ps1 -Force recreates everything, including empty data disks.
  Use this script instead once an array exists. The boot USB's config/ folder
  is replaced too, so settings must be written again after booting.

.EXAMPLE
  .\Update-FreeraidBoot.ps1 -BootVhdx C:\freeraid-dev\freeraid-usb.vhdx -Start
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)] [string] $BootVhdx,
    [string] $Name = 'freeraid-dev',
    [string] $Directory = 'C:\freeraid-dev',
    [switch] $Start
)
$ErrorActionPreference = 'Stop'

$vm = Get-VM -Name $Name
if ($vm.State -ne 'Off') {
    # Graceful shutdown through Hyper-V integration services; force after 60 s.
    Stop-VM -VM $vm -Force -AsJob | Wait-Job -Timeout 60 | Out-Null
    if ((Get-VM -Name $Name).State -ne 'Off') { Stop-VM -VM $vm -TurnOff -Force }
}

$boot = Join-Path (Join-Path $Directory $Name) 'boot.vhdx'
Copy-Item $BootVhdx $boot -Force
"Boot disk replaced: $boot"

if ($Start) { Start-VM -VM $vm; 'Started.' }
