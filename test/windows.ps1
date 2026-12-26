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
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type -Namespace Win -Name Api -MemberDefinition '
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr window, int[] rect);
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint flags, int x, int y, uint data, IntPtr extra);'
[Win.Api]::SetProcessDPIAware() | Out-Null
function Button-Visible($app) { # ist der blaue Knopf unten rechts schon da?
  $app.Refresh(); $r = New-Object int[] 4; [Win.Api]::GetWindowRect($app.MainWindowHandle, $r) | Out-Null
  $dot = New-Object System.Drawing.Bitmap 1, 1; [System.Drawing.Graphics]::FromImage($dot).CopyFromScreen($r[2] - 118, $r[3] - 42, 0, 0, $dot.Size)
  $color = $dot.GetPixel(0, 0); $color.B - $color.R -gt 80
}
function Open-App { # startet wie ein Doppelklick und wartet, bis das Fenster bedienbar ist
  $app = Start-Process $Exe -PassThru; $app.Handle | Out-Null; $script:started += $app
  foreach ($i in 1..40) { $app.Refresh(); if ($app.MainWindowTitle -eq 'HeimVPN' -or $app.HasExited) { break }; Start-Sleep -Milliseconds 500 }
  $watch = [Diagnostics.Stopwatch]::StartNew()
  while (-not (Button-Visible $app) -and $watch.Elapsed.TotalSeconds -lt 60) { Start-Sleep -Milliseconds 500 }
  Write-Host ("  Knopf sichtbar nach {0:n1} s" -f $watch.Elapsed.TotalSeconds); Start-Sleep 2
  $app
}
function Press($app, $keys) {
  (New-Object -ComObject WScript.Shell).AppActivate($app.Id) | Out-Null; Start-Sleep 1
  [System.Windows.Forms.SendKeys]::SendWait($keys)
}
function Click-Main($app) { # klickt auf den Knopf unten rechts
  $app.Refresh(); $r = New-Object int[] 4; [Win.Api]::GetWindowRect($app.MainWindowHandle, $r) | Out-Null
  [Win.Api]::SetCursorPos($r[2] - 70, $r[3] - 42) | Out-Null; Start-Sleep -Milliseconds 300
  [Win.Api]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero); [Win.Api]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
}
function Photo($app, $name) { # Bildschirmfoto ins Protokoll, damit man das Fenster prüfen kann
  $app.Refresh(); $r = New-Object int[] 4; [Win.Api]::GetWindowRect($app.MainWindowHandle, $r) | Out-Null
  $image = New-Object System.Drawing.Bitmap ($r[2] - $r[0]), ($r[3] - $r[1])
  [System.Drawing.Graphics]::FromImage($image).CopyFromScreen($r[0], $r[1], 0, 0, $image.Size)
  $stream = New-Object System.IO.MemoryStream; $image.Save($stream, [System.Drawing.Imaging.ImageFormat]::Png)
  Write-Host "::group::Foto $name"
  [Convert]::ToBase64String($stream.ToArray()) -split '(.{4000})' | Where-Object { $_ } | ForEach-Object { Write-Host "FOTO $name $_" }
  Write-Host '::endgroup::'
}
function Wait-Adapter { foreach ($i in 1..40) { if ((Get-NetAdapter -Name heimvpn -ErrorAction SilentlyContinue).Status -eq 'Up') { Start-Sleep 14; return 'Up' }; Start-Sleep -Milliseconds 500 } }
# Schreibt mit, was über die Netzwerkkarten an eine Adresse geht. Der Tunnel zählt nicht.
function Capture($cards, $address, $action) {
  pktmon filter remove | Out-Null; pktmon filter add -i $address | Out-Null
  pktmon start --capture --comp $cards --pkt-size 128 --file-name "$dir\netz.etl" | Out-Null
  & $action | Out-Null; Start-Sleep 1
  pktmon stop | Out-Null; pktmon etl2txt "$dir\netz.etl" --out "$dir\netz.txt" | Out-Null
  $seen = @(Get-Content "$dir\netz.txt" | Select-String -SimpleMatch " > $address.")
  if ($seen) { $seen | Select-Object -First 3 | Out-String | Write-Host }
  $seen.Count
}
# Ein Container ist aus Sicht von Windows ein fremder Rechner in einem eigenen Netz.
$image = 'mcr.microsoft.com/windows/nanoserver:ltsc2025'
function From-Container($url) { # curl meldet 000, wenn nichts antwortet. Ohne Zahl lief der Container gar nicht.
  $r = "$(docker run --rm $image curl.exe -s -m 6 -o NUL -w '%{http_code}' $url 2>&1)"
  if ($r -match '^[1-5]\d\d$') { 'offen' } elseif ($r -eq '000') { 'gesperrt' } else { "Docker: $r" }
}
function Fetch($url) { $r = curl.exe -s -m 8 $url; "$r" }

