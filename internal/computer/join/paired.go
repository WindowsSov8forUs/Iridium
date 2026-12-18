package join

import (
	"bytes"
	"os"
	"path/filepath"
)

// fileURL, in a join's state directory, is the Iridium's address (its key is lossy: host-port).
const fileURL = "url"

// keepURL writes the Iridium's address into the join's state directory.
func (o *Options) keepURL() {
	p := filepath.Join(o.stateDir(), fileURL)
	if b, err := os.ReadFile(p); err == nil && string(bytes.TrimSpace(b)) == o.URL {
		return
	}
	_ = os.WriteFile(p, []byte(o.URL+"\n"), 0o600)
}

// KeyOf is the key an address (Address's) is kept by.
func KeyOf(address string) string { return (&Options{URL: address}).key() }
