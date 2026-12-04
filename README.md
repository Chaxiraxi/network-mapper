# Network Mapper

Application Android Java de diagnostic cellulaire géolocalisé, destinée aux essais sur téléphone physique.

## Développement

Depuis ce dossier sous PowerShell, compiler avec `./gradlew.bat assembleDebug testDebugUnitTest`.
Le projet utilise le SDK Android 37 et un téléphone Android 16 minimum.
Installer avec `adb install -r app/build/outputs/apk/debug/app-debug.apk`.
Lancer `ch.chaxiraxi.networkmapper/.MainActivity` depuis Android Studio ou avec `adb shell am start -n ch.chaxiraxi.networkmapper/.MainActivity`.

## Enregistrement

Accorder la localisation précise, les notifications et la lecture de l’état téléphonique pour obtenir les observations disponibles. Les informations absentes restent signalées.
Dans les paramètres Android de batterie de l’application, autoriser le fonctionnement sans restrictions pour les enregistrements écran éteint.
Le bouton de démarrage et la notification contrôlent une session. Les sondes utilisent exclusivement la connexion cellulaire. Le Wi-Fi peut rester actif pour ADB.
Une session conserve ses observations hors connexion. Une interruption du processus est indiquée dans l’historique à la prochaine ouverture.

Le profil demande une position et un relevé par seconde, des sondes HTTPS toutes les deux secondes et un cycle de débit toutes les 60 secondes par défaut. Ces deux intervalles se règlent en secondes dans le même écran que le NUC et prennent effet à la session suivante. Chaque session conserve les valeurs réellement utilisées. Les tests de débit consomment des données sans plafond et appliquent les mêmes paramètres en itinérance. Les périodes sous charge sont identifiées.

## Carte et NUC

Acquérir le fond suisse depuis les réglages avant de partir. Le fond est stocké séparément de l’APK et consultable sans réseau. Une importation de fichier Mapsforge `.map` est également disponible.
Configurer l’adresse HTTPS du NUC et son jeton dans les réglages. Le contrat du service à développer est décrit dans [docs/nuc-api.md](docs/nuc-api.md).
Les collectes GPS, radio et les sondes publiques fonctionnent avant la disponibilité du NUC.

## Gestion des trajets

Dans **Trajets**, le bouton **Sélectionner des trajets** permet de cocher plusieurs sessions ou **Tout sélectionner**, puis de supprimer la sélection après confirmation. Le détail d’un trajet terminé propose aussi **Supprimer ce trajet**. La suppression efface la session et ses relevés. Un trajet en cours doit être arrêté avant sa suppression.

## Apparence

Dans les réglages, choisir Système, Clair ou Sombre. Le choix est mémorisé et s’applique immédiatement à l’interface, aux graphiques et au fond cartographique. Le mode Système suit les changements de thème du téléphone.

## Interprétation

La latence affichée est celle des requêtes HTTPS. Les temps DNS et de connexion dépendent de la réutilisation des connexions et des caches système.
Les résultats de débit caractérisent le chemin complet vers le NUC, y compris son accès Internet et les intermédiaires HTTPS. Les références publiques permettent d’identifier certains incidents propres au NUC.
Les positions et informations radio conservent leur ancienneté. Les coupures ont une précision temporelle limitée par la cadence et les délais d’expiration.
Le signal et l’icône 5G disponibles dépendent des informations publiées par Android et le modem.

## Vérification

Les tests JVM couvrent les calculs et la classification. Pour exécuter les tests instrumentés sur le téléphone en conservant ses sessions, compiler avec `./gradlew.bat assembleDebug assembleDebugAndroidTest`, installer les deux APK avec `adb install -r`, puis lancer `adb shell am instrument -w ch.chaxiraxi.networkmapper.test/androidx.test.runner.AndroidJUnitRunner`. Terminer l’enregistrement en cours avant les tests.
Les essais de débit réel requièrent le service NUC. L’itinérance réelle et les tunnels se vérifient sur trajet.

## Évolution envisagée

Le [plan de sauvegarde multi-utilisateur des sessions](docs/future-session-sync-plan.md) est archivé pour une évolution future.
