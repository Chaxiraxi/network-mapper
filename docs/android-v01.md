# Configurer le compte et envoyer un trajet sur Android

Dans **Réglages → Compte et serveur de mesure**, saisis l’adresse HTTPS de ton instance. Connecte-toi avec ton identifiant et ton mot de passe ou avec un jeton personnel créé sur le Web. Le jeton est facultatif si tu disposes d’un autre mode d’authentification accepté. Un NUC protégé exige une authentification valide, même sans synchronisation.

**Vérifier le NUC sur données mobiles** contrôle la disponibilité du serveur de mesure. La configuration est lue au début du trajet. Clôture le trajet en cours avant de modifier le compte ou de te déconnecter.

Dans le détail d’un trajet terminé ou interrompu, choisis **Envoyer ce trajet** et confirme. Tu le retrouveras dans l’historique Web du même compte. Si ta participation communautaire est active, les mesures envoyées alimentent aussi les statistiques selon les seuils applicables. Si tu n’as pas reçu d’accusé, relance l’envoi. Le serveur reconnaît le même UUID et le même contenu. En cas de divergence, la copie serveur reste la référence. L’enregistrement, les sondes Internet et l’historique local sont disponibles sans compte. La [synchronisation automatique](android-v02.md) est facultative et désactivée par défaut.

## Vérification ADB sur un téléphone

La recette nécessite un téléphone autorisé, les APK de test isolés, une instance de développement HTTPS à base distincte et des comptes fictifs. Vérifie qu’aucun trajet n’est en cours. Pour les essais d’interface, l’écran doit être déjà disponible. Ne change pas la veille ou le verrouillage pour lancer un test.

### Compiler et contrôler les APK isolés

