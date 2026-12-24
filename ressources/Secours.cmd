@echo off
setlocal
title Filtre web - secours
rem Retire entierement le filtre web SANS le code, si le filtre ne repond plus ou si les deux codes sont perdus.
rem Demande les droits d'administrateur de Windows. Si une personne est prevenue par mail, elle l'est aussi ici.
rem Pour la version 4 (paquet .msi). Retire aussi les versions 3.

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

rem Version 4 : Windows Installer retire ce qu'il a installe.
set "desinstallations=HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall"
reg add "HKLM\SOFTWARE\FiltreWeb" /v RetraitAutorise /t REG_DWORD /d 1 /f >nul 2>&1
for /f "tokens=*" %%k in ('reg query "%desinstallations%" /s /f "Filtre web" /d /e 2^>nul ^| findstr /r /c:"\\{[0-9A-F-]*}$"') do (
  start "" /wait msiexec /x %%~nxk /qn /norestart
)

rem Versions 3, ou reste d'un retrait incomplet.
schtasks /end /tn "Filtre web - veille" >nul 2>&1
schtasks /delete /tn "Filtre web - veille" /f >nul 2>&1
sc query FiltreWeb >nul 2>&1
if not errorlevel 1 (
  sc config FiltreWeb start= disabled >nul 2>&1
  sc stop FiltreWeb >nul 2>&1
  timeout /t 5 /nobreak >nul 2>&1
  sc delete FiltreWeb >nul 2>&1
)
taskkill /f /im FiltreWeb.exe >nul 2>&1

netsh advfirewall firewall delete rule name="FiltreWeb" >nul 2>&1
netsh advfirewall firewall delete rule name="FiltreWebEssai" >nul 2>&1
powershell -NoProfile -Command "Remove-NetFirewallRule -Group 'Filtre web' -ErrorAction SilentlyContinue" >nul 2>&1

rem Seulement les reglages qui menent encore au filtre : ceux d'avant ont pu etre rendus.
for %%n in ("Google\Chrome" "Microsoft\Edge" "BraveSoftware\Brave") do (
  reg query "HKLM\SOFTWARE\Policies\%%~n" /v ProxySettings 2>nul | find "127.0.0.1:478" >nul && reg delete "HKLM\SOFTWARE\Policies\%%~n" /v ProxySettings /f >nul 2>&1
)
reg query "HKLM\SOFTWARE\Policies\Mozilla\Firefox\Proxy" /v HTTPProxy 2>nul | find "127.0.0.1:478" >nul && (
  for %%v in (Mode HTTPProxy UseHTTPProxyForAllProtocols Locked) do reg delete "HKLM\SOFTWARE\Policies\Mozilla\Firefox\Proxy" /v %%v /f >nul 2>&1
)

reg delete "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run" /v FiltreWeb /f >nul 2>&1
reg delete "%desinstallations%\FiltreWeb" /f >nul 2>&1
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
  echo Le filtre est retire. Enregistre ton travail, puis tape chrome://restart dans la
  echo barre d'adresse de Chrome, ou redemarre l'ordinateur : fermer la fenetre ne suffit pas toujours.
)
echo.
if /i not "%~1"=="/oui" pause
