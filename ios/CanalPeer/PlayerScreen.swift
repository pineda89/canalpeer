import AVKit
import MediaPlayer
import Mobile
import SwiftUI
import VLCKit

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
                    Text(model.failed ? message + " · " + t("retry_tap") : message).font(.outfit(.body)).multilineTextAlignment(.center)
                        .padding(.horizontal, 18).padding(.vertical, 12)
                        .background(Color.panel.opacity(0.9), in: RoundedRectangle(cornerRadius: 8))
                        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
                        .foregroundStyle(Color.text)
                        .onTapGesture { if model.failed { model.restart() } else { show(!controls) } }
                        .accessibilityAddTraits(model.failed ? .isButton : [])
                        .padding(24)
                        .zIndex(model.failed ? 1 : 0) // over the controls, to be tapped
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
            ForEach([AudioTrack(id: "", name: t("subtitles_off"))] + model.subtitleTracks) { track in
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
                        let label = Label(t("guide_channels"), systemImage: "list.bullet").font(.outfit(.callout, .semibold))
                        ViewThatFits(in: .horizontal) { // upright there is no room for the word
                            label.fixedSize()
                            label.labelStyle(.iconOnly)
                        }
                        .padding(.horizontal, 12).frame(height: 56)
                    }
                    .layoutPriority(1)
                    .foregroundStyle(Color.ink)
                    Spacer()
                    if let toast = model.toast { Text(toast).font(.outfit(.callout, .semibold)).foregroundStyle(Color.accent) }
                    Spacer()
                    // Live channels and movies alike: shown once there is a choice to make.
                    if model.audioTracks.count > 1 { button("waveform", t("audio_track")) { audio = true } }
                    if !model.subtitleTracks.isEmpty { button("captions.bubble", t("subtitles")) { subtitles = true } }
                    if model.canPip { button("pip.enter", t("pip")) { model.startPip() } }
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
            Image(systemName: symbol).font(.system(size: size))
                .frame(minWidth: 36, maxWidth: 48, minHeight: 56, maxHeight: 56) // narrower upright, when all of them show
        }
        .layoutPriority(1)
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
        let v = Screen()
        v.backgroundColor = .black
        v.isUserInteractionEnabled = false
        player.drawable = v
        return v
    }

    func updateUIView(_ uiView: UIView, context: Context) {}

    /// VLC puts the same view back in for every stream, at the size it had: none, if nothing was playing.
    private final class Screen: UIView {
        override func layoutSubviews() {
            super.layoutSubviews()
            subviews.forEach { $0.frame = bounds }
        }
    }
}

struct AudioTrack: Identifiable, Equatable {
    let id: String // VLC's own: the same track keeps it across reopens, its place in the list may change
    let name: String
}

private extension AudioTrack {
    /// VLC names some languages twice, "Spanish; Castilian": the first is enough.
    init(_ t: VLCMediaPlayer.Track) {
        self.init(id: t.trackId, name: t.trackName.replacingOccurrences(of: ";[^\\]]*(?=\\]$)", with: "", options: .regularExpression))
    }
}

final class PlayerModel: NSObject, ObservableObject, VLCMediaPlayerDelegate {
    let vlc = {
        VLCLibrary.sharedEventsConfiguration = VLCEventsLegacyConfiguration() // calls the delegate on the main thread
        let p = VLCMediaPlayer()
        p.timeChangeUpdateInterval = 0.25 // how fresh `time` is: 1 s otherwise
        p.currentSubTitleFontScale = 1.6 // text ones, drawn small otherwise
        return p
    }()
    @Published var overlay: String? = t("resolving")
    @Published var failed = false // gave up: choosing the channel again retries it
    @Published var peers: Int64 = 0
    @Published var bufferedMs: Int64 = 0
    @Published var upBps: Int64 = 0
    @Published var cuts: Int64 = 0 // times the picture stopped after it had started
    @Published var warp = false // this session's swarm goes through WARP
    @Published var vod = false // a movie: it has a length and an end
    @Published var positionMs: Int64 = 0
    @Published var durationMs: Int64 = 0
    @Published var paused = false { didSet { pip?.invalidatePlaybackState() } }
    @Published var toast: String?
    @Published var audioTracks: [AudioTrack] = []
    @Published var subtitleTracks: [AudioTrack] = []
    @Published private(set) var subtitleChoice = "" // "" is off; kept across reopens, like audioChoice
    @Published private(set) var current: String? // the channel playing; nil once stopped
    @Published var sentTo: TV? // a TV took the channel: full screen says which
    @Published private(set) var inPip = false { didSet { fitPicture() } }
    @Published private var pip: AVPictureInPictureController? // one per channel: a reopen only changes its source
    var canPip: Bool { pip != nil }

