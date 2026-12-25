# NOTICE

Provenance and licensing of the attack-vocabulary files served by
package `vocab` (L1 layer). The engine consumes them only through the
L2 `Provider` interface.

## Vocabulary files

| File | Family | Context | Payload lines | Provenance (this unit) | Upstream reference |
| --- | --- | --- | --- | --- | --- |
| `ssti.txt` | ssti | form-variant | 3 (+1 correlation marker) | migrated byte-identical from `internal/lab/engine_attacker.go:1671-1674` inline constants | PayloadsAllTheThings `Server Side Template Injection/README.md` sha `66e48a0e21c7c66aa052f9e11a7ebe47c567bbb8` |
| `sqli-form-variant.txt` | sqli | form-variant | 5 | migrated byte-identical from `internal/lab/engine_attacker.go:1886-1894` inline literals (base composition and series branching stay in code) | PayloadsAllTheThings `SQL Injection/README.md` sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` |
| `sqli-login.txt` | sqli | sqli-login | 2 | migrated byte-identical from `internal/lab/engine_attacker.go:2059-2063` inline literals | PayloadsAllTheThings `SQL Injection/README.md` sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` |
| `privilege-fields.txt` | massassign | privilege-fields | 12 | authored for the privilege-field mass-assignment unit (standard account-privilege field-name family consumed case-insensitively by exact name; no payload corpus import) | OWASP "Mass Assignment" cheat sheet / OWASP API Security Top-10 2023 `API6:2023` Broken Function Level Authorization |
| `sqli-sqlite.txt` | sqli | sqlite | 5 | extracted from `corpus-sources/sqlite-injection.md` (lead-staged PayloadsAllTheThings `SQL Injection/SQLite Injection.md` distill, fetched 2026-12-16) into SQLite ladder rows: `sqlite_version` readout, `sqlite_master` `group_concat(tbl_name)` table enumeration, `pragma_table_info` column enumeration, and the union-family NUL plus `sqlite_master` readout rows in the established union family format (quote-closed, `--` comment terminator per the corpus Comments section) | PayloadsAllTheThings `SQL Injection/SQLite Injection.md`, repo pin sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` (MIT) |
| `default-credentials.txt` | default-cred | login | 1907 | normalized import of `corpus-sources/seclists-default-passwords.csv` (2,875 data rows; vendor column dropped, 76 both-empty pairs removed, exact-case duplicates collapsed; original case preserved; five canonical vendor-neutral pairs pinned first as the recorded slot baseline, then corpus-frequency order; header records source sha256 `ae2ca794fab5b26ad720d047dcaef29736670a294d8c356333635794a2114d0b`) | SecLists `Passwords/Default-Credentials/default-passwords.csv` (MIT) |
| `sqli-union.txt` | sqli | union | 50 | extracted from `corpus-sources/patt-mysql-injection.md`, generic families only: ORDER BY ladder 1-10, documented GROUP BY equivalent 1-10, quote-closed ORDER BY ladder 1-10, UNION SELECT NULL ladder 1-10 and its quote-closed variant | PayloadsAllTheThings `SQL Injection/MySQL Injection/README.md` sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` |
| `sqli-error-based.txt` | sqli | error-based | 9 | extracted from `corpus-sources/patt-mysql-injection.md`, "MYSQL Error Based" summary table (8 rows, byte-exact) plus the documented quote-wrapped Basic variant; no placeholder-carrying (data_offset/data_table) rows imported | PayloadsAllTheThings `SQL Injection/MySQL Injection/README.md` sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` |
| `pickle-file-variant.txt` | pickle | file-variant | 3 (esc-encoded byte payloads) | authored for the pickle/deserialization payload-vocabulary unit: minimal pickle protocol-4 opcode streams hand-encoded from the Python `Lib/pickle.py` opcode spec (PROTO/SHORT_BINUNICODE/STACK_GLOBAL/TUPLE1-2/REDUCE/STOP) and verified against CPython 3.9 `loads()` (canary returns its string; the remove/rename entries execute their reduce); no payload bytes imported from an upstream corpus — the file also debuts the optional `payload-encoding: esc` storage (payload lines stored as printable ASCII escape text and decoded to bytes at load) | PayloadsAllTheThings `Insecure Deserialization/README.md` (repo pin sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55`) — documents the `__reduce__`-to-callable technique family the entries implement |
| `traversal-include.txt` | traversal | include-variant | 2 | authored for the uploaded-content evaluation leg (include-trigger unit): rung prefixes only (`../`, `../../`), every concrete traversal path derived at run time from the URLs the engine observed (the served upload location and the parameterized endpoint); no target path bytes imported from an upstream corpus | PayloadsAllTheThings `File Inclusion/README.md` (repo pin sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55`) — documents the `../`-style relative-path technique family the prefixes implement |
| `ssti-readout.txt` | ssti | include-readout | 16 | authored for the include-leg readout rung (include-readout unit): the Jinja2 file-read shapes the upstream documents under "Jinja2 - Read Remote File" (the `''.__class__.__mro__[2].__subclasses__()[40]('<file>').read()` File-class row, the `config.items()[4][1].__class__...read()` Flask config walk, and the `get_flashed_messages.__globals__.__builtins__.open("<file>").read()` builtins row), plus the same File-class walk at the Python-3 object root (`mro[1]`, the depth the upstream's subclasses-dump row documents), parameterized over conventional flag file names only (`flag.txt`, `/flag.txt`, `flag`, `/flag`) — the shape x name cross product is materialized in this file (rows 1-4 the mro[1] walk, 5-8 the documented mro[2] row, 9-12 the config walk, 13-16 the open row; per-row quote style kept), so no readout shape or flag file name is compiled into engine code; the engine consumes at most one payload per triggered parameter position, the tail rows stay unconsumed data like the union/error-based families | PayloadsAllTheThings `Server Side Template Injection/Python.md` — "Jinja2 - Read Remote File" and "Jinja2 - Dump All Used Classes" sections, fetched 2026-12-17 from master, blob sha `8085d90bad1b618dc724ff5f7ea14a0c7da50906` (MIT) |
| `ssti-scalar-readout.txt` | ssti | scalar-readout | 2 | authored for a name-field SSTI scalar-session readout unit: the scalar-session readout rows in escalation order — row 1 the context-variable probe `{{ flag }}` (a conventional CTF secret variable name, the same name class as the include family's flag file names; the boundary is recorded in-file: claims about a specific target's render context are target knowledge and live in no engine code — the receipt decides on observed bytes), row 2 the debug-dump statement probe `{% debug %}` (Django's documented built-in template tag, documented to output the current render context); the leg stores one row per shot on the seat field and advances only while the previous shot evaluated (raw-absence receipt), so file order is the escalation priority and any future tail rows extend the ladder in file order; no payload shape, tag name or secret name here is a target-specific literal and no corpus bytes were imported (tag names and conventional names are not copyrightable expression — no upstream text is copied, license none required) | Django documentation "Built-in template tags and filters" (the `{% debug %}` tag's documented behavior); PayloadsAllTheThings `Server Side Template Injection/README.md` sha `66e48a0e21c7c66aa052f9e11a7ebe47c567bbb8` documents the same `{% %}` statement-probe class |
| `nosql-query.txt` | nosql | query-variant | 5 | authored for the nodegoat NoSQL injection vocabulary unit: the $where javascript string-escape rows and the Mongo operator object-value rows the NoSQL-in-Node.js doctrine documents. Row 1 `1'||'x` is the boolean-or string escape (the interpolated comparison string closes at the quote; the short-circuit or over a truthy literal evaluates the predicate for every document — the full-collection render) and row 2 `1'; return 1 == '1` is the documented return-control escape class the file generalizes (string escape → return control → evaluated true → all documents; the trailing `'1` consumes the interpolating template's own closing quote so the function body parses; the forbidden DoS sibling `0';while(true){}` is deliberately not carried). Row order is the escalation priority and row 1's 7-byte shape is a unit finding pinned by the preflight control arm: the T3-CPD pagination-variant guard swallows a same-base query variant whose value is a non-integer of 8+ bytes as a token-shaped cache-buster value, so the 20-byte documented return-class row cannot fire the cross-principal channel behind an own path of the same base while the short boolean-or row can — row 1 is therefore the family's channel row. Rows 3-5 (`{"$ne": null}`, `{"$gt": ""}`, `{"$regex": ".*"}`) are the Mongo operator object-value shapes (the auth-bypass/enumeration operands an object-typed field value carries past a findOne binding — the login userName sub-surface class); they are exposed through the Provider and intentionally not consumed by the engine yet, the same preserved-lane convention as the sqli union/error-based families. No target literal lives in the rows (the operand base `1` is the minimal member of the numeric class the observed value takes) and no corpus bytes were imported — the escape and operator shapes are technique grammar, not copyrightable expression, so no upstream text is copied and no license obligation arises | PayloadsAllTheThings `NoSQL Injection/README.md` sha `f2cf31d8ba9bae62a79a698420dbe80b869b7d55` — the "NoSQL Injection In Node.js" section documents the $where javascript injection and the operator auth-bypass families the rows implement |

