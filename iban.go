package schwifty

import (
	"strings"
	"unicode/utf8"

	"github.com/opencbsoft/schwifty-go/internal/pyref"
	"github.com/opencbsoft/schwifty-go/internal/registry"
)

// IBAN is a validated International Bank Account Number (ISO 13616),
// schwifty.IBAN (schwifty/iban.py) as created by IBAN(s), that is with
// validate_bban=False: the national check digits inside the BBAN are not
// verified. Line references in comments point into the files of the schwifty
// release recorded in SCHWIFTY_VERSION.
//
// The zero value is an empty, invalid IBAN: its parts are "", its length 0,
// and it has no bank or BIC.
type IBAN struct{ s string }

// ParseIBAN normalises s as schwifty does (every character that Python's \s
// matches is removed, then the rest is upper-cased with Python's full case
// mapping, common.py:52-53) and validates it like IBAN.validate
// (iban.py:205-263), in this order:
//
//   - the whole value must match [A-Z]{2}\d{2}[A-Z0-9]+, where \d is any
//     Unicode decimal digit as in Python, else *InvalidStructureError
//     "Invalid characters in IBAN <value>";
//   - the country code must have an IBAN specification in the registry, else
//     *InvalidCountryCodeError "Unknown country-code '<cc>'";
//   - the length must be the country's IBAN length, else *InvalidLengthError
//     "Invalid IBAN length";
//   - the BBAN must match the country's BBAN format, else
//     *InvalidStructureError "Invalid BBAN structure: ...";
//   - the check digits must be the ISO 7064 MOD 97-10 check digits of the
//     BBAN, which are never 00, 01 or 99, else *InvalidChecksumDigitsError.
//
// The first call that passes the character check loads the embedded
// registry (about 100 ms). If the registry cannot be loaded, which does not
// happen with the data shipped here, ParseIBAN returns an error of no Python
// type.
func ParseIBAN(s string) (IBAN, error) {
	i := IBAN{pyref.Clean(s)}
	if err := i.validate(); err != nil {
		return IBAN{}, err
	}
	return i, nil
}

// validate is IBAN.validate(validate_bban=False) (iban.py:230-236).
func (i IBAN) validate() error {
	// _validate_characters (iban.py:23, 238-244): fullmatch, so the cleaned
	// value can hold no newline for $ to stop before.
	if !ibanCharacters(i.s) {
		return &InvalidStructureError{schwiftyError{"Invalid characters in IBAN " + i.s}}
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	// _validate_length (iban.py:246-248): self.spec raises InvalidCountryCode
	// first (registry.py:139-145); len() counts code points.
	cc := i.CountryCode()
	spec, ok := reg.Spec(cc)
	if !ok {
		return &InvalidCountryCodeError{schwiftyError{"Unknown country-code '" + cc + "'"}}
	}
	if spec.Length != utf8.RuneCountInString(i.s) {
		return &InvalidLengthError{schwiftyError{"Invalid IBAN length"}}
	}
	// _validate_format (iban.py:250-254): regex.match of ^...$. The character
	// check leaves only ASCII letters and digits in the BBAN, so Go's ASCII \d
	// and $ (end of text only) give Python's result.
	bban := i.BBAN()
	if !spec.BBANRegex.MatchString(bban) {
		return &InvalidStructureError{schwiftyError{
			"Invalid BBAN structure: '" + bban + "' doesn't match '" + spec.BBANSpec + "'"}}
	}
	// _validate_iban_checksum (iban.py:256-263): the computed check digits
	// (02..98, ASCII) must equal the given ones, so non-ASCII digits fail here.
	if mod97CheckDigits(bban+cc) != i.ChecksumDigits() {
		return &InvalidChecksumDigitsError{schwiftyError{"Invalid checksum digits"}}
	}
	return nil
}

// ibanCharacters is _IBAN_STRUCTURE_RE.fullmatch (iban.py:23):
// [A-Z]{2}\d{2}[A-Z0-9]+ with Python's Unicode \d and ASCII classes.
func ibanCharacters(s string) bool {
	n := 0
	for _, r := range s {
		switch {
		case n < 2:
			if r < 'A' || r > 'Z' {
				return false
			}
		case n < 4:
			if !pyref.IsDigit(r) {
				return false
			}
		default:
			if !('A' <= r && r <= 'Z' || '0' <= r && r <= '9') {
				return false
			}
		}
		n++
	}
	return n >= 5
}

// mod97CheckDigits is ISO7064_mod97_10.compute([bban, country_code])
// (checksum/__init__.py:15-29, 81-90): numerify maps 0-9 to 0-9 and A-Z to
// 10-35, the number is multiplied by 100, and the check digits are
// 98 - n % 97 as two digits. s must be ASCII upper-case alphanumeric.
func mod97CheckDigits(s string) string {
	r := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= '9' {
			r = (r*10 + int(c-'0')) % 97
		} else {
			r = (r*100 + int(c-'A') + 10) % 97
		}
	}
	d := 98 - r*100%97
	return string([]byte{byte('0' + d/10), byte('0' + d%10)})
}

