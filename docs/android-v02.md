# Synchroniser les trajets sur Android V0.2.0

Ouvre **Réglages → Compte et serveur de mesure** et connecte-toi. **Synchroniser tout** envoie les trajets clôturés absents du serveur et restaure les trajets de cet appareil disponibles dans l’espace privé. Cette action inclut les trajets supprimés uniquement du téléphone. Pour un trajet déjà enregistré sur le serveur dont les mesures divergent, la version serveur est restaurée.

La **synchronisation automatique** est désactivée au départ. Si tu l’actives, Android envoie les nouveaux trajets clôturés et applique les changements du serveur. Les suppressions uniquement sur le téléphone restent en place. Android programme une synchronisation après la clôture, à l’ouverture de l’application et périodiquement, lorsque le réseau est disponible. Android choisit l’heure d’exécution des tâches d’arrière-plan. Un trajet en cours reste local jusqu’à sa clôture.

Une suppression explicite dans l’espace Web est appliquée lors de la prochaine synchronisation sur les appareils du même compte. Si l’application retrouve une copie déjà associée au compte ou des mesures identiques, elle la supprime localement et bloque son renvoi. Si elle trouve le même identifiant dans un trajet dont elle ne peut pas établir qu’il s’agit de cette copie, elle conserve les mesures locales et signale le conflit dans le rapport. Une absence du serveur ne déclenche pas de suppression locale.

Le rapport indique les transferts terminés, restaurations, divergences ou échecs. Une synchronisation interrompue peut être relancée. Les trajets déjà reçus conservent leur identifiant et ne sont pas dupliqués.

## Essai isolé sur téléphone

Suis le [guide ADB](android-v01.md#vérification-adb-sur-un-téléphone) et remplace la classe demandée par `ch.chaxiraxi.networkmapper.LocalSyncInteropTest`. Utilise un serveur V0.2.0 de développement avec une base jetable, un certificat de test vérifié et les deux comptes synthétiques. Le test exige le paquet Android isolé et une base locale vide. Le paquet principal et les données réelles restent hors de l’essai.