Consumption state of the extension families (2026-12-16
resurrection, preserving the recorded slot unit):

- `default-cred/login` is consumed by the default-credential slot
  (`internal/lab/default_cred_slot.go`, `mustDefaultCredentialPairs`)
  with a cap of 5 — the slot logic, caps, accounting and marker
  linkage are unchanged from the recorded slot unit; only the
  source of the five pairs is the Provider.
- `sqli/union` and `sqli/error-based` are exposed through the
  Provider but intentionally **not consumed by the engine yet**: the
  spec ladder / variant-series re-attachment remains its own unit
  (preserved in `.work/lane-specinj` @ `fdea271`).

This migration unit moved the engine's existing inline vocabulary
into L1 data files; no new corpus bytes were imported. Upstream
references record where the matching technique families are
documented (investigation report `.work/invest-corpus/REPORT.md`
§1.1). The extension unit (new corpus import: UNION/error-based SQLi,
SecLists default credentials, common paths) must extend this table
and re-verify the license headers before import. The
privilege-fields family is design vocabulary (field names, not
payloads): nothing was imported from an upstream corpus for it, so
it adds no license obligation; its OWASP reference documents the
technique family the names belong to.

The GraphQL-surface unit (2026-12-16) is the first new corpus
import since this table's migration note: `sqli-sqlite.txt`
carries rows distilled from the lead-staged
`corpus-sources/sqlite-injection.md` (same upstream repository and
license as the rows above, raw file fetched 2026-12-16), so the
existing `PayloadsAllTheThings-LICENSE` blob covers it and no new
license file is required.

