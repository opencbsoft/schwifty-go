package schwifty

import (
	"io/fs"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/opencbsoft/schwifty-go/internal/registry"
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

// recordFS records the regular files opened through it.
type recordFS struct {
	fs.FS
	mu     sync.Mutex
	opened map[string]bool
}

func (r *recordFS) Open(name string) (fs.File, error) {
	f, err := r.FS.Open(name)
	if err == nil {
		if st, serr := f.Stat(); serr == nil && !st.IsDir() {
			r.mu.Lock()
			r.opened[name] = true
			r.mu.Unlock()
		}
	}
	return f, err
}

// TestEmbeddedOnlyWhatLoadReads keeps data the Go code never reads (such as
// data/scl_registry, kept in the repository for the sync and later use) out
// of every consumer's binary: each embedded file must be read by
// registry.Load.
func TestEmbeddedOnlyWhatLoadReads(t *testing.T) {
	sub, err := fs.Sub(dataFS, "data")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordFS{FS: sub, opened: map[string]bool{}}
	if _, err := registry.Load(rec); err != nil {
		t.Fatal(err)
	}
	var embedded, unread []string
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		embedded = append(embedded, p)
		if !rec.opened[p] {
			unread = append(unread, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(unread)
	if len(unread) > 0 {
		t.Errorf("%d embedded files are never read by registry.Load: %s", len(unread), strings.Join(unread, ", "))
	}
	if len(embedded) < 50 {
		t.Errorf("only %d embedded files", len(embedded))
	}
}