    private var session: MobileSession?
    private var timer: Timer?
    private var opened = false
    private var openedAt = 0 // bumps on every open, so a stale reopen does nothing
    private var shownMs: Int64 = 0 // playback time since the player last opened the stream
    private var begun = false // VLC started on the stream last opened: until then a "stopped" is the previous one's
    private var lastPlayed: UInt64 = 0 // pictures and sound played up to the last poll
    private var openedOn = Date()
    private var trustClockAt = Date.distantPast // after a stall VLC's clock takes a moment to be right again
    private var everReady = false // the picture has moved at least once
    private var stalledAt: Date? // since when the picture stands still, unpaused
    private var cutCounted = false
    private var seeking = false // the viewer jumped: the stall that follows is theirs, not a cut
    private var audioChoice: String? // kept across reopens, which reset the player's own
    private var toastTask: Task<Void, Never>?
    private var pipAsked = false // by the button, and the app not left since
    private var returns = 0 // times the app has come back to the front
    private var picture = Picture.fit
    private var pictureSize = CGSize.zero

    override init() {
        super.init()
        // Locking the phone stops the channel, also with the small window open.
        NotificationCenter.default.addObserver(self, selector: #selector(stop),
                                               name: UIApplication.protectedDataWillBecomeUnavailableNotification, object: nil)
    }

