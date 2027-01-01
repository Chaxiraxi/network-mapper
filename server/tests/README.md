# Tests des cartes et des itinéraires

## Diagnostic personnel

Sur le NUC, depuis la racine du dépôt serveur, utiliser une copie SQLite cohérente et isolée avec un seul téléphone identifié. La commande lit uniquement cette copie. Elle affiche des totaux sans positions ni identifiants.

```sh
python3 tests/diagnostic-oracle.py .ops/rollback/database.sqlite
```

Comparer le résultat à la synthèse privée de la **même copie** avec `resolution=0`, toutes dates, sans filtre d’opérateur ni emprise. La requête de comparaison doit préciser les bornes temporelles, car la période par défaut couvre seulement 90 jours. Pour une vérification automatique, ajouter `--compare` et fournir le JSON de la réponse ou son objet `summary` sur l’entrée standard.

Le calcul regroupe par incident les portions de coupure localisées. Chaque sonde de latence compte une fois. Les débits sont pondérés par la durée des fenêtres mesurées. Ce contrôle vérifie les agrégats et la note du téléphone. Les tests Go complètent la vérification pour les changements de zone, les retours confirmés, le signal et les références externes.

## Navigateur et itinéraires

Depuis la racine du dépôt, avec Node.js 22 ou plus et un navigateur compatible Chromium :

```powershell
$env:BROWSER_PATH = 'C:\chemin\vers\brave.exe'
node server/tests/itineraries-smoke.cjs
```

Sous Windows, Brave installé dans le profil local est choisi par défaut si `BROWSER_PATH` est absent. Le test démarre un serveur local et un profil navigateur temporaire avec des trajets fictifs ; il ne lit aucun compte ni secret et bloque les tuiles OpenStreetMap. Il vérifie l’onglet, les tracés, les sens, le retour depuis un trajet, le thème sombre, le mobile et l’état vide.

## Suspension et fermeture de la carte

Avec les mêmes prérequis et depuis la racine du dépôt :

```powershell
node server/tests/community-suspension-race.cjs
```

Le navigateur utilise un profil temporaire et un serveur local à données fictives. Le test vérifie la première sélection pendant le cadrage initial, la revalidation communautaire à cadrage inchangé, les réponses tardives après fermeture de la carte ou suspension, une reprise avec les seuils affichés, puis le retrait complet. Il provoque aussi un rappel Canvas après suppression du calque et contrôle l’absence d’exception JavaScript.
