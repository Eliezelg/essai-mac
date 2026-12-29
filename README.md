# Filtre web pour Windows

Un filtre pour Windows 10 et 11 : seuls les sites choisis s'ouvrent dans les navigateurs. Le reste est bloqué, et peut être ouvert avec un code administrateur. Windows, ses mises à jour et les autres programmes ne passent pas par le filtre.

- **Fenêtre d'autorisation :** quand un site bloqué est à l'écran, une fenêtre propose de l'ouvrir pour 1 heure, 24 heures ou toujours, avec le code.
- **Fenêtre administrateur :** avec le code, la liste de tout ce qui a été bloqué, y compris en arrière-plan, et des navigateurs coupés d'internet.
- **Deux profils :** Limoud, et Travail qui y ajoute les outils de travail et la recherche Google. Le profil se choisit à l'installation et se change avec le code ; chacun garde sa liste de sites.
- **Accès par internet, facultatif :** depuis un téléphone, avec un lien et le code, voir ce qui est bloqué, ouvrir et fermer des sites.
- **Fermé en cas de panne :** si le filtre est arrêté, tué ou modifié, les navigateurs n'ont plus internet. Windows relance le service s'il tombe en panne.

## Comment ça marche

Un service Windows écrit en Go tient un relais local. Les navigateurs y sont envoyés par leurs réglages officiels (Chrome, Edge, Brave, Firefox), et des règles du pare-feu Windows leur interdisent de sortir autrement. Les autres navigateurs reconnus n'ont pas internet du tout.

Le relais voit le nom du site, jamais le contenu : aucun certificat n'est installé, rien n'est déchiffré. C'est pour cela que l'autorisation s'affiche dans une fenêtre du programme et non dans la page, pour une adresse https.

Le code et le code de secours ne sont gardés que sous forme d'empreinte Argon2id, sur le PC. Rien dans cette source ne permet de les retrouver ni de s'en passer.

Il s'installe par un paquet Windows ordinaire (`.msi`, `ressources/filtre.wxs`) : un programme, un service, aucune tâche planifiée. Le pare-feu se règle par son interface officielle (`INetFwPolicy2`). Pour retirer le filtre, le paquet demande que le code ait été donné ; `Secours.cmd` s'en passe.

Les serveurs que Google réserve au son et à l'image de Meet restent joignables en direct par les navigateurs, pour la qualité des appels.

## L'accès par internet

`acces/` est un petit serveur sans dépendance (Bun, ou Node 22.18 et plus). Le PC l'appelle et attend : aucun port n'est ouvert chez toi. Le téléphone et le PC s'échangent des boîtes chiffrées (HKDF-SHA256, AES-256-GCM) avec une clé tirée par le PC. Elle est dans le lien, après le signe `#`, que les navigateurs n'envoient pas. Le serveur ne peut lire ni le code, ni les sites, et ne garde sur son disque que des empreintes.

Le PC seul vérifie le code, avec la même attente après des essais ratés que sur place. Chaque entrée répond à un défi à usage unique et chaque ordre porte un numéro croissant : rien ne se rejoue. On ne peut à distance ni changer le code, ni tout ouvrir, ni retirer le filtre. Si le serveur tombe, le filtre continue.

À savoir : la page web vient du serveur. Celui qui contrôle le compte où il tourne pourrait donc servir une page piégée. Mets-le chez toi, sur un compte protégé.

Pour l'installer : `CLE_INSCRIPTION` (32 caractères au hasard), un dossier durable `/data`, puis `bun acces.ts`. Dans le filtre, Réglages, Accès par internet, colle `https://ton-serveur/#la-cle-d-inscription`.

## Limites

Un administrateur du PC peut toujours retirer un programme, celui-ci compris : `ressources/Secours.cmd` existe pour cela. L'empreinte des réglages n'a pas de clé secrète : elle arrête une retouche à la main, pas un administrateur qui la recalcule. Le vrai verrou est un compte Windows standard, avec le mot de passe administrateur chez quelqu'un d'autre. Le navigateur intégré à un programme, comme celui de l'application Claude, n'est pas filtré. Un navigateur inconnu ou modifié, une machine virtuelle, une clé USB de démarrage ou une page affichée dans un autre programme ne sont pas couverts.

## Construire et essayer

- `go test ./...`, puis `./construire.sh` (Go, `x86_64-w64-mingw32-windres` pour l'icône, `wixl` pour le paquet).
- `essais/windows.ps1` installe le filtre sur un vrai Windows jetable, l'essaie avec Chrome, Edge et Firefox, l'attaque, puis le retire. Le flux « Essai sur un vrai Windows » le lance à chaque envoi sur la branche `filtre-windows`.
- `avertisseur/` est un petit service facultatif qui prévient quelqu'un par mail quand on touche au filtre.
