# Synchroniser et restaurer les trajets sur Android

Ouvre **Réglages → Compte et serveur de mesure** et connecte-toi. **Synchroniser tout** envoie les trajets clôturés absents du serveur et restaure les trajets de cet appareil disponibles dans l’espace privé. Cette action inclut les trajets supprimés uniquement du téléphone. Pour un trajet déjà enregistré sur le serveur dont les mesures divergent, la version serveur est restaurée.

La **synchronisation automatique** est désactivée au départ. Si tu l’actives, Android envoie les nouveaux trajets clôturés et applique les changements du serveur. Les suppressions uniquement sur le téléphone restent en place. Android programme une synchronisation après la clôture, à l’ouverture de l’application et périodiquement, lorsque le réseau est disponible. Android choisit l’heure d’exécution des tâches d’arrière-plan. Un trajet en cours reste local jusqu’à sa clôture.

Une suppression explicite dans l’espace Web est appliquée lors de la prochaine synchronisation sur les appareils du même compte. Si l’application retrouve une copie déjà associée au compte ou des mesures identiques, elle la supprime localement et bloque son renvoi. Si elle trouve le même identifiant dans un trajet dont elle ne peut pas établir qu’il s’agit de cette copie, elle conserve les mesures locales et signale le conflit dans le rapport. Une absence du serveur ne déclenche pas de suppression locale.

Le rapport indique les transferts terminés, restaurations, divergences ou échecs. Une synchronisation interrompue peut être relancée. Les trajets déjà reçus conservent leur identifiant et ne sont pas dupliqués.

## Essai isolé sur téléphone

Suis le [guide ADB](android-v01.md#vérification-adb-sur-un-téléphone) et remplace la classe demandée par `ch.chaxiraxi.networkmapper.LocalSyncInteropTest`. Utilise un serveur de développement compatible avec la version Android testée, une base jetable, un certificat de test vérifié et deux comptes fictifs. Le test exige le paquet Android isolé et une base locale vide. Si la variante contient déjà des trajets, fais l’essai dans un environnement isolé disponible. Garde le paquet principal et ses données hors de la recette.

### Vérifier un déclenchement de synchronisation

Lance séparément `LocalScheduledSyncInteropTest` sur `.v01test` avec les arguments d’interopérabilité et, pour l’attente étendue, `-e extendedJobObservation true`. Le test crée un trajet fictif, active la synchronisation pour le compte de test via `AccountModel`, observe la tâche 301, vérifie la réception du trajet, puis désactive la synchronisation et vérifie l’absence des tâches 300 et 301. Garde le verrou et la veille dans leur état initial. Pour une mesure sous verrou, constate le verrou avant et après sans réveiller le téléphone.

L’argument étendu porte l’attente d’un déclenchement spontané à 120 secondes, contre 15 par défaut. Le résultat `jobTrigger=spontaneous` prouve que le transfert a eu lieu avant le repli. `jobTrigger=targeted-shell-fallback` indique que le test a dû déclencher la tâche 301 de `.v01test` et ne prouve pas son déclenchement spontané. La recette V0.12.0 a observé un déclenchement spontané avec le téléphone verrouillé.

### Vérifier la participation avec 500 trajets locaux

Utilise un compte neuf réservé au test et une variante isolée vide, sans session active, compte connecté ou synchronisation automatique. Exécute `LocalFiveHundredPrivacyInteropTest` avec `fiveHundredEnabled=true`, `interopBaseUrl`, `tlsCertificate`, `fixtureUsername` et `fixturePassword`. Passe `fiveHundredPhase=prepare` au premier lancement. Le test synchronise explicitement 200 trajets fictifs, crée ensuite 300 trajets supplémentaires en local et compare les empreintes des 200 trajets sur le serveur.

Entre les deux phases, active la participation du **compte fictif** depuis le Web. Contrôle que seuls les 200 trajets déjà envoyés peuvent contribuer. Avec la même variante, le même compte et le même serveur, lance ensuite `fiveHundredPhase=verify`. Le test vérifie les 500 trajets locaux, les empreintes des 200 sur le serveur et l’absence des 300 autres, puis supprime uniquement ses trajets locaux et son marqueur de test. Les données serveur restent dans la base de recette jetable. Relève les agrégats et l’empreinte globale sans relever les UUID ni les coordonnées. Si la recette est interrompue entre les phases, conserve la variante et son marqueur pour reprendre, plutôt que d’effacer les données de l’application.

## Rattachement d’un appareil en V0.9.2

Dans **Réglages → Compte et serveur de mesure**, connecte-toi par identifiant et mot de passe ou avec un jeton personnel. Le serveur vérifie l’UUID aléatoire de cette installation dans le compte auquel tu viens de te connecter. Avec une authentification valide, le test de débit NUC fonctionne même si aucun appareil n’est rattaché.

Si le serveur ne connaît pas l’installation, choisis **Rattacher ce téléphone**, puis **Créer un nouvel appareil** ou sélectionne explicitement un appareil existant. Pour distinguer deux appareils du même modèle, la liste affiche un repère et la première mesure encore associée à chacun. La confirmation ne lance ni envoi de trajet ni restauration. Ton réglage de synchronisation automatique reste enregistré. L’envoi et la synchronisation reprennent seulement quand l’identité est résolue. Une panne du service de rattachement laisse les trajets disponibles sur le téléphone.

L’application peut renseigner le fabricant, le modèle et la version Android. La date d’installation concerne l’application et le temps depuis le dernier redémarrage est **mesuré à l’instant du relevé**. Ce temps inclut la veille. L’âge physique et la date de dernière réinitialisation restent inconnus. La disponibilité commerciale du modèle, si connue, est donnée pour le marché indiqué. La première mesure affichée correspond au plus ancien trajet encore associé au sein du compte.

Le Web affiche ces données dans **Paramètres → Personnel → Mes appareils**. Les anciens appareils peuvent apparaître avec un profil incomplet.

[Android PackageInfo.firstInstallTime](https://developer.android.com/reference/android/content/pm/PackageInfo#firstInstallTime) · [Android SystemClock.elapsedRealtime](https://developer.android.com/reference/android/os/SystemClock#elapsedRealtime())

## Assistant de restauration en V0.9.3

Après connexion et reconnaissance de l’appareil, ou après un rattachement confirmé, Android propose l’**Assistant de restauration**. Tu peux aussi l’ouvrir dans **Réglages → Compte et serveur de mesure**.

L’assistant affiche le nombre de trajets manquants, même s’il est de zéro. Il distingue le volume des ZIP téléchargés du volume des données décompressées. Une taille indisponible est signalée. L’espace réellement nécessaire dépend aussi de la base locale et des fichiers temporaires.

**Restaurer** télécharge seulement les trajets manquants de l’appareil rattaché. Cette action ne transmet aucun trajet, n’écrase pas les copies présentes et ne déclenche pas la synchronisation automatique. Si tu interromps l’opération, les trajets déjà restaurés restent disponibles. Utilise **Actualiser** pour reprendre avec le nombre de trajets restant sur le serveur. Les trajets supprimés définitivement sur le serveur ne sont pas restaurés.

**Synchroniser tout** reste une opération distincte dans les deux sens. En cas de divergence, la version serveur a priorité. Les trajets supprimés uniquement de ce téléphone peuvent être restaurés par une action manuelle. La synchronisation automatique respecte ces suppressions locales.
