import MediaPlayer
import Mobile
import MobileVLCKit
import SwiftUI

private let seekStepMs: Int64 = 5_000
private let liveMs: Int64 = 13_000 // the core never jumps nearer than ~12 s to the edge

/// How the full-screen picture fills the screen: whole with bars, cropped, or deformed. In the button's order.
enum Picture: String, CaseIterable {
    case fit, fill, stretch

    var next: Picture { Self.allCases[(Self.allCases.firstIndex(of: self)! + 1) % Self.allCases.count] }
}

/// Full screen over the guide's video: controls, Canales back to the guide, ✕ stops.
struct PlayerScreen: View {
    @ObservedObject var model: PlayerModel
    let onChannels: () -> Void
    @AppStorage("picture") private var picture = Picture.fit
    @State private var controls = true
    @State private var info = false
    @State private var landscape = false
    @State private var settings = false
    @State private var audio = false
    @State private var subtitles = false
    @State private var sending = false
    @State private var sentTo: TV?
    @State private var scrub: Double? // the movie bar while a finger moves it
    @State private var hideTask: Task<Void, Never>?

    var body: some View {
        ZStack {
            Color.clear.ignoresSafeArea() // the guide's video is under this layer
            if let tv = model.sentTo {
                PlayingOn(tv: tv) { model.sentTo = nil }
            } else {
                if let message {
                    Text(message).font(.outfit(.body)).multilineTextAlignment(.center)
                        .padding(.horizontal, 18).padding(.vertical, 12)
                        .background(Color.panel.opacity(0.9), in: RoundedRectangle(cornerRadius: 8))
                        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
                        .foregroundStyle(Color.text)
                        .padding(24)
                }
                if controls { GeometryReader { g in controlsLayer(wide: g.size.width > g.size.height) }.transition(.opacity) }
                else if let toast = model.toast { // a zap's "n/N · Name"
                    VStack {
                        Text(toast).font(.outfit(.callout, .semibold)).foregroundStyle(Color.accent)
                            .padding(.horizontal, 14).padding(.vertical, 8)
                            .background(Color.panel.opacity(0.9), in: Capsule())
                        Spacer()
                    }
                    .padding(.top, 24).allowsHitTesting(false)
                }
            }
        }
        .contentShape(Rectangle())
        .onTapGesture { show(!controls) }
        .statusBarHidden(!controls)
        .persistentSystemOverlays(controls ? .automatic : .hidden)
        .sheet(isPresented: $settings) {
            // Same channel, new route: the session restarts, as Stop and play again would.
            SettingsView(inUse: model.warp) {
                MobileSetVpn($0, dataDir)
                model.restart()
            }
        }
        .sheet(isPresented: $sending) {
            SendSheet(id: model.current ?? "") { tv in
                // The TV took the channel: this phone's player stops and says where it went.
                sending = false
                model.sentTo = tv
                model.stop()
            }
        }
        .confirmationDialog(t("audio_track"), isPresented: $audio, titleVisibility: .visible) {
            ForEach(model.audioTracks) { track in
                Button(track.name) { model.chooseAudio(track.id) }
            }
        }
        .confirmationDialog(t("subtitles"), isPresented: $subtitles, titleVisibility: .visible) {
            ForEach([AudioTrack(id: -1, name: t("subtitles_off"))] + model.subtitleTracks) { track in
                Button((track.id == model.subtitleChoice ? "✓ " : "") + track.name) { model.chooseSubtitles(track.id) }
            }
        }
        .onAppear { show(true) }
        .onDisappear { if landscape { rotate(false) } }
    }

    // Paused with the controls up, Play is right there: the message would hide it.
    private var message: String? {
        if model.paused && model.overlay == nil { return controls ? nil : t("paused") }
        return model.overlay
    }

