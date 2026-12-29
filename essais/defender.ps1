# Installe, emploie et retire le filtre pendant que Defender surveille vraiment. Les machines de GitHub l'éteignent :
# le script rallume leur protection, et vérifie qu'elle agit, avant de commencer. À lancer sur une machine jetable.
# -Ancien essaie un programme de la version 3, comme témoin. Aucun fichier n'est envoyé à Microsoft.
param([string]$Msi = '', [string]$Ancien = '', [int]$Attente = 240)
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$prog = "$env:ProgramFiles\FiltreWeb\FiltreWeb.exe"; $code = 'essai-' + [guid]::NewGuid().ToString('N').Substring(0, 8); $jeton = [guid]::NewGuid().ToString('N'); $session = ''
$script:echecs = 0
function Ok($nom, $vrai, $detail = '') { if (-not $vrai) { $script:echecs++ }; Write-Host "$(if ($vrai) { 'ok   ' } else { 'ECHEC' }) $nom ($detail)" }
function Attendre($s, [scriptblock]$f) { $fin = (Get-Date).AddSeconds($s); do { if (& $f) { return $true }; Start-Sleep 1 } while ((Get-Date) -lt $fin); return $false }
function Api($methode, $chemin, $corps) {
  $p = @{ Method = $methode; Uri = "http://127.0.0.1:47811/api/$chemin"; Headers = @{ 'X-Filtre-Web' = '1'; 'X-Filtre-Session' = $script:session }; TimeoutSec = 40; SkipHttpErrorCheck = $true; NoProxy = $true }
  if ($corps) { $p.Body = [Text.Encoding]::UTF8.GetBytes(($corps | ConvertTo-Json -Depth 5)) }
  try { return Invoke-RestMethod @p } catch { return $null }
}
function Repond { $null -ne (Api GET evenements) }
function Detections { @(Get-MpThreatDetection -ErrorAction SilentlyContinue | Where-Object { "$($_.Resources)" -match 'FiltreWeb|Filtre web|verification\.exe' }) }
function Montrer { Detections | ForEach-Object { Write-Host "      $($_.InitialDetectionTime.ToString('u')) $((Get-MpThreat -ThreatID $_.ThreatID -ErrorAction SilentlyContinue).ThreatName) : $($_.Resources -join ' ; ')" } }

Write-Host '== Protection de Defender'
$p = Get-MpPreference
foreach ($x in $p.ExclusionPath) { Remove-MpPreference -ExclusionPath $x }
foreach ($x in $p.ExclusionProcess) { Remove-MpPreference -ExclusionProcess $x }
foreach ($x in $p.ExclusionExtension) { Remove-MpPreference -ExclusionExtension $x }
Set-MpPreference -SubmitSamplesConsent NeverSend
Set-MpPreference -MAPSReporting Advanced -DisableRealtimeMonitoring $false -DisableBehaviorMonitoring $false -DisableIOAVProtection $false -DisableScriptScanning $false -DisableBlockAtFirstSeen $false
Update-MpSignature -ErrorAction SilentlyContinue
$null = Attendre 60 { $e = Get-MpComputerStatus; $e.RealTimeProtectionEnabled -and $e.BehaviorMonitorEnabled }
$e = Get-MpComputerStatus; $p = Get-MpPreference
Write-Host "      mode $($e.AMRunningMode), signatures $($e.AntivirusSignatureVersion), nuage $($p.MAPSReporting), envoi d'échantillons $($p.SubmitSamplesConsent), exclusions : $(@($p.ExclusionPath).Count + @($p.ExclusionProcess).Count)"
Ok 'temps réel et comportement surveillés' ($e.RealTimeProtectionEnabled -and $e.BehaviorMonitorEnabled) "$($e.RealTimeProtectionEnabled), $($e.BehaviorMonitorEnabled)"
# Le fichier d'essai standard des antivirus (eicar.org), sans danger, écrit en deux morceaux.
$f = "$env:TEMP\essai-antivirus.com"; [IO.File]::WriteAllText($f, 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD' + '-ANTIVIRUS-TEST-FILE!$H+H*')
$vu = Attendre 45 { @(Get-MpThreatDetection -ErrorAction SilentlyContinue | Where-Object { "$($_.Resources)" -match 'essai-antivirus' }).Count -gt 0 }
Ok "Defender arrête bien le fichier d'essai" $vu; Remove-Item $f -Force -ErrorAction SilentlyContinue
if ($script:echecs) { Write-Host 'Defender ne surveille pas : cet essai ne prouverait rien.'; exit 1 }

Write-Host '== Installation'
if ($Ancien) { $i = Start-Process $Ancien "installer $jeton" -PassThru; $null = $i.WaitForExit(120000) }
else {
  $i = Start-Process msiexec "/i `"$((Resolve-Path $Msi).Path)`" /qn /norestart" -PassThru -Wait; Ok 'paquet installé' ($i.ExitCode -eq 0) "code $($i.ExitCode)"; $null = Attendre 30 { Repond }
  $h = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($jeton))).ToLower(); $null = Start-Process $prog "premier-code $h" -PassThru -Wait
}
$null = Attendre 30 { Repond }
$r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @('claude', 'gmail', 'drive', 'meet' | Where-Object { -not $Ancien -or $_ -ne 'meet' }); sites = @('example.com') }; $script:session = $r.session; $null = Api POST activer
Start-Process $prog 'icone' -ErrorAction SilentlyContinue
Ok 'le filtre est en route' ((Api GET etat).actif)

Write-Host '== Usage'
$chrome = "$env:ProgramFiles\Google\Chrome\Application\chrome.exe"
foreach ($u in 'https://example.com/', 'https://example.org/') { $c = Start-Process $chrome "--headless=new --no-first-run --user-data-dir=$env:TEMP\d --timeout=15000 --dump-dom $u" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$env:TEMP\d.txt" -RedirectStandardError "$env:TEMP\d.err"; $null = $c.WaitForExit(40000); Write-Host "      $u : $(if ("$(Get-Content "$env:TEMP\d.txt" -Raw)".Contains('Example Domain')) { 'ouvert' } else { 'bloqué' })" }
Restart-Service FiltreWeb -Force -ErrorAction SilentlyContinue
$s = (Get-CimInstance Win32_Service -Filter "Name='FiltreWeb'").ProcessId; if ($s) { Stop-Process -Id $s -Force }
$null = Attendre $Attente { (Detections).Count -gt 0 } # Defender juge parfois après coup
Ok 'le filtre marche encore' ((Test-Path $prog) -and (Repond))

if (-not $Ancien) {
  Write-Host '== Retrait'
  $script:session = (Api POST session @{ code = $code }).session; $null = Api POST desinstallation @{ code = $code }
  Ok 'retiré avec le code' (Attendre 60 { -not (Test-Path $prog) -and -not (Get-Service FiltreWeb -ErrorAction SilentlyContinue) }); Start-Sleep 20
}
$n = (Detections).Count; Montrer
if ($Ancien) { Write-Host "TEMOIN 3.1.1 : $n détection(s)"; exit 0 }
Ok 'Defender allumé : aucune détection' ($n -eq 0) "$n"
if ($script:echecs) { exit 1 }
