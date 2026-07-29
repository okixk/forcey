param(
    [Parameter(Mandatory)][string]$GUI,
    [int]$FileCount = 60000,
    [string]$OutputDirectory = (Join-Path $PSScriptRoot 'artifacts')
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type @'
using System;
using System.Text;
using System.Runtime.InteropServices;
public static class ForceyLayoutWin32 {
    public delegate bool EnumProc(IntPtr hwnd, IntPtr lParam);
    [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
    [StructLayout(LayoutKind.Sequential, CharSet=System.Runtime.InteropServices.CharSet.Unicode)]
    public struct LOGFONT {
        public int Height, Width, Escapement, Orientation, Weight;
        public byte Italic, Underline, StrikeOut, FontCharSet, OutPrecision, ClipPrecision, Quality, PitchAndFamily;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=32)] public string Face;
    }
    [DllImport("user32.dll")] public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr value);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback, IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool EnumChildWindows(IntPtr parent, EnumProc callback, IntPtr lParam);
    [DllImport("user32.dll", CharSet=System.Runtime.InteropServices.CharSet.Unicode)] public static extern int GetWindowText(IntPtr hwnd, StringBuilder value, int count);
    [DllImport("user32.dll", CharSet=System.Runtime.InteropServices.CharSet.Unicode)] public static extern int GetClassName(IntPtr hwnd, StringBuilder value, int count);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hwnd, out RECT value);
    [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hwnd, out RECT value);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool IsHungAppWindow(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr hwnd, IntPtr after, int x, int y, int width, int height, uint flags);
    [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr hwnd, IntPtr dc, uint flags);
    [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr hwnd, uint message, IntPtr wParam, IntPtr lParam);
    [DllImport("gdi32.dll", CharSet=System.Runtime.InteropServices.CharSet.Unicode)] public static extern int GetObjectW(IntPtr handle, int count, ref LOGFONT value);
}
'@

[ForceyLayoutWin32]::SetThreadDpiAwarenessContext([IntPtr](-4)) | Out-Null

function Get-NativeText([IntPtr]$Handle) {
    $value = [Text.StringBuilder]::new(4096)
    [ForceyLayoutWin32]::GetWindowText($Handle, $value, $value.Capacity) | Out-Null
    $value.ToString()
}

function Get-NativeClass([IntPtr]$Handle) {
    $value = [Text.StringBuilder]::new(256)
    [ForceyLayoutWin32]::GetClassName($Handle, $value, $value.Capacity) | Out-Null
    $value.ToString()
}

function Find-ProgressWindow {
    $windows = [Collections.Generic.List[IntPtr]]::new()
    $callback = [ForceyLayoutWin32+EnumProc]{
        param($handle, $unused)
        if ((Get-NativeClass $handle) -eq 'ForceyProgressWindow') {
            $windows.Add($handle)
        }
        return $true
    }
    [ForceyLayoutWin32]::EnumWindows($callback, [IntPtr]::Zero) | Out-Null
    if ($windows.Count) { return $windows[$windows.Count - 1] }
    return [IntPtr]::Zero
}

function Get-LayoutSample([IntPtr]$Handle) {
    $windowRect = [ForceyLayoutWin32+RECT]::new()
    $clientRect = [ForceyLayoutWin32+RECT]::new()
    [ForceyLayoutWin32]::GetWindowRect($Handle, [ref]$windowRect) | Out-Null
    [ForceyLayoutWin32]::GetClientRect($Handle, [ref]$clientRect) | Out-Null
    $controls = [Collections.Generic.List[object]]::new()
    $callback = [ForceyLayoutWin32+EnumProc]{
        param($child, $unused)
        $rect = [ForceyLayoutWin32+RECT]::new()
        [ForceyLayoutWin32]::GetWindowRect($child, [ref]$rect) | Out-Null
        $fontHandle = [ForceyLayoutWin32]::SendMessage($child, 0x31, [IntPtr]::Zero, [IntPtr]::Zero)
        $font = [ForceyLayoutWin32+LOGFONT]::new()
        $fontBytes = [Runtime.InteropServices.Marshal]::SizeOf($font)
        $fontValid = [ForceyLayoutWin32]::GetObjectW($fontHandle, $fontBytes, [ref]$font) -gt 0
        $controls.Add([pscustomobject]@{
            Class = Get-NativeClass $child
            Text = Get-NativeText $child
            X = $rect.Left - $windowRect.Left
            Y = $rect.Top - $windowRect.Top
            Width = $rect.Right - $rect.Left
            Height = $rect.Bottom - $rect.Top
            Font = $font.Face
            FontHeight = $font.Height
            FontWeight = $font.Weight
            FontValid = $fontValid
        }) | Out-Null
        return $true
    }
    [ForceyLayoutWin32]::EnumChildWindows($Handle, $callback, [IntPtr]::Zero) | Out-Null
    [pscustomobject]@{
        DPI = [ForceyLayoutWin32]::GetDpiForWindow($Handle)
        Visible = [ForceyLayoutWin32]::IsWindowVisible($Handle)
        Hung = [ForceyLayoutWin32]::IsHungAppWindow($Handle)
        WindowWidth = $windowRect.Right - $windowRect.Left
        WindowHeight = $windowRect.Bottom - $windowRect.Top
        ClientWidth = $clientRect.Right
        ClientHeight = $clientRect.Bottom
        Controls = $controls
    }
}

