# Politique de confidentialité de Network Mapper

Mise à jour le 1er janvier 2027

**Chaxiraxi** est responsable du traitement des données pour l’application Android Network Mapper et le service netmap.chaxiraxi.ch. Vous pouvez écrire à [ChaxiraxiCH@protonmail.ch](mailto:ChaxiraxiCH@protonmail.ch).

## Vos trois choix

- **Enregistrer sur le téléphone.** Vous pouvez suivre votre connexion et consulter vos trajets sans compte. Les sondes Internet contactent des services extérieurs pendant les mesures.
- **Utiliser un compte privé.** Vous pouvez effectuer des tests de débit, envoyer des trajets, les retrouver sur le Web et les restaurer. Vous choisissez d’activer ou non la synchronisation automatique.
- **Participer à la communauté.** Ce choix facultatif couvre toutes les mesures admissibles de votre compte sur le serveur, passées et futures. Les autres membres voient des statistiques. **Une statistique peut concerner une seule personne.**

## Ce que le téléphone enregistre

Lorsque vous démarrez un trajet, l’application rapproche la position et l’heure des mesures réseau pour repérer les zones où la connexion se dégrade. Le service d’enregistrement, signalé par une notification, peut continuer lorsque l’écran est verrouillé. Vous pouvez arrêter l’enregistrement dans l’application et gérer les autorisations dans Android.

Si vous activez le rappel ou l’arrêt automatique après une immobilité, le téléphone utilise la précision, les positions et la vitesse disponibles pendant l’enregistrement. Il décide localement, sans interroger un service de géolocalisation supplémentaire. Une notification de rappel peut être visible sur l’écran verrouillé, selon vos réglages Android.

La suppression facultative de la période d’attente s’applique uniquement si le téléphone arrête automatiquement le trajet. Dans ce cas, les mesures de cette période sont retirées avant tout envoi du trajet. L’archive peut indiquer que l’appareil a arrêté le trajet après une immobilité et que la période a été retirée.

Selon les autorisations et les informations disponibles, un trajet peut contenir les éléments suivants.

- Positions GPS, précision, horaires et déplacements.
- Connexion, coupures, rétablissements, latence, débit et erreurs de mesure.
- Opérateur, pays du réseau, itinérance, technologie, identifiant local de l’abonnement mobile, puissance du signal, identifiants et caractéristiques des cellules du réseau mobile utilisées.
- Niveau, charge et température de la batterie, changements de réseau et interruptions de collecte.

Ces données peuvent révéler vos habitudes, vos horaires et les lieux que vous fréquentez. Refuser la localisation ou l’accès à l’état du téléphone peut limiter les mesures disponibles.

## Tests réseau et cartes

