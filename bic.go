package schwifty

import (
	"strconv"
	"unicode/utf8"

	"github.com/opencbsoft/schwifty-go/internal/pyref"
	"github.com/opencbsoft/schwifty-go/internal/registry"
)

// BIC is a validated Business Identifier Code (ISO 9362), schwifty.BIC
// (schwifty/bic.py). Line references in comments point into that file of the
// release recorded in SCHWIFTY_VERSION.
//
// The zero value is an empty, invalid BIC: its parts are "" and it has no
// banks.
type BIC struct{ s string }

// ParseBIC normalises s as schwifty does (every character that Python's \s
// matches is removed, then the rest is upper-cased with Python's full case
// mapping, common.py:52-53) and validates it like BIC.validate
// (bic.py:251-287):
//
//   - the length must be 8 or 11 characters, else *InvalidLengthError;
//   - the structure must match [A-Z0-9]{4}[A-Z]{2}[A-Z0-9]{2}([A-Z0-9]{3})?
//     (ISO 9362:2022), else *InvalidStructureError;
//   - the country code must be an ISO 3166-1 alpha-2 code or XK, else
//     *InvalidCountryCodeError.
//
// A BIC does not have to be in the bank registry to be valid; see Bank.
//
// The first call that passes validation loads the embedded registry (about
// 100 ms), so that a broken registry is reported here rather than hidden as
// "no bank" later. ParseBIC then returns an error of no Python type; with the
// data shipped here that does not happen.
func ParseBIC(s string) (BIC, error) {
	b := BIC{pyref.Clean(s)}
	if err := b.validate(); err != nil {
		return BIC{}, err
	}
	if _, err := loadRegistry(); err != nil {
		return BIC{}, err
	}
	return b, nil
}

// validate is BIC.validate without SWIFT compliance (bic.py:271-287).
func (b BIC) validate() error {
	// _validate_length (bic.py:276-278): len() counts code points.
	n := utf8.RuneCountInString(b.s)
	if n != 8 && n != 11 {
		return &InvalidLengthError{schwiftyError{"Invalid length '" + strconv.Itoa(n) + "'"}}
	}
	// _validate_structure with _bic_iso9362_re (bic.py:27, 280-283).
	if !iso9362(b.s) {
		return &InvalidStructureError{schwiftyError{"Invalid structure '" + b.s + "'"}}
	}
	// _validate_country_code (bic.py:30-32, 285-287): pycountry or Kosovo.
	if cc := b.CountryCode(); !pyref.IsAlpha2(cc) && cc != "XK" {
		return &InvalidCountryCodeError{schwiftyError{"Invalid country code '" + cc + "'"}}
	}
	return nil
}

// iso9362 is _bic_iso9362_re.fullmatch for a string of 8 or 11 code points:
// [A-Z0-9]{4}[A-Z]{2}[A-Z0-9]{2}(?:[A-Z0-9]{3})?. The classes are ASCII, so
// any non-ASCII character fails it.
func iso9362(s string) bool {
	if len(s) != 8 && len(s) != 11 {
		return false // a multi-byte character
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		upper := 'A' <= c && c <= 'Z'
		if i == 4 || i == 5 {
			if !upper {
				return false
			}
		} else if !upper && !('0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// slice is Base._get_slice (common.py:46-49). A parsed BIC is ASCII, so byte
// offsets are code point offsets.
func (b BIC) slice(start, end int) string {
	if start < len(b.s) && end <= len(b.s) {
		return b.s[start:end]
	}
	return ""
}

// Compact returns the normalised BIC, e.g. "BTRLRO22".
func (b BIC) Compact() string { return b.s }

// String returns the normalised BIC, as Compact.
func (b BIC) String() string { return b.s }

// MarshalText implements encoding.TextMarshaler: the BIC in its compact form,
// as Compact, so that encoding/json writes it as a JSON string such as
// "BTRLRO22". The zero BIC gives "".
func (b BIC) MarshalText() ([]byte, error) { return []byte(b.s), nil }

// UnmarshalText implements encoding.TextUnmarshaler: text is parsed with
// ParseBIC, so it is normalised and validated, and ParseBIC's error is
// returned unchanged (empty text is an error too). On error b is left as it
// was.
func (b *BIC) UnmarshalText(text []byte) error {
	v, err := ParseBIC(string(text))
	if err != nil {
		return err
	}
	*b = v
	return nil
}

// BankCode returns the business party prefix, the first 4 characters (bic.py:560-562).
func (b BIC) BankCode() string { return b.slice(0, 4) }

// CountryCode returns the ISO 3166 alpha-2 country code (bic.py:565-567).
func (b BIC) CountryCode() string { return b.slice(4, 6) }

// LocationCode returns the 2-character location code (bic.py:570-572).
func (b BIC) LocationCode() string { return b.slice(6, 8) }

// BranchCode returns the 3-character branch code, or "" for an 8-character
// BIC (bic.py:575-577).
func (b BIC) BranchCode() string { return b.slice(8, 11) }

// Formatted returns the bank, country, location and branch codes separated by
// spaces, e.g. "MARK DE F1 100" (bic.py:352-362). For the zero BIC it returns
// the two separators alone, "  ", as schwifty does for an empty BIC.
func (b BIC) Formatted() string {
	f := b.BankCode() + " " + b.CountryCode() + " " + b.LocationCode()
	if br := b.BranchCode(); br != "" {
		f += " " + br
	}
	return f
}

// banks is BIC.banks (bic.py:365-384): the registry records of the BIC,
// sorted by (name, bank code) and then, stably, by lookup rank, best first.
// BTRLRO22 and BTRLRO22XXX find the same records.
func (b BIC) banks() []registry.Bank {
	if b.s == "" {
		return nil
	}
	reg, err := loadRegistry()
	if err != nil {
		return nil
	}
	banks := reg.BanksByBIC(b.s)
	sortByNameAndCode(banks)
	sortByLookupRank(banks)
	return banks
}

// rankedBanks is BIC._ranked_banks (bic.py:386-394): a branch BIC that the
// registry does not list falls back to the BIC of its institution.
func (b BIC) rankedBanks() []registry.Bank {
	banks := b.banks()
	if len(banks) == 0 && b.BranchCode() != "" {
		banks = BIC{b.s[:8]}.banks()
	}
	return banks
}

// lookupValues is BIC._lookup_values (bic.py:396-399): the non-empty values
// of the ranked records, without duplicates, in rank order.
func (b BIC) lookupValues(get func(registry.Bank) string) []string {
	var out []string
	seen := map[string]bool{}
	for _, bank := range b.rankedBanks() {
		if v := get(bank); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Bank returns the best ranked registry record of the BIC, the institution
// that services it today as far as the registry knows (bic.py:401-417). For a
// branch BIC that the registry does not list, it is the record of the
// institution of the first 8 characters. ok is false if there is none.
func (b BIC) Bank() (bank Bank, ok bool) {
	banks := b.rankedBanks()
	if len(banks) == 0 {
		return Bank{}, false
	}
	return publicBank(banks[0]), true
}

// BankNames returns the names of the banks of the BIC, best ranked first and
// without duplicates (bic.py:459-469), or nil.
func (b BIC) BankNames() []string {
	return b.lookupValues(func(bank registry.Bank) string { return bank.Name })
}

// BankShortNames returns the short names of the banks of the BIC, best ranked
// first and without duplicates (bic.py:471-481), or nil.
func (b BIC) BankShortNames() []string {
	return b.lookupValues(func(bank registry.Bank) string { return bank.ShortName })
}
