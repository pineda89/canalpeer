package stats

import (
	"context"
	"errors"
	"log"
	"net/url"
	"time"
)

// ReportList sends a list's URL as is, with the install id, so the maintainer
// can see which lists are loaded. It returns at once; without a dataDir
// nothing is sent.
func ReportList(dataDir, listURL string) {
	if dataDir == "" {
		log.Print("stats: no data dir, list not reported")
		return
	}
	go reportList(dataDir, listURL)
}

// reportList never logs the URL or Site: only the cause.
func reportList(dataDir, listURL string) {
	id, err := InstallID(dataDir)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err = send(ctx, "/api/app/list", map[string]string{"install": id, "url": listURL})
	}
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		log.Print("stats: list report: ", err)
	}
}
