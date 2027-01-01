# Tests des cartes et des itinéraires

## Installation et retour d'image isolés

Sur le NUC de développement, depuis la racine du dépôt serveur et après avoir préparé
les deux images locales ainsi que `python:3.14-alpine` :

```sh
python3 tests/nuc-ops-independent.py \
  --old-image network-mapper:v0.12.1 --old-version 0.12.1 \
  --new-image network-mapper-dev:local --new-version 1.0.0
```

L'oracle crée deux volumes et des conteneurs aux noms aléatoires, sans réseau ni port
publié. Un sidecar partage uniquement le réseau fermé du serveur. Il crée ses comptes
et trajets fictifs, vérifie les configurations invalides, l'ancien protocole et une
sauvegarde SQLite relue et contrôlée. Il démarre la copie restaurée, applique ensuite
de nouvelles écritures à l'instance active et vérifie leur conservation après retour à
l'image précédente puis reprise de la nouvelle image, y compris la suspension de partage.
Les seuls volumes et conteneurs créés par le test sont supprimés en fin de passage.
Ce contrôle métier indépendant ne lance pas le script de déploiement de production.

Le test du script d’exploitation exerce ses fonctions de contrôle et de reprise sur un second bac synthétique :

```sh
bash tests/nuc-release-smoke.sh 0.12.1 network-mapper:v0.12.1 1.0.0 network-mapper-dev:local
```

Il lit les deux images locales et crée ses propres tags, volumes et configuration temporaires. Aucun port n’est publié. Il vérifie le démarrage à blanc, la restauration de la sauvegarde dans un second volume, le retour et la reprise sur le volume vivant. Il contrôle la configuration, le verrou, la rotation atomique, le refus d’un mauvais tag ou d’un état de reprise obsolète et la préservation des écritures après changement d’image.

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

Les deux contrôles complémentaires s’exécutent depuis la même racine :

```powershell
node server/tests/itinerary-projection.cjs
node server/tests/itinerary-tiles.cjs
```

Le premier vérifie hors réseau 1 000 scénarios de projection Web Mercator, soit 71 492 points dans les deux formats. Le second intercepte toutes les requêtes de tuiles et répond avec une image fictive : il vérifie notamment la temporisation de visibilité, la limite de deux requêtes simultanées, le cache HTTP, la transparence du tracé, l’attribution et les réponses tardives après déconnexion. Il ne contacte pas OpenStreetMap. Pour conserver une capture synthétique, définir `NM_CAPTURE_DIR` vers un dossier existant hors du dépôt.

## Préférences et largeur des filtres

Dans les mêmes conditions, lancer

```powershell
node server/tests/map-preferences-responsive.cjs
```

Le test simule une lecture lente des préférences, un changement pendant l’enregistrement et un refus du serveur. Il mesure la place occupée par les libellés à 320, 390, 768, 1 024 et 1 280 pixels, liste des appareils fermée puis ouverte, et vérifie que la page ne défile pas horizontalement.

Rejouer la commande avec une seule de ces variables d’environnement à la fois.

- `MAP_PREF_MANUAL=1` vérifie qu’un changement manuel d’indicateur reste prioritaire sur les préférences reçues entre-temps.
- `MAP_PREF_TRIP=1` ouvre un trajet avant l’arrivée des préférences et vérifie l’indicateur au retour.
- `MAP_PREF_SAME=1` vérifie que la réception d’un indicateur déjà sélectionné ne déclenche pas de requête cartographique supplémentaire.
- `MAP_PREF_RETURN=1` vérifie, avec le calcul par Worker et une vue fictive à 47.2, 8.75, zoom 13, que le retour dans une emprise couverte utilise le cache et qu’un déplacement hors de la couverture demande une nouvelle vue.

## Suspension et fermeture de la carte

Avec les mêmes prérequis et depuis la racine du dépôt :

```powershell
node server/tests/community-suspension-race.cjs
```

