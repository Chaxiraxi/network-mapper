# Recette de Network Mapper V1

Cette grille relie les parcours du projet aux résultats attendus et aux tests qui les vérifient. Pour reproduire une anomalie, partir de la version et de la population indiquées, puis tester les cas limites de la rubrique.

- [Compte et synchronisation](#compte-et-synchronisation) · 6 scénarios
- [Enregistrement sur le téléphone](#enregistrement-sur-le-téléphone) · 2 scénarios
- [Historique et carte](#historique-et-carte) · 4 scénarios
- [Diagnostic et qualité](#diagnostic-et-qualité) · 5 scénarios
- [Calcul et réactivité](#calcul-et-réactivité) · 4 scénarios

## Conditions de vérification

Utiliser le NUC de développement avec des comptes fictifs et un stockage isolé. Pour les vérifications de migration, n’ouvrir qu’une copie cohérente déconnectée du réseau. Comparer les compteurs et les empreintes sans publier de position, de trajet, d’identifiant personnel ou de secret. Aucun essai ne doit modifier les préférences, les accès, le partage ou les données d’un compte réel.

Le [protocole serveur et navigateur](../server/tests/README.md) sépare les calculs indépendants, les réponses retardées simulées, l’API du NUC, les deux rendus et le cache des fonds de carte. Tester les thèmes clair, sombre et système, le clavier et le zoom. La vue mobile de Brave vérifie l’adaptation du site. Les essais Android utilisent le téléphone physique.

Sur Android, réserver `.inventory` à [l’inventaire en lecture seule](android-inventory.md). Faire les essais d’écriture dans [la variante isolée](android-restore-interop.md) avec des mesures fictives. Vérifier l’identité du paquet, le certificat de signature et l’absence d’enregistrement personnel avant chaque installation. Séparer les essais d’interface sur écran disponible, les tests sans écran requis et les essais avec verrou constaté avant et après. Ne changer ni la veille, ni le déverrouillage. Valider toute mise à niveau par comparaison des inventaires, de la version et de l’empreinte de l’APK.

Après chaque migration, restauration, retrait d’accès, rétablissement de service ou synchronisation, vérifier les données et les droits résultants. Un test désactivé, ignoré ou interrompu reste à exécuter pour toute fonction à laquelle il s’applique.

## Résultats de la recette V0.12.0

La recette du 1ᵉʳ janvier 2027 a utilisé le NUC et un téléphone Android 16. Le paquet personnel est resté en V0.11.3, code 13. Les sources Android de production n’ont pas changé. Les inventaires avant et après comptent 25 trajets, 388 395 événements, aucun enregistrement actif et une empreinte globale identique.

- Sur les 500 trajets fictifs du téléphone, 200 ont été envoyés, vérifiés par leur empreinte puis rendus visibles dans les agrégats d’un compte témoin. Les 300 autres sont restés sur le téléphone. Après retrait, le compte n’avait plus accès aux résultats communautaires.
- Le téléphone déverrouillé a servi à vérifier le trajet actif, le détail après arrêt automatique avec ou sans coupe, la restauration, le changement d’apparence pendant un enregistrement et les suppressions. Les positions et les délais du détecteur d’immobilité sont simulés. Les tests de débit via ADB vérifient le protocole sur le NUC et ne mesurent pas les performances du réseau public.
- Sous verrou constaté avant et après, les notifications, les actions, le refus de permission et la persistance locale ont été exercés. Après deux premiers essais lancés par commande ciblée, un autre essai avec une fenêtre d’observation de 120 secondes a synchronisé le trajet spontanément en moins de neuf secondes. Ce résultat ne constitue pas un délai garanti par Android.
- Le navigateur et le NUC ont donné les mêmes résultats sur les vingt vues de comparaison avec l’API classique. Le Worker en a traité seize, le NUC les quatre autres. Le [test de glissement](performances-cartes.md#pendant-le-glissement) a également été contrôlé en WebGL et en Canvas. Les sept tailles de la vue Comparaison ont conservé la position du haut de carte pendant les 5 923 images observées.

## Restauration et reprise en V0.12.1

Le [guide serveur](../server/README.md) décrit les commandes. Les deux [scénarios de reprise](../server/tests/README.md) utilisent uniquement des données fictives dans des volumes Docker isolés du service public.

1. Sur une installation vierge, vérifier la création d’un compte, l’accès privé, les inscriptions fermées et le protocole historique de débit. Créer des trajets, contrôler les archives et faire une sauvegarde SQLite cohérente.
2. Restaurer la sauvegarde sur un autre volume. Relire les octets du fichier restauré avant de lancer le service. Vérifier son empreinte, son intégrité, les clés étrangères et les archives de ce premier état.
3. Sur le volume actif de test, changer de version, ajouter un compte et un trajet, en supprimer un autre, modifier des préférences et suspendre le partage. Remettre l’image précédente puis reprendre l’image récente. À chaque étape, contrôler que les nouvelles écritures, la suppression et le refus d’accès communautaire sont toujours effectifs.
4. Vérifier que le script refuse une configuration altérée, un mauvais identifiant d’image, une liste d’empreintes incomplète, une opération concurrente et une reprise devenue obsolète après rotation.

Le passage de la V0.12.0 à la V0.12.1 puis le retour ont été vérifiés sur le NUC dans les deux scénarios. Une installation vierge en HTTPS direct sur Windows a également passé deux démarrages avec le même dossier de données. Aucun retour arrière n’a été effectué sur la base de production.

## Vérifications pour la livraison V1.0.0

Sur le NUC, reprendre les scénarios ci-dessous et les [mesures de navigation](performances-cartes.md) sur l’image candidate. Vérifier les réponses visibles du navigateur avec l’utilisateur connecté, puis les routes privées sans session. Comparer en HTTPS les octets de la page et des ressources avec ceux du candidat. Confirmer la version déclarée par le service, l’image réellement lancée, l’empreinte du binaire, la sauvegarde et les compteurs de données. L’ancien client doit encore pouvoir se connecter.

Pour le téléphone, l’APK de la V1.0.0 porte le code 14. L’APK précédent de la refonte est la V0.11.3 de code 13. Les changements attendus dans la configuration de production Android se limitent à ces deux valeurs de version. Vérifier les sources, les ressources, les permissions demandées, les paquets et le signataire. Tester l’interopérabilité dans la variante isolée sur téléphone physique. Contrôler l’[inventaire privé](android-inventory.md), la sauvegarde et l’absence de trajet en cours avant l’installation en place. Après installation, comparer l’empreinte de l’APK, l’inventaire et la date d’installation initiale. Les vérifications d’interface de la V0.12.0 restent pertinentes pour les écrans et les fonctions dont les sources et les ressources sont identiques.

Les [indicateurs du guide](guide-web.md#comprendre-une-note-de-qualité) ont été vérifiés sur plusieurs populations de test. Une seule personne a contribué sur l’instance de production lors de la recette. La comparaison indépendante exclut son compte et ne peut donc pas y conclure à une panne de son téléphone. La [politique de confidentialité](politique-confidentialite.md) décrit aussi les risques de déduction lorsque les seuils descendent à un compte.

### Rejouer les tests Android sur les deux variantes

La configuration de compilation habituelle n’expose pas la tâche `testReleaseUnitTest`. Pour la faire apparaître uniquement lors de la recette, enregistrer le bloc suivant dans le fichier temporaire `%TEMP%\enable-release-unit-tests.init.gradle`, à l’extérieur du dépôt.

```groovy
gradle.beforeProject { project ->
    if (project.path == ':app') {
        project.pluginManager.withPlugin('com.android.application') {
            project.androidComponents.beforeVariants(project.androidComponents.selector().withBuildType('release')) {
                it.enableUnitTest = true
            }
        }
    }
}
```

Depuis la racine du projet et avec le chemin du fichier temporaire, lancer les deux jeux de tests et les analyses Lint. Le bloc n’installe rien sur le téléphone.

```powershell
.\gradlew.bat -I "$env:TEMP\enable-release-unit-tests.init.gradle" :app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease
```

Les rapports XML de la V1.0.0 indiquent 78 tests réussis par variante, sans échec ni test ignoré. Lint a relevé 28 avertissements par variante et aucune erreur. Les avertissements concernent les textes d’interface, les commutateurs et les versions de dépendances. Pour l’APK livré, contrôler séparément le [paquet et le certificat](android-inventory.md) sur le fichier signé.

## Compte et synchronisation

### Inscription et authentification

Créer en mode ouvert et sur invitation, vérifier le refus en mode fermé. Se connecter par session et par jeton, révoquer puis vérifier le refus de la requête suivante. Le débit historique reste indépendant.

[`registration_independent_test`](../server/app/registration_independent_test.go) · [`v01_test`](../server/app/v01_test.go) · [`LocalServerInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalServerInteropTest.java)

### Trajets privés

Envoyer un trajet clôturé ou interrompu puis le relire. Interrompre un envoi avant validation, répéter après validation et rejouer une archive différente sous le même identifiant. Vérifier l’absence d’écriture partielle et l’unicité de la version canonique.

[`v01_test`](../server/app/v01_test.go) · [`sync_test`](../server/app/sync_test.go) · [`LocalServerInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalServerInteropTest.java) · [`LocalSyncInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalSyncInteropTest.java)

### Téléphone et restauration

Ouvrir deux appareils du même compte. Après réinstallation simulée, retrouver l’appareil connu ou le rattacher. Vérifier l’aperçu des volumes, le choix du lot, l’interruption et la reprise. Un appareil ne reçoit jamais les trajets de l’autre.

[`device_identity_independent_test`](../server/app/device_identity_independent_test.go) · [`restore_manifest_independent_test`](../server/app/restore_manifest_independent_test.go) · [`LocalDeviceIdentityInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalDeviceIdentityInteropTest.java) · [`LocalRestoreAssistantInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalRestoreAssistantInteropTest.java) · [`LocalRestoreUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalRestoreUiTest.java) · [`DeviceDisclosureUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/DeviceDisclosureUiTest.java)

### Suppressions et synchronisation

Effacer localement puis lancer une synchronisation automatique et une complète. Seule la complète rétablit la copie locale et envoie les trajets absents du serveur. Une suppression Web est appliquée à tous les téléphones et résiste à la synchronisation suivante.

[`sync_test`](../server/app/sync_test.go) · [`LocalSyncInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalSyncInteropTest.java) · [`LocalScheduledSyncInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalScheduledSyncInteropTest.java) · [`SessionDeletionTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/SessionDeletionTest.java)

### Consentement et seuils

Avec 500 trajets locaux dont 200 synchronisés, activer la participation. Les 200 sont inclus sans envoyer les 300 autres. Tester quatre seuils, un changement pendant une confirmation, les filtres rares, la suspension, la reprise, le retrait en cours de lecture et le dernier trajet supprimé.

[`community_independent_test`](../server/app/community_independent_test.go) · [`suspension_independent_test`](../server/app/suspension_independent_test.go) · [`consent_thresholds_independent_test`](../server/app/consent_thresholds_independent_test.go) · [`LocalFiveHundredPrivacyInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalFiveHundredPrivacyInteropTest.java)

### Historique portable

Exporter et réimporter un trajet et un lot Web et Android. Corriger les rattachements, rejeter une archive incomplète et repérer les doublons avant écriture.

[`portability_independent_test`](../server/app/portability_independent_test.go) · [`portability_limits_test`](../server/app/portability_limits_test.go) · [`LocalPortabilityInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalPortabilityInteropTest.java) · [`TripImportTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/TripImportTest.java) · [`SessionExportTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/SessionExportTest.java)

## Enregistrement sur le téléphone

### Carte et direct Android

Pendant un trajet, le bouton sous l’arrêt ouvre le bon détail. Ajouter des mesures pendant une sélection puis recréer l’écran et arrêter. Contrôler la carte d’un trajet de 10 800 points et le retour dans Trajets. Changer de thème pendant l’enregistrement. Vérifier la poursuite des mesures dans le même trajet et la lisibilité des commandes.

[`LiveTripUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LiveTripUiTest.java) · [`ActiveTripNavigationUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/ActiveTripNavigationUiTest.java) · [`ActiveTripNavigationTest`](../app/src/test/java/ch/chaxiraxi/networkmapper/ActiveTripNavigationTest.java) · [`TripMapPanelTest`](../app/src/test/java/ch/chaxiraxi/networkmapper/TripMapPanelTest.java) · [`ThemeInstrumentedTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/ThemeInstrumentedTest.java)

### Rappel, arrêt et fin conservée

Régler séparément le rappel et l’arrêt automatique. Simuler une marche qui reprend deux secondes avant la fin du délai, une longue absence de localisation et une notification non autorisée. Comparer **Continuer**, **Arrêter** et l’absence de réponse avec ou sans suppression de la période d’attente. Vérifier la clôture à la bonne date, les limites à la nanoseconde près, l’archive, les autres trajets et les écritures tardives. L’essai de la notification sur le téléphone doit garder le verrou en place.

[`StationaryTripIndependentTest`](../app/src/test/java/ch/chaxiraxi/networkmapper/StationaryTripIndependentTest.java) · [`StationaryStorageInstrumentedTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/StationaryStorageInstrumentedTest.java) · [`StationaryReminderInstrumentedTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/StationaryReminderInstrumentedTest.java) · [`StationaryControllerInstrumentedTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/StationaryControllerInstrumentedTest.java) · [`StationarySettingsUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/StationarySettingsUiTest.java) · [`StationaryTripDetailsUiTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/StationaryTripDetailsUiTest.java) · [`RecordingServiceTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/RecordingServiceTest.java)

## Historique et carte

### Itinéraires

Vérifier les sens aller et retour, villes, fusion avec inversion et séparation. Renommer puis remettre le nom automatique. Examiner les graphiques, filtres, périodes et appareils. Dans les [aperçus de la liste et du détail](../server/tests/itinerary-tiles.cjs), le fond suit les thèmes sans altérer le tracé. Vérifier le cache du navigateur, l’absence de requête pour les éléments défilés rapidement, la panne de tuiles et le [cadrage de la projection](../server/tests/itinerary-projection.cjs) sur 1 000 scénarios, y compris les passages à l’antiméridien.

[`itinerary_independent_test`](../server/app/itinerary_independent_test.go) · [`itinerary_scale_test`](../server/app/itinerary_scale_test.go) · [`itinerary_places_test`](../server/app/itinerary_places_test.go) · [`itinerary_places_independent_test`](../server/app/itinerary_places_independent_test.go) · [`itinerary_comparison_independent_test`](../server/app/itinerary_comparison_independent_test.go) · [`itinerary_corrections_independent_test`](../server/app/itinerary_corrections_independent_test.go) · [`itinerary_tiles_test`](../server/app/itinerary_tiles_test.go)

### Zones et taux

Pour 10 secondes coupées puis 90 secondes connectées, une session donne 10 % pour les deux indicateurs. Deux sessions distinctes donnent 10 % et 50 %. Comparer deux téléphones à poids égal, exclure les non attribués des moyennes. Vérifier les périodes historiques de 90 jours en commençant par la fenêtre la plus récente non vide et en appliquant le seuil après filtrage. Rejouer la [première sélection et le retrait avec une réponse en vol](../server/tests/community-suspension-race.cjs). Passer de la grille aux hexagones et à la chaleur en vérifiant les bords. Rejouer le [découpage indépendant des segments](../server/tests/hex-crosscheck.py). La chaleur ne doit pas déborder des zones autorisées ni modifier la valeur affichée au clic. Vérifier l’équivalence de l’API classique et des tuiles dans les [vingt vues de contrôle](../server/tests/map-tile-parity.py). Relever la demande de données au premier cadrage, l’aperçu et la requête de fin de mouvement après 180 ms, la conservation des durées aux bords et le retour sur une vue en cache via la [mesure navigateur](../server/tests/map-browser-benchmark.cjs).

[`map_geometry_test`](../server/app/map_geometry_test.go) · [`map_independent_test`](../server/app/map_independent_test.go) · [`map_dual_rate_independent_test`](../server/app/map_dual_rate_independent_test.go) · [`map_hex_independent_test`](../server/app/map_hex_independent_test.go) · [`map_transport_independent_test`](../server/app/map_transport_independent_test.go)

### Préférences par compte

Sélectionner deux téléphones parmi trois puis ajouter les trajets non attribués. Contrôler le détail des zones, les notes, les tracés et l’étendue. Enregistrer un indicateur et choisir une apparence pour les valeurs absentes. Se déconnecter et changer de compte. Vérifier le retour aux réglages du premier compte sur un autre navigateur, avec le thème propre au navigateur, le mode Personnel, tout l’historique et tous les téléphones. Vérifier le filtre ouvert à 320 et 390 pixels de large et les réponses tardives. Le [test de mise en page](../server/tests/map-preferences-responsive.cjs) vérifie aussi les largeurs intermédiaires.

[`map_preferences_independent_test`](../server/app/map_preferences_independent_test.go)

### Stabilité de la synthèse et des filtres

Dans Trajets, ouvrir le sélecteur de téléphones et vérifier que sa hauteur s’aligne avec les autres commandes, en clair et en sombre. Dans Comparaison, garder les quatre tuiles visibles à leur emplacement. Lors d'un déplacement ou d’un zoom, le chargement remplace les chiffres. Mesurer le haut de la carte et la position de défilement pendant le calcul, après la réponse tardive, avec ou sans référence, en erreur puis après retrait de l’accès. Les détails conditionnels et les explications peuvent s’étendre sous la carte. Refaire ces essais sur un téléphone simulé par la largeur du navigateur et sur un écran d’ordinateur.

[`map-layout-independent.cjs`](../server/tests/map-layout-independent.cjs) · [`map-preferences-responsive.cjs`](../server/tests/map-preferences-responsive.cjs) · [`community-suspension-race.cjs`](../server/tests/community-suspension-race.cjs)

## Diagnostic et qualité

### Comparaison et confiance

Exclure le compte entier. Sur 50 minutes observées, 40 comparables, retrouver 5 minutes de coupure contre 2 min 36 s attendues. Vérifier l’écart de 6 points, les références sans même opérateur, l’absence de preuve indépendante et l’historique sans hypothèse récente.

[`compare_independent_test`](../server/app/compare_independent_test.go) · [`compare_context_independent_test`](../server/app/compare_context_independent_test.go) · [`hypothesis_independent_test`](../server/app/hypothesis_independent_test.go) · [`confidence_independent_test`](../server/app/confidence_independent_test.go) · [`diagnostic_independent_test`](../server/app/diagnostic_independent_test.go)

### Pondération des comparaisons

Dans un premier contexte, un téléphone perd 10 secondes au cours d’un trajet de 10 secondes et reste connecté pendant un second trajet de 90 secondes. Un autre téléphone reste connecté pendant une heure. Le taux cumulé de référence est de 5 % et la moyenne par trajet de 25 %. Avec un second contexte à 20 % et des durées personnelles dans un rapport de 3 à 1, les taux deviennent 8,75 % et 23,75 %. Vérifier qu’un changement d’opérateur ne duplique pas un même trajet.

[`compare_trip_rates_independent_test`](../server/app/compare_trip_rates_independent_test.go)

### Détails du diagnostic

Sur les six minutes réparties entre deux cellules, retrouver 100 s sans Internet, trois coupures distinctes, deux retours confirmés, deux trajets touchés sur trois et une qualité de 60,185/100. Comparer les sondes de 30 et 270 ms pour vérifier la moyenne de 150 ms. Tester la fraîcheur du signal à la limite de trois secondes. Sur une copie privée à un téléphone, comparer la synthèse mondiale à l’[oracle SQL indépendant](../server/tests/diagnostic-oracle.py).

[`personal_diagnosis_independent_test`](../server/app/personal_diagnosis_independent_test.go)

### Débit et qualité

Distinguer un compteur absent, zéro octet et une coupure. Conserver réception et envoi par seconde avec montée en charge et incertitude du GPS. Une zone observée entièrement coupée vaut zéro. Les notes partielles et estimées le signalent.

[`quality_archive_test`](../server/app/quality_archive_test.go) · [`quality_calibration_independent_test`](../server/app/quality_calibration_independent_test.go) · [`quality_independent_test`](../server/app/quality_independent_test.go) · [`quality_windows_independent_test`](../server/app/quality_windows_independent_test.go) · [`transfer_windows_independent_test`](../server/app/transfer_windows_independent_test.go) · [`LocalQualityMapInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalQualityMapInteropTest.java) · [`LocalThroughputWindowsInteropTest`](../app/src/androidTest/java/ch/chaxiraxi/networkmapper/LocalThroughputWindowsInteropTest.java) · [`ThroughputLocalizationTest`](../app/src/test/java/ch/chaxiraxi/networkmapper/ThroughputLocalizationTest.java) · [`ThroughputWindowsTest`](../app/src/test/java/ch/chaxiraxi/networkmapper/ThroughputWindowsTest.java)

### Qualité communautaire

Avec deux téléphones qui perdent respectivement 100 % et 0 % de la connexion, vérifier une note de 50 lorsque seule la disponibilité compte. Avec des débits de 0 et 50 Mbit/s, des durées inférieures à une minute et les autres composantes absentes, attendre également 50. Faire varier la durée et le nombre d’appareils par compte. Comparer à un calcul indépendant sur 64 cellules, 434 couples téléphone-zone et six valeurs des seuils. Le test couvre 220 notes publiables. Contrôler chaque sens de débit, la latence et la stabilité avant de calculer la note de chaque téléphone. Vérifier qu’une source voisine reste admissible quand elle sort de l’écran, y compris à l’antiméridien. Couvrir les mesures trop rares, les périodes distinctes, les données en attente d’indexation, le changement de grille, le retrait du consentement et les réponses en cache. Après un passage par les paramètres, vérifier que la légende correspond toujours à l’indicateur, avec les trois thèmes et les trois représentations. Dans la même cellule dense, les 330 000 intervalles des trois comptes donnent 48,4058/100.

[`community_quality_population_test`](../server/app/community_quality_population_test.go) · [`community_quality_independent_test`](../server/app/community_quality_independent_test.go) · [`community_quality_dense_test`](../server/app/community_quality_dense_test.go) · [`map-preferences-responsive.cjs`](../server/tests/map-preferences-responsive.cjs)

## Calcul et réactivité

### Indexation et redémarrage

Faire migrer une copie privée hors réseau. Comparer les empreintes d’archives avec l’original. Rejouer l’indexation avec lecteurs simultanés et volume temporaire par défaut puis explicite, avec 20 000 intervalles, et redémarrer.

[`map_index_stress_test`](../server/app/map_index_stress_test.go) · [`map_scratch_test`](../server/app/map_scratch_test.go) · [`projection_test`](../server/app/projection_test.go)

### Carte dans le navigateur

Faire défiler la carte pendant deux secondes puis attendre la fin du geste. Vérifier un seul lot de mesures si la vue y tient, aucune requête au changement de palette et aucun nouveau transfert de mesures au retour sur une vue privée encore valide. Rejouer les réponses tardives, la perte du contexte WebGL, le rendu Canvas et la déconnexion du compte. Refaire ces essais en carrés et en hexagones avec les tracés visibles sur le NUC.

[`map_transport_independent_test`](../server/app/map_transport_independent_test.go) · [`map-browser-benchmark.cjs`](../server/tests/map-browser-benchmark.cjs) · [`map-tile-parity.py`](../server/tests/map-tile-parity.py) · [`map_workload_linux_test`](../server/app/map_workload_linux_test.go)

### Calcul local des zones détaillées

Vérifier le temps perdu, les deux taux, les composantes et les notes par téléphone. Les deux portions d’une même coupure comptent une seule fois dans la fiche et les graphiques. Comparer les résultats au calcul Go, y compris avec des durées non entières. Une vue trop large ou trop chargée reçoit un résumé. Tester aussi la comparaison sur référence publiable, un Worker indisponible, l’annulation et une version de format inconnue.

[`map_worker_independent_test`](../server/app/map_worker_independent_test.go) · [`map-math-independent.cjs`](../server/tests/map-math-independent.cjs) · [`map-math-oracle.py`](../server/tests/map-math-oracle.py) · [`map-worker-independent.cjs`](../server/tests/map-worker-independent.cjs)

### Cache des mesures et du fond de carte

Faire un aller, un retour partiel et un retour complet à zoom constant avec les tracés visibles, en carrés, en hexagones et en chaleur. Dans une zone couverte par deux vues, vérifier la continuité du tracé et l’absence de transfert de mesures, de tâches de calcul et de demandes d’images récentes. Une bande non couverte exige une demande, même entre deux zones connues. Répéter sur une zone vide. Revalider les droits avant toute restitution partagée, retirer les données devenues inaccessibles et contrôler les changements de compte, de seuils, de révision, de date, de versions d’index et de processus. Comparer les mesures sur le même jeu de 120 000 intervalles avec les [résultats de navigation](performances-cartes.md). Rejouer huit positions en diagonale avec le tracé visible. Tant que le bouton de la souris reste enfoncé, même plus de 180 ms, la zone déjà explorée et sa portion de tracé doivent suivre le geste. Vérifier les pixels dans Canvas et le rendu final avec WebGL. Après relâchement, retarder une réponse. Les mesures déjà en mémoire restent visibles. Une bande que le serveur a confirmée vide pour ce compte et ces filtres n’impose pas de transfert. Sans cette confirmation, une absence de mesures à l’écran ne prouve rien. Contrôler l’antiméridien, les limites de résolution et les [bandes très fines](../server/tests/map-path-bands-rounding.cjs). Vérifier qu’un refus lié aux bandes déclenche au plus une demande de tracé complet et qu’un refus d’accès ne déclenche aucune répétition.

[`map-pan-cache.cjs`](../server/tests/map-pan-cache.cjs) · [`map-transport-independent.cjs`](../server/tests/map-transport-independent.cjs) · [`cache_independent_test`](../server/app/cache_independent_test.go) · [`map_fragment_selection_test`](../server/app/map_fragment_selection_test.go) · [`map-pan-diagonal.cjs`](../server/tests/map-pan-diagonal.cjs) · [`map_empty_coverage_test`](../server/app/map_empty_coverage_test.go) · [`map_path_bands_independent_test`](../server/app/map_path_bands_independent_test.go)