Depuis la racine du dépôt, charge les fonctions de vérification PowerShell, puis lance la compilation. [Fonctions de vérification des APK](android-inventory.md#fonctions-powershell-de-vérification-des-apk)

```powershell
.\gradlew.bat -I gradle/adb-interop.init.gradle :app:assembleDebug :app:assembleDebugAndroidTest
if ($LASTEXITCODE -ne 0) { throw 'Compilation de la variante isolée en échec.' }
```

Les builds partagent les chemins de sortie. Exécute **en entier** ce bloc après le dernier build ou après tout overlay. Les deux APK sont contrôlés avant toute installation. Le premier doit être `.v01test`, le second `.v01test.test`. Le manifeste du second doit désigner `.v01test` comme cible d’AndroidJUnitRunner et les certificats doivent correspondre.

```powershell
$DeviceSerial = Read-Host 'Numéro ADB du téléphone autorisé'
if ($DeviceSerial -notmatch '^[A-Za-z0-9._:\[\]-]+$') { throw 'Téléphone ADB requis.' }
$NmAdb = Join-Path $NmSdk 'platform-tools\adb.exe'
$appApk = 'app/build/outputs/apk/debug/app-debug.apk'
$testApk = 'app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk'
$isolated = Assert-NmIsolatedApks $appApk $testApk

& $NmAdb -s $DeviceSerial install -r --user 0 $isolated.App.Path
if ($LASTEXITCODE -ne 0) { throw 'Installation de la variante isolée refusée.' }
& $NmAdb -s $DeviceSerial install -r --user 0 $isolated.Test.Path
if ($LASTEXITCODE -ne 0) { throw 'Installation de son instrumentation refusée.' }
```

Le paquet principal et ses données restent hors de cette procédure. Seul [l’inventaire en lecture seule](android-inventory.md) cible le paquet principal. En cas de conflit de signature, arrête la procédure et utilise une paire correctement signée. Garde les installations et leurs données en place.

### Vérifier le protocole Android ↔ serveur

Pour une instance Go locale, utilise un port dédié, par exemple `127.0.0.1:18443`. Renseigne `NM_LISTEN`, `NM_DATA_DIR`, `NM_TLS_CERT` et `NM_TLS_KEY` avec les valeurs de développement. Le certificat doit avoir le SAN IP `127.0.0.1`. Crée les comptes fictifs `alice` et `bob` avec le sous-programme `create-user` depuis `server/app`, puis démarre l’instance. Utilise ici des mots de passe fictifs d’au moins douze caractères ASCII alphanumériques pour leur passage à ADB. Garde les secrets, la clé privée et la base jetable hors du dépôt.

Le bloc réserve le reverse de test sans remplacer un reverse existant, puis le retire à la fin. Fournis le **certificat public PEM**, jamais sa clé privée. Le client instrumenté vérifie la chaîne et le nom d’hôte sur cette connexion.

```powershell
$certificatePem = Read-Host "Chemin du certificat public PEM de l’instance de test"
$certificate = (Get-Content -Raw -LiteralPath $certificatePem) -replace '-----BEGIN CERTIFICATE-----|-----END CERTIFICATE-----|\s', ''
if ($certificate -cnotmatch '^[A-Za-z0-9+/]+={0,2}$') { throw 'Certificat PEM invalide.' }
$alicePassword = Read-Host 'Mot de passe fictif alice' -MaskInput
$bobPassword = Read-Host 'Mot de passe fictif bob' -MaskInput

try {
    if ($alicePassword -cnotmatch '^[A-Za-z0-9]{12,}$' -or $bobPassword -cnotmatch '^[A-Za-z0-9]{12,}$') {
        throw 'Utilise uniquement des mots de passe fictifs alphanumériques de douze caractères ou plus.'
    }
    $reverse = & $NmAdb -s $DeviceSerial reverse --list
    if ($LASTEXITCODE -ne 0 -or ($reverse -match '(?:^|\s)tcp:18443(?:\s|$)')) {
        throw 'Impossible de réserver le port ADB 18443. Choisis un autre port de test.'
    }
    & $NmAdb -s $DeviceSerial reverse --no-rebind tcp:18443 tcp:18443
    if ($LASTEXITCODE -ne 0) { throw 'Reverse ADB de test refusé.' }
    try {
        $instrument = @(
            'shell', 'am', 'instrument', '--user', '0', '-w', '-r',
            '-e', 'class', 'ch.chaxiraxi.networkmapper.LocalServerInteropTest',
            '-e', 'interopEnabled', 'true', '-e', 'interopBaseUrl', 'https://127.0.0.1:18443',
            '-e', 'tlsCertificate', $certificate,
            '-e', 'alicePassword', $alicePassword, '-e', 'bobPassword', $bobPassword,
            'ch.chaxiraxi.networkmapper.v01test.test/androidx.test.runner.AndroidJUnitRunner'
        )
        & $NmAdb -s $DeviceSerial @instrument
    } finally {
        & $NmAdb -s $DeviceSerial reverse --remove tcp:18443
    }
} finally {
    Remove-Variable alicePassword, bobPassword, instrument -ErrorAction SilentlyContinue
}
```

`LocalServerInteropTest` couvre l’archive ZIP, l’envoi répété, la divergence, les coupures et la séparation de deux comptes. Il vérifie aussi l’acceptation du jeton de session par le serveur de débit puis son refus après déconnexion. Il est ignoré sans `interopEnabled=true`. Lis le bilan d’AndroidJUnitRunner et distingue les cas réussis, ignorés ou interrompus. Pour couvrir aussi l’authentification par jeton personnel, crée un jeton fictif d’Alice, fournis-le en argument `alicePersonalToken` sans le consigner et révoque-le ensuite. Sans cet argument, seul le parcours identifiant et mot de passe est couvert. Les archives synthétiques peuvent rester sur le serveur jetable.

Un transfert via loopback et ADB vérifie le protocole de mesure et l’authentification. La [recette Android isolée](android-restore-interop.md) indique les tests sans collecte de position ni charge de débit sur un réseau réel.
