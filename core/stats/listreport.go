package stats

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"
)

// ReportList sends a list's URL as is, with the install id, so the maintainer
// can see which lists are loaded. It blocks; without a dataDir nothing is
// sent. A nil error means the list needs no resend: the server took it, or
// answered that it never will (a 4xx other than 429).
func ReportList(dataDir, listURL string) error {
	if dataDir == "" {
		log.Print("stats: no data dir, list not reported")
		return errors.New("no data dir")
	}
	return reportList(dataDir, listURL)
}

// reportList never logs the URL or Site: only the cause.
func reportList(dataDir, listURL string) error {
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
	var answered *httpStatus
	if errors.As(err, &answered) && answered.code < 500 && answered.code != http.StatusTooManyRequests {
		return nil
	}
	return err
}