    private func controlsLayer(wide: Bool) -> some View {
        ZStack {
            Color.bg.opacity(0.45).ignoresSafeArea().allowsHitTesting(false)
            // While a message is up (finding, loading, failed) there is nothing to seek: the message wins.
            if message == nil {
                HStack(spacing: 56) {
                    button("gobackward.5", t("back5")) { model.jump(-seekStepMs) }
                    button(model.paused ? "play.fill" : "pause.fill", t(model.paused ? "play" : "pause"), size: 44) { model.togglePause() }
                    button("goforward.5", t("forward5")) { model.jump(seekStepMs) }
                }
            }
            VStack(spacing: 8) {
                HStack(spacing: 0) {
                    button("xmark", t("stop")) { model.stop() }
                    Button(action: onChannels) {
                        Label(t("guide_channels"), systemImage: "list.bullet").font(.outfit(.callout, .semibold))
                            .padding(.horizontal, 12).frame(height: 56)
                    }
                    .foregroundStyle(Color.ink)
                    Spacer()
                    if let toast = model.toast { Text(toast).font(.outfit(.callout, .semibold)).foregroundStyle(Color.accent) }
                    Spacer()
                    // Live channels and movies alike: shown once there is a choice to make.
                    if model.audioTracks.count > 1 { button("waveform", t("audio_track")) { audio = true } }
                    if !model.subtitleTracks.isEmpty { button("captions.bubble", t("subtitles")) { subtitles = true } }
                    button("tv", t("send_to_tv")) { sending = true }
                    button(info ? "info.circle.fill" : "info.circle", t("info_button")) { info.toggle() }
                    button("gearshape", t("settings")) { settings = true }
                    if wide { // upright the picture is always whole
                        button("rectangle.arrowtriangle.2.outward", t("picture")) {
                            picture = picture.next
                            model.say(t("picture_" + picture.rawValue))
                        }
                        .accessibilityValue(t("picture_" + picture.rawValue))
                    }
                    button(landscape ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right",
                           t("fullscreen")) { rotate(!landscape) }
                }
                Spacer()
                if info {
                    Text(t("info", model.peers, model.cuts, model.bufferedMs / 1000, appVersion)
                        + String(format: " · ↑ %.1f Mbps", Double(model.upBps) * 8 / 1e6)
                        + (model.warp ? " · " + t("via_warp") : ""))
                        .font(.outfit(.footnote).monospacedDigit()).foregroundStyle(Color.muted)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                if model.vod && model.durationMs > 0 { movieBar }
            }
            .padding()
        }
    }

    // A movie is a file: the player seeks in it by itself.
    private var movieBar: some View {
        HStack(spacing: 12) {
            Text(clock(Int64(scrub ?? Double(model.positionMs))))
            Slider(value: Binding(get: { scrub ?? Double(model.positionMs) }, set: { scrub = $0 }),
                   in: 0...Double(model.durationMs)) { editing in
                show(true)
                guard !editing, let to = scrub else { return }
                model.seek(Int64(to))
                scrub = nil
            }
            .tint(.accent)
            Text(clock(model.durationMs))
        }
        .font(.outfit(.footnote).monospacedDigit()).foregroundStyle(Color.ink)
    }

    private func button(_ symbol: String, _ label: String, size: CGFloat = 24, action: @escaping () -> Void) -> some View {
        Button {
            action()
            show(true) // any touch keeps the controls up a while longer
        } label: {
            Image(systemName: symbol).font(.system(size: size)).frame(width: 48, height: 56)
        }
        .foregroundStyle(Color.ink)
        .accessibilityLabel(label)
    }

    // Landscape whatever the phone's rotation lock says; back to following the phone after.
    private func rotate(_ on: Bool) {
        landscape = on
        AppDelegate.orientations = on ? .landscape : .allButUpsideDown
        guard let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene else { return }
        scene.keyWindow?.rootViewController?.setNeedsUpdateOfSupportedInterfaceOrientations()
        scene.requestGeometryUpdate(.iOS(interfaceOrientations: on ? .landscapeRight : .portrait))
    }

    private func show(_ visible: Bool) {
        withAnimation(.easeInOut(duration: 0.2)) { controls = visible }
        hideTask?.cancel()
        guard visible else { return }
        hideTask = Task {
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            guard !Task.isCancelled, !model.paused else { return }
            withAnimation(.easeInOut(duration: 0.2)) { controls = false }
        }
    }
}

/// clock formats a movie position as 1:02:03 or 2:03.
private func clock(_ ms: Int64) -> String {
    let s = max(0, ms) / 1000
    return s >= 3600 ? String(format: "%lld:%02lld:%02lld", s / 3600, s / 60 % 60, s % 60)
        : String(format: "%lld:%02lld", s / 60, s % 60)
}

struct VideoView: UIViewRepresentable {
    let player: VLCMediaPlayer

