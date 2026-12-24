# Frontend Engineering and QA Rules

## Product work priorities

- Prioritize a working product, simplicity, and reliability. The existing design is approved.
- Do not run UI/UX audits, redesign, or visual polish unless directly requested. Change the interface only to fix a functional defect or implement necessary functionality.
- Keep architecture simple. Do not rewrite working code or add abstractions, dependencies, documents, or plans without a concrete need.
- Save Codex time and usage by doing focused work and avoiding repeated checks without a specific reason.
- For product verification, follow user flows from the frontend through the API and PostgreSQL to the relevant integration. Use existing isolated test mechanisms; do not make real production, payment, VPN-panel, email, Telegram, or legal-publication changes.
- Use canonical R1 behavior and existing tests. Add focused regression tests for fixed defects.
- Save coherent Git changes as work progresses. Publish one final agreed image pair with `promote=false` only after requested full QA; do not publish per fix or update production unless requested.

## Current development and production workflow

- Develop only in `/root/FusionOne`, the current `relewanta/FusionOne` repository. The archived FusionOne repository and other legacy checkouts are not development sources.
- Run heavy builds and FULL QA in GitHub Actions. Use local checks only for targeted, lightweight development feedback.
- Production runs ready, verified Docker images published by GitHub Actions. Update production only with the official `docker-compose.yml` workflow (`docker compose pull && docker compose up -d`).
- When working directly on the production VPS, deploy locally from `/root/FusionOne` with the official Docker Compose workflow; SSH is not needed.
- When the user requests an interface fix with a production update, the task is complete only after the frontend has actually been updated on the VPS and verified. Publishing a Docker image alone does not complete the request.
- Automatic production backups run through the official Docker Compose backup service.
- Keep the current production setup and rollback resources available. Do not return to the previous deployment architecture or replace the official Compose workflow.

## Project context

- The frontend is Vue 3 + Vite with public, account, Telegram Mini App, and admin entry points. Keep the existing stack and module boundaries.
- Preserve API contracts, authorization, payment behavior, and server-confirmed state. Never invent production data, prices, or user state.
- Preserve the current visual direction unless a redesign is requested. Reuse existing design tokens and components.
- The mobile web account is the visual reference for the Telegram Mini App. Shared account pages, navigation, components, styles, typography, and presentation logic must live in shared Vue modules so interface changes reach both platforms automatically. Keep only platform services and unavoidable integration behavior (Telegram SDK, authentication, viewport/safe area, BackButton, haptics, theme synchronization, and external-link opening) in platform-specific code. Do not fork a shared screen or degrade the web account for Mini App compatibility. Verify shared interface changes on both platforms in light and dark themes.
- Do not change production data or commit/push without explicit authorization.

## Choose a QA mode

Select the smallest mode that fits the change. Escalate for shared components, global styles/tokens, routing, authentication, payment, security, or critical flows. Releases and broad architecture changes require FULL.

| Mode | Use for | Required checks |
| --- | --- | --- |
| FAST | Isolated change or local fix | Targeted ESLint and Prettier on changed files; related Node unit or Vitest tests. |
| STANDARD | New component, page, feature, or substantial change | Full ESLint and format checks; tests related to the change. |
| FULL | Release, broad design-system/architecture change, high-risk cross-cutting change, or direct request | Run all Node unit tests and Vitest, full lint and format checks, production build, and browser-free PWA checks in GitHub Actions. |

Run commands from `frontend/`:

```sh
npm run qa:fast -- --file src/features/landing/components/Hero.vue --unit tests/unit/landing.test.js
npm run qa:standard -- --unit tests/unit/admin.test.js
npm run qa:full
```

FAST accepts repeated `--file` values and optional `--unit` test paths under `tests/unit/` or `tests/vitest/`. STANDARD accepts optional related `--unit` paths. FULL needs no arguments.

## Functional interface changes

Do not audit or polish the interface. When a functional fix requires a UI change, keep the current design and module boundaries, and verify only the affected behavior, loading/error/empty states, and accessibility of the changed controls. Do not claim browser-based verification unless it was performed.

## Tools and resources

- Keep Vue 3, Vite, ESLint, Prettier, Vitest, Node unit tests, and existing browser-free PWA checks.
- Use Context7 only when current version-specific documentation is needed.
- Keep detailed command logs in `.quality-artifacts/logs/`; report concise summaries, actual results, and remaining failures.
- Set `GOFLAGS=-p=1` and `GOMAXPROCS=1` for local Go builds and tests, including Docker runs.
- Run heavy checks sequentially. Check available memory and disk space before heavy operations.
- Reuse one persistent Go build cache and one Go module cache across stages. Do not create per-stage caches.
- Remove temporary test containers after checks. Preserve production volumes, backups, and rollback images.
- Run heavy builds and full QA in GitHub Actions; keep local QA targeted and lightweight.
- Run independent lightweight checks in parallel when safe. Do not overlap a production build with other heavy work on a constrained host.
- Do not add browser automation or auditing tools. Keep the existing browser-free checks; obsolete browser test archives and helpers are not part of the active QA path.

## Product architecture and operations direction

- Prioritize a simple, reliable, self-contained product with Remnawave-level installation and operations convenience. `README.md` is the project entry point; current configuration, operation, development, and integration guidance lives in `docs/`.
- Keep one canonical R1 runtime and one current PostgreSQL schema. Preserve Go, Vue, Vite, PostgreSQL, Redis and Nginx. Do not migrate to React or TypeScript.
- Maintain one official production `docker-compose.yml`, one primary `.env` and `.env.example`, and ready-to-run images published by GitHub Actions to GHCR. Target install: `docker compose up -d`; update: `docker compose pull && docker compose up -d`.
- Automate safe compatible migrations and first-run initialization. Put business settings in the admin panel/PostgreSQL; keep infrastructure settings and secrets in `.env`/Docker secrets.
- Use one general sales switch and a separate trial switch. Do not let missing optional configuration block unrelated features.
- Enable Prometheus and Alertmanager by default. Provide automatic encrypted local backups, optional Telegram delivery, and a supported one-command restore to a new VPS.
- Preserve authorization, financial idempotency, MFA, and data integrity. Avoid unnecessary architecture layers and rewrites of working code.
- Do not add or restore Playwright, Chrome DevTools MCP, Lighthouse, or axe-core. Use existing browser-free tests; run targeted checks during changes and full QA before release.
- Commit and push verified logical stages regularly. Never force-push. Never publish secrets, private keys, backups, personal data, or production configuration.
- After every push, use the authenticated GitHub CLI/API to find the Actions run for the exact pushed commit, wait for required workflows to finish, inspect failed job steps/logs, fix the root cause, and repeat until the required run succeeds. Verify any requested package publication by checking that the published artifacts can be pulled and are tied to that commit; do not report an unobserved remote result as verified.
- Do not repeat broad audits or create multiple overlapping reports/matrices. Do not perform real payments, writes to the live Remnawave Panel, sales opening, legal publication, irreversible migrations, production-data deletion, or risky infrastructure changes without explicit owner approval.
