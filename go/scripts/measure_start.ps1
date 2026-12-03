# 启动耗时测量：Start-Process 起进程 + 轮询端口，全程在同一个进程里计时。
#
# 为什么不用 bash：从工具里拉起后台进程时，调度延迟会被算进"启动时间"，
# 同一份代码能测出 0.1s 和 3.5s 两个数。这里用 Start-Process 直接起，计时才干净。

param(
    [Parameter(Mandatory = $true)][string]$Name,
    [Parameter(Mandatory = $true)][int]$Port,
    [Parameter(Mandatory = $true)][string]$FilePath,
    [string]$Arguments = "",
    [Parameter(Mandatory = $true)][string]$WorkDir,
    [string]$EnvPairs = "",
    [int]$TimeoutSec = 60
)

$envs = @{}
foreach ($pair in ($EnvPairs -split ';')) {
    if ([string]::IsNullOrWhiteSpace($pair)) { continue }
    $k, $v = $pair -split '=', 2
    $envs[$k.Trim()] = $v
}

$sw = [System.Diagnostics.Stopwatch]::StartNew()
$proc = Start-Process -FilePath $FilePath -ArgumentList $Arguments -WorkingDirectory $WorkDir `
    -PassThru -WindowStyle Hidden -Environment $envs

$ready = $false
$deadline = (Get-Date).AddSeconds($TimeoutSec)
while ((Get-Date) -lt $deadline) {
    try {
        $resp = Invoke-WebRequest -Uri "http://127.0.0.1:$Port/api/health" -TimeoutSec 2 -UseBasicParsing -ErrorAction Stop
        if ($resp.StatusCode -eq 200) { $ready = $true; break }
    } catch {
        try {
            $resp = Invoke-WebRequest -Uri "http://127.0.0.1:$Port/api/content" -TimeoutSec 2 -UseBasicParsing -ErrorAction Stop
            if ($resp.StatusCode -eq 200) { $ready = $true; break }
        } catch {
            Start-Sleep -Milliseconds 50
        }
    }
}
$sw.Stop()

if (-not $ready) {
    "FAIL $Name 启动超时（$($sw.ElapsedMilliseconds) ms）"
    if (-not $proc.HasExited) { Stop-Process -Id $proc.Id -Force }
    exit 1
}

"$Name`t$($sw.ElapsedMilliseconds)`tpid=$($proc.Id)"