    func makeUIView(context: Context) -> UIView {
        let v = UIView()
        v.backgroundColor = .black
        v.isUserInteractionEnabled = false
        player.drawable = v
        return v
    }

    func updateUIView(_ uiView: UIView, context: Context) {}
}

struct AudioTrack: Identifiable, Equatable {
    let id: Int32
    let name: String
}

final class PlayerModel: NSObject, ObservableObject, VLCMediaPlayerDelegate {
    let vlc = VLCMediaPlayer()
    @Published var overlay: String? = t("resolving")
    @Published var peers: Int64 = 0
    @Published var bufferedMs: Int64 = 0
    @Published var upBps: Int64 = 0
    @Published var cuts: Int64 = 0 // times the picture stopped after it had started
    @Published var warp = false // this session's swarm goes through WARP
    @Published var vod = false // a movie: it has a length and an end
    @Published var positionMs: Int64 = 0
    @Published var durationMs: Int64 = 0
    @Published var ended = false
    @Published var paused = false
    @Published var toast: String?
    @Published var audioTracks: [AudioTrack] = []
    @Published var subtitleTracks: [AudioTrack] = []
    @Published private(set) var subtitleChoice: Int32 = -1 // -1 is off; kept across reopens, like audioChoice
    @Published private(set) var current: String? // the channel playing; nil once stopped
    @Published var sentTo: TV? // a TV took the channel: full screen says which

    private var session: MobileSession?
    private var timer: Timer?
    private var opened = false
    private var openedAt = 0 // bumps on every open, so a stale reopen does nothing
    private var shownMs: Int64 = 0 // playback time since the player last opened the stream
    private var lastTime: Int64 = -1 // the player's clock at the last poll
    private var everReady = false // the picture has moved at least once
    private var stalledAt: Date? // since when the picture stands still, unpaused
    private var cutCounted = false
    private var seeking = false // the viewer jumped: the stall that follows is theirs, not a cut
    private var audioChoice: Int32? // kept across reopens, which reset the player's own
    private var toastTask: Task<Void, Never>?

    /// Plays id in place of whatever played: same player, same drawable.
    func start(_ id: String) {
        if id != current { // what the last channel showed says nothing of this one
            audioChoice = nil
            audioTracks = []
            subtitleChoice = -1
            subtitleTracks = []
        }
        stop()
        opened = false
        everReady = false
        stalledAt = nil
        cutCounted = false
        seeking = false
        lastTime = -1
        shownMs = 0
        cuts = 0
        peers = 0
        paused = false
        ended = false
        vod = false
        positionMs = 0
        durationMs = 0
        sentTo = nil
        overlay = t("resolving")
        current = id
        let o = MobileOptions()
        o.contentID = id
        o.cacheDir = cacheDir
        o.dataDir = dataDir
        o.vpn = vpnMode
        var err: NSError?
        session = MobileStart(o, &err)
        guard session != nil, err == nil else {
            overlay = t("err_network")
            return
        }
        vlc.delegate = self
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in self?.poll() }
        remote(on: true)
    }

    // The player goes first: one that stopped reading must not keep the core's server busy.
    func stop() {
        remote(on: false)
        timer?.invalidate()
        timer = nil
        vlc.delegate = nil
        vlc.stop()
        session?.stop()
        session = nil
        openedAt += 1
        current = nil
    }

    // What the last session showed and how it cut say nothing of the next one.
    func restart() {
        if let id = current { start(id) }
    }

    // Pausing keeps downloading into the core's queue, so resuming leaves a bigger buffer.
    func togglePause() {
        guard opened else { return }
        if paused { vlc.play() } else { vlc.pause() }
        paused.toggle()
        nowPlaying()
    }

