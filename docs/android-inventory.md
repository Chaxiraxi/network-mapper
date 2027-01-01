# Inventaire Android avant et après mise à niveau

L’instrumentation `.inventory` sert uniquement à comparer la base réelle avant et après une mise à niveau déjà autorisée. Le script Gradle ne compile que `ReadOnlyMainInventoryTest`. Le test n’ouvre aucune activité et lit la base existante en lecture seule. Il retourne le nombre de trajets, d’événements et de sessions actives, ainsi qu’une empreinte SHA-256 des UUID triés en minuscules, chacun suivi d’un LF. Il n’affiche aucun UUID individuel.

## Fonctions PowerShell de vérification des APK

Depuis la racine du dépôt, charge ce bloc dans PowerShell 7.2 ou plus récent. Il vérifie le manifeste et la signature localement. Le SDK est recherché dans `ANDROID_HOME`, `ANDROID_SDK_ROOT` ou l’installation Android Studio habituelle.

```powershell
$NmSdk = @($env:ANDROID_HOME, $env:ANDROID_SDK_ROOT, (Join-Path $env:LOCALAPPDATA 'Android\Sdk')) |
    Where-Object { $_ -and (Test-Path -LiteralPath (Join-Path $_ 'build-tools') -PathType Container) } |
    Select-Object -First 1
if (-not $NmSdk) { throw 'SDK Android avec build-tools introuvable.' }

$NmTools = Get-ChildItem -LiteralPath (Join-Path $NmSdk 'build-tools') -Directory |
    Where-Object {
        $_.Name -match '^\d+\.\d+\.\d+$' -and
        (Test-Path -LiteralPath (Join-Path $_.FullName 'aapt.exe')) -and
        (Test-Path -LiteralPath (Join-Path $_.FullName 'apksigner.bat'))
    } |
    Sort-Object -Property { [version]$_.Name } -Descending |
    Select-Object -First 1
if (-not $NmTools) { throw 'aapt et apksigner introuvables dans les build-tools.' }

function Get-NmApkFacts([string]$Apk) {
    $file = (Resolve-Path -LiteralPath $Apk -ErrorAction Stop).Path
    $badging = & (Join-Path $NmTools.FullName 'aapt.exe') dump badging $file
    if ($LASTEXITCODE -ne 0) { throw "Impossible de lire le paquet de $file." }
    $manifest = & (Join-Path $NmTools.FullName 'aapt.exe') dump xmltree $file AndroidManifest.xml
    if ($LASTEXITCODE -ne 0) { throw "Impossible de lire le manifeste de $file." }
    $signature = & (Join-Path $NmTools.FullName 'apksigner.bat') verify --print-certs $file
    if ($LASTEXITCODE -ne 0) { throw "Signature invalide pour $file." }

    $package = [regex]::Match(($badging -join "`n"), "(?m)^package: name='([^']+)' versionCode='([^']*)' versionName='([^']*)'")
    $signers = [regex]::Matches(($signature -join "`n"), '(?mi)^Signer #\d+ certificate SHA-256 digest: ([0-9a-f]{64})\s*$')
    if (-not $package.Success -or $signers.Count -ne 1) { throw "Paquet ou signataire inattendu pour $file." }

    $xml = $manifest -join "`n"
    $instrumentation = [regex]::Matches($xml, '(?m)^\s*E: instrumentation[^\r\n]*(?:\r?\n[ \t]+A:[^\r\n]*)*')
    if ($instrumentation.Count -gt 1) { throw "Plusieurs cibles instrumentées dans $file." }
    $entry = if ($instrumentation.Count -eq 1) { $instrumentation[0].Value } else { '' }
    $target = [regex]::Match($entry, 'android:targetPackage\([^)]*\)="([^"]+)"').Groups[1].Value
    $runner = [regex]::Match($entry, 'android:name\([^)]*\)="([^"]+)"').Groups[1].Value
    if ($instrumentation.Count -eq 1 -and (-not $target -or -not $runner)) {
        throw "Cible ou runner illisible dans $file."
    }

    [pscustomobject]@{
        Path = $file
        Package = $package.Groups[1].Value
        VersionCode = $package.Groups[2].Value
        VersionName = $package.Groups[3].Value
        Target = $target
        Runner = $runner
        Debuggable = $xml -match 'android:debuggable\([^)]*\)=\(type 0x12\)(?:0xffffffff|0x1)(?:\s|$)'
        Signer = $signers[0].Groups[1].Value.ToLowerInvariant()
        Sha256 = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash
    }
}

