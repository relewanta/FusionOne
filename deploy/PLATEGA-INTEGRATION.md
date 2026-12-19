# Platega payments (R1)

R1 has one canonical payment path. The server quotes an order from the current
PostgreSQL catalog and business settings, freezes the quote and account revision,
and journals one Platega attempt. The payment URL is returned only after the
authenticated create response and a follow-up transaction lookup match the
frozen order. New subscriptions, renewals, device additions, and bypass
packages use the same order, money, and fulfillment queue.

## Provider contract

The provider API uses HTTPS at `api.payplatform.cc` (or the documented EU host)
and the `X-MerchantId` and `X-Secret` headers. R1 currently creates transactions
with `POST /transaction/process`, polls with `GET /transaction/{id}`, and uses
payment method `2` (SBP QR). It accepts a transaction only when its ID,
merchant, signed order payload, amount, RUB currency, and `SBPQR` method match.
The hosted redirect URL is taken from each authenticated create response.

Platega documents payment method `2` as SBP QR, but available methods and
settings are merchant-specific. The current read-only merchant probe confirmed
only that RUB and USDT balance currencies are present. It did not confirm the
SBP connection, transaction limits, test mode, callback registration, fees, or
refund capability. Confirm those in the merchant dashboard or with the
merchant manager before enabling live checkout. Do not copy example fees or
limits from provider documentation into business settings.

Provider API references: [authorization and API hosts](https://docs.platega.com/),
[create transaction](https://docs.platega.com/%D1%81%D0%BE%D0%B7%D0%B4%D0%B0%D0%BD%D0%B8%D0%B5-%D0%BF%D0%BB%D0%B0%D1%82%D0%B5%D0%B6%D0%BD%D0%BE%D0%B9-%D1%81%D1%81%D1%8B%D0%BB%D0%BA%D0%B8-%D0%BD%D0%B0-%D0%BE%D0%BF%D0%BB%D0%B0%D1%82%D1%83-29203843e0),
[transaction status](https://docs.platega.com/%D0%BF%D1%80%D0%BE%D0%B2%D0%B5%D1%80%D0%BA%D0%B0-%D1%81%D1%82%D0%B0%D1%82%D1%83%D1%81%D0%B0-%D0%BE%D0%BF%D0%BB%D0%B0%D1%82%D1%8B-%D0%BF%D0%BB%D0%B0%D1%82%D0%B5%D0%B6%D0%B0-29203844e0),
and [callbacks](https://docs.platega.com/%D0%BA%D0%BE%D0%BB%D0%B1%D1%8D%D0%BA%D0%B8-%D0%BE%D0%B1%D1%89%D0%B0%D1%8F-%D0%B8%D0%BD%D1%84%D0%BE%D1%80%D0%BC%D0%B0%D1%86%D0%B8%D1%8F-2499110m0).

## Callbacks and recovery

Set the merchant callback URL to the account-domain `/payment/webhook` endpoint
shown in the admin integration links. Platega authenticates callbacks by
echoing the merchant ID and secret in the two headers; it does not sign the
callback body. R1 checks both headers, parses a bounded body, and durably stores
the observation before returning `200`. The callback itself never confirms
money or grants service. The worker performs an authenticated transaction
lookup and verifies the frozen order binding before recording payment and
creating the durable fulfillment job in the same database transaction.

The same reconciliation worker recovers missed callbacks, ambiguous create
responses, and interrupted processing after restart. Duplicate deliveries and
out-of-order observations are kept idempotent; a second paid fact cannot create
a second fulfillment job. Remnawave outages leave the paid job queued for safe
retry. Users and admins see the server-side order and fulfillment states.

`CANCELED` does not prove that a later confirmation is impossible, so its
attempt remains available for reconciliation. `DISPUTED`,
`PARTIALLY_REFUNDED`, and `CHARGEBACKED` are retained for operator resolution;
R1 does not automatically remove service or claim a refund succeeded from a
callback alone. The app does not initiate refunds. Platega documents full and
partial refund APIs, but account-specific availability and terms are not
confirmed.

## Configuration and launch state

Keep `PLATEGA_MERCHANT_ID`, `PLATEGA_SECRET`, and `R1_PLATEGA_PAYLOAD_KEYS` in
the server environment. Never put them in frontend configuration or logs. Leave
them unset until the merchant configuration is ready. Missing Platega
configuration must not block unrelated application features. The canonical
sales and legal-readiness guards remain authoritative; this integration does
not open sales.

The account read-only probe is `scripts/operations/platega_readonly_probe.py`.
It calls only `GET /balance/all`, reports currencies, and suppresses balances
and credential data. It is not evidence that a payment method is enabled and
does not create or alter provider records.

Automated simulator and isolated-database tests cover order quoting, callback
authentication and replay, amount/order binding, payment reconciliation,
restart recovery, duplicate fulfillment, closed-sales behavior, provider
outages, and account/admin status contracts. They do not prove a real merchant
checkout, funds settlement, or live Remnawave delivery.
