# Create a managed space

Set up a separate space with its own access and licence settings. This is a platform administration task.

## Steps

1. Open the creation form. Enter the name and check the identifier suggested from it.
2. Enter the **Web address** where people will sign in, such as `acme.example.com`. It is required and must not be used by the platform or another space.
3. Optionally name the owner to invite, if you may invite owners.
4. Choose shared storage, or isolated storage if available. Select a database server if that choice is shown.
5. Under **Tier and licence**, choose the intended tier and **Licence status**. For this setup task, select an active tier.
6. Set access dates if needed. Dates use UTC: **First day without access** is excluded from the access period. Blank dates mean no time limit.
7. Review the form and submit it.

## What happens next

The space is created with its web address. If you named an owner, the invitation link is shown once on the space's **People** tab, and it is emailed when email delivery works. Otherwise invite the owner from **People** later. Your platform operator account is separate from that owner's account.

## Common problems

- If the web address is rejected, enter an exact host name that no other space or the platform uses.
- If the identifier is rejected, use lowercase letters, numbers and hyphens and correct the field error.
- If isolated storage is unavailable, ask the platform operator about the required configuration and permissions.
- Sign-in needs the access conditions to be satisfied, not just a successfully saved record.

[Open the creation form](/admin/tenants/create)
