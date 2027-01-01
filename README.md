![Logo Network Mapper, carte d’un trajet colorée selon la connexion mobile et graphiques de latence, de débit et de signal](docs/network-mapper-banner.webp)

# Network Mapper

Network Mapper enregistre la qualité de ta connexion mobile le long d’un trajet. L’application Android fonctionne sans compte. Avec un compte, tu peux aussi retrouver tes trajets sur la [carte Web](https://netmap.chaxiraxi.ch), comparer tes appareils et repérer les itinéraires sur lesquels la connexion se coupe souvent.

## Installer l’application

[Télécharger l’APK depuis la dernière version GitHub](https://github.com/Chaxiraxi/network-mapper/releases/latest) sur un téléphone sous Android 16 ou ultérieur. Ouvre le fichier APK pour installer l’application ou mettre à jour une installation existante.

## Aperçu de l’application

| Historique | Carte du trajet | Chronologie des mesures |
| --- | --- | --- |
| <img src="docs/screenshots/trajets.png" width="240" alt="Historique de trois trajets fictifs enregistrés dans Network Mapper"> | <img src="docs/screenshots/carte.png" width="240" alt="Carte d’un trajet fictif à Monaco, avec les segments colorés selon l’état de la connexion et les zones de coupure"> | <img src="docs/screenshots/chronologie.png" width="240" alt="Graphiques de la connexion, de la latence HTTPS, du débit montant et descendant et du signal mobile"> |

Les captures utilisent des trajets et des mesures fictifs. Fond cartographique © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright).

## Enregistrer un trajet

1. Dans **Enregistrer**, autorise la localisation précise, les notifications et l’accès à l’état du téléphone pour obtenir les relevés disponibles. Pour les trajets écran verrouillé, règle la gestion de la batterie de l’application sur **Sans restriction** dans Android.
2. Démarre l’enregistrement. Les relevés restent sur le téléphone pendant les coupures Internet.
3. Sous **Arrêter l’enregistrement**, touche **Voir le trajet en cours**. La fiche s’ouvre dans **Trajets** et actualise la carte et les statistiques au fil des mesures. Tu peux revenir à la liste ou à l’écran **Enregistrer** pendant la collecte.
4. Arrête l’enregistrement depuis l’application ou sa notification. Dans **Trajets**, ouvre la session pour consulter le résumé, le tracé coloré et les graphiques de connexion, latence, débit et signal radio.

L’application demande une position GPS et un relevé du réseau chaque seconde. Les sondes HTTPS passent par le réseau mobile toutes les **2 secondes**. Si un serveur de mesure est configuré, un cycle de débit montant et descendant est lancé toutes les **60 secondes** par défaut. Ces deux intervalles sont réglables et s’appliquent à partir du trajet suivant. Les tests de débit peuvent consommer beaucoup de données, y compris en itinérance.

### Éviter d’oublier un enregistrement

Dans **Réglages → Immobilité GPS**, choisis tes options puis touche **Enregistrer les réglages d’immobilité**. Elles s’appliquent au prochain trajet. Elles sont désactivées par défaut, y compris lors d’une mise à jour.

- **Rappel** — après 15 minutes au même endroit, une notification propose **Arrêter** ou **Continuer**. Arrêter conserve les mesures jusqu’au clic. Continuer garde le trajet en cours et suspend le rappel et l’arrêt automatique jusqu’à un nouveau déplacement.
- **Arrêt automatique** — après 30 minutes supplémentaires sans réponse, le téléphone termine le trajet si des positions fiables confirment toujours l’immobilité. Tu peux activer cet arrêt seul. Dans ce cas, le premier délai s’écoule silencieusement.
- **Suppression du second délai** — si le téléphone arrête le trajet automatiquement, il retire les mesures de la période de réponse et fixe l’heure de fin au début de cette période. Un arrêt manuel ou une interruption conserve toutes les mesures.

Les deux délais sont réglables en minutes. Par exemple, si tu arrives à 14 h et que tu restes sur place, les délais proposés donnent un rappel vers 14 h 15 et un arrêt automatique vers 14 h 45. Si tu actives aussi la suppression, le trajet conservé se termine vers 14 h 15. Avec le rappel seul, l’enregistrement continue jusqu’à ton intervention.

Le téléphone utilise les positions déjà recueillies pendant le trajet. Repartir annule le compte à rebours. Un GPS imprécis ou interrompu peut retarder le rappel ou empêcher l’arrêt. La localisation précise est nécessaire. Si tu as demandé un rappel et qu’Android bloque ses notifications, le trajet continue pour éviter une suppression inattendue. Utilise **Continuer** pour refuser l’arrêt, car balayer la notification laisse le décompte actif.

## Carte et trajets

- Télécharge le fond suisse depuis **Réglages** pour afficher la carte hors ligne. Tu peux aussi importer un fichier Mapsforge `.map`.
- Dans la fiche d’un trajet, utilise les filtres pour examiner un opérateur ou une technologie en particulier.
- Ouvre un trajet en cours pour suivre sa position et les nouvelles mesures. La carte, les graphiques, les statistiques et les événements se mettent à jour ensemble. Déplacer la carte ou sélectionner une ancienne mesure suspend le suivi de la caméra. Le bouton de recentrage reprend le suivi. Un trajet arrêté s’ouvre sur son point de départ.
- Dans **Réglages**, choisis le thème **Système**, **Clair** ou **Sombre**. Il s’applique aussi aux graphiques et à la carte.

## Transférer des trajets

Lance les imports entre deux enregistrements afin que l’écriture des données ne retarde pas les mesures. Un ZIP peut contenir jusqu’à 2 048 trajets, dans la limite de 256 Mio compressés et de 512 Mio décompressés, avec au maximum 256 Mio par CSV.

Dans **Trajets**, choisis **Sélectionner des trajets**, coche les trajets souhaités ou utilise **Tout sélectionner**, puis **Exporter la sélection**. Un seul ZIP contient toute la sélection. Tu peux aussi exporter un trajet depuis sa fiche. Seuls les trajets terminés ou interrompus peuvent être exportés ou supprimés.

**Importer des trajets** accepte un ou plusieurs ZIP de Network Mapper. Chaque dossier `session-<id>/` contient `metadata.json` (formatVersion 1, UUID, dates, statut et profil) et `observations.csv` (UTF-8, colonnes `id,utcMs,elapsedNanos,kind,json`). Les anciens ZIP sans UUID sont incompatibles. Les trajets présents sur le téléphone reçoivent automatiquement un UUID lors de la mise à jour. Les archives contiennent les positions et les mesures réseau.

L’import compare les UUID, y compris entre archives. **Écraser** remplace la version retenue, **Ignorer** la conserve et **Garder les deux** attribue un nouvel UUID à la copie. **Appliquer pour tous** étend la réponse aux doublons restants. L’application mémorise la case et redemande l’action à chaque import. **Annuler** abandonne tout le lot avant la première écriture. Le bilan indique les trajets importés et les erreurs par fichier.

## Compte, synchronisation et confidentialité

Dans **Réglages → Compte et serveur de mesure**, connecte-toi par identifiant et mot de passe ou avec un jeton personnel. Les tests de débit sont disponibles dès la connexion. Pour synchroniser les trajets, rattache le téléphone à un appareil du compte.

- **Synchroniser tout** envoie les trajets clôturés absents du serveur et restaure les trajets manquants de cet appareil. Le serveur fait foi en cas de divergence.
- La **synchronisation automatique** est facultative. Elle traite les nouveaux trajets et les changements du serveur en respectant les suppressions locales.
- L’**Assistant de restauration** récupère les trajets manquants sur ce téléphone sans envoyer les autres. Pour supprimer définitivement un trajet synchronisé, supprime-le sur le Web. Les téléphones du compte appliquent la suppression à leur prochaine synchronisation.

Le Web regroupe tous tes appareils. Dans **Itinéraires**, les noms des localités sont calculés sur le serveur. Tu peux renommer un itinéraire et retrouver le nom automatique en vidant ce champ.

La participation communautaire est facultative. Elle couvre tes mesures admissibles sur le serveur, passées et futures. Les seuils peuvent changer et descendre jusqu’à un seul compte. Consulte-les dans **Paramètres → Personnel → Participation communautaire**. La [politique de confidentialité](https://netmap.chaxiraxi.ch/confidentialite) décrit les données traitées, les services contactés et les effets d’une suspension ou d’un retrait.

## Serveur de mesure

Le débit mesure le chemin complet entre le téléphone et le serveur. Les sondes publiques aident à distinguer une panne propre au serveur d’un problème plus général. La latence affichée est celle des requêtes HTTPS, et la précision des coupures dépend de la cadence des sondes.

Consulte le [contrat de mesure HTTPS](docs/nuc-api.md), le [guide du serveur](server/README.md) et le [guide de synchronisation et de restauration Android](docs/android-v02.md).

## Développement et vérification

Le projet est écrit en Java et se compile avec le SDK Android 37. Depuis PowerShell, lance `.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest :app:lintDebug`, puis installe l’APK avec `adb install -r app/build/outputs/apk/debug/app-debug.apk`. L’installation par-dessus une version existante nécessite une signature compatible.

Pour les tests instrumentés sur un téléphone contenant des trajets personnels, suis le [guide ADB de la variante de test isolée](docs/android-v01.md#vérification-adb-sur-un-téléphone). Les scénarios de synchronisation utilisent des comptes de test sur un serveur de développement. Le Wi-Fi peut rester actif pour ADB pendant que les mesures empruntent la connexion mobile.