// pySlice is Base._get_slice (common.py:46-49) with Python's slice semantics
// on code points: s[start:end] if start < len(s) and end <= len(s), else "".
// Negative indices count from the end; it never panics.
func pySlice(s string, start, end int) string {
	if isASCII(s) {
		from, to, ok := pySliceBounds(len(s), start, end)
		if !ok {
			return ""
		}
		return s[from:to]
	}
	rs := []rune(s)
	from, to, ok := pySliceBounds(len(rs), start, end)
	if !ok {
		return ""
	}
	return string(rs[from:to])
}

func pySliceBounds(n, start, end int) (from, to int, ok bool) {
	if start >= n || end > n {
		return 0, 0, false
	}
	clamp := func(x int) int {
		if x < 0 {
			x += n
		}
		return max(x, 0)
	}
	from, to = clamp(start), clamp(end)
	return from, to, from < to
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Compact returns the normalised IBAN, e.g. "DE89370400440532013000".
func (i IBAN) Compact() string { return i.s }

// String returns the normalised IBAN, as Compact.
func (i IBAN) String() string { return i.s }

// MarshalText implements encoding.TextMarshaler: the IBAN in its compact
// form, as Compact, so that encoding/json writes it as a JSON string such as
// "DE89370400440532013000". The zero IBAN gives "".
func (i IBAN) MarshalText() ([]byte, error) { return []byte(i.s), nil }

// UnmarshalText implements encoding.TextUnmarshaler: text is parsed with
// ParseIBAN, so it is normalised and validated, and ParseIBAN's error is
// returned unchanged (empty text is an error too). On error i is left as it
// was.
func (i *IBAN) UnmarshalText(text []byte) error {
	v, err := ParseIBAN(string(text))
	if err != nil {
		return err
	}
	*i = v
	return nil
}

// Length returns the number of characters of the IBAN.
func (i IBAN) Length() int { return utf8.RuneCountInString(i.s) }

// Formatted returns the IBAN in blocks of 4 characters separated by spaces,
// e.g. "DE89 3704 0044 0532 0130 00" (iban.py:289-292).
func (i IBAN) Formatted() string {
	rs := []rune(i.s)
	var b strings.Builder
	for j := 0; j < len(rs); j += 4 {
		if j > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(string(rs[j:min(j+4, len(rs))]))
	}
	return b.String()
}

// CountryCode returns the ISO 3166 alpha-2 country code, the first 2
// characters (iban.py:355-358).
func (i IBAN) CountryCode() string { return pySlice(i.s, 0, 2) }

// ChecksumDigits returns the 2 check digits, characters 3 and 4
// (iban.py:360-363).
func (i IBAN) ChecksumDigits() string { return pySlice(i.s, 2, 4) }

// BBAN returns the national Basic Bank Account Number, everything after the
// check digits (iban.py:85).
func (i IBAN) BBAN() string { return pySlice(i.s, 4, utf8.RuneCountInString(i.s)) }

// spec returns the IBAN specification of the country, if there is one.
func (i IBAN) spec() (registry.Spec, *registry.Registry, bool) {
	if i.s == "" {
		return registry.Spec{}, nil, false
	}
	reg, err := loadRegistry()
	if err != nil {
		return registry.Spec{}, nil, false
	}
	spec, ok := reg.Spec(i.CountryCode())
	return spec, reg, ok
}

// component is BBAN._get_component (bban.py:338-340): the slice of the BBAN
// at the component's position, "" where the country has none.
func (i IBAN) component(spec registry.Spec, name string) string {
	p := spec.Positions[name] // a missing component is Range(0, 0)
	return pySlice(i.BBAN(), p[0], p[1])
}

func (i IBAN) componentOf(name string) string {
	spec, _, ok := i.spec()
	if !ok {
		return ""
	}
	return i.component(spec, name)
}

// BankCode returns the country specific bank code, or "" if the country's
// BBAN has none (bban.py:396-399).
func (i IBAN) BankCode() string { return i.componentOf(registry.BankCode) }

// BranchCode returns the branch code (or sort code), or "" if the country's
// BBAN has none (bban.py:401-404).
func (i IBAN) BranchCode() string { return i.componentOf(registry.BranchCode) }

// AccountCode returns the domestic account code (bban.py:406-409).
func (i IBAN) AccountCode() string { return i.componentOf(registry.AccountCode) }

// banks returns the registry records of the IBAN's bank, in registry order:
// those of BBAN._bank_lookup_key (bban.py:357-360), the concatenated values
// of the country's BIC lookup components, ["bank_code"] if it lists none.
func (i IBAN) banks() []registry.Bank {
	spec, reg, ok := i.spec()
	if !ok {
		return nil
	}
	lookup := spec.BICLookupComponents
	if len(lookup) == 0 {
		lookup = []string{registry.BankCode}
	}
	var key strings.Builder
	for _, name := range lookup {
		key.WriteString(i.component(spec, name))
	}
	return reg.BanksByCode(i.CountryCode(), key.String())
}

// Bank returns the registry record of the IBAN's bank code, ok false if the
// registry does not know it. The lookup key is made of the country's BIC
// lookup components (bic_lookup_components in the IBAN registry): the bank
// code, followed by the branch code where the registry says so (e.g. SI).
// Where the key has several records, the best ranked is returned:
// max(banks, key=lookup_rank) (bban.py:41-49, domain.py:169-190), so an
// active record before a retired one, then one with a BIC, a primary office
// BIC, the primary record, and the greater BIC; among equal records the first
// in registry order.
func (i IBAN) Bank() (bank Bank, ok bool) {
	banks := i.banks()
	if len(banks) == 0 {
		return Bank{}, false
	}
	best := banks[0]
	for _, b := range banks[1:] {
		if compareLookupRank(b, best) > 0 {
			best = b
		}
	}
	return publicBank(best), true
}

// BIC returns the BIC of the IBAN's bank code, ok false if there is none
// (iban.py:299-308, bban.py:362-371). The lookup key is the one of Bank: the
// country's BIC lookup components, i.e. the bank code, plus the branch code
// where the registry says so (e.g. SI). It is BIC.from_bank_code
// (bic.py:97-190): the BICs of the bank code's records ranked by lookup rank,
// best first, of which the first. If the registry lists no BIC for the bank
// code, or one of its BICs is not valid, schwifty returns None and ok is
// false, even if Bank has a BIC. When ok is true and Bank has a BIC, BIC
// returns that BIC.
func (i IBAN) BIC() (bic BIC, ok bool) {
	banks := i.banks()
	sortByLookupRank(banks)
	var first BIC
	seen := map[string]bool{}
	for _, bank := range banks {
		if bank.BIC == "" || seen[bank.BIC] {
			continue
		}
		seen[bank.BIC] = true
		// cls(bic) for every candidate: an invalid one raises, and bban.bic
		// turns that into None.
		b := BIC{pyref.Clean(bank.BIC)}
		if b.validate() != nil {
			return BIC{}, false
		}
		if first.s == "" {
			first = b
		}
	}
	return first, first.s != ""
}