Le navigateur utilise un profil temporaire et un serveur local à données fictives. Le test vérifie la première sélection pendant le cadrage initial, la revalidation communautaire à cadrage inchangé, les réponses tardives après fermeture de la carte ou suspension, une reprise avec les seuils affichés, puis le retrait complet. Il provoque aussi un rappel Canvas après suppression du calque et contrôle l’absence d’exception JavaScript.

## Mesure navigateur reproductible

Pour reproduire la charge sur historique long, préparer le jeu avec `python -B server/tests/bench-trips.py DOSSIER_NEUF --date 2027-01-01`. Le générateur fonctionne hors réseau et crée 25 archives fictives. Chacune contient 4 801 observations espacées d’une seconde. Il faut importer les 25 fichiers depuis un compte de test dédié sur l’instance isolée de développement en les rattachant au même appareil. Attendre l’indexation des 25 trajets et vérifier les 120 000 intervalles. Garder ce compte privé et réutiliser la même base pour les deux mesures. Le fichier de comptes et le dossier des archives restent hors du dépôt.

Pour cet essai, régler `NM_BENCH_USER` sur le compte de test, `NM_BENCH_CENTER` sur `46.8,6.2,13` et `NM_BENCH_FIXTURE` sur `25x4800`. Changer le nom du fichier de sortie pour chaque représentation. La mesure sur le navigateur comprend le tunnel. Le protocole Go décrit plus bas isole le coût des calculs côté serveur.

Utiliser une instance de développement isolée avec une fixture synthétique inchangée et un compte fictif, sans autre charge sur le serveur. Depuis la racine du dépôt :

```powershell
$env:BROWSER_PATH = 'C:\chemin\vers\brave.exe'
$env:NM_BENCH_URL = 'http://localhost:34280/'
$env:NM_BENCH_CREDENTIALS = 'C:\chemin\hors-depot\comptes-synthetiques.json'
$env:NM_BENCH_OUTPUT = 'C:\chemin\hors-depot\resultat-benchmark.json'
node server/tests/map-browser-benchmark.cjs
```

Le fichier de comptes associe un nom fictif au mot de passe correspondant ; `NM_BENCH_USER` choisit le nom, `alice` par défaut. Le test ouvre un profil Brave temporaire en 1280 × 900, bloque les tuiles OpenStreetMap et mesure le chargement initial, un déplacement de deux secondes, le retour, un zoom et un changement d’indicateur. Le JSON contient des compteurs agrégés de requêtes et d’octets transférés, le temps de tâche et de script Chromium, le tas JavaScript et le nombre ainsi que l’écart maximal des images pendant le déplacement. Le chargement initial inclut la connexion ; les autres durées incluent l’attente de stabilisation du réseau. Ces chiffres décrivent cette machine et ce rendu headless : conserver la fixture, les versions et les conditions pour toute comparaison ultérieure.

Le chargement du seul script `map-math-worker.js` est compté à part : son événement de fin peut provenir d’une autre cible CDP. Ses octets proviennent de `PerformanceResourceTiming` du document ; si une entrée manque ou reste incomplète, `workerScript.missingTimings` le signale et le total d’octets de cette phase vaut `null`. Une taille de transfert nulle peut indiquer une ressource en cache. Toutes les requêtes API restent suivies jusqu’à leur fin par CDP.

`NM_BENCH_REPRESENTATION` choisit `square`, `hex`, `heat` ou `traces` (`square` par défaut). `NM_BENCH_CENTER`, facultatif, fixe le centre synthétique et le zoom sous la forme `latitude,longitude,zoom`. `NM_BENCH_FIXTURE` permet d’indiquer un nom de jeu dans le résultat sans y écrire d’identifiant ni de secret. Conserver ces trois réglages identiques pour une comparaison entre versions.

