# Network Mapper · serveur

Le serveur réunit le protocole de débit du NUC, la synchronisation et la restauration des trajets Android et les cartes Web privées. La participation communautaire est facultative et se règle par compte. Sur une installation vierge les inscriptions Web sont fermées et le premier compte se crée en ligne de commande. Depuis le Web, chaque membre peut créer et révoquer ses jetons personnels.

## Lancer une instance d’essai distincte

Prérequis sous Windows : la version de Go indiquée dans [go.mod](app/go.mod), PowerShell 7 et un port de boucle locale disponible. Utiliser un dossier de données privé, accessible au seul compte qui lance le serveur. Garder distincts les données, le nom d’instance, les comptes et le certificat de chaque environnement.

Depuis la racine du dépôt, compiler le binaire local.

```powershell
Push-Location server/app
go build -o "$env:TEMP/network-mapper-local.exe" .
Pop-Location
```

Pour configurer HTTPS, fournir à un nouveau serveur un certificat et une clé privée au format PEM. Le certificat de test doit couvrir le nom d’hôte ou l’adresse de boucle locale choisis. Réserver un certificat autosigné aux essais. Pour Android, faire approuver la CA de test uniquement par le client d’instrumentation ou la copie de débogage isolée, comme décrit dans le [guide Android](../docs/android-v01.md).

```powershell
$env:NM_DATA_DIR = Join-Path $env:TEMP "network-mapper-empty-$([guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $env:NM_DATA_DIR | Out-Null
$env:SERVER_ID = 'network-mapper-local-test'
$env:NM_LISTEN = '127.0.0.1:18443'
$env:NM_TLS_CERT = 'C:/chemin-local/localhost.pem'
$env:NM_TLS_KEY = 'C:/chemin-local/localhost-key.pem'
Read-Host 'Mot de passe de test Alice' -MaskInput | & "$env:TEMP/network-mapper-local.exe" create-user alice
& "$env:TEMP/network-mapper-local.exe"
```

