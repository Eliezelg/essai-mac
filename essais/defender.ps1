# Installe, emploie et retire le filtre pendant que Defender surveille vraiment. Les machines de GitHub l'éteignent :
# le script rallume leur protection, et vérifie qu'elle agit, avant de commencer. À lancer sur une machine jetable.
# -Ancien essaie un programme de la version 3, comme témoin. Aucun fichier n'est envoyé à Microsoft.
param([string]$Msi = '', [string]$Ancien = '', [int]$Attente = 20, [switch]$Detache)
if ($Detache) {
  # Defender prend provjobd, l'agent de GitHub, pour un virus. Moins de deux minutes plus tard, la machine ne répond plus : l'essai
  # tourne à part et reste court.
  $j = "$env:TEMP\essai-defender.log"; $l = "$env:TEMP\essai-defender.ps1"; $a = if ($Ancien) { "-Ancien '$Ancien'" } else { "-Msi '$((Resolve-Path $Msi).Path)'" }
  $e = foreach ($n in 'GH_TOKEN', 'MACHINE', 'GITHUB_REPOSITORY', 'GITHUB_SHA') { "`$env:$n = '$([Environment]::GetEnvironmentVariable($n))'" }
  "$($e -join "`n")`n& '$PSCommandPath' $a *> '$j'`n`"FIN `$LASTEXITCODE`" | Add-Content '$j'" | Set-Content $l -Encoding utf8BOM
  $r = Invoke-CimMethod Win32_Process -MethodName Create -Arguments @{ CommandLine = "`"$((Get-Process -Id $PID).Path)`" -NoProfile -File `"$l`"" }; Write-Host "à part : $($r.ReturnValue), $($r.ProcessId)"
  $fin = (Get-Date).AddMinutes(12); do { Start-Sleep 5; $t = Get-Content $j -Raw -ErrorAction SilentlyContinue } until ("$t" -match 'FIN (\d*)' -or (Get-Date) -gt $fin)
  Write-Host $t; if ("$t" -match 'FIN 0') { exit 0 }; exit 1
}
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$prog = "$env:ProgramFiles\FiltreWeb\FiltreWeb.exe"; $code = 'essai-' + [guid]::NewGuid().ToString('N').Substring(0, 8); $jeton = 'a' * 48; $session = ''
$script:echecs = 0
# L'agent de GitHub peut cesser de répondre une fois Defender allumé, et le journal est alors perdu : chaque résultat est
# aussi publié tout de suite, comme état du commit.
$script:rang = 0
function Publier($t, $vrai = $true) {
  if (-not $env:GH_TOKEN) { return }; $script:rang++
  $c = @{ state = $(if ($vrai) { 'success' } else { 'failure' }); context = "defender $($env:MACHINE) $('{0:d2}' -f $script:rang)"; description = $t.Substring(0, [Math]::Min(138, $t.Length)) } | ConvertTo-Json
  try { $null = Invoke-RestMethod -Method POST "https://api.github.com/repos/$($env:GITHUB_REPOSITORY)/statuses/$($env:GITHUB_SHA)" -Headers @{ Authorization = "Bearer $($env:GH_TOKEN)" } -Body ([Text.Encoding]::UTF8.GetBytes($c)) -TimeoutSec 10 } catch { Write-Host "      publication : $_" }
}
function Ok($nom, $vrai, $detail = '') { if (-not $vrai) { $script:echecs++ }; $t = "$(if ($vrai) { 'ok   ' } else { 'ECHEC' }) $nom ($detail)"; Write-Host $t; Publier $t $vrai }
function Attendre($s, [scriptblock]$f) { $fin = (Get-Date).AddSeconds($s); do { if (& $f) { return $true }; Start-Sleep 1 } while ((Get-Date) -lt $fin); return $false }
function Api($methode, $chemin, $corps) {
  $p = @{ Method = $methode; Uri = "http://127.0.0.1:47811/api/$chemin"; Headers = @{ 'X-Filtre-Web' = '1'; 'X-Filtre-Session' = $script:session }; TimeoutSec = 40; SkipHttpErrorCheck = $true; NoProxy = $true }
  if ($corps) { $p.Body = [Text.Encoding]::UTF8.GetBytes(($corps | ConvertTo-Json -Depth 5)) }
  try { return Invoke-RestMethod @p } catch { return $null }
}
function Repond { $null -ne (Api GET evenements) }
# Lance un programme sans lui prêter notre sortie, et sans l'attendre plus que prévu : rend son code, ou « bloqué ».
function Lancer($exe, $args_, $s) {
  $n = "$env:TEMP\sortie-" + [guid]::NewGuid().ToString('N')
  try { $x = Start-Process $exe $args_ -PassThru -RedirectStandardOutput "$n.txt" -RedirectStandardError "$n.err" -ErrorAction Stop } catch { return "refusé : $_" }
  $null = $x.Handle; if (-not $s) { return 'lancé' }
  if ($x.WaitForExit($s * 1000)) { return "$($x.ExitCode)" }; Stop-Process -Id $x.Id -Force -ErrorAction SilentlyContinue; return 'bloqué'
}
# Le service de Defender redémarre quand on change ses réglages : on réessaie au lieu de prendre une panne pour un « rien ».
function Insister([scriptblock]$f, $s = 180) { $fin = (Get-Date).AddSeconds($s); while ($true) { try { return & $f } catch { if ((Get-Date) -gt $fin) { Write-Host "      Defender ne répond pas : $_"; exit 1 }; Start-Sleep 3 } } }
# Deux sources : la liste de Defender et son journal (1116 : menace vue, 1117 : menace traitée).
$debut = Get-Date
function Alertes($motif) {
  $l = @(Insister { Get-MpThreatDetection -ErrorAction Stop } | Where-Object { "$($_.Resources)" -match $motif } | ForEach-Object { "$($_.InitialDetectionTime.ToString('u')) $($_.ThreatID) : $($_.Resources -join ' ; ')" })
  $l += @(Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-Windows Defender/Operational'; Id = 1116, 1117; StartTime = $debut } -ErrorAction SilentlyContinue | ForEach-Object {
      $m = $_.Message -replace '\s+', ' '; $c = [regex]::Match($m, 'Name: (.*?) ID: .*? Path: (.*?) Detection Origin: .*? Process Name: (.*?) (Security|Action)')
      # Ce qui est accusé, pas le programme qui l'a seulement lu. Un message illisible compte, par prudence.
      if (-not $c.Success) { if ($m -match $motif) { "journal $($_.Id) : $m" } }
      elseif ($c.Groups[2].Value -match $motif) { "journal $($_.Id) : $($c.Groups[1].Value) dans $($c.Groups[2].Value), vu par $($c.Groups[3].Value)" }
    })
  return , $l
}
$nous = 'FiltreWeb|Filtre web|verification\.exe'
function Surveille { $e = Insister { Get-MpComputerStatus -ErrorAction Stop }; return $e.AntivirusEnabled -and $e.RealTimeProtectionEnabled -and $e.BehaviorMonitorEnabled -and $e.AMRunningMode -eq 'Normal' }
# Le fichier d'essai standard des antivirus (eicar.org), sans danger, écrit en deux morceaux.
function Reagit($nom, $s) {
  return Attendre $s {
    $f = "$env:TEMP\$nom.com"
    try { [IO.File]::WriteAllText($f, 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD' + '-ANTIVIRUS-TEST-FILE!$H+H*'); $null = [IO.File]::ReadAllText($f) } catch { }
    Start-Sleep 4; $r = (Alertes $nom).Count -gt 0; Remove-Item $f -Force -ErrorAction SilentlyContinue; $r
  }
}

Write-Host '== Protection de Defender'
$atp = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows Advanced Threat Protection'
if (Test-Path $atp) { Remove-ItemProperty $atp ForceDefenderPassiveMode -ErrorAction SilentlyContinue }
Start-Service WinDefend -ErrorAction SilentlyContinue
$p = Insister { Get-MpPreference -ErrorAction Stop }
Insister { Set-MpPreference -SubmitSamplesConsent NeverSend -ErrorAction Stop }
foreach ($x in $p.ExclusionPath) { Insister { Remove-MpPreference -ExclusionPath $x -ErrorAction Stop } }
foreach ($x in $p.ExclusionProcess) { Insister { Remove-MpPreference -ExclusionProcess $x -ErrorAction Stop } }
foreach ($r in @{ DisableRealtimeMonitoring = $false }, @{ DisableBehaviorMonitoring = $false }, @{ DisableIOAVProtection = $false }, @{ DisableScriptScanning = $false }, @{ DisableIntrusionPreventionSystem = $false }, @{ MAPSReporting = 'Advanced' }, @{ DisableBlockAtFirstSeen = $false }, @{ PUAProtection = 'Enabled' }) { Insister { Set-MpPreference @r -ErrorAction Stop } }
try { Update-MpSignature -ErrorAction Stop } catch { Write-Host "      signatures : $_" }
$null = Attendre 120 { Surveille }
$e = Insister { Get-MpComputerStatus -ErrorAction Stop }; $p = Insister { Get-MpPreference -ErrorAction Stop }
Write-Host "      mode $($e.AMRunningMode), signatures $($e.AntivirusSignatureVersion), nuage $($p.MAPSReporting), envoi d'échantillons $($p.SubmitSamplesConsent), exclusions « $($p.ExclusionPath) $($p.ExclusionProcess) »"
Ok 'temps réel et comportement surveillés' (Surveille)
Ok "Defender arrête bien le fichier d'essai" (Reagit 'essai-avant' 180)
if ($script:echecs) {
  Get-WinEvent -LogName 'Microsoft-Windows-Windows Defender/Operational' -MaxEvents 15 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "      $($_.Id) $("$($_.Message)" -replace '\s+', ' ' | ForEach-Object { $_.Substring(0, [Math]::Min(200, $_.Length)) })" }
  Write-Host 'Defender ne surveille pas : cet essai ne prouverait rien.'; exit 1
}

Write-Host '== Installation'
if ($Ancien) { $x = Lancer $Ancien "installer $jeton" 120; Ok 'installé' ($x -eq '0') "code $x, $(Get-Content $env:SystemRoot\Temp\FiltreWeb-installation.txt -ErrorAction SilentlyContinue)" }
else {
  $x = Lancer msiexec "/i `"$((Resolve-Path $Msi).Path)`" /qn /norestart" 180; Ok 'paquet installé' ($x -eq '0') "code $x"; $null = Attendre 30 { Repond }
  $h = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($jeton))).ToLower(); $x = Lancer $prog "premier-code $h" 30; Ok 'premier code permis' ($x -eq '0') "code $x"
}
$null = Attendre 30 { Repond }
$r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @('claude', 'gmail', 'drive', 'meet' | Where-Object { -not $Ancien -or $_ -ne 'meet' }); sites = @('example.com') }; $script:session = $r.session; $null = Api POST activer
$null = Lancer $prog 'icone' 0
Ok 'le filtre est en route' ((Api GET etat).actif)

Write-Host '== Usage'
$chrome = "$env:ProgramFiles\Google\Chrome\Application\chrome.exe"
foreach ($u in 'https://example.com/', 'https://example.org/') { $c = Start-Process $chrome "--headless=new --no-first-run --user-data-dir=$env:TEMP\d --timeout=15000 --dump-dom $u" -PassThru -WindowStyle Hidden -RedirectStandardOutput "$env:TEMP\d.txt" -RedirectStandardError "$env:TEMP\d.err"; $null = $c.WaitForExit(40000); Write-Host "      $u : $(if ("$(Get-Content "$env:TEMP\d.txt" -Raw)".Contains('Example Domain')) { 'ouvert' } else { 'bloqué' })" }
Publier 'navigateur essayé'; Restart-Service FiltreWeb -Force -ErrorAction SilentlyContinue; Publier 'service redémarré'
$s = (Get-CimInstance Win32_Service -Filter "Name='FiltreWeb'").ProcessId; if ($s) { Stop-Process -Id $s -Force }; Publier 'programme tué'
$null = Attendre $Attente { $k = (Alertes $nous).Count; Publier "surveillance : $k détection(s) du filtre"; Start-Sleep 4; $k -gt 0 } # Defender juge parfois après coup
Ok 'le filtre marche encore' ((Test-Path $prog) -and (Repond))

if (-not $Ancien) {
  Write-Host '== Retrait'
  $script:session = (Api POST session @{ code = $code }).session; $null = Api POST desinstallation @{ code = $code }
  Ok 'retiré avec le code' (Attendre 60 { -not (Test-Path $prog) -and -not (Get-Service FiltreWeb -ErrorAction SilentlyContinue) }); Ok "l'icône s'est fermée d'elle-même" (Attendre 20 { -not (Get-Process FiltreWeb -ErrorAction SilentlyContinue) })
}
Get-Process FiltreWeb -ErrorAction SilentlyContinue | Where-Object SessionId -ne 0 | Stop-Process -Force -ErrorAction SilentlyContinue
Alertes '.' | ForEach-Object { $_ } | Where-Object { $_ -notmatch 'essai-avant' } | ForEach-Object { $t = "signalé : $($_.Substring(0, [Math]::Min(400, $_.Length)))"; Write-Host "      $t"; Publier ($t -replace '\d{4}-\d\d-\d\d ', '') }
$l = Alertes $nous; $n = $l.Count
Ok 'Defender surveillait encore à la fin' ((Surveille) -and (Reagit 'essai-apres' 90))
if ($Ancien) { Write-Host "TEMOIN 3.1.1 : $n détection(s)"; Publier "TEMOIN 3.1.1 : $n détection(s)"; exit 0 }
Ok 'Defender allumé : aucune détection' ($n -eq 0) "$n"
if ($script:echecs) { exit 1 }
exit 0
