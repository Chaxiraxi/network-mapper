# Test de restauration Android isolé

Ces tests exigent un téléphone ADB autorisé, un serveur de développement synthétique accessible en HTTPS et son certificat public. Ils ne doivent viser que `ch.chaxiraxi.networkmapper.v01test` et des comptes fictifs. Ils ne réveillent ni ne déverrouillent le téléphone. Le test d'interface est ignoré si l'écran n'est pas déjà disponible.

Pour tester l'interface avec le certificat local, créer un overlay temporaire hors dépôt, en remplaçant `$certificatPublic` par le chemin du certificat PEM de l'instance de test :

```powershell
$zoneTest = Join-Path $env:TEMP 'network-mapper-nuc-v072'
$overlay = Join-Path $zoneTest 'ui-overlay'
New-Item -ItemType Directory -Force (Join-Path $overlay 'res\xml'), (Join-Path $overlay 'res\raw') | Out-Null
Copy-Item -LiteralPath $certificatPublic -Destination (Join-Path $overlay 'res\raw\local_test_ca.pem')
@'
<network-security-config><domain-config cleartextTrafficPermitted="false"><domain includeSubdomains="false">127.0.0.1</domain><domain includeSubdomains="false">localhost</domain><trust-anchors><certificates src="@raw/local_test_ca"/></trust-anchors></domain-config></network-security-config>
'@ | Set-Content (Join-Path $overlay 'res\xml\local_test_security.xml') -Encoding UTF8
@'
<manifest xmlns:android="http://schemas.android.com/apk/res/android"><application android:networkSecurityConfig="@xml/local_test_security"/></manifest>
'@ | Set-Content (Join-Path $overlay 'AndroidManifest.xml') -Encoding UTF8
$dir = $overlay.Replace('\', '/')
@"
gradle.beforeProject { project ->
    if (project.path == ':app') {
        project.pluginManager.withPlugin('com.android.application') {
            project.android.sourceSets.named('debug') {
                manifest.srcFile('$dir/AndroidManifest.xml')
                res.srcDir('$dir/res')
            }
        }
    }
}
"@ | Set-Content (Join-Path $overlay 'overlay.init.gradle') -Encoding UTF8
.\gradlew.bat -I gradle/adb-interop.init.gradle -I (Join-Path $overlay 'overlay.init.gradle') :app:assembleDebug :app:assembleDebugAndroidTest
```

Vérifier les noms de paquet des deux APK avant installation : `ch.chaxiraxi.networkmapper.v01test` et `ch.chaxiraxi.networkmapper.v01test.test`. Installer uniquement ces APK avec `adb -s <telephone> install -r`, puis créer le reverse ciblé vers le port de l'instance de développement. Lancer explicitement les classes `LocalRestoreAssistantInteropTest`, `LocalRestoreUiTest` et `DeviceDisclosureUiTest` avec `AndroidJUnitRunner` ; les deux premières requièrent `interopEnabled=true`, `interopBaseUrl`, `tlsCertificate` (corps Base64 du certificat), et les mots de passe fictifs `alicePassword` et `bobPassword`. Ne pas inscrire ces valeurs dans le dépôt ni dans les journaux. Retirer le reverse créé à la fin des essais.

L'overlay modifie seulement le build debug suffixé et limite la confiance additionnelle au certificat fourni pour localhost. Il ne doit pas être utilisé pour un APK de production. Le test du planificateur appelle directement `SyncJob.configure` : il démontre la création et l'annulation des tâches, sans prétendre couvrir le changement de réglage dans l'interface ou leur exécution automatique.
