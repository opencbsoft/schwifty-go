"""Generate testdata/parity.json with the reference Python schwifty.

Run it through gen.sh: the schwifty pin lives in SCHWIFTY_VERSION, the Python
and pycountry pins in tools/pins.env; gen.sh passes them to uv, this script
asserts the schwifty version at runtime and records all three in the corpus.
Output goes to stdout and is deterministic (sorted, fixed seeds).
"""
from __future__ import annotations

import importlib.metadata
import json
import platform
import random
import sys
import warnings
from pathlib import Path

from schwifty import BIC, IBAN, registry

ROOT = Path(__file__).resolve().parents[2]
VERSION = (ROOT / "SCHWIFTY_VERSION").read_text().strip()
assert importlib.metadata.version("schwifty") == VERSION, (
    importlib.metadata.version("schwifty"),
    VERSION,
)

warnings.simplefilter("ignore")


def err(e: Exception) -> dict:
    return {"ok": False, "error_type": type(e).__name__, "error": str(e), "fields": None}


def opt(v):
    return None if v is None else str(v)


def bank_fields(bank) -> dict | None:
    if bank is None:
        return None
    return {"bic": bank.bic, "bank_code": bank.bank_code, "country_code": bank.country_code}


def iban_case(s: str) -> dict:
    case = {"input": s}
    try:
        i = IBAN(s)  # plain constructor, as iban-info: allow_invalid=False, validate_bban=False
        fields = {
            "compact": i.compact,
            "formatted": i.formatted,
            "country_code": i.country_code,
            "checksum_digits": i.checksum_digits,
            "length": i.length,
            "bban": str(i.bban),
            "bank_code": i.bank_code,
            "branch_code": i.branch_code,
            "account_code": i.account_code,
            "bic": opt(i.bic),
            "bank_name": i.bank_name,
            "bank_short_name": i.bank_short_name,
            "bank": bank_fields(i.bank),
        }
    except Exception as e:  # attribute errors are recorded as the case error too
        case.update(err(e))
        return case
    case.update({"ok": True, "error_type": None, "error": None, "fields": fields})
    return case


def bic_case(s: str) -> dict:
    case = {"input": s}
    try:
        b = BIC(s)
        bank = b.bank
        fields = {
            "compact": b.compact,
            "formatted": b.formatted,
            "country_code": b.country_code,
            "location_code": b.location_code,
            "bank_code": b.bank_code,
            "branch_code": b.branch_code,
            "bank": None
            if bank is None
            else {
                "name": bank.name,
                "short_name": bank.short_name,
                "country_code": bank.country_code,
            },
            "bank_names": list(b.bank_names),
            "bank_short_names": list(b.bank_short_names),
        }
    except Exception as e:
        case.update(err(e))
        return case
    case.update({"ok": True, "error_type": None, "error": None, "fields": fields})
    return case


def flip_last(s: str) -> str:
    c = s[-1]
    if c.isdigit():
        return s[:-1] + str((int(c) + 1) % 10)
    return s[:-1] + ("A" if c != "A" else "B")


def mutations(base: str, extended: bool) -> list[str]:
    cc, rest = base[:2], base[4:]
    out = [
        flip_last(base),
        cc + "00" + rest,
        cc + "01" + rest,
        cc + "99" + rest,
        base + "0",
        base[:-1],
        base[:5] + "!" + base[6:],
        base.lower(),
        " ".join(base[i : i + 4] for i in range(0, len(base), 4)),
        " ".join(base[i : i + 4] for i in range(0, len(base), 4)).lower(),
    ]
    if extended:
        mid = len(base) // 2
        digit_pos = next((i for i in range(4, len(base)) if base[i].isdigit()), 5)
        out += [
            base[:mid] + "\t" + base[mid:],
            base[:mid] + "\n" + base[mid:],
            "  " + base + " \t",
            base + "\n",
            "\n" + base,
            base[:digit_pos] + "٣" + base[digit_pos + 1 :],  # Arabic-Indic digit three
            base + "\U0001F600",
            base[:mid] + " " + base[mid:],  # NBSP (str.isspace / \s in Python)
            base[:mid] + " " + base[mid:],  # EM SPACE
            "é" + base[1:],
            base[:2] + "１２" + rest,  # fullwidth digits as check digits
        ]
    return out


