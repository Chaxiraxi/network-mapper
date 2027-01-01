# Parcours Android V0.1

Dans **Réglages → Compte et serveur de mesure**, saisis l’adresse HTTPS de l’instance de test. Connecte-toi avec ton identifiant et ton mot de passe ou avec un jeton personnel créé dans l’espace Web. Le compte connecté apparaît dans les réglages. **Vérifier le NUC sur données mobiles** contrôle la disponibilité du service de mesure. Les paramètres NUC d’une session sont lus au démarrage du trajet. Clôture le trajet en cours avant de te déconnecter.

Consulte les détails d’un trajet terminé ou interrompu et choisis **Envoyer ce trajet**. Confirme l’envoi du tracé et des mesures vers ton compte privé. Retrouve le trajet dans l’historique Web du même compte. En cas de transfert non confirmé, recommence depuis les détails du trajet. Si le serveur a déjà reçu le même UUID et les mêmes mesures, il confirme la réception. Si les mesures diffèrent, Android signale la divergence et la copie serveur reste la référence. Les envois se déclenchent uniquement à la demande. L’enregistrement, les sondes Internet et l’historique local restent accessibles sans compte.

## Vérification ADB sur un téléphone

Le test instrumenté est ignoré sans l’argument `interopEnabled=true`. Il valide le code réseau Android, le format ZIP et le serveur Go avec deux comptes synthétiques. Il crée des trajets terminés et interrompus avec une coupure connue, contrôle les mesures renvoyées, répète l’envoi, vérifie une divergence et confirme l’isolation des comptes. Il vérifie aussi que l’identifiant de session Android est accepté par l’API de mesure de débit et rejeté après déconnexion. Le serveur de développement doit avoir sa propre base. Les trajets synthétiques y restent après le test.

Démarre le serveur Go local sur `127.0.0.1:18443` avec `NM_LISTEN`, un répertoire de données de test `NM_DATA_DIR` et un certificat de développement `NM_TLS_CERT` dont le SAN couvre `127.0.0.1`, avec sa clé `NM_TLS_KEY`. Depuis `server/app`, le sous-programme `go run . create-user alice` crée le compte en lisant le mot de passe depuis stdin. Crée de même `bob`, puis lance `go run .`. Utilise des mots de passe synthétiques d’au moins douze lettres et chiffres pour les passer directement comme arguments de l’instrumentation.

Depuis la racine du dépôt, compile avec le script d’initialisation réservé au test. Il ajoute le suffixe `.v01test` au paquet debug. Les deux APK prennent les noms habituels dans `app/build/outputs/apk`. Vérifie que le premier APK contient bien le paquet suffixé avant de l’installer. Le test vérifie lui-même le paquet cible avant tout appel réseau. Remplace `adb` par le chemin vers `platform-tools/adb.exe` s’il est absent du PATH.

```powershell
.\gradlew.bat -I gradle/adb-interop.init.gradle :app:assembleDebug :app:assembleDebugAndroidTest
adb install -r app/build/outputs/apk/debug/app-debug.apk
adb install -r app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb reverse tcp:18443 tcp:18443

$certificatePem = Read-Host 'Chemin du certificat public PEM de l’instance de test'
$certificate = (Get-Content -Raw -LiteralPath $certificatePem) -replace '-----BEGIN CERTIFICATE-----|-----END CERTIFICATE-----|\s', ''
$alicePassword = Read-Host 'Mot de passe synthétique Alice' -MaskInput
$bobPassword = Read-Host 'Mot de passe synthétique Bob' -MaskInput

try {
    adb shell am instrument -w -r `
        -e class ch.chaxiraxi.networkmapper.LocalServerInteropTest `
        -e interopEnabled true -e interopBaseUrl https://127.0.0.1:18443 `
        -e tlsCertificate $certificate `
        -e alicePassword $alicePassword -e bobPassword $bobPassword `
        ch.chaxiraxi.networkmapper.v01test.test/androidx.test.runner.AndroidJUnitRunner
} finally {
    adb reverse --remove tcp:18443
    Remove-Variable alicePassword, bobPassword
}
```

Le PEM contient le certificat serveur autosigné ou le certificat d’autorité de test. Android contrôle la chaîne et le nom d’hôte avec cette ancre publique, limitée au client instrumenté. La configuration réseau de l’application et du téléphone reste inchangée. Pour exercer aussi la connexion par jeton personnel, ajoute `-e alicePersonalToken $alicePersonalToken` à la commande avec un jeton synthétique créé dans l’espace Web d’Alice.

L’API est accessible par ADB pour cette vérification. La mesure réelle du débit ouvre des connexions dédiées au réseau cellulaire et requiert une instance de test HTTPS joignable depuis ces données mobiles.

Pour vérifier les transferts de bout en bout sans enregistrer de position, utilise le paquet isolé avec l’autorité de test déclarée dans le manifeste debug d’une copie jetable. Connecte un compte synthétique. Dans une instrumentation dédiée, crée une session synthétique avec `Store.startSession()`, lance `NetworkMeasurementEngine` sans démarrer `RecordingService` et injecte un réseau cellulaire Android obtenu via `ConnectivityManager`, avec un contexte vide. Avec une cadence de débit de 3 s et aucune sonde périodique pendant la fenêtre de test, attends un événement `throughput` complet pour chacune des directions, avec quatre flux complets et des octets mesurés. Ferme le moteur et supprime cette session synthétique. Si la socket liée au réseau cellulaire n’atteint pas l’instance locale via ADB, relève l’état NUC et la cause consignée dans `speed_skipped`. Un transfert via ADB contrôle le protocole de mesure et l’authentification, tandis qu’un serveur de test accessible depuis le réseau mobile permet de mesurer le chemin cellulaire de bout en bout.