Sur le jeu de 25 trajets, vérifier les deux résultats depuis la racine avec `node server/tests/map-browser-benchmark.cjs --verify carres.json hexagones.json`. Le contrôle attend une requête après le déplacement puis une après le zoom. Au retour sur la vue privée encore valide et au changement d’indicateur, il attend zéro requête. Le retour au centre doit fonctionner même si le moteur de carte décale son origine d’un pixel.

Après ces étapes inchangées, le banc effectue aussi un déplacement de 240 pixels puis un retour partiel de 120 pixels. Pour les nouveaux résultats, `--verify` vérifie que ce retour partiel ne transfère aucune donnée. L’étape peut aussi être mesurée en mode `heat` ; les anciens fichiers sans cette étape restent vérifiables.

## Vérification du transport par tuiles

Utiliser le même compte privé synthétique, les mêmes 25 archives et le même tunnel HTTPS que pour les essais de développement. Laisser la base au repos pendant la mesure. Le [test de parité](map-tile-parity.py) envoie chaque vue avec et sans transport par tuiles. Il prend en compte les fragments que le serveur confirme comme inchangés. Il vérifie l’unicité des cellules, leur géométrie, les durées à la milliseconde, les indicateurs, les scores, les tracés et le cadrage initial sur deux grilles. Il mesure aussi les octets du corps HTTP et le délai aller-retour, connexion TLS incluse.

```powershell
$env:NM_BENCH_USER = 'benchmap25'
$env:NM_BENCH_CREDENTIALS = 'C:\chemin\hors-depot\comptes-synthetiques.json'
python -B server/tests/map-tile-parity.py --ca 'C:\chemin\hors-depot\localhost.pem' --port 34643
```

Le contrôle couvre la vue initiale, le zoom, le déplacement, le retour et les indicateurs de qualité, puis les tracés, l’antiméridien, une emprise étroite, une copie du monde décalée de 360° et un filtre sans données. Pour chaque ligne, les premières valeurs sont celles de l’API historique et les secondes celles de la version par tuiles. Le contrôle ne publie ni identifiants d’appareil ni trajectoires. Ce passage unique sert à détecter une régression. Le protocole Go mesure la charge du serveur sur plusieurs passages.

## Calcul des cartes dans le navigateur

Depuis la racine du dépôt, avec Python 3.10+, Node.js 22+ et Brave, exécuter ces tests sans accès à Internet.

```sh
node server/tests/map-math-independent.cjs
python -B server/tests/map-math-oracle.py
node server/tests/map-worker-independent.cjs
```

Le second test construit les résultats attendus **avant** l’encodage des intervalles pour le
navigateur. Ses jeux synthétiques reproductibles couvrent 3 762 notes, 1 008 comparaisons
et 1 250 cellules. Ils contrôlent notamment les durées fractionnaires, les coupures à cheval sur
plusieurs portions, les trajets sans appareil, les deux moyennes et les débits estimés.
Les millisecondes affichées doivent correspondre exactement. Les taux et scores gardent leur
précision avant cet arrondi.

Le dernier test démarre un serveur HTTP local et un profil Brave temporaire. Il exécute le Worker réel, puis teste l'absence de Worker, une panne et une réponse tardive après annulation. `BROWSER_PATH` permet de choisir un navigateur Chromium. Par défaut, le test utilise Brave sous Windows. Aucun compte, trajet réel ni service distant ne sont utilisés.

Pour vérifier la stabilité des filtres et de la synthèse pendant les chargements, erreurs et réponses tardives, exécuter `node server/tests/map-layout-independent.cjs`. Le test simule également une révocation et contrôle les largeurs 320 à 1920 pixels en clair et sombre. `NM_CAPTURE_DIR` peut désigner un dossier existant hors dépôt pour conserver les captures fictives.

