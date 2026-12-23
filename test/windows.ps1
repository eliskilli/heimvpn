# Prüft HeimVPN.exe auf echtem Windows. Server und Client laufen auf demselben Rechner.
# Aufruf als Administrator: test\windows.ps1 HeimVPN.exe web.exe
param([string]$Exe, [string]$Web)
$ErrorActionPreference = 'Stop'
$Exe = (Resolve-Path $Exe).Path; $Web = (Resolve-Path $Web).Path
$dir = New-Item -ItemType Directory (Join-Path $env:TEMP "heimvpn-$PID")
$script:failed = $false
function Check($name, $got, $want) {
  if ("$got" -eq "$want") { Write-Host "  ok      $name" } else { Write-Host "  FEHLER  ${name}: '$got' statt '$want'"; $script:failed = $true }
}
function Reach($url) { curl.exe -s -m 6 -o NUL $url; if ($LASTEXITCODE -eq 0) { 'offen' } else { 'gesperrt' } }
function Fetch($url) { $r = curl.exe -s -m 8 $url; "$r" }

$route = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
$lan = (Get-NetIPAddress -InterfaceIndex $route.InterfaceIndex -AddressFamily IPv4 | Select-Object -First 1).IPAddress
# Der Server erkennt seine LAN-Adresse über diese Route. Sie muss am Tunnel vorbeigehen, weil beide Seiten hier derselbe Rechner sind.
route.exe add 192.0.2.1 mask 255.255.255.255 $route.NextHop | Out-Null
Add-Content "$env:SystemRoot\System32\drivers\etc\hosts" "`r`n127.0.0.1 www.tarnung.test`r`n198.51.100.7 internet.test"

$started = @()
try {
  $started += Start-Process $Web -PassThru -NoNewWindow -ArgumentList '-http', '127.0.0.1:8081' -RedirectStandardError "$dir\web.log"
  $started += Start-Process $Web -PassThru -NoNewWindow -ArgumentList '-plain', "${lan}:8080", '-text', 'heimdienst'
  $state = "$dir\server.json"
  & $Exe server setup -state $state -no-service -skip-check -host $lan -sni www.tarnung.test -device test -port 8443 -listen 8443 > "$dir\link.txt"
  $link = (Select-String -Path "$dir\link.txt" -Pattern '^heimvpn://\S+').Matches[0].Value
  $started += Start-Process $Exe -PassThru -NoNewWindow -ArgumentList 'server', 'run', '-state', $state -RedirectStandardError "$dir\server.log" -RedirectStandardOutput "$dir\server.out"
  Start-Sleep 2

  Write-Host '1. Vorher'
  Check 'Internet geht direkt' (Reach 'http://1.1.1.1/') 'offen'
  Check 'Tunneladresse ist ohne VPN nicht erreichbar' (Fetch 'http://10.255.77.1:8080/') ''

  Write-Host '2. Verbinden'
  $client = Start-Process $Exe -PassThru -NoNewWindow -ArgumentList 'connect', $link -RedirectStandardOutput "$dir\client.out" -RedirectStandardError "$dir\client.log"
  $started += $client
  foreach ($i in 1..80) { if ((Get-Content "$dir\client.out" -Raw) -match 'verbunden' -or $client.HasExited) { break }; Start-Sleep -Milliseconds 500 }
  Check 'Client meldet verbunden' ((Get-Content "$dir\client.out" -Raw) -match 'verbunden') 'True'
  Check 'Netzwerkadapter ist aktiv' (Get-NetAdapter -Name heimvpn -ErrorAction SilentlyContinue).Status 'Up'
  $log = Get-Content "$dir\client.log" -Raw
  Check 'HTTPS-Tarnung geht' ($log -match 'Messung https: ok=true') 'True'
  Check 'HTTP/3-Tarnung geht' ($log -match 'Messung http3: ok=true') 'True'

  Write-Host '3. Verkehr'
  Check 'Heimdienst durch den Tunnel' (Fetch 'http://10.255.77.1:8080/') 'heimdienst'
  Check 'Internetverkehr geht in den Tunnel' (Find-NetRoute -RemoteIPAddress 8.8.8.8 | Select-Object -First 1).InterfaceAlias 'heimvpn'
  Check 'Namen löst der Server auf' (Resolve-DnsName internet.test -Type A -DnsOnly -ErrorAction SilentlyContinue | Select-Object -First 1).IPAddress '198.51.100.7'

  Write-Host '4. Falsche Route aus dem fremden WLAN (TunnelVision)'
  route.exe add 1.1.1.1 mask 255.255.255.255 $route.NextHop | Out-Null
  Check 'Umweg am Tunnel vorbei ist gesperrt' (Reach 'http://1.1.1.1/') 'gesperrt'

  Write-Host '5. Absturz'
  Stop-Process $client -Force; Start-Sleep 3
  Check 'Adapter ist weg' (Get-NetAdapter -Name heimvpn -ErrorAction SilentlyContinue).Status ''
  Check 'Internet bleibt gesperrt' (Reach 'http://1.1.1.1/') 'gesperrt'
  Check 'Namensauflösung bleibt gesperrt' ([bool](Resolve-DnsName github.com -Type A -DnsOnly -QuickTimeout -ErrorAction SilentlyContinue)) 'False'
  & $Exe unlock
  Check 'Sperre lässt sich aufheben' (Reach 'http://1.1.1.1/') 'offen'
} finally {
  & $Exe unlock
  $started | Where-Object { -not $_.HasExited } | Stop-Process -ErrorAction SilentlyContinue
  if ($script:failed) { Get-ChildItem $dir -Include client.*, server.log, server.out -Recurse | ForEach-Object { Write-Host "--- $($_.Name)"; Get-Content $_ -Tail 25 } }
}
if ($script:failed) { exit 1 }
Write-Host 'ALLES OK'