**Même sans compte**, le téléphone interroge [Google](https://policies.google.com/privacy?hl=fr) et [Mozilla](https://www.mozilla.org/fr/privacy/) pour vérifier l’accès à Internet. Il peut aussi interroger le serveur configuré. Les services contactés reçoivent des informations techniques, notamment votre adresse IP et l’heure de la demande. Les sondes ne contiennent pas votre trace GPS.

**Un test de débit seul ne transmet pas votre position GPS.** Le téléphone échange avec le serveur de mesure des données de test, les paramètres du test et les éléments nécessaires à l’authentification. Ces échanges peuvent consommer beaucoup de données mobiles. Le téléphone peut associer les résultats aux positions localement. Le serveur reçoit cette association si vous lui envoyez le trajet.

Sur le Web, votre navigateur demande automatiquement à [OpenStreetMap](https://osmfoundation.org/wiki/Privacy_Policy) les portions de carte nécessaires à la carte principale et aux aperçus visibles dans **Itinéraires**. Ouvrir cette liste peut donc révéler plusieurs zones en une seule consultation. Les serveurs de cartes peuvent connaître votre adresse IP, le site d’origine, les zones demandées et le niveau de zoom.

Le navigateur peut conserver ces fonds de carte dans son [cache HTTP](https://operations.osmfoundation.org/policies/tiles/) et les réutiliser, même après déconnexion. Il dessine votre parcours par-dessus, sans inclure le tracé ni vos mesures dans les images mises en cache ou les demandes à OpenStreetMap. Le serveur détermine localement les noms de villes, sans envoyer les points de départ et d’arrivée à un service de géocodage.

Sur Android, vous pouvez installer votre propre carte ou télécharger la carte de Suisse depuis un serveur de la [Hochschule Esslingen](https://www.hs-esslingen.de/datenschutz/) en Allemagne. Ce serveur reçoit les informations de connexion lors du téléchargement. La carte installée se consulte hors ligne.

Ces fournisseurs traitent les données techniques selon leurs propres politiques. Les sondes et le réseau mondial de distribution des tuiles peuvent faire intervenir des serveurs hors de Suisse. Le pays dépend du fournisseur et du réseau. Google précise notamment ses [conditions de transfert aux États-Unis](https://policies.google.com/privacy/frameworks?hl=fr).

## Compte et appareils

Pour vous authentifier, le serveur conserve votre identifiant et une empreinte du mot de passe calculée avec un sel propre au compte. Selon le mode d’inscription, il traite aussi une invitation et son état. Les échanges avec netmap.chaxiraxi.ch passent par HTTPS. Une session est valable au maximum 30 jours. Un jeton personnel reste valable jusqu’à révocation. Protégez-le comme un mot de passe. Android protège le jeton enregistré au moyen du magasin de clés de l’appareil.

Pour reconnaître l’appareil à la connexion ou au rattachement, le téléphone peut transmettre son profil et un identifiant d’installation propre à l’application, même sans envoi de trajet. Ce profil peut inclure fabricant, modèle, version d’Android, date d’installation, temps depuis le dernier redémarrage et heure du relevé. Le serveur consulte son propre catalogue pour identifier le modèle. Ces informations ne permettent pas de connaître avec certitude l’âge du téléphone ou sa dernière réinitialisation.

Votre espace Web réunit les trajets de tous vos appareils. Après une réinstallation, vous pouvez rattacher l’installation à un appareil connu ou créer une nouvelle identité. Deux téléphones de même modèle restent distincts.

## Synchronisation, import et suppression

Vous pouvez envoyer un trajet terminé ou définitivement interrompu. La synchronisation automatique traite les nouveaux trajets admissibles et les changements du serveur. Elle respecte une suppression locale. La synchronisation complète manuelle envoie aussi les trajets clôturés absents du serveur et retélécharge les trajets manquants du même appareil. En cas de divergence pour un trajet synchronisé, la version du serveur fait foi. Une collision d’identifiants avec un autre trajet peut demander votre intervention.

- **Supprimer sur le téléphone** laisse intacte la copie du serveur. Une synchronisation complète ou une restauration peut la récupérer.
- **Supprimer sur le Web** retire le trajet et son archive du stockage actif. La suppression se propage aux copies correspondantes sur les téléphones du compte à leur prochaine synchronisation. Un téléphone hors ligne conserve sa copie jusque-là. Pour éviter une remise en ligne, le serveur garde une marque de suppression liée au compte, avec identifiants du trajet et de l’appareil, empreinte du contenu et numéro de révision.
- **Restaurer** permet de retrouver les trajets manquants du même appareil sans envoyer les trajets locaux ni activer la synchronisation automatique.

Une archive ZIP peut contenir votre parcours complet, les horaires, des identifiants et les mesures du téléphone. Sur le Web, la prévisualisation transmet l’archive au serveur pour vérification avant l’import. Vous pouvez corriger le rattachement à un appareil. Les fichiers exportés ou communiqués à des tiers restent hors du contrôle du service.

## Ce que vous partagez avec la communauté

La participation est désactivée par défaut. Si vous l’activez, toutes les mesures admissibles déjà présentes sur le serveur et ajoutées par la suite, y compris par import, peuvent contribuer aux statistiques. Cela concerne l’ensemble des trajets, appareils, modèles et opérateurs du compte. L’activation ne déclenche aucun envoi des trajets restés sur votre téléphone.

L’accès aux statistiques communautaires demande une participation active et au moins un trajet admissible. La carte communautaire peut inclure vos mesures. Votre comparaison personnelle exclut votre compte entier de la référence. Les autres membres ne peuvent pas ouvrir vos trajets, vos archives ou votre profil via ces fonctions. Les scores et hypothèses peuvent être incertains et ne prouvent pas un défaut du téléphone.

## Comment les seuils de confidentialité peuvent changer

Le nombre minimal de comptes distincts nécessaire pour afficher une statistique est visible dans **Paramètres → Personnel → Participation communautaire**, que vous participiez ou non. Les mêmes seuils s’affichent au moment d’accepter, de reprendre, de suspendre ou de retirer le partage.

Il existe quatre réglages, pour les résultats sans filtre, par opérateur, par période et par opérateur sur une période. Dans ce dernier cas, le minimum appliqué est le plus élevé des trois seuils concernés. Plusieurs téléphones d’un même compte ne comptent qu’une fois pour ce minimum. Le serveur vérifie le seuil après filtrage et, pour la comparaison, après exclusion de votre compte.

Pour la qualité d’une zone, le serveur calcule une note par téléphone puis affiche la moyenne de ces notes. Chaque téléphone a le même poids. Le serveur vérifie séparément le nombre de comptes pour la réception, l’envoi, la latence et la stabilité. Une composante trop peu représentée est écartée avant le calcul. Pour estimer un débit manquant, seules des mesures voisines admissibles du même téléphone et du même opérateur peuvent servir. Lorsque le seuil est fixé à un compte, la moyenne peut correspondre à la note d’un seul appareil.

**L’administrateur peut augmenter ou diminuer ces seuils à tout moment**, notamment si la taille de la communauté évolue. Le changement s’applique immédiatement aux nouveaux calculs, historique compris, sans notification individuelle ni nouvel accord des membres qui participent déjà.

Par exemple, si le minimum passe de cinq comptes à un, une zone jusqu’alors masquée peut devenir visible avec vos seules mesures, même anciennes. Des filtres rares ou le rapprochement de deux résultats peuvent aussi permettre de déduire une contribution ou des habitudes de déplacement, même avec un seuil plus élevé. **L’agrégation ne garantit pas l’anonymat.**

## Suspendre ou retirer votre participation

- **Suspendre** arrête les nouvelles contributions. Les mesures déjà admissibles peuvent rester dans les statistiques. Un trajet ajouté ensuite, même ancien, en est exclu. Une suppression ou un changement de rattachement peut retirer une contribution conservée.
- **Retirer complètement** exclut vos mesures des prochains calculs communautaires, y compris les contributions conservées pendant une suspension.
- **Reprendre** rend à nouveau admissible tout l’historique présent sur le serveur.

La suspension et le retrait ferment l’accès aux résultats communautaires. Votre historique privé et votre synchronisation restent disponibles. Une vue déjà ouverte peut rester visible jusqu’à son actualisation. Le service ne peut pas effacer les copies déjà réalisées par d’autres personnes.

## Hébergement, sauvegardes et durée de conservation

Le serveur est hébergé en Suisse. Le responsable et les personnes autorisées à assurer la maintenance peuvent accéder aux données nécessaires à l’exploitation du service. Les trajets restent enregistrés jusqu’à leur suppression. Les données du compte, les rattachements et les marques de suppression n’ont pas de date de purge automatique. Vous pouvez demander leur effacement au responsable.

Des copies de restauration sont conservées localement en Suisse. Les sauvegardes distantes sont chiffrées avant leur envoi à Francfort, en Allemagne. La suppression d’un trajet du service actif ne l’efface pas immédiatement des sauvegardes. Certaines anciennes copies locales n’ont pas d’expiration automatique.

Le site utilise un cookie de session pour maintenir votre connexion. Le navigateur conserve votre choix de thème et peut enregistrer un signal technique pour actualiser les onglets après un changement de participation. Vous pouvez effacer ces éléments dans votre navigateur.

Lorsque vous personnalisez votre carte, le serveur enregistre dans votre compte l’indicateur affiché à l’ouverture et la manière de représenter les mesures manquantes. Ces préférences sont privées et modifiables dans vos paramètres personnels. Elles restent disponibles quand vous changez de navigateur. Le site ouvre toujours votre carte personnelle sur tout l’historique de tous vos appareils.

Pour assurer le fonctionnement du service et diagnostiquer les erreurs, le serveur conserve des journaux techniques. Les journaux d’accès peuvent comprendre l’adresse IP, l’heure, le navigateur, le chemin demandé et ses paramètres, qui peuvent indiquer une zone de carte, une période ou un identifiant. Le journal actif change de fichier en fonction du volume. La [rotation des journaux d’accès](https://caddyserver.com/docs/caddyfile/directives/log) conserve jusqu’à dix anciens fichiers et écarte ceux de plus de 90 jours lors du nettoyage. Cette limite ne fixe pas la durée du fichier actif, des journaux applicatifs ou des sauvegardes.

## Vos droits et votre contact

Vous pouvez consulter vos trajets, les exporter, les supprimer et modifier votre participation. Pour demander l’accès à vos données personnelles, leur rectification, leur remise ou leur effacement, y compris la fermeture du compte, écrivez à [ChaxiraxiCH@protonmail.ch](mailto:ChaxiraxiCH@protonmail.ch). Une vérification d’identité peut être nécessaire. Ne communiquez jamais votre mot de passe ou votre jeton.

Vous trouverez des informations sur le [droit d’accès auprès du Préposé fédéral à la protection des données et à la transparence](https://www.edoeb.admin.ch/fr/droit-dacces). La date en tête de cette politique indique sa dernière mise à jour.
