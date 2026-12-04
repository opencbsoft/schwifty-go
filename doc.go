// Package schwifty parses and validates IBANs and BICs and looks up their
// banks. It is a Go port of the IBAN, BIC and registry parts of the Python
// library schwifty (https://github.com/mdomke/schwifty); the file
// SCHWIFTY_VERSION of this module records the schwifty release it follows.
//
// # Parity with schwifty
//
// ParseIBAN behaves like schwifty's IBAN(s) and ParseBIC like BIC(s): the
// same input normalisation (Python's \s removed, Python's str.upper), the same
// checks in the same order, the same error messages, components, banks and
// BICs. The tests compare both functions with the results of Python schwifty
// on a corpus of about 35 000 IBANs (every country and bank code, with
// invalid variants) and 17 000 BICs (every BIC of the registry), with no
// differences allowed.
//
// # Errors
//
// The validation errors are named after the Python exceptions that schwifty
// raises (schwifty/exceptions.py): *InvalidLengthError, *InvalidStructureError,
// *InvalidCountryCodeError and *InvalidChecksumDigitsError. Error returns
// schwifty's message unchanged and ErrorType the Python class name, e.g.
// "InvalidChecksumDigits". Use errors.As to tell them apart:
//
//	var e *schwifty.InvalidLengthError
//	if errors.As(err, &e) { ... }
//
// # Encoding
//
// IBAN and BIC implement encoding.TextMarshaler and encoding.TextUnmarshaler:
// they encode as their compact form (a JSON string with encoding/json), and
// decoding parses with ParseIBAN or ParseBIC and returns its error.
//
// # Data
//
// The IBAN and bank registries are schwifty's JSON files, copied unchanged
// from the release wheel on PyPI and embedded with go:embed; they are loaded
// on the first ParseIBAN or ParseBIC that passes the input checks. The SCL
// registry is copied into the repository too, but not embedded, as nothing
// reads it yet.
// A daily job (tools/sync) releases a new patch version when a schwifty
// release changes only data, and opens a pull request when it changes code.
//
// # Not covered
//
// National BBAN checksums (schwifty's validate_bban=True), and generated or
// random IBANs (IBAN.generate, IBAN.random). A public registry API (banks by
// country or bank code) is not offered yet; the registry is reached through
// IBAN.Bank, IBAN.BIC and BIC.Bank.
package schwifty
