# Mesures de navigation et de calcul sur le NUC

La référence est la V0.11.1. Le relevé final porte sur la V0.11.6. Les deux séries utilisent les mêmes zones fictives, avec les tracés visibles, sur le NUC du service et le même poste de développement. La charge du NUC et les délais réseau varient. Les mesures décrivent ces conditions de test.

## Ce que voit le navigateur

Le compte de mesure contient 25 trajets synthétiques de 4 800 secondes, soit 120 000 intervalles. Les empreintes du jeu ont été contrôlées avant les deux mesures. Brave tourne dans un profil neuf à 1 280 × 900 pixels, sur le moteur Chromium 159.0.8154.113 en rendu logiciel. Le centre est fixé à 46,8° N et 6,2° E au zoom 13. Les requêtes vers les fonds de carte externes sont bloquées. La fiche de zone reste fermée.

Les flèches vont de la référence vers la version mesurée. Chaque action est exécutée une fois par grille. Les délais incluent le geste, la stabilisation de la carte et au moins 350 ms de silence réseau. La colonne « Requêtes API » couvre tous les appels applicatifs observés. Les octets incluent les en-têtes et les ressources chargées par la page. Le temps de tâche et la mémoire décrivent le fil principal du navigateur. La collecte mémoire, les calculs dans le Worker et les autres processus interdisent d’en déduire la consommation totale du navigateur.

| Rendu | Étape | Durée (ms) | Requêtes API | Octets transférés | Temps de tâche (ms) | Tas JS utilisé (Mio) |
|---|---|---:|---:|---:|---:|---:|
| Carrés | Ouverture | 5 420 → 3 801 | 10 → 9 | 642 812 → 698 767 | 398,8 → 216,6 | 10,4 → 10,5 |
| Carrés | Déplacement 2 s | 4 234 → 3 358 | 1 → 1 | 65 435 → 64 494 | 169,1 → 178 | 30,2 → 23,2 |
| Carrés | Retour | 388 → 373 | 0 → 0 | 0 → 0 | 29,5 → 17 | 34,4 → 34,9 |
| Carrés | Zoom | 1 614 → 826 | 1 → 1 | 68 701 → 86 105 | 63,1 → 50,2 | 5,8 → 6,3 |
| Carrés | Indicateur | 370 → 374 | 0 → 0 | 0 → 0 | 23,8 → 23,7 | 34,7 → 8,2 |
| Hexagones | Ouverture | 5 327 → 3 723 | 10 → 9 | 644 176 → 700 251 | 196,1 → 222,8 | 10,5 → 10,5 |
| Hexagones | Déplacement 2 s | 4 226 → 3 494 | 1 → 1 | 66 910 → 65 249 | 185,9 → 180,1 | 5,5 → 23,9 |
| Hexagones | Retour | 388 → 373 | 0 → 0 | 0 → 0 | 25,6 → 17,3 | 12 → 35,3 |
| Hexagones | Zoom | 1 607 → 797 | 1 → 1 | 70 443 → 87 684 | 35,7 → 48,8 | 37,4 → 6,5 |
| Hexagones | Indicateur | 390 → 376 | 0 → 0 | 0 → 0 | 25,4 → 27,4 | 21,7 → 8,5 |

Dans les trois représentations, le même geste continu déclenche une demande de mesures après stabilisation. La série finale ajoute un déplacement horizontal de 240 px au nouveau zoom, puis un retour de 120 px. Les retours complets et partiels restent à **zéro demande de mesures et zéro octet reçu**, y compris en chaleur. Le retour complet fonctionnait déjà dans la première série. La carte privée conserve les résultats avant et après l’affichage de la moyenne par trajet.

| Rendu | Appels pour 240 px | Octets reçus | Durée du retour à mi-chemin (ms) | Octets reçus au retour |
|---|---:|---:|---:|---:|
| Carrés | 1 | 82 362 | 405 | 0 |
| Hexagones | 1 | 78 765 | 407 | 0 |
| Chaleur | 1 | 82 362 | 387 | 0 |

Le calcul local ajoute des données lors du premier téléchargement d’une zone détaillée. Le zoom est plus rapide ici malgré cette hausse. Le navigateur consacre aussi du temps à la validation des fragments, au calcul de leur taille estimée, à l’assemblage des tracés et au dessin. Un retour en mémoire évite les échanges et le calcul des indicateurs, mais il nécessite encore un rendu. Les mesures du script du Worker utilisent Resource Timing. Elles ne comptent pas les ressources secondaires internes au Worker. Le contrôle de trafic des requêtes API reste indépendant.

## Ce que le cache évite

