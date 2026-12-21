package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"html/template"
	"slices"
)

// uploadLabels name uploadLevels on the slider, in the same order.
var uploadLabels = []string{"None", "0.5 Mbps", "1 Mbps", "3 Mbps", "5 Mbps", "Unlimited"}

//go:embed launcher.html
var launcherPage string

//go:embed mark.svg
var markSVG string

//go:embed fonts/Outfit-Regular.ttf
var fontRegular []byte

//go:embed fonts/Outfit-SemiBold.ttf
var fontSemiBold []byte

//go:embed fonts/Outfit-Bold.ttf
var fontBold []byte

var launcherTmpl = template.Must(template.New("launcher").Parse(launcherPage))

// launcherView is what the launcher shows besides its fixed content.
type launcherView struct {
	Version      string
	Banner       string      // update line; empty hides it
	BannerAction string      // "download": the viewer fetches the update themselves
	Notes        []string    // what changed, right after updating itself
	Recent       []recentRow // the channels played here, newest first
	Vpn          string      // the WARP mode chosen: "auto", "on" or "off"
	VpnInUse     bool        // connections go through WARP right now
	Engine       bool        // the engine for other apps is on
	EngineNote   string      // why it is off against the viewer's wish; empty hides it
	Upload       string      // the upload limit chosen, one of uploadLevels
	Nav          string      // zapContext.nav(): the guide opens on the playing channel; "" opens the start pane
	Mini         bool        // a channel chosen in the guide plays in the mini first
}

// launcherHTML is the whole launcher page: fonts and mark inline, so it shows
// without network and from any web view.
func launcherHTML(v launcherView) string {
	up := slices.Index(uploadLevels, v.Upload)
	if up < 0 {
		up = len(uploadLevels) - 1 // unlimited
	}
	var b bytes.Buffer
	launcherTmpl.Execute(&b, struct {
		launcherView
		Mark                                template.HTML
		FontRegular, FontSemiBold, FontBold string
		UploadIndex                         int
		UploadLevels, UploadLabels          []string
	}{v, template.HTML(markSVG),
		base64.StdEncoding.EncodeToString(fontRegular),
		base64.StdEncoding.EncodeToString(fontSemiBold),
		base64.StdEncoding.EncodeToString(fontBold),
		up, uploadLevels, uploadLabels})
	return b.String()
}
