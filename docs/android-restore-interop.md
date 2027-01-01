# Recette Android isolée

Utilise exclusivement `ch.chaxiraxi.networkmapper.v01test`, un serveur HTTPS de développement et des comptes fictifs. Le [guide ADB](android-v01.md#vérification-adb-sur-un-téléphone) vérifie le paquet, la cible et les certificats avant installation, puis réserve un reverse temporaire. Sélectionne les classes explicitement. Lance les interfaces si l’écran est déjà disponible et garde la veille et le verrouillage dans leur état initial.

Depuis la racine du dépôt, `.\gradlew.bat :app:testDebugUnitTest :app:lintDebug` vérifie le code sans téléphone. La recette V0.12.0 a exécuté 78 tests JVM, sans échec ni test ignoré. La compilation instrumentée ne vérifie pas l’exécution sur téléphone. Consigne les méthodes réellement exécutées ainsi que les tests ignorés ou interrompus.

## Assistant et certificat de développement

Pour tester l’interface avec le certificat local, crée un overlay temporaire hors dépôt à partir du certificat **public** PEM de l’instance.

```powershell
$certificatPublic = Read-Host 'Chemin du certificat public PEM fictif'
$overlay = Join-Path $env:TEMP ('network-mapper-ui-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path (Join-Path $overlay 'res\xml'), (Join-Path $overlay 'res\raw') -Force | Out-Null
Copy-Item -LiteralPath $certificatPublic -Destination (Join-Path $overlay 'res\raw\local_test_ca.pem') -ErrorAction Stop
@'
<network-security-config><domain-config cleartextTrafficPermitted="false"><domain includeSubdomains="false">127.0.0.1</domain><domain includeSubdomains="false">localhost</domain><trust-anchors><certificates src="@raw/local_test_ca"/></trust-anchors></domain-config></network-security-config>
'@ | Set-Content (Join-Path $overlay 'res\xml\local_test_security.xml') -Encoding UTF8
@'
<manifest xmlns:android="http://schemas.android.com/apk/res/android"><application android:networkSecurityConfig="@xml/local_test_security"/></manifest>
'@ | Set-Content (Join-Path $overlay 'AndroidManifest.xml') -Encoding UTF8
@'
gradle.beforeProject { project ->
    if (project.path == ':app') {
        project.pluginManager.withPlugin('com.android.application') {
            def overlay = new File(System.getenv('NM_ANDROID_TEST_OVERLAY'))
            project.android.sourceSets.named('debug') {
                manifest.srcFile(new File(overlay, 'AndroidManifest.xml'))
                res.srcDir(new File(overlay, 'res'))
            }
        }
    }
}
'@ | Set-Content (Join-Path $overlay 'overlay.init.gradle') -Encoding utf8
$previousOverlay = $env:NM_ANDROID_TEST_OVERLAY
try {
    $env:NM_ANDROID_TEST_OVERLAY = $overlay
    .\gradlew.bat -I gradle/adb-interop.init.gradle -I (Join-Path $overlay 'overlay.init.gradle') :app:assembleDebug :app:assembleDebugAndroidTest
    if ($LASTEXITCODE -ne 0) { throw 'Compilation de la variante TLS isolée en échec.' }
} finally {
    $env:NM_ANDROID_TEST_OVERLAY = $previousOverlay
}
```

Après l’overlay, reprends le [bloc d’installation vérifiée](android-v01.md#compiler-et-contrôler-les-apk-isolés). Il vérifie les deux APK avant la première installation. L’overlay limite la confiance à `localhost` et `127.0.0.1` dans la variante debug isolée. Retire le reverse créé pour l’essai quand il se termine.

`LocalRestoreAssistantInteropTest` exerce la restauration et sa reprise. `LocalRestoreUiTest` vérifie l’interface de restauration. `DeviceDisclosureUiTest` vérifie les messages de rattachement. Les deux premiers requièrent `interopEnabled=true`, `interopBaseUrl`, `tlsCertificate` et les mots de passe fictifs demandés par la classe. Garde les secrets hors du dépôt et des journaux.

## Enregistrement et permissions

| Parcours | Conditions de la recette |
| --- | --- |
| Interface et trajet actif | `ActiveTripNavigationUiTest`, `LiveTripUiTest`, `StationarySettingsUiTest`, `StationaryTripDetailsUiTest`. Écran disponible, trajet réel absent. La fiche d’arrêt sur immobilité est vérifiée avec et sans suppression du second délai, à partir de positions fictives. |
| Service | `RecordingServiceTest` avec `isolatedRecordingTest=true`. Localisation approximative autorisée sur la variante seule. Aucun compte, jeton ou NUC utilisable, auto désactivée, aucun trajet Room ni service actif. Le test nettoie ses deux trajets. Le service peut effectuer ses sondes ordinaires, sans transfert de position ni test de débit. |
| Thème et service | `ThemeInstrumentedTest`. Mêmes conditions, dont le garde qui refuse une session Room active orpheline. Le scénario d’interface demande les permissions de localisation approximative et précise, téléphone et notifications sur la variante. Le test séparé du garde Room ne requiert pas d’écran. |
| Notifications | `StationaryControllerInstrumentedTest`, `StationaryReminderInstrumentedTest`, `StationaryStorageInstrumentedTest`. Observations fictives. Pour le refus réel, utilise `realNotificationDenial=true` avec la permission refusée sur la variante seulement. Pour les actions Arrêter et Continuer, la permission doit être disponible. Constate le verrou avant et après les essais sous verrou. |
| Mesure HTTPS | `LocalThroughputWindowsInteropTest` utilise le reverse TLS et un compte de test. `TransferRequestPrivacyTest` contrôle les requêtes du moteur sur une cible locale. Ces essais ne requièrent ni trajet réel ni envoi de position. |

Le propriétaire décide des permissions temporaires de la variante. Relève leur état initial, exécute l’instrumentation et laisse le propriétaire rétablir cet état après la fin du test. Android peut arrêter le processus si une permission est révoquée pendant l’essai. Diffère le parcours lorsque l’écran ou les permissions nécessaires manquent.

Les [recettes de synchronisation et de participation](android-v02.md#essai-isolé-sur-téléphone) distinguent le déclenchement spontané du planificateur de son repli forcé et détaillent l’essai 500/200. Attends le rendu ou le dialogue attendu dans les tests d’interface. En cas de blocage, conserve les données existantes et limite le diagnostic à la variante et aux fixtures.
