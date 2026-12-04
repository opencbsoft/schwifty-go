# schwifty-go

A Go port of the IBAN/BIC/registry parts of the Python library
[schwifty](https://github.com/mdomke/schwifty).

## Scope

- IBAN parsing, validation, components (bank, branch and account code), bank
  and BIC lookup (available)
- BIC parsing, validation and bank lookup (available)
- A public bank registry API, e.g. banks by country or bank code (planned;
  the registry is only reachable through IBAN and BIC today)

Not covered: national BBAN checksums (schwifty's `validate_bban=True`),
IBAN/BBAN generation and random IBANs.

## IBAN

```go
import (
	"fmt"

	schwifty "github.com/opencbsoft/schwifty-go"
)

iban, err := schwifty.ParseIBAN("de89 3704 0044 0532 0130 00")
if err != nil {
	// err.Error() is schwifty's message, e.g. "Invalid checksum digits";
	// schwifty.ErrorType(err) the Python exception name, e.g. "InvalidChecksumDigits".
	return err
}
iban.Compact()     // "DE89370400440532013000"
iban.Formatted()   // "DE89 3704 0044 0532 0130 00"
iban.CountryCode() // "DE"
iban.BBAN()        // "370400440532013000"
iban.BankCode()    // "37040044"
iban.AccountCode() // "0532013000"
if bank, ok := iban.Bank(); ok {
	fmt.Println(bank.Name) // "Commerzbank"
}
if bic, ok := iban.BIC(); ok {
	fmt.Println(bic) // "COBADEFF"
}
```

Validation is that of `IBAN(s)` in schwifty, in its order: characters, country
code, length, BBAN format, ISO 7064 check digits. Where a bank code has several
registry records, `Bank()` and `BIC()` pick the best ranked one as schwifty
does (active before retired, then the institution's primary office).

## BIC

```go
import (
	"fmt"

	schwifty "github.com/opencbsoft/schwifty-go"
)

bic, err := schwifty.ParseBIC("btrl ro22")
if err != nil {
	// err.Error() is schwifty's message, e.g. "Invalid length '7'";
	// schwifty.ErrorType(err) the Python exception name, e.g. "InvalidLength".
	return err
}
bic.Compact()      // "BTRLRO22"
bic.Formatted()    // "BTRL RO 22"
bic.CountryCode()  // "RO"
bic.BankCode()     // "BTRL"
bic.LocationCode() // "22"
bic.BranchCode()   // ""
if bank, ok := bic.Bank(); ok {
	fmt.Println(bank.Name) // "Banca Transilvania SA"
}
bic.BankNames() // ["Banca Transilvania SA"], best ranked first
```

Input is normalised as in schwifty: every character that Python's `\s`
matches is removed and the rest upper-cased with Python's case mapping. Results
are checked against Python schwifty (`testdata/parity.json.gz`): every BIC of
the registry, and IBANs of every country and bank code with invalid variants.

The first `ParseIBAN` or `ParseBIC` that passes the input checks loads the
embedded registry (about 100 ms); later calls do not.

## JSON and text encoding

`IBAN` and `BIC` implement `encoding.TextMarshaler` and
`encoding.TextUnmarshaler`, so `encoding/json` (and other text-based encoders)
write them as strings in their compact form and read them back through
`ParseIBAN`/`ParseBIC`:

```go
type Account struct {
	IBAN schwifty.IBAN `json:"iban"`
	BIC  schwifty.BIC  `json:"bic"`
}
// json.Marshal: {"iban":"DE89370400440532013000","bic":"COBADEFF"}
// json.Unmarshal normalises and validates; an invalid value (or "") fails
// with the parse error, e.g. *schwifty.InvalidChecksumDigitsError.
```

## Data provenance

The registry data in `data/` is copied unchanged from the schwifty release
recorded in `SCHWIFTY_VERSION`. The IBAN and bank registries are embedded into
the package with `go:embed`; `data/scl_registry` is kept for later use but not
embedded, so it adds nothing to your binary.

The Python behaviour that results depend on (`str.upper`, the characters of
`\s` and `\d`, pycountry's country codes) is generated into `internal/pyref/tables.go`
by `tools/pyref/gen.sh`. It and the corpus generator `tools/parity/gen.sh` use
the Python and pycountry versions pinned in `tools/pins.env`; the corpus records
them and `TestParityPins` checks that the tables and the corpus agree.

## Sync with schwifty

The `sync` workflow runs `tools/sync/sync.sh` daily (and on demand) in two
jobs, so that the code it downloads from PyPI never runs next to a write
token:

- `prepare` (read-only token, no credentials kept in the checkout) looks for
  the newest final schwifty release on PyPI that is not yanked. If it is newer
  than `SCHWIFTY_VERSION`, it downloads and verifies both wheels
  (`tools/sync/fetch.sh`), replaces `data/`, regenerates the corpus and the
  reference tables, runs the tests and uploads the result as an artifact: a
  patch, the pull request body and a small metadata file (kind, version, base
  commit).
- `publish` (write token) runs no Python and nothing downloaded. It treats the
  artifact as untrusted: the version must look like `YYYY.M.N` and be newer,
  the base commit must be the checked out `main`, and the patch may only
  change regular files under `data/*_registry/`, the corpus,
  `SCHWIFTY_VERSION` and, for a code change, `internal/pyref/tables.go`. Then:
  - only data changed and the tests pass (`publish` runs them again on the
    patched tree): it commits on `main`, tags the next patch version and
    creates a GitHub release;
  - any `.py` file of the package changed (`checksum/` included), the
    reference tables changed, or the tests failed: it pushes
    `sync/schwifty-<version>` and opens a pull request labelled `needs-port`
    with the changed files and the diff. A human ports the change, merges it
    and tags the release.

Each run also creates the GitHub release of any of the newest stable tags
(`vX.Y.Z`; pre-release tags are ignored) that lacks one, e.g. after a failed
`gh release create`.

If a `needs-port` pull request is closed without merging, the next run opens a
new one from its branch; to make the sync rebuild the branch from the current
`main` instead, delete the branch `sync/schwifty-<version>`.

Pre-releases and yanked releases on PyPI are skipped. If the release in
`SCHWIFTY_VERSION` itself is yanked, the run logs a warning and keeps its data
until schwifty publishes a newer release; any other lower version on PyPI
fails the workflow, as does a wheel without one of the registry directories.
A new Python or pycountry pin is a human decision and is never made by the
sync. `tools/sync/sync_test.sh` tests the script offline (`bash
tools/sync/sync.sh` with no arguments runs both halves locally).

Things GitHub does not tell you:

- **CI does not run on the sync's own commits.** Pushes and pull requests made
  with the workflow's `GITHUB_TOKEN` do not trigger other workflows, so the
  data release commit, its tag and the `needs-port` pull request show no `ci`
  checks. The sync runs the test suite itself before it publishes anything
  (`prepare`, and `publish` again for a release); push to a `needs-port`
  branch to get `ci` on its pull request.
- **Scheduled workflows stop after 60 days without activity.** In a public
  repository GitHub disables scheduled workflows when the repository has had
  no activity for 60 days, which a quiet schwifty can cause. GitHub sends an
  e-mail before it does; re-enable the sync with `gh workflow enable sync.yml`
  (or the "Enable workflow" button on the Actions tab), and check it with
  `gh workflow list`.

## License

MIT. Includes schwifty's copyright notice; see `LICENSE`. `NOTICE` lists the
third-party material:

- [schwifty](https://github.com/mdomke/schwifty) (MIT): the ported code and
  the registry data in `data/`, copied unchanged from its release wheel;
- [pycountry](https://github.com/pycountry/pycountry) (LGPL-2.1; its data
  comes from Debian's iso-codes): used only at generation time, never linked.
  The country-code list in `internal/pyref/tables.go` is generated data taken
  from it;
- the [Unicode Character Database](https://www.unicode.org/ucd/) (Unicode
  License v3): the case mappings and the `\s`/`\d` tables in
  `internal/pyref/tables.go` are generated data from the Unicode database of
  the pinned Python version.
