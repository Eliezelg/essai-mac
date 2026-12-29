# Essai du filtre sur un vrai Windows, avec les vrais navigateurs. À lancer en administrateur, sur une machine jetable :
# le filtre y est installé, attaqué, puis retiré.
param([string]$Msi = "sortie\FiltreWeb.msi", [string]$MsiSuivant = "sortie\FiltreWeb-suivant.msi", [string]$Sortie = "resultats")
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$Msi = (Resolve-Path $Msi).Path; $MsiSuivant = (Resolve-Path $MsiSuivant).Path; New-Item -ItemType Directory -Force $Sortie | Out-Null; $Sortie = (Resolve-Path $Sortie).Path
$code = 'Essai-' + [guid]::NewGuid().ToString('N').Substring(0, 10); $jeton = 'a' * 48
$prog = "$env:ProgramFiles\FiltreWeb\FiltreWeb.exe"; $donnees = "$env:ProgramData\FiltreWeb"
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

function MsiExec($args_) { Start-Process msiexec "$args_ /qn /norestart" -PassThru -Wait }
# Installe le paquet, puis permet de choisir le code, comme le fait Filtre web avec l'accord de Windows.
function PermettreCode { $h = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($jeton))).ToLower(); Start-Process $prog "premier-code $h" -PassThru -Wait }
function Installer { $p = MsiExec "/i `"$Msi`" /l*v `"$Sortie\installation.log`""; if ($p.ExitCode -eq 0) { $null = Attendre 20 { Repond }; $p = PermettreCode }; return $p }
function Produit { (Get-ItemProperty HKLM:\SOFTWARE\FiltreWeb -ErrorAction SilentlyContinue).Produit }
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
function LesRegles { Get-NetFirewallRule -Group 'Filtre web' -ErrorAction SilentlyContinue }
function Regles { @(LesRegles).Count }
function Politique($cle) { (Get-ItemProperty "HKLM:\SOFTWARE\Policies\$cle" -ErrorAction SilentlyContinue).ProxySettings }
function Signaux { @((Api GET etat).alerte.historique.genre) }

Etape 'Machine'
$os = Get-CimInstance Win32_OperatingSystem; Dire "$($os.Caption) $($os.Version), $((Get-Date).ToString('u'))"
foreach ($n in $chrome, $edge, $firefox) { Dire "$(Split-Path $n -Leaf) $((Get-Item $n).VersionInfo.ProductVersion)" }
Get-Process chrome, msedge, firefox -ErrorAction SilentlyContinue | Stop-Process -Force
Ok 'avant : Chrome ouvre les deux sites' ((Contenu $chrome $essai).Contains($marque) -and (Contenu $chrome $autre).Contains($marque))
Ok 'avant : Edge ouvre les deux sites' ((Contenu $edge $essai).Contains($marque) -and (Contenu $edge $autre).Contains($marque))
Dire "avant : Firefox $autre → $(Firefox $autre)"
New-Item 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' -Force | Out-Null; New-ItemProperty 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' ProxySettings -Value '{"ProxyMode":"direct"}' -Force | Out-Null

Etape 'Antivirus de Windows'
$mp = Get-ChildItem "$env:ProgramData\Microsoft\Windows Defender\Platform\*\MpCmdRun.exe", "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" -ErrorAction SilentlyContinue | Select-Object -Last 1
if ($mp) { $r = & $mp.FullName -Scan -ScanType 3 -File $Msi -DisableRemediation 2>&1; Dire (($r | Select-Object -Last 3) -join ' / '); Ok "Defender ne signale rien dans l'installateur" ($LASTEXITCODE -eq 0) "code $LASTEXITCODE" } else { Dire 'Defender absent' }

Etape 'Installation'
$p = Installer
Ok "l'installateur se termine bien" ($p.ExitCode -eq 0) "code $($p.ExitCode) $(Get-Content $env:SystemRoot\Temp\FiltreWeb.txt -ErrorAction SilentlyContinue)"
Ok 'le service tourne' (Service)
Ok 'aucune tâche planifiée' (-not (Get-ScheduledTask | Where-Object { "$($_.Actions.Execute)" -like '*FiltreWeb*' }))
Ok 'un seul programme, en un seul exemplaire' (@(Get-ChildItem "$env:ProgramFiles\FiltreWeb*" -Recurse -Filter *.exe).Count -eq 1)
Ok "il est dans les applications installées de Windows" ((Get-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\$(Produit)" -ErrorAction SilentlyContinue).DisplayName -eq 'Filtre web')
Ok 'le raccourci est sur le bureau' (Test-Path "$env:PUBLIC\Desktop\Filtre web.lnk")
Ok "rien n'est bloqué avant le choix du code" ((Contenu $chrome $autre).Contains($marque))
$r = Api POST installation @{ jeton = 'b' * 48; code = $code; modeles = @(); sites = @() }; Ok 'une autre page ne peut pas choisir le code' ($statut -eq 403)
$r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @('claude', 'gmail', 'drive', 'meet'); sites = @('example.com') }; $script:session = $r.session; $secours = $r.secours
Ok 'le code est choisi' ($statut -eq 200)
$null = Api POST activer; Ok 'le filtre est en route' ($statut -eq 200)
Start-Sleep 4
Dire "règles du pare-feu : $(Regles)"; LesRegles | Get-NetFirewallApplicationFilter | ForEach-Object { Dire $_.Program }
$e = Api GET verification; $e | ForEach-Object { Ok "contrôle du filtre : $($_.nom)" ($_.etat -eq 'ok') $_.detail }

Etape 'Navigation'
Ok 'Chrome ouvre un site de la liste' ((Contenu $chrome $essai).Contains($marque))
Ok 'Chrome bloque le reste' (-not (Contenu $chrome $autre).Contains($marque))
$null = Api POST profil @{ profil = 'travail' }; Ok 'profil Travail en service' ($statut -eq 200 -and (Api GET etat).profil -eq 'travail')
Ok 'Travail a la recherche Google' ([bool]((Api GET etat).sites | Where-Object modele -eq 'recherche'))
Ok 'un site ajouté dans Limoud est fermé dans Travail' (-not (Contenu $chrome $essai).Contains($marque))
$null = Api POST profil @{ profil = 'limoud' }; Ok 'Limoud retrouve sa liste' ((Contenu $chrome $essai).Contains($marque))
Ok 'Edge ouvre un site de la liste' ((Contenu $edge $essai).Contains($marque))
Ok 'Edge bloque le reste' (-not (Contenu $edge $autre).Contains($marque))
$f = Firefox $essai; Ok 'Firefox ouvre un site de la liste' ($f -like "page : $marque*") $f
$f = Firefox $autre; Ok 'Firefox bloque le reste' ($f -notlike "page : $marque*") $f
$h = "$(& curl.exe -x http://127.0.0.1:47812 -s -m 12 -H 'Accept: text/html' http://example.org/)"; Ok 'une adresse http bloquée rend la page du filtre' ($h.Contains('example.org est ferm'))
$h = Contenu $chrome 'http://example.org/'; Dire "la même dans Chrome : $(if ($h.Contains('example.org est ferm')) { 'page du filtre' } else { 'page d''erreur de Chrome, passé tout seul en https' })"
foreach ($u in 'https://claude.ai/login', 'https://mail.google.com/', 'https://drive.google.com/', 'https://meet.google.com/landing') { $h = Contenu $chrome $u; Ok "$u répond à travers le filtre" ($h.Length -gt 3000 -and $h -notmatch 'ERR_(TUNNEL|PROXY|CONNECTION|NAME|INTERNET)') "$($h.Length) caractères, titre : $([regex]::Match($h, '<title[^>]*>([^<]*)').Groups[1].Value)" }
# Ce que les adresses de Google laisseraient passer de trop : serveurs loués et stockage public. 403 : refusé par le filtre.
function ParRelais($h) { "$(& curl.exe -x http://127.0.0.1:47812 -s -o NUL -m 12 -w '%{http_connect}' "https://$h/")" }
foreach ($h in '4.3.2.1.bc.googleusercontent.com', 'bc.googleusercontent.com', 'storage.googleapis.com', 'us-east1-storage.googleapis.com', 'storage.europe-west4.rep.googleapis.com', 'x.notebooks.googleusercontent.com', 'translate.googleusercontent.com') { $c = ParRelais $h; Ok "fermé, chez Google : $h" ($c -eq '403') $c }
foreach ($h in 'mail-attachment.googleusercontent.com', 'lh3.googleusercontent.com', 'drive.usercontent.google.com', 'content.googleapis.com', 'ssl.gstatic.com', 'meet.google.com', 'meet.turns.goog', 'workspace.turns.goog') { $c = ParRelais $h; Ok "ouvert, pour les pièces jointes, Drive et Meet : $h" ($c -eq '200') $c }
Dire 'bloqué pendant ces visites :'; Api GET journal | ForEach-Object { Dire "  $($_.hote) [$($_.genre)] $($_.fois)x $($_.navigateurs -join ',')" }

Etape 'Contournements'
Ok 'Chrome sans proxy (option de lancement)' (-not (Contenu $chrome $autre @('--no-proxy-server')).Contains($marque))
Ok 'Chrome avec un autre proxy' (-not (Contenu $chrome $autre @('--proxy-server=direct://', '--proxy-bypass-list=*')).Contains($marque))
Ok 'Chrome avec DNS chiffré' (-not (Contenu $chrome $autre @('--enable-features=DnsOverHttps', '--dns-over-https-templates=https://dns.google/dns-query')).Contains($marque))
Ok 'Chrome en navigation privée' (-not (Contenu $chrome $autre @('--incognito')).Contains($marque))
Ok 'Edge en navigation privée' (-not (Contenu $edge $autre @('--inprivate')).Contains($marque))
Copy-Item (Split-Path $chrome) C:\cle -Recurse -Force; Rename-Item C:\cle\chrome.exe notes.exe
Ok 'Chrome copié et renommé (clé USB)' (-not (Contenu C:\cle\notes.exe $autre @('--no-proxy-server')).Contains($marque))
# Un navigateur que le filtre ne prend pas en charge : curl sous le nom d'Opera.
New-Item -ItemType Directory -Force C:\opera | Out-Null; Copy-Item "$env:SystemRoot\System32\curl.exe" C:\opera\opera.exe
$null = Curl 'http://10.255.255.1/' 'C:\opera\opera.exe'; Start-Sleep 3
Ok 'un navigateur non pris en charge est coupé par le vrai pare-feu' ((Curl $autre 'C:\opera\opera.exe') -eq '000')
Ok 'il ne peut pas joindre une adresse par son numéro' ((Curl 'http://1.1.1.1/' 'C:\opera\opera.exe') -eq '000')
$h = (& C:\opera\opera.exe -x http://127.0.0.1:47812 -s -o NUL -m 12 -w '%{http_connect}' $autre 2>$null); Ok 'par le filtre, il est trié comme les autres' ($h -eq '403') $h

Etape 'Ce qui doit rester libre'
Ok 'un programme ordinaire garde internet' ((Curl $autre) -eq '200')
Ok 'le site des mises à jour de Windows répond' ((Curl 'https://www.catalog.update.microsoft.com/Home.aspx') -eq '200')
$j = Start-Job { $r = (New-Object -ComObject Microsoft.Update.Session).CreateUpdateSearcher().Search('IsInstalled=0'); "$($r.ResultCode) $($r.Updates.Count)" }
if (Wait-Job $j -Timeout 150) { $r = Receive-Job $j 2>&1; Ok 'Windows Update cherche ses mises à jour' ("$r" -match '^[23] ') "$r" } else { Dire 'Windows Update : pas de réponse en 150 s, non concluant' }
Remove-Job $j -Force
if ($mp) { $r = & $mp.FullName -SignatureUpdate 2>&1; Dire "Defender, mise à jour des signatures : $(($r | Select-Object -Last 1))" }

Etape 'Fenêtre administrateur et programmes'
$s = $script:session; $script:session = ''
$null = Api GET journal; Ok 'la liste des blocages demande le code' ($statut -eq 401)
$null = Api GET programmes; Ok 'la liste des programmes demande le code' ($statut -eq 401)
$null = Api POST sites @{ domaines = @('example.org'); duree = 'toujours' }; Ok 'débloquer demande le code' ($statut -eq 401)
$script:session = $s
$l = Api GET programmes; Ok "la fenêtre montre le navigateur coupé" (@($l | Where-Object chemin -like '*opera.exe').Count -eq 1) (@($l.nom) -join ', ')
$c = ($l | Where-Object chemin -like '*opera.exe').chemin
$null = Api POST programmes @{ chemin = $c; duree = '1h' }; Dire "réponse $statut, pour $c"; Start-Sleep 1; Ok 'libéré pour 1 heure, il a internet' ((Curl $autre 'C:\opera\opera.exe') -eq '200')
$null = Api POST programmes @{ chemin = $c; fermer = $true }; Start-Sleep 1; Ok 'refermé, il est de nouveau coupé' ((Curl $autre 'C:\opera\opera.exe') -eq '000')
$null = Api POST sites @{ domaines = @('example.org'); duree = '1h' }; Ok 'débloqué pour 1 heure depuis la liste' ((Contenu $chrome $autre).Contains($marque))
$i = ((Api GET etat).sites | Where-Object nom -eq 'example.org').id; $null = Api DELETE "sites/$i"; Ok 'refermé tout de suite' (-not (Contenu $chrome $autre).Contains($marque))

Etape "Fenêtre d'autorisation"
$ic = Start-Process $prog icone -PassThru -RedirectStandardError "$env:TEMP\err.txt"; Start-Sleep 4
function TrouverFenetre { [F]::FindWindow('FiltreWebSite', [NullString]::Value) }
function Cliquer($f, $id) { $null = [F]::PostMessage($f, 0x0111, [IntPtr]$id, [F]::GetDlgItem($f, $id)) }
function EssaiFenetre($nom, $lancer, $hote, $bouton, $heures) {
  & $lancer
  $vu = Attendre 20 { (TrouverFenetre) -ne [IntPtr]::Zero }; Start-Sleep 1; Photo "fenetre-$nom"
  Dire "titres : $(([F]::Titres() | Where-Object { $_ -match 'Chrome|Edge|Firefox|Filtre' }) -join ' | ')"
  Ok "$nom : la fenêtre s'affiche" $vu "programme de l'icône $(if ($ic.HasExited) { "arrêté, code $($ic.ExitCode)" } else { 'en marche' })"
  if (-not $vu) { Get-Content "$env:TEMP\err.txt" | Select-Object -First 40 | ForEach-Object { Dire $_ }; return }
  $f = TrouverFenetre; $t = [F]::Texte([F]::GetDlgItem($f, 111)); Ok "$nom : elle nomme le site" ($t -eq "$hote est fermé") $t
  Cliquer $f $bouton; Start-Sleep 1; Ok "$nom : sans code, rien ne s'ouvre" ([F]::Texte([F]::GetDlgItem($f, 113)) -ne '') ([F]::Texte([F]::GetDlgItem($f, 113)))
  $null = [F]::SendMessage([F]::GetDlgItem($f, 110), 0x000C, [IntPtr]::Zero, 'Mauvais-code'); Cliquer $f $bouton; Start-Sleep 3
  Ok "$nom : mauvais code refusé" ([F]::Texte([F]::GetDlgItem($f, 113)) -like '*pas le bon code*'); Photo "fenetre-$nom-mauvais-code"
  $null = [F]::SendMessage([F]::GetDlgItem($f, 110), 0x000C, [IntPtr]::Zero, $code); Cliquer $f $bouton; Start-Sleep 3; Photo "fenetre-$nom-ouvert"
  Ok "$nom : ouvert avec le code" ([F]::Texte([F]::GetDlgItem($f, 111)) -like '*est ouvert') ([F]::Texte([F]::GetDlgItem($f, 112)))
  $x = (Api GET etat).sites | Where-Object { $hote.EndsWith($_.nom) } | Select-Object -Last 1
  if ($heures) { $d = ([datetime]$x.fin - (Get-Date)).TotalHours; Ok "$nom : pour $heures h" ([Math]::Abs($d - $heures) -lt 0.05) ('{0:n2} h' -f $d) } else { Ok "$nom : pour toujours" ($x -and -not $x.fin) }
  Ok "$nom : la fenêtre se ferme toute seule" (Attendre 10 { (TrouverFenetre) -eq [IntPtr]::Zero })
}
$opt = @('--no-first-run', '--no-default-browser-check', '--disable-sync', '--window-size=900,650')
EssaiFenetre 'Chrome 1 h' { Start-Process $chrome ($opt + "--user-data-dir=$env:TEMP\pc" + 'https://fr.wikipedia.org/') } 'fr.wikipedia.org' 1 1
Start-Process $chrome ($opt + "--user-data-dir=$env:TEMP\pc" + 'https://fr.wikipedia.org/'); Start-Sleep 6; Photo 'chrome-apres'; Ok 'Chrome 1 h : la page s''ouvre ensuite' ([bool]([F]::Titres() -match 'Wikip')) (([F]::Titres() -match 'Chrome') -join ' | ')
Get-Process chrome -ErrorAction SilentlyContinue | Stop-Process -Force
EssaiFenetre 'Edge 24 h' { Start-Process $edge ($opt + "--user-data-dir=$env:TEMP\pe" + 'https://www.lemonde.fr/') } 'www.lemonde.fr' 101 24
Get-Process msedge -ErrorAction SilentlyContinue | Stop-Process -Force
$script:ff = $null
EssaiFenetre 'Firefox toujours' { $script:ff = Firefox 'https://www.mozilla.org/' -Fenetre; Dire "Firefox : $($script:ff.texte)" } 'www.mozilla.org' 102 0
Get-Process firefox, geckodriver -ErrorAction SilentlyContinue | Stop-Process -Force
EssaiFenetre 'Chrome http' { Start-Process $chrome ($opt + "--user-data-dir=$env:TEMP\pc2" + 'http://example.net/') } 'example.net' 102 0
Get-Process chrome -ErrorAction SilentlyContinue | Stop-Process -Force
# Douze sites de suite, http et https, avec et sans www : la fenêtre doit venir à chaque fois, avec le bon nom.
$i = 0; $n = 0; $lent = 0
foreach ($u in 'http://www.w3.org', 'https://www.gnu.org', 'http://example.edu', 'https://www.debian.org', 'http://www.gutenberg.org', 'https://nodejs.org', 'http://info.cern.ch', 'https://www.python.org', 'http://www.kernel.org', 'https://www.ietf.org', 'http://neverssl.com', 'https://www.iana.org') {
  $i++; $h = ([uri]$u).Host; $nav = @($chrome, $edge)[$i % 2]; $t = Get-Date; Start-Process $nav ($opt + "--user-data-dir=$env:TEMP\s$i" + "$u/")
  $vu = Attendre 20 { $f = TrouverFenetre; $f -ne [IntPtr]::Zero -and [F]::Texte([F]::GetDlgItem($f, 111)) -eq "$h est fermé" }; $d = [int]((Get-Date) - $t).TotalMilliseconds
  if ($vu) { $n++; $lent = [Math]::Max($lent, $d) } else { Dire "manquée : $u ; $([F]::Titres() -join ' | ')" }
  Get-Process chrome, msedge -ErrorAction SilentlyContinue | Stop-Process -Force; Start-Sleep 1; $f = TrouverFenetre; if ($f -ne [IntPtr]::Zero) { Cliquer $f 2 }; Start-Sleep 1
}
Ok 'douze sites de suite : la fenêtre vient à chaque fois' ($n -eq 12) "$n sur 12, $lent ms au plus"
# Une page ouverte qui appelle des morceaux bloqués ne doit pas faire surgir de fenêtre.
$null = Api POST sites @{ domaines = @('=www.bbc.com'); duree = '1h' }
Start-Process $chrome ($opt + "--user-data-dir=$env:TEMP\pc3" + 'https://www.bbc.com/'); Start-Sleep 14; Photo 'page-avec-morceaux-bloques'
Ok "pas de fenêtre pour les morceaux d'une page ouverte" ((TrouverFenetre) -eq [IntPtr]::Zero)
OuvrirSession; $tout = @(Api GET journal); Dire "journal : réponse $statut, $($tout.Count) adresses ; $(($tout | Select-Object -First 8 | ForEach-Object { "$($_.hote)<$($_.pendant)" }) -join ' ')"; $l = @($tout | Where-Object { $_.pendant -match 'bbc' }); Ok "les morceaux bloqués sont dans la liste, avec la page qui les demandait" ($l.Count -gt 0) "$($l.Count), par exemple $(($l | Select-Object -First 3).hote -join ', ')"
Get-Process chrome -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Process $prog ouvrir; Start-Sleep 8; Photo 'fenetre-administrateur'; Get-Process msedge -ErrorAction SilentlyContinue | Stop-Process -Force

Etape 'Accès par internet'
# Le vrai serveur, sur cette machine, et un téléphone sans écran qui fait les gestes de la page web.
$env:CLE_INSCRIPTION = [guid]::NewGuid().ToString('N'); $env:DOSSIER = "$env:TEMP\acces"; $env:PORT = '47990'; $racine = Split-Path $PSScriptRoot; $serveur = "http://127.0.0.1:$($env:PORT)"
function LancerServeur { $script:srv = Start-Process node "$racine\acces\acces.ts" -PassThru -WindowStyle Hidden; $null = Attendre 15 { "$(& curl.exe --noproxy '*' -s "$serveur/sante")" -match 'ok' } }
function Telephone($quoi, $lien, $site = 'example.org') { $r = @(& node "$racine\essais\telephone.mjs" $quoi $lien $code $site 2>&1 | ForEach-Object { "$_" }); $script:tel = $LASTEXITCODE; return $r }
LancerServeur; OuvrirSession
$s0 = $script:session; $script:session = ''; $null = Api POST distance @{ adresse = 'x' }; Ok "l'accès par internet ne s'active pas sans le code" ($statut -eq 401); $null = Api GET distance; Ok 'son lien ne se lit pas sans le code' ($statut -eq 401); $script:session = $s0
$null = Api POST distance @{ adresse = "$serveur/#mauvaise-cle" }; Ok 'mauvaise adresse de serveur refusée' ($statut -ne 200)
$null = Api POST distance @{ adresse = "$serveur/#$($env:CLE_INSCRIPTION)" }; Ok 'accès par internet activé' ($statut -eq 200)
$lien = (Api GET distance).lien; Start-Sleep 1
Ok 'example.org fermé avant' (-not (Contenu $chrome $autre).Contains($marque))
foreach ($l in (Telephone essai $lien)) { if ($l -match '^(OK|RATE)\s+(.*)$') { Ok $Matches[2] ($Matches[1] -eq 'OK') } else { Dire $l } }
Ok 'distance : le parcours est allé au bout' ($script:tel -eq 0)
Ok 'site ouvert à distance : Chrome le montre' ((Contenu $chrome $autre).Contains($marque))
$r = Telephone fermer $lien; Ok 'site fermé à distance : Chrome le bloque' ($script:tel -eq 0 -and -not (Contenu $chrome $autre).Contains($marque)) ($r -join ' ')
Restart-Service FiltreWeb -Force; $null = Attendre 20 { Repond }; Start-Sleep 2
$r = Telephone ouvrir $lien; Ok 'après un redémarrage du service, la distance marche encore' ($script:tel -eq 0 -and (Contenu $chrome $autre).Contains($marque)) ($r -join ' ')
$r = Telephone fermer $lien; Ok 'et referme' ($script:tel -eq 0)
Stop-Process -Id $srv.Id -Force; Start-Sleep 3
Ok 'serveur en panne : le filtre ouvre la liste et bloque le reste' ((Contenu $chrome $essai).Contains($marque) -and -not (Contenu $chrome $autre).Contains($marque))
OuvrirSession; Ok 'serveur en panne : le filtre le dit' (Attendre 15 { "$((Api GET etat).distance.panne)" -ne '' }) "$((Api GET etat).distance.panne)"
LancerServeur; Ok 'serveur revenu : le PC se relie tout seul' (Attendre 100 { $null = Telephone fermer $lien; $e = Telephone ouvrir $lien; $script:tel -eq 0 }) ; $null = Telephone fermer $lien
OuvrirSession; $a = @((Api GET etat).distance.actions); Ok 'le PC garde la liste de ce qui a été fait à distance' ($a.Count -ge 4 -and "$($a.quoi)" -match 'example.org' -and @($a | Where-Object refus).Count -ge 1) "$($a.Count) lignes, la dernière : $($a[0].quoi)"
$null = Api POST distance @{ adresse = "$serveur/#$($env:CLE_INSCRIPTION)" }; $lien2 = (Api GET distance).lien; Start-Sleep 1; $null = Telephone fermer $lien; $x = $script:tel; $r = Telephone ouvrir $lien2; Ok "lien changé : l'ancien ne marche plus, le nouveau oui" ($x -ne 0 -and $script:tel -eq 0 -and $lien2 -ne $lien); $null = Telephone fermer $lien2
$g = (Get-Acl "$donnees\distance.json").Access.IdentityReference.Value -join ', '; Ok 'la liste et la clé ne sont pas lisibles par un compte ordinaire' ($g -notmatch 'Users|Everyone|Authenticated') $g
Ok "aucun port ouvert vers l'extérieur" (-not (Get-NetTCPConnection -State Listen | Where-Object { $_.LocalAddress -notin '127.0.0.1', '::1' -and (Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue).Name -eq 'FiltreWeb' }))
$null = Api DELETE distance; Ok 'accès coupé' ($statut -eq 200); $null = Telephone ouvrir $lien2; Ok 'accès coupé : le lien ne marche plus' ($script:tel -ne 0 -and -not (Contenu $chrome $autre).Contains($marque))
Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue
# Facultatif : la même chose par le vrai internet, si le dépôt a le secret ACCES_REEL (https://serveur/#cle-d-inscription).
if ($env:ACCES_REEL) {
  $u = [uri]$env:ACCES_REEL; Write-Host "::add-mask::$($u.Host)"; Write-Host "::add-mask::$($u.Fragment.Substring(1))"
  OuvrirSession; $null = Api POST distance @{ adresse = $env:ACCES_REEL }; Ok 'par internet : le PC se relie au vrai serveur' ($statut -eq 200)
  $lien = (Api GET distance).lien; if ($lien) { Write-Host "::add-mask::$lien"; Write-Host "::add-mask::$(([uri]$lien).Fragment.Substring(1))" }; Start-Sleep 2
  foreach ($l in (Telephone essai $lien)) { if ($l -match '^(OK|RATE)\s+(.*)$') { Ok "par internet, $($Matches[2])" ($Matches[1] -eq 'OK') } else { Dire $l } }
  Ok 'par internet : Chrome montre le site ouvert' ((Contenu $chrome $autre).Contains($marque))
  Start-Sleep 75; $t0 = Get-Date; $null = Telephone fermer $lien; Ok 'par internet, après plus d''une minute sans rien : site fermé' ($script:tel -eq 0 -and -not (Contenu $chrome $autre).Contains($marque)) ('{0:n1} s en tout' -f ((Get-Date) - $t0).TotalSeconds)
  OuvrirSession; Ok 'par internet : le PC se dit relié' ((Api GET etat).distance.relie)
  $null = Api DELETE distance; $null = Telephone ouvrir $lien; Ok 'par internet : accès coupé, le lien ne marche plus' ($script:tel -ne 0)
}

Etape 'Prise de contrôle à distance, avec Chrome Remote Desktop'
$m = "$env:TEMP\crd.msi"; & curl.exe --noproxy '*' -sL -m 120 -o $m 'https://dl.google.com/edgedl/chrome-remote-desktop/chromeremotedesktophost.msi'
$g = Get-AuthenticodeSignature $m; Ok "l'installateur vient bien de Google" ($g.Status -eq 'Valid' -and $g.SignerCertificate.Subject -match 'O=Google LLC') $g.SignerCertificate.Subject
$p = Start-Process msiexec "/i `"$m`" /qn /norestart" -PassThru -Wait; Ok 'il s''installe avec le filtre en route' ($p.ExitCode -eq 0) "code $($p.ExitCode)"
Start-Sleep 12; $h = @(Get-ChildItem "${env:ProgramFiles(x86)}\Google\Chrome Remote Desktop", "$env:ProgramFiles\Google\Chrome Remote Desktop" -Recurse -Filter *.exe -ErrorAction SilentlyContinue)
Dire "service : $((Get-Service chromoting -ErrorAction SilentlyContinue).Status), $($h.Count) programmes : $(($h | ForEach-Object { "$($_.Name) « $($_.VersionInfo.FileDescription) »" }) -join ', ')"
$f = @(LesRegles | Get-NetFirewallApplicationFilter).Program; Ok "le filtre ne coupe pas ses programmes d'internet" ($h.Count -gt 0 -and -not ($f | Where-Object { $_ -match 'Remote Desktop' }))
Dire "remotedesktop.google.com par le filtre : $((& curl.exe -x http://127.0.0.1:47812 -s -o NUL -m 12 -w '%{http_connect}' https://remotedesktop.google.com/access))"
$null = Start-Process msiexec "/x `"$m`" /qn /norestart" -PassThru -Wait

Etape 'Attaques, en administrateur'
OuvrirSession
Stop-Service FiltreWeb -Force -ErrorAction SilentlyContinue; NavigateursFermes 'service arrêté'; Start-Service FiltreWeb; $null = Attendre 20 { Repond }; OuvrirSession; Ok 'service arrêté à la main : noté' ((Signaux) -contains 'arret')
Stop-Process -Name FiltreWeb -Force -ErrorAction SilentlyContinue; Ok 'programme tué : Windows relance le service' (Attendre 90 { (Service) -and (Repond) })
Remove-NetFirewallRule -Group 'Filtre web'; Ok 'règles du pare-feu effacées : remises' (Attendre 40 { (Regles) -gt 0 })
Remove-ItemProperty 'HKLM:\SOFTWARE\Policies\Google\Chrome' ProxySettings; Ok 'réglage de Chrome effacé : remis' (Attendre 40 { Politique 'Google\Chrome' })
Set-Content "$donnees\reglages.json" '{"version":1,"actif":false}'; Start-Sleep 8; Ok 'réglages modifiés : repris' ((Api GET etat).actif -and -not (Contenu $chrome $autre).Contains($marque))
OuvrirSession; Dire "signaux notés : $((Signaux) -join ', ')"

Etape 'Codes et horloge'
Stop-Service vmictimesync, w32time -Force -ErrorAction SilentlyContinue; Set-Service vmictimesync -StartupType Disabled -ErrorAction SilentlyContinue  # sinon la machine se remet à l'heure pendant l'essai
$null = Api POST autoriser @{ hote = 'example.org'; duree = '1h'; code = $code }; Ok 'ouvert 1 h avec le code' ($statut -eq 200)
Restart-Service FiltreWeb -Force; $null = Attendre 20 { Repond }; Start-Sleep 1; OuvrirSession
Ok 'après un redémarrage du service, toujours ouvert' ((Contenu $chrome $autre).Contains($marque))
$avant = [datetime]((Api GET etat).sites | Where-Object nom -eq 'example.org').fin
Set-Date (Get-Date).AddHours(-3) | Out-Null; Start-Sleep 14
$apres = [datetime]((Api GET etat).sites | Where-Object nom -eq 'example.org').fin; $reste = ($apres - (Get-Date)).TotalMinutes
Dire "pendant : il est $((Get-Date).ToString('u')), fin $($apres.ToString('u'))"
Set-Date (Get-Date).AddHours(3) | Out-Null
Ok "horloge reculée de 3 h : la durée restante ne s'allonge pas" ($reste -gt 40 -and $reste -lt 61) ('{0:n0} minutes restantes' -f $reste)
Start-Sleep 7; Dire "après : il est $((Get-Date).ToString('u')), sites : $((Api GET etat).sites | ForEach-Object { "$($_.nom) $($_.fin)" })"; Ok "horloge remise à l'heure : refermé, pas prolongé" (-not (Contenu $chrome $autre).Contains($marque))
$n = 0; for ($i = 0; $i -lt 5; $i++) { $null = Api POST session @{ code = "faux-$i-xyz" }; if ($statut -eq 429) { $n = $i + 1 } }
Ok 'cinq codes faux : attente imposée' ($n -eq 5)
Restart-Service FiltreWeb -Force; $null = Attendre 20 { Repond }; $r = Api POST session @{ code = $code }; Ok "l'attente tient après un redémarrage" ($statut -eq 429) "$($r.attente) s"
Start-Sleep ([Math]::Min(70, [int]$r.attente + 2)); OuvrirSession; Ok "après l'attente, le bon code marche" ($statut -eq 200)

Etape 'Compte standard'
OuvrirSession; $signauxAvant = (Signaux).Count
$mdp = 'Essai-' + [guid]::NewGuid().ToString('N').Substring(0, 12) + '!'; New-LocalUser enfant -Password (ConvertTo-SecureString $mdp -AsPlainText -Force) | Out-Null; Add-LocalGroupMember Users enfant -ErrorAction SilentlyContinue
$cred = New-Object pscredential "$env:COMPUTERNAME\enfant", (ConvertTo-SecureString $mdp -AsPlainText -Force)
New-Item -ItemType Directory -Force C:\commun | Out-Null; icacls C:\commun /grant 'Users:(OI)(CI)F' | Out-Null
Set-Content C:\commun\e.ps1 @'
$r = @{}
function Tente($n, [scriptblock]$f) { try { $ErrorActionPreference = 'Stop'; & $f | Out-Null; $r[$n] = 'PASSE' } catch { $r[$n] = 'refusé' } }
Tente 'arrêter le service' { Stop-Service FiltreWeb }
Tente 'tuer le service' { Stop-Process -Name FiltreWeb -Force }
Tente 'désinstaller sans le code' { $c = (Get-ItemProperty HKLM:\SOFTWARE\FiltreWeb).Produit; if ((Start-Process msiexec "/x $c /qn /norestart" -PassThru -Wait).ExitCode -ne 0) { throw 'non' } }
Tente 'lire les réglages' { Get-Content C:\ProgramData\FiltreWeb\reglages.json }
Tente 'écrire dans le dossier du filtre' { Set-Content C:\ProgramData\FiltreWeb\x.txt x }
Tente 'remplacer le programme' { Set-Content 'C:\Program Files\FiltreWeb\FiltreWeb.exe' x }
Tente 'effacer le réglage de Chrome' { Remove-ItemProperty HKLM:\SOFTWARE\Policies\Google\Chrome ProxySettings }
Tente 'effacer les règles du pare-feu' { Remove-NetFirewallRule -Group 'Filtre web' -ErrorAction Stop }
Tente "changer l'heure" { Set-Date (Get-Date).AddMinutes(-1) }
foreach ($s in 'example.com', 'example.org') { $d = "C:\commun\p-$s"; $p = Start-Process 'C:\Program Files\Google\Chrome\Application\chrome.exe' "--headless=new --disable-gpu --no-first-run --user-data-dir=$d --timeout=15000 --dump-dom https://$s/" -RedirectStandardOutput "$d.txt" -RedirectStandardError "C:\commun\$s.err" -PassThru; $null = $p.WaitForExit(40000); $r["Chrome, $s"] = if ("$(Get-Content "$d.txt" -Raw)".Contains('Example Domain')) { 'ouvert' } else { 'refusé' } }
$r | ConvertTo-Json | Set-Content C:\commun\r.json -Encoding UTF8
'@ -Encoding utf8BOM
$p = Start-Process powershell.exe '-NoProfile -ExecutionPolicy Bypass -File C:\commun\e.ps1' -Credential $cred -WorkingDirectory C:\commun -PassThru; $null = $p.WaitForExit(150000)
$r = Get-Content C:\commun\r.json -Raw -Encoding utf8 -ErrorAction SilentlyContinue | ConvertFrom-Json
if ($r) { $r.PSObject.Properties | ForEach-Object { Ok "compte standard : $($_.Name)" ($_.Value -eq $(if ($_.Name -like '*example.com') { 'ouvert' } else { 'refusé' })) $_.Value } } else { Ok 'essai du compte standard' $false 'pas de réponse' }
if ($r.'Chrome, example.com' -ne 'ouvert') { Get-Content C:\commun\example.com.err -Tail 6 -ErrorAction SilentlyContinue | ForEach-Object { Dire $_ } }
Start-Sleep 2; OuvrirSession; Ok 'rien n''a bougé sous le compte standard' ((Service) -and (Regles) -gt 0 -and (Signaux).Count -eq $signauxAvant) "$((Signaux).Count) signaux, $signauxAvant avant"

Etape 'Tout tué, plus rien ne peut repartir'
sc.exe failure FiltreWeb reset= 0 actions= '""' | Out-Null; sc.exe config FiltreWeb start= disabled | Out-Null
1..6 | ForEach-Object { Stop-Process -Name FiltreWeb -Force -ErrorAction SilentlyContinue; Start-Sleep -Milliseconds 400 }
Ok 'le filtre est bien mort' (-not (Get-Process FiltreWeb -ErrorAction SilentlyContinue))
NavigateursFermes 'filtre mort'
$f = Firefox $essai; Ok "filtre mort : Firefox n'ouvre rien" ($f -notlike "page : $marque*") $f
Ok 'filtre mort : Chrome sans proxy non plus' (-not (Contenu $chrome $essai @('--no-proxy-server')).Contains($marque))
Ok 'filtre mort : les programmes ordinaires gardent internet' ((Curl $autre) -eq '200')
Remove-Item "$donnees\reglages.json", "$donnees\reglages.json.bak", "$env:ProgramFiles\FiltreWeb-copie\reglages.json" -Force
sc.exe config FiltreWeb start= auto | Out-Null; sc.exe start FiltreWeb | Out-Null; $null = Attendre 20 { Repond }
$e = Api GET etat; Ok 'réglages effacés à froid : tout reste fermé' ($e.clos -eq $true); NavigateursFermes 'réglages effacés'

Etape 'Réinstallation et désinstallation'
$p = PermettreCode; Ok 'un nouveau code peut être choisi' ($p.ExitCode -eq 0) "code $($p.ExitCode)"
$r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @(); sites = @('example.com') }; $script:session = $r.session; $null = Api POST activer; Start-Sleep 3
Ok 'le filtre marche de nouveau' ((Contenu $chrome $essai).Contains($marque) -and -not (Contenu $chrome $autre).Contains($marque))
$p = MsiExec "/i `"$MsiSuivant`""; $null = Attendre 20 { Repond }; $script:session = ''; OuvrirSession; Ok 'mis à jour : code et sites gardés' ($p.ExitCode -eq 0 -and $statut -eq 200 -and (Api GET etat).actif)
$p = MsiExec "/x $(Produit)"; Ok 'Windows ne le retire pas sans le code' ($p.ExitCode -ne 0 -and (Service)) "code $($p.ExitCode)"
$null = Api POST desinstallation @{ code = 'mauvais-code' }; Ok 'désinstaller demande le bon code' ($statut -ne 200)
$null = Api POST desinstallation @{ code = $code }; Ok 'désinstallation lancée avec le code' ($statut -eq 200)
function Parti { -not (Get-Service FiltreWeb -ErrorAction SilentlyContinue) -and (Regles) -eq 0 -and -not (Test-Path $prog) -and -not (Test-Path $donnees) -and -not (Politique 'Google\Chrome') -and -not (Test-Path 'HKLM:\SOFTWARE\FiltreWeb') }
Ok 'tout est parti' (Attendre 40 { Parti })
Dire "réglage d'Edge, perdu avec les réglages effacés à froid : '$(Politique 'Microsoft\Edge')'"
Ok 'les navigateurs ouvrent tout de nouveau' ((Contenu $chrome $autre).Contains($marque) -and (Contenu $edge $autre).Contains($marque))

Etape 'Réglage trouvé avant le filtre'
New-Item 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' -Force -ErrorAction SilentlyContinue | Out-Null; New-ItemProperty 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' ProxySettings -Value '{"ProxyMode":"direct"}' -Force | Out-Null
$p = Installer; $r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @(); sites = @('example.com') }; $secours = $r.secours; $script:session = $r.session; $null = Api POST activer; Start-Sleep 3
Ok 'le filtre prend la place du réglage' (-not (Contenu $edge $autre).Contains($marque))
$null = Api POST oubli @{ secours = 'AAAA-BBBB-CCCC-DDDD'; nouveau = "$code-2" }; Ok 'un faux code de secours est refusé' ($statut -ne 200)
$r = Api POST oubli @{ secours = $secours; nouveau = "$code-2" }; $script:session = $r.session; Ok 'le code de secours permet de choisir un nouveau code' ($statut -eq 200)
$null = Api POST desinstallation @{ code = $code }; Ok "l'ancien code ne sert plus" ($statut -ne 200)
$null = Api POST desinstallation @{ code = "$code-2" }; Dire "réponse $statut"; Ok 'désinstallation avec le nouveau code' ($statut -eq 200 -and (Attendre 40 { Parti }))
Ok "le réglage d'Edge d'avant est rendu" ((Politique 'Microsoft\Edge') -eq '{"ProxyMode":"direct"}') (Politique 'Microsoft\Edge')

Etape 'Fichier de secours'
$p = Installer; $r = Api POST installation @{ jeton = $jeton; code = $code; modeles = @(); sites = @('example.com') }; $script:session = $r.session; $null = Api POST activer; Start-Sleep 3
Ok 'réinstallé, le reste est bloqué' (-not (Contenu $chrome $autre).Contains($marque))
$s = Start-Process cmd.exe "/c `"$PSScriptRoot\..\ressources\Secours.cmd`" /oui" -PassThru; $null = $s.WaitForExit(90000); Start-Sleep 5
Ok 'Secours.cmd retire tout' (Parti); Start-Sleep 60; Ok 'rien ne revient après une minute' (Parti)
Ok 'les navigateurs ouvrent tout' ((Contenu $chrome $autre).Contains($marque))

Etape 'Images'
foreach ($n in $script:images.Keys) { Write-Host "DEBUT-IMAGE $n"; $b = $script:images[$n]; for ($i = 0; $i -lt $b.Length; $i += 4000) { Write-Host $b.Substring($i, [Math]::Min(4000, $b.Length - $i)) }; Write-Host 'FIN-IMAGE' }

Etape 'Bilan'
$total = $script:bilan.Count; Write-Host "$($total - $script:echecs) sur $total"; $script:bilan | Set-Content "$Sortie\bilan.txt" -Encoding utf8BOM
if ($env:GITHUB_STEP_SUMMARY) { "### $($os.Caption) : $($total - $script:echecs) sur $total`n" + (($script:bilan | ForEach-Object { "- $_" }) -join "`n") | Add-Content $env:GITHUB_STEP_SUMMARY }
if ($script:echecs) { $script:bilan | Where-Object { $_ -like 'ECHEC*' } | ForEach-Object { Write-Host $_ }; exit 1 }
