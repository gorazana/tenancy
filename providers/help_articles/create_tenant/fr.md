# Créer un espace géré

Configurez un espace distinct avec ses propres paramètres d’accès et de licence. Cette tâche relève de l’administration de la plateforme.

## Étapes

1. Ouvrez le formulaire de création. Saisissez le nom et vérifiez l’identifiant proposé à partir de celui-ci.
2. Saisissez l’« Adresse web » où les personnes se connecteront, par exemple `acme.example.com`. Elle est obligatoire et ne doit être utilisée ni par la plateforme ni par un autre espace.
3. Nommez éventuellement le responsable à inviter, si vous pouvez inviter des responsables.
4. Choisissez le stockage partagé, ou isolé si disponible. Sélectionnez un serveur de base de données si ce choix est proposé.
3. Dans « Niveau et licence », choisissez le niveau souhaité et le « Statut de la licence ». Pour cette tâche de configuration, sélectionnez un niveau actif.
6. Définissez les dates d’accès si nécessaire. Elles utilisent UTC : le « Premier jour sans accès » est exclu de la période d’accès. Des dates vides signifient qu’il n’y a pas de limite de temps.
7. Vérifiez le formulaire et validez la création.

## Ensuite

L’espace est créé avec son adresse web. Si vous avez nommé un responsable, le lien d’invitation est affiché une seule fois dans l’onglet « Personnes » de l’espace, et envoyé par e-mail lorsque l’envoi fonctionne. Sinon, invitez le responsable plus tard depuis « Personnes ». Votre compte d’opérateur de plateforme reste distinct de celui du responsable.

## Problèmes courants

- Si l’adresse web est refusée, saisissez un nom d’hôte exact qu’aucun autre espace ni la plateforme n’utilise.
- Si l’identifiant est refusé, utilisez des lettres minuscules, des chiffres et des tirets, puis corrigez l’erreur du champ.
- Si le stockage isolé n’est pas disponible, demandez à l’opérateur de vérifier la configuration et les autorisations nécessaires.
- Un enregistrement réussi ne suffit pas à permettre la connexion : les conditions d’accès doivent être remplies.

[Ouvrir le formulaire de création](/admin/tenants/create)