Ou ouvrir l’[instance locale](https://127.0.0.1:18443/) lorsqu’elle est déjà lancée. Vérifier avec `curl.exe --cacert "$env:NM_TLS_CERT" https://127.0.0.1:18443/`. Pour essayer depuis un téléphone physique connecté, utiliser `adb reverse tcp:18443 tcp:18443` et configurer `https://127.0.0.1:18443` dans la copie Android isolée.

Le mode `NM_TLS_PROXY=1` délègue TLS à un proxy HTTPS. Dans ce mode, réserver le port HTTP d’origine à la boucle locale ou au réseau privé du proxy. Le mode `NM_INSECURE_LOOPBACK=1` sert aux essais HTTP et exige une adresse IP de boucle locale. `NM_TLS_CERT` et `NM_TLS_KEY` doivent être renseignées ensemble en TLS direct. `BASE_PATH` peut contenir un préfixe commun aux routes Web, REST et débit. `PORT` fixe le port lorsque `NM_LISTEN` est absent. `SERVER_ID` reste obligatoire et stable à travers les mises à niveau. `NM_DATA_DIR` désigne les données, `SQLITE_TMPDIR` un espace SQLite inscriptible, et `NM_COMMUNITY_ADMIN_ACCOUNT_ID` désigne le UUID confirmé d’un compte administrateur si ce rôle est souhaité. `BEARER_TOKEN` est facultatif et réservé à l’ancien protocole de débit. Garder les clés, jetons et paramètres d’exploitation hors Git.

## Contrats REST

Les API Android utilisent `Authorization: Bearer <jeton>`. Les jetons de connexion expirent au bout de 30 jours. Les jetons personnels restent valables jusqu’à révocation. Le Web utilise un cookie HttpOnly, SameSite=Strict et Secure en HTTPS. Les mutations Web par cookie exigent l’en-tête `X-Network-Mapper-Web: 1`.

| Méthode et route | Requête et réponse |
| --- | --- |
| `POST /api/v1/auth/login` | JSON `{username,password}`. Retourne `{accountId,username,token}` pour Android. La variante Web utilise le cookie et omet le jeton de la réponse. |
| `GET /api/v1/auth/me` | Retourne `{accountId,username}` où `accountId` est un UUID stable. |
| `POST /api/v1/auth/logout` | Révoque le jeton de session et renvoie 204, y compris après expiration. Un jeton personnel se révoque dans le panneau du compte Web. |
| `GET, POST /api/v1/auth/tokens` | Cookie Web et en-tête Web. GET liste les jetons. POST reçoit `{label}` et renvoie `{token}` une seule fois. |
| `DELETE /api/v1/auth/tokens/{id}` | Révoque un jeton personnel du compte via le Web. |
| `POST /api/v1/trips` | Envoie un ZIP Android `application/zip` au format d’export v1, avec un seul trajet `completed` ou `interrupted`. L’en-tête optionnel `X-Device-Id` contient un UUID d’installation. |
| `GET /api/v1/trips?offset=0` | Retourne `{trips,nextOffset}` avec 50 trajets par page, dans l’ordre décroissant des départs. `nextOffset` vaut `null` à la dernière page. |
| `GET /api/v1/trips/{uuid}` | Retourne le détail d’un trajet du compte, avec ses points GPS et ses intervalles observés et de coupure. Un trajet hors compte retourne 404. |
| `GET /v1/ping`, `GET /v1/capabilities`, `GET /v1/download`, `POST /v1/upload` | Reprend le protocole de débit NUC existant avec le jeton du compte. `apiVersion` reste à 1. |

Un envoi réussi retourne 201 et `{uuid,status:"created"}`. Si le même compte renvoie des mesures identiques pour ce UUID, il reçoit 200 et `{uuid,status:"already_exists"}`. Si les mesures ou métadonnées diffèrent, le serveur garde la version validée et renvoie 409 et `{uuid,status:"conflict",error}`. Les identifiants SQLite locaux, l’ordre des clés JSON et les métadonnées techniques du ZIP sont exclus de la comparaison. Le premier appareil renseigné est conservé pour un trajet validé.

La taille maximale du ZIP est de 256 Mio, avec 1 Mio de métadonnées et 256 Mio d’observations décompressées. Un ZIP incomplet ou invalide ne crée aucun trajet. Le serveur valide puis enregistre l’original et sa projection Web dans la même transaction SQLite. Les tentatives simultanées peuvent recevoir 429 avec `Retry-After`. Les réponses de carte et d’historique acceptent gzip.

Les dates de départ et de fin sont des timestamps Unix en millisecondes. Un point de carte est un triplet `[tempsRelatifMs,latitude,longitude]` et les intervalles observés et de coupure prennent la forme `[débutRelatifMs,finRelativeMs]`. Ils se réfèrent à `timeOriginMs` sur l’horloge monotone des mesures. Le calcul distingue la durée totale du trajet, la connectivité effectivement observée et la durée sans Internet. La fin d’un enregistrement interrompu ne crée pas de coupure.

## Vérifications

Depuis `server/app`, exécuter `go test -count=1 -v ./...` et `go vet ./...`. La suite couvre le protocole de débit, les sessions et jetons, l’isolation intercompte, le renvoi et la divergence d’un UUID, la reprise depuis la base, les trajets invalides et l’annulation de la transaction en cas d’échec. Pour l’essai physique, voir le [guide Android](../docs/android-v01.md).

Pour vérifier la carte, ouvrir un trajet comportant des positions et une coupure, puis sélectionner la coupure et comparer ses durées à Android. Ouvrir ensuite un compte distinct pour vérifier que son historique et le cadrage de la carte sont indépendants. Le tracé utilise WebGL avec repli sur Canvas. La carte affiche OpenStreetMap par défaut. Le navigateur demande les tuiles de la zone affichée, avec le cache standard et une référence limitée à la seule origine du site. Les points GPS et les mesures restent dans Network Mapper.

Le manifeste de synchronisation et les ZIP Android conservent la version de format 1. Le binaire annonce sa version dans `GET /v1/capabilities` et conserve `apiVersion: 1`. Pour une réinstallation, conserver le dossier de données et `SERVER_ID`. Reprendre l’installation Android connue ou rattacher explicitement une nouvelle installation au téléphone historique avant de restaurer ses trajets.

L’APK V1.0.0 porte le `versionCode` 14 après l’APK Android V0.11.3 de code 13. Une mise à niveau sur place conserve l’installation, les réglages et l’historique local. Pour remplacer une installation ou un appareil, suivre la procédure de rattachement et de restauration du [guide Android](../docs/android-v02.md).

## Production

[netmap.chaxiraxi.ch](https://netmap.chaxiraxi.ch/) est servi derrière Caddy. La version en service est annoncée par les capacités de débit et vérifiée par le contrôle d’exploitation ci-dessous. Le volume Docker externe `network-mapper-v01-data` contient la base et les archives du serveur. Les inscriptions Web sont fermées sur une installation neuve, puis leurs modalités se règlent depuis un compte administrateur. La commande `create-user` reste disponible. Le jeton historique reste accepté uniquement sur les routes de débit `/v1/*`.

### Contrôler, revenir et reprendre

Depuis `~/Stack/network-mapper-dev`, avec Bash, Docker Compose, Python 3, Git, `flock` et les outils Linux de contrôle d’intégrité :

```sh
bash nuc-release.sh check 1.0.0
# Si un retour applicatif est décidé :
bash nuc-release.sh rollback
bash nuc-release.sh check 0.12.1
# Pour reprendre la version qui était active avant ce retour :
bash nuc-release.sh resume 1.0.0
bash nuc-release.sh check 1.0.0
```

Adapter les versions aux deux images réellement concernées. Le retour et la reprise utilisent le même verrou exclusif que le déploiement. Le contrôle lit le tag Docker et l’ID de l’image en service puis vérifie la version annoncée, le HTML et les routes protégées. Les images récentes portent le SHA-256 HTML exact dans un label. Pour les anciennes images, le contrôle lit le HTML du tag Git correspondant et normalise les fins de ligne LF/CRLF.

La sauvegarde privée `~/Stack/network-mapper/.ops/rollback/` contient la copie SQLite cohérente, le Compose précédent et les identifiants d’image. Le déploiement la remplace atomiquement après calcul des empreintes et contrôle du Compose. La rotation conserve les deux images nécessaires au service et au retour. Aucun nettoyage global d’images ou de volumes n’est requis.

Le retour applicatif garde le dépôt sur le commit livré et le volume SQLite vivant. Les trajets ajoutés, suppressions, réglages, comptes et consentements enregistrés après la bascule restent présents. L’état privé `.ops/forward/` conserve seulement le Compose et l’identité de l’image récente, liés à la sauvegarde de départ. Après un retour confirmé, `resume` contrôle cette identité, rétablit la version récente et consomme cet état. Une rotation ultérieure empêche une reprise obsolète.

En cas d’interruption, vérifier l’image du conteneur, le Compose actif et le résultat de `check VERSION` avant de relancer une opération. Si le fichier Compose a été remplacé mais que son conteneur n’a pas démarré, valider `docker compose -f ~/Stack/docker-compose.network-mapper.yml config -q`, puis réappliquer uniquement le service Network Mapper depuis le même projet Compose. Si la vérification du retour échoue, la commande tente de rétablir le Compose vivant d’origine. Préserver la base et les deux états de retour pour le diagnostic avant toute autre bascule.

### Restaurer une sauvegarde SQLite

Réserver la copie de base au sinistre ou à une incompatibilité confirmée. Le retour applicatif habituel ne la recharge jamais. Valider d’abord `sha256sum -c backup.sha256` dans la sauvegarde et vérifier l’ID de l’image indiquée. Refaire la restauration dans un volume Docker distinct, avec réseau coupé et aucun port exposé. Le banc [nuc-release-smoke.sh](tests/nuc-release-smoke.sh) fournit un exemple exécutable sur deux volumes purement synthétiques. Lors d’un sinistre, isoler la sauvegarde réelle dans son propre volume hors réseau, vérifier `PRAGMA integrity_check`, `PRAGMA foreign_key_check` et les compteurs attendus avec l’image et la configuration associées. Arrêter les écritures et sauvegarder le volume récent séparément avant toute décision de mise en service. Le volume plus récent peut contenir des écritures absentes de la sauvegarde.

Déclencher l’alerte si la version servie, l’image ou le HTML divergent, si une route privée répond sans authentification, si les vérifications SQLite échouent, si les compteurs reculent après le redémarrage, ou si l’indexation reste en échec. Garder les journaux et empreintes utiles et relever uniquement les compteurs. Éviter de publier les variables réelles, mots de passe, jetons, identifiants et positions.

## Essai de développement sur le NUC

Sur `chaxiraxi@192.168.1.100`, `~/Stack/network-mapper` est le worktree de production sur `main` et `~/Stack/network-mapper-dev` le worktree fixe de test sur `dev`. Le projet Docker `network-mapper-dev` possède son réseau, ses comptes et sa base synthétiques, son cache Go et un port HTTPS lié à la boucle locale `127.0.0.1:24643`. Le conteneur est limité à 0,75 cœur, 512 Mio et 64 processus. Compose dev, données de test, certificats, identifiants, fichiers compilés et sauvegardes restent hors Git.

Sur le PC, récupérer seulement le certificat `tls/localhost.pem`, puis lancer le tunnel et le relais dans deux terminaux.

```powershell
ssh -NT -o StrictHostKeyChecking=yes -o ExitOnForwardFailure=yes -L 127.0.0.1:34643:127.0.0.1:24643 chaxiraxi@192.168.1.100
node server/web-tunnel.mjs C:/chemin-local/localhost.pem 34280 34643
```

Ouvrir la [démo Web NUC](http://localhost:34280/). Pour Android, utiliser `adb reverse tcp:34643 tcp:34643` et `https://127.0.0.1:34643` dans le client d’essai qui approuve le certificat de test.

## Synchronisation V0.2

L’API de synchronisation garde le format ZIP Network Mapper v1. L’application Android appelle les routes de synchronisation avec le jeton Bearer du compte et `X-Device-Id` égal à l’UUID persistant de son installation. L’identifiant d’appareil ne remplace pas l’authentification.

| Route | Comportement |
| --- | --- |
| `GET /api/v1/sync?since=0` | Manifeste complet. Pour les mises à jour, transmettre le dernier `cursor` dans `since`. La réponse `{version:1,changes,cursor,hasMore}` contient jusqu’à 200 entrées par page, triées par révision. Continuer tant que `hasMore` vaut true. |
| `GET /api/v1/trips/{uuid}/archive` | Restitue les octets ZIP originaux du trajet actif rattaché à cette installation, ainsi que `X-Trip-Revision` et `X-Trip-Digest`. Un trajet actif absent ou d’un autre appareil renvoie 404. Un trajet supprimé explicitement dans ce compte renvoie 410 avec sa preuve de suppression. |
| `POST /api/v1/trips` | Conserve les codes 201, 200 et 409. La réponse comporte la révision serveur et le digest lorsque le trajet correspond à l’appareil. Un UUID supprimé explicitement dans ce compte renvoie 410. |
| `DELETE /api/v1/trips/{uuid}` | Réservé à la session Web et protégé par l’en-tête Web. Reçoit `{"confirm":true}`. Retire l’archive et son historique dans la même transaction que l’enregistrement de la suppression. |

Une entrée du manifeste contient `{uuid,deviceId,deleted,revision,digest}`. `digest` est le SHA-256 hexadécimal canonique utilisé pour vérifier l’idempotence des archives. Une révision est monotone au sein du compte. Une répétition identique conserve la révision initiale. L’archivage est atomique et le serveur garde la version existante en cas de divergence. Pour un UUID actif rattaché à un autre appareil, la réponse de conflit n’expose pas ses mesures ni sa révision.

Les entrées actives sont filtrées par appareil. Chaque suppression Web explicite est diffusée à tous les appareils du même compte lors de leur prochaine synchronisation complète ou incrémentale. Elle conserve uniquement l’UUID, l’identifiant d’origine, la révision et le digest du trajet supprimé. Un 404 ou l’absence d’un UUID dans un manifeste ne constitue pas une suppression. Les anciens trajets V0.1 qui n’ont pas d’identifiant d’appareil restent consultables sur le Web.


Le redémarrage V0.2 reprend les trajets V0.1 dans le manifeste sans réécrire leurs ZIP. En cas de retour arrière applicatif, conserver le volume SQLite vivant avec les nouvelles archives et les suppressions. La base empêche le binaire V0.1 de recréer un UUID supprimé. Au retour en V0.2, le manifeste reprend aussi les nouveaux trajets enregistrés par la V0.1 pendant le retour arrière.


## Repères de coupure V0.2.1

La ligne distingue la connectivité observée, les coupures et les mesures inconnues. Les points bleu et sombre indiquent la première et la dernière position GPS exploitable. Un point rouge marque le début d’une coupure lorsqu’il peut être localisé. Le point vert indique la première observation confirmée du retour avant une autre coupure, parfois après une lacune. La fin du tracé rouge et l’arrêt de l’enregistrement ne prouvent pas un retour. Un point de transition exige un fix GPS à son heure ou deux fixes qui encadrent celle-ci à cinq secondes au plus.

L’API de détail fournit `recoveries` sous la forme d’un tableau de paires `{outageEnd,time}` exprimées en millisecondes relatives. Un trajet ancien obtient cette projection à sa première consultation et la conserve, même si le tableau est vide. Les durées, le digest et le ZIP restent identiques.

## Apparence Web V0.2.2

L’onglet Paramètres permet de choisir Clair, Sombre ou Système. Le navigateur enregistre ce choix localement et l’applique dès le chargement de la page de connexion. Le choix Système suit le réglage de l’appareil. Le thème sombre reprend la palette Android et utilise un contour sombre autour des couleurs de la carte pour rester lisible sur les tuiles OpenStreetMap.

## Historique et fond sombre V0.2.3

La liste des trajets affiche la part du temps sans Internet dans la durée observée. En l’absence de mesure, le pourcentage est indisponible. Le détail du trajet continue à indiquer le nombre de coupures.

En thème sombre, un filtre local adapte les tuiles OpenStreetMap au reste de la carte. Le fond s’approche de la palette Android. Le filtre cible les tuiles raster, tandis que l’application Android applique sa palette aux éléments vectoriels.

## Carte personnelle V0.3

La carte ouvre l’historique du compte et permet de filtrer par appareil, par opérateur et par période. Les filtres, cellules, détails et tracés sont accessibles uniquement après authentification du compte. Le compte ne reçoit aucun résultat communautaire.

| Route | Contrat |
| --- | --- |
| `GET /api/v1/map/filters` | Liste les appareils et les opérateurs sous la forme `{id,label}`, avec les informations de progression de l’index. |
| `GET /api/v1/map` | Accepte `bbox=ouest,sud,est,nord`, `resolution` entre 0 et 22, `deviceId`, `operator`, `fromMs`, `toMs`, `paths=1`. Le temps est en millisecondes Unix, avec début inclus et fin exclue. Avec des filtres omis, tous les trajets du compte sont inclus. |
| `GET /api/v1/map/cell?cell=z/x/y` | Retourne la cellule et les mesures par appareil. Accepte les mêmes filtres appareil, opérateur et temps. |

Le résultat de la carte comprend la version 1 du format, une révision par compte, la résolution effective, l’étendue filtrée, les cellules et les tracés demandés. Les cellules sont des carrés Web Mercator identifiés par `z/x/y`. Le serveur réduit la résolution si plus de 1 536 positions pourraient être visibles. Lorsque l’emprise sélectionne un carré, les mesures portent sur le carré entier. L’API de détail affiche donc les mêmes valeurs que la carte, même près du bord de l’écran. Si une trace franchit l’antiméridien, ses portions sont séparées pour conserver le trajet court.

Les durées se calculent sur les portions observées dont la position peut être interpolée entre deux fix GPS espacés de cinq secondes au plus. Un intervalle inconnu n’entre pas dans le dénominateur. Le taux d’une cellule est la moyenne des taux calculés séparément pour chaque appareil identifiable. Les durées brutes et les trajets restent comptés pour les anciennes archives dépourvues d’identifiant d’appareil. Le taux d’une cellule couverte uniquement par ces archives est indisponible. Les parcours multiples d’un même trajet dans un carré ne comptent qu’une fois, de même pour les trajets affectés par une coupure.

Le filtre opérateur utilise le code réseau lorsqu’il est connu, avec repli sur le nom déclaré. Quand un opérateur disparaît durant une coupure, la mesure conserve le dernier opérateur confirmé uniquement si l’identifiant d’abonnement reste identique et que la collecte est continue. En dehors de ces conditions, l’opérateur reste inconnu. `deviceId=unknown` ou `operator=unknown` sélectionnent les mesures non attribuées.

Les résultats provisoires sont signalés par `indexing` et `pendingTrips`. Ils ne doivent pas être conservés dans le cache du navigateur. L’index spatial privé est dérivé des ZIP d’origine en arrière-plan, sur demande du compte, puis réutilisé lors des déplacements sur la carte. `indexFailures` signale les archives qui n’ont pas pu être indexées. Le ZIP, le digest de synchronisation et les mesures déjà stockées restent inchangés. Les tracés facultatifs sont filtrés sur la vue et plafonnés à 48 trajets et 8 000 points par réponse. Le champ `pathsTruncated` indique si cette limite a été atteinte. Les représentations communautaires, le diagnostic et les comparaisons restent hors périmètre de cette version.

Dans le conteneur en lecture seule, SQLite peut écrire ses fichiers temporaires dans le volume privé de données. `SQLITE_TMPDIR` permet de choisir explicitement ce dossier. Sans valeur fournie, Network Mapper utilise `NM_DATA_DIR`.

## Présentation des zones V0.3.2

La carte demande une résolution trois niveaux au-dessus du zoom courant, ce qui donne des mailles de 32 pixels CSS lorsque le serveur peut conserver cette résolution. Le thème sombre renforce le remplissage et la bordure des zones. La sélection garde sa bordure distincte.
## Carte communautaire V0.4.0

Tous les comptes restent privés après migration. L’accord explicite concerne les mesures admissibles déjà sur le serveur et leurs futurs ajouts. Il faut au moins un trajet avec des observations géolocalisées provenant d’un appareil identifié pour accéder à la carte. Retirer l’accord retire l’accès et les mesures des réponses suivantes. Effacer le dernier trajet admissible retire également l’accès. Les archives et la synchronisation privées suivent leur cycle habituel.

- `GET /api/v1/community/settings` renvoie l’état de participation, l’admissibilité, l’accès, le rôle et les quatre seuils configurés. `PUT` sur la même route enregistre `{"enabled":true}` ou `{"enabled":false}` depuis une session Web.
- `GET /api/v1/community/map` utilise `resolution`, `bbox`, `operator`, `fromMs` inclusif et `toMs` exclusif. Les bornes explicites sont des minuits UTC. À défaut, la carte mesure les 90 jours UTC jusqu’à la fin du jour courant. Une zone sans observation récente peut afficher ses mesures historiques avec la mention correspondante. Le cadre sélectionne des cellules entières, indépendamment de la position des bords du cadre dans la grille.
- `GET /api/v1/community/map/filters` liste les catégories d’opérateurs publiables en considérant leurs contributions admissibles à l’échelle de la carte. Les filtres restent soumis aux seuils de chaque zone. Les libellés viennent de codes réseau publics ou de la catégorie « Opérateur inconnu ».
- `PUT /api/v1/community/thresholds` requiert la session Web de l’administrateur et attend les quatre valeurs entières `unfiltered`, `operator`, `period` et `operatorPeriod`, de 1 à 1000. Le filtre croisé applique au minimum les deux seuils individuels concernés. L’administrateur est désigné par l’UUID de son compte existant dans `NM_COMMUNITY_ADMIN_ACCOUNT_ID`, laissé vide lorsqu’aucune administration Web de ces seuils n’est prévue.

Le taux est la moyenne des taux d’interruption par appareil identifié, calculés sur sa seule durée observée. Une revisite compte pour un seul trajet dans la récurrence de la zone. Les seuils comptent les comptes distincts après application des filtres. Les cellules de moins de trois comptes ou de trois trajets portent un indicateur de faible fiabilité. Un seuil de publication à un compte autorise des agrégats issus d’une seule personne et facilite les inférences sur des zones peu fréquentées.

La carte et ses facettes requièrent un accès communautaire actif y compris avec un jeton personnel. Le serveur renvoie des cellules agrégées sans tracés, identifiants, profils ni événements individuels et interdit la mise en cache de ces réponses. La migration SQLite ajoute seulement les tables d’accord et de seuils. Un retour à V0.3.2 garde la base active, les comptes et les nouveaux trajets.

## Comparaison V0.5.0

`GET /api/v1/compare/filters` indique les appareils et les opérateurs du compte ainsi que son accès à la référence communautaire. `GET /api/v1/compare/map` requiert un `deviceId` du compte. Avec `mode=personal`, `referenceDeviceId` désigne un autre appareil du même compte. Avec `mode=community`, la référence n’inclut que les contributions admissibles des autres comptes et le demandeur doit lui-même avoir un accès communautaire actif, y compris avec un jeton personnel. Les deux routes nécessitent une authentification.

Les deux côtés sont comparés sur une même période, par défaut les 90 derniers jours UTC, aujourd’hui inclus. Les bornes explicites sont des minuits UTC. `fromMs` est inclusif et `toMs` est exclusif. Le calcul ne se replie pas sur des mesures plus anciennes. Les paramètres `bbox` et `resolution` déterminent les cellules affichées. La synthèse porte sur ces cellules. `operator` sélectionne les observations du téléphone étudié par code réseau.

Pour chaque zone et chaque opérateur connu, le taux de référence est la moyenne des taux des appareils de référence. Le temps de coupure attendu est la somme des durées comparables du téléphone multipliées par leur taux de référence. L’écart signé soustrait le temps attendu du temps coupé sur les mêmes observations. Les points de pourcentage et les minutes par heure utilisent la durée comparable. La couverture rapporte cette durée à tout le temps observé. La réponse isole le temps d’opérateur inconnu et les coupures hors comparaison.

La référence communautaire exclut le compte entier avant tout calcul, y compris le décompte des comptes distincts. Chaque référence de zone et d’opérateur applique les seuils de publication. Une période explicite différente de la période par défaut applique aussi le seuil croisé. Les groupes de modèles et le contexte d’autres opérateurs respectent leurs seuils séparément. Les autres opérateurs servent uniquement de contexte. Les noms de modèles, identités, tracés, trajets et observations des autres comptes ne figurent pas dans les réponses.

## Qualité privée et performance relative V0.6.0

Sur la carte privée, `quality=1` enrichit chaque cellule de `GET /api/v1/map` et le détail `GET /api/v1/map/cell`. La note sur 100 est calculée séparément pour chaque téléphone identifié dans la zone, puis les téléphones ont le même poids. Les relevés sans appareil restent dans les durées de la carte privée. Ils ne servent pas au calcul de la note par téléphone.

La disponibilité est la part du temps observé sans coupure. Elle multiplie la moyenne du débit (50 %), de la latence au repos (30 %) et de la stabilité (20 %). Pour le débit, le sous-score de chaque sens suit `100 × ln(1 + débit) / ln(1 + cible)`, plafonné à 100. Les cibles sont 50 Mbit/s en réception et 10 Mbit/s en envoi. Les deux sens disponibles ont le même poids. La latence vaut 100 jusqu’à 30 ms et décroît logarithmiquement jusqu’à 0 à 300 ms. La stabilité vaut `100 / (1 + coupures par heure observée / 6)` à partir de 60 secondes observées. Un épisode continu compte une seule fois dans une cellule par trajet, même si son tracé y revient.

Les poids sont renormalisés sur les composantes disponibles. La note est indiquée comme partielle quand une composante ou un sens du débit manque. Avec la disponibilité seule, la note partielle vaut la disponibilité en pourcentage. Une cellule entièrement coupée vaut 0. Sans observation attribuable, la note est indisponible.

Les débits utilisent des mesures effectives. En réception, les variations de compteurs reçus après l’échauffement et synchronisées entre flux sont privilégiées, sinon une phase complète localisable peut être utilisée. En envoi, il faut les octets acquittés par le NUC. Une mesure n’est affichée qu’à une résolution où toute sa fenêtre repose dans une même cellule, avec observations et GPS continus. La latence utilise seulement les sondes réussies vers le NUC au repos. Un débit manquant peut être estimé d’après une mesure directe d’une cellule voisine, à moins de 1 km, issue du même téléphone et du même opérateur connu dans la période filtrée. La recherche priorise le même trajet dans les 30 minutes, puis un autre trajet dans les sept jours. Le site marque chaque sens estimé. La disponibilité et la latence ne sont pas estimées.

Les anciennes archives sont indexées en arrière-plan sans modifier leur contenu. Une archive sans mesures étayées ou localisables conserve une note partielle. Une mesure peut disparaître au zoom rapproché si sa fenêtre couvre plusieurs cellules.

La comparaison communautaire ajoute `performancePercentile`. Dans chaque zone et chez le même opérateur, elle compte les appareils de référence ayant plus de coupures que le téléphone étudié, et attribue un demi-point par appareil à égalité de taux. Le percentile est cette proportion exprimée sur 100, pondérée dans la synthèse par les durées personnelles comparables. Le compte étudié est exclu avant le seuil de publication et le calcul. Le percentile est indisponible pour la comparaison privée et pour les portions sans référence admissible.
### Diagnostic V0.7.0

La comparaison inclut un diagnostic des cellules visibles, pour le téléphone et les filtres actifs. Il indique le temps comparable, la couverture et le temps observé sans référence. Avec une référence admissible, les zones sont classées par excès positif de temps coupé sur les seules mesures comparables. Le mode privé, disponible en omettant `referenceDeviceId`, classe les coupures observées par durée, puis par nombre de trajets touchés. Il indique les trajets touchés sur les trajets distincts, revisites dédupliquées. La liste montre au plus douze zones et les données sans référence ne produisent aucun jugement communautaire.

### Chaîne de livraison NUC

En C2, synchroniser les seuls fichiers du lot vers le worktree `dev` par flux tar SSH. Depuis `~/Stack/network-mapper-dev`, `bash nuc-release.sh build` fige les empreintes, compile et lance le projet d’essai. L’empreinte de référence est celle de `out/source.sha256`. En C3, `bash nuc-release.sh tests` et `bash nuc-release.sh scratch` exécutent la suite Go et la régression SQLite à 20 000 intervalles. Valider aussi les parcours navigateur sur la démo.

Après feu vert C4, committer les seuls fichiers du lot sur `dev`. En C5, `bash nuc-release.sh deploy VERSION COMMIT_DEV SHA256_MANIFESTE` vérifie l’empreinte et les worktrees, remplace atomiquement le point de retour, avance `main` par `git merge --ff-only` au même commit, puis bascule le conteneur. Le tag Git suit les contrôles HTTPS. En cas d’échec de la bascule, le script réactive le Compose et l’image précédents. Les images courante et précédente conservent leurs tags Docker.

En C6, `bash nuc-release.sh check VERSION` vérifie HTTPS et la sauvegarde. Comparer les compteurs métier et vérifier les ressources publiques. Enfin, `bash nuc-release.sh stop-dev` arrête l’application de test. Le worktree, les fixtures et le cache restent disponibles pour le lot suivant.

### Pistes de diagnostic V0.7.1

La comparaison communautaire ajoute une piste à la synthèse et à chaque zone. Elle utilise les mesures des 90 derniers jours UTC dans la période sélectionnée et ne modifie pas les statistiques descriptives historiques. Le compte étudié est exclu entièrement avant tout seuil. Les groupes anonymes sont examinés dans l’ordre suivant : même modèle et opérateur, autres modèles du même opérateur, même modèle sur d’autres réseaux, puis ensemble des autres réseaux en contexte. Chaque groupe applique le seuil de comptes distincts et pondère les appareils à parts égales.

Les segments sont rapprochés par tranches horaires UTC de quatre heures et par mouvement estimé. Sous 1 m/s, un segment est considéré immobile. À partir de 2 m/s et de 5 mètres de déplacement, la direction est répartie en quatre secteurs. Entre ces cas, le mouvement est incertain et le segment ne départage pas les pistes. Cette approximation issue du GPS ne vérifie ni le sens de circulation ni l’état du trafic.

Pour une cible avec au moins 20 % de coupure, un écart d’au moins 15 points face aux deux groupes du même réseau suggère une différence propre au téléphone. Si le même modèle et la cible dépassent tous deux les autres modèles d’au moins 15 points, avec au moins 20 % de coupure, la piste concerne le modèle. Des groupes du même réseau à au moins 20 %, chacun au moins 15 points au-dessus du même modèle ailleurs, suggèrent une différence liée à l’opérateur. Si les groupes du même réseau, le même modèle ailleurs et l’ensemble des autres réseaux dépassent ensemble 20 %, la piste concerne la couverture locale. Une piste doit couvrir au moins 60 % de la durée rapprochée. Les autres cas restent indécidables. Ces constats n’établissent aucune panne matérielle ni cause certaine.

### Confiance des pistes V0.7.2

Les éléments qui soutiennent la piste retenue et les réserves apparaissent dans la synthèse et le détail des zones. Les jours UTC, trajets et comptes indépendants du résultat sont dédupliqués à travers les cellules et les fenêtres comparables. Ils proviennent des groupes admissibles effectivement utilisés pour la piste. En cas de résultat indécidable, la synthèse compte les sources admissibles impliquées dans l’examen des pistes. Les comptes, trajets et jours privés du téléphone étudié restent hors des compteurs de référence.

Une piste étayée par au moins 60 % du temps rapproché commence avec une confiance faible. La confiance devient modérée avec au moins 75 % d’accord, 180 secondes soutenant la piste, trois jours UTC de référence, six trajets et trois comptes indépendants. Elle devient élevée avec au moins 85 %, 600 secondes, sept jours UTC, quatorze trajets et cinq comptes indépendants. Une confiance modérée exige aussi au moins deux trajets personnels sur deux jours où la piste se retrouve séparément. Une confiance élevée en exige trois sur trois jours. La réserve correspondante s’affiche si cette récurrence abaisse le niveau.

Les données indécidables ne reçoivent aucun niveau de confiance. La fenêtre rétrospective reste de 90 jours, les groupes restent soumis aux seuils et le compte étudié est exclu. Les seuils de confiance sont un calibrage initial vérifié sur données synthétiques. La copie isolée de production ne contenait aucune référence indépendante admissible, ce qui permet de vérifier l’absence de conclusion, mais pas de calibrer un niveau positif sur les données réelles.

## Itinéraires privés V0.8.0

La page Itinéraires organise les trajets du compte. Un trajet achevé et géographiquement exploitable peut former un groupe à lui seul. Un itinéraire garde un identifiant stable pendant la vie de ses groupes et de leurs membres. Le sens aller correspond au sens du premier trajet affecté au groupe. Le sens retour correspond à une géométrie proche suivie en sens inverse. Une suppression retire l’association en même temps que le trajet. Le groupe disparaît quand son dernier trajet est supprimé.

Le serveur réduit les déplacements GPS inférieurs à 15 m avant de rééchantillonner les traces en 48 positions équidistantes. Il compare les deux extrémités à 200 m près, les distances totales avec un rapport maximal de 1,25, puis les écarts entre positions correspondantes (90e percentile à 150 m, maximum à 350 m). Le résultat ne dépend pas d’une vitesse constante. Les traces de moins de 500 m, les boucles dont les deux extrémités sont à 200 m ou moins et les enregistrements interrompus restent dans l’historique sans regroupement. La couverture GPS doit représenter environ 85 % de la durée, avec une tolérance de dix secondes. Une lacune entre 30 et 45 secondes peut être conservée pour le rapprochement si la relocalisation est à 150 m ou moins et si le total des lacunes reste limité. Les sauts GPS et les lacunes importantes écartent la trace. Ces règles ne changent ni les positions des archives ni le calcul des mesures réseau.

`GET /api/v1/itineraries` et `GET /api/v1/itineraries/{id}` utilisent l’identité authentifiée, `deviceId`, `fromMs` inclusif et `toMs` exclusif, ainsi que `offset` et `limit`. Sans filtre, tout l’historique est accessible. Le détail permet un filtre `direction=forward|reverse`. Les aperçus comptent au plus 48 positions par sens. Ils proviennent d’un trajet filtré du groupe. Aucun compte tiers n’est utilisé.

### Corrections privées V0.8.1

La page permet de renommer un itinéraire, fusionner deux groupes, séparer une sélection de trajets et réaffecter des trajets, y compris depuis le catalogue des non classés. Une affectation manuelle peut indiquer Aller ou Retour et reste possible sans tracé affichable. Une fusion peut inverser tous les sens du groupe déplacé avant de les rattacher au groupe de destination. Une séparation conserve au moins un trajet dans le groupe source. Les groupes vides sont retirés.

`GET /api/v1/itineraries/unassigned` reçoit les filtres et la pagination de la liste. Les réponses de cette route, de la liste et du détail portent une révision du catalogue du compte. Le serveur vérifie cette révision et l’appartenance de chaque trajet et groupe avant d’appliquer `POST /api/v1/itineraries/actions`. Cette route réserve les actions à une session Web et accepte de 1 à 100 trajets par lot pour les affectations. Une révision périmée retourne HTTP 409 et laisse le catalogue intact. Les noms peuvent être effacés et sont limités à 80 caractères.

Les corrections portent sur les associations, les sens et les noms dans des tables privées du compte. Les archives, les événements et les calculs réseau ne sont pas réécrits. Une synchronisation idempotente, un recalcul de projection et un redémarrage conservent les corrections avec le même identifiant de trajet.

### Comparaison des passages V0.8.2

`GET /api/v1/itineraries/{id}/comparison` compare deux ensembles de passages de cet itinéraire. Les quatre bornes Unix en millisecondes `fromMs`, `toMs`, `referenceFromMs`, `referenceToMs` sont requises. Le début du trajet détermine la période : la borne de début est incluse, la borne de fin exclue. Les mesures du passage restent entières. `direction` s’applique aux deux périodes. La référence hérite du filtre `deviceId` si `referenceDeviceId` est omis. Les périodes peuvent être identiques pour comparer deux appareils.

Le taux cumulé est la durée hors ligne divisée par le temps observé. Dans la moyenne par trajet, tous les passages avec observations ont le même poids. Par exemple, 10 secondes entièrement coupées et 90 secondes entièrement en ligne donnent 10 % au cumul et 50 % en moyenne par trajet. Le temps sans observation et les trajets qui en comportent sont indiqués séparément. La fréquence utilise les heures réellement observées. La médiane est la valeur centrale ou la moyenne des deux valeurs centrales, et le P95 le rang supérieur de 95 % des durées de coupure. Ils restent indisponibles si aucune coupure n’a été observée.

Le calcul utilise les interruptions enregistrées pour tout le trajet, indépendamment du nombre de segments GPS. Les intervalles qui se touchent ou se recouvrent sont fusionnés. Une interruption ne compte qu’une fois, et son rétablissement aussi, uniquement si un retour avait été confirmé dans le trajet. Les passages avec coupures et sans information historique de rétablissement sont comptés séparément.

## Portabilité Web privée V0.8.3

La portabilité importe et exporte les archives ZIP Network Mapper v1, compatibles avec Android. Un lot contient jusqu’à 2 048 trajets achevés ou interrompus, au plus 4 096 entrées, 256 Mio compressés et 512 Mio décompressés. Les plafonds Android de métadonnées, d’observations et de taille d’un enregistrement CSV restent applicables. Les transferts utilisent des fichiers temporaires privés. Le traitement lit un trajet à la fois et efface les temporaires en fin d’opération.

- `POST /api/v1/portability/preview` examine un ZIP envoyé en `application/zip`. Il indique les trajets nouveaux, déjà présents à l’identique, conflictuels ou supprimés définitivement et propose les rattachements.
- `POST /api/v1/portability/import` reçoit le ZIP dans le champ multipart `archive` et les rattachements optionnels dans `assignments`, un objet JSON de la forme `{"uuid":"id-appareil"}` ou `{"uuid":null}`. Un choix explicite prévaut. Si un modèle correspond à un appareil connu sans identifiant d’installation reconnu, le choix de l’appareil ou la confirmation « sans appareil » est obligatoire. Les UUID déjà présents à l’identique sont conservés. Une archive incomplète ou un trajet en conflit ou définitivement supprimé bloque le lot entier.
- `POST /api/v1/portability/export` reçoit `{"uuids":[...]}` et envoie un ZIP pour la sélection. Les dossiers `session-N` et les identifiants source des métadonnées sont renumérotés. Les UUID, profils, observations et empreintes logiques sont conservés. Le ZIP est terminé et validé avant l’envoi.
- `GET /api/v1/portability/devices` liste les appareils connus du compte. `PATCH /api/v1/portability/trips/{uuid}/device` reçoit `{"deviceId":"id-appareil"}` ou `{"deviceId":null}`. Les écritures et transferts exigent une session Web et son en-tête anti-CSRF.

L’export Web renseigne `installationId` en dehors du profil, donc en dehors de l’empreinte de synchronisation. À l’import, ce champ propose automatiquement l’appareil seulement s’il est déjà connu du compte. Les archives Android v1 sans identifiant exploitable suivent la règle du modèle ou restent sans appareil. Un trajet sans appareil est consultable dans l’historique privé et exclu de la restauration par appareil, des comparaisons par appareil et de la contribution communautaire.

Modifier le rattachement avance la révision de synchronisation et invalide les projections calculées pour l’ancien appareil. Le serveur les reconstruit après validation du nouveau rattachement. Le digest, les observations, l’archive source et les corrections d’itinéraire sont conservés. Le changement ne supprime aucune copie Android et n’émet aucune tombstone : une copie existante peut rester sur l’ancien téléphone, tandis que la restauration serveur suit le nouveau rattachement.

Le service Network Mapper accorde jusqu’à cinq minutes aux en-têtes de réponse du proxy pour les opérations de portabilité. Le contrôle `bash nuc-release.sh proxy-check 0.8.3 5m` vérifie le Compose candidat avant la bascule. Pour la première bascule de ce réglage, ajouter `5m` à la commande `deploy`. Le Compose de retour conserve le délai précédent avec son image.

## Inscription Web V0.9.0

L’inscription est fermée par défaut sur une nouvelle base et après migration. Le réglage est conservé en base. Le compte administrateur déjà configuré dans `NM_COMMUNITY_ADMIN_ACCOUNT_ID` peut choisir le mode fermé, sur invitation ou ouvert depuis une session Web. Un jeton d’API ne donne pas accès à ces réglages.

- `GET /api/v1/auth/registration` annonce le mode public. `POST /api/v1/auth/register` reçoit `username`, `password` et éventuellement `invitation`, avec l’en-tête Web habituel. Une inscription réussie crée un compte privé et renvoie son identifiant. L’utilisateur se connecte ensuite. Les nouveaux comptes ne reçoivent aucun droit administratif, jeton ou accord communautaire.
- `GET /api/v1/admin/registration` et `PUT /api/v1/admin/registration` lisent ou modifient `{mode}`, avec `closed`, `invite` ou `open`.
- `POST /api/v1/admin/invitations` reçoit `expiresInHours` entre 1 et 720 et renvoie le code une seule fois. `GET /api/v1/admin/invitations` liste les dates de création, expiration, utilisation et révocation, avec pagination. `DELETE /api/v1/admin/invitations/{id}` révoque un code inutilisé. L’empreinte seule est enregistrée. Les codes ne sont consommés qu’en mode sur invitation.

La politique de nom et de mot de passe est celle de la CLI existante. Le nom comporte de 3 à 48 caractères ASCII parmi lettres, chiffres, points, tirets et soulignés. Le mot de passe comporte de 12 à 1 024 octets. La création du compte et la consommation du code partagent une transaction. Un nom indisponible, un échec d’inscription ou un code expiré ne consomment rien. L’inscription dispose d’un quota séparé de la connexion et partage le plafond de calcul des mots de passe. La commande administrative `create-user` et les comptes existants restent disponibles.

## Suspension de la participation V0.9.1

Le retrait complet enlève toutes les mesures du partage. La suspension retire
immédiatement l’accès aux agrégats communautaires, y compris via les jetons,
et laisse uniquement les mesures déjà admissibles au moment de la décision.
La base privée, les jetons et la synchronisation restent utilisables. Reprendre
la participation rend à nouveau admissibles toutes les mesures répondant aux
critères habituels.

`PUT /api/v1/community/settings` accepte `{"action":"suspend"}`,
`{"action":"withdraw"}` ou `{"action":"enable"}`. Le formulaire historique
`{"enabled":true|false}` reste accepté seul et correspond à activer ou retirer
entièrement. Le réglage exige toujours une session Web. La réponse contient
`participation`, valant `active`, `suspended` ou `off`, et
`suspendedAtMs`, un instant UTC en millisecondes ou `null`.

Le gel enregistre une fois l’instant serveur et les trajets déjà projetés avec
leur révision de rattachement. Un segment qui se termine après cet instant est
écarté intégralement. Un import ultérieur, même antidaté, ou un changement de
rattachement ne rejoint pas ce gel. La suppression retire le trajet du gel. Les
règles de publication et les seuils restent appliqués à chaque filtre ou
sous-groupe. Un résultat calculé pendant une modification du partage est
invalidé si la modification a déjà pris effet à la publication. Le retour à
V0.9.0 ignore le gel et garde l’accès du compte fermé. Toute nouvelle
activation, y compris via V0.9.0, efface le gel.

Une zone rare ou des filtres très précis peuvent isoler un petit nombre de
contributions. Croiser plusieurs résultats, ou les comparer avant et après le
retrait d’une contribution, peut aider à déduire certaines mesures. Ce risque
subsiste malgré l’agrégation et les seuils configurés.

## Identité d’appareil et profil Android V0.9.2

L’en-tête `X-Device-Id` garde l’UUID local de l’installation Android. Si cet
UUID est déjà connu dans le compte, le serveur retrouve l’identité historique.
Une installation inconnue attend la décision explicite de la personne dans
Android. Elle peut créer un appareil distinct ou rattacher cette installation à
un appareil déjà enregistré dans ce compte. Deux modèles identiques restent
deux appareils distincts, sauf choix de rattachement. L’alias est définitif pour
cette installation. Il ne déplace ni les trajets ni les révisions existantes.
Le serveur utilise l’identité canonique pour les envois, restaurations,
manifestes et l’identification des imports. La décision ne lance aucune
synchronisation. Un ancien client sans ce parcours conserve la portée de son
UUID existant et peut continuer à envoyer ses trajets.

`GET /api/v1/devices/resolve` donne l’identité canonique ou `null` et la liste
`devices` du compte. `PUT /api/v1/devices/resolve` avec `deviceId:null` crée
l’identité à partir de l’installation et avec un UUID explicite choisit un
appareil du compte. Le corps inclut `profile`. Un UUID appartient à un compte
dans ce contexte, et un rattachement existant ne peut pas être écrasé (409).
`GET /api/v1/devices` renvoie la liste privée, y compris les appareils déjà
présents dans les trajets avant la migration.

Le profil contient le fabricant, le modèle, la version Android, la première
installation connue de l’application, et le temps écoulé depuis le dernier
redémarrage avec l’heure du relevé. La première mesure connue est la date du
plus ancien trajet conservé et rattaché à cet appareil. Les champs
indisponibles restent inconnus. Android ne collecte aucun identifiant matériel.
L’âge réel du téléphone et la date de réinitialisation restent inconnus. Les
profils ne figurent pas dans les résultats communautaires.

Le catalogue local indique la commercialisation sur le marché de la source
et n’interroge aucun service externe pour identifier un appareil. Une entrée
absente signifie que sa date de sortie est inconnue dans ce catalogue.

- Galaxy S21 FE 5G (CH), 4 janvier 2022, modèles SM-G990B et SM-G990B/DS.
  [Identification Samsung Suisse](https://www.samsung.com/ch_fr/support/model/SM-G990BLGDEUC/) · [Date Samsung Suisse](https://news.samsung.com/ch_fr/le-nouveau-s21-fe-5g-allie-performance-appareil-photo-et-design)
- Pixel 8 et Pixel 8 Pro (FR), 12 octobre 2023. [Date Google France](https://blog.google/intl/fr-fr/nouveautes-produits/appareils-services/pixel-8-pixel-8-pro/)
- Pixel 9 et Pixel 9 Pro XL (FR), 22 août 2024. [Date Google France](https://blog.google/intl/fr-fr/nouveautes-produits/telephones-pixel-9-meilleur-ia-google/)

## Aperçu de restauration V0.9.3

Pour un trajet clôturé conservé sur le serveur, le manifeste de
synchronisation v1 peut inclure `archiveBytes`, la taille exacte du ZIP
d’origine en octets. Le champ est
omis pour une archive absente ou dont les blocs sont incohérents, et pour
toute suppression. Le serveur calcule la taille depuis les blocs existants,
sans reconstruire le ZIP ni modifier la base. Le champ facultatif
`unpackedBytes` correspond à la somme des tailles décompressées des deux
entrées du ZIP. Le serveur lit uniquement les portions nécessaires du
répertoire central, dans la même transaction en lecture seule. Si cette
lecture échoue, seule cette taille reste inconnue.

L’aperçu Android parcourt les pages à partir de `since=0` et sélectionne les
trajets déjà présents sur ce serveur pour l’appareil de l’installation
rattachée, mais manquants sur le téléphone. La taille totale est inconnue si
la taille d’une archive sélectionnée est indisponible. La somme des tailles
connues fournit alors un minimum. La restauration seule télécharge uniquement
les archives sélectionnées après confirmation. Le manifeste, sa pagination
et le traitement des suppressions lors des synchronisations habituelles
conservent leur contrat.

## Fenêtres de réception de débit montant V0.10.0

La réponse de `POST /v1/upload` garde les compteurs historiques du flux et
ajoute `receiveWindowsAvailable` et `receiveWindows`. Le tableau contient
des objets `{offsetNs,durationNs,receivedBytes}` :

- `offsetNs` est le début de la fenêtre, en nanosecondes monotones depuis la
  lecture du premier bloc de ce flux sur le NUC. La première fenêtre commence
  à la fin de l’échauffement.
- `durationNs` représente une seconde pour une fenêtre entière et la durée
  effective pour la dernière fenêtre partielle. Un bloc exactement à la
  borne droite est compté dans la fenêtre qui se termine. Un bloc exactement
  à la fin de l’échauffement peut être représenté par une fenêtre de durée
  nulle si aucun autre octet n’est ensuite reçu.
- `receivedBytes` compte les octets réellement lus, au moment où la lecture
  du bloc se termine. Un zéro signale une fenêtre écoulée entre la fin de
  l’échauffement et un bloc ultérieur, sans lecture d’octet dans cette fenêtre.
  Après le dernier bloc ou avant la fin de l’échauffement, la série ne fournit
  aucune valeur. `complete` garde le sens historique (fin normale du corps).

Chaque série disponible comporte au plus 20 fenêtres. Les sommes des octets
et des durées sont égales à `measuredBytes` et `measuredDurationNs`. Si un
retard exceptionnel de planification rend le relevé hors limite, le serveur
envoie `receiveWindowsAvailable:false`, un tableau vide et les compteurs
historiques intacts. Les anciens clients peuvent ignorer ces champs.
Ces temps relatifs ne donnent ni heure absolue ni position GPS et ne
constituent pas une preuve d’alignement avec l’horloge Android.

## Localisation des fenêtres de débit V0.10.1

Le ZIP v1 conserve ses deux fichiers et l’algorithme de digest canonique. Sur un événement
`throughput`, le tableau facultatif `localizedWindows` indique que le client
a évalué la localisation. Un tableau vide ou une preuve invalide laisse le
débit de cette phase inconnu. Les anciens événements sans le champ conservent
leur lecture historique. La carte ne cumule jamais cette preuve avec les ticks
ou le débit moyen de la même phase.

Chaque entrée fournit une enveloppe monotone Android
`{startElapsedNanos,endElapsedNanos,receivedBytes,streamCount,accuracyMeters,flows}`.
Chaque élément de `flows` donne `streamId`, `windowIndex` dans les
`receiveWindows` du flux original et les bornes nominales
`startElapsedNanos,endElapsedNanos`. Les coordonnées Android facultatives
servent au diagnostic. Le serveur vérifie les bornes et les octets à partir
des séries d’origine. En montant, l’origine NUC est bornée par le premier
envoi et l’instant de réception de l’accusé diminué de la durée NUC. Aucun
rapprochement ne compare deux horloges civiles. Une seconde entière peut
être utilisée si tous les flux se recouvrent nominalement sur au moins
750 ms, avec une incertitude d’origine montante d’au plus une seconde.
Le débit additionne les taux des secondes entières, calculés d’après les
octets réellement reçus. Zéro reste une mesure valide.

Une fenêtre exige une observation continue en ligne, un PLMN stable et
des positions GPS fraîches encadrantes avec une précision comprise entre
0 exclu et 50 m. Le serveur contrôle toute l’enveloppe temporelle et élargit
la trace par la moins bonne des précisions. Le résultat est utilisé dans la
cellule uniquement si l’enveloppe spatiale y tient à la résolution demandée.
Un passage entre deux cellules peut être exploitable à un zoom plus large.

Chaque fenêtre retenue pèse une seconde dans la qualité, indépendamment de
la largeur de l’enveloppe d’incertitude. Les bornes temporelles nominales et
l’enveloppe GPS de la projection permettent de rapprocher un autre indicateur
sur la même portion lors d’une future calibration. Les formules de score
actuelles sont conservées.

## Calibration du débit descendant V0.10.2

Lorsqu’une zone manque de mesure de réception, la carte prend la médiane
des échantillons observés dans les huit cellules voisines admissibles.
Elle utilise en priorité les échantillons du même trajet à 30 minutes au
plus. Si ce niveau est vide, elle utilise les autres trajets du même
appareil à sept jours au plus. Les candidats se trouvent à 1 km au plus
et partagent un PLMN connu et une période filtrée. Chaque échantillon
compte une fois, même quand plusieurs portions cibles l’admettent. Les
estimations précédentes ne fournissent jamais de candidats. Pour
l’envoi, le choix du voisin le plus proche reste en vigueur. Les seuils,
les courbes et les pondérations du score sont identiques à V0.10.1.

### Mesures reproductibles

Depuis le dossier serveur, exécuter `python3 tests/quality-oracle.py
/chemin/vers/une-copie-sqlite-coherente`. Le script ouvre une sauvegarde
hors ligne en lecture seule et affiche des résultats agrégés. Il masque
la cellule cible et exclut, dans le même trajet, les mesures à moins de
21 secondes susceptibles de provenir de la même phase. Les courbes
utilisées pour comparer les estimateurs sont celles du produit.

Sur une sauvegarde de 25 trajets, l’erreur est mesurée sur les paires où
un échantillon voisin est disponible.

| Zoom | Paires DL | Erreur moyenne composante DL /100 | Erreur médiane Mbit/s |
| --- | ---: | ---: | ---: |
| 15 | 2 749 | 5,97 → 4,79 | 102,32 → 101,96 |
| 17 | 2 551 | 5,33 → 4,46 | 102,78 → 100,87 |
| 19 | 1 660 | 6,34 → 4,80 | 115,90 → 112,46 |

Sur le tiers temporel le plus récent, la composante passe de 3,40 à
2,03, de 4,45 à 2,29 et de 4,50 à 3,81 selon le zoom. En limitant les
candidats aux mesures strictement antérieures, le gain de composante
subsiste (3,68 → 2,61, 4,73 → 3,82 et 4,13 → 4,03), tandis qu’au zoom
15 l’erreur médiane brute augmente de 144,64 à 164,50 Mbit/s. Ce
rééchantillonnage est biaisé par un seul appareil, des trajets répétés et
la saturation des courbes. Les paires d’envoi sont peu nombreuses
(63, 67 et 39) et ne montrent aucun gain de composante.

Limiter le rayon à 300 m supprime toutes les paires au zoom 15. Réduire
les âges à 15 minutes et trois jours ramène les paires DL à 2 597,
2 265 et 1 395 sans avantage systématique. Pour le signal, le 95e
centile d’ancienneté est de 541 s. Le contrôle exige un relevé de trois
secondes au plus, un opérateur connu et la même technologie radio. Le
filtre de différence de 15 dB ne donne pas de gain stable sur la
composante DL (4,57 → 4,68, 3,60 → 3,66 et 4,32 → 4,23 sur les paires
concernées). Le signal n’entre pas dans l’estimation V0.10.2.

Sur trois cadrages privés de 21 × 21 cellules à ces zooms, les deux versions
ont fourni le même nombre de zones avec une réception (41, 31, 32), dont le
même nombre estimé (7, 9, 17). Les requêtes chaudes sur un conteneur d’essai
limité à 0,75 cœur ont pris environ 1 à 1,2 s dans les deux versions
(huit appels par cadrage et version).

## Localités des itinéraires V0.10.2

Le serveur résout les extrémités d’itinéraires privés à l’aide d’un
catalogue embarqué. Les localités officielles suisses et
liechtensteinoises utilisent les périmètres © swisstopo, simplifiés
topologiquement à 10 m. Le repli GeoNames indique une proximité jusqu’à
5 km à partir d’un relevé filtré et quantifié. Une extrémité sans position
ou sans localité suffisamment proche reste inconnue. Aucun envoi de
coordonnées à un service externe. Le texte choisi manuellement pour un
itinéraire reste prioritaire.

Sur la copie privée d’essai, les 28 extrémités des 14 itinéraires ont trouvé
un périmètre officiel dans un conteneur coupé du réseau.

Les fichiers sources et leurs empreintes sont épinglés dans
`app/tools/import-itinerary-localities.py` pour reproduire le catalogue.
[Répertoire officiel © swisstopo](https://www.swisstopo.admin.ch/en/official-directory-of-towns-and-cities) ·
[Données GeoNames](https://www.geonames.org/export/) ·
[Licence GeoNames CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)

## Confidentialité et confirmation des seuils V0.10.3

La [politique de confidentialité](../docs/politique-confidentialite.md) est
accessible publiquement sur `GET /confidentialite`, sous le même préfixe que
le site. La page embarquée ne consulte ni les cartes ni les données du compte.
Le chemin technique `/assets/confidentialite.html` redirige vers la page
canonique. Sous un préfixe tel que `/journal`, vérifier que
`/journal/confidentialite` répond directement et qu’un accès à
`/journal/assets/confidentialite.html` redirige vers
`/journal/confidentialite`. Les liens de retour et les ressources de la page
doivent rester sous `/journal/`.

La nouvelle interface lit les quatre seuils de publication et les présente
avant l’activation. Les catégories couvrent l’absence de filtre, l’opérateur,
la période et le croisement opérateur-période. Le seuil croisé effectif est
au moins aussi strict que les deux seuils simples. Un seuil compte des
comptes contributeurs distincts après application des filtres choisis.
La politique décrit les risques résiduels quand les observations sont rares.

Lors de l’activation, l’interface transmet
`{"action":"enable","expectedThresholds":{"unfiltered":1,"operator":1,"period":1,"operatorPeriod":1}}`.
Les valeurs ci-dessus illustrent la forme du document. La comparaison utilise
les quatre valeurs effectivement affichées. Le serveur compare ces seuils
avec les valeurs actuelles dans la transaction de participation. Un changement
renvoie `409` et la participation reste dans son état précédent. La nouvelle
interface demande alors de consulter les seuils et de confirmer de nouveau.
Un compte déjà actif conserve son accord. Les anciennes requêtes d’activation
sans instantané restent acceptées pour compatibilité. La suspension et le
retrait n’exigent aucun instantané.

## Comparaison à conditions proches V0.10.4

La durée comparable est déterminée pour chaque portion de la même cellule,
sur le même opérateur identifié et dans le même créneau de quatre heures UTC.
Une portion est découpée aux limites de cellule et de créneau. Le mouvement
utilise le fragment GPS avant découpage, afin de conserver le sens quand
seule une partie du fragment tombe dans la cellule. Les portions
stationnaires se comparent entre elles. En mouvement, un sens est nécessaire
et les quatre directions restent grossières. Les portions lentes ou dont le
sens n’est pas déterminable entrent dans le temps sans contexte comparable.

Pour les portions mobiles au même sens, le milieu de la portion doit tomber
dans la même bande transversale de la cellule. La cellule peut avoir jusqu’à
quatre bandes selon sa largeur, à raison d’environ 50 m au minimum par bande
quand il y en a plusieurs. Ce filtre rapproche des portions locales, sans
déduire le nom d’une voie ni utiliser un identifiant d’itinéraire entre
comptes. Deux trajectoires proches peuvent encore être séparées par une
borne de bande.

La référence utilise un poids égal par appareil dans chaque contexte. Le
temps attendu est ensuite pondéré par la durée comparable du sujet.
L’écart, les points, les minutes par heure et le percentile utilisent ce
même ensemble. La communauté exclut le compte du sujet avant de calculer
chaque seuil de publication par comptes distincts. En privé, seul l’autre
appareil choisi dans le même compte sert de référence. En l’absence de
référence compatible, les durées observées et hors ligne restent affichées.
`withoutMatchingContextMs` compte les portions au PLMN connu sans référence
publiable à ces conditions. Le temps à opérateur inconnu est séparé.

Les groupes chiffrés distinguent même modèle et même opérateur, autres
modèles du même opérateur, même modèle sur d’autres réseaux et tous réseaux.
Les groupes sur d’autres réseaux donnent la durée rapprochable et un taux
de référence à titre informatif. Ils sont exclus du temps attendu, des
écarts et du percentile principal. Tous réseaux exige une référence
publiable dans les deux ensembles de réseaux. Les opérateurs contextuels
affichent un taux pondéré par le temps du sujet.

La confiance d’un groupe décrit le volume et la diversité de références,
indépendamment d’une hypothèse. Elle est basse si moins de trois trajets
ou deux jours soutiennent une portion, ou en communauté si moins de
trois comptes distincts la soutiennent. Elle peut être élevée à partir de
trois jours et six trajets (et de trois comptes en communauté).
Le résumé garde le palier le plus prudent des portions retenues.
Les hypothèses utilisent les mêmes rapprochements, et uniquement les
mesures des 90 derniers jours dans la période demandée.

Exemple de contrôle : sur 50 minutes observées, 40 sont comparables.
Trente minutes donnent 3 minutes hors ligne contre 36 secondes attendues.
Dix minutes donnent 2 minutes hors ligne contre 2 minutes attendues.
Cela fait 5 minutes hors ligne contre 2 min 36 s attendues et un excès de
2 min 24 s. Les dix minutes sans référence ne sont pas imputées à la
comparaison.

Sur une copie privée de 25 trajets et une référence de contrôle dérivée des
projections dans cette copie, les temps médians par requête sont restés
de l’ordre de 1,2 à 1,9 s selon le cadrage et la version (cinq requêtes
chaudes par cadrage, conteneur limité à 0,75 cœur). Le nouveau filtre
réduit la couverture comparable, particulièrement au zoom 19 dans ces
cadrages. La base d’essai ne contient aucune référence communautaire réelle
indépendante. Le contrôle mesure la baisse de couverture et le temps
de réponse dans ce scénario.

## Détails du diagnostic V0.10.5

Les réponses de comparaison contiennent `quality` et `diagnosticDetails`
dans la synthèse et chaque cellule. Ces deux objets concernent exclusivement
l’appareil choisi. Ils couvrent les cellules entières qui intersectent
l’emprise, dans la période et pour l’opérateur filtrés. La performance
relative, le temps perdu et la couverture comparable gardent leur sens.

La qualité absolue utilise les mêmes composants, courbes et coefficients
que la carte de qualité. La synthèse recalcule une note unique à partir des
durées et des mesures de l’emprise. Les débits mesurés sont pondérés par la
durée de la fenêtre. Chaque sonde de latence au repos compte une fois,
indépendamment de son RTT, dans la carte et dans la comparaison. Si aucune
mesure directe n’est disponible pour un débit, l’estimation peut utiliser des
cellules compatibles et est indiquée comme telle. Une emprise entièrement
hors ligne obtient une note de zéro si elle contient du temps observé.

Les coupures sont comptées par épisode distinct et par trajet. Le calcul
additionne l’union des fractions observées dans les cellules sélectionnées.
Une coupure qui traverse plusieurs cellules ou revient dans l’une d’elles
n’est comptée qu’une fois dans la synthèse. La médiane et le P95 portent sur
ces durées visibles. Le P95 utilise le rang supérieur puis un arrondi à la
milliseconde. La fréquence est fournie à partir de 60 s observées. La part
des trajets touchés compte les trajets distincts dont une portion observée
dans l’emprise est hors ligne.

Une reprise exige une preuve archivée de retour en ligne, une position GPS
fiable et une portion visible de l’incident correspondant. Les limites de
la vue ou de la période ne créent aucune reprise. Le signal est la médiane
des valeurs dBm dont l’âge ne dépasse pas trois secondes. L’indexation exige
un opérateur stable et des positions GPS de précision connue (0 exclu à
50 m) au moment de la mesure. Les mesures absentes restent inconnues.

Le nouvel index dérivé reprend les ZIP existants en arrière-plan. Les
archives, les associations de groupes et les choix de partage restent
inchangés. Un rattachement invalide les détails dérivés et déclenche leur
reconstruction. Le contrôle `tests/diagnostic-oracle.py` compare les
agrégats sur une copie SQLite cohérente hors réseau. Voir
[les tests du serveur](tests/README.md).

Sur la copie isolée des 25 trajets, la reconstruction a pris 41 s à
0,75 cœur. La vue monde sans filtre a donné 518 coupures distinctes,
une médiane de 15,0 s, un P95 de 70,7 s et une latence moyenne au repos
de 279,17 ms. L’oracle indépendant a retrouvé la note absolue de 42,94/100.
Les volumes et les index préexistants ont conservé leurs comptages.

## Deux taux et ancienneté communautaire V0.10.6

Les cellules personnelles et communautaires présentent deux taux. Le champ
historique `rate` est le temps total hors ligne divisé par le temps total
observé. Le champ `meanTripRate` est la moyenne des taux propres à chaque
trajet observé. Un trajet qui repasse dans la zone cumule ses portions
dans cette zone, puis compte une seule fois dans la moyenne. Dans les deux
cas, le serveur calcule d’abord un taux par appareil identifié, puis leur
moyenne à poids égal. La carte personnelle conserve les durées des trajets
sans appareil et leur affiche un taux inconnu. Ils ne donnent aucun poids
aux taux. La carte communautaire les exclut.

La carte communautaire commence par une fenêtre de 90 jours UTC qui se
termine au prochain minuit. Dans chaque zone, si aucun segment admissible
n’est présent après filtrage, elle retient la première fenêtre antérieure
de 90 jours contenant des mesures. Les fenêtres sont demi-ouvertes et
contiguës. Le serveur découpe les portions de chaque zone aux limites de
la fenêtre retenue. Les seuils portent uniquement sur les comptes
contributeurs distincts de cette fenêtre. Une fenêtre sous le seuil masque
la zone, même si une fenêtre plus ancienne franchissait le seuil. Deux
trajets de comptes différents restent distincts en cas d’UUID identique.

Les bornes `windowStartMs` et `windowEndMs` correspondent aux jours UTC
de la fenêtre et servent à afficher une fourchette d’ancienneté. Elles ne
décrivent pas l’heure d’une mesure. Une période explicite sélectionne
uniquement les données demandées, sans repli historique. Une fin de période
explicite laissée ouverte est représentée par `windowEndMs:null`. La
comparaison et les hypothèses n’utilisent pas ce repli.

Le serveur parcourt les portions admissibles sans requête par période et
conserve un seul agrégat de fenêtre par cellule. La vérification des droits,
les révocations, les filtres et les seuils de publication restent en vigueur.

Sur une copie isolée de 25 trajets, la vue du monde pour l’unique appareil
observé affiche 20,6713 % de temps hors ligne et 24,8087 % en moyenne par
trajet, pour 59 140 079 ms observées et 12 225 038 ms hors ligne. Les
131 cellules isolées au zoom 15 comprennent 102 cellules à plusieurs
trajets et 11 cellules où les taux diffèrent de plus de dix points.
Les sommes affichées par cellule sont arrondies à la milliseconde.


## Deux taux dans le diagnostic comparatif V0.10.7

Dans `/api/v1/compare/map`, la synthèse et chaque cellule donnent les deux taux du téléphone choisi dans `diagnosticDetails.rate` et `diagnosticDetails.meanTripRate`. Le cumul divise le temps hors ligne par le temps observé sur le périmètre entier, y compris les portions sans référence. La moyenne calcule le taux de chaque trajet sur ses portions observées réunies, puis donne le même poids à chaque trajet. La valeur JSON `null` indique l’absence de mesure. Un taux numérique de zéro indique des mesures sans coupure.

`referenceRate` et `referenceMeanTripRate` donnent les deux taux de la référence principale sur les seules portions comparables. Dans chaque contexte compatible, les portions d’un trajet sont regroupées par téléphone. Le taux cumulé et la moyenne des taux par trajet sont calculés pour chaque téléphone, puis moyennés avec le même poids par téléphone. Les résultats par contexte sont pondérés par le temps observé du sujet avant l’agrégation sur la vue. Ce calcul s’applique aussi aux quatre groupes publiables et aux lignes `otherOperators`, qui gardent `rate` pour le taux cumulé. La ligne tous réseaux regroupe les portions d’un même trajet même si son opérateur a changé.

Le taux cumulé moyen de référence continue à déterminer le temps attendu et l’écart. Le percentile de performance est le rang du taux personnel parmi les taux cumulés des téléphones de référence, avec une demi-voix par égalité, pondéré par le temps comparable du sujet. Les autres réseaux restent informatifs. Les groupes et opérateurs sont soumis aux mêmes droits, filtres et seuils avant publication.


## Préférences privées et appareils de la carte personnelle V0.11.0

`GET /api/v1/map/preferences` lit les préférences privées du compte. Sans ligne enregistrée, l’indicateur initial est le taux cumulé et les mesures manquantes sont grises. `PUT` reçoit les deux valeurs, `indicator` (`cumulative`, `meanTripRate`, `quality`) et `missingStyle` (`gray`, `transparent`, `hatched`). Il enregistre la paire atomiquement et la renvoie. La lecture et la mutation exigent une authentification de compte et utilisent `Cache-Control: no-store`. Les valeurs persistent après redémarrage et l’ancienne version du serveur ignore la table ajoutée.

La carte personnelle s’ouvre sur l’historique de tous les téléphones. Sur `/map` et `/map/cell`, une sélection temporaire se transmet avec des paramètres `deviceId` répétés, jusqu’à 16 occurrences, UUID ou `unknown`. Les doublons sont dédupliqués. Omettre ce paramètre sélectionne tous les appareils. Une valeur vide, invalide ou un encodage invalide sont refusés. Un UUID valide d’un autre compte ne donne accès à aucune donnée de cet appareil. Le même filtre s’applique à l’étendue, aux cellules, aux tracés et aux mesures de qualité. Les trajets sans appareil restent dans les durées privées et sont exclus des moyennes et de la qualité. La carte communautaire interdit ce filtre. Comparaison garde un seul téléphone sujet et une période initiale de 90 jours UTC.


## Hexagones et résolution adaptative V0.11.1

Sur les cartes personnelle et communautaire ainsi qu’en comparaison, le paramètre `grid` sélectionne `square` (défaut rétrocompatible) ou `hex` (`auto` est un alias de `hex`). Le rendu chaleur utilise les cellules carrées publiables. La réponse indique la forme et la résolution réellement retenues. Avec `adaptive=0`, la résolution demandée est exacte si l’emprise tient dans le budget, sinon la requête est refusée. Sans paramètre d’adaptation, la résolution nominale est plafonnée selon l’emprise. L’interface demande `adaptive=1` pour autoriser aussi un seul raffinement si une majorité des cellules visibles admissibles cumulent au moins 120 secondes et deux trajets, et si l’emprise tient encore dans le budget. La comparaison utilise seulement le téléphone sujet pour ce choix. En communauté, seules les cellules qui franchissent déjà leur seuil de publication sont prises en compte.

À la résolution z, la largeur Mercator d’un hexagone est 1/2^z. Les rangées sont espacées de √3/2 fois cette largeur, et les rangées impaires sont décalées d’une demi-largeur. Chaque portion GPS est scindée aux arêtes avant accumulation. Les cellules ont la forme `h/z/colonne/rangée`, avec colonne modulo 2^z. `geometry` contient un ou deux anneaux non refermés de sommets [longitude, latitude], découpés aux limites du monde. `bounds` est l’enveloppe de ces anneaux. Le détail `/map/cell` utilise la cellule entière identifiée, y compris lorsqu’elle traverse l’antiméridien. Les durées se conservent à périmètre égal avant arrondi. Deux emprises visuellement identiques peuvent couvrir des cellules entières différentes selon la forme ou la résolution.

Note qualité, durées de coupure, signaux géolocalisés, retours confirmés et comparaison sont rattachés à cette même géométrie. Une fenêtre de mesure à cheval sur plusieurs hexagones est écartée à cette résolution. Les estimations utilisent les voisins de la maille choisie. La communauté applique ses seuils et ses périodes de repli à chaque cellule, indépendamment de la représentation. Aucun changement aux archives ou aux index SQLite n’est nécessaire.


## Fonds des aperçus d’itinéraires V0.11.2

Le navigateur affiche un fond raster OpenStreetMap fixe derrière les aperçus visibles de la liste et dans le détail d’itinéraire. Les tuiles restent séparées du dessin local du tracé. Le navigateur demande uniquement les tuiles utiles à l’affichage, respecte leur cache HTTP et affiche l’attribution. Le serveur Network Mapper ne relaie pas et ne stocke pas ces tuiles. Les réponses contenant l’itinéraire privé gardent `no-store`.

La politique CSP permet uniquement `https://tile.openstreetmap.org` comme origine externe d’images. Pour ces requêtes, `strict-origin-when-cross-origin` permet au navigateur d’envoyer l’origine du site, sans le chemin de la page, ses paramètres ou un identifiant de trajet. Les coordonnées de tuiles indiquent la zone de carte affichée. Les tests navigateur interceptent toutes les requêtes de tuiles et utilisent des images fictives. [Politique d’utilisation des tuiles OSM](https://operations.osmfoundation.org/policies/tiles/).


## Transport cartographique par tuiles V0.11.4

Les trois points d’entrée existants `/api/v1/map`, `/api/v1/community/map` et `/api/v1/compare/map` acceptent `transport=tiles`. L’emprise demandée `bbox` suit le cadre exact en communauté et en comparaison. Le navigateur ajoute deux pixels uniquement à la carte personnelle pour réutiliser un cadrage de retour légèrement décalé. Le cache doit couvrir la vue entière avec les mêmes filtres, résolution, zoom et dimensions. Le premier cadrage personnel peut demander `includeExtent=1`, y compris sans emprise. Hors cadrage explicite, la variante personnelle ne calcule pas l’étendue globale. Sans ce transport, l’API garde le tableau `cells` historique.

La variante renvoie `transportVersion:1`, la forme et la résolution globales, et la liste complète `tiles` des tuiles à afficher. Chaque tuile a un `id` XYZ `z/x/y`, une `key` opaque et un tableau facultatif `cells`. Le serveur attribue une cellule entière à une seule tuile, à partir de son centre, avec normalisation au méridien. Le niveau XYZ nominal est la résolution effective moins trois, avec un minimum à zéro. Le serveur réduit ce niveau si la géométrie excède 64 tuiles, sans modifier la résolution des cellules. Les tracés privés restent en tête de réponse et sont découpés à l’emprise demandée. Leur rendu s’arrête au bord de la carte dans le navigateur. Le résumé et le diagnostic de comparaison restent complets et ne sont calculés qu’à partir des cellules de cette vue.

Chaque requête peut fournir jusqu’à 64 paramètres répétés `known=z/x/y.clé`. La clé compte 43 caractères base64url sans remplissage et identifie le contenu autorisé de la tuile dans son contexte de compte et de filtres. Elle est calculée avec un secret de processus et change au redémarrage. À clé égale et droits revalidés, les cellules ne sont pas renvoyées. Une clé inconnue ou périmée entraîne une réponse complète pour la tuile. Une tuile absente de la liste ne doit pas être rendue à partir de l’ancien cache. Les cellules masquées n’entrent ni dans les clés ni dans le choix de la grille de transport. Un changement d’autorisation en cours de réponse peut renvoyer 409.

Les trois cartes utilisent gzip lorsque le navigateur l’accepte et que le JSON atteint 1 Kio. La compression des résultats partagés est préparée avant le contrôle de publication. Toutes les réponses gardent `Cache-Control: no-store`. Le Web reçoit les préférences de carte avec sa connexion ou `/auth/me` via sa session. Android garde le contrat d’authentification existant.


## Calcul cartographique dans le navigateur V0.11.5

Sur la carte personnelle, `transport=tiles&compute=client` permet de demander des entrées de calcul locales. Une réponse `compute:client` indique `inputVersion:1`. Chaque cellule porte des portions `[trajet,appareil|null,débutMs,finMs,duréeMs,état]` avec état 0 observé en ligne et 1 hors ligne. Les horodatages et la durée sont donnés séparément pour préserver la précision aux frontières. Les incidents sont `[trajet,débutIncidentMs,débutPortionMs,finPortionMs]`. Le couple trajet et début d’incident identifie un épisode à dédupliquer même quand il traverse plusieurs cellules. Les portions ne contiennent pas de trace GPS brute. Les tracés privés facultatifs gardent leur format et leur propre limite.

Les pseudonymes de trajet et d’appareil sont cohérents par compte et par processus, indépendamment de la tuile. Ils ne sont pas des identifiants de synchronisation. Les entrées privées ne sont pas conditionnées au consentement communautaire. Les libellés privés des appareils sont fournis dans `input.labels`. Pour la qualité, chaque ligne `input.metrics` donne l’appareil, le booléen de complétude des incidents, les sommes pondérées et poids des débits descendant et montant, puis la somme et le nombre de sondes de latence. Les deux dernières colonnes sont les estimations de débit déjà validées côté serveur, ou `null`. Si `input.quality` vaut false, les poids et sommes sont nuls et l’interface ne calcule pas de note. `input.incidentsComplete` indique si toutes les coupures sont rattachées à un épisode.

Les vues sans emprise et celles qui couvrent plus d’un seizième du monde Mercator sur un axe obtiennent directement des agrégats serveur. Le serveur abandonne aussi la collecte des entrées lorsqu’elle dépasse 32 000 clips, 16 000 portions regroupées ou 8 000 fragments d’incident. Le JSON des entrées est plafonné à 768 Kio avant compression. Toute réponse de repli porte `compute:server` et ne mélange pas les formats. Les clés des entrées et des agrégats restent séparées. La carte communautaire refuse ce mode. Le Worker est chargé depuis l’origine du site.

Dans Comparaison, `compute=client` expose seulement les durées exactes privées du sujet comparables dans `comparisonInput`, dans la synthèse et dans les cellules. Le navigateur les combine avec le taux de référence déjà publiable pour recalculer l’attendu, l’écart, les points et les minutes par heure. Ces quatre valeurs principales sont omises du calcul de réponse lorsqu’elles sont attendues du Worker et apparaissent sous forme de `null`. Les durées affichées, les groupes de référence, le classement des zones, les droits d’accès et l’API historique restent compatibles.


Les contrôles de filtre restent alignés lorsque les indicateurs changent. Dans Comparaison, la zone de synthèse conserve sa hauteur pendant le calcul afin que le cadrage ne se déplace pas lors d’une actualisation.


## Fraîcheur et cache des cartes V0.11.6

Le cache mémoire des cartes partagées retient seulement des réponses déjà publiables, sans points ni mesures individuelles de référence. Il est isolé par compte, mode, appareil ou référence, emprise, forme, résolution, filtres, jour UTC, seuils et version de publication. Il conserve jusqu’à 64 entrées et 16 Mio de JSON, au plus 1 Mio par entrée, pendant deux minutes. La comparaison communautaire utilise ce cache pour le résultat autorisé complet. La comparaison privée calcule directement sa réponse.

Chaque requête réévalue l’accès et les seuils avant de consulter le cache. Les clés de tuiles connues restent vérifiées sur la réponse autorisée et le contrôle de version précède toujours la publication. Les mutations de participation, seuils et trajets, ainsi que les indexations et leurs échecs, invalident globalement le cache. Les compteurs internes SQLite distinguent aussi les modifications faites directement sur la base. Une requête partagée dont la version est devenue obsolète renvoie 409. Aucun cache serveur ne persiste au redémarrage.

`GET /api/v1/map/version` lit l’état d’indexation du compte authentifié avec les mêmes champs que la carte personnelle. `quality=1` inclut l’état de l’index qualité. Le navigateur peut comparer cet état à celui du cache lorsqu’il revient à la carte. Un identifiant opaque de cache, propre au compte et au processus du serveur, invalide l’ancien cache en cas de changement de compte ou de redémarrage. Il est renvoyé aussi avec le transport privé par tuiles. Pendant une même consultation, le navigateur réutilise la réunion des vues privées déjà chargées quand elles couvrent toute la nouvelle emprise sans trou. Il conserve les résultats par fragment pour éviter de compter deux fois les cellules communes.

La lecture des segments privilégie l’index spatial RTree dans les emprises ciblées et pour les données partagées. Côté privé, deux sondes bornées choisissent une lecture directe si la boîte contient plus de 16 384 candidats spatiaux et si le compte a au plus 131 072 segments. Elles limitent l’arbitrage à un parcours partiel des index et évitent de balayer une région dense pour un compte de petite taille. Aucun compteur de candidats ne sort du serveur. La vue monde évite la jointure spatiale. Le cadrage initial de l’historique complet se calcule directement sur les extrémités des segments. Si un segment dépasse les bornes temporelles ou si une période est filtrée, le calcul interpole les extrémités aux limites. Tous les plans appliquent les mêmes filtres de compte, appareil, opérateur et période, puis le même découpage géométrique.

## Qualité communautaire V0.11.7

`GET /api/v1/community/map?quality=1` ajoute un objet facultatif `quality` aux cellules publiables, en grille carrée ou hexagonale, y compris dans le transport par tuiles. Seuls les champs `score` (sur 100), `partial`, `estimated` et `availabilityOnly` sont retournés. L’objet absent signifie qu’aucune note n’est disponible, notamment lorsque l’indexation requise est en cours. Un score zéro indique une qualité mesurée nulle. Sans le paramètre, la réponse historique est conservée.

La note utilise la même population, le même opérateur, la même fenêtre UTC et le même repli par cellule que les taux. Le serveur calcule la note privée avec les coefficients existants pour chaque paire compte-appareil, puis en fait la moyenne à poids égal par téléphone. Chaque composante (réception, envoi, latence et stabilité) doit couvrir le nombre requis de comptes distincts pour entrer dans le calcul. Les composantes sous seuil sont considérées comme manquantes. La note partielle réalloue les poids entre les composantes disponibles. Si seule la disponibilité est exploitable, elle fonde la note.

Une mesure doit appartenir entièrement à la cellule et à un intervalle en ligne admissible du même trajet et opérateur. Les mesures suspendues sont bornées par la date et l’association gelées. Le débit seul peut être estimé à partir des mesures admissibles d’un appareil et opérateur identiques dans une cellule adjacente, uniquement si sa fenêtre effective est la même et si le nombre de comptes mesurés atteint le seuil de sa direction, avec au minimum le seuil opérateur applicable. L’estimation applique le rayon de 1 km et les limites temporelles de la carte privée. Les estimations ne servent jamais de sources et la latence reste mesurée localement.

Le calcul conserve les portions par trajet, état et opérateur et fusionne leurs intervalles contigus, y compris dans les cellules très denses. Les voisins hors vue sont recherchés dans une bande périphérique à la résolution effective, sans préchargement côté navigateur. Les limites géométriques et le délai communautaire de 8 s restent applicables. Le cache utilise une entrée distincte pour l’indicateur Qualité et revérifie les droits et seuils avant chaque réponse.

Le banc Linux opt-in `NM_RUN_MAP_WORKLOAD=1 NM_MAP_COMMUNITY_QUALITY=1 NM_MAP_TRANSPORT=tiles` exécute `go test -run '^TestMapLongHistoryWorkload$' -v` sur une base temporaire de 124 800 intervalles. Il compare les réponses avec et sans note, à froid puis à chaud, en carrés et en hexagones, et vérifie une cellule unique dense.

Relevé NUC sur ce jeu synthétique, en tuiles. Les carrés passent de 586 ms (taux seul) à 688 ms (qualité) à froid. Les hexagones passent de 1 145 à 1 370 ms. Les médianes à chaud restent inférieures à 1 ms. La cellule dense regroupant les 124 800 intervalles répond en 473 ms à froid et 0,19 ms à chaud. Le pic RSS du processus est de 34 784 Kio sur ce passage.

## Recette intégrée V1.0.0

Le serveur annonce `serverVersion: "1.0.0"` dans les capacités de débit et conserve `apiVersion: 1`. Le manifeste de synchronisation conserve son format version 1 et ses curseurs. La recette vérifie ces réponses sur une copie SQLite cohérente hors réseau, avant et après redémarrage du candidat. Les compteurs, les archives et leur taille annoncée restent identiques. L’identifiant opaque de cache privé change au redémarrage pour invalider une vue ouverte. Les procédures de récupération et de reprise sont vérifiées entre V0.12.1 et V1.0.0 dans des bacs synthétiques.

Le contrôle de la carte compare la synthèse privée sur tout l’historique à `tests/diagnostic-oracle.py --compare`. Les charges de 124 800 et 330 000 intervalles s’exécutent séparément dans des bases temporaires fictives. La vérification de la synchronisation mobile et de la participation réciproque se fait avec des comptes synthétiques dédiés à l’instance DEV TLS.

Dans le transport par tuiles de la carte personnelle, une réponse `paths=1` fournit un `pathVersion` opaque pour la consultation courante. Le navigateur peut joindre cette valeur à un maximum de quatre `pathBox` pour compléter des portions de tracés déjà reçues. Les rectangles doivent être disjoints et inclus dans l’emprise demandée, y compris au passage du méridien. `pathCoverage` confirme les bandes traitées. Si la version a changé, ou si l’indexation est en cours, la réponse renvoie les chemins de toute l’emprise et omet `pathCoverage`. Les cellules et la résolution adaptative continuent d’être calculées pour l’emprise complète. Les routes partagées n’acceptent pas ce mode.

Les différences d’arrondi à la frontière de deux emprises peuvent produire des bandes trop minces pour être représentées en Mercator. Le navigateur écarte ces bandes avant d’envoyer un plan partiel. Si le serveur rejette tout de même ce plan, le navigateur redemande une seule fois les tracés complets.

L’option privée `emptyProof=1` peut ajouter jusqu’à 16 rectangles `emptyCoverage` autour de l’emprise à partir de la résolution 12. Ils attestent une absence de segments correspondant aux filtres du compte dans une bande de neuf mailles, en incluant un halo d’une maille carrée ou deux hexagonales. Le navigateur réutilise cette preuve uniquement dans le contexte du même compte, des mêmes filtres et de la même résolution effective. La réponse normale reste disponible si la preuve est omise, notamment pendant le cadrage initial, en présence d’une indexation incomplète ou au-delà de 131 072 segments du compte. Les contours suivent les longitudes continues de l’emprise au passage du méridien.

Sur le NUC, le banc de 124 800 intervalles donne une médiane de 76 à 106 ms en carré avec le passage de zéro à six preuves et de 153 à 175 ms en hexagone avec dix preuves. Les réponses augmentent respectivement de 162 et 193 octets. À 131 073 segments d’un compte, le contrôle de plafond omet les preuves en 19 ms. Le test de qualité communautaire, avec 330 000 segments dans une cellule, retrouve le score attendu de 48,40579710 sur les deux grilles.
