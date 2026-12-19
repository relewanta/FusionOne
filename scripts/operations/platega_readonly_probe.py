#!/usr/bin/env python3
"""Read Platega merchant balance currencies without exposing financial values."""

from __future__ import annotations

import argparse
import http.client
import json
import math
import re
import ssl
import stat
import urllib.error
import urllib.request
import uuid
from dataclasses import dataclass
from pathlib import Path


class ProbeError(Exception):
    pass


class NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: N803
        return None


@dataclass(frozen=True)
class MerchantCredentials:
    merchant_id: str
    secret: str

    def __repr__(self) -> str:
        return "MerchantCredentials([redacted])"


def load_credentials(path: Path) -> MerchantCredentials:
    if path.is_symlink() or not path.is_file():
        raise ProbeError("merchant credential file missing or unsafe")
    info = path.stat()
    if info.st_uid != 0 or stat.S_IMODE(info.st_mode) != 0o600:
        raise ProbeError("merchant credential file must be root-owned mode 0600")
    values: dict[str, str] = {}
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeDecodeError) as exc:
        raise ProbeError("merchant credential file could not be read") from exc
    for line in lines:
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        key, sep, value = line.partition("=")
        if not sep or key not in {"PLATEGA_MERCHANT_ID", "PLATEGA_SECRET"} or key in values:
            raise ProbeError("merchant credential file has invalid keys")
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
            value = value[1:-1]
        values[key] = value
    merchant = values.get("PLATEGA_MERCHANT_ID", "")
    secret = values.get("PLATEGA_SECRET", "")
    try:
        if str(uuid.UUID(merchant)) != merchant:
            raise ValueError
    except ValueError as exc:
        raise ProbeError("merchant ID is not a canonical UUID") from exc
    if not 16 <= len(secret) <= 4096 or any(c in secret for c in "\r\n\x00"):
        raise ProbeError("merchant secret is missing or malformed")
    return MerchantCredentials(merchant, secret)


def balance_currencies(raw: bytes) -> tuple[str, ...]:
    if len(raw) > 65536:
        raise ProbeError("provider response exceeds the size limit")
    try:
        rows = json.loads(raw)
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise ProbeError("provider response is not valid JSON") from exc
    if not isinstance(rows, list) or len(rows) > 100:
        raise ProbeError("provider response has an unexpected shape")
    result: set[str] = set()
    for row in rows:
        if not isinstance(row, dict):
            raise ProbeError("provider response has an unexpected shape")
        currency, amount = row.get("currency"), row.get("amount")
        if not isinstance(currency, str) or not re.fullmatch(r"[A-Z]{3,8}", currency):
            raise ProbeError("provider response has an invalid currency")
        if isinstance(amount, bool) or not isinstance(amount, (int, float)) or not math.isfinite(amount):
            raise ProbeError("provider response has an invalid balance")
        frozen = row.get("frozenBalance")
        if frozen is not None and (isinstance(frozen, bool) or not isinstance(frozen, (int, float)) or not math.isfinite(frozen)):
            raise ProbeError("provider response has an invalid frozen balance")
        result.add(currency)
    return tuple(sorted(result))


def request_balances(credentials: MerchantCredentials, *, eu: bool = False) -> tuple[int, bytes]:
    host = "api.eu.payplatform.cc" if eu else "api.payplatform.cc"
    request = urllib.request.Request(
        f"https://{host}/balance/all",
        method="GET",
        headers={
            "X-MerchantId": credentials.merchant_id,
            "X-Secret": credentials.secret,
            "Accept": "application/json",
            "Accept-Encoding": "identity",
            "User-Agent": "FusionOne-readonly-preflight/1",
        },
    )
    context = ssl.create_default_context()
    opener = urllib.request.build_opener(
        urllib.request.HTTPSHandler(context=context), NoRedirectHandler()
    )
    try:
        with opener.open(request, timeout=10) as response:
            if response.geturl() != request.full_url:
                raise ProbeError("provider redirect refused")
            if response.status != 200 or "json" not in response.headers.get("Content-Type", "").lower():
                raise ProbeError("provider returned an unexpected response")
            return response.status, response.read(65537)
    except urllib.error.HTTPError as exc:
        # Do not include provider body, headers, URL or credentials.
        raise ProbeError(f"provider HTTP {exc.code}") from None
    except (urllib.error.URLError, TimeoutError, http.client.HTTPException, OSError):
        raise ProbeError("provider TLS/network request failed") from None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--credentials", type=Path, default=Path("/etc/remnawave-fusion/platega-readonly.env"))
    parser.add_argument("--eu", action="store_true", help="use the documented EU API host")
    args = parser.parse_args(argv)
    try:
        credentials = load_credentials(args.credentials)
        status, raw = request_balances(credentials, eu=args.eu)
        currencies = balance_currencies(raw)
    except ProbeError as exc:
        print("FAIL_PLATEGA_READONLY:", str(exc))
        return 1
    print(f"PASS_PLATEGA_READONLY: HTTP {status}; currencies={','.join(currencies) or '(none)'}; balances not recorded")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
