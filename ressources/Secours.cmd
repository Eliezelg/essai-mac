@echo off
setlocal
title Filtre web - secours
rem Retire entierement le filtre web SANS le code, si le filtre ne repond plus ou si les deux codes sont perdus.
rem Demande les droits d'administrateur de Windows. Si une personne est prevenue par mail, elle l'est aussi ici.
rem Version 2 : remplace la copie de la premiere version.

net session >nul 2>&1
if errorlevel 1 (
  echo Ce fichier doit etre lance en tant qu'administrateur :
  echo clic droit sur Secours.cmd, puis "Executer en tant qu'administrateur".
  echo.
  pause
  exit /b 1
)

echo Ce fichier retire le filtre web : tous les sites seront de nouveau ouverts.
echo Si une personne est prevenue par mail, elle recevra un message.
echo.
if /i not "%~1"=="/oui" (
  choice /c ON /m "Retirer le filtre (O = oui, N = non)"
  if errorlevel 2 exit /b 0
)

if exist "%ProgramFiles%\FiltreWeb\FiltreWeb.exe" start "" /wait "%ProgramFiles%\FiltreWeb\FiltreWeb.exe" signaler

rem Le veilleur et le service se relancent l'un l'autre : deux passages.
for %%p in (1 2) do (
  schtasks /end /tn "Filtre web - veille" >nul 2>&1
  schtasks /delete /tn "Filtre web - veille" /f >nul 2>&1
  sc config FiltreWeb start= disabled >nul 2>&1
  sc failure FiltreWeb reset= 0 actions= "" >nul 2>&1
  taskkill /f /im FiltreWeb.exe >nul 2>&1
  sc stop FiltreWeb >nul 2>&1
  sc delete FiltreWeb >nul 2>&1
  timeout /t 3 /nobreak >nul 2>&1
)
taskkill /f /im verification.exe >nul 2>&1

netsh advfirewall firewall delete rule name="FiltreWeb" >nul 2>&1
netsh advfirewall firewall delete rule name="FiltreWebEssai" >nul 2>&1

reg delete "HKLM\SOFTWARE\Policies\Google\Chrome" /v ProxySettings /f >nul 2>&1
reg delete "HKLM\SOFTWARE\Policies\Microsoft\Edge" /v ProxySettings /f >nul 2>&1
reg delete "HKLM\SOFTWARE\Policies\BraveSoftware\Brave" /v ProxySettings /f >nul 2>&1
for %%v in (Mode HTTPProxy UseHTTPProxyForAllProtocols Locked) do reg delete "HKLM\SOFTWARE\Policies\Mozilla\Firefox\Proxy" /v %%v /f >nul 2>&1

reg delete "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run" /v FiltreWeb /f >nul 2>&1
reg delete "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\FiltreWeb" /f >nul 2>&1
reg delete "HKLM\SOFTWARE\FiltreWeb" /f >nul 2>&1
del /f /q "%PUBLIC%\Desktop\Filtre web.lnk" >nul 2>&1
del /f /q "%ProgramData%\Microsoft\Windows\Start Menu\Programs\Filtre web.lnk" >nul 2>&1
rmdir /s /q "%ProgramFiles%\FiltreWeb" >nul 2>&1
rmdir /s /q "%ProgramFiles%\FiltreWeb-copie" >nul 2>&1
rmdir /s /q "%ProgramFiles%\FiltreWeb-retrait" >nul 2>&1
rmdir /s /q "%ProgramData%\FiltreWeb" >nul 2>&1

sc query FiltreWeb >nul 2>&1
if not errorlevel 1 (
  echo Le service est encore la. Redemarre l'ordinateur, puis relance ce fichier.
) else (
  echo Le filtre est retire. Ferme puis rouvre tes navigateurs.
)
echo.
if /i not "%~1"=="/oui" pause
