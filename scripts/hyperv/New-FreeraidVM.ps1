<#
.SYNOPSIS
  Create (or recreate) a Hyper-V test VM that boots the freeRaid disk image.

.DESCRIPTION
  Generation 2 (UEFI) VM, Secure Boot off (systemd-boot is unsigned), the
  FREERAID boot disk plus several empty data disks of different sizes, and
  COM1 on a named pipe so the boot log can be captured (Get-FreeraidSerial.ps1).
  See docs/ko/design-os-image.md §9.

  Requires membership in "Hyper-V Administrators" (no elevation needed).

.EXAMPLE
  .\New-FreeraidVM.ps1 -BootVhdx C:\freeraid-dev\freeraid-usb.vhdx -Force -Start
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)] [string] $BootVhdx,
    [string]   $Name = 'freeraid-dev',
    [string]   $Directory = 'C:\freeraid-dev',
    [int[]]    $DataDiskGB = @(8, 8, 4, 6),
    [int]      $MemoryGB = 4,
    [int]      $Cpus = 2,
    [string]   $Switch = 'Default Switch',
    [switch]   $Force,
    [switch]   $Start
)
$ErrorActionPreference = 'Stop'

$vmDir = Join-Path $Directory $Name
$pipe = "\\.\pipe\$Name-com1"

if (Get-VM -Name $Name -ErrorAction SilentlyContinue) {
    if (-not $Force) { throw "VM '$Name' already exists (use -Force to recreate)" }
    Stop-VM -Name $Name -TurnOff -Force -ErrorAction SilentlyContinue
    Remove-VM -Name $Name -Force
}
if (Test-Path $vmDir) { Remove-Item $vmDir -Recurse -Force }
New-Item -ItemType Directory -Path $vmDir | Out-Null

# The boot disk is copied so the VM never writes to the build output.
$boot = Join-Path $vmDir 'boot.vhdx'
Copy-Item $BootVhdx $boot

$vm = New-VM -Name $Name -Generation 2 -MemoryStartupBytes ($MemoryGB * 1GB) `
    -NoVHD -SwitchName $Switch -Path $Directory
Set-VM -VM $vm -ProcessorCount $Cpus -StaticMemory -CheckpointType Disabled `
    -AutomaticStartAction Nothing -AutomaticStopAction TurnOff
Set-VMFirmware -VM $vm -EnableSecureBoot Off
Set-VMComPort -VM $vm -Number 1 -Path $pipe

$bootDrive = Add-VMHardDiskDrive -VM $vm -Path $boot -Passthru

# Data disks: mixed sizes, like a real freeRaid array.
$i = 1
foreach ($gb in $DataDiskGB) {
    $vhd = Join-Path $vmDir ("data{0}-{1}G.vhdx" -f $i, $gb)
    New-VHD -Path $vhd -SizeBytes ($gb * 1GB) -Dynamic | Out-Null
    Add-VMHardDiskDrive -VM $vm -Path $vhd
    $i++
}

Set-VMFirmware -VM $vm -FirstBootDevice $bootDrive

"Created VM '$Name' in $vmDir"
"  boot: $boot"
"  data: $($DataDiskGB -join ' GB, ') GB"
"  serial: $pipe"

if ($Start) {
    Start-VM -VM $vm
    "Started."
}
