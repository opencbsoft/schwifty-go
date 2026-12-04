package schwifty

import "embed"

// dataFS holds the registries the Go code reads (registry.Load): the IBAN and
// bank registries. data/scl_registry is kept in the repository (the sync
// copies it from every schwifty release) but not embedded, as nothing reads
// it yet; TestEmbeddedOnlyWhatLoadReads keeps the two in step.
//
//go:embed data/iban_registry data/bank_registry
var dataFS embed.FS
