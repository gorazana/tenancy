# Assign a domain

Add the exact host people will use to reach a managed space. DNS and TLS are configured separately by the operator.

## Steps

1. Open the oldest record you manage that is not archived. The checklist follows this same entry for creation, domain and owner checks.
2. Select **Domains**.
3. Enter the host only, without a scheme such as `https://`, a path or a query.
4. Choose **Add domain** and check that the host appears in the list.

## What happens next

The host is associated with the selected space. Adding it does not configure DNS, TLS or cross-domain sign-in.

## Common problems

- If the action is missing, check your permissions and whether the record is archived or a database operation is in progress.
- If the site is unreachable after the host is saved, ask the operator to verify DNS and TLS.
- If the checklist remains incomplete, check that you updated the record it follows.

[Open the managed spaces](/admin/tenants)
