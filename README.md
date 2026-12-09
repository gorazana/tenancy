# Gorazana Tenancy

Standalone Go package `github.com/gorazana/tenancy`, extracted from
`elcomware/enterprise-starter` main at `d1e7d9d1d755615f44a76e916f890f6414802610`.
The module key remains `tenancy`; this branch prepares package version `0.6.0`.
It targets the Core 0.9 runtime line (`core: ^0.9.0`) with schema-2 metadata.
Application installation requires a Gorazana CLI compatible with that runtime line.

Core `v0.9.0` and Tenancy `v0.6.0` form a planned coordinated next-minor release
(migration-plan step 14, security ports: ADR-23 R39–R44, R59). See the
[changelog](#changelog).
The source checkpoint keeps the existing `go.mod` dependency pin until the
coherent Core candidate is available. Release verification must use that candidate
and complete the coordinated generated-application gates before stable tags.

`TenancyReadSourcesProvider` and `TenancyDocumentVocabularyProvider` declare
their optional registry requirements through `module.Integration.Integrates`.
`Registry.Providers` omits the whole provider when its registry capability has
no selected provider. Once selected, a missing or broken registry refuses boot
with `tenancy.integration.unavailable`; the original error remains available
through `errors.Is` and `errors.As`, without appearing in public error text.

The following guide describes the module inside a consuming application.
Run application commands such as `go run . artisan ...` from that application's
root (for development, `testbench/app`), rather than from this package.

# Tenancy

The landlord side of multi-tenancy: tenants, exact domains, tiers and
licences, operator access, tenant storage and journaled database moves.

## Go facade

Import `github.com/gorazana/tenancy/facades` and call `facades.Manager()` in a booted app. The accessor resolves `tenancy.manager` and returns the application’s `*storage.Manager` and an error.

## Contents

- [What it does](#what-it-does)
- [Quick start](#quick-start)
- [Concepts](#concepts)
- [Operations](#operations)
- [Routes](#routes)
- [Permissions](#permissions)
- [Commands](#commands)
- [Configuration](#configuration)
- [Extending](#extending)
- [Testing](#testing)
- [Limitations](#limitations)
- [Changelog](#changelog)
- [See also](#see-also)
- [Changelog](#changelog)

## What it does

Tenancy owns the landlord tenant directory and everything needed to route a
request to the right tenant and the right database. Core defines the shared
ports; the application installs an identity provider that implements them.
Tenancy depends on those capabilities, with no concrete authentication package
or account-table dependency.

- Resolves the exact request host to a tenant before login and holds the
  tenant's operation lock for the whole request.
- Stores each tenant in the shared database or in an isolated database of its
  own, and moves tenants between them with a copy, check and delete flow.
- Manages domains (one primary per tenant), tiers, licence windows, status,
  the tenant profile and logo, and central operator access.
- Installs every module's tenant permission catalogue in each tenant.
- Provides the landlord pages under `/admin/tenants` and `/admin/tiers` and a
  JSON API under `/api/admin/tenants`.

Its SQL adapters, connection selection, scoped stores, migrations and
cross-process locks live in `database/storage`.

## Quick start

This sign-in example uses the optional [Defender provider](https://github.com/gorazana/defender).
Another provider can implement the same Core security contracts and supply its
own account provisioning and sign-in flow.

Create an application with the Core v0.8 CLI and add Defender with Tenancy:

```bash
go install github.com/gorazana/core/cmd/gorazana@v0.8.1
gorazana new myapp
cd myapp
gorazana add defender@v0.5.0 tenancy@v0.5.0
```

The landlord seed creates the first landlord account from `AUTH_SEED_EMAIL`
and `AUTH_SEED_PASSWORD`. Set both in `.env` first (for example
`AUTH_SEED_EMAIL=admin@example.test`): without them the seeder skips the
account, and setting only one is an error ("AUTH_SEED_EMAIL and
AUTH_SEED_PASSWORD must both be configured").

Run the first-run sequence (migrate, apply the module lifecycle, seed), create
a tenant owned by the seeded account, then prepare the tenant stores and
permission catalogues:

```bash
go run . artisan migrate
go run . artisan modules:apply
go run . artisan db:seed
# --operator-email is the AUTH_SEED_EMAIL account
go run . artisan tenant:create --name Acme --slug acme --domain acme.localhost \
  --operator-email admin@example.test \
  --owner-name Acme-owner --owner-email owner@acme.example
go run . artisan tenant:migrate --all
gorazana dev
```

`--domain` (required) is the tenant's web address, saved with it.
`--operator-email` (optional) must name an active landlord account given
membership; on a fresh install that is the `AUTH_SEED_EMAIL` account.
`--owner-name` and `--owner-email` (optional, both or neither) name the tenant
owner to invite: the command prints "Invitation emailed to …", or, when no
email was sent, the one-time invitation link on its own line. The seeded
administrator receives explicit `tenancy.*` grants. With the default `.env.example` values (`APP_URL=http://localhost`,
`APP_PORT=3000`), then:

1. Open `http://localhost:3000/admin/tenants` and sign in with
   `AUTH_SEED_EMAIL` and `AUTH_SEED_PASSWORD`.
2. Open the tenant, go to the People tab and invite the tenant owner (or name
   the owner when you create the tenant). The invitation link is shown once
   and emailed when mail is delivered.
3. The owner opens the invitation link, chooses their own password and signs
   in on `http://acme.localhost:3000/login`.

## Concepts

### Landlord and tenant data

- Landlord accounts, roles and permissions belong to the installed identity provider.
- Tenant accounts and grants live in the provider's registered tenant storage
  (Defender uses `member_*` tables). Workspace preferences are scoped and move
  with the tenant too.
- Every tenant-owned table has `tenant_id`, even in an isolated database.
- The landlord table `tenant_landlord_access` associates central operators
  with tenants. It never holds or authenticates tenant users.
- No fake tenant data or tenant memberships are seeded.

### Identity provider contract

Tenancy declares capability requirements, without requiring a module named
`access` or a Go dependency on Defender. Both are optional (ADR-23 R59.8.1):
without a security provider the application runs in open mode, where core's
`authz` answers every ability. Tenancy never resolves `Identity` or
`Permissions`: it reads the actor from `scope.From(ctx).Actor` and asks core's
`authz`. It uses these Core security ports (`github.com/gorazana/core/contracts/security`,
ADR-23 R39):

| Binding | Port | Use |
| --- | --- | --- |
| `security.accounts` | Optional `Accounts` | Operator lookups (`Find`, `ByEmail` in installation scope), owner invitations (`Invite` with `Owner: true` in the tenant's scope) and owner links (`Pending`, `Link`, ADR-23 R62) |
| `security.catalogue` | Optional `Catalogue` | A new tenant's permission catalogue, synced by core's `authz.SyncCatalogues` in its scope |

Requests read the actor from `scope.From(ctx).Actor`; an installation request
is one with `scope.From(ctx).Tenant == 0`. Platform pages accept only an
installation actor, and an identity store that cannot answer gives 503 without
signing anyone out.

Operators are installation accounts. `security.accounts` answers
`Find` with credential-free `Account` values (ID, name, email, `Active`);
Tenancy always asks in installation scope, whatever tenant the request is in.
Missing or deleted accounts are omitted, and membership takes effect only for
an active account. Directory failures propagate, and an unbound
`security.accounts` prevents repository construction.

Tenancy stores account identifiers in `tenant_landlord_access` and validates
accounts through the provider. Its SQL repositories never join authentication
tables. Operator detail pages fetch all member accounts in one batch
and omit deleted accounts while retaining inactive operators for administration.
Creating or adding membership checks account existence; membership reads recheck
active status, so an account deleted or suspended afterward loses access even
when its association remains stored.

Version 0.2.0 adds a landlord upgrade migration that removes the old account
foreign key while preserving memberships and the tenant foreign key. SQLite
rebuilds the table transactionally, preserving its columns, constraints,
indexes and triggers; PostgreSQL drops the account constraint atomically.
Rollback retains this provider-neutral boundary because a replacement provider
may not own any SQL account table. Custom repository construction supplies
`security.Accounts` to `repositories.NewTenants`.

### Host resolution and sign-in

Core's `core.tenant` pipeline stage runs before the session starts (ADR-23
R40). It asks Tenancy's `tenancy.tenants` port: `Resolve` maps the exact
request host to a tenant (0 for a landlord host), and `Enter` checks the
tenant's status, tier, licence and storage state under its operation lock,
selects its store and holds a shared tenant operation lock through the
handler. Refusals answer by error kind: unknown host 404, suspended tenant or
one outside its licence 403 (recorded as `tenancy.resolution.failed`), moving
or restoring tenant, lock pool or store outage 503 with `Retry-After`.

- Forwarded host headers are never used to select a tenant.
- Unknown hosts never fall back to central login or to another tenant.
- The process-wide default database connection never changes for a request.
- Tenant access requires active status, an active assigned tier and a valid
  licence window.
- The tenant `Scope` middleware requires the resolved realm and an
  authenticated tenant user. It never picks a tenant from URL parameters.
- The native custom `tenant` guard uses a tenant-specific session key and
  checks the stored user. A landlord cookie, or tenant A's cookie, cannot
  authenticate tenant B.
- Platform management rejects tenant contexts independently of Gate grants.
- On a landlord host, selecting a tenant is only a platform context. It never
  authenticates a tenant user: open the tenant's domain and sign in with a
  tenant-owned account.

Landlord hosts are `localhost`, `127.0.0.1`, `::1`, `http.host`, `APP_HOST`,
the host of `APP_URL` and every host in `TENANT_LANDLORD_DOMAINS`. A landlord
host cannot also be a tenant domain.

Session cookies are always host-only (no `Domain` attribute). When
`SESSION_SECURE` is on they use the `__Host-` prefix, so one subdomain cannot
set another's session. A custom domain has its own host-scoped login; central
login gives no cross-domain SSO.

### Domains

Domain assignment is a platform operator action. Verify control of a domain
before you assign it. DNS records, TLS certificates and reverse-proxy host
configuration are your job; this module does not manage them.

Each tenant with domains has exactly one primary domain
(`tenant_domains.is_primary`, enforced by the partial unique index
`tenant_domains_one_primary`).

- The first domain added becomes primary.
- On the Domains tab, an operator with `tenancy.domains.create` can make
  another domain primary (`POST /admin/tenants/{id}/domains/primary`). The
  switch is atomic, runs under the tenant operation lock and is audited as
  `tenancy.domain.primary_changed` with the old and new host.
- Removing the primary domain is refused (409) while another domain remains.
  Make another domain primary first. The last domain can always be removed,
  and the next one added becomes primary.
- The upgrade migration marks, for each tenant without a primary, its first
  normalised domain in lexical order (the host used before), so existing
  links keep their host.

### Public tenant links

Links that leave the application (notification email, SMS, WhatsApp) use the
core `TenantURLs` port (binding `tenancy.urls`, implemented by
`usecases.URLs`).

- It works only from the trusted tenant scope (request or background job),
  never from a `Host` header.
- It rechecks status, licence and connection.
- It builds `<scheme>://<domain><path>`. The domain is the primary domain, or
  the first registered domain in lexical order if none is flagged. The scheme
  comes from `http.url` (HTTPS when `SESSION_SECURE` is on), with its default
  port.
- A tenant without a domain has no public URL. Callers fail closed instead of
  using the platform origin.

Owner invitation and tenant switcher links use the primary domain plus the
configured public origin. An explicit `APP_URL` port is kept. Loopback and
`.localhost` development hosts may fall back to `APP_PORT`; production URLs
never inherit an internal listener port. The request `Host` and forwarding
headers never choose public links.

### Shared and isolated storage

New tenants start on the shared connection (`TENANT_SHARED_CONNECTION`). An
operator picks **Shared** or **Isolated** when creating a tenant and can change
it later from the tenant's Database tab. The tab shows the kind in use, the
isolated database's ID and one "Move to" list (the shared database, or a new
isolated database).

- **Same engine only.** Source and target must be SQLite to SQLite or
  PostgreSQL to PostgreSQL. Cross-engine conversion is not implemented.
- **Created on demand.** An isolated database is created on the shared
  connection's engine and named by a random UUID, never by the tenant:
  - SQLite: a file `<uuid>.sqlite` in `TENANT_DATABASE_DIRECTORY` (default
    `storage/tenants`).
  - PostgreSQL: a database `tdb_<uuid hex>` on the shared server, using the
    shared credentials (which need `CREATEDB`).

  It is recorded in the landlord `tenant_databases` table. Its connection
  profile `tdb_<uuid hex>` is registered at runtime on first use in every
  process, through `core/database/connections.go`. Registration adds a
  profile once and never repoints it, and is serialised with every profile
  read; a connection already resolved reads no configuration.
  `backup_verify_*` profiles follow the same rule. `tsrv_*` profiles are
  registered at boot.
- **Deleted, never reused.** After a tenant has moved out of its isolated
  database and the move has completed, the database is deleted (the SQLite
  file and its journal files, or `DROP DATABASE … WITH (FORCE)`). A database
  created for a move that never started is deleted too. Deletion applies only
  to databases in the registry, only when no tenant holds them, and only after
  checking that no tenant rows remain. Reuse would leave an earlier tenant's
  data in freed pages and backups, and an empty database costs almost nothing
  and takes milliseconds to create.
- **The database ID is not a secret.** It is a random label that reveals no
  host, file path or credential. Only the Database tab shows it; lists and the
  record header show only Shared or Isolated.
- **Static profiles.** A tenant can also move to a named isolated connection
  that already exists in `config/database.go`. Transfer inputs are connection
  names, never hosts, DSNs or passwords. Provision those databases,
  credentials and network access yourself. The platform never creates or
  deletes static profiles. An isolated connection is reserved for one tenant,
  and persistent storage identities stop two differently named connections to
  the same physical tables from both becoming targets.

### Placement servers (PostgreSQL)

Isolated databases can live on extra PostgreSQL servers, for example a tier's
own hardware or a regional server. The shared database always stays on the
main server. SQLite installs have only the main server.

```dotenv
TENANT_DATABASE_SERVERS=premium,eu
TENANT_SERVER_PREMIUM_LABEL="Premium server"
TENANT_SERVER_PREMIUM_HOST=pg-premium.internal
TENANT_SERVER_PREMIUM_PORT=5432
TENANT_SERVER_PREMIUM_USERNAME=app          # needs CREATEDB
TENANT_SERVER_PREMIUM_PASSWORD=change-me
TENANT_SERVER_PREMIUM_DATABASE=postgres     # maintenance database
TENANT_SERVER_PREMIUM_SSLMODE=require
```

- A server key is lower case, starts with a letter and may contain digits and
  `-` (at most 32 characters); `main` is reserved. In variable names `-`
  becomes `_`.
- Defaults: port `5432`, database `postgres`, SSL mode `disable`, label
  "`<Key>` server".
- Each server gets an administrative profile `tsrv_<key>`. Credentials stay
  in configuration and never reach the UI.
- Unreachable servers, and servers on a different engine, are hidden.
- Each tier names its default server (Tiers, "New isolated databases go to").
  Operators can override it per tenant when creating the tenant or in the
  "Move to" list. Moving between servers uses the same copy, check and delete
  flow. Each database records its server.

### Database health

Every isolated database carries a storage identity token claimed by its
tenant. A health check, cached for two minutes, confirms that each held
database is reachable on its configured server and still carries that token.
This catches a removed server, an unreachable one, or one repointed at another
host (even one with a database of the same name).

- The Tenants list and the tenant's page show a red "cannot open" alert that
  names the tenant. Unused leftovers show as a warning.
- For SQLite a missing file is reported, never recreated.
- Run `tenant:databases` after changing server settings, or in your deploy
  pipeline. It lists problems and exits non-zero if any tenant cannot open.

### Tenant migrations

Core runs scoped migrations (ADR-23 R48): `migrate:scoped` (also run by
`modules:apply`) walks every tenant's store and applies each store's missing
migrations once, recording them in the store's `core_scoped_migrations`
table. Tenancy calls core's `database.MigrateScoped` itself for a store
before it uses it: a new tenant's store, a transfer target and a restore
target (`Storage.Prepare`, which also bootstraps the store's identity, adopts
retained data-only copies and verifies the table inventory). The Database tab
shows "Up to date" or the number of waiting updates (for example after a
deploy adds tenant tables). Apply them there for one tenant, or with
`tenant:migrate --all` (or core's `migrate:scoped`) for all.

- Landlord migrations are native Goravel migrations in
  `database/migrations/landlord/` (`Signature`, `Up`, `Down`), registered with
  `module.Migrations` in the `FeatureMigrations` phase. They create routing
  metadata and add licence and tier fields. The routing,
  membership and claim tables are one dependency group. The landlord schema
  creates `tenant_landlord_access` directly; no membership table is renamed.
  These signatures target a fresh schema: reset a development database that
  predates the current module names.
- Tenant tables are declared in `storage.scoped`, with migrations registered through `database.ScopedMigrations` and run by
  core's runner. Tenancy itself declares no tenant tables. The tenant
  registry combines the tables of every active module (provider-owned tenant tables,
  workspace preferences, settings and so on) in dependency order. Only
  modules activated in `bootstrap/modules.go` take part; there is no
  autodiscovery.
- Each tenant migration receives its target schema explicitly, so an isolated
  tenant migration never changes the global landlord connection.
- History is tracked per physical store in core's `core_scoped_migrations`
  (a store-level table without `tenant_id`, never carried as tenant data).
  A shared database is migrated once, not once per tenant. Isolated stores
  receive the same registry. Tenancy's former `tenant_migrations` history is
  dropped by its scoped migration `20261208000000_drop_tenant_migrations`;
  core's first run re-runs every re-runnable `Up`.
- `tenant:migrate --landlord` runs ordinary landlord migrations. Tenant
  migrations never replay landlord auth tables inside isolated databases.
- Migrating one tenant excludes that tenant's active operations. Schema
  changes to a shared store affect many tenants: schedule them in a
  maintenance window.
- The full manifest moves accounts, hashed passwords, grants and preferences
  with the tenant's business data.

### Retired tables

When a module is removed, its tenant tables stay in every store that already
held them. No migration describes them any more. The removal records their
names (`core/module.RetiredTables`, from `bootstrap/retired.go`) and Tenancy's
provider declares them to the storage manager. From then on:

- The registry check accepts them, so `tenant:migrate`, snapshots, restores
  and transfers keep working. Any other unregistered table that carries
  `tenant_id` is still refused. A retired table must keep a primary key and
  foreign keys that include `tenant_id`; it may reference registered tables
  and other retired tables, and no registered table may reference it.
- A retired table's columns are whatever the store holds. Tenancy reads them
  from the store's catalogue each time; nothing compares them with a recorded
  list.
- Retired tables are carried parents first. The order comes from their
  foreign keys in the store, not from the order they were recorded in, so a
  removed module may reference another removed module's table. Tables that
  reference each other in a cycle are carried in recorded order with the
  foreign-key checks postponed to commit. SQLite postpones every foreign
  key. PostgreSQL postpones only constraints declared `DEFERRABLE`: a cycle
  of ordinary constraints whose rows reference each other still makes a
  move, cleanup or restore fail there, with nothing half-written, exactly
  as it did while the module was installed. Snapshots and emptiness checks
  are not affected.
- A store may or may not hold a retired table. A store created after the
  removal does not have it.
- A snapshot lists the registered tables, then the retired tables its store
  holds, with the columns it observed. Backup writes them into the archive.
  Active, suspended and archived organisations can be snapshotted, under
  the exclusive operation lock and without a status change, so a purge can
  back up an archived organisation first (owner decision P6); a moving one
  cannot.
- A restore replaces everything the target holds for the organisation,
  retired rows included. It accepts an archive's retired tables only when
  they are still recorded as retired; the registered tables must match the
  registry exactly, as before.
- A transfer copies the organisation's retired rows with the same digest
  check as registered tables, and `Cleanup` removes them from the source,
  children first. `Empty` and `Unused` count retired rows as data, so a
  database that still holds them is never deleted as unused.
- Retired landlord tables are declared as landlord tables, so a central
  table with a `tenant_id` column is not mistaken for tenant data.

**Data-only copies.** A transfer or restore target that lacks a retired
table receives one when the organisation has rows for it: the columns,
their types, nullability and the primary key, created in the same
transaction as the rows. Defaults, identity or serial sequences, secondary
indexes and foreign keys are not recreated. A transfer reads the exact
column types from the source store. A snapshot records them too (engine
and each column's type), Backup keeps them in the archive manifest, and a
restore into the same engine creates the table from them. The types of a
copy therefore never depend on which organisation arrived first. A
recorded type reaches `CREATE TABLE` only in a closed shape (plain words,
an optional numeric modifier, a time-zone phrase, an array suffix) without
constraint keywords (`core/database.ValidColumnType`); spacing and case
are normalised first, since SQLite prints declarations verbatim. The types
of every table this repository's migrations create pass it on both
engines. A table with a type outside it (a user-defined or quoted type) is
still carried, but its types are not recorded, so a store that lacks it
gets a copy typed from the values.

A carry is refused for a type conflict only when it is genuine: on
PostgreSQL, between two real tables whose column differs in kind (text
against bytea, not integer against bigint or varchar against text), and
only for an organisation that has rows there. The refusal names the
column. Nothing is compared on SQLite or when either side is a data-only
copy; values that do not fit are then refused by the engine or by the
transfer's digest, and nothing is written.

A restore has no source store to compare with, so every restored retired
table is verified by reading it back: the rows the target store returns
must equal the archived values (integers, decimals and text by their
written form, times as instants). A column that rounded a number, dropped
a fraction or a time zone, or, on SQLite, turned `'007'` into `7` by
column affinity makes them differ; the restore is refused inside its
transaction and nothing is written. This holds on both engines, for real
tables and data-only copies, and when a side's column types are unknown.

Before that, PostgreSQL gets an early refusal that names the column when
both sides' types are known and the target is a real table: only the same
type or a true widening is accepted (a narrower integer into a wider one
or into a `numeric` with room; `numeric` with the same scale and at least
as many integer digits, or unconstrained; a timestamp of the same zone kind
with equal or finer precision; character types into text or `character
varying`, where the engine itself refuses a value that is too long).
`real` into `double precision` is not accepted. Each data-only copy is recorded in that store's
`tenant_retained_copies` table (`Manager.RetainedCopies`).

An archive without recorded types (taken while the module was installed,
or on the other engine) falls back to the archive's values: each column
takes the type of its values (text, integer, float, boolean, timestamp or
bytes; a PostgreSQL `numeric` becomes text and JSON becomes bytes). A
column holding only nulls stays untyped on SQLite and becomes text on
PostgreSQL. Such a copy stays usable: organisations whose values fit move
in and out of it.

**Purged tables.** After `module:purge` removes a module's data, its
tenant tables are recorded as purged (`core/module.PurgedTables`). No store
may hold them. A backup taken before the purge still lists them: restore
accepts that archive and skips those tables.

A data-only copy keeps the rows intact for a later transfer, snapshot or
`module:purge`. It is not the module's own schema: re-adding the module to a
store that holds one adopts a table without its defaults, sequences, indexes
and foreign keys. Purge the retained data, or rebuild those tables by hand,
before re-adding the module there.

### Module purge

Tenancy binds `core/contracts/tenancy.StorePurges` as `tenancy.purges`,
the scoped-store side of `module:purge`. Its `StorePurge` request names the
module, scoped tables and migration signatures. The caller receives the
trusted `scope.TenantID` in each cleanup callback. Only retired tables (a
removed module's) can be named (ADR-23 R61.7.2): a registered table belongs
to an installed module and is refused with `table "<name>" belongs to an
installed module and cannot be purged` by `ModuleRows`, `PurgeModuleRows` and
`DropModuleTables` alike, before any store is opened; remove the module
first. A landlord or framework table in the same database as the shared
store cannot be reached.

- `Inspect` counts rows per organisation and per store and changes nothing.
- `Purge` takes each organisation's exclusive operation lock in turn,
  archived organisations included, reads its placement again, runs the
  caller's cleanup for it, and deletes only that organisation's rows,
  children first, in one transaction.
- An organisation with a database move or a restore in flight is reported
  as blocked and left untouched, as is its store. Finish the move with
  `tenant:transfer` and run the purge again.
- A runtime failure is reported separately in `PurgedTenant.Failed`; it
  keeps that organisation's rows and protects its stores, including empty
  ones. Other organisations continue and a later run can finish. Classified
  errors keep their identity and code. Other tenant/store errors receive
  `tenancy.purge.tenant_failed` or `tenancy.purge.store_failed`; their private
  causes remain reachable through `errors.Is` and `errors.As`.
- The stores are the shared store, each purged organisation's current
  store, every database recorded in `tenant_databases`, and every other
  static profile on the shared store's engine that holds one of the
  module's tables (a SQLite profile only when its file exists). That
  includes the landlord's default profile when it is not the shared store:
  with `TENANT_SHARED_CONNECTION` set to another profile, the default is an
  accepted move destination, so it can hold tables organisations left
  behind. One that cannot be opened is reported
  as uninspected and keeps the purge incomplete unless the caller names it
  in `StorePurge.AcceptUninspected`. Every uninspected name requires its
  own acknowledgement; an empty list acknowledges nothing. A store that
  opened and then failed is reported in `PurgedStore.Failed` and cannot be
  acknowledged. The engine is read from the profile's `diagnostic_driver`.
- Afterwards each unprotected store is purged under its migration lock, in
  one sequence on every engine (ADR-23 R61.7.1): the module's tables are
  checked for rows in a transaction that is then rolled back; when none
  holds a row of any organisation, the module's signatures are forgotten
  through core's `database.ForgetScoped` with no tenancy transaction open
  (tenancy never writes `core_scoped_migrations`, R61.3); then a new
  transaction checks again (locking the tables on PostgreSQL) and drops
  them together with their data-only copy records. Rows found at either
  check keep the tables and are reported (a shared table goes only after
  its last organisation); rows that appeared after the forget leave the
  signatures forgotten, and a later purge drops the tables.

### Tenant permission catalogues

Every module contributes its catalogue from its provider's `Register` with
`security.Declarations.Add(module.For(app, owner), declarations...)`.
The tenant catalogue includes declarations whose `Available` is
`security.TenantOnly` (the default) or `security.Everywhere`; it excludes
`security.InstallationOnly`. Names have three segments and belong to the
registering module. Tenancy syncs a tenant's catalogue with core's
`authz.SyncCatalogues` in the tenant's scope and store, under its operation
lock (ADR-23 R42). It is a no-op without a bound `security.catalogue`:

- when a tenant is created, by every path (`/admin/tenants`,
  `POST /api/admin/tenants`, `tenant:create`, all through
  `Administration.Create`), after its store is migrated and before its owner
  is invited, under the new tenant's exclusive lock;
- after an owner is invited from the People tab.

Syncing never removes a permission or a grant. The tenant's owner holds every
permission of the tenant's catalogue, synced before or after the invitation
(owner standing, ADR-23 R43), so a new tenant's owner sees every installed
module at once. Licensing stays separate: a module disabled for the tenant (or
the installation) keeps its synced permissions, but its abilities deny, so it
stays hidden.

For existing tenants (upgrades, newly added modules) use `tenant:permissions`.
It is idempotent and grants nothing. `tenant:migrate --all` runs it at the
end. Accounts other than the owner hold only what they are granted.

### Tenant owner

Tenants need no seeding: the first account is the tenant owner, invited
through `security.accounts` (ADR-23 R43, R62). Nobody but the owner ever
sees or chooses the owner's password: operators work with one-time links.

- A tenant is created with its web address (required) and, optionally, the
  owner to invite (name and email, `tenancy.owners.manage`): one
  `Administration.Create` call saves the tenant and its primary domain in one
  transaction, then, under the new tenant's exclusive lock, syncs its
  catalogue and calls `Accounts.Invite(ctx, security.Invitation{Name, Email,
  Owner: true})` in the tenant's scope and store. The tenant stays whatever
  the invitation answers; the answer is reported (`mailed`, `link`,
  `not_sent` with the error code, or `none`).
- The invitation link is shown once to the creator (web: on the next page,
  with a copy button; API: `owner_invitation.link` for a person, never for an
  API credential; `tenant:create`: printed when not emailed) and emailed when
  mail is delivered. It is never stored, logged, audited or flashed other
  than through `corehttp.FlashSecret`.
- The People tab (`tenancy.owners.manage` and `tenancy.tenants.view`) lists
  pending owner invitations and reset links (name, email, expiry; never the
  link). **New link** shows a fresh link once and stops every earlier one,
  **Withdraw** deletes the invited account, **Send reset link** issues a
  password reset link to an active owner (any other address is refused) and
  **Cancel reset link** withdraws it. Not offered for archived or
  platform-site tenants, nor while `security.accounts` is unbound.
- Operator actions are audited in the installation audit without any secret:
  `tenancy.owner.invited`, `tenancy.owner.link_issued`,
  `tenancy.owner.link_revoked`, `tenancy.owner.reset_link_issued` (subject the
  tenant, metadata `account`, `purpose`, `mailed`).
- No landlord identity or sample user is copied into the tenant. Later tenant
  users and roles are managed through the provider's administration on the tenant
  host.

### Tenant profile and logo

A tenant's optional profile (logo, main contact, motto, phone, email, website
and postal address) lives in the landlord `tenant_profiles` table. It is
optional at onboarding and editable later on the record page's Profile tab.

- Tenant accounts with explicit `tenancy.profile.view` and
  `tenancy.profile.update` grants manage their own details at
  `/settings/profile`. The tenant comes only from the resolved host. The
  settings index links this page only when the authorised launcher catalogue
  includes it. Existing installations must install the catalogue and grant
  these abilities explicitly.
- Profile update permission allows logo uploads; name corrections are made by
  a platform operator.
- Logos are PNG, JPEG or WebP up to 2 MB (`domain.MaxLogoBytes`), detected
  from their bytes. SVG is refused.
- Logos are stored with generated names under `tenant-logos/` on the Storage
  disk `tenancy.logo_disk` (`TENANT_LOGO_DISK`, default `local`, which is
  private `storage/app/tenant-logos`). With several instances, use a shared or
  object-store disk.
- Operators who can view the tenant get the logo from
  `/admin/tenants/{id}/logo`.
- A tenant host's own sign-in, status and verification pages load it from
  `/tenant-logo?v=<profile version>` (`domain.HostLogoPath`,
  `Profile.HostLogoURL`). Only the current versioned URL is cached, for one
  day; any other request is `no-cache`.

### Tiers

`/admin/tiers` lists the tier catalogue; `?new=1` and `?edit=<code>` open its
drawer. Tiers add no pricing, billing or quotas. The tier record links to the
Licensing page for that code (modules, features, quotas); there is one grant
system.

The UI asks for a name and a description. The generated code combines the
name with a fresh random identity, stays within 63 characters and never
changes on rename. Creating the same name after a deletion gets a new
identity, so old Licensing grants are not revived. Explicit codes used by
seeders and integrations keep working as before.

### Platform-site tenant

`tenants.purpose` (migration `20261118000000_add_tenant_purpose`, idempotent,
partial unique index `tenants_one_per_purpose`) is empty for ordinary tenants and
`platform_site` for the one reserved tenant that holds the landlord hosts'
public site.

- `usecases.PlatformSite` implements `core/contracts.PlatformSiteTenants`
  (binding `tenancy.platform_site`, bound by `TenancyOperationsProvider`).
- It creates the tenant once through `Administration.Create` (slug
  `platform-site`, or a numbered one if taken), so it is migrated and gets
  the permission catalogues, and reports its ID.
- Under the tenant operation lock, archiving, suspending and a suspended or
  expired licence are refused with `domain.ErrPlatformSite` (409,
  `tenancy.platform_site_protected`).
- It needs no domain (the setup check is skipped), is badged "Platform site"
  in the directory and on its record (no lifecycle tab or archive action) and
  is left out of the Home tenant totals.
- Storage moves stay available. The purpose never changes. Jobs
  (`tenancy.Tenants.After`) still include it.

### Workspace tenant switcher

`workspace/tenants.go` implements the core `WorkspaceTenants` port.

- A tenant account sees only its current tenant and cannot select another
  tenant's identity, so it gets no switcher.
- Central operator selections check explicit landlord association through
  `Resolve.Enter` but never activate a tenant authentication scope.
- The switcher appears only for more than one server-authorised destination.
  Visiting another tenant requires signing in there.

### Landlord pages

Open `/admin/tenants` on a landlord host with the explicit
`tenancy.tenants.view` permission. Tenancy registers the **Tenants** workspace
(key `tenancy`) with two sections: Tenants (`tenancy.tenants.view`) and Tiers
(`tenancy.tiers.view`). Tenant hosts never grant platform abilities, so the
app does not appear there. Pages render in the core workspace shell, with the
platform realm of `WorkspaceLayout` and without a repeated realm badge.

- **Directory** (`tenancy/landlord/Tenants`): core data view with search,
  status and tier filters, page sizes, columns, density, lazy scrolling,
  numbered pagination and row menus. Row actions keep confirmation and server
  authorisation. There is no bulk or sorting endpoint. Storage profiles and
  transfer bookkeeping are never in its row props.
- **Create and edit** open a drawer over the directory
  (`/admin/tenants/create`, `/admin/tenants/{id}/edit`). The identifier is
  derived from the name (`domain.SlugFromName`, accents folded) while it is
  blank, in the browser and on the server, and stays editable.
- **Storage choice at creation:** the shared connection (recommended) or an
  isolated database on the same engine (detected with
  `storage.Manager.Engine`; unreachable profiles are left out). Server
  selection appears only for isolated storage when several servers exist. An
  isolated choice creates the tenant on shared storage and then runs the
  normal journaled move. If the move does not finish, the tenant stays on
  shared storage and a warning explains how to resume.
- **Record** (`tenancy/landlord/Tenant`): a header card (status, licence
  window, database, domain and operator counts, "Open tenant site"), one tab
  per section (`?tab=overview|profile|domains|people|database|lifecycle`) and
  a go-live checklist computed from real state: active status, a valid
  licence today, an available tier and an assigned domain. Every action
  returns to its tab. Only the selected, authorised tab receives database
  metadata.
- **Lifecycle:** archiving keeps the data. Restore first migrates the
  tenant's store (`migrate:scoped` walks `Stores.After`, archived tenants
  included, ADR-23 R61.5), then leaves the tenant suspended until someone
  activates it.
- **Tiers** (`tenancy/landlord/Tiers`): search, column controls, confirmed
  deletion and optional server selection.
- Profile and logo forms use `usePageForm`. Logo uploads are multipart with
  PNG/JPEG/WebP and 2 MB checks in the browser; the server stays
  authoritative. Previews use cancellable `FileReader` data URLs, never blob
  URLs, and an invalid selection clears a stale preview.

- **No document loads:** row-menu links, callout and alert links, toolbar
  links, the name link and toolbar searches and filters are Inertia visits
  (the shared core components); downloads, new windows and other origins
  stay plain links.
  `tests/e2e/no-reload.spec.ts` fails on any document load in the profile,
  directory, record and tier flows.

Pages use typed `http/props` props. There are no Go page templates, module
view loader or router rebuild.

### Help articles

The provider contributes the content items `tenancy.create_tenant`,
`tenancy.domain`, `tenancy.tier`, `tenancy.owner` and `tenancy.branding` through
`ui.Help`. English and French articles live in `providers/help_articles`.

Each item follows its destination page's current permission:

| Item | Destination | Permission |
| --- | --- | --- |
| `tenancy.create_tenant` | `tenancy.tenants.create` | `tenancy.tenants.create` |
| `tenancy.domain`, `tenancy.owner` | `tenancy.tenants.index` | `tenancy.tenants.view` |
| `tenancy.tier` | `tenancy.tiers.index` | `tenancy.tiers.view` |
| `tenancy.branding` | `tenancy.profile.show` | `tenancy.profile.view` |

The branding article keeps its `/settings/profile` destination and the
current tenant's profile permission. Core checks the destination's
`pipeline.RouteRule` for the current request, including the application's Gate
hooks and current grants.

The coordinated step-5 release removes Help completion tasks and guided
steps. The managed-space page keeps its separate business readiness checklist.

## Operations

Moving tenant storage, operation locks, database connection sizing and
connection caching.

### Transfers

A transfer:

1. takes the tenant's exclusive operation lock and waits for running tenant
   callbacks to finish;
2. migrates the destination;
3. copies registered rows in transactions and verifies the copied values;
4. only then updates the tenant's active connection in the landlord;
5. removes that tenant's old rows.

Other tenants' rows are never part of the copy or the cleanup.

The browser, `POST /api/admin/tenants/{id}/transfer` and `tenant:transfer`
share this flow. `new` (or `new:<server>`) moves to a new isolated database;
a connection name moves to the shared connection or a configured profile, or
resumes the tenant's own recorded move.

This is a maintenance operation, not zero-downtime replication. During a
move, new tenant work waits for the lock or gets an unavailable response.
Move large stores in an announced maintenance window.

- **Page moves** run as a background job when a Jobs module is installed and
  `TENANT_BACKGROUND_TRANSFERS` is on (the default). The job rechecks
  `tenancy.databases.transfer` and survives restarts.
- **Inline moves** (no Jobs module, and the JSON API) have a ten-minute
  limit. Use the CLI for moves that need longer.
- **`tenant:transfer`** drains on SIGINT/SIGTERM: the move keeps running for
  up to Goravel's 30-second shutdown window and is cancelled only then.

**Retries.** If a move is interrupted before cutover, the source stays active
and the tenant stays marked as moving. Run the same command with the same
tenant and destination to resume. If copy and cutover finished but cleanup
failed, run it again to finish cleaning the old store. A different
destination is rejected while a move is pending.

Do not:

- change connection fields, clear retry markers or delete claims by hand;
- write directly to a moving tenant's tables;
- repoint or remove a connection profile used by an active tenant, a pending
  move or a cleanup marker (move the tenant first).

Keep backups: a transfer is not a backup or restore system. All tenant writes
must take part in the module's operation locks. Pause external SQL writers
and standalone PostgreSQL sequence or ID allocation during moves; application
row locks cannot fence those clients.

### Locks

**SQLite** coordinates processes with OS file locks in `TENANT_LOCK_DIRECTORY`
(default `storage/framework/tenancy`). Every process that serves the same
landlord database must use the same directory, on a shared host or mount with
reliable `flock`. Do not remove active lock files. Separate container-local
directories do not coordinate several instances. Use PostgreSQL for separate
application hosts.

**PostgreSQL** uses shared and exclusive advisory locks and keeps one
dedicated session for each running tenant callback or transfer.

- A separate advisory pool is cloned from the native landlord pgx
  configuration. Held locks do not use the landlord query pool (see
  [Connection budget](#connection-budget-perf-f1)).
- The web budget is `TENANT_LOCK_CONNECTIONS` (default 20) per process,
  admitted in FIFO order. The pool keeps as many idle sessions as its budget,
  so overlapping holders reuse sessions; idle sessions close after five
  minutes and live at most 30 minutes.
- An outermost holder that waits longer than `TENANT_LOCK_WAIT` seconds
  (`tenancy.lock_wait_seconds`, default 10) for a session fails with `domain.ErrLockCapacity` (503 on
  tenant hosts).
- `Locks.Acquire` returns a context that carries the holder's session. Nested
  tenant, migration or restore locks taken with that context reuse the session
  without asking for capacity, so a full budget cannot deadlock them. Always
  pass that context to work done under the lock; a nested acquisition without
  it counts as a new holder.
- Size PostgreSQL `max_connections` above processes × budget plus the query
  pools.

**Waits and fairness.**

- Background work (job workers, the scheduler, the outbox relay, console
  commands: anything that is not a web request) has its own budget,
  `TENANT_LOCK_BACKGROUND_CONNECTIONS` (default 5), so it cannot drain the web
  budget. The advisory pool opens up to both.
- A tenant host whose tenant is already marked as moving answers 503 with
  `Retry-After` before taking any lock.
- An outermost shared acquisition that finds its tenant held exclusively
  waits without a session or budget slot (back-off from 20 to 160 ms). A web
  request gives up after `TENANT_LOCK_SHARED_WAIT` seconds
  (`tenancy.lock_shared_wait_seconds`, default 3) with
  `domain.ErrBusy` (503, `Retry-After`). Background work waits until its
  context ends.
- **Writer intent.** An outermost exclusive acquisition that finds its key in
  use first takes the key's intent lock (a second advisory key, or an
  `.intent` file for SQLite), then waits for the key. New outermost readers
  check the intent in the same statement as the key
  (`pg_try_advisory_xact_lock_shared`, released when the statement ends), so
  they queue behind a waiting writer and steady traffic cannot starve a
  transfer. The cost: while a writer waits for a long reader (an export), new
  web requests for that tenant answer 503 after the shared wait.
- Nested acquisitions skip the intent (they may hold what a writer waits
  for); outermost ones hold nothing, so the intent adds no wait cycle. Writers
  poll every 20 ms and wait until their context ends.
- There is no shared-lock fast path (one session per tenant shared by
  unrelated requests): it would join unrelated requests' nested locks and
  failures on one session.

Losing a database session releases its advisory locks. This is not a
distributed lease or a database failover coordinator.

<a id="connection-budget-perf-f1"></a>
### Connection budget

Every pool below is per process. A web server, a jobs worker and each
`tenant:migrate`, `tenant:transfer` or load-test command open their own.

| Pool | Used for | Settings (config key) | Defaults |
| --- | --- | --- | --- |
| Landlord/shared | landlord data, sessions, shared-store tenants | `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_IDLE_TIME`, `DB_CONN_MAX_LIFETIME` (`database.pool.*`) | 20 open, 5 idle, 3600 s, 1800 s |
| Isolated tenant | one pool per isolated tenant database or static isolated profile | `TENANT_DB_MAX_OPEN_CONNS`, `TENANT_DB_MAX_IDLE_CONNS`, `TENANT_DB_CONN_MAX_IDLE_TIME` (`tenancy.pool.*`); lifetime from `DB_CONN_MAX_LIFETIME` | 4 open, 1 idle, 300 s |
| Advisory locks | PostgreSQL tenant operation locks | `TENANT_LOCK_CONNECTIONS` (`tenancy.lock_connections`) for web requests + `TENANT_LOCK_BACKGROUND_CONNECTIONS` (`tenancy.lock_background_connections`) for background work | 20 + 5 open, as many idle, 5 min idle, 30 min lifetime |
| Placement-server admin, backup verification | `tsrv_*` and `backup_verify_*` connections | same as isolated tenant | 4 open, 1 idle, 300 s |

**How it works.** Goravel applies `database.pool` to every connection it
builds and caches it by name for the life of the process. The storage manager
narrows every connection it resolves, except the shared connection and
`database.default`, to `tenancy.pool` once, before first use.

- `database/sql`'s idle cleaner releases idle connections, so an unused
  isolated tenant drops to zero sessions after five minutes.
- Pools are never closed, because Goravel would hand the closed pool out
  again.
- A value that does not parse, or is below its minimum (1 open, 0 idle,
  1 second), falls back to the default, for `DB_*` and `TENANT_DB_*` alike.
  A typo never means "unlimited" or "no idle connections".
- A static isolated profile on in-memory SQLite would lose its data when its
  last idle connection closes. Use file databases.

**Sizing.** Per process, PostgreSQL sees at most:

```text
S × DB_MAX_OPEN_CONNS + TENANT_LOCK_CONNECTIONS + TENANT_LOCK_BACKGROUND_CONNECTIONS
  + (isolated tenants + open tsrv_*/backup_verify_* pools) × TENANT_DB_MAX_OPEN_CONNS
```

S is the number of distinct Goravel-sized connections: 1 when
`TENANT_SHARED_CONNECTION` is unset or equals `DB_CONNECTION`, 2 when it names
another connection (the default and the shared pool each get
`DB_MAX_OPEN_CONNS`). `tsrv_*` and `backup_verify_*` pools open only during
provisioning, transfers and backup checks, and drain after five idle minutes;
count them while those run.

In practice every tenant data path runs under a lock session, so only about
`TENANT_LOCK_CONNECTIONS` tenant operations run at once, plus one idle
connection per isolated tenant used in the last five minutes. Keep:

```text
max_connections ≥ processes × (S × DB_MAX_OPEN_CONNS + TENANT_LOCK_CONNECTIONS
                 + TENANT_LOCK_BACKGROUND_CONNECTIONS
                 + min(N × TENANT_DB_MAX_OPEN_CONNS,
                       TENANT_LOCK_CONNECTIONS × k + N × TENANT_DB_MAX_IDLE_CONNS))
                 + superuser_reserved_connections (3) + operator headroom (~10)
```

N is the number of isolated tenants. k is the number of query connections one
lock holder uses at once: about 1 for ordinary requests, and up to
`SEARCH_CONCURRENCY` (default 2, owned by the Search module) for a global
search, which runs at most that many providers at once, inline ones included.

- With the defaults, one search leaves half of an isolated tenant's
  4-connection pool for its other requests.
- Overlapping searches can still fill the pool: other requests wait for a
  connection (no deadlock), and a result group may come back unavailable.
- The limit counts providers, not connections. A provider that times out
  frees its slot at the deadline while its cancelled query is still being
  torn down, and providers that start together time out together, so briefly
  up to `SEARCH_CONCURRENCY` extra connections can be in use (more if a
  provider ignores its context).
- Keep `SEARCH_CONCURRENCY` below `TENANT_DB_MAX_OPEN_CONNS`. If you raise it,
  raise the pool too. Size with k ≈ `SEARCH_CONCURRENCY`, or
  k ≈ 2 × `SEARCH_CONCURRENCY` for the worst case on a slow database.

**Worked example:** one process, 30 isolated tenants on the main server.

- With the old limits the ceiling was 100 + 50 + 30 × 100 = 3,150; a load
  test held 74 connections at 10 users and 96 at 50, exhausting
  `max_connections = 100`.
- Now the ceiling is 20 + 20 + 30 × 4 = 160. The practical peak is about
  20 (landlord) + 20 (locks) + 50 (20 busy + 30 idle isolated) = 90.
- One process therefore needs about 103 with reserve and headroom: raise
  `max_connections` to about 120, or set `TENANT_DB_MAX_IDLE_CONNS=0` (saves
  up to 30, at the cost of reconnect latency).
- Web plus worker needs about 2 × 90 + 13 = 193: raise `max_connections`, put
  the query pools behind PgBouncer, or give the worker smaller values (for
  example `DB_MAX_OPEN_CONNS=10`, `TENANT_LOCK_CONNECTIONS=10`).
- Up to 12 isolated tenants keep even the ceiling under 100 for one process
  (20 + 20 + 48 = 88).
- After five quiet minutes: isolated 0, locks 0, landlord at most 5.

Isolated tenants on a `TENANT_DATABASE_SERVERS` server count against that
server's `max_connections`, not the main server's.

**Old limits.** Existing installations work without changes but queue
earlier. These values restore the previous limits:

```dotenv
DB_MAX_OPEN_CONNS=100
DB_MAX_IDLE_CONNS=10
TENANT_LOCK_CONNECTIONS=50
TENANT_DB_MAX_OPEN_CONNS=100
TENANT_DB_MAX_IDLE_CONNS=10
TENANT_DB_CONN_MAX_IDLE_TIME=3600
SEARCH_CONCURRENCY=4   # previous search parallelism
```

### PgBouncer

- Advisory locks are session-scoped, and the lock pool clones the landlord
  pgx configuration, so it follows `DB_HOST`. `DB_HOST` must be direct
  PostgreSQL or a PgBouncer pool in **session** mode. A transaction-mode pool
  there silently breaks tenant locks.
- There is no separate lock host, so the landlord/default connection
  (`DB_HOST`), and with it shared-store tenants and sessions, must stay on
  direct PostgreSQL or session mode. A separate lock host setting does not
  exist yet.
- **Transaction** mode suits only isolated tenant databases on a
  `TENANT_DATABASE_SERVERS` placement server reached through its own host.
  pgx needs PgBouncer 1.21 or later with `max_prepared_statements > 0`.
  Transaction mode loses session state such as `search_path` or a
  connection's schema option.
- Size PgBouncer's `default_pool_size` (per database and user) against
  PostgreSQL `max_connections`, not against the application pools.
- Every application PostgreSQL connection sends
  `idle_in_transaction_session_timeout` (and `client_connection_check_interval`
  when `DB_PG_CLIENT_CHECK_INTERVAL` is set) as a startup parameter. PgBouncer
  refuses unknown startup parameters in every pool mode. Behind PgBouncer,
  either set `DB_PG_IDLE_IN_TRANSACTION_TIMEOUT=0` and leave the check
  interval unset, or list them in `ignore_startup_parameters`; then set the
  timeout with `ALTER ROLE ... SET idle_in_transaction_session_timeout`. The
  setting is process-wide: one PgBouncer placement server means 0 for every
  connection. `connect_timeout` is client-side and needs nothing.

### Connection resolution

- **Built connections** are kept per process in a copy-on-write map. A cached
  lookup takes no lock and reads no configuration.
- **First use of a name** is built outside the storage manager's lock, with a
  single flight per name. Concurrent callers of the same name share one build,
  including the landlord lookup that registers an isolated database's profile;
  different names build in parallel. The build sizes the pool once and reads
  profiles only through `core/database` helpers. A caller waiting for someone
  else's build stops when its own request ends; the build carries on and is
  published for later callers. A build that fails or panics is not cached,
  and a name forgotten during its build (a dropped database) is not
  published.
- **Landlord lookup by connection name** runs once per build with its own 5 s
  deadline, never a request's context. A name with no recorded database is
  remembered as unknown for `tenancy.resolver.miss_ttl` seconds
  (`TENANT_RESOLVER_MISS_TTL`, default 5, at most 1024 names). A landlord error is never remembered and answers 503.
- **Unknown tenant hosts** are remembered by `Tenants.EnterHost` for
  `tenancy.resolver.host_miss_ttl` seconds (`TENANT_HOST_MISS_TTL`, default 5,
  at most 4096 hosts), so a repeated
  unknown host costs no query. Only "not found" is remembered: never a
  landlord error (503) or a found tenant. `Tenants.Enter` always reads the
  tenant again under its lock.
- **Invalidation.** `Manage.AddDomain` and `Administration.Create` drop the
  host (whatever the outcome);
  registering a database profile, and `forget`, drop the name. A lookup that
  started before such a drop never stores its miss (generation counter).
  Removing a domain or changing a tenant needs nothing, because only misses
  are remembered. Another process's change (`tenant:create`, another web node)
  is seen after at most the TTL, and only for a name asked for just before.
  `0` turns either cache off.
- A full cache sweeps expired entries at most once per second and otherwise
  does not store the new miss, so a flood of random hosts never scans the
  cache on every request.
- Within one request or job attempt, core's `database.Scoped(ctx)` locates
  the tenant's store once (core request memo `core.scoped_db`); selecting
  another store (`contracts.WithStore`) gives the operation a fresh memo.

## Routes

Web routes are registered by `routes/web.go::Web()` and API routes by
`routes/api.go::Api()`. The descriptor hands both to the provider, and
core/module installs them once from `WithRouting`. Add `routes/grpc.go::Grpc()`
only for real gRPC services; Tenancy has none. Core's `core.tenant` stage
resolves and enters the tenant before session, CSRF and identity checks.
There are no `/tenant` or
`/tenants` browser aliases: domains select the tenant, and route IDs only
identify tenants inside authorised landlord management.

### Landlord pages and forms

| Method | Path | Name | Permission |
| --- | --- | --- | --- |
| GET | `/admin/tenants` | `tenancy.tenants.index` | `tenancy.tenants.view` |
| GET | `/admin/tenants/create` | `tenancy.tenants.create` | `tenancy.tenants.create` |
| POST | `/admin/tenants` | `tenancy.tenants.store` | `tenancy.tenants.create` |
| GET | `/admin/tenants/{id}` | `tenancy.tenants.show` | `tenancy.tenants.view` |
| GET | `/admin/tenants/{id}/edit` | `tenancy.tenants.edit` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}` | `tenancy.tenants.update` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}/owner/invitation` | `tenancy.tenants.owner_invitation` | `tenancy.owners.manage` + `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/owner/invitation/renew` | `tenancy.tenants.owner_invitation_renew` | `tenancy.owners.manage` + `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/owner/invitation/withdraw` | `tenancy.tenants.owner_invitation_withdraw` | `tenancy.owners.manage` + `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/owner/reset` | `tenancy.tenants.owner_reset` | `tenancy.owners.manage` + `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/owner/reset/cancel` | `tenancy.tenants.owner_reset_cancel` | `tenancy.owners.manage` + `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/profile` | `tenancy.tenants.profile` | `tenancy.tenants.update` |
| GET | `/admin/tenants/{id}/logo` | `tenancy.logos.show` | `tenancy.tenants.view` |
| POST | `/admin/tenants/{id}/logo` | `tenancy.logos.store` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}/logo/remove` | `tenancy.logos.delete` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}/archive` | `tenancy.tenants.archive` | `tenancy.tenants.delete` |
| POST | `/admin/tenants/{id}/restore` | `tenancy.tenants.restore` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}/status` | `tenancy.tenants.status` | `tenancy.tenants.update` |
| POST | `/admin/tenants/{id}/domains` | `tenancy.domains.store` | `tenancy.domains.create` |
| POST | `/admin/tenants/{id}/domains/remove` | `tenancy.domains.delete` | `tenancy.domains.delete` |
| POST | `/admin/tenants/{id}/domains/primary` | `tenancy.domains.primary` | `tenancy.domains.create` |
| POST | `/admin/tenants/{id}/migrate` | `tenancy.tenants.migrate` | `tenancy.databases.migrate` |
| POST | `/admin/tenants/{id}/transfer` | `tenancy.tenants.transfer` | `tenancy.databases.transfer` |
| GET | `/admin/tiers` | `tenancy.tiers.index` | `tenancy.tiers.view` |
| POST | `/admin/tiers` | `tenancy.tiers.store` | `tenancy.tiers.create` |
| POST | `/admin/tiers/{code}` | `tenancy.tiers.update` | `tenancy.tiers.update` |
| POST | `/admin/tiers/{code}/delete` | `tenancy.tiers.delete` | `tenancy.tiers.delete` |

### Tenant host pages

| Method | Path | Name | Permission |
| --- | --- | --- | --- |
| GET | `/tenant-logo` | `tenancy.host_logo` | none (public logo of the request host) |
| GET | `/settings/profile` | `tenancy.profile.show` | `tenancy.profile.view` |
| POST | `/settings/profile` | `tenancy.profile.update` | `tenancy.profile.update` |
| POST | `/settings/logo` | `tenancy.profile.logo` | `tenancy.profile.update` |
| POST | `/settings/logo/remove` | `tenancy.profile.remove_logo` | `tenancy.profile.update` |

Logo uploads (`POST /admin/tenants/*/logo`, `POST /settings/logo`) accept a
request body of up to 3 MB.

### JSON API

Platform endpoints use a landlord session; `/api/workspace` uses the resolved
tenant session. State-changing requests need the session cookie and its CSRF
token (`X-CSRF-TOKEN` header). Request bodies must be one JSON object with no
unknown fields.

| Method | Path | Body | Permission |
| --- | --- | --- | --- |
| GET | `/api/admin/tenants` | | `tenancy.tenants.view` |
| POST | `/api/admin/tenants` | `{"name","slug","host","owner_name"?,"owner_email"?,"operator_id"?}`; `201` with `owner_invitation` when an owner is named | `tenancy.tenants.create`; owner fields `tenancy.owners.manage`; another `operator_id` `tenancy.members.create` |
| GET | `/api/admin/tenants/{id}` | | `tenancy.tenants.view` |
| POST | `/api/admin/tenants/{id}/domains` | `{"host"}` | `tenancy.domains.create` |
| POST | `/api/admin/tenants/{id}/members` | `{"user_id"}` | `tenancy.members.create` |
| PATCH | `/api/admin/tenants/{id}/status` | `{"status"}`: `active` or `suspended` | `tenancy.tenants.update` |
| POST | `/api/admin/tenants/{id}/migrate` | | `tenancy.databases.migrate` |
| POST | `/api/admin/tenants/{id}/transfer` | `{"connection"}` | `tenancy.databases.transfer` |
| GET | `/api/admin/tenants/assigned` | | signed-in operator's tenants |
| POST | `/api/admin/tenants/selection` | `{"tenant_id"}` | an active association, on a landlord host |
| GET | `/api/workspace` | | tenant login required |

- The list and the detail include each tenant's `primary_domain` and
  `domains` (`host`, `primary`).
- `owner_id` is a central platform operator, not a tenant account. Omitting it
  uses the signed-in operator. Naming another operator also needs
  `tenancy.members.create`.
- `connection` is `new`, `new:<server>`, the shared connection name, a
  configured profile, or the tenant's recorded move.

The examples need a signed-in landlord session. Sign in on a landlord host in
a browser, then copy the session cookie (named by `SESSION_COOKIE`, by default
the snake-cased app name plus `_session`, with a `__Host-` prefix when `SESSION_SECURE` is on) and
the current page's `csrf_token` Inertia prop, which the browser sends as
`X-CSRF-TOKEN`. `APP_URL` here is the landlord origin, `http://localhost:3000`
with the `.env.example` defaults.

```bash
APP_URL=http://localhost:3000
COOKIE='<cookie name>=<cookie value>'   # from the browser after sign-in
CSRF='<csrf_token>'                     # the page's csrf_token prop

# List tenants.
curl "$APP_URL/api/admin/tenants" -H "Cookie: $COOKIE" -H 'Accept: application/json'

# Create a tenant (201), then give it a domain (204).
curl -X POST "$APP_URL/api/admin/tenants" \
  -H "Cookie: $COOKIE" -H "X-CSRF-TOKEN: $CSRF" -H 'Content-Type: application/json' \
  -d '{"name":"Acme","slug":"acme"}'
curl -X POST "$APP_URL/api/admin/tenants/1/domains" \
  -H "Cookie: $COOKIE" -H "X-CSRF-TOKEN: $CSRF" -H 'Content-Type: application/json' \
  -d '{"host":"acme.localhost"}'

# Move tenant 1 to a new isolated database on the "premium" server.
curl -X POST "$APP_URL/api/admin/tenants/1/transfer" \
  -H "Cookie: $COOKIE" -H "X-CSRF-TOKEN: $CSRF" -H 'Content-Type: application/json' \
  -d '{"connection":"new:premium"}'
```

Tenant settings (`/api/settings`) belong to the
[Settings module](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/platform/settings/README.md).

## Permissions

Landlord permissions are declared in `permissions.go`. Core's
`modules:apply` materializes them under owner `tenancy` after migration, before
role seeding. The installed identity provider owns permission storage and
account grants. Defender seeds the administrator with explicit grants only
when role seeding is requested. An ordinary package upgrade adds catalogue
rows without granting them.

| Name | Meaning |
| --- | --- |
| `tenancy.tenants.view` | View and manage the tenant directory |
| `tenancy.tenants.create` | Create tenants |
| `tenancy.tenants.update` | Suspend or reactivate tenants, edit them, invite the owner, edit the profile and logo, restore |
| `tenancy.tenants.delete` | Archive tenants |
| `tenancy.domains.create` | Assign domains and choose the primary domain |
| `tenancy.domains.delete` | Remove domains |
| `tenancy.members.create` | Associate central operators with tenants |
| `tenancy.databases.migrate` | Apply registered tenant migrations |
| `tenancy.databases.transfer` | Move tenants between storage connections |
| `tenancy.tiers.view` | View tiers |
| `tenancy.tiers.create` | Create tiers |
| `tenancy.tiers.update` | Update tiers |
| `tenancy.tiers.delete` | Delete unused tiers |

Tenant permissions, contributed to `security.Declarations` with the default
`security.TenantOnly` availability and installed in each tenant:

| Name | Meaning |
| --- | --- |
| `tenancy.profile.view` | View the current tenant's profile |
| `tenancy.profile.update` | Update the current tenant's profile and logo |

Permission names describe resources; the `tenant:*` commands act on tenant
storage.

## Commands

| Signature | Effect |
| --- | --- |
| `tenant:create --name --slug --domain [--owner-email]` | Create a tenant on shared storage with its first (primary) domain |
| `tenant:migrate --tenant ID \| --all \| --landlord` | Migrate one tenant, shared storage and every tenant, or the landlord only (choose exactly one) |
| `tenant:permissions --tenant ID \| --all` | Sync every installed module's permissions into one or every tenant's catalogue |
| `tenant:transfer --tenant ID --connection NAME` | Move or resume a tenant's storage (`new`, `new:<server>` or a connection name) |
| `tenant:databases [--prune]` | Check isolated databases; `--prune` deletes unused ones |

```bash
go run . artisan tenant:create --name "Acme" --slug acme \
  --domain acme.localhost --owner-email owner@example.test
go run . artisan tenant:migrate --all        # shared storage and every tenant, then install catalogues
go run . artisan tenant:migrate --tenant 1
go run . artisan tenant:migrate --landlord   # same as artisan migrate
go run . artisan tenant:permissions --tenant 1
go run . artisan tenant:permissions --all
go run . artisan tenant:transfer --tenant 1 --connection new         # new isolated database
go run . artisan tenant:transfer --tenant 1 --connection new:premium # on a placement server
go run . artisan tenant:transfer --tenant 1 --connection sqlite      # back to the shared connection
go run . artisan tenant:databases            # non-zero exit if a tenant cannot open
go run . artisan tenant:databases --prune
```

`tenant:create` runs the same `Administration.Create` and `Manage.AddDomain`
use cases as `/admin/tenants`, on shared storage, as System (ADR-23 R59.8.2).
With `--owner-email`, the active installation account with that email
(`security.Accounts.ByEmail` in installation scope) becomes its operator; the
option needs a bound `security.accounts` and otherwise exits non-zero with
`tenancy.accounts.unbound`, creating nothing. Without it, the tenant has no
operator member. `starter:init` uses it
for the optional first tenant. If the domain already belongs to a tenant, it
reports that tenant, syncs its permission catalogue and changes nothing else,
so it is safe to re-run. In single-organisation mode it also invites the
organisation's owner (`tenancy.install_owner_name`, the same email) through
`security.accounts`; a rerun finds the account (`errs.Conflict`) and changes
nothing, and a provider that cannot invite leaves a warning.

### Retained-table database inspection

The database stage of `module:doctor` uses the core `RetainedTableInspector`
port and Tenancy's dedicated diagnostic composition. It checks the landlord,
the configured shared store, and every tenant's current, pending and cleanup
placements, including archived tenants. Missing or inaccessible stores are
reported as unavailable; a failed query is never evidence that a table is
absent. These observations do not hold tenant operation locks or provide a
globally stable view of concurrent database moves.

Inspection does not change database data or schema, run migrations, seeders
or snapshots, or create missing databases and their parent directories. It
opens dedicated read-only connections and leaves normal provider boot and
runtime connection factories unused. Configured profiles identify their
metadata constructor with `diagnostic_driver: "sqlite"` or `"postgres"` and
must have exactly one writer; the standard profiles and extra placement
servers already declare this metadata.

SQLite uses `mode=ro` with ordinary WAL locking. Its shared-memory
coordination can create or update sidecars such as `<database>-shm`; the
read-only guarantee covers database data and schema while this normal engine
coordination remains enabled. The inspector reads committed WAL changes and
does not use `immutable` or `nolock` to suppress coordination. If required
database or coordination files cannot be accessed, inspection reports an
unavailable store.

PostgreSQL uses bounded dedicated connections, read-only transactions and
catalog queries scoped to the configured schema. The retained-table change
has synthetic SQLite coverage, including WAL, and PostgreSQL configuration
tests; its live PostgreSQL behavior has not yet been verified against a server.

## Configuration

Tenancy reads its own `TENANT_*` environment variables (they left core's
generated `.env.example` with step 15, ADR-23 R60.11; add the ones you need
to the application's `.env`).

| Env var | Config key | Default | Meaning |
| --- | --- | --- | --- |
| `TENANT_ORGANISATION_MODE` | `tenancy.organisation_mode` | `multi` | `multi`, or `single` for one organisation (selected by `tenant:create` and kept in `storage/framework/tenancy/default-organisation`) |
| `TENANT_DEFAULT_NAME`, `TENANT_DEFAULT_HOST`, `TENANT_DEFAULT_OWNER_EMAIL` | `tenancy.default_*` | empty | The one organisation `tenant:create` provisions in single mode |
| `TENANT_SHARED_CONNECTION` | `tenancy.shared_connection` | `database.default` | Connection for shared tenant storage |
| `TENANT_LANDLORD_DOMAINS` | `tenancy.landlord_domains` | empty | Extra landlord hosts, comma-separated |
| `APP_HOST`, `APP_URL`, `http.host` | `tenancy.landlord_domains` | | Also recognised as landlord hosts, with `localhost`, `127.0.0.1` and `::1` |
| `TENANT_DATABASE_DIRECTORY` | `tenancy.database_directory` | `storage/tenants` | Directory for isolated SQLite databases |
| `TENANT_DATABASE_SERVERS` | `tenancy.servers` | empty | Extra PostgreSQL placement servers; each uses `TENANT_SERVER_<KEY>_LABEL`, `_HOST`, `_PORT` (`5432`), `_USERNAME`, `_PASSWORD`, `_DATABASE` (`postgres`), `_SSLMODE` (`disable`) |
| `TENANT_LOCK_DIRECTORY` | `tenancy.lock_directory` | `storage/framework/tenancy` | SQLite lock files |
| `TENANT_LOCK_CONNECTIONS` | `tenancy.lock_connections` | `20` | PostgreSQL lock sessions per process for web requests |
| `TENANT_LOCK_BACKGROUND_CONNECTIONS` | `tenancy.lock_background_connections` | `5` | PostgreSQL lock sessions per process for background work |
| `TENANT_LOCK_WAIT` | `tenancy.lock_wait_seconds` | `10` | Seconds an outermost holder waits for a lock session |
| `TENANT_LOCK_SHARED_WAIT` | `tenancy.lock_shared_wait_seconds` | `3` | Seconds a web request waits for a tenant held or wanted exclusively |
| `TENANT_DB_MAX_OPEN_CONNS` | `tenancy.pool.max_open_conns` | `4` | Open connections per isolated pool |
| `TENANT_DB_MAX_IDLE_CONNS` | `tenancy.pool.max_idle_conns` | `1` | Idle connections per isolated pool |
| `TENANT_DB_CONN_MAX_IDLE_TIME` | `tenancy.pool.conn_max_idletime` | `300` | Seconds before an idle isolated connection closes |
| `TENANT_RESOLVER_MISS_TTL` | `tenancy.resolver.miss_ttl` | `5` | Seconds an unknown connection name is remembered (`0` disables) |
| `TENANT_HOST_MISS_TTL` | `tenancy.resolver.host_miss_ttl` | `5` | Seconds an unknown tenant host is remembered (`0` disables) |
| `TENANT_BACKGROUND_TRANSFERS` | `tenancy.background_transfers` | `true` | Run page-started moves as jobs when a Jobs module is installed |
| `TENANT_LOGO_DISK` | `tenancy.logo_disk` | `local` | Storage disk for tenant logos |

Pool, lock and PgBouncer details are in
[Connection budget](#connection-budget-perf-f1). The landlord connection's
pool comes from `DB_MAX_IDLE_CONNS`, `DB_MAX_OPEN_CONNS`,
`DB_CONN_MAX_IDLE_TIME` and `DB_CONN_MAX_LIFETIME`; an application with
Tenancy builds `database.pool` with Tenancy's helper (it left core with step
15):

```go
"pool": tenancyconfig.LandlordPool(func(key string, def any) any { return config.Env(key, def) }),
```

Browser tests set these values through `testing/browsertest.Configure`
(isolated directories in the run's temporary root, the fixture's connection,
multi-organisation mode, `127.0.0.1` and `localhost` as landlord hosts).

## Extending

### Add tenant data in another module

Keep the migration factory in the owning module and register its result from
the provider's `Register` through its owner registrar. Declare table names in the
module's schema-2 manifest `storage.scoped`, parents before children. For the module key
`records`, the example declares `records_items`. Migrations
run in module dependency and contribution order.

```go
import (
	"context"

	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/database"
)

// In your module's database/migrations/tenant package.
func CreateRecordTables() database.ScopedMigration {
	return database.ScopedMigration{
		Signature: "20261109000000_create_records",
		Up: func(_ context.Context, target schema.Schema) error {
			if target.HasTable("records_items") {
				return nil
			}
			return target.Create("records_items", func(table schema.Blueprint) {
				table.UnsignedBigInteger("tenant_id")
				table.UnsignedBigInteger("id")
				table.String("name", 200)
				table.Primary("tenant_id", "id")
			})
		},
	}
}
```

```go
// In the provider's Register. The owner is your own module key.
database.ScopedMigrations.Add(registrar, tenantmigrations.CreateRecordTables())
```

Rules:

- Declare each table name once in the manifest. Column and primary-key metadata
  comes from the selected live schema, not migration declarations. Missing tables,
  missing primary keys or mismatched transfer schemas stop the operation.
- Make `Up` retryable with table and column existence checks. A database
  operation can finish before cancellation stops its history row from being
  written; a retry must recognise the applied change. Adoption of a retained
  data-only table replays every scoped migration of its owning module in
  order, through core's runner (`MigrateScoped(..., reapply...)`, ADR-23
  R61.7.3); tenancy never calls an `Up` itself.
  An already-completed migration must change neither schema nor rows.
- Prefer composite primary and unique keys that include `tenant_id`. Foreign
  keys between tenant tables include `tenant_id` on both sides.
- Parent tables come before their children in the registry. Transfers insert
  in that order and clean up in reverse.
- Avoid foreign keys from isolated data to landlord tables: those may be in
  another physical database. Keep identity references and validate them
  through explicit application contracts.

### Read and write tenant data

Repositories reach tenant data only through core `database.Scoped(ctx)`
(ADR-23 R47). It asks Tenancy's `tenancy.stores` port (`Stores.Locate`) for
the store of the tenant in scope: the connection, registered at runtime for an
isolated tenant, and its prefix. Tenant entities embed `database.Owned`,
whose global scope limits every model query, update and delete to the tenant
in scope; `Create`/`Save` refuse rows stamped for another tenant
(`core.database.tenant_mismatch`).

- `Stores.Locate` answers outside `Enter` too, for every existing tenant
  (suspended and archived included); an unknown tenant is `NotFound`, a moving
  or restoring one `Unavailable`. Inside an operation that selected the
  tenant's store (`Enter`, a transfer or a restore) it answers that store.
- Never import Tenancy's concrete manager.
- Keep handles inside their operation; never cache them in singletons.
- Never build a scope from an untrusted tenant ID or connection parameter.

### Run tenant work in a job or command

Core's `core.tenant` stage already holds the tenant lock for tenant hosts.
Jobs and commands use core's `tenancy.Tenants` port (binding
`tenancy.tenants`) and keep its release function until their last tenant
query, writes included:

```go
tenants, err := facades.Resolve[tenancy.Tenants](tenancy.TenantsBinding)
if err != nil {
	return err
}
scoped, release, err := tenants.Enter(ctx, id)
if err != nil {
	return err // NotFound, Forbidden (suspended, unlicensed), Unavailable (moving)
}
defer release()
// Pass scoped to repositories; they call database.Scoped(scoped).
```

`Tenants.EnterHost(ctx, req)` maps the request host and enters its tenant
(ADR-23 R61.1): an installation host returns `ctx` unchanged, an unknown host
is `NotFound`, a malformed one `Invalid`. The host's owner is read again,
without the miss cache, under the tenant's shared lock; if it moved, the new
owner is tried once, and a second move is `Unavailable`
`tenancy.host.changing`. Removing a domain holds the tenant's exclusive lock,
so a host never leaves a tenant while a request entered through it runs.
`Tenants.After(ctx, after, limit)` pages the ids of tenants that are not
archived (the work walk); `Stores.After` pages every tenant, archived ones
included (the store walk of `migrate:scoped`). `Tenants.Single(ctx)` is `(0, false, nil)` in a multi-organisation
deployment; in a single-organisation deployment it is the organisation's id,
or `Unavailable` `tenancy.single.unavailable` until `tenant:create`
provisioned it, and then the same id for the life of the process.

### Other ports Tenancy provides

Every port Tenancy binds. Resolve them with `facades.Resolve`; never import
Tenancy's implementation. The ports of `github.com/gorazana/tenancy/contracts`
moved there from core with step 15 (ADR-23 R49); a consumer may declare its
own interface for the methods it calls.

| Port | Binding | Use |
| --- | --- | --- |
| core `tenancy.Tenants` | `tenancy.tenants` | Resolve hosts, enter a tenant from requests, jobs and commands; list tenants |
| core `tenancy.Stores` | `tenancy.stores` | Where a tenant's scoped rows live, behind `database.Scoped(ctx)` |
| core `tenancy.StorePurges` | `tenancy.purges` | Module purges of scoped rows (`module:purge`) |
| `contracts.TenantLicensing` | `tenancy.licensing` | Read tiers and licences (`Tiers`, `Licence`, `Licences`) and change a tenant's tier and licence window (`ApplyLicence`); used by a commercial module such as Billing |
| `contracts.TenantURLs` | `tenancy.urls` | Public links on the tenant's primary domain |
| `contracts.PlatformSiteTenants` | `tenancy.platform_site` | The reserved platform-site tenant |
| `contracts.TenantDirectory` | `tenancy.directory` | Tenant names, status and domains for landlord features |
| `contracts.TenantSnapshots` | `tenancy.snapshots` | Operator-only snapshot of a tenant's registered tables under the exclusive lock (Backup) |
| `contracts.TenantRestores` | `tenancy.restores` | Operator-only restore of a tenant snapshot (Backup) |
| core `contracts.WorkspaceTenants` | `workspace.tenants` | Workspace tenant switcher |

The host's tenant name in the shell top bar comes from core's `host_tenant`
prop (`Tenants.Find`). Tenant logos stay stored and served at
`/tenant-logo` until the shell release (step 20) shows them again.

## Testing

Use Go 1.26.11, Goravel `v1.18.0`, Node 22 and Core's native
`gorazana testbench` commands. Public Gorazana repositories use the normal Go
module proxy and do not require a GitHub token or `GOPRIVATE`. Package `go.mod`
files contain no local replacements.

Only when working with private forks, authenticate Git and set `GOPRIVATE` to
the private module paths (replace the example owner with your fork's owner):

```bash
gh auth setup-git --hostname github.com
export GOPRIVATE=github.com/your-private-owner/*
```

From this package directory, the standalone Go suite is:

```bash
go test -count=1 ./...
```

With sibling `core`, `tenancy` and `defender` checkouts, build the CLI and run
the Defender compatibility profile from their parent directory:

```bash
(cd core && go build -o ../gorazana ./cmd/gorazana)
./gorazana testbench init --core ./core --dir .testbench/defender
./gorazana testbench add --dir .testbench/defender ./tenancy ./defender
./gorazana testbench test --dir .testbench/defender ./tenancy
```

Run the same Tenancy gates with Core's explicit test-only alternative provider,
without checking out or installing Defender:

```bash
export APP_ENV=testing FAKEAUTH_TEST_ONLY=1
./gorazana testbench init --core ./core --dir .testbench/fakeauth
./gorazana testbench add --dir .testbench/fakeauth ./core/testing/fixtures/fakeauth ./tenancy
./gorazana testbench test --dir .testbench/fakeauth ./tenancy
```

Each profile runs Go vet, the complete standalone suite, the application feature
tests in `_testbench/`, the production frontend build and this package's Vitest
suite. Go resolves the original checkouts through app-local replacements.
The testbench refreshes frontend snapshots and feature fixtures before gates.

The alternative provider is an in-memory fixture, guarded by both testing mode
and `FAKEAUTH_TEST_ONLY=1`. It has no SQL account or permission tables and no
HTTP login endpoint. Test clients attach trusted identity claims to request
contexts. Existing administration, primary-domain, owner-assignment authorization
and background-transfer scenarios run against both provider profiles. Only the
explicit Defender cookie, password and account-schema integration assertions
require Defender. The alternative-provider identity scenario additionally checks
missing/inactive/deleted accounts and landlord-versus-tenant and cross-tenant
request isolation. The repository suite runs against real SQLite metadata with
an in-memory account directory and no authentication table.

The Calendar enrollment-marker integration runs when the consuming app also
installs Calendar. The background transfer fixture verifies HTTP enqueueing and
executes Tenancy's registered handler; the Jobs package owns durable queue and
worker integration.

### GitHub Actions

The workflow runs separate `defender` and `fakeauth` profiles against a pinned
Core commit. The fakeauth profile never checks out Defender. The Defender profile
retains the production login-page and sign-in smoke test. Public repositories
use the standard Actions token for sibling checkouts, with no custom token
required. The private-repository credential preflight and Git authentication
setup are skipped for public repositories.

For private forks, configure `GORAZANA_CI_TOKEN` or `GORAZANA_READ_TOKEN` with
read access to Core and Tenancy for the alternative profile, plus Defender for
its profile. Update the checkout repository names and `GOPRIVATE` pattern to
match the private forks. Private-repository CI checks for this credential before
running its gates.

### Minor releases

Linux testbench profiles run for pushes, pull requests and manual workflow runs.
Windows verification runs only for tag pushes and manual workflow runs.

To prepare a minor release, set `module.json`'s version to the next stable
`0.N.0` version and include `[release:next-minor]` in the actual commit on
`main`. The existing release baseline is `v0.5.0`, so the next release is
`v0.6.0`. Then run the `ci` workflow manually on `main` with `release_minor`
set to `true`. The default is `false`; pushes and pull requests cannot create
a release tag, even when their commit contains the marker.

The release job waits for every Linux profile and Windows verification to
succeed. It checks the approved commit message through GitHub, requires that
`main` still points to the verified commit, and reads the declared version
from that commit's `module.json`. It creates only the next stable minor tag.
Existing tags are immutable: a rerun for the same tag and commit is a no-op,
while a conflicting tag or a second minor release of the same commit fails.
A moved `main` requires a new workflow run for its current commit.

## Limitations

- No DNS, TLS or reverse-proxy provisioning; no wildcard domain discovery or
  self-service domain verification.
- No cross-domain SSO between custom domains and central login.
- No cross-engine transfers (SQLite to PostgreSQL or back).
- Transfers are maintenance operations, not zero-downtime replication, and
  not a backup or restore system.
- SQLite locks need one shared directory with reliable `flock`; use
  PostgreSQL across separate hosts.
- Advisory locks are not a distributed lease or a failover coordinator.
- No separate lock host: `DB_HOST` must not be a transaction-mode PgBouncer
  pool.
- Goravel's own first connect (`gorm.Open` and `Ping`) still runs under the
  core connection lock, and `database.Scoped` opens a store under that lock,
  so a slow first PostgreSQL connect (up to `connect_timeout`) can delay
  other requests' first `Scoped` call.
- The directory has no bulk or sorting endpoint.
- Tiers have no pricing, billing or quotas.

## See also

- [Access](https://github.com/gorazana/defender): the security ports
  (identity, permissions, catalogue, accounts), tenant accounts and roles
- [Settings](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/platform/settings/README.md): tenant settings and `/api/settings`
- [Licensing](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/platform/licensing/README.md): modules and features per tier
- [Jobs](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/platform/jobs/README.md): background transfers
- [Notifications](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/collaboration/notifications/README.md): mail
  providers for owner invitations
- [Help articles](#help-articles): route-authorized content
- [Search](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/modules/records/search/README.md): `SEARCH_CONCURRENCY`
- [Module lifecycle](https://github.com/gorazana/core/blob/main/module/README.md)
- [Known limitations](https://github.com/elcomware/enterprise-starter/blob/d1e7d9d1d755615f44a76e916f890f6414802610/docs/known-limitations.md)

List pagination uses the shared workspace page-size choices (10, 25, 50, 100) and remembers the account’s choice where the list supports pagination.

## Changelog

### v0.6.0 (unreleased)

Steps 14 and 15 of the migration plan (security ports, ADR-23 R39–R44, R59;
tenant scope and stores, R45–R49, R60), with Core `v0.9.0`.

Step 15:

- **Breaking:** Tenancy provides core's `tenancy.stores` (`Stores.Locate`)
  and `tenancy.tenants` (`Single`, `Find`, `After`, `EnterHost`, `Enter`), each
  bound by its own provider (`TenancyStoresProvider`,
  `TenancyTenantsProvider`), instead of `tenancy.database`
  (`TenantDatabaseProvider`, `Manager.TenantDatabase`) and
  `tenancy.operations` (`usecases.Operations`). Both pass core's
  `contracts/tenancy/contracttest` suites. `tenancy.identities`
  (`workspace.Identities`) is removed: core's `host_tenant` prop reads
  `Tenants.Find`; logos stay stored and served at `/tenant-logo`.
- **Breaking:** the `Domains` middleware (`Domains`, `DomainsFor`,
  `ResolutionFailure`) is removed: core's `core.tenant` stage resolves and
  enters the tenant through `Tenants.EnterHost` (`Tenants.Resolve` is
  removed, ADR-23 R61.1). `Resolve.EnterHost` becomes `Resolve.Host` (no lock);
  `middleware.Current` reads the tenant `Tenants.Enter` read under its lock.
  In a single-organisation deployment `Tenants.Single` is `Unavailable`
  (`tenancy.single.unavailable`) until the organisation is provisioned.
- **Breaking:** core runs scoped migrations. `Storage.Migrate` /
  `Manager.Migrate` and the `tenant_migrations` history are replaced by
  `Storage.Prepare`, which calls core's `database.MigrateScoped`; the scoped
  migration `20261208000000_drop_tenant_migrations` drops the old table.
  Pending counts, retained-table inspection and module purges read and clear
  `core_scoped_migrations`.
- **Breaking:** the tenancy-only contracts core deleted live in
  `github.com/gorazana/tenancy/contracts` with unchanged binding names:
  licensing, tenant URLs, platform site, directory, snapshots, restores,
  table definitions and the retained-table inspection. `ErrTenantUnavailable`
  is replaced by error kinds (`tenancy.urls.unavailable` for URLs).
- `config.LandlordPool` (moved from core) builds `database.pool`;
  `internal/accountkeys` is Tenancy's own copy of the account foreign-key
  detach for `20261130000000_detach_landlord_accounts`.
- `testing/browsertest.Configure` sets the `TENANT_*` values of a browser run
  inside its temporary root; the README documents every `TENANT_*` variable.

Step 14:

- **Breaking:** `module.json` optionally requires `security.accounts` and
  `security.catalogue` (`^1`) and does not require `security.identity` or
  `security.permissions` (ADR-23 R59.8.1), instead of `security.current_identity`,
  `security.landlord_accounts`, `security.tenant_accounts`,
  `security.permission_checker` and `security.tenant_permissions`.
- **Breaking:** the tenant owner is invited with
  `Accounts.Invite(..., security.Invitation{Owner: true})` in the tenant's
  scope (R43). `POST /admin/tenants/{id}/owner` (temporary password) and
  `POST /admin/tenants/{id}/owner/password` (reset) are removed, with the owner
  summary and the one-time password on the People tab. Owner recovery is the
  identity provider's own password reset. `usecases.ProvisionOwner` is
  replaced by `usecases.OwnerInvitation`; the controller port
  `OwnerProvisioner` by `OwnerInviter`.
- Creating a tenant can name its owner (`owner_name`, `owner_email`); the
  owner is invited after the tenant is created. `errs.Unsupported` or
  `errs.Conflict` keeps the tenant and reports that no invitation was sent
  (`usecases.ErrOwnerNotInvited`).
- **Breaking:** tenant permission catalogues are synced with core's
  `authz.SyncCatalogues` in the tenant's scope (R42) instead of the
  `TenantPermissionInstaller` port. `usecases.NewPermissions` takes the sync
  function; `Permissions.Execute` and `All` no longer grant or count.
  `tenant:permissions --grant-owner` is removed: the owner holds every synced
  permission.
- **Breaking:** requests read the actor from `scope.From(ctx).Actor`
  (`middleware.SignedIn`, `middleware.SignedInOperator`) instead of
  `corehttp.UserID` and `LandlordUserID`. Gate abilities come from core's
  `authz.Register`; Tenancy no longer registers them.
- **Breaking:** `repositories.NewTenants` takes `security.Accounts` (nil when
  unbound; `NewTenantsResolving` resolves it at call time); operators are
  looked up with `Accounts.Find` in installation scope and are members only
  while `Active`. Without `security.accounts` a tenant is still created and no
  owner invitation is sent; the creating `User` actor becomes its operator,
  naming another operator is `errs.Unsupported` `tenancy.accounts.unbound`, and
  operators are listed by id only. No provider depends on a `security.*`
  binding.
- The System actor (and `tenant:create`) may create a tenant with `OwnerID 0`
  and no operator membership; `Support`, `Service` and anonymous actors never
  create one (R59.8.2). `tenant:create --owner-email` is optional.
- **Breaking:** the read source authorises the actor already in scope
  (`readsource.InScope`, then core `authz.Allows` on the unchanged context);
  `CurrentProfile.Permissions` is removed (R59.8.4). The transfer job re-checks
  its actor with core `authz.Allows`.
- New `testing/browsertest` (`Configure`, `Seed`): seeds the browser tenant
  `acme.example.test` as System and invites `owner@example.test` through
  `security.accounts` when bound (R59.6, R59.8.2).
- **Breaking:** the `tenancy.install_owner_password` setting
  (`AUTH_SEED_PASSWORD`) is removed: `tenant:create` in single-organisation
  mode invites the owner instead of setting a password.
- The tenant e2e spec for temporary owner passwords is removed with the feature.
