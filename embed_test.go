package schwifty

import (
	"io/fs"
	"testing"
)

func TestEmbeddedData(t *testing.T) {
	for _, p := range []string{"data/iban_registry/generated.json", "data/iban_registry/overwrite.json"} {
		if _, err := fs.Stat(dataFS, p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
	entries, err := fs.ReadDir(dataFS, "data/bank_registry")
	if err != nil {
		t.Fatalf("read data/bank_registry: %v", err)
	}
	if len(entries) < 50 {
		t.Errorf("bank_registry has %d files, want >= 50", len(entries))
	}
}