    // Back replays what the core kept; forward drops buffer toward live.
    func jump(_ deltaMs: Int64) {
        guard opened else { return }
        if vod { return seek(positionMs + deltaMs) }
        seeking = true
        let behind = reopen(deltaMs)
        paused = false
        say(behind <= liveMs ? t("live") : t("behind_live", behind / 1000))
    }

    func seek(_ toMs: Int64) {
        positionMs = max(0, min(durationMs, toMs))
        seeking = true
        vlc.time = VLCTime(int: Int32(positionMs))
    }

    func chooseAudio(_ id: Int32) {
        audioChoice = id
        vlc.currentAudioTrackIndex = id
    }

    func chooseSubtitles(_ id: Int32) {
        subtitleChoice = id
        vlc.currentVideoSubTitleIndex = id
    }

    /// VLC copies the strings and keeps them for the streams it opens later.
    func apply(_ p: Picture, in size: CGSize) {
        let screen = "\(Int(size.width)):\(Int(size.height))"
        screen.withCString {
            let s = UnsafeMutablePointer(mutating: $0)
            vlc.videoCropGeometry = p == .fill ? s : nil
            vlc.videoAspectRatio = p == .stretch ? s : nil
        }
    }

    private func poll() {
        guard let s = session, let st = s.status() else { return }
        peers = st.peers
        bufferedMs = st.queuedMs
        upBps = st.upBps
        warp = st.outbound == "warp"
        vod = st.vod
        if st.phase == "failed" {
            timer?.invalidate()
            overlay = switch st.err {
            case "not_found": t("err_not_found")
            case "no_peers": t("err_no_peers")
            case "no_space": t("err_no_space")
            case "vpn": t("err_vpn")
            default: t("err_network")
            }
            return
        }
        if st.phase == "playing" && !opened {
            opened = true
            open(s.url())
            nowPlaying()
        }
        let time = Int64(vlc.time.intValue)
        if vlc.isPlaying { shownMs = time }
        if vod {
            positionMs = time
            durationMs = Int64(vlc.media?.length.intValue ?? 0)
        }
        // The picture stands still when the player's clock does: VLC reports
        // "playing" all through a stall.
        if !opened || paused || time != lastTime {
            if opened && time > lastTime && lastTime >= 0 { // a reopen sets the clock back first
                everReady = true
                seeking = false
            }
            stalledAt = nil
            cutCounted = false
        } else if stalledAt == nil {
            stalledAt = Date()
        }
        lastTime = time
        let stalledMs = stalledAt.map { Int64(Date().timeIntervalSince($0) * 1000) } ?? 0
        // Not for sub-second hiccups: the message would alarm more than the blip.
        if stalledMs > 2_000 && everReady && !seeking && !cutCounted {
            cutCounted = true
            cuts += 1
        }
        audio()
        subs()
        overlay = message(st, stalledMs)
    }

    private func message(_ st: MobileStatus, _ stalledMs: Int64) -> String? {
        let via = warp ? " · " + t("via_warp") : ""
        switch st.phase {
        case "resolving": return t("resolving")
        case "searching": return t("searching", st.peers) + via
        default: break
        }
        if paused { return nil }
        if !everReady { return t("loading") }
        // Only while the picture is actually stopped.
        if stalledMs > 0 && st.phase == "stalled" { return t("stalled") }
        if stalledMs > 2_000 || (stalledMs > 0 && st.phase == "reconnecting") { return t("reconnecting", st.peers) + via }
        return nil
    }

    // The tracks the player found, without its "Disable" entry.
    private func audio() {
        let ids = vlc.audioTrackIndexes as? [NSNumber] ?? []
        let names = vlc.audioTrackNames as? [String] ?? []
        let tracks = zip(ids, names).filter { $0.0.int32Value >= 0 }.map { AudioTrack(id: $0.0.int32Value, name: $0.1) }
        if tracks != audioTracks { audioTracks = tracks }
        if let choice = audioChoice, vlc.currentAudioTrackIndex != choice, tracks.contains(where: { $0.id == choice }) {
            vlc.currentAudioTrackIndex = choice
        }
    }

