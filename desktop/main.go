// Command canalpeer is the CanalPeer desktop player: the shared core joins the
// swarm on this machine and a bundled mpv shows the stream.
package main

import (
	"canalpeer.com/core/changelog"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"canalpeer.com/core/mobile"
)

// version is the repo's VERSION, shared by every app; set at build with
// -ldflags "-X main.version=…" (scripts/package-desktop.sh).
var version = "0.0.0"

// guideZap is where in the guide the playing channel was chosen.
var guideZap zapContext

// playerZap is &guideZap when there is a launcher to go back to: mpv zaps and
// opens the guide only then.
var playerZap *zapContext

func main() {
	runMain(func() { os.Exit(app()) })
}

func app() int {
	// Windows starts a new process per clicked link: hand it to the open window.
	instance := instancePath()
	handed, primary, err := claimInstance(instance)
	if err == nil && !primary {
		if l := linkArg(); l != "" {
			sendToPrimary(instance, l)
		}
		return 0
	}
	data := dataDir()
	bin, err := mpvBinary(data)
	if err != nil {
		alert("CanalPeer could not prepare its player.\n\n" + err.Error())
		return 1
	}
	if err := preflight(bin); err != nil {
		alert(err.Error())
		return 1
	}
	if exe, err := os.Executable(); err == nil {
		ensureRegistered(exe, data)
	}
	logf, _ := os.OpenFile(filepath.Join(data, "canalpeer.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	log.SetOutput(logf)

	conf, script := filepath.Join(data, "input.conf"), filepath.Join(data, "controls.lua")
	for path, b := range map[string][]byte{conf: inputConf, script: controlsLua} {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			log.Print(err)
			return 1
		}
	}
	// The route first: the update check and Sync already go through WARP when it is on.
	settings := loadSettings(data)
	mobile.SetVpn(settings.Vpn, data)
	mobile.SetUpload(settings.Upload)
	// The engine for other apps lives as long as the app.
	engine := &engineSwitch{dir: data, stop: mobile.StopEngine, start: func() error {
		return mobile.StartEngine(&mobile.Options{CacheDir: data, DataDir: data})
	}}
	engine.resume()
	defer engine.stop()
	if version != "0.0.0" { // a development build is not an install
		mobile.ReportOpen(map[string]string{"darwin": "mac", "windows": "windows", "linux": "linux"}[runtime.GOOS], version, settings.Vpn, data)
	}
	mobile.Sync(data)
	up := &appUpdate{}

	// Silent self-update: download and stage now, swap in when the app ends.
	target, canUpdate := selfUpdateTarget(runtime.GOOS)
	if canUpdate && runtime.GOOS != "darwin" {
		cleanupOldExe(target)
	}
	if runtime.GOOS == "windows" {
		if exe, err := os.Executable(); err == nil {
			removeLegacyMpv(filepath.Dir(exe)) // 1.0.x kept mpv next to the exe; this one carries it
		}
	}
	var notes []string // what changed, on the launcher after updating itself; the UI is English
	if b, err := os.ReadFile(filepath.Join(data, "updated-to")); err == nil {
		os.Remove(filepath.Join(data, "updated-to"))
		up.set(offer{text: "Updated to CanalPeer " + strings.TrimSpace(string(b))})
		notes = changelog.Notes(version, "en", "desktop")
	}
	go func() {
		v, urls, sig, ok := checkForUpdate(version)
		if !ok {
			return
		}
		if !canUpdate || applyFailed(data, v) {
			up.set(offer{fmt.Sprintf("CanalPeer %s available · U to download", v), urls[0], v})
			return
		}
		s, err := prepareUpdate(v, urls, sig, filepath.Join(data, "update", "next"), runtime.GOOS)
		if err != nil {
			log.Print("update: ", err)
			return
		}
		up.stage(s)
	}()

	links := make(chan string, 8)
	for _, ch := range []<-chan string{urlEvents(), handed} {
		go func() {
			for u := range ch {
				links <- u
			}
		}()
	}
	first := linkArg()
	if runtime.GOOS == "darwin" {
		// A link that started the app arrives as an Apple Event just after launch:
		// wait for it, so the launcher is not shown on the way to the player.
		select {
		case first = <-links:
		case <-time.After(700 * time.Millisecond):
		}
	}
	play := func(link string, links <-chan string) ending {
		guideZap.keepFor(link) // a link typed or from outside has no place in the guide
		return playOnce(bin, link, links, conf, script, data, version, up)
	}
	var launch launchFunc
	var mini *stage // the guide's mini video; nil where windows cannot be placed
	if miniAvailable() {
		mini = &stage{start: startMini(bin, conf, script, data), frame: launcherFrame, focusLauncher: focusLauncher,
			refocus: runtime.GOOS != "darwin"} // macOS: --focus-on=never
	}
	if open := webViewOpener(data); open != nil {
		view := func() launcherView {
			text, url := up.banner()
			v := launcherView{Version: version, Banner: text}
			if url == "" && up.staged() == nil { // the "Updated to" line, not a newer release
				v.Notes = notes
			}
			if url != "" {
				v.BannerAction = "download"
			}
			v.Recent = recentRows(mobile.History(data), time.Now())
			s := loadSettings(data)
			v.Vpn, v.VpnInUse = s.Vpn, mobile.VpnInUse()
			v.Engine, v.EngineNote = s.Engine, engine.note()
			v.Upload = s.Upload
			v.Nav = guideZap.nav()
			v.Mini = mini != nil
			return v
		}
		download := func() {
			if _, url := up.banner(); url != "" {
				openInBrowser(url)
			}
		}
		// The notice ships next to the player (Windows) or in the bundle's Resources (macOS).
		notices := filepath.Join(filepath.Dir(bin), "THIRD-PARTY-NOTICES.txt")
		if runtime.GOOS == "darwin" {
			notices = filepath.Join(filepath.Dir(bin), "..", "..", "..", "THIRD-PARTY-NOTICES.txt")
		}
		if exe, err := os.Executable(); err == nil && runtime.GOOS == "linux" { // mpv is the system's; the notice is in the tarball
			notices = filepath.Join(filepath.Dir(exe), "THIRD-PARTY-NOTICES.txt")
		}
		forget := func(id string) { mobile.Forget(data, id) }
		setVpn := func(mode string) {
			saveVpn(data, mode)
			mobile.SetVpn(mode, data)
		}
		launch = makeLaunch(open, view, download, func() { openInBrowser(notices) }, forget, setVpn,
			func(mode string) string { return engine.set(mode == "on") },
			func(level string) {
				saveUpload(data, level)
				mobile.SetUpload(level)
			},
			func(req string) string {
				if mini != nil {
					if out, ok := mini.op(&guideZap, req); ok {
						return out
					}
				}
				return listsOp(data, &guideZap, req)
			})
		if mini != nil {
			inner := launch
			launch = func(links <-chan string) (string, bool) {
				defer mini.stop() // the launcher is gone: so is its mini
				return inner(links)
			}
		}
		playerZap = &guideZap
	}
	runFlow(first, links, launch, play)
	if s := up.staged(); s != nil {
		if err := applyUpdate(s, target, data, runtime.GOOS); err != nil {
			log.Print("update: ", err)
		}
	}
	return 0
}

// playOnce runs one mpv window for link until it ends, and says how it ended.
func playOnce(bin, link string, links <-chan string, conf, script, data, version string, up *appUpdate) ending {
	ipc := ipcPath(bin)
	defer os.Remove(ipc) // mpv killed leaves its socket behind
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // mpv must not outlive its viewing
	m, cmd, exited, err := startMpv(ctx, bin, mpvArgs(ipc, conf, script), ipc)
	if err != nil {
		log.Print("mpv: ", err)
		alert("CanalPeer could not start its player.\n\n" + err.Error())
		return endQuit
	}
	release := killOnExit(func() { cmd.Process.Kill() })
	defer release()
	p := appPlayer(m, data)
	up.attach(p)
	defer up.attach(nil)
	if link != "" {
		p.play(link)
	}
	done := make(chan struct{})
	go func() {
		p.run(ctx)
		close(done)
	}()
	// ponytail: a link arriving in the instant mpv exits is lost; clicking it again plays it.
	for running := true; running; {
		select {
		case l := <-links:
			p.play(l)
		case <-done:
			running = false
		}
	}
	m.close()
	<-exited
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == mpvBackCode {
		return endBack
	}
	return endQuit
}

// appPlayer is the player for one mpv, on the core of this app.
func appPlayer(m mpvCtl, data string) *player {
	var p *player
	p = newPlayer(m, func(id string) (session, error) {
		return mobile.Start(&mobile.Options{ContentID: id, CacheDir: data, DataDir: data, Vpn: p.vpn})
	}, filepath.Join(data, "cuts.jsonl"))
	p.version, p.zap = version, playerZap
	p.vpn, p.settingsDir = loadSettings(data).Vpn, data
	p.setVpn = func(mode string) { mobile.SetVpn(mode, data) }
	return p
}

// miniRuns numbers the minis' mpv sockets.
var miniRuns atomic.Int64

// miniIPC is a new socket per mini: never one an ending mpv still owns, or
// that its goroutine removes once it is gone.
func miniIPC(bin string) string { return fmt.Sprintf("%s-mini%d", ipcPath(bin), miniRuns.Add(1)) }

// startMini runs mpv for the guide's mini at the slot, link playing; the
// update offer stays on the launcher.
func startMini(bin, conf, script, data string) func(link string, at rect, keys func(string) bool) (*miniRun, error) {
	return func(link string, at rect, keys func(string) bool) (*miniRun, error) {
		ipc := miniIPC(bin)
		ctx, cancel := context.WithCancel(context.Background())
		m, cmd, exited, err := startMpv(ctx, bin, append(mpvArgs(ipc, conf, script), miniArgs(at)...), ipc)
		if err != nil {
			cancel()
			log.Print("mpv: ", err)
			return nil, err
		}
		release := killOnExit(func() { cmd.Process.Kill() })
		p := appPlayer(m, data)
		p.keys = keys
		p.play(link)
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.run(ctx)
			cancel() // mpv must not outlive its viewing
			m.close()
			<-exited
			os.Remove(ipc)
			release()
		}()
		return &miniRun{m: m, play: p.play, focus: func() { focusPlayer(cmd.Process.Pid, m) }, stop: cancel, done: done}, nil
	}
}

func dataDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "CanalPeer")
	os.MkdirAll(dir, 0o755)
	return dir
}

func ipcPath(bin string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\canalpeer-mpv-%d`, os.Getpid())
	}
	if filepath.Base(bin) == flatpakWrapper { // Flatpak gives mpv a /tmp of its own
		return filepath.Join(filepath.Dir(bin), fmt.Sprintf("mpv-%d.sock", os.Getpid()))
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("canalpeer-mpv-%d.sock", os.Getpid()))
}

// mpvBinary is the mpv shipped inside the app (CANALPEER_MPV overrides it for
// development): inside the bundle on macOS, carried in the exe on Windows,
// the distribution's own on Linux, or Flathub's where there is none (a Steam
// Deck's system is read-only: Discover is how mpv gets there).
func mpvBinary(data string) (string, error) {
	if p := os.Getenv("CANALPEER_MPV"); p != "" {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		return embeddedMpv()
	}
	if runtime.GOOS == "linux" {
		if p, err := exec.LookPath("mpv"); err == nil {
			return p, nil
		}
		if p, ok := flatpakMpv(data); ok {
			return p, nil
		}
		return "", errors.New("CanalPeer plays video with mpv, which is not installed.\n\nInstall it from your distribution, for example:\n\nsudo apt install mpv\n\nor install mpv from Flathub (Discover on a Steam Deck).")
	}
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "..", "Resources", "CanalPeer.app", "Contents", "MacOS", "mpv"), nil
}

// linkArg is the acestream:// link Windows passes as an argument, if any;
// anything else on the command line is not ours to interpret.
func linkArg() string {
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(strings.ToLower(a), "acestream:") {
			return a
		}
	}
	return ""
}

const flatpakWrapper = "mpv-flatpak"

// flatpakMpv writes into data a script that runs Flathub's mpv as a plain mpv
// would run, and returns its path; false without that mpv. The sandbox is given
// data: the scripts mpv loads and its control socket are there.
func flatpakMpv(data string) (string, bool) {
	if exec.Command("flatpak", "info", "io.mpv.Mpv").Run() != nil {
		return "", false
	}
	path := filepath.Join(data, flatpakWrapper)
	quoted := "'" + strings.ReplaceAll(data, "'", `'\''`) + "'"
	script := "#!/bin/sh\nexec flatpak run --filesystem=" + quoted + " io.mpv.Mpv \"$@\"\n"
	if os.WriteFile(path, []byte(script), 0o755) != nil {
		return "", false
	}
	return path, true
}
