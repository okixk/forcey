param([Parameter(Mandatory)][string]$Forcey)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:TEMP ('forcey-elevated-cancel-' + [guid]::NewGuid())
$status = Join-Path $env:TEMP ('forcey-elevated-status-' + [guid]::NewGuid() + '.json')
$cancel = Join-Path $env:TEMP ('forcey-elevated-cancel-' + [guid]::NewGuid() + '.request')
$token = [guid]::NewGuid().ToString('N')
New-Item -ItemType Directory -Path $root | Out-Null
1..120 | ForEach-Object {
    $directory=Join-Path $root "d$_"; New-Item -ItemType Directory -Path $directory | Out-Null
    1..100 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $directory "f$_.txt"), 'x') }
}
$user="$env:USERDOMAIN\$env:USERNAME"
icacls $root /inheritance:r /remove:g $user /grant:r '*S-1-5-32-544:(OI)(CI)F' /grant:r '*S-1-5-18:(OI)(CI)F' /C | Out-Null
$process=Start-Process -FilePath $Forcey -ArgumentList @('--background','--no-progress','--status-file',$status,'--cancel-file',$cancel,'--cancel-token',$token,'--',$root) -PassThru
$deadline=[DateTime]::UtcNow.AddSeconds(90); $waiting=$false; $sawStage2=$false; $cancelledElevatedScan=$false
while([DateTime]::UtcNow -lt $deadline -and -not $process.HasExited){
  Start-Sleep -Milliseconds 100
  if(Test-Path $status){ try{$s=Get-Content $status -Raw|ConvertFrom-Json; if($s.stage -ge 2){$sawStage2=$true}; if($s.message -like 'Waiting for administrator*'){$waiting=$true}; if($sawStage2 -and $s.state -eq 'scanning' -and -not $s.stage){[IO.File]::WriteAllText($cancel,$token,[Text.UTF8Encoding]::new($false));$cancelledElevatedScan=$true;break}}catch{} }
}
$process.WaitForExit()
[pscustomobject]@{Root=$root;Status=$status;CancelFile=$cancel;SawStage2=$sawStage2;SawElevationWait=$waiting;CancelledElevatedScan=$cancelledElevatedScan;ExitCode=$process.ExitCode;TargetRemains=(Test-Path $root)}|ConvertTo-Json -Compress
