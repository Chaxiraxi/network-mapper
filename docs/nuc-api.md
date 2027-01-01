# Contrat HTTPS du serveur de mesure — Network Mapper v1

Ce document spécifie l’API v1 du serveur de mesure utilisée par le client Android. Une implémentation est opérationnelle. Les mesures Android empruntent explicitement la connexion cellulaire, même avec le Wi‑Fi actif.

## Adresse, authentification et transport

L’utilisateur configure une adresse HTTPS de base, éventuellement avec un préfixe de chemin. Pour une base `https://mesures.example.net/network/`, les routes deviennent `/network/v1/ping`, etc. Le certificat est validé normalement par Android. Une adresse contenant identifiants, paramètres ou fragment est refusée.

Chaque requête de mesure doit contenir `Authorization: Bearer <jeton>`. L’application Android utilise le jeton de session obtenu à la connexion par identifiant et mot de passe, ou un jeton personnel créé dans le compte Web. L’absence de jeton valide entraîne une réponse `401`. Un compte suffit pour les tests de débit. La synchronisation et la participation communautaire sont indépendantes. Les redirections sont refusées et les transferts échoués restent enregistrés sans reprise automatique. Le serveur doit accepter un identifiant UUID `testId` et un entier `streamId` entre 0 et 3 sur les transferts. Ces identifiants doivent être renvoyés dans les accusés de réception. Une requête de débit ne contient ni les coordonnées GPS ni les identifiants des cellules radio. Si l’utilisateur choisit d’envoyer un trajet sur son compte ou d’activer la synchronisation, l’archive du trajet peut contenir ces informations. Ce transfert passe par l’[API privée des trajets](../server/README.md) et dépend des [réglages de synchronisation](android-v02.md). La [participation communautaire](guide-web.md#décider-de-participer-à-la-communauté) se règle séparément.

Les réponses portent `Cache-Control: no-store`. Les transferts utilisent `Content-Type: application/octet-stream`, sans compression. Le client envoie `Accept-Encoding: identity`. Les quatre flux d’une phase utilisent quatre connexions HTTP/1.1 distinctes. Le serveur et les intermédiaires doivent accepter les corps montants progressifs sans longueur préalable, ainsi que les réponses descendantes progressives. La mise en tampon et la compression au niveau d’un reverse proxy doivent être désactivées pour ces routes afin que les compteurs décrivent le transfert jusqu’au serveur de mesure.

## Capacités

`GET /v1/capabilities` répond `200 application/json` avec un corps inférieur à 64 Kio.

```json
{
  "apiVersion": 1,
  "serverId": "nuc-maison",
  "serverVersion": "1.0.0",
  "maxParallelStreams": 4,
  "maxDurationMs": 10000,
  "streamingUpload": true
}
```

Le profil Android exige API v1, au moins quatre flux simultanés, dix secondes par flux et la réception progressive. Une capacité insuffisante produit un état incompatible et un créneau de débit ignoré. Les capacités reçues sont jointes aux résultats. L’identifiant du serveur doit rester stable entre les redémarrages afin de permettre les comparaisons.

## Petite sonde

`GET /v1/ping` répond `204`, sans corps. Le téléphone vise par défaut une sonde toutes les deux secondes avec une échéance de trois secondes. L’intervalle des sondes est configurable en secondes et reste constant pendant une session. Deux références publiques indépendantes sont sondées en parallèle. Une panne propre au serveur de mesure reste identifiable dans les observations.

## Débit descendant

`GET /v1/download?testId=<uuid>&streamId=0&durationMs=10000`

Répond `200` avec un flux binaire émis aussi rapidement que le transport le permet pendant la durée demandée, puis termine le corps. Utiliser des données qui conservent leur volume sur le chemin de mesure. Une fermeture anticipée par le client est normale lorsque son échéance locale est atteinte. Le serveur interrompt immédiatement la génération lorsque la connexion est fermée.

Chaque flux Android commence sa fenêtre au premier octet reçu. Les deux premières secondes servent à la montée en charge. Les octets de la portion suivante constituent le débit soutenu. Le résultat conserve aussi le total d’octets et la durée complète. Un arrêt trop précoce, une erreur ou un changement de contexte produit un résultat partiel.

## Débit montant

`POST /v1/upload?testId=<uuid>&streamId=0&warmupMs=2000`

Le client envoie un corps binaire progressif pendant environ dix secondes par flux, puis termine le corps HTTP. Le serveur lit le corps au fil de son arrivée et mesure les temps avec une horloge monotone. La durée effective peut varier selon le drainage du transport.

Après la fin du corps, répondre `200 application/json` avec un corps inférieur à 64 Kio.

```json
{
  "testId": "99816401-03c3-437b-a8d4-65b957d03286",
  "streamId": 0,
  "receivedBytes": 125000000,
  "receiveDurationNs": 10000000000,
  "measuredBytes": 100000000,
  "measuredDurationNs": 8000000000,
  "complete": true
}
```

`receivedBytes` est le nombre d’octets binaires reçus, hors en-têtes et encodage de transfert HTTP. `receiveDurationNs` va du premier au dernier octet du corps. Les pauses entre octets appartiennent à cette durée.

`measuredBytes` compte les octets reçus après la fin des `warmupMs` suivant le premier octet. `measuredDurationNs` va de cette fin de montée en charge au dernier octet. Conserver les pauses dans cette fenêtre. Les compteurs doivent rester cohérents, avec `measuredBytes <= receivedBytes` et `measuredDurationNs <= receiveDurationNs`.

`complete` vaut vrai seulement si le corps HTTP s’est terminé correctement. Une connexion coupée peut empêcher tout accusé de réception. Le téléphone conserve alors les octets envoyés avec un résultat partiel et un débit livré inconnu.

Le client vérifie l’identité du flux, la cohérence des compteurs et l’égalité du total reçu avec le total envoyé. Une fenêtre soutenue inférieure à 7,5 secondes reste partielle. Un accusé cohérent et complet permet de calculer `Mbps = octets * 8000 / durée_en_nanosecondes`. La synthèse d’une phase somme les débits de ses flux parallèles. Les fenêtres et les compteurs individuels restent exportés pour audit.

## Cadence et interruptions

Par défaut, le premier cycle de débit commence à 60 secondes de session et se répète toutes les 60 secondes. Cet intervalle est configurable en secondes et conservé dans le profil de session. Chaque cycle comporte une phase descendante suivie d’une phase montante. Les cycles ne se chevauchent pas. Un créneau survenant pendant un test en cours est enregistré comme ignoré. Les tests emploient les mêmes paramètres sur les réseaux suisses et français. Le profil conserve une consommation de données sans plafond horaire.

Les demandes de connexion disposent de cinq secondes. Chaque appel de transfert est borné à vingt secondes, avec des délais de lecture et écriture de cinq secondes. Une phase est rassemblée dans une fenêtre maximale de vingt et une secondes. Les sondes de faible volume restent actives pendant les tests et portent les marqueurs de charge.

Une fermeture de session, une nouvelle connexion cellulaire, une bascule de SIM ou un changement d’opérateur annule les appels du contexte précédent. Les résultats sont conservés comme partiels avec leur cause et leur attribution initiale.

## Réponses d’erreur

Utiliser `401` ou `403` pour les identifiants refusés, `400` pour les paramètres invalides, `429` pour un refus temporaire lié aux ressources et `503` pour une indisponibilité temporaire. Le client journalise le statut sans le confondre avec une absence de réseau. Une erreur de certificat est présentée séparément. Les messages de réponse ne doivent contenir aucun secret.

## Portée du résultat

Le débit obtenu concerne le chemin téléphone → opérateur → Internet → entrée HTTPS → serveur de mesure. Les capacités de ce chemin, les autres usages du serveur de mesure ou de sa connexion et les intermédiaires peuvent limiter le résultat. Pour comparer des trajets, conserver le même serveur et le même profil. Le téléphone joint le contexte radio, le lieu disponible et les marqueurs de charge à ses résultats locaux.


## Séries de réception par flux dans les trajets Android V0.10.0

L’événement `throughput` conserve ses agrégats et ceux de chaque flux. Quand les échantillons sont disponibles, chaque entrée de `flows` porte une seule série `receiveWindows`. Chaque ligne fournit `offsetNs`, `durationNs` et `receivedBytes`. La source `receiveWindowSource` est `android` en téléchargement et `nuc` en envoi. Les événements historiques `throughput_tick` restent des compteurs cumulés. Ils ne s’ajoutent pas aux nouveaux octets par fenêtre.

Les blocs sont comptés au moment où le récepteur les lit. L’offset est relatif au début de cette réception et la première fenêtre commence après les deux secondes d’échauffement. Un bloc lu à la borne de fin compte dans la fenêtre qui se termine. Au seuil exact de l’échauffement, une ligne peut avoir des octets et une durée nulle. Elle ne représente aucun débit calculable. La dernière fenêtre peut être plus courte qu’une seconde et la série ne se prolonge pas au-delà des lectures observées. En téléchargement Android, les blocs lus après la limite du test restent hors des fenêtres mesurées.

Un zéro explicite signifie qu’aucun bloc n’a été lu dans cette fenêtre observée. Une série absente signifie que le détail est indisponible, par exemple sur un ancien NUC ou après un accusé incohérent. Une série vide signifie qu’aucune fenêtre n’a été mesurée. Un détail d’accusé invalide est écarté même si les anciennes mesures agrégées sont utilisables. Le tableau validé est porté par le flux et n’est pas dupliqué dans `server`.

Pour un rapprochement GPS ultérieur sur le téléphone, l’événement conserve des repères monotones Android. En téléchargement, `receiveStartElapsedNs`, `lastReceiveElapsedNs`, `receiveObservedUntilElapsedNs` bornent l’observation. En envoi, `firstSendElapsedNs`, `lastSendElapsedNs` et `uploadAckElapsedNs` bornent l’écriture locale et la réception d’un accusé valide. Les offsets du NUC appartiennent à son horloge de réception. Leur alignement GPS n’est pas calculé en V0.10.0. Aucun emplacement n’est ajouté au trafic du test de débit.

### Rapprochement GPS local en Android V0.10.1

Un événement `throughput` récent contient `localizedWindows` dans l’archive v1. La liste est vide si la phase est interrompue, si des données manquent ou si aucun intervalle n’est suffisamment fiable. Les anciens trajets et les résultats globaux restent lisibles. Les détails du trajet indiquent le nombre de secondes qui ont pu être localisées.

Seules les fenêtres complètes d’une seconde, communes à tous les flux et dont les intervalles nominaux se recouvrent sur au moins 750 ms, peuvent être localisées. Les téléchargements sont calés sur le début de lecture Android. Pour un envoi, l’origine de lecture possible au NUC se situe entre la première écriture locale et la réception de l’accusé diminuée de la durée de lecture au NUC. L’estimation nominale est le milieu de cet intervalle. Un écart supérieur à une seconde ou des bornes incohérentes rendent l’envoi non localisable. Aucun rapprochement ne dépend de l’heure civile du téléphone ni de celle du NUC.

La mémoire locale conserve au plus 96 positions récentes sur 45 secondes. Un relevé livré à Android avec plus de deux secondes de retard est écarté. Chaque fenêtre doit être encadrée par des positions dont la précision déclarée est de 50 mètres au plus, espacées de deux secondes au plus. La fenêtre garde le point central et la moins bonne précision des positions d’encadrement. L’étendue temporelle d’incertitude sert au placement, pas au calcul du débit. Celui-ci utilise les durées d’une seconde réellement mesurées. Un taux de débit n’est attribué qu’à une seule cellule lorsqu’elle couvre tout l’intervalle au niveau de zoom demandé.

La position n’est incluse dans aucune requête de test de débit `/v1/*`. Elle reste sur Android et dans l’archive privée quand le trajet est exporté ou envoyé au compte.