Quand deux vues personnelles se chevauchent, la carte découpe la nouvelle emprise en rectangles déjà chargés. Elle vérifie la couverture entière, y compris les zones vides, pour la même sélection, le même compte, la même révision, le même niveau de zoom et la même résolution effective. Elle ne dessine les chemins superposés qu’une fois par portion. La marge peut atteindre 32 pixels si elle ne réduit pas la résolution. Une bande manquante déclenche une demande groupée. Les clés des fragments permettent de confirmer les mesures inchangées et de réutiliser leur calcul.

Dans la V0.11.6, la page du navigateur conservait jusqu’à 18 vues privées sous un budget estimé de 16 Mio. Depuis la V0.12.0, cette limite est de 32 vues à budget égal. Le transport conserve jusqu’à 96 fragments par cache sous un budget estimé de 8 Mio. Les calculs par fragment privé sont bornés séparément. Ces limites concernent des structures de données. Elles ne bornent ni le tas JavaScript complet ni les textures du navigateur. Les agrégats autorisés restent en mémoire sur le NUC jusqu’à deux minutes, avec au maximum 64 entrées, 1 Mio par réponse et 16 Mio au total. Le serveur contrôle l’accès et les seuils à chaque consultation partagée.

Le navigateur garde les images du fond récemment affichées dans une marge de deux à cinq tuiles selon la taille de la carte. Cette marge évite de jeter trop vite les images pendant un aller-retour. Elle ne provoque aucun préchargement. Après éviction, les règles du cache HTTP du fournisseur s’appliquent.

Le test [de retour partiel](../server/tests/map-pan-cache.cjs) démarre la vraie carte et remplace le serveur par des données fictives. Il répond aux demandes d’images par des pixels locaux sans cache HTTP. Dans la V0.11.5 à 1 440 pixels de large, pour chaque représentation, le retour à mi-chemin produisait un appel de mesures et le recalcul de trois cellules. Le retour complet redemandait deux images. À 1 920 pixels de large, ce nombre atteignait quatre pour les carrés et les hexagones, deux pour la chaleur. Dans la V0.11.6, les deux retours à 1 440 et 1 920 pixels ne produisent aucun appel de mesures, aucun calcul de cellule et aucune demande d’image. Le déplacement vers la nouvelle zone transfère et calcule une seule des deux cellules présentes. Le test examine également les pixels du tracé continu. Les temps de réponse des serveurs publics OpenStreetMap restent hors mesure.

## Pendant le glissement

Dans la V0.12.0, le dessin des zones personnelles suit le pointeur pendant le mouvement. Le navigateur rassemble les cellules et les morceaux de tracés des vues compatibles, puis les redessine au rythme de l’affichage. Les critères sont le compte, la révision, les filtres, le zoom et la résolution effective. La carte conserve jusqu’à 32 vues sous le même budget de 16 Mio. Les données sorties du cache et les zones jamais explorées peuvent demander un nouvel appel. En Communauté et Comparaison, seul le dessin déjà autorisé suit le déplacement. Une nouvelle consultation implique une vérification des droits par le serveur.

Le [test de glissement](../server/tests/map-pan-diagonal.cjs) reprend huit positions relatives et trois retours en diagonale à zoom 16. Il simule un tracé oblique dans une carte de 1 133 × 668 pixels. Les intervalles et les positions géographiques sont fictifs. Une fois la souris enfoncée, il vérifie séparément les pixels du tracé et des cellules après chacun des 18 mouvements de retour, puis après un maintien de 260 ms. Il retient aussi la première réponse à un déplacement vers une zone nouvelle pour contrôler les pixels connus après le relâchement.

| Sur les huit vues, pour chaque représentation | V0.11.7 | V0.12.0 |
|---|---:|---:|
| Contrôles d’image avec au moins un point connu absent, sur 66 | 51 | 0 |
| Requêtes de mesures pendant le geste | 0 | 0 |
| Requêtes de mesures, vue initiale comprise | 8 | 6 |
| Longueur horizontale de tracé transmise dans la simulation | 9 268 px | 2 835 px |

Les 6 405 paires de points de contrôle des trois représentations sont visibles avec Canvas. Un second passage vérifie la couleur du tracé WebGL dans l’image composée en thème sombre. Le test masque les boutons de zoom et les infobulles qui recouvrent volontairement certains points. Ce contrôle n’évalue ni la cadence de défilement ni le débit réseau. La longueur projetée sert à vérifier la découpe du tracé et ne mesure pas des octets.

