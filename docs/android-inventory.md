# Inventaire Android avant et après mise à niveau

Le script Gradle limite les sources du paquet `.inventory` à la seule classe `ReadOnlyMainInventoryTest`. Ce test opt-in ne lance aucune activité et ne lit que `uuid`, `status` et le nombre de lignes d’événements dans la base existante ouverte en lecture seule. Il renvoie uniquement le nombre de trajets, le nombre d’événements, le nombre de sessions actives et une empreinte globale. L’empreinte est le SHA-256 des UUID en minuscules triés, chacun suivi d’un LF, y compris le dernier ; aucun UUID individuel n’est affiché.

Depuis la racine du dépôt, construire uniquement l’APK de test :

```powershell
.\gradlew.bat -I gradle/readonly-inventory.init.gradle :app:assembleDebugAndroidTest
```

L’APK `app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk` doit déclarer le paquet `ch.chaxiraxi.networkmapper.inventory`, cibler `ch.chaxiraxi.networkmapper` et être signé avec le même certificat que l’APK principal installé. Vérifier ces trois points avec les outils SDK `aapt` et `apksigner` avant installation. La configuration de signature debug locale doit correspondre à celle du téléphone ; sinon arrêter.

Choisir explicitement le téléphone avec `$DeviceSerial`. Avant installation **et avant exécution**, vérifier qu’aucun `RecordingService` n’est actif. Installer uniquement l’APK de test ; ne pas installer l’APK debug principal, ni désinstaller ou effacer l’application principale. Exécuter uniquement la classe ci-dessous, jamais la suite instrumentée complète sur le paquet principal :

```powershell
adb -s $DeviceSerial install -r app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb -s $DeviceSerial shell am instrument -w -r `
  -e class ch.chaxiraxi.networkmapper.ReadOnlyMainInventoryTest `
  -e readOnlyMainInventory true `
  ch.chaxiraxi.networkmapper.inventory/androidx.test.runner.AndroidJUnitRunner
```

Comparer les nombres et l’empreinte avant/après ; le test échoue si une session active est détectée. Sans l’argument explicite, il est ignoré. Conserver le paquet `.inventory` pour les contrôles ultérieurs ; ne pas exposer de données individuelles.
