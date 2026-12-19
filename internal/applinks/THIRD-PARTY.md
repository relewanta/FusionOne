# Protocol implementations

`incylink/incylink.go` and `incylink/keymat.go` are unmodified Go source from
https://github.com/INCY-DEV/incy-link-encoder at commit `455f00c34fa28d99b974bb30e9254b9f56fd7337`.
MIT, Copyright (c) 2026 INCY LLC. License: `incylink/LICENSE`.
Embedded material is the public client protocol material; no operator secret is required.

Happ crypt4 uses standard-library RSA PKCS#1 v1.5 and standard Base64.
The public key and protocol were checked against
https://github.com/kastov/cryptohapp at commit `04e82904c3f71cf8c3b2fe02e65f854e3550f81a`
(MIT, author Yury Kastov), which is used by Remnawave subscription-page.
https://github.com/remnawave/subscription-page/blob/main/frontend/src/shared/utils/template-engine.ts
No third-party service receives subscription URLs.