function Assert-NmIsolatedApks([string]$AppApk, [string]$TestApk) {
    $app = Get-NmApkFacts $AppApk
    $test = Get-NmApkFacts $TestApk
    if ($app.Package -cne 'ch.chaxiraxi.networkmapper.v01test' -or $app.Target -or
        $test.Package -cne 'ch.chaxiraxi.networkmapper.v01test.test' -or
        $test.Target -cne $app.Package -or
        $test.Runner -cne 'androidx.test.runner.AndroidJUnitRunner' -or $app.Signer -cne $test.Signer) {
        throw 'APK isolés refusés. Vérifie le script Gradle, les paquets, la cible et les signatures.'
    }
    [pscustomobject]@{ App = $app; Test = $test }
}
```

## Vérifier et installer uniquement le paquet d’inventaire

Depuis la racine, construis **uniquement** l’APK d’instrumentation. Gradle peut réutiliser le même chemin de sortie que les autres variantes, donc effectue les contrôles après chaque compilation.

```powershell
.\gradlew.bat -I gradle/readonly-inventory.init.gradle :app:assembleDebugAndroidTest
if ($LASTEXITCODE -ne 0) { throw "Compilation de l’inventaire en échec." }
```

Prépare un dossier local vide, privé et hors dépôt pour la copie du paquet principal actuellement installé. Le bloc lit les fichiers APK installés, y compris les APK fractionnés. Il ne les modifie pas sur le téléphone. Préserve séparément les trajets à l’aide de l’export local privé et vérifie la sauvegarde.

Demande au propriétaire de confirmer qu’aucun trajet n’est en cours avant l’installation et de nouveau avant le lancement. L’APK d’inventaire doit être signé par le même certificat que la copie récupérée. En cas d’écart, arrête la procédure.

```powershell
$DeviceSerial = Read-Host 'Numéro ADB du téléphone autorisé'
if ($DeviceSerial -notmatch '^[A-Za-z0-9._:\[\]-]+$') { throw 'Téléphone ADB requis.' }
$backup = Get-Item -LiteralPath (Read-Host 'Dossier local privé, vide et hors dépôt') -ErrorAction Stop
if (-not $backup.PSIsContainer -or (Get-ChildItem -LiteralPath $backup.FullName -Force | Select-Object -First 1)) {
    throw 'Le dossier privé doit exister et être vide.'
}
$repo = (Resolve-Path -LiteralPath '.').Path
$private = $backup.FullName.TrimEnd('\')
if ($private -ieq $repo -or $private.StartsWith($repo + '\', [StringComparison]::OrdinalIgnoreCase)) {
    throw 'Choisis un dossier de sauvegarde hors du dépôt.'
}
$NmAdb = Join-Path $NmSdk 'platform-tools\adb.exe'
$paths = & $NmAdb -s $DeviceSerial shell pm path --user 0 ch.chaxiraxi.networkmapper
if ($LASTEXITCODE -ne 0 -or -not $paths) { throw 'Paquet principal installé introuvable.' }
$apks = foreach ($line in $paths) {
    if ($line -cnotmatch '^package:(/[^\s]+\.apk)$') { throw 'Chemin APK installé inattendu.' }
    $Matches[1]
}
$baseApks = @($apks | Where-Object { $_ -clike '*/base.apk' })
if ($baseApks.Count -ne 1) { throw 'Impossible de déterminer un APK de base unique.' }
foreach ($apk in $apks) {
    $destination = Join-Path $backup.FullName ($apk.Split('/')[-1])
    if (Test-Path -LiteralPath $destination) { throw 'Un fichier de sauvegarde existe déjà.' }
    & $NmAdb -s $DeviceSerial pull $apk $destination
    if ($LASTEXITCODE -ne 0) { throw 'Copie du paquet installé en échec.' }
}
$main = Get-NmApkFacts (Join-Path $backup.FullName 'base.apk')
$inventory = Get-NmApkFacts 'app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk'
if ($main.Package -cne 'ch.chaxiraxi.networkmapper' -or
    $inventory.Package -cne 'ch.chaxiraxi.networkmapper.inventory' -or
    $inventory.Target -cne $main.Package -or
    $inventory.Runner -cne 'androidx.test.runner.AndroidJUnitRunner' -or
    $inventory.Signer -cne $main.Signer) {
    throw "APK d’inventaire refusé. N’installe rien."
}
& $NmAdb -s $DeviceSerial install -r --user 0 $inventory.Path
if ($LASTEXITCODE -ne 0) { throw "Installation du paquet d’inventaire refusée." }
```

Ce bloc installe `.inventory`, même si le chemin de sortie ressemble à celui d’une autre variante. Si le téléphone est verrouillé, conserve son état. L’inventaire n’a pas besoin de l’écran. Exécute **uniquement** cette classe sur le paquet principal. Sans `readOnlyMainInventory=true`, le test est ignoré et ne constitue aucune preuve.

```powershell
& $NmAdb -s $DeviceSerial shell am instrument --user 0 -w -r `
    -e class ch.chaxiraxi.networkmapper.ReadOnlyMainInventoryTest `
    -e readOnlyMainInventory true `
    ch.chaxiraxi.networkmapper.inventory/androidx.test.runner.AndroidJUnitRunner
```

Le test échoue si une session active est détectée. Releve les seuls agrégats de l’inventaire et compare-les avant/après. Garde la sauvegarde et les éventuels fichiers d’inventaire hors dépôt, en local.

## Mise à niveau principale et conservation des données

Pour une mise à niveau autorisée, compare `Get-NmApkFacts` sur la copie installée et sur le nouvel APK de diffusion signé. Vérifie le **même** identifiant `ch.chaxiraxi.networkmapper`, le **même** SHA-256 du certificat signataire, l’absence d’instrumentation et de débogage, un `versionCode` supérieur à celui installé et le `versionName` de la livraison attendue. Contrôle aussi le SHA-256 du fichier livré et note les versions avant/après. Une autre clé ou un APK de test ne convient pas. N’essaie pas de forcer une réinstallation ou un retour de version.

Effectue la mise à niveau en place seulement après sauvegarde vérifiée, inventaire sans trajet actif et accord du propriétaire. Android conserve les données via la mise à jour du même paquet avec sa signature, sans désinstallation ni remise à zéro. Refais l’inventaire et vérifie l’historique après la mise à jour. Toute différence inattendue doit être expliquée avant de poursuivre les essais. La recette V0.12.0 a utilisé Android 0.11.3, code 13. Les mises à jour documentaires ne nécessitent ni changement de cette version ni installation.