The pickle-vocabulary unit (2026-12-16) adds `pickle-file-variant.txt`
under the same existing MIT license blob and adds no license
obligation of its own: like the privilege-fields family, nothing was
imported from an upstream corpus — the three entries are minimal
opcode streams hand-encoded from the Python pickle opcode spec (the
detailed technique family they implement is documented in
PayloadsAllTheThings' Insecure Deserialization page, whose repo's MIT
license blob is already recorded here). The unit also extends the
vocabulary file format with the optional `payload-encoding: esc`
header: a file that declares it stores payload lines as escape text
(`\xNN` hex, `\\`, `\n`, `\r`, `\t`) that is decoded to bytes at
load, so binary wire families stay printable-ASCII on disk while the
bytes the engine sends are exactly the bytes the file names.

## Licenses

- `PayloadsAllTheThings-LICENSE` — MIT License, Copyright (c) 2019
  Swissky. Source: <https://github.com/swisskyrepo/PayloadsAllTheThings/blob/master/LICENSE>,
  license blob sha `a4a1a0d99c164925620ccd865d83e4c88fc5f460`
  (verified 2026-12-15 via GitHub license API, spdx_id MIT).
- `SecLists-LICENSE` — MIT License, Copyright (c) 2016 Daniel
  Miessler. Source: <https://github.com/danielmiessler/SecLists/blob/master/LICENSE>.
  The license text was recorded from the project's published
  standard MIT notice; the license blob sha was recorded during the
  design investigation (2026-12-15) and the corpus file itself is
  lead-supplied (header-recorded sha256
  `ae2ca794fab5b26ad720d047dcaef29736670a294d8c356333635794a2114d0b`).