def main() -> None:
    iban_specs = registry._default_registry._get("iban")
    countries = sorted(iban_specs)
    ibans: dict[str, dict] = {}
    stats = {"random_failed": 0, "bank_generate_failed": 0, "bank_generated": 0}

    def add(s: str) -> None:
        if s not in ibans:
            ibans[s] = iban_case(s)

    for cc in countries:
        rng = random.Random(cc)  # IBAN.random ignores the global seed; pass the generator
        bases = []
        for _ in range(20):
            try:
                bases.append(str(IBAN.random(country_code=cc, random=rng)))
            except Exception:
                stats["random_failed"] += 1
        for n, b in enumerate(bases):
            add(b)
            if n < 3:
                for m in mutations(b, extended=(n == 0)):
                    add(m)
        # unknown country codes using this country's structure
        if bases:
            for fake in ("XX", "US"):
                add(fake + bases[0][2:])
        else:
            for fake in ("XX", "US"):
                add(fake + "00")

    for s in ("", " ", "\n", "XX", "US", "DE", "DE89", "XX00", "US64SVBKUS6S3300958879",
              "\U0001F600", "!", "DE89!3704", "de89 3704 0044 0532 0130 00",
              "DE89370400440532013000", "GB82WEST12345698765432",
              "DE89 3704 0044 0532 0130 00\n", "٣٣", "A" * 40, "1" * 40):
        add(s)

    seen_bank = set()
    for bank in registry.get_all_banks():
        key = (bank.country_code, bank.bank_code)
        if key in seen_bank or bank.country_code not in iban_specs:
            continue
        seen_bank.add(key)
        try:
            s = str(IBAN.generate(bank.country_code, bank.bank_code, "1"))
        except Exception:
            stats["bank_generate_failed"] += 1
            continue
        stats["bank_generated"] += 1
        add(s)

    bics: dict[str, dict] = {}

    def addb(s: str) -> None:
        if s not in bics:
            bics[s] = bic_case(s)

    for bank in registry.get_all_banks():
        for raw in filter(None, (bank.bic, bank.legacy_bic)):
            addb(raw)
            if len(raw) == 8:
                addb(raw + "XXX")
            elif len(raw) == 11 and raw.endswith("XXX"):
                addb(raw[:8])
    for raw in list(bics)[:200:7]:
        addb(raw.lower())
        addb(" " + raw + "\n")
        addb(raw[:4] + " " + raw[4:])
    invalid = [
        "", " ", "DEUTDEF", "DEUTDEFFXXXX", "DEUTDEFFXX", "DEUTDEFFXXXXX",
        "D3UTDEFF", "1234DEFF", "DEUT1EFF", "DEUTDE!F", "DEUTXXFF", "DEUTUSFF",
        "DEUTDEFF500", "DEUTDEFF\n", "\tDEUTDEFF", "deutdeff", "DEUT DEFF",
        "DEUTDEFF٣٣٣", "DEUT\U0001F600EFF", "٣EUTDEFF",
        "DEUTXKFF", "DEUTDEFFXXX", "DEUTDEFF500\n", "ABCDZZ99", "ABCDXK99",
    ]
    for s in invalid:
        addb(s)

    corpus = {
        "schwifty": VERSION,
        "python": platform.python_version(),
        "pycountry": importlib.metadata.version("pycountry"),
        "iban": [ibans[k] for k in sorted(ibans)],
        "bic": [bics[k] for k in sorted(bics)],
    }
    sys.stdout.write(json.dumps(corpus, ensure_ascii=False, indent=None, sort_keys=True,
                                separators=(",", ":")))
    sys.stdout.write("\n")
    print(json.dumps(stats), file=sys.stderr)


main()
