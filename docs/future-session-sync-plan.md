> Proposition d’évolution future, archivée le 3 décembre 2026. Le plan est conservé intégralement ci-dessous. Le choix des thèmes fait l’objet d’une implémentation distincte dans la version actuelle.

# Sauvegarde des sessions sur le NUC, gestion locale et thèmes

## 1. Comportement retenu

L’application permettra d’envoyer les sessions au NUC, de reprendre un envoi interrompu et de supprimer les enregistrements locaux sélectionnés.

Tes réponses fixent trois choix.

- L’auto-upload commence **après l’arrêt du trajet**.
- Les envois utilisent **la connexion choisie par Android**, y compris le Wi‑Fi.
- L’application conserve **un compte actif**, identifié par le jeton Bearer.

Les valeurs initiales proposées sont **auto-upload désactivé** et **thème suivant le système**. Les intervalles de mesure restent configurables, avec leurs valeurs actuelles de deux et soixante secondes par défaut.

Le livrable comprend l’application modifiée et le contrat du futur serveur. L’implémentation du service NUC reste une étape ultérieure.

## 2. Application, stockage et synchronisation

### Réglages et identification

Ajouter dans les réglages du NUC.

- Une case **« Envoyer automatiquement les sessions terminées »**.
- L’identité du compte reconnu par le serveur et l’état de son authentification.
- Un sélecteur **« Système / Clair / Sombre »**.

Le serveur fournit un identifiant utilisateur stable. Le client conserve cette identité avec celle du serveur pour attribuer les envois et reprendre les transferts après une rotation du jeton.

Un changement de jeton ou d’adresse déclenche une nouvelle vérification d’identité. Les sessions déjà associées conservent leur propriétaire et leur destination. Une file d’attente liée à un autre utilisateur est suspendue jusqu’au rétablissement du compte correspondant.

Les sessions enregistrées avant cette évolution restent initialement sans attribution serveur. Leur premier envoi manuel les associe au compte affiché au moment de la sélection.

### Identifiants et migration locale

Faire évoluer Room avec une migration conservant les sessions, observations, identifiants locaux et horodatages existants.

Chaque session reçoit un **UUID stable**, utilisable sur plusieurs téléphones sans collision. Les identifiants locaux des observations sont conservés et servent de curseurs d’envoi à l’intérieur de leur session.

Ajouter un suivi persistant contenant la destination, l’utilisateur, le dernier événement confirmé, la demande d’envoi et la dernière erreur. Le jeton reste protégé par Android Keystore.

Les états visibles seront notamment « Local uniquement », « En attente », « Envoi en cours », « Envoyé » et « Erreur ». Une session affichée comme envoyée correspond à ses données effectivement confirmées par le NUC.

### Auto-upload et envoi manuel

À la clôture d’une session, programmer son envoi si l’auto-upload est activé. Une session récupérée comme interrompue suit la même règle après sa clôture.

L’activation de la case concerne les prochaines clôtures, y compris celle d’un trajet actuellement enregistré. Les anciennes sessions restent disponibles pour un envoi manuel.

Dans l’historique, ajouter un mode de sélection multiple avec les actions.

- **Envoyer la sélection**.
- **Supprimer localement la sélection**.
- **Tout sélectionner** pour les sessions terminées.

Le détail d’une session comporte également un bouton d’envoi individuel. Relancer l’envoi d’une session déjà sauvegardée reprend son suivi existant.