Rejouer aussi avec `NM_LAYOUT_AUTH_DELAY=1` pour retarder la première réponse `auth/me`, puis vérifier que l’affichage et la mesure des filtres attendent la reprise. Sous PowerShell, définir `$env:NM_LAYOUT_AUTH_DELAY = '1'` avant la commande et supprimer la variable après l’essai. Sous Linux, lancer `NM_LAYOUT_AUTH_DELAY=1 node server/tests/map-layout-independent.cjs`.

Relancer ce test avec `NM_LAYOUT_GRAPH=1` pour vérifier les 25 trajets fictifs non triés, les trois pages du graphique, la revalidation privée, les changements de portée et de compte et une réponse de version arrivée après déconnexion.

Le test `node server/tests/map-transport-independent.cjs` vérifie sans réseau les limites du cache, le partage d’une requête entre lecteurs, les annulations et la purge à un changement de compte.

Exécuter `node server/tests/map-pan-cache.cjs` pour vérifier un déplacement et un retour
partiel puis complet à zoom constant. Dans Brave, le test compte séparément les transferts
de mesures, les cellules envoyées au Worker et les demandes d’images du fond de carte.
Il intercepte les demandes externes et renvoie des images fictives sans cache HTTP.
Il contrôle les trois représentations, la continuité du tracé, les zones vides, les
bandes manquantes et le changement de révision du compte.

Pour reproduire les retours en diagonale, définir `NM_PAN_DIAGONAL=1` avant de relancer
le même script. Les huit positions relatives du pointeur reprennent un parcours observé.
La ligne, les mesures et les fonds de carte sont fictifs. Le navigateur vérifie les pixels
des cellules et du tracé pendant les 18 mouvements de chaque retour, puis pendant une
pause de 260 ms avec le bouton enfoncé. Une réponse du serveur est retenue après le
relâchement. Vérifier que les parties connues restent visibles et que le déplacement
ne déclenche aucun appel de mesures ni calcul de zone en arrière-plan.

Avec cette option active, `NM_PAN_NO_PROOFS=1` rejoue la même navigation sans
confirmation des bandes vides. La carte doit demander les régions dont la couverture
est incertaine. Pour contrôler le tracé WebGL sur les pixels de la carte composée, ajouter
`NM_PAN_WEBGL=1`. Ce dernier essai utilise SwiftShader dans le navigateur de test local.
La capture des images ralentit volontairement les mouvements et ne mesure pas la cadence.

Pour la régression des bandes de tracés, depuis la racine du dépôt sous PowerShell :

```powershell
$env:NM_PATHBOX_ROUNDING = '1'; node server/tests/map-pan-cache.cjs
$env:NM_PATHBOX_PROOFS = '1'; node server/tests/map-pan-cache.cjs
```

La fixture locale reproduit le cadrage 1280 × 900 et les déplacements en diagonale.
Elle rejette les bandes qui s'aplatissent à la projection, conserve une bande réellement
plus fine qu'un pixel et vérifie un unique repli sans bandes après une erreur 400 ciblée.
La deuxième commande active les preuves de zones vides et contrôle leurs bords en diagonale.
Les données et les tuiles sont fictives ; aucune requête n'atteint OpenStreetMap.

## Hexagones

Depuis le dépôt serveur, sur une copie SQLite cohérente et arrêtée ne contenant qu’un compte et un téléphone identifié, lancer

```sh
python3 tests/hex-oracle.py .ops/rollback/database.sqlite --zoom 12
```

Le programme découpe indépendamment chaque portion par les six côtés des hexagones. Il vérifie la conservation des durées et n’affiche ni géométrie ni identifiant. Sur une arête ou un sommet communs, la ligne de plus petit indice puis la colonne de plus petit indice départagent les zones.

Pour vérifier la géométrie sans base de données, depuis la racine du dépôt serveur avec Python 3.10 ou plus et Go, lancer `python3 tests/hex-crosscheck.py`. Le script confronte le calcul direct de l’oracle au code Go pour 3 680 segments fictifs aux résolutions 0 à 22, dont des points immobiles et des positions à l’antiméridien. Il utilise un dossier temporaire et l’option `-overlay` de Go pour laisser les sources intactes.

