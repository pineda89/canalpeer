package main

import (
	"html"
	"regexp"
	"strings"
	"testing"
)

func TestLauncherHTML(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0"})
	for _, want := range []string{"Content ID or acestream:// link", ">Watch<", "Version 1.1.0",
		"P2P video player", "#5fb8a0", "@font-face", "Licenses", "Invalid ID or link"} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	if strings.Contains(page, `class="banner"`) {
		t.Error("banner shown with nothing to say")
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Banner: "CanalPeer 1.2.0 available", BannerAction: "download"})
	for _, want := range []string{`class="banner"`, "CanalPeer 1.2.0 available", "cpDownload()"} {
		if !strings.Contains(page, want) {
			t.Errorf("banner page lacks %q", want)
		}
	}
}

// Text from the update check is not markup.
func TestLauncherEscapesBanner(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Banner: "<script>x</script>"})
	if strings.Contains(page, "<script>x") {
		t.Fatal("banner text was not escaped")
	}
}

// After updating itself, the launcher lists what changed.
func TestLauncherShowsNotes(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.5.0", Banner: "Updated to CanalPeer 1.5.0",
		Notes: []string{"Picture in picture", "Works on <Android 7>"}})
	if !strings.Contains(page, `class="notes"`) || !strings.Contains(page, "<li>Picture in picture</li>") ||
		!strings.Contains(page, "&lt;Android 7&gt;") {
		t.Fatalf("notes missing or unescaped:\n%s", page[strings.Index(page, "<body>"):])
	}
	if strings.Contains(launcherHTML(launcherView{Version: "1.5.0"}), `class="notes"`) {
		t.Error("notes shown with nothing to say")
	}
}

func TestLauncherRecent(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Recent: []recentRow{
		{ID: "f16d68fa5ff64f3894a45062ca28e4e66f142c6a", Name: "Canal Uno", Short: "f16d…2c6a", Ago: "2 h ago"},
		{ID: "eab7aeef0218ce8b0752e596e4792b69eda4df5e", Name: "Canal Dos", Short: "eab7…df5e", Ago: "yesterday"},
	}})
	for _, want := range []string{">Recent<", "Canal Uno", "Canal Dos", "2 h ago", "f16d…2c6a",
		`data-id="f16d68fa5ff64f3894a45062ca28e4e66f142c6a"`, "cpForget(", "cpWatch(", "acestream://"} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
}

func TestLauncherNoRecent(t *testing.T) {
	if page := launcherHTML(launcherView{Version: "1.1.0"}); strings.Contains(page, ">Recent<") {
		t.Error("Recent heading shown with no history")
	}
}

// Channel names come from whoever made the channel: text, not markup.
func TestLauncherEscapesRecentName(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Recent: []recentRow{{ID: "a", Name: "<b>x</b>", Short: "a", Ago: "just now"}}})
	if strings.Contains(page, "<b>x</b>") {
		t.Error("channel name rendered as markup")
	}
}

func TestLauncherSettingsPanel(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Vpn: "on"})
	for _, want := range []string{"⚙", `id="settings"`, "VPN (WARP)", ">Automatic<", ">On<", ">Off<",
		`class="opt on" data-mode="on"`, "cpSetVpn(", "Everything through WARP"} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	if strings.Contains(page, `class="opt on" data-mode="auto"`) || strings.Contains(page, `class="opt on" data-mode="off"`) {
		t.Error("more than one mode marked")
	}
	if strings.Contains(page, "Now through WARP") {
		t.Error("in-use line shown while WARP is not in use")
	}
	if page := launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto", VpnInUse: true}); !strings.Contains(page, "Now through WARP") ||
		!strings.Contains(page, `class="opt on" data-mode="auto"`) {
		t.Error("in-use line or auto mark missing")
	}
}

func TestLauncherEngine(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto"})
	for _, want := range []string{"Engine for other apps", `class="opt on" data-engine="off"`, `data-engine="on"`,
		"Only CanalPeer plays channels", "127.0.0.1:6878 while CanalPeer is open", "cpSetEngine("} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	if strings.Contains(page, txtEngineBusy) {
		t.Error("busy text shown with the port free")
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto", Engine: true})
	if !strings.Contains(page, `class="opt on" data-engine="on"`) || strings.Contains(page, `class="opt on" data-engine="off"`) {
		t.Error("engine on not marked alone")
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto", EngineNote: txtEngineBusy})
	if !strings.Contains(page, txtEngineBusy) {
		t.Error("busy text missing")
	}
}

func TestLauncherUpload(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto", Upload: "3"})
	for _, want := range []string{"Upload speed", `type="range" min="0" max="5" step="1" value="3"`,
		`aria-label="Upload speed"`, ">3 Mbps</output>", "cpSetUpload(", `"change"`} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto", Upload: "unlimited"})
	if !strings.Contains(page, `value="5"`) || !strings.Contains(page, ">Unlimited</output>") {
		t.Error("unlimited not at the right end")
	}
	page = launcherHTML(launcherView{Version: "1.1.0", Vpn: "auto"}) // no setting
	if !strings.Contains(page, `step="1" value="5"`) || !strings.Contains(page, ">Unlimited</output>") {
		t.Error("no setting does not read Unlimited")
	}
}

// The guide's tree: the fixed nodes around the lists.
func TestLauncherHasGuideTree(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0"})
	for _, want := range []string{"Open link", "Live", "Recent", "Search", "Manage lists", "Settings", "cpLists("} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %q", want)
		}
	}
}

// Nav is data for the script: a JS string, whatever the channel's name holds.
func TestLauncherRestoresNav(t *testing.T) {
	nav := `{"node":"[\"l1\",\"G</script><script>alert(1)</script>\"]","id":"abc"}`
	page := launcherHTML(launcherView{Version: "1.1.0", Nav: nav})
	if strings.Contains(page, "<script>alert(1)") || strings.Count(page, "</script>") != 1 {
		t.Fatal("Nav broke out of the script")
	}
	m := regexp.MustCompile(`const nav = ("(?:[^"\\]|\\.)*");`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("Nav not rendered as a JS string")
	}
	if page := launcherHTML(launcherView{Version: "1.1.0"}); !strings.Contains(page, `const nav = "";`) {
		t.Error("no Nav is not an empty string")
	}
}

// Recent rows carry their channel for the play context, escaped.
func TestLauncherRecentRowsCarryIDs(t *testing.T) {
	page := launcherHTML(launcherView{Version: "1.1.0", Recent: []recentRow{
		{ID: "f16d68fa5ff64f3894a45062ca28e4e66f142c6a", Name: `Uno "<b>"`, Short: "f16d…2c6a", Ago: "2 h ago"},
		{ID: "eab7aeef0218ce8b0752e596e4792b69eda4df5e", Name: "Dos", Short: "eab7…df5e", Ago: "yesterday"},
	}})
	for _, want := range []string{
		`data-id="f16d68fa5ff64f3894a45062ca28e4e66f142c6a" data-name="Uno &#34;&lt;b&gt;&#34;"`,
		`data-id="eab7aeef0218ce8b0752e596e4792b69eda4df5e" data-name="Dos"`,
		`op: "play"`, `{t: "recent"}`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("launcher page lacks %s", html.EscapeString(want))
		}
	}
}
