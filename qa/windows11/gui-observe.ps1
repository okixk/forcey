param([Parameter(Mandatory)][string]$GUI)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type @'
using System; using System.Text; using System.Runtime.InteropServices;
public static class ForceyWin32 {
 [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
 [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder s, int n);
 [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
 [DllImport("user32.dll")] public static extern bool EnumChildWindows(IntPtr h, EnumProc p, IntPtr l);
 public delegate bool EnumProc(IntPtr h, IntPtr l);
}
'@
$root = Join-Path $env:TEMP ('forcey-final-boss-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $root | Out-Null
1..120 | ForEach-Object {
    $directory = Join-Path $root ('deep-' + ('x' * 80) + '-' + $_)
    New-Item -ItemType Directory -Path $directory | Out-Null
    1..100 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $directory "f$_.txt"), 'x') }
}
[IO.File]::WriteAllText((Join-Path $root 'emoji-😀-é.txt'), 'unicode')
Add-Content -LiteralPath (Join-Path $root 'emoji-😀-é.txt') -Stream forcey.metadata -Value ads
$process = Start-Process -FilePath $GUI -ArgumentList @($root) -PassThru
$sample = $null
$deadline = [DateTime]::UtcNow.AddSeconds(15)
$observeAfter = [DateTime]::UtcNow.AddMilliseconds(1300)
while ([DateTime]::UtcNow -lt $deadline -and -not $process.HasExited) {
    Start-Sleep -Milliseconds 100
    $process.Refresh()
    if ($process.MainWindowHandle -ne 0 -and [DateTime]::UtcNow -ge $observeAfter) {
        $title = New-Object Text.StringBuilder 512; [ForceyWin32]::GetWindowText($process.MainWindowHandle, $title, $title.Capacity) | Out-Null
        $class = New-Object Text.StringBuilder 512; [ForceyWin32]::GetClassName($process.MainWindowHandle, $class, $class.Capacity) | Out-Null
        $children = [Collections.Generic.List[object]]::new()
        $callback = [ForceyWin32+EnumProc]{ param($h, $l) $n=New-Object Text.StringBuilder 512; $c=New-Object Text.StringBuilder 512; [ForceyWin32]::GetWindowText($h,$n,$n.Capacity)|Out-Null; [ForceyWin32]::GetClassName($h,$c,$c.Capacity)|Out-Null; $children.Add([pscustomobject]@{Name=$n.ToString();Class=$c.ToString()})|Out-Null; return $true }
        [ForceyWin32]::EnumChildWindows($process.MainWindowHandle, $callback, [IntPtr]::Zero) | Out-Null
        $window = [System.Windows.Automation.AutomationElement]::FromHandle($process.MainWindowHandle)
        $descendants = $window.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
        $controls = @($descendants | ForEach-Object { [pscustomobject]@{ Name = $_.Current.Name; Class = $_.Current.ClassName; Type = $_.Current.ControlType.ProgrammaticName; Enabled = $_.Current.IsEnabled } })
        $sample = [pscustomobject]@{ WindowName=$title.ToString(); WindowClass=$class.ToString(); Visible=[ForceyWin32]::IsWindowVisible($process.MainWindowHandle); Responsive=$process.Responding; Children=$children; Controls=$controls }
        break
    }
}
$process.WaitForExit()
[pscustomobject]@{ Root=$root; ExitCode=$process.ExitCode; Deleted=(-not (Test-Path -LiteralPath $root)); Sample=$sample } | ConvertTo-Json -Depth 6 -Compress
