# R1 initialization

The official root `docker-compose.yml` runs the one-shot `r1-init` service with three PostgreSQL URLs pointing to the same database. The administrative URL is used for role provisioning on an empty database. The migration login connects with the `fusion_migration` role. The runtime login belongs to `fusion_runtime` and cannot assume the migration role. The Compose file builds these URLs from the three hex passwords in `.env`, avoiding URL escaping.

For a new installation, use `fusion_migration_login` and `fusion_runtime_login` as login names. Init creates the roles with the supplied passwords. Existing logins are never given new passwords. Existing canonical installations may retain their login names if their role memberships already match.

The backend depends on successful completion of `r1-init`; a failed initialization prevents backend startup. On first installation, set `ADMIN_LOGIN` and `ADMIN_PASSWORD` in the private `.env`. The init service alone receives the owner password and administrative/migration database URLs; the backend gets those variables explicitly blank. To retry a failed init after correcting its cause, recreate only the one-shot service:

```sh
docker compose up -d --force-recreate r1-init
```

Subsequent runs preserve the owner and MFA; the init password is not used once an owner exists. Keep the private `.env` mode `0600`. The PostgreSQL bootstrap, migration and runtime passwords must be independent.

Init installs the canonical baseline and its closed recovery fence atomically. Schema SQL supplies safe defaults. Owner setup remains subject to the existing MFA and recovery controls. Business values are configured by the owner. An interrupted first owner bootstrap can resume on the untouched initial fence.

Existing schemas are verified against the source and catalog fingerprints. The immediately preceding R1 business settings migration is applied only with sales closed and the expected catalog. Unknown schemas, drift, unsafe roles and open sales during this migration fail closed. Review the specific schema and operating state before retrying. Existing data and settings are never reset by init. Take a verified backup before an upgrade.