Utiliser WorkManager pour conserver la file d’attente après fermeture de l’application ou redémarrage du téléphone. Les erreurs temporaires déclenchent une reprise avec temporisation. Les erreurs d’authentification suspendent les envois jusqu’à correction des réglages. [Travaux persistants Android](https://developer.android.com/develop/background-work/background-tasks/persistent/how-to/manage-work)

Les transferts sont sérialisés. Lorsqu’un enregistrement démarre, l’envoi en cours est interrompu proprement et reprend après sa clôture. Les mesures cellulaires gardent ainsi un trafic de diagnostic identifiable.

### Envoi incrémentiel

Le client lit les observations par pages, en ordre croissant d’identifiant. Chaque lot contient au maximum **500 observations et 512 Kio de JSON UTF‑8**.

Le curseur local avance uniquement après confirmation du serveur. Une coupure, une expiration ou une réponse perdue provoque la réémission du même lot. Le serveur reconnaît les observations déjà reçues grâce à leur identifiant.

À la fin du transfert, le client compare le curseur confirmé avec les dernières données locales. Les observations apparues pendant l’envoi restent à transmettre. Les lectures paginées évitent de charger un trajet entier en mémoire pour l’uploader.

Désactiver l’auto-upload suspend ses demandes automatiques en attente. Les demandes manuelles conservent leur suivi.

## 3. Contrat serveur étendu

Compléter le contrat existant avec une capacité de stockage des sessions. Les routes de mesure continuent d’utiliser leur protocole actuel.

### Identité et autorisation

Les nouvelles routes exigent un Bearer valide. **Le serveur détermine le propriétaire depuis le jeton authentifié.**

Chaque opération de stockage est limitée à cet utilisateur. Les réponses d’envoi rappellent son identifiant pour permettre au client de vérifier l’attribution.

Le même utilisateur peut envoyer des sessions depuis plusieurs téléphones. L’unicité des observations repose sur le triplet utilisateur, UUID de session et identifiant d’événement.

### Routes

| Route                                    | Fonction et réponse                                                                                    |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `GET /v1/me`                             | Retourne `userId` et `displayName` pour le jeton présenté                                              |
| `GET /v1/capabilities`                   | Ajoute `sessionStorage` avec `apiVersion: 1`, `incremental: true`, `maxBatchEvents` et `maxBatchBytes` |
| `PUT /v1/sessions/{sessionUuid}`         | Crée ou confirme les métadonnées de la session pour l’utilisateur authentifié                          |
| `POST /v1/sessions/{sessionUuid}/events` | Enregistre un lot d’observations et confirme le dernier identifiant accepté                            |

Les métadonnées comprennent la version du format, l’UUID, les heures de début et de fin, le statut de clôture, le profil de mesure et le dernier identifiant d’événement annoncé par le client.

Un lot comprend.

- `afterEventId`, correspondant au curseur confirmé avant ce lot.
- Une liste `events`.
- Pour chaque événement, `eventId`, `utcMs`, `elapsedNanos`, `kind` et `data`.

Les identifiants d’événements et les nanosecondes sont des chaînes décimales représentant des entiers 64 bits. Les dates UTC restent exprimées en millisecondes. Les données de mesure sont transmises avec leur contenu JSON d’origine.

Les identifiants d’événements peuvent présenter des trous, car la base actuelle les génère pour l’ensemble des sessions.

### Confirmation et reprise

La réponse d’un lot contient `sessionUuid`, `userId` et `acceptedThroughEventId`, correspondant au dernier événement soumis dans ce lot.

Le serveur confirme le lot après son enregistrement durable et atomique. Une répétition d’un lot identique réussit sans dupliquer les observations. Un événement déjà présent avec un contenu différent produit un conflit `409`.

L’envoi des métadonnées est également idempotent. Le client les confirme à la fin avec la dernière borne d’événements connue, afin que le NUC puisse identifier une réception complète.

Utiliser les statuts suivants.

- `401` pour un jeton invalide ou expiré.
- `403` pour une opération refusée.
- `409` pour des données incompatibles avec une observation déjà enregistrée.
- `413` pour un lot dépassant les limites annoncées.
- `429` ou `503` pour une indisponibilité temporaire, avec respect de `Retry-After` lorsqu’il est fourni.

Un serveur dépourvu de la nouvelle capacité est affiché comme incompatible avec la sauvegarde des sessions. Le client conserve alors ses données et sa file d’attente.

## 4. Suppression locale et thèmes

### Suppression des enregistrements

Autoriser la suppression des sessions terminées ou interrompues, après une confirmation indiquant leur nombre et l’existence éventuelle d’une copie sur le NUC.

La suppression annule les envois concernés, puis retire en transaction les sessions, leurs observations et leur suivi local. Les tâches en cours vérifient cette suppression avant tout nouveau lot et avant la mise à jour d’un curseur.

Les copies déjà reçues par le serveur restent disponibles sur le NUC. La confirmation précise ce comportement. Un envoi déjà accepté par le serveur peut subsister même si sa requête vient d’être annulée sur le téléphone.

Une session active doit être arrêtée avant sa suppression. Après suppression, l’historique, les comparaisons et la carte actualisent leur contenu.

### Trois modes de thème

Remplacer le thème clair forcé par un thème Material DayNight et mémoriser le choix de l’utilisateur. Le mode système suit les changements du téléphone. Le changement de thème recrée l’interface tout en conservant l’enregistrement et les opérations en arrière-plan. [Thèmes Android](https://developer.android.com/develop/ui/views/theming/darktheme?authuser=111)

Remplacer les couleurs codées en dur par des ressources adaptées aux deux modes pour les champs, listes déroulantes, dialogues, boutons, graphiques et barres système.

Le fond cartographique utilisera une palette adaptée au mode sombre, appliquée avant le dessin des relevés. Les couleurs des états réseau restent cohérentes avec leurs légendes. Les caches de rendu cartographique seront distincts selon le thème.

## 5. Vérifications et livraison

### Synchronisation et données

- Migrer une base existante et vérifier la conservation des sessions, événements et horodatages.
- Envoyer plusieurs lots, perdre une confirmation, réémettre le lot et vérifier l’absence de doublons.
- Vérifier qu’un curseur avance uniquement après confirmation.
- Tester deux utilisateurs et plusieurs téléphones, ainsi que la rotation d’un jeton pour le même utilisateur.
- Vérifier qu’un changement d’utilisateur suspend les sessions liées au compte précédent.
- Tester les coupures réseau, le redémarrage du processus, les erreurs HTTP et un serveur sans capacité de stockage.
- Vérifier la sélection manuelle et l’activation de l’auto-upload avec des sessions anciennes déjà présentes.
- Tester la suppression d’une session locale, envoyée, en attente et en cours de transfert.

### Interface et téléphone

- Vérifier champs et listes déroulantes en modes clair, sombre et système.
- Changer de thème pendant un enregistrement, puis pendant un transfert.
- Vérifier les graphiques, le fond cartographique et leurs caches dans les deux modes.
- Vérifier l’envoi sur la connexion disponible, sa suspension pendant un nouveau trajet et sa reprise après l’arrêt.
- Réaliser un essai de trois minutes sur le Samsung, puis vérifier la programmation de l’envoi automatique à l’arrêt.

Les tests HTTPS utiliseront un serveur simulé implémentant le nouveau contrat. La livraison comprendra la migration, l’application mise à jour et la spécification des routes, des lots et des confirmations nécessaires au développement du NUC.
