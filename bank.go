package schwifty

import (
	"cmp"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/opencbsoft/schwifty-go/internal/registry"
)

// Bank is a bank record of schwifty's registry (schwifty.domain.Bank).
// Absent values are empty strings.
type Bank struct {
	CountryCode string
	// BIC in its canonical form: 8 characters for a primary office.
	BIC       string
	BankCode  string // the national bank code
	Name      string
	ShortName string
}

func publicBank(b registry.Bank) Bank {
	return Bank{
		CountryCode: b.CountryCode,
		BIC:         b.BIC,
		BankCode:    b.BankCode,
		Name:        b.Name,
		ShortName:   b.ShortName,
	}
}

var (
	registryOnce sync.Once
	registryData *registry.Registry
	registryErr  error
)

// loadRegistry loads the embedded registries once. A failure is returned to
// every caller instead of panicking at import time; with the data shipped in
// this module it does not happen.
func loadRegistry() (*registry.Registry, error) {
	registryOnce.Do(func() {
		sub, err := fs.Sub(dataFS, "data")
		if err == nil {
			registryData, err = registry.Load(sub)
		}
		if err != nil {
			registryErr = fmt.Errorf("schwifty: loading the embedded registry: %w", err)
		}
	})
	return registryData, registryErr
}

// statusRank is domain._STATUS_RANK (domain.py:155-161).
var statusRank = map[string]int{
	registry.StatusActive:   2,
	registry.StatusMerged:   1,
	registry.StatusClosed:   0,
	registry.StatusDelisted: 0,
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compareLookupRank compares domain.lookup_rank (domain.py:169-190) of two
// records: the tuple (status rank, has a BIC, the BIC is a primary office's,
// primary, canonical BIC). Registry BICs are already canonical.
func compareLookupRank(a, b registry.Bank) int {
	return cmp.Or(
		cmp.Compare(statusRank[a.Status], statusRank[b.Status]),
		cmp.Compare(boolInt(a.BIC != ""), boolInt(b.BIC != "")),
		cmp.Compare(boolInt(utf8.RuneCountInString(a.BIC) == 8), boolInt(utf8.RuneCountInString(b.BIC) == 8)),
		cmp.Compare(boolInt(a.Primary), boolInt(b.Primary)),
		cmp.Compare(a.BIC, b.BIC),
	)
}

// sortByLookupRank is sorted(banks, key=lookup_rank, reverse=True): best
// ranked first, records of equal rank in their previous order (Python's sort
// is stable also when reversed).
func sortByLookupRank(banks []registry.Bank) {
	slices.SortStableFunc(banks, func(a, b registry.Bank) int { return compareLookupRank(b, a) })
}

// sortByNameAndCode is sorted(banks, key=lambda b: (b.name, b.bank_code))
// (bic.py:382). Go compares strings bytewise, which for UTF-8 is the code
// point order Python uses.
func sortByNameAndCode(banks []registry.Bank) {
	slices.SortStableFunc(banks, func(a, b registry.Bank) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.BankCode, b.BankCode))
	})
}
