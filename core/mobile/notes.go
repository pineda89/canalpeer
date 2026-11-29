package mobile

import (
	"runtime"
	"strings"

	"canalpeer.com/core/changelog"
)

// Notes is what changed in version, one item per line, in Spanish for "es" and
// English otherwise, with only this platform's items (Android's or the
// iPhone's); empty for a version with no entry. The app shows it after an update.
func Notes(version, lang string) string {
	platform := "android"
	if runtime.GOOS == "ios" {
		platform = "ios"
	}
	return strings.Join(changelog.Notes(version, lang, platform), "\n")
}