Au premier retour, un coin de la vue reste inconnu. Après 180 ms de repos, le navigateur demande les données qui lui manquent. Les deux derniers retours sont entièrement couverts, notamment grâce aux bandes voisines que le serveur a confirmées vides. Ils ne déclenchent ni requête de mesures ni calcul par le Worker. Sans cette information facultative, les huit vues nécessitent un appel chacune. Les pixels connus restent visibles dans les deux cas. Les tuiles du fond sont indépendantes. Sur les trois retours, le test qui désactive le cache HTTP compte respectivement trois, une et zéro demandes d’images. Dans chaque série, ces adresses de tuiles apparaissent pour la première fois. Aucune image déjà demandée à ce zoom n’est réclamée à nouveau.

Pour cartographier les bandes vides, le NUC consulte l’index spatial puis vérifie les candidats du compte. Une lecture initiale sur tous les segments du compte faisait passer la médiane de 123 à 413 ms en carrés sur un premier essai. Dans le [banc de charge](../server/tests/README.md#charge-sur-historique-long) du candidat `dc1e93c8`, le coût médian supplémentaire de la vérification est de 30 ms en carrés et 22 ms en hexagones. La taille de la réponse augmente respectivement de 162 et 193 octets. Le serveur omet cette information au-delà de 131 072 segments sur le compte. Les vues déjà chargées et la réutilisation des tracés restent disponibles.

Un second essai à 850 × 501 pixels réduit aussi les déplacements en proportion. Les trois retours se font alors sans nouvel appel de mesures. Une variation de taille du navigateur suffit donc à changer la couverture des coins. Sur le NUC et les 120 000 intervalles fictifs du banc, les trois représentations ont demandé un seul appel au terme du déplacement continu de deux secondes et aucun octet de mesures au retour complet et partiel. Le fond de carte reste exclu de ce banc.

Dans une série complémentaire sur le NUC, la carte de 887 × 502 pixels au zoom 16 a affiché 18 vues successives par représentation. Après chargement de la vue de départ, douze positions ont réutilisé les données en mémoire et six ont demandé les parties manquantes. Les listes de zones au retour sur le même cadrage concordaient. Sur les vues déjà explorées, trois allers-retours à la souris sans relâcher le bouton ont produit 120 événements de déplacement par représentation, sans requête de mesures. Les deux couches sont restées montées. Le plus long intervalle observé entre images allait de 42 à 55 ms selon la série. Ces essais en navigateur sans fenêtre utilisent un rendu WebGL logiciel.

Dans le premier candidat, un décalage de 270 pixels vers l’ouest et 160 vers le sud pouvait laisser, entre deux rectangles, une bande d’une largeur inférieure à 10⁻¹⁴ degré. Une fois projetée sur la carte, sa largeur était nulle. Le serveur refusait alors toute la demande. Le [test de précision](../server/tests/map-path-bands-rounding.cjs) vérifie que le navigateur écarte ce découpage, conserve une véritable bande de 0,01 pixel et peut demander le tracé entier une seule fois en cas de refus lié aux bandes.

## Coût des requêtes sur le NUC

Le test Go recrée les 25 trajets du compte principal et un trajet de comparaison de 4 800 secondes dans une base vide. Il s’exécute sous Linux avec deux processeurs logiques disponibles pour Go. Les durées incluent les traitements SQLite, les calculs et la production de la réponse HTTP avec compression négociée. Le transport réseau et le rendu du navigateur sont mesurés séparément.

Chaque scénario est exécuté quatre fois. Après une première lecture, le tableau retient la médiane des trois suivantes. La référence et la colonne « Même requête » emploient la même route classique. La colonne « Tuiles » mesure un lot de tuiles sans clé de réutilisation. La colonne « Web » ajoute le calcul côté client pour les détails personnels et la comparaison. Une carte très étendue revient au calcul serveur. La carte communautaire fournit des agrégats dans les trois cas. Les trois dernières colonnes décrivent le travail du serveur pour la variante Web. Les allocations sont cumulées pendant la requête.

| Grille | Vue | Zones | Référence (ms) | Même requête (ms) | Tuiles (ms) | Web (ms) | CPU Web (ms) | Allocations Web (Mio) | Corps Web (o) |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Carrés | Vue entière | 10 | 896,58 | 779,06 | 784,89 | 850,23 | 846,82 | 35,91 | 915 |
| Carrés | Zoom | 27 | 708,84 | 414,65 | 75,66 | 87,77 | 87,62 | 6,01 | 11 225 |
| Carrés | Zoom et tracés | 27 | 723,26 | 404,02 | 82,01 | 90,26 | 90,69 | 8,31 | 64 284 |
| Carrés | Qualité | 27 | 713,73 | 395,41 | 75,37 | 91,53 | 92,49 | 6,19 | 11 236 |
| Carrés | Communauté | 27 | 27,74 | 0,99 | 1,25 | 1,06 | 1,21 | 1,04 | 1 739 |
| Carrés | Comparaison | 27 | 257,53 | 1,71 | 1,39 | 1,39 | 1,55 | 1,06 | 6 214 |
| Hexagones | Vue entière | 15 | 1 323,33 | 1 262,1 | 1 381,44 | 1 331,28 | 1 332,23 | 70,83 | 1 700 |
| Hexagones | Zoom | 52 | 951,27 | 468,94 | 147,5 | 166,21 | 165,15 | 11,38 | 19 619 |
| Hexagones | Qualité | 52 | 953,45 | 485,01 | 158,63 | 182,48 | 181,97 | 11,78 | 19 625 |
| Hexagones | Communauté | 52 | 60,05 | 1,7 | 1,68 | 1,28 | 1,31 | 1,06 | 4 822 |
| Hexagones | Comparaison | 52 | 508,49 | 1,94 | 2,2 | 2,02 | 2,33 | 1,09 | 12 688 |

Pour la carte communautaire, les premières requêtes Web prennent 63,6 ms en carrés et 139,3 ms en hexagones. En comparaison communautaire, elles prennent respectivement 133,1 et 290,1 ms. Les trois répétitions bénéficient d’une réponse en mémoire. Ce gain disparaît dès qu’une modification rend l’entrée obsolète.

Le zoom détaillé envoie davantage d’octets au navigateur pour le calcul local. Les vues entières conservent la charge de parcourir les segments et de réduire les résultats sur le NUC. Les requêtes classiques calculent aussi le cadrage complet. Le transport par tuiles le demande à la première ouverture puis s’en dispense tant que l’utilisateur navigue. Les résultats sur une même requête varient avec la charge du NUC. Les durées de traitement des requêtes HTTP et les délais du navigateur ne s’additionnent pas.

Les deux séries Go ont pour préfixes d’empreinte de manifeste `96f1d163` et `e50cd4ee`. Les tests directs du mode classique, du transport par tuiles et du calcul local concordent sur les mêmes vingt vues du compte de mesure, y compris les filtres et les bords de carte. Les seize vues détaillées ont été calculées en JavaScript. Les quatre autres ont utilisé les agrégats du serveur. La vérification conserve huit décimales pour les nombres flottants. Elle inclut le cadrage, les durées arrondies et les tracés.

## Contrôle sur un historique réel

Une copie isolée du compte de production a servi à comparer la V0.11.5 et la V0.11.6 sans transmettre les coordonnées à un tiers. Les réponses concordent sur les sept scénarios contrôlés. Le tableau donne une lecture par version avec le candidat final. Ces mesures sont indicatives et distinctes des médianes sur données fictives.

| Emprise personnelle | V0.11.5 (ms) | V0.11.6 (ms) |
|---|---:|---:|
| Petite vue dense | 824 | 467 |
| Région étendue | 1 460 | 902 |
| Sans mesure | 543 | 1 |
| Monde | 1 252 | 533 |
| Comparaison privée | 1 235 | 716 |

Les répétitions immédiates avec des tuiles connues et les droits à jour prennent 1,0 ms sur la carte partagée et 1,8 ms sur la comparaison communautaire.

Une première stratégie imposait l’index géographique à toutes les vues régionales et ralentissait la plus dense. Dans le choix final, la lecture privée utilise l’index géographique pour une zone peu chargée. Au-delà de 16 384 candidats géographiques, un deuxième contrôle borné choisit un parcours direct du compte s’il contient au plus 131 072 segments. La vue mondiale évite la jointure géographique. Le test [de sélection](../server/app/map_fragment_selection_test.go) contrôle 204 combinaisons d’emprise et de filtres contre un parcours en mémoire. Une seconde exécution a forcé la branche dense avec 16 401 candidats synthétiques supplémentaires.

Le cadrage initial de tout l’historique évite d’interpoler à nouveau les instants de début et de fin de chaque segment lorsque ceux-ci sont intégralement dans la période demandée. Une période tronquée emprunte le calcul général. Sur le poste de développement, la requête de cadrage seule est passée de 257–263 ms à 88–90 ms pour 120 000 segments. La comparaison directe avec la requête de la V0.11.5 a donné 1 680 résultats identiques sur un jeu supplémentaire, y compris à l’antiméridien et aux bornes de temps.

## Rejouer les mesures

Suivre les sections [Mesure navigateur reproductible](../server/tests/README.md#mesure-navigateur-reproductible) et [Charge sur historique long](../server/tests/README.md#charge-sur-historique-long). Garder les versions du moteur, le même jeu synthétique et les limites du conteneur. Exécuter les séries successivement, sans compilation ni autre test en parallèle. Contrôler les résultats des zones, les tracés et la comparaison avant de conclure sur un gain de temps.
