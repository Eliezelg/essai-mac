# Essai du filtre sur un vrai Windows, avec les vrais navigateurs. À lancer en administrateur, sur une machine jetable :
# le filtre y est installé, attaqué, puis retiré.
param([string]$Exe = "sortie\FiltreWeb-Installer.exe", [string]$Sortie = "resultats")
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$Exe = (Resolve-Path $Exe).Path; New-Item -ItemType Directory -Force $Sortie | Out-Null; $Sortie = (Resolve-Path $Sortie).Path
$code = 'Essai-' + [guid]::NewGuid().ToString('N').Substring(0, 10); $jeton = 'a' * 48
$prog = "$env:ProgramFiles\FiltreWeb\FiltreWeb.exe"; $donnees = "$env:ProgramData\FiltreWeb"; $tache = 'Filtre web - veille'
$script:session = ''; $script:echecs = 0; $script:bilan = @(); $script:images = [ordered]@{}

Add-Type -AssemblyName System.Drawing, System.Windows.Forms
Add-Type @'
using System; using System.Collections.Generic; using System.Runtime.InteropServices; using System.Text;
public static class F {
  delegate bool E(IntPtr f, IntPtr l);
  [DllImport("user32")] static extern bool EnumWindows(E e, IntPtr l);
  [DllImport("user32")] static extern bool IsWindowVisible(IntPtr f);
  [DllImport("user32", CharSet=CharSet.Unicode)] static extern int GetWindowText(IntPtr f, StringBuilder s, int n);
  [DllImport("user32", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t);
  [DllImport("user32")] public static extern IntPtr GetDlgItem(IntPtr f, int id);
  [DllImport("user32", CharSet=CharSet.Unicode)] public static extern IntPtr SendMessage(IntPtr f, uint m, IntPtr w, string l);
  [DllImport("user32")] public static extern bool PostMessage(IntPtr f, uint m, IntPtr w, IntPtr l);
  public static string Texte(IntPtr f) { var s = new StringBuilder(600); GetWindowText(f, s, 600); return s.ToString(); }
  public static string[] Titres() { var r = new List<string>(); EnumWindows((f, l) => { if (IsWindowVisible(f)) { var t = Texte(f); if (t != "") r.Add(t); } return true; }, IntPtr.Zero); return r.ToArray(); }
}
'@

function Etape($t) { Write-Host "`n== $t" }
function Ok($nom, $vrai, $detail = '') {
  $m = if ($vrai) { 'ok   ' } else { 'ECHEC'; }; if (-not $vrai) { $script:echecs++ }
  $script:bilan += "$m $nom$(if ($detail) { " ($detail)" })"; Write-Host "$m $nom $(if ($detail) { "($detail)" })"
}
function Dire($t) { Write-Host "      $t" }
function Attendre($s, [scriptblock]$f) { $fin = (Get-Date).AddSeconds($s); do { if (& $f) { return $true }; Start-Sleep -Milliseconds 250 } while ((Get-Date) -lt $fin); return $false }
function Photo($nom) {
  try { $e = [System.Windows.Forms.SystemInformation]::VirtualScreen; $i = New-Object System.Drawing.Bitmap $e.Width, $e.Height
    $g = [System.Drawing.Graphics]::FromImage($i); $g.CopyFromScreen($e.X, $e.Y, 0, 0, $i.Size); $i.Save("$Sortie\$nom.png"); $g.Dispose()
    # La même image, plus légère, dans le journal de l'essai.
    $c = [System.Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object MimeType -eq 'image/jpeg'; $q = New-Object System.Drawing.Imaging.EncoderParameters 1; $q.Param[0] = New-Object System.Drawing.Imaging.EncoderParameter ([System.Drawing.Imaging.Encoder]::Quality), ([long]55)
    $f = New-Object IO.MemoryStream; $i.Save($f, $c, $q); $i.Dispose(); $script:images[$nom] = [Convert]::ToBase64String($f.ToArray()) } catch { Dire "photo $nom : $_" }
}
function Api($methode, $chemin, $corps) {
  $p = @{ Method = $methode; Uri = "http://127.0.0.1:47811/api/$chemin"; Headers = @{ 'X-Filtre-Web' = '1'; 'X-Filtre-Session' = $script:session }; TimeoutSec = 40; SkipHttpErrorCheck = $true; StatusCodeVariable = 'c'; NoProxy = $true }
  if ($corps) { $p.Body = [Text.Encoding]::UTF8.GetBytes(($corps | ConvertTo-Json -Depth 5)) }
  try { $r = Invoke-RestMethod @p; $script:statut = $c; return $r } catch { $script:statut = 0; return $null }
}
function OuvrirSession { $script:session = (Api POST session @{ code = $code }).session }
function Service { (Get-Service FiltreWeb -ErrorAction SilentlyContinue).Status -eq 'Running' }
function Repond { $null -ne (Api GET evenements) }
$chrome = "$env:ProgramFiles\Google\Chrome\Application\chrome.exe"; $edge = "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"; $firefox = "$env:ProgramFiles\Mozilla Firefox\firefox.exe"
# Ouvre vraiment la page dans le navigateur, sans fenêtre, et rend son contenu.
function Contenu($nav, $url, $options = @()) {
  $d = "$env:TEMP\profil-" + [guid]::NewGuid().ToString('N'); $s = "$d.txt"
  $p = Start-Process $nav -ArgumentList (@('--headless=new', '--disable-gpu', '--no-first-run', "--user-data-dir=$d", '--timeout=15000', '--dump-dom') + $options + $url) -RedirectStandardOutput $s -RedirectStandardError "$d.err" -PassThru -WindowStyle Hidden
  if (-not $p.WaitForExit(40000)) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
  $t = Get-Content $s -Raw -ErrorAction SilentlyContinue; Remove-Item $d, $s, "$d.err" -Recurse -Force -ErrorAction SilentlyContinue; return "$t"
}
$essai = 'https://example.com/'; $marque = 'Example Domain'           # le site ouvert pendant l'essai
$autre = 'https://example.org/'                                       # le site fermé
function Curl($url, $exe = 'curl.exe') { & $exe --noproxy '*' -s -o NUL -m 12 -w '%{http_code}' $url 2>$null }
# Firefox, par son pilote officiel : rend le titre, ou l'erreur.
function Firefox($url, [switch]$Fenetre) {
  $port = 4444 + (Get-Random -Maximum 400); $g = Start-Process "$env:GECKOWEBDRIVER\geckodriver.exe" "--port $port" -PassThru -WindowStyle Hidden; Start-Sleep 2
  $o = @{ prefs = @{ 'browser.shell.checkDefaultBrowser' = $false } }; if (-not $Fenetre) { $o.args = @('-headless') }
  try {
    $s = Invoke-RestMethod -NoProxy -Method POST "http://127.0.0.1:$port/session" -ContentType 'application/json' -Body (@{ capabilities = @{ alwaysMatch = @{ 'moz:firefoxOptions' = $o } } } | ConvertTo-Json -Depth 8) -TimeoutSec 60
    $b = "http://127.0.0.1:$port/session/$($s.value.sessionId)"; $r = ''
    try { Invoke-RestMethod -NoProxy -Method POST "$b/url" -ContentType 'application/json' -Body (@{ url = $url } | ConvertTo-Json) -TimeoutSec 40 | Out-Null; $r = 'page : ' + (Invoke-RestMethod -NoProxy "$b/title").value } catch { $r = 'erreur : ' + "$($_.ErrorDetails.Message)".Substring(0, [Math]::Min(160, "$($_.ErrorDetails.Message)".Length)) }
    if ($Fenetre) { $script:titresFirefox = [F]::Titres(); return @{ base = $b; pilote = $g; texte = $r } }
    Invoke-RestMethod -NoProxy -Method DELETE $b | Out-Null; return $r
  } catch { return "pilote : $_" } finally { if (-not $Fenetre) { Stop-Process -Id $g.Id -Force -ErrorAction SilentlyContinue; Get-Process firefox -ErrorAction SilentlyContinue | Stop-Process -Force } }
}
function NavigateursFermes($quand) {
  Ok "$quand : Chrome n'ouvre rien" (-not (Contenu $chrome $essai).Contains($marque))
  Ok "$quand : Edge n'ouvre rien" (-not (Contenu $edge $essai).Contains($marque))
}
function Regles { @(Get-NetFirewallRule -DisplayName FiltreWeb -ErrorAction SilentlyContinue).Count }
function Politique($cle) { (Get-ItemProperty "HKLM:\SOFTWARE\Policies\$cle" -ErrorAction SilentlyContinue).ProxySettings }
function Signaux { @((Api GET etat).alerte.historique.genre) }


$env:FILTRE_TRACE = "$env:TEMP\trace.txt"
$p = Start-Process $Exe "installer $jeton" -PassThru -Wait
$r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @(); sites = @('example.com') }; $script:session = $r.session; $null = Api POST activer; Start-Sleep 3
Get-CimInstance Win32_Process -Filter "Name='FiltreWeb.exe'" | ForEach-Object { Dire "$($_.ProcessId) session $($_.SessionId) $($_.CommandLine)" }
Get-CimInstance Win32_Process -Filter "Name='FiltreWeb.exe'" | Where-Object CommandLine -like '*icone*' | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }; Start-Sleep 1
$ic = Start-Process $prog icone -PassThru -RedirectStandardError "$env:TEMP\err.txt"; Start-Sleep 4
$opt = @('--no-first-run', '--no-default-browser-check', '--disable-sync', '--window-size=900,650')
for ($i = 0; $i -lt 16; $i++) {
  $u = @('http://example.net/', 'https://fr.wikipedia.org/', 'http://example.edu/', 'https://www.mozilla.org/')[$i % 4]; $n = @($chrome, $edge)[[int]($i -ge 8)]
  Start-Process $n ($opt + "--user-data-dir=$env:TEMP\b$i" + $u); $t = Get-Date
  $vu = Attendre 20 { [F]::FindWindow('FiltreWebSite', [NullString]::Value) -ne [IntPtr]::Zero }
  Ok "$i $u" $vu "$([int]((Get-Date) - $t).TotalMilliseconds) ms, icône vivante : $(-not $ic.HasExited)"
  if (-not $vu) { Dire ([F]::Titres() -join ' | ') }
  Get-Process chrome, msedge -ErrorAction SilentlyContinue | Stop-Process -Force; Start-Sleep 1
  $f = [F]::FindWindow('FiltreWebSite', [NullString]::Value); if ($f -ne [IntPtr]::Zero) { $null = [F]::PostMessage($f, 0x10, [IntPtr]::Zero, [IntPtr]::Zero) }; Start-Sleep 2
}
Etape 'Trace'; Get-Content "$env:TEMP\trace.txt" -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_ }
Etape 'Erreurs'; Get-Content "$env:TEMP\err.txt" -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_ }