    // VLC lists DVB bitmaps, each teletext page and closed captions; off unless chosen.
    private func subs() {
        let ids = vlc.videoSubTitlesIndexes as? [NSNumber] ?? []
        let names = vlc.videoSubTitlesNames as? [String] ?? []
        let tracks = zip(ids, names).filter { $0.0.int32Value >= 0 }.map { AudioTrack(id: $0.0.int32Value, name: $0.1) }
        if tracks != subtitleTracks { subtitleTracks = tracks }
        if vlc.currentVideoSubTitleIndex != subtitleChoice, subtitleChoice < 0 || tracks.contains(where: { $0.id == subtitleChoice }) {
            vlc.currentVideoSubTitleIndex = subtitleChoice
        }
    }

    private func open(_ url: String, startMs: Int64 = 0) {
        guard let u = URL(string: url) else { return }
        openedAt += 1
        let media = VLCMedia(url: u)
        // The server is the core on this same device: silence means the broadcast
        // is late, not a broken link, so give it a generous buffer.
        media.addOptions(["network-caching": 10_000])
        if startMs > 0 { media.addOptions(["start-time": startMs / 1000]) }
        vlc.media = media
        vlc.play()
    }

    // Every reopen goes through here: the core first moves to what is on screen
    // (plus deltaMs), so the player neither skips nor replays. Returns how far
    // behind the newest data playback resumes.
    @discardableResult
    private func reopen(_ deltaMs: Int64 = 0) -> Int64 {
        guard let s = session else { return 0 }
        if vlc.isPlaying { shownMs = Int64(vlc.time.intValue) }
        vlc.stop() // close the stream first, so the old connection reads nothing more
        let behind = s.jump(deltaMs, shownMs: shownMs)
        shownMs = 0
        open(s.url())
        return behind
    }

    // Never leave the viewer on an error: resume the local stream at what was on screen.
    func mediaPlayerStateChanged(_ aNotification: Notification) {
        guard vlc.state == .error || vlc.state == .ended else { return }
        if vod && vlc.state == .ended {
            ended = true
            return
        }
        let gen = openedAt
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in
            guard let self, self.openedAt == gen, !self.paused, let s = self.session else { return }
            // A movie is a file, with no live edge to move in the core.
            if self.vod { self.open(s.url(), startMs: self.positionMs) } else { self.reopen() }
        }
    }

    func say(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }

    // Headphones, Control Center and Bluetooth remotes: play/pause and ±5 s.
    private func remote(on: Bool) {
        let c = MPRemoteCommandCenter.shared()
        let cmds = [c.playCommand, c.pauseCommand, c.togglePlayPauseCommand, c.skipForwardCommand, c.skipBackwardCommand]
        cmds.forEach { $0.removeTarget(nil) }
        guard on else {
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            return
        }
        c.skipForwardCommand.preferredIntervals = [NSNumber(value: seekStepMs / 1000)]
        c.skipBackwardCommand.preferredIntervals = [NSNumber(value: seekStepMs / 1000)]
        c.playCommand.addTarget { [weak self] _ in
            if self?.paused == true { self?.togglePause() }
            return .success
        }
        c.pauseCommand.addTarget { [weak self] _ in
            if self?.paused == false { self?.togglePause() }
            return .success
        }
        c.togglePlayPauseCommand.addTarget { [weak self] _ in self?.togglePause(); return .success }
        c.skipForwardCommand.addTarget { [weak self] _ in self?.jump(seekStepMs); return .success }
        c.skipBackwardCommand.addTarget { [weak self] _ in self?.jump(-seekStepMs); return .success }
    }

    private func nowPlaying() {
        MPNowPlayingInfoCenter.default().nowPlayingInfo = [
            MPMediaItemPropertyTitle: "CanalPeer",
            MPNowPlayingInfoPropertyIsLiveStream: !vod,
            MPNowPlayingInfoPropertyPlaybackRate: paused ? 0.0 : 1.0,
        ]
    }
}
