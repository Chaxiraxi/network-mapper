![Logo Network Mapper, carte d’un trajet colorée selon la connexion mobile et graphiques de latence, de débit et de signal](docs/network-mapper-banner.webp)

# Network Mapper

Network Mapper est une application Android qui enregistre la qualité de ta connexion mobile le long d’un trajet. Retrouve sur la carte les endroits où la connexion répond, ralentit ou se coupe, puis compare plusieurs passages au même endroit.

## Installer l’application

[Télécharger l’APK depuis la dernière version GitHub](https://github.com/Chaxiraxi/network-mapper/releases/latest) sur un téléphone sous Android 16 ou ultérieur. Ouvre le fichier APK pour installer l’application ou mettre à jour une installation existante.

## Aperçu de l’application

| Historique | Carte du trajet | Chronologie des mesures |
| --- | --- | --- |
| <img src="docs/screenshots/trajets.png" width="240" alt="Historique de trois trajets fictifs enregistrés dans Network Mapper"> | <img src="docs/screenshots/carte.png" width="240" alt="Carte d’un trajet fictif à Monaco, avec les segments colorés selon l’état de la connexion et les zones de coupure"> | <img src="docs/screenshots/chronologie.png" width="240" alt="Graphiques de la connexion, de la latence HTTPS, du débit montant et descendant et du signal mobile"> |

Les captures utilisent des trajets et des mesures fictifs. Fond cartographique © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright).

## Enregistrer un trajet

1. Dans **Enregistrer**, autorise la localisation précise, les notifications et l’accès à l’état du téléphone pour obtenir les relevés disponibles. Pour les trajets écran verrouillé, règle la gestion de la batterie de l’application sur **Sans restriction** dans Android.
2. Démarre l’enregistrement. Tu peux l’arrêter depuis l’application ou sa notification. Les relevés restent enregistrés sur le téléphone pendant les coupures Internet.
3. Dans **Trajets**, ouvre la session pour consulter le résumé, le tracé coloré et les graphiques de connexion, latence, débit et signal radio. Le résumé s’affiche pendant la préparation du tracé et des graphiques. Les trajets terminés se rouvrent plus vite grâce au cache local.

L’application demande une position GPS et un relevé du réseau chaque seconde. Les sondes HTTPS passent par le réseau mobile toutes les **2 secondes**. Si un serveur de mesure est configuré, un cycle de débit montant et descendant est lancé toutes les **60 secondes** par défaut. Ces deux intervalles sont réglables et s’appliquent à partir du trajet suivant. Les tests de débit peuvent consommer beaucoup de données, y compris en itinérance.

## Carte et trajets

- Télécharge le fond suisse depuis **Réglages** pour afficher la carte hors ligne. Tu peux aussi importer un fichier Mapsforge `.map`.
- Dans **Comparer**, superpose plusieurs trajets pour repérer les zones où les incidents se répètent. Les filtres permettent d’examiner un opérateur ou une technologie en particulier.
- Ouvre un trajet en cours pour suivre sa position et les nouvelles mesures. La carte, les graphiques, les statistiques et les événements se mettent à jour ensemble. Déplacer la carte ou sélectionner une ancienne mesure suspend le suivi de la caméra. Le bouton de recentrage reprend le suivi. Un trajet arrêté s’ouvre sur son point de départ.
- Dans **Réglages**, choisis le thème **Système**, **Clair** ou **Sombre**. Il s’applique aussi aux graphiques et à la carte.

## Transférer des trajets

Lance les imports entre deux enregistrements afin que l’écriture des données ne retarde pas les mesures. Un ZIP peut contenir jusqu’à 2 048 trajets, dans la limite de 256 Mio compressés et de 512 Mio décompressés, avec au maximum 256 Mio par CSV.

Dans **Trajets**, choisis **Sélectionner des trajets**, coche les trajets souhaités ou utilise **Tout sélectionner**, puis **Exporter la sélection**. Un seul ZIP contient toute la sélection. Tu peux aussi exporter un trajet depuis sa fiche. Seuls les trajets terminés ou interrompus peuvent être exportés ou supprimés.

**Importer des trajets** accepte un ou plusieurs ZIP de Network Mapper. Chaque dossier `session-<id>/` contient `metadata.json` (formatVersion 1, UUID, dates, statut et profil) et `observations.csv` (UTF-8, colonnes `id,utcMs,elapsedNanos,kind,json`). Les anciens ZIP sans UUID sont incompatibles. Les trajets présents sur le téléphone reçoivent automatiquement un UUID lors de la mise à jour. Les archives contiennent les positions et les mesures réseau.

L’import compare les UUID, y compris entre archives. **Écraser** remplace la version retenue, **Ignorer** la conserve et **Garder les deux** attribue un nouvel UUID à la copie. **Appliquer pour tous** étend la réponse aux doublons restants. L’application mémorise la case et redemande l’action à chaque import. **Annuler** abandonne tout le lot avant la première écriture. Le bilan indique les trajets importés et les erreurs par fichier.

## Serveur de mesure

L’API HTTPS du serveur de mesure est implémentée et opérationnelle. Pour lancer les tests de débit vers un serveur compatible, ouvre **Réglages → Serveur de mesure**, puis renseigne son adresse HTTPS et le jeton Bearer si le serveur en demande un. Le GPS, les relevés radio et les sondes vers les références publiques fonctionnent aussi sans serveur configuré.

Le débit mesure le chemin complet entre le téléphone et le serveur. Les sondes publiques aident à distinguer une panne propre au serveur d’un problème plus général. La latence affichée est celle des requêtes HTTPS, et la précision des coupures dépend de la cadence des sondes.

Le [contrat de l’API HTTPS v1](docs/nuc-api.md) reste la référence pour mettre en place un serveur compatible. Les trajets sont stockés sur le téléphone. La [sauvegarde multi-utilisateur](docs/future-session-sync-plan.md) reste une proposition pour une évolution future.

## Développement et vérification

Le projet est écrit en Java et se compile avec le SDK Android 37. Depuis PowerShell, lance `.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest :app:lintDebug`, puis installe l’APK avec `adb install -r app/build/outputs/apk/debug/app-debug.apk`. L’installation par-dessus une version existante nécessite une signature compatible.

Pour les tests instrumentés, compile avec `.\gradlew.bat :app:assembleDebug :app:assembleDebugAndroidTest`. Termine tout enregistrement en cours, installe les deux APK avec `adb install -r`, puis exécute `adb shell am instrument -w ch.chaxiraxi.networkmapper.test/androidx.test.runner.AndroidJUnitRunner`. Le Wi-Fi peut rester actif pour ADB pendant que les mesures empruntent la connexion mobile.
