//go:build windows

package vdesktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const winErrorCancelled = 1223

func configureHiddenWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}

func encodePowerShellCommand(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func psSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func joinWindowsCommandLine(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(quoted, " ")
}

func resolvePowerShell() string {
	if p, err := exec.LookPath("powershell.exe"); err == nil && p != "" {
		return p
	}
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	cand := filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	return "powershell.exe"
}

func runPowerShell(ctx context.Context, script string) ([]byte, error) {
	encoded := encodePowerShellCommand("[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; " + script)
	cmd := exec.CommandContext(
		ctx,
		resolvePowerShell(),
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encoded,
	)
	configureHiddenWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.Bytes(), err
}

// Read custom Docker Desktop install paths without starting PowerShell for each CLI invocation.
func windowsDockerAppPath() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Docker Inc.\Docker\1.0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, _ := key.GetStringValue("AppPath")
	return value
}

func inspectWindowsHost(ctx context.Context) windowsHostInfo {
	probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	const script = `
$ErrorActionPreference = 'SilentlyContinue'
$cv = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
$os = Get-CimInstance Win32_OperatingSystem
$cs = Get-CimInstance Win32_ComputerSystem
$cpu = Get-CimInstance Win32_Processor | Select-Object -First 1
$ident = [System.Security.Principal.WindowsIdentity]::GetCurrent()
$principal = New-Object System.Security.Principal.WindowsPrincipal($ident)
$inDocker = $null
try {
  $inDocker = $principal.IsInRole('docker-users')
} catch {
  $inDocker = $null
}
$logon = Get-CimInstance Win32_LogonSession -Filter 'LogonType=2 OR LogonType=10' | Sort-Object StartTime -Descending | Select-Object -First 1
$dockerReg = Get-ItemProperty 'HKLM:\SOFTWARE\Docker Inc.\Docker\1.0'
$svc = Get-Service -Name 'com.docker.service'
$vmms = Get-Service -Name 'vmms'
$pending = (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending') -or
           (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')
$bootEpoch = 0
if ($os -and $os.LastBootUpTime) {
  $bootEpoch = [int64]([DateTimeOffset]$os.LastBootUpTime.ToUniversalTime()).ToUnixTimeSeconds()
}
$buildNum = 0
if ($cv.CurrentBuildNumber) {
  [int]::TryParse([string]$cv.CurrentBuildNumber, [ref]$buildNum) | Out-Null
} elseif ($cv.CurrentBuild) {
  [int]::TryParse([string]$cv.CurrentBuild, [ref]$buildNum) | Out-Null
}
$obj = [ordered]@{
  build = $buildNum
  edition = [string]$cv.EditionID
  product_type = if ($os) { [int]$os.ProductType } else { 0 }
  boot_epoch = $bootEpoch
  hypervisor_present = if ($cs -and $null -ne $cs.HypervisorPresent) { [bool]$cs.HypervisorPresent } else { $null }
  virt_firmware_enabled = if ($cpu -and $null -ne $cpu.VirtualizationFirmwareEnabled) { [bool]$cpu.VirtualizationFirmwareEnabled } else { $null }
  pending_reboot = [bool]$pending
  current_user = if ($ident) { [string]$ident.Name } else { '' }
  logon_id = if ($logon) { [string]$logon.LogonId } else { '' }
  in_docker_users = $inDocker
  is_admin = [bool]$principal.IsInRole([System.Security.Principal.WindowsBuiltInRole]::Administrator)
  docker_app_path = if ($dockerReg) { [string]$dockerReg.AppPath } else { '' }
  docker_service_state = if ($svc) { [string]$svc.Status } else { '' }
  hyperv_service_present = [bool]($null -ne $vmms)
}
$obj | ConvertTo-Json -Compress
`
	raw, err := runPowerShell(probeCtx, script)
	if err != nil && len(bytes.TrimSpace(raw)) == 0 {
		return windowsHostInfo{}
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end <= start {
		return windowsHostInfo{}
	}
	var info windowsHostInfo
	if json.Unmarshal([]byte(trimmed[start:end+1]), &info) != nil {
		return windowsHostInfo{}
	}
	info.Probed = true
	return info
}

func freeDiskBytes(targetPath string) (uint64, bool) {
	checkPath := strings.TrimSpace(targetPath)
	if checkPath == "" {
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		checkPath = sysDrive + `\`
	}
	for {
		if _, err := os.Stat(checkPath); err == nil {
			break
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			break
		}
		checkPath = parent
	}
	ptr, err := windows.UTF16PtrFromString(checkPath)
	if err != nil {
		return 0, false
	}
	var freeAvail uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeAvail, nil, nil); err != nil {
		return 0, false
	}
	return freeAvail, true
}

func runWindowsElevated(ctx context.Context, filePath string, args []string) (int, bool, error) {
	argLine := joinWindowsCommandLine(args)
	var script string
	if argLine != "" {
		script = fmt.Sprintf(`
try {
  $p = Start-Process -FilePath %s -ArgumentList %s -Verb RunAs -WindowStyle Hidden -PassThru -Wait -ErrorAction Stop
  Write-Output ("EXIT_CODE=" + $p.ExitCode)
} catch [System.ComponentModel.Win32Exception] {
  if ($_.Exception.NativeErrorCode -eq %d) {
    Write-Output "UAC_CANCELED=1"
    exit 0
  }
  Write-Error $_.Exception.Message
  exit 1
} catch {
  if ($_.Exception.InnerException -is [System.ComponentModel.Win32Exception] -and $_.Exception.InnerException.NativeErrorCode -eq %d) {
    Write-Output "UAC_CANCELED=1"
    exit 0
  }
  Write-Error $_.Exception.Message
  exit 1
}
`, psSingleQuote(filePath), psSingleQuote(argLine), winErrorCancelled, winErrorCancelled)
	} else {
		script = fmt.Sprintf(`
try {
  $p = Start-Process -FilePath %s -Verb RunAs -WindowStyle Hidden -PassThru -Wait -ErrorAction Stop
  Write-Output ("EXIT_CODE=" + $p.ExitCode)
} catch [System.ComponentModel.Win32Exception] {
  if ($_.Exception.NativeErrorCode -eq %d) {
    Write-Output "UAC_CANCELED=1"
    exit 0
  }
  Write-Error $_.Exception.Message
  exit 1
} catch {
  if ($_.Exception.InnerException -is [System.ComponentModel.Win32Exception] -and $_.Exception.InnerException.NativeErrorCode -eq %d) {
    Write-Output "UAC_CANCELED=1"
    exit 0
  }
  Write-Error $_.Exception.Message
  exit 1
}
`, psSingleQuote(filePath), winErrorCancelled, winErrorCancelled)
	}

	raw, err := runPowerShell(ctx, script)
	text := strings.TrimSpace(string(raw))
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if l == "UAC_CANCELED=1" {
			return winErrorCancelled, true, nil
		}
		if after, ok := strings.CutPrefix(l, "EXIT_CODE="); ok {
			if code, pErr := strconv.Atoi(strings.TrimSpace(after)); pErr == nil {
				return code, false, nil
			}
		}
	}
	if err != nil {
		return 1, false, fmt.Errorf("elevated command failed: %s (%w)", strings.Join(strings.Fields(text), " "), err)
	}
	return 1, false, fmt.Errorf("elevated command returned no exit code: %s", strings.Join(strings.Fields(text), " "))
}

func verifyWindowsDockerSignature(ctx context.Context, installerPath string) error {
	verifyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	script := fmt.Sprintf(`
$sig = Get-AuthenticodeSignature -LiteralPath %s
[ordered]@{
  status = [string]$sig.Status
  subject = if ($sig.SignerCertificate) { [string]$sig.SignerCertificate.Subject } else { '' }
} | ConvertTo-Json -Compress
`, psSingleQuote(installerPath))
	raw, err := runPowerShell(verifyCtx, script)
	if err != nil && len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("verify installer signature: %w", err)
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end <= start {
		return fmt.Errorf("unexpected signature output: %s", strings.Join(strings.Fields(trimmed), " "))
	}
	var parsed struct {
		Status  string `json:"status"`
		Subject string `json:"subject"`
	}
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &parsed); err != nil {
		return fmt.Errorf("parse signature output: %w", err)
	}
	status := strings.ToLower(strings.TrimSpace(parsed.Status))
	if status != "valid" && status != "0" {
		return fmt.Errorf("docker installer signature invalid: %s", parsed.Status)
	}
	if !strings.Contains(strings.ToLower(parsed.Subject), "docker inc") {
		return fmt.Errorf("unexpected docker installer signer: %s", parsed.Subject)
	}
	return nil
}

func launchWindowsDetached(exePath string, args []string) error {
	cmd := exec.Command(exePath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
		HideWindow:    true,
	}
	return cmd.Start()
}