Pour le contrôle des résultats, ajouter `--compare` et passer sur l’entrée standard la réponse JSON privée de la carte hexagonale de cette même copie sur toute la période, sans filtre spatial. Indiquer avec `--zoom` la résolution effective renvoyée par l’API. Vérifier les durées à une milliseconde près par cellule, les deux taux à 0,0000001 près, le nombre de trajets et le nombre de trajets touchés. Garder la réponse sur l’instance isolée.

## Charge sur historique long

Depuis le worktree de développement du NUC, sans autre compilation ou suite en parallèle, lancer

```sh
docker compose -f compose.dev.yml run -T --rm --no-deps -e NM_RUN_MAP_WORKLOAD=1 \
  compile go test -p=1 -count=1 -v -run '^TestMapLongHistoryWorkload$' .
```

Pour comparer les requêtes sans réutilisation de données, répéter la commande en ajoutant
`-e NM_MAP_TRANSPORT=tiles` avant `compile` pour demander des tuiles avec les résumés du NUC.
La variante `-e NM_MAP_TRANSPORT=browser` demande aussi les entrées destinées au navigateur
pour les détails personnels et la comparaison. Les vues générales doivent revenir en mode
serveur et le mode communautaire reste agrégé. Le test ne mesure alors que le travail du
NUC pour produire ces réponses. Mesurer le calcul et le rendu dans Brave séparément.

Sur Linux hors du NUC, depuis le module Go, la commande équivalente est `NM_RUN_MAP_WORKLOAD=1 go test -count=1 -v -run '^TestMapLongHistoryWorkload$' .` avec la même version de Go et les mêmes limites pour les deux mesures.

Les routes HTTP du serveur traitent des archives ZIP fictives dans une base SQLite temporaire. Le compte étudié possède 25 trajets de 4 800 secondes et un autre téléphone fournit le trajet de référence. Le test contrôle les 124 800 intervalles, les durées de la vue générale et la présence de portions comparables. Il relève le premier accès à chaque scénario puis la médiane de trois requêtes identiques. La charge est identique entre mesures à la date des trajets près, recalée dans les 90 derniers jours UTC.

Les temps serveur incluent l’accès à la base, les calculs et la sérialisation du corps HTTP. Les mesures n’incluent ni le réseau, ni TLS, ni le navigateur. `body_B` et `json_B` sont les tailles du corps transmis et décompressé. `cpu_ms` mesure le temps processeur du processus Go, `allocated_MiB` ses allocations cumulées pendant la requête et `process_peak_KiB` le maximum de mémoire résidente atteint depuis le démarrage du processus. Ce maximum inclut la constitution de la base de test. L’expérience de navigation et le transfert de tuiles sont évalués séparément.

Le cas dense de la carte communautaire place 330 000 segments fictifs issus de 30 trajets et de trois comptes dans une même cellule. Il vérifie les durées, les taux et la moyenne des notes par téléphone en carrés et en hexagones. Depuis le module Go sous Linux, lancer `NM_RUN_MAP_WORKLOAD=1 go test -count=1 -run '^TestWholeCommunityDenseCell$' -v .`. Sur le NUC, utiliser le même conteneur de compilation que ci-dessus avec le filtre `-run '^TestWholeCommunityDenseCell$'`.

Pour mesurer les bandes vides de la carte personnelle, sélectionner le transport `tiles`, ajouter `-e NM_MAP_EMPTY_PROOF=1` et garder le scénario `TestMapLongHistoryWorkload`. Le test compare le même cadrage avec et sans preuve, pour les carrés et les hexagones. Le filtre `-run '^TestPrivateEmptyCoverageScanBudget$'` mesure séparément l’abandon de la preuve à 131 073 segments d’un seul compte.
