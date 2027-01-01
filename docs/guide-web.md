# Lire ses trajets et comparer un téléphone

[Première synchronisation](#commencer-avec-ses-propres-données) · [Restauration](#récupérer-des-trajets-après-réinstallation) · [Carte et scores](#lire-une-zone) · [Comparaison](#savoir-si-le-téléphone-se-distingue) · [Itinéraires](#retrouver-un-itinéraire-fréquent) · [Archives](#importer-sauvegarder-et-supprimer) · [Participation](#décider-de-participer-à-la-communauté) · [Administration](#administrer-une-instance)

## Ouvrir un compte

L’enregistrement et la consultation sur le téléphone fonctionnent sans compte. Le serveur donne accès aux tests de débit sur le NUC et à la sauvegarde des trajets que tu choisis d’envoyer. La participation à la communauté se règle séparément.

Sur le site, choisis **Créer un compte** si l’instance accepte les inscriptions. L’identifiant comporte 3 à 48 caractères parmi les lettres latines non accentuées, les chiffres, les points et les tirets simples ou bas. Aucun courriel n’est demandé. Prévois un mot de passe d’au moins 12 caractères et, si nécessaire, le code à usage unique transmis par la personne qui administre l’instance.

Sur Android, tu peux te connecter avec ces identifiants ou un jeton personnel. Sur le site, clique sur ton nom, puis **Mon compte → Jetons personnels**. Donne un nom au jeton et choisis **Créer**. Copie-le immédiatement, car il n’est affiché qu’une fois. Avec un jeton par téléphone, tu peux révoquer celui d’un appareil perdu sans interrompre les autres. Conserve le jeton comme un mot de passe. Une connexion avec ton identifiant et ton mot de passe ne demande pas de créer manuellement un jeton.

## Commencer avec ses propres données

1. Dans l’application Android, ouvre **Réglages → Compte et serveur de mesure**. Connecte-toi au serveur que tu utilises aussi sur le Web. Si tu es sur l’instance de Chaxiraxi, ouvre [netmap.chaxiraxi.ch](https://netmap.chaxiraxi.ch/).
2. Choisis **Synchroniser tout** pour envoyer les trajets clôturés qui manquent au serveur et récupérer les trajets de ce téléphone qui manquent en local. Ce transfert peut être volumineux. L’option automatique est distincte.
3. Sur le site, ouvre **Trajets → Personnelle**. La carte s’ouvre sur tout l’historique du compte et tous ses appareils. Les filtres de date, de téléphone et d’opérateur ne changent que la consultation en cours.
4. Ouvre un trajet pour suivre sa chronologie. Les points de début de coupure et de retour de connexion correspondent à des mesures. Un point vert apparaît seulement si une mesure confirme le retour de la connexion et permet de le situer. Un segment gris indique que l’état de la connexion est inconnu. Le bleu correspond à une connexion observée et le rouge à une coupure.

### Récupérer des trajets après réinstallation

Connecte-toi au même compte. Si l’appareil est inconnu, choisis le téléphone correspondant à l’ancien historique. Choisis **Créer un nouvel appareil** pour un autre téléphone, même s’il est du même modèle. La liste de **Paramètres → Personnel → Mes appareils** sur le Web peut t’aider à les distinguer.

La date de disponibilité d’un modèle provient du catalogue du serveur. Si le modèle n’y figure pas, la date reste inconnue. L’installation de l’application, la première mesure encore associée et le dernier redémarrage sont des repères distincts. Ils ne permettent de déduire ni la date d’achat ni celle d’une réinitialisation d’usine.

Sur Android, ouvre **Assistant de restauration**. Vérifie le nombre de trajets et la taille estimée avant de choisir le lot puis **Restaurer**. Seuls les trajets de l’appareil rattaché sont proposés. Si le téléchargement s’interrompt, rouvre l’assistant pour les trajets restants. Le serveur ne peut pas récupérer un trajet que tu n’as jamais envoyé.

La synchronisation automatique est désactivée au départ. Quand tu l’actives, elle peut utiliser le Wi-Fi ou le réseau mobile après la clôture d’un trajet. Pour renvoyer tout l’historique manquant et rétablir toutes les copies du téléphone, utilise **Synchroniser tout**.

### Suivre ou arrêter l’enregistrement

Un enregistrement en cours reste sur le téléphone. Sous **Arrêter l’enregistrement**, touche **Voir le trajet en cours**. La fiche dans **Trajets** actualise la carte et les statistiques pendant l’enregistrement. Tu peux ensuite revenir à la liste des trajets.

Pour éviter de laisser le téléphone enregistrer à destination, ouvre **Réglages → Immobilité GPS**. Tu peux activer séparément le rappel et l’arrêt automatique puis régler les deux délais. Avec 15 et 30 minutes, l’arrêt automatique intervient après environ 45 minutes d’immobilité confirmée. Si tu choisis aussi la suppression de la période d’attente, le trajet conservé prend fin au moment du rappel. **Continuer** conserve les mesures et suspend le décompte jusqu’à un nouveau déplacement. Fermer la notification sans répondre laisse le décompte actif. Un arrêt manuel conserve les mesures. Les nouveaux réglages prennent effet au prochain trajet.

Les trois options sont désactivées au départ. Si tu actives l’arrêt sans rappel, la durée totale reste la somme des deux délais. Si tu demandes un rappel mais que le téléphone ne peut pas afficher la notification, l’enregistrement continue. L’application attend des positions précises et récentes avant de conclure à une immobilité. Une perte prolongée du GPS annule le décompte.

## Lire une zone

Ouvre une zone sur la carte ou choisis-la dans **Zones visibles**. Commence par vérifier le temps observé et le nombre de trajets. Une minute sans Internet sur une minute d’observation donne 100 % de coupure, même s’il manque le reste du trajet.

| Indicateur | Question à laquelle il répond |
|---|---|
| Temps hors ligne | Quelle part du temps observé ai-je passée sans Internet ? |
| Moyenne par trajet | Quelle part moyenne de chaque trajet dans cette zone ai-je passée sans Internet ? |
| Qualité absolue | La connexion était-elle disponible, rapide, réactive et stable, compte tenu des mesures disponibles ? |

**Exemple.** Dix secondes de coupure au premier passage, puis 90 secondes en ligne au second, donnent 10 % de temps hors ligne. Si ces passages appartiennent à deux trajets différents, leur moyenne vaut 50 %. S’ils appartiennent au même trajet, elle vaut 10 %. Pour chaque indicateur, les téléphones identifiés ont ensuite le même poids, même si l’un effectue beaucoup plus de trajets.

Une zone observée entièrement hors ligne vaut zéro en qualité. Si aucune mesure n’est exploitable dans une zone, elle n’a pas de note. Une note partielle indique que des composantes manquent. Quand seule la disponibilité est connue, la note est le pourcentage du temps observé en ligne. Pour estimer un débit, le serveur ou le navigateur cherche des mesures réelles à moins d’un kilomètre, sur le même téléphone et chez le même opérateur. Il privilégie les mesures du même trajet à 30 minutes près, puis celles d’autres trajets à sept jours près dans la période sélectionnée. En réception, l’estimation privilégie le même trajet et utilise la médiane des mesures les plus proches admissibles. En envoi, elle utilise une seule mesure voisine. L’estimation peut s’écarter du débit réel à cet endroit. Un trajet sans appareil attribué entre dans les durées privées mais ne contribue pas aux moyennes par téléphone.

### Comprendre une note de qualité

Avec 12 minutes sans Internet sur une heure de mesures, la disponibilité est de 80 %. Si le débit vaut 60 points, la latence 80 et la stabilité 50, la note vaut **51,2 sur 100**. Le calcul donne `0,80 × (0,50 × 60 + 0,30 × 80 + 0,20 × 50)`. Si la latence manque, les deux autres composantes se répartissent les poids restants, soit `0,80 × (50 × 60 + 20 × 50) / 70 ≈ 45,7`.

- **Débit** — la réception et l’envoi ont le même poids quand les deux sont disponibles. Les courbes logarithmiques plafonnent respectivement à 50 Mbit/s et 10 Mbit/s.
- **Latence** — le calcul utilise la latence au repos, avec la note maximale à 30 ms ou moins et zéro à partir de 300 ms.
- **Stabilité** — à partir d’une minute observée, six coupures par heure équivalent à 50 points pour cette composante.

Un test de débit mesure aussi le réseau traversé et les capacités du serveur. Les limites de ces courbes sont des repères. Elles ne permettent pas de conclure à une panne matérielle. La note de plusieurs téléphones est la moyenne de leurs notes individuelles, même si l’un a produit davantage de trajets.

Dans **Paramètres → Personnel**, le thème s’applique au navigateur. Les **Préférences de carte** enregistrent sur le compte l’indicateur d’ouverture et l’aspect des zones parcourues sans résultat. Tu peux choisir le gris, la transparence ou les hachures.

### Choisir une représentation

La grille carrée et les hexagones déterminent les limites des zones de calcul. Changer de forme ou de zoom peut donc modifier le résultat d’une zone. Une portion qui traverse deux zones est répartie selon le temps passé dans chacune. La chaleur facilite la lecture d’ensemble. Sélectionne une zone pour lire la valeur calculée. Les tracés individuels restent réservés au propriétaire des trajets. Décoche **Tracés personnels** si tu veux lire les couleurs des cellules seules.

À zoom et filtres identiques, les cellules et les tracés déjà en mémoire suivent ton geste dès le déplacement de la carte. Il n’est pas nécessaire de lâcher la souris pour les revoir. Quand tu t’arrêtes, la carte complète les régions manquantes. Le navigateur conserve jusqu’à 32 vues personnelles dans une limite de 16 Mio. Une zone jamais vue ou sortie de la mémoire, une nouvelle résolution ou un changement de filtres peut donc nécessiter une requête. En Communauté et en Comparaison, le tracé ou les zones de la vue en cours restent visibles pendant le mouvement. Le serveur vérifie tes droits avant une nouvelle consultation partagée. Attends la fin du calcul pour lire la nouvelle synthèse. Le fond OpenStreetMap est indépendant des mesures. Le navigateur conserve quelques images voisines déjà affichées et peut les redemander après leur expiration ou si la mémoire manque.

Une fois la carte détaillée chargée, ouvre **Temps hors ligne par trajet** dans la zone sélectionnée. Chaque ligne indique le premier passage du trajet dans cette zone, en heure locale. **Précédent** et **Suivant** affichent les résultats douze par douze. Les statistiques portent sur l’ensemble des passages retenus. Si la vue ne donne qu’un résumé, rapproche-toi de la zone ou raccourcis la période.

## Savoir si le téléphone se distingue

Dans **Trajets → Comparaison**, choisis le **Téléphone étudié**. Utilise un autre de tes téléphones comme référence privée ou la communauté si tu y participes. Chaque entrée dans ce mode sélectionne les 90 derniers jours pour les deux côtés. Les dates de comparaison sont en UTC.

1. Lis **Temps comparable**. Cette valeur indique la fraction de ton parcours qui permet une comparaison. La référence principale rapproche les passages dans les mêmes zones, chez le même opérateur, dans la même tranche de quatre heures UTC et avec un déplacement compatible. En mouvement, le sens doit pouvoir être établi. Les mesures de ton compte entier sont exclues de la référence communautaire.
2. Lis **Temps coupé réel / attendu · part comparable**. Le premier chiffre donne la durée de coupure mesurée, le second la durée attendue. Pour estimer cette durée, on applique les taux des autres téléphones aux durées que le tien a passées dans chaque contexte comparable.
3. Consulte les zones qui expliquent le plus de temps perdu. Déplie les références par modèle et par réseau. Si d’autres exemplaires du même modèle se comportent mieux dans les mêmes conditions, le téléphone mérite un examen. Si plusieurs modèles et réseaux sont également touchés, la zone peut être en cause.
4. Vérifie la confiance et l’ancienneté. Les autres opérateurs seuls ne permettent pas de départager ton réseau et ton appareil. Les données anciennes restent consultables. Les hypothèses automatiques sont limitées aux 90 derniers jours et ne prouvent pas une panne matérielle.

**Exemple fictif.** Sur 50 minutes observées, 40 sont comparables. Pendant ces 40 minutes, ton téléphone perd Internet 5 minutes. La référence en prévoit 2 minutes et 36 secondes. L’excès de 2 minutes et 24 secondes représente 6 points de pourcentage, soit 3 minutes et 36 secondes supplémentaires par heure comparable. Les 10 minutes restantes ne sont pas utilisées pour cet écart.

Cherche aussi la fréquence des coupures, leur durée médiane et leur 95ᵉ percentile. Le percentile donne un repère pour les coupures les plus longues. Une journée atypique ou quelques passages répétés avec un seul téléphone peuvent limiter la confiance du diagnostic.

Le score de **performance relative** situe le téléphone parmi les appareils admissibles des autres comptes. Dans chaque contexte comparable, on calcule la proportion d’appareils dont le taux de temps hors ligne est plus élevé. Une égalité compte pour moitié. La moyenne tient ensuite compte du temps passé par ton téléphone dans chaque contexte. Plus la note est élevée, mieux ton téléphone se situe. Si tous ont le même taux de coupure, la performance relative vaut 50, même si la qualité absolue est mauvaise. Sans autre référence admissible, ce score reste indisponible.

## Retrouver un itinéraire fréquent

Dans **Itinéraires**, choisis un groupe puis un sens. Le trait continu représente l’aller et les pointillés le retour. La vignette est un aperçu simplifié. Ouvre un passage dans le groupe pour voir son tracé détaillé. Le fond OpenStreetMap des aperçus visibles se charge à la demande et le navigateur peut réutiliser ses tuiles. Si le fond est indisponible, le tracé reste visible. Le premier trajet du groupe définit l’aller. **Comparer deux périodes** aide à vérifier si un changement de téléphone ou d’opérateur coïncide avec une évolution. Contrôle le sens du trajet et les dates avant de conclure.

Les localités de départ et d’arrivée sont recherchées sur le serveur. Une localité approximative reste une indication. Tu peux renommer un groupe, le fusionner avec un autre en inversant le sens si nécessaire, séparer des trajets ou réaffecter les trajets non classés. Ces corrections conservent les mesures originales.

## Importer, sauvegarder et supprimer

- Dans **Mes trajets**, utilise **Exporter une sélection** pour plusieurs trajets ou **Télécharger le ZIP** dans une fiche. Ces archives contiennent des positions et des horaires précis. Garde-les dans un espace privé.
- **Importer un ZIP → Examiner le ZIP** permet de vérifier les doublons et le rattachement des trajets avant confirmation. Un conflit d’identifiant ou un trajet déjà supprimé définitivement peut empêcher l’import.
- **Modifier le rattachement** change le téléphone auquel un trajet appartient sur le serveur. Vérifie le choix avant de l’enregistrer.
- Une suppression **sur le téléphone** est respectée par la synchronisation automatique. Une synchronisation complète peut retélécharger le trajet.
- **Supprimer ce trajet du serveur** retire la copie du serveur et demande la suppression des copies correspondantes sur les téléphones du compte à la synchronisation suivante. Une copie exportée séparément reste à ta charge.

## Décider de participer à la communauté

Lis les conditions et les seuils en vigueur dans **Paramètres → Personnel → Participation communautaire**. La participation inclut toutes tes mesures admissibles déjà sur le serveur et les prochaines. Elle ne déclenche aucun envoi du téléphone. L’accès aux résultats communautaires commence au premier trajet admissible partagé.

La carte communautaire peut inclure tes propres mesures. Elle cherche les données des 90 derniers jours et indique la période utilisée si elle doit remonter plus loin. Une zone vide ne prouve pas une absence de réseau. Elle peut manquer de mesures ou être protégée par un seuil. **Données insuffisantes** signale notamment les zones avec moins de trois comptes, moins de trois trajets ou sans taux exploitable.

Dans **Trajets → Communauté**, choisis l’indicateur **Qualité**. Le serveur contrôle les seuils séparément pour la réception, l’envoi, la latence et la stabilité avant de calculer la note de chaque téléphone. La carte affiche leur moyenne, chaque téléphone comptant autant. Avec deux téléphones en ligne, l’un à 0 et l’autre à 50 Mbit/s, la moyenne de leurs notes de réception est 50/100. Si seule la disponibilité entre dans le calcul, la fiche le précise. Sélectionne une zone pour savoir si la note est partielle, repose sur une estimation ou utilise une période ancienne.

**Suspendre en conservant ces mesures** conserve les anciennes contributions admissibles. **Retirer toutes les mesures** les exclut des prochains calculs. Si tu as déjà suspendu ta participation, tu peux encore choisir **Retirer les mesures conservées**. Dans les deux cas, tu perds l’accès communautaire et conserves l’espace privé. La reprise remet en jeu tout l’historique admissible du compte.

Les seuils peuvent changer sans notification et descendre à une seule personne. À ce niveau, une statistique peut révéler des habitudes individuelles, surtout dans un lieu peu fréquenté. La combinaison de filtres rares peut aussi permettre des déductions avec des seuils plus élevés. Consulte la [politique de confidentialité](https://netmap.chaxiraxi.ch/confidentialite) avant de faire ton choix.


## Administrer une instance

Le compte administrateur accède à **Paramètres → Administration**. Les réglages personnels et le choix de participer restent indépendants du rôle.

- Dans **Inscriptions**, choisis **Fermée**, **Sur invitation** ou **Ouverte**, puis **Enregistrer la politique**. En mode sur invitation, sélectionne une validité de 1 à 720 heures et utilise **Créer une invitation**. Copie le code dès son affichage et transmets-le en privé. Il permet de créer un seul compte. Si le destinataire n’en a plus besoin, choisis **Révoquer l’invitation**.
- Dans **Seuils de confidentialité**, règle le nombre minimal de comptes distincts pour chaque type de filtre. Par exemple, si les minimums sont 5 pour l’opérateur, 4 pour la période et 3 pour leur combinaison, une recherche associant les deux exige au moins **5 comptes**. Chaque membre peut consulter les seuils dans ses paramètres personnels. Avant de les abaisser, tiens compte des risques de déduction sur les trajets déjà enregistrés.
- Consulte le [guide du serveur](../server/README.md) pour créer le premier administrateur, démarrer l’instance, vérifier une mise à niveau et préparer une restauration.
