package lists

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MaxLogoBytes is the largest channel logo downloaded.
const MaxLogoBytes = 512 << 10

// failedLogos remembers, for the process, the logos that are gone for good (a 4xx,
// too big, a bad link), so a dead logo is asked for once. Offline, a server error,
// 408 or 429 is not remembered: the next request tries again.
var failedLogos sync.Map // url -> error

// Logo returns the image at url, from <cacheDir>/logos when it was fetched
// before. Like list downloads, its errors are codes without the URL.
func Logo(ctx context.Context, cacheDir, url string) ([]byte, error) {
	h := sha256.Sum256([]byte(url))
	dir := filepath.Join(cacheDir, "logos")
	path := filepath.Join(dir, hex.EncodeToString(h[:]))
	if b, err := os.ReadFile(path); err == nil {
		return b, nil
	}
	if err, ok := failedLogos.Load(url); ok {
		return nil, err.(error)
	}
	b, err := get(ctx, url, MaxLogoBytes, false)
	if err != nil {
		if ctx.Err() == nil && permanent(err) { // a cancelled request says nothing about the logo
			failedLogos.Store(url, err)
		}
		return nil, err
	}
	// Written whole then renamed, so a concurrent reader never sees half a logo.
	if os.MkdirAll(dir, 0o755) == nil {
		if f, err := os.CreateTemp(dir, ".tmp-*"); err == nil {
			_, werr := f.Write(b)
			if f.Close() != nil || werr != nil || os.Rename(f.Name(), path) != nil {
				os.Remove(f.Name())
			}
		}
	}
	return b, nil
}

func permanent(err error) bool {
	c := err.Error()
	return err != errUnreachable && !strings.HasPrefix(c, "http_5") && c != "http_408" && c != "http_429"
}