function Save-WindowImage([IntPtr]$Handle, [string]$Path) {
    $windowRect = [ForceyLayoutWin32+RECT]::new()
    [ForceyLayoutWin32]::GetWindowRect($Handle, [ref]$windowRect) | Out-Null
    $bitmap = [Drawing.Bitmap]::new(
        $windowRect.Right - $windowRect.Left,
        $windowRect.Bottom - $windowRect.Top
    )
    $graphics = [Drawing.Graphics]::FromImage($bitmap)
    $dc = $graphics.GetHdc()
    $printed = [ForceyLayoutWin32]::PrintWindow($Handle, $dc, 2)
    $graphics.ReleaseHdc($dc)
    $graphics.Dispose()
    $bitmap.Save($Path, [Drawing.Imaging.ImageFormat]::Png)
    $bitmap.Dispose()
    return $printed
}

$fixture = Join-Path $env:TEMP ('forcey-layout-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $fixture | Out-Null
$directoryCount = 60
$filesPerDirectory = [Math]::Ceiling($FileCount / $directoryCount)
for ($directoryIndex = 1; $directoryIndex -le $directoryCount; $directoryIndex++) {
    $directory = Join-Path $fixture ('deep-' + ('x' * 60) + '-' + $directoryIndex)
    New-Item -ItemType Directory -Path $directory | Out-Null
    for ($fileIndex = 1; $fileIndex -le $filesPerDirectory; $fileIndex++) {
        $number = (($directoryIndex - 1) * $filesPerDirectory) + $fileIndex
        if ($number -gt $FileCount) { break }
        [IO.File]::WriteAllText((Join-Path $directory "file-$fileIndex.txt"), 'x')
    }
}

$process = Start-Process -FilePath $GUI -ArgumentList @($fixture) -PassThru
$handle = [IntPtr]::Zero
$deadline = [DateTime]::UtcNow.AddSeconds(15)
while ($handle -eq [IntPtr]::Zero -and [DateTime]::UtcNow -lt $deadline) {
    Start-Sleep -Milliseconds 100
    $handle = Find-ProgressWindow
}
if ($handle -eq [IntPtr]::Zero) { throw 'ForceyProgressWindow was not found.' }

Start-Sleep -Milliseconds 1100
$before = Get-LayoutSample $handle
New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null
$defaultScreenshot = Join-Path $OutputDirectory 'forcey-gui-polished-default.png'
$defaultPrinted = Save-WindowImage $handle $defaultScreenshot
$windowRect = [ForceyLayoutWin32+RECT]::new()
[ForceyLayoutWin32]::GetWindowRect($handle, [ref]$windowRect) | Out-Null
[ForceyLayoutWin32]::SetWindowPos(
    $handle, [IntPtr]::Zero, $windowRect.Left, $windowRect.Top,
    ($windowRect.Right - $windowRect.Left) + 225,
    ($windowRect.Bottom - $windowRect.Top) + 125,
    0x14
) | Out-Null
Start-Sleep -Milliseconds 250
$after = Get-LayoutSample $handle

$resizedScreenshot = Join-Path $OutputDirectory 'forcey-gui-polished-resized.png'
$resizedPrinted = Save-WindowImage $handle $resizedScreenshot
[ForceyLayoutWin32]::GetWindowRect($handle, [ref]$windowRect) | Out-Null
[ForceyLayoutWin32]::SetWindowPos(
    $handle, [IntPtr]::Zero, $windowRect.Left, $windowRect.Top, 400, 200, 0x14
) | Out-Null
Start-Sleep -Milliseconds 250
$minimum = Get-LayoutSample $handle

$process.WaitForExit()
$result = [pscustomobject]@{
    Fixture = $fixture
    ExitCode = $process.ExitCode
    Deleted = -not (Test-Path -LiteralPath $fixture)
    DefaultScreenshot = $defaultScreenshot
    DefaultPrintWindow = $defaultPrinted
    ResizedScreenshot = $resizedScreenshot
    ResizedPrintWindow = $resizedPrinted
    Before = $before
    After = $after
    Minimum = $minimum
}
$json = $result | ConvertTo-Json -Depth 7
[IO.File]::WriteAllText(
    (Join-Path $OutputDirectory 'forcey-gui-layout-final.json'),
    $json,
    [Text.UTF8Encoding]::new($false)
)
$json