    /// Plays id in place of whatever played: same player, same drawable.
    func start(_ id: String) {
        if id != current { // what the last channel showed says nothing of this one
            audioChoice = nil
            audioTracks = []
            subtitleChoice = ""
            subtitleTracks = []
        }
        stop()
        opened = false
        everReady = false
        stalledAt = nil
        cutCounted = false
        seeking = false
        shownMs = 0
        cuts = 0
        peers = 0
        paused = false
        vod = false
        positionMs = 0
        durationMs = 0
        sentTo = nil
        overlay = t("resolving")
        failed = false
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
            failed = true
            return
        }
        vlc.delegate = self
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in self?.poll() }
        remote(on: true)
    }

    // The player goes first: one that stopped reading must not keep the core's server busy.
    @objc func stop() {
        remote(on: false)
        inPip = false
        pip?.contentSource = nil // closes the small window
        pip = nil
        timer?.invalidate()
        timer = nil
        vlc.delegate = nil
        vlc.stop()
        begun = false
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
        pip?.invalidatePlaybackState()
    }

    func chooseAudio(_ id: String) {
        audioChoice = id
        audio()
    }

    func chooseSubtitles(_ id: String) {
        subtitleChoice = id
        subs()
    }

    /// VLC keeps both for the streams it opens later.
    func apply(_ p: Picture, in size: CGSize) {
        picture = p
        pictureSize = size
        fitPicture()
    }

    private func fitPicture() {
        let p = inPip ? .fit : picture // the small window always shows it whole
        vlc.videoFitMode = p == .fill ? .larger : .smaller
        vlc.videoAspectRatio = p == .stretch ? "\(Int(pictureSize.width)):\(Int(pictureSize.height))" : nil
    }

    /// VLC's clock; nil while it is wrong: just opened it can say hours or below zero, and after a stall it is ahead.
    private var clockMs: Int64? {
        let t = Int64(vlc.time.intValue), length = Int64(vlc.media?.length.intValue ?? 0)
        let open = Date().timeIntervalSince(openedOn)
        // Later on a live clock may well be ahead: it jumps over the pieces the core skips.
        let sane = vod ? length <= 0 || t <= length : open > 10 || Double(t) < open * 1000 + 3_000
        return Date() >= trustClockAt && t >= 0 && sane ? t : nil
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
            failed = true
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
        // VLC's clock runs on through a stall: the picture moves when what it has played grows.
        let stats = vlc.state == .playing ? vlc.media?.statistics : nil
        let played = stats.map { $0.displayedPictures &+ $0.playedAudioBuffers } ?? 0
        let moved = played > lastPlayed
        lastPlayed = played
        if moved { attachPip() }
        if moved, let t = clockMs {
            shownMs = t
            if vod { positionMs = t }
        }
        let length = Int64(vlc.media?.length.intValue ?? 0)
        if vod && length != durationMs {
            durationMs = length
            pip?.invalidatePlaybackState()
        }
        if !opened || paused || moved {
            if moved && !paused {
                everReady = true
                seeking = false
                if stalledAt != nil { pip?.invalidatePlaybackState() } // its movie bar ran on meanwhile
            }
            stalledAt = nil
            cutCounted = false
        } else if stalledAt == nil {
            stalledAt = Date()
        }
        let stalledMs = stalledAt.map { Int64(Date().timeIntervalSince($0) * 1000) } ?? 0
        // Not for sub-second hiccups: the message would alarm more than the blip.
        if stalledMs > 2_000 && everReady && !seeking {
            trustClockAt = Date() + 3
            if !cutCounted { cuts += 1 }
            cutCounted = true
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

    private func audio() {
        let found = vlc.audioTracks
        let tracks = found.map(AudioTrack.init)
        if tracks != audioTracks { audioTracks = tracks }
        if let choice = found.first(where: { $0.trackId == audioChoice }), !choice.isSelected {
            choice.isSelectedExclusively = true
        }
    }

    // VLC lists DVB bitmaps, each teletext page and closed captions; off unless chosen.
    private func subs() {
        let found = vlc.textTracks
        let tracks = found.map(AudioTrack.init)
        if tracks != subtitleTracks { subtitleTracks = tracks }
        if let choice = found.first(where: { $0.trackId == subtitleChoice }) {
            if !choice.isSelected { choice.isSelectedExclusively = true }
        } else if found.contains(where: \.isSelected) {
            vlc.deselectAllTextTracks()
        }
    }

    private func open(_ url: String, startMs: Int64 = 0) {
        guard let u = URL(string: url) else { return }
        openedAt += 1
        begun = false
        lastPlayed = 0
        openedOn = Date()
        trustClockAt = .distantPast
        guard let media = VLCMedia(url: u) else { return }
        // The server is the core on this same device: silence means the broadcast
        // is late, not a broken link, so give it a generous buffer.
        media.addOptions(["network-caching": 10_000])
        media.addOption(":no-vbi-opaque") // teletext subtitles without a black box behind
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
        if lastPlayed > 0, stalledAt == nil, let t = clockMs { shownMs = t }
        vlc.stop() // close the stream first, so the old connection reads nothing more
        let behind = s.jump(deltaMs, shownMs: shownMs)
        shownMs = 0
        open(s.url())
        return behind
    }

    // Never leave the viewer on an error: resume the local stream at what was on screen.
    func mediaPlayerStateChanged(_ state: VLCMediaPlayerState) {
        if state == .opening { begun = true }
        guard begun, state == .error || state == .stopped else { return }
        begun = false // an error is followed by a "stopped", which is not a movie's end
        if vod && state == .stopped { return stop() } // the movie ended
        let gen = openedAt
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in
            guard let self, self.openedAt == gen, !self.paused, let s = self.session else { return }
            // A movie is a file, with no live edge to move in the core.
            if self.vod { self.open(s.url(), startMs: self.positionMs) } else { self.reopen() }
        }
    }

    // A stream starts on VLC's own choice of tracks: ours goes in at once, not at the next poll.
    func mediaPlayerTrackSelected(_ type: VLCMedia.TrackType, selectedId: String, unselectedId: String) {
        audio()
        subs()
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

// MARK: picture in picture

extension PlayerModel: AVPictureInPictureControllerDelegate, AVPictureInPictureSampleBufferPlaybackDelegate {
    /// VLC draws every stream it opens in a new layer: an open window goes on in the new one.
    /// Ours and not VLC's, which closes with every stream; a layer takes only one.
    private func attachPip() {
        guard AVPictureInPictureController.isPictureInPictureSupported(),
              let layer = (vlc.drawable as? UIView)?.subviews.flatMap(\.subviews)
                  .compactMap({ $0.layer as? AVSampleBufferDisplayLayer }).last,
              layer !== pip?.contentSource?.sampleBufferDisplayLayer else { return }
        let source = AVPictureInPictureController.ContentSource(sampleBufferDisplayLayer: layer, playbackDelegate: self)
        if let pip { return pip.contentSource = source }
        let p = AVPictureInPictureController(contentSource: source)
        p.delegate = self
        p.canStartPictureInPictureAutomaticallyFromInline = true // iOS opens the window on leaving the app
        pip = p
    }

    func startPip() { pip?.startPictureInPicture() }
    func stopPip() { pip?.stopPictureInPicture() }

    /// The app is in front again: the video goes back in its place, but a window asked for here stays.
    func back() {
        returns += 1
        if !pipAsked { stopPip() }
    }

    /// The app went to the background: only the small window keeps the channel going.
    func leave() {
        pipAsked = false
        if paused && !inPip { return stop() }
        stopUnlessPip(after: 2) // iOS says the window is open a moment later
    }

    private func stopUnlessPip(after s: Double) {
        let app = UIApplication.shared
        let task = app.beginBackgroundTask()
        let n = returns
        DispatchQueue.main.asyncAfter(deadline: .now() + s) {
            if self.returns == n && !self.inPip && app.applicationState == .background { self.stop() }
            app.endBackgroundTask(task)
        }
    }

    func pictureInPictureControllerWillStartPictureInPicture(_ c: AVPictureInPictureController) {
        pipAsked = UIApplication.shared.applicationState == .active
    }

    func pictureInPictureControllerDidStartPictureInPicture(_ c: AVPictureInPictureController) {
        guard c === pip else { return }
        inPip = true
        // The viewer was back before it had opened.
        if !pipAsked && UIApplication.shared.applicationState == .active { stopPip() }
    }

    // Paused, nothing else keeps the app awake once the window goes: the background task starts at the first word of it.
    func pictureInPictureControllerWillStopPictureInPicture(_ c: AVPictureInPictureController) { closed(c) }
    func pictureInPictureControllerDidStopPictureInPicture(_ c: AVPictureInPictureController) { closed(c) }

    private func closed(_ c: AVPictureInPictureController) {
        guard c === pip, inPip else { return }
        inPip = false
        // Closed, or on its way back to the app: a second tells.
        if UIApplication.shared.applicationState == .background { stopUnlessPip(after: 1) }
    }

    func pictureInPictureController(_ c: AVPictureInPictureController, setPlaying playing: Bool) {
        if playing == paused { togglePause() }
    }

    func pictureInPictureControllerIsPlaybackPaused(_ c: AVPictureInPictureController) -> Bool { paused }

    func pictureInPictureControllerTimeRangeForPlayback(_ c: AVPictureInPictureController) -> CMTimeRange {
        guard vod && durationMs > 0 else { return CMTimeRange(start: .negativeInfinity, duration: .positiveInfinity) } // live
        return CMTimeRange(start: CMTime(seconds: CACurrentMediaTime() - Double(positionMs) / 1000, preferredTimescale: 1000),
                           duration: CMTime(value: durationMs, timescale: 1000))
    }

    // iOS picks the interval: a movie takes it, a live channel moves by the app's own.
    func pictureInPictureController(_ c: AVPictureInPictureController, skipByInterval by: CMTime, completion: @escaping () -> Void) {
        jump(vod ? Int64(by.seconds * 1000) : by.seconds < 0 ? -seekStepMs : seekStepMs)
        completion()
    }

    func pictureInPictureController(_ c: AVPictureInPictureController, didTransitionToRenderSize size: CMVideoDimensions) {}
}
