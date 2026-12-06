# Attribuer un domaine

Ajoutez le nom d’hôte exact utilisé pour accéder à un espace géré. L’opérateur configure DNS et TLS séparément.

## Étapes

1. Ouvrez l’espace géré que vous souhaitez configurer.
2. Sélectionnez « Domaines ».
3. Saisissez uniquement le nom d’hôte, sans protocole comme `https://`, sans chemin ni paramètres.
4. Choisissez « Ajouter le domaine » et vérifiez que le nom d’hôte apparaît dans la liste.

## Ensuite

Le nom d’hôte est associé à l’espace sélectionné. Cet ajout ne configure ni DNS, ni TLS, ni la connexion inter-domaines.

## Problèmes courants

- Si l’action est absente, vérifiez vos autorisations et si le dossier est archivé ou qu’une opération de base de données est en cours.
- Si le site reste inaccessible après l’enregistrement, demandez à l’opérateur de vérifier DNS et TLS.

[Ouvrir les espaces gérés](/admin/tenants)
