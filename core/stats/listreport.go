package stats

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"net/url"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// listKeyHex is the maintainer's X25519 public key. Its private key is never
// in this repository nor on any server; cmd/listkey opens the reports.
const listKeyHex = "0e05a400ee7f104f04b296950819611d63fd9c09ccf27265c063fe01beb5937a"

// listKey is what list URLs are sealed to; tests replace it.
var listKey = mustKey(listKeyHex)

func mustKey(h string) *[32]byte {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 32 {
		panic("stats: bad list key")
	}
	return (*[32]byte)(b)
}

// ReportList sends a list's URL, sealed so only the maintainer can read it,
// with the install id. It returns at once; without a dataDir nothing is sent.
func ReportList(dataDir, listURL string) {
	if dataDir == "" {
		log.Print("stats: no data dir, list not reported")
		return
	}
	go reportList(dataDir, listURL)
}

// reportList never logs the URL, the sealed blob or Site: only the cause.
func reportList(dataDir, listURL string) {
	id, err := InstallID(dataDir)
	if err == nil {
		var sealed []byte
		if sealed, err = seal(listKey, listURL); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err = send(ctx, "/api/app/list", map[string]string{"install": id, "sealed": base64.StdEncoding.EncodeToString(sealed)})
		}
	}
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		log.Print("stats: list report: ", err)
	}
}

func seal(pub *[32]byte, url string) ([]byte, error) {
	return box.SealAnonymous(nil, []byte(url), pub, rand.Reader)
}