$route = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
$lan = (Get-NetIPAddress -InterfaceIndex $route.InterfaceIndex -AddressFamily IPv4 | Select-Object -First 1).IPAddress
# Der Server erkennt seine LAN-Adresse über diese Route. Sie muss am Tunnel vorbeigehen, weil beide Seiten hier derselbe Rechner sind.
route.exe add 192.0.2.1 mask 255.255.255.255 $route.NextHop | Out-Null
Add-Content "$env:SystemRoot\System32\drivers\etc\hosts" "`r`n127.0.0.1 www.tarnung.test`r`n198.51.100.7 internet.test"

# Der Server hat hier keinen eigenen Rechner. Ohne diese Regel liefe sein Verkehr im Kreis wieder in den Tunnel.
$server = Join-Path (Split-Path $Exe) 'server.exe'; Copy-Item $Exe $server
Set-NetFirewallProfile -All -Enabled True -DefaultInboundAction Allow -DefaultOutboundAction Allow
New-NetFirewallRule -DisplayName 'HeimVPN-Test' -Direction Outbound -Program $server -Action Block | Out-Null

$script:started = @()
try {
  $started += Start-Process $Web -PassThru -NoNewWindow -ArgumentList '-http', '127.0.0.1:8081' -RedirectStandardError "$dir\web.log"
  $started += Start-Process $Web -PassThru -NoNewWindow -ArgumentList '-plain', "${lan}:8080", '-text', 'heimdienst'
  $state = "$dir\server.json"
  # Ein echter Name wie bei DynDNS. sslip.io beantwortet ihn mit der Adresse, die darin steht.
  $name = "$($lan -replace '\.', '-').sslip.io"
  & $server server setup -state $state -no-service -skip-check -host $name -sni www.tarnung.test -device test -port 8443 -listen 8443 > "$dir\link.txt"
  $link = (Select-String -Path "$dir\link.txt" -Pattern '^heimvpn://\S+').Matches[0].Value
  $started += Start-Process $server -PassThru -NoNewWindow -ArgumentList 'server', 'run', '-state', $state -RedirectStandardError "$dir\server.log" -RedirectStandardOutput "$dir\server.out"
  Start-Sleep 2

  Write-Host '1. Vorher'
  Check 'Internet geht direkt' (Reach 'http://1.1.1.1/') 'offen'
  $cards = @(pktmon list | Select-String '^\s*(\d+)\s+[0-9A-F]{2}-' | ForEach-Object { $_.Matches[0].Groups[1].Value })
  Write-Host "  Netzwerkkarten für den Mitschnitt: $cards"
  Check 'Gegenprobe: Mitschnitt sieht direkten Verkehr' ((Capture $cards '1.1.1.1' { Reach 'http://1.1.1.1/' }) -gt 0) 'True'
  Check 'Tunneladresse ist ohne VPN nicht erreichbar' (Fetch 'http://10.255.77.1:8080/') ''

  Check 'Gegenprobe: Name des Servers ist bekannt' (Resolve-DnsName $name -Type A -DnsOnly -ErrorAction SilentlyContinue | Select-Object -First 1).IPAddress $lan
  Clear-DnsClientCache
  # Auf manchen Rechnern von GitHub startet Docker erst noch.
  Start-Service docker -ErrorAction SilentlyContinue
  foreach ($i in 1..20) { docker pull -q $image 2>&1 | Out-Null; if ($LASTEXITCODE -eq 0) { break }; Start-Sleep 5 }
  Check 'Gegenprobe: ein anderer Rechner erreicht diesen' (From-Container "http://${lan}:8080/") 'offen'
  Check 'Gegenprobe: ein Container erreicht das Internet' (From-Container 'http://1.1.1.1/') 'offen'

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
  Check 'Gegenprobe: Route führt am Tunnel vorbei' (Find-NetRoute -RemoteIPAddress 1.1.1.1 | Select-Object -First 1).InterfaceAlias $route.InterfaceAlias
  Check 'Umweg am Tunnel vorbei ist gesperrt' (Reach 'http://1.1.1.1/') 'gesperrt'
  Check 'auch mit Absender aus dem Tunnel geht nichts vorbei' (Capture $cards '1.1.1.1' { curl.exe -s -m 4 -o NUL --interface 10.255.78.1 http://1.1.1.1/ }) 0
  # Eine Verbindung, die durch den Tunnel läuft, wenn die falsche Route dazukommt
  $open = New-Object System.Net.Sockets.TcpClient '10.255.77.1', 8080; $stream = $open.GetStream()
  $say = { param($text) $bytes = [Text.Encoding]::ASCII.GetBytes($text); $stream.Write($bytes, 0, $bytes.Length); $stream.Flush() }
  & $say "GET / HTTP/1.1`r`nHost: x`r`n"; Start-Sleep 1
  $leak = Capture $cards '10.255.77.1' {
    route.exe add 10.255.77.1 mask 255.255.255.255 $route.NextHop; Start-Sleep 1
    try { & $say "Geheim: ja`r`n"; Start-Sleep 3 } catch { }
  }
  Check 'eine bestehende Verbindung weicht nicht aus dem Tunnel aus' $leak 0
  $open.Close(); route.exe delete 10.255.77.1 | Out-Null; Start-Sleep 1
  Check 'ohne die falsche Route geht der Tunnel weiter' (Fetch 'http://10.255.77.1:8080/') 'heimdienst'

  Write-Host '5. Absturz'
  Stop-Process $client -Force; Start-Sleep 3
  Check 'Adapter ist weg' (Get-NetAdapter -Name heimvpn -ErrorAction SilentlyContinue).Status ''
  Check 'Internet bleibt gesperrt' (Reach 'http://1.1.1.1/') 'gesperrt'
  Check 'Namensauflösung bleibt gesperrt' ([bool](Resolve-DnsName github.com -Type A -DnsOnly -QuickTimeout -ErrorAction SilentlyContinue)) 'False'
  Check 'andere Rechner im Netz kommen nicht herein' (From-Container "http://${lan}:8080/") 'gesperrt'
  Check 'Container kommen nicht ins Internet' (From-Container 'http://1.1.1.1/') 'gesperrt'
  & $Exe unlock
  Check 'Sperre lässt sich aufheben' (Reach 'http://1.1.1.1/') 'offen'

  Write-Host '6. Fenster der App'
  # Eine fremde DLL neben dem Programm darf nicht geladen werden, sie hätte sonst Administratorrechte.
  $planted = Join-Path (Split-Path $Exe) 'WebView2Loader.dll'; Copy-Item "$env:SystemRoot\System32\version.dll" $planted
  $app = Open-App; Photo $app 'getrennt'
  Check 'fremde DLL neben dem Programm bleibt draußen' (@($app.Modules | Where-Object { $_.FileName -eq $planted }).Count) 0
  Check 'Fenster ist offen' $app.MainWindowTitle 'HeimVPN'
  $second = Start-Process $Exe -PassThru; $second.Handle | Out-Null; $started += $second
  Check 'zweiter Start öffnet kein zweites HeimVPN' ($second.WaitForExit(8000) -and $second.ExitCode -eq 0) 'True'
  Click-Main $app
  Check 'Verbinden per Knopf' (Wait-Adapter) 'Up'; Photo $app 'verbunden'
  Check 'Heimdienst durch den Tunnel' (Fetch 'http://10.255.77.1:8080/') 'heimdienst'
  Stop-Process $app -Force; Start-Sleep 2
  Check 'Absturz: Internet bleibt gesperrt' (Reach 'http://1.1.1.1/') 'gesperrt'
  $theme = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
  New-Item $theme -Force | Out-Null; Set-ItemProperty $theme AppsUseLightTheme 0 -Type DWord # ab hier im dunklen Modus
  $app = Open-App; Photo $app 'gesperrt'
  Press $app '{TAB}'; Start-Sleep 1; Photo $app 'tastatur'
  Write-Host "  Vordergrund: $([Win.Api]::GetForegroundWindow()), HeimVPN: $($app.MainWindowHandle)"
  Press $app '{ENTER}'
  Check 'Verbinden trotz Sperre, nur mit der Tastatur' (Wait-Adapter) 'Up'; Photo $app 'dunkel'
  $app.Refresh(); $app.CloseMainWindow() | Out-Null
  Check 'Fenster schließen beendet HeimVPN' ($app.WaitForExit(15000) -and $app.ExitCode -eq 0) 'True'
  Check 'Adapter ist weg' (Get-NetAdapter -Name heimvpn -ErrorAction SilentlyContinue).Status ''
  Check 'Internet geht wieder direkt' (Reach 'http://1.1.1.1/') 'offen'
} finally {
  & $Exe unlock
  if ($script:failed) { Get-Content "$env:LOCALAPPDATA\HeimVPN\heimvpn.log" -Tail 25 -ErrorAction SilentlyContinue }
  $started | Where-Object { -not $_.HasExited } | Stop-Process -ErrorAction SilentlyContinue
  if ($script:failed) { Get-ChildItem $dir -Include client.*, server.log, server.out -Recurse | ForEach-Object { Write-Host "--- $($_.Name)"; Get-Content $_ -Tail 25 } }
}
if ($script:failed) { exit 1 }
Write-Host 'ALLES OK'
