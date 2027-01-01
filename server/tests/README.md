# Tests navigateur des itinéraires

Depuis la racine du dépôt, avec Node.js 22 ou plus et un navigateur compatible Chromium :

```powershell
$env:BROWSER_PATH = 'C:\chemin\vers\brave.exe'
node server/tests/itineraries-smoke.cjs
```

Sous Windows, Brave installé dans le profil local est choisi par défaut si `BROWSER_PATH` est absent. Le test démarre un serveur local et un profil navigateur temporaire avec des trajets fictifs ; il ne lit aucun compte ni secret et bloque les tuiles OpenStreetMap. Il vérifie l’onglet, les tracés, les sens, le retour depuis un trajet, le thème sombre, le mobile et l’état vide.
