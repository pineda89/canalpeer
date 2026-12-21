import Mobile
import SwiftUI

/// Launcher screen, as Android's: paste an id when there is no link to tap,
/// or pick one of the channels this device played.
struct HomeView: View {
    @State private var playing: String?
    @State private var input = ""
    @State private var bad = false
    @State private var update: Update?
    @State private var recent: [Recent] = []
    @State private var settings = false
    @State private var notes: String?
    @State private var copied = false
    @FocusState private var focused: Bool

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            ScrollView {
                VStack(spacing: 0) {
                    Image("Mark").resizable().frame(width: 96, height: 96).accessibilityHidden(true)
                        .padding(.top, 32)
                    Wordmark().padding(.bottom, 8)
                    Text(t("tagline")).font(.outfit(.subheadline)).foregroundStyle(Color.muted)
                        .padding(.bottom, 32)
                    VStack(spacing: 12) {
                        form
                        if let update {
                            Link(destination: update.url) {
                                Text(t("update_banner", update.version))
                                    .font(.outfit(.subheadline)).foregroundStyle(Color.text)
                                    .padding(12).frame(maxWidth: .infinity)
                                    .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.accent, lineWidth: 1))
                            }
                        }
                        if !recent.isEmpty { recentList }
                        Text(t("version", appVersion)).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                            .padding(.top, 20)
                    }
                    .frame(maxWidth: 420)
                }
                .padding(24)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .onTapGesture { focused = false }
        .overlay(alignment: .topTrailing) {
            Button { settings = true } label: {
                Image(systemName: "gearshape").font(.system(size: 22)).frame(width: 56, height: 56)
            }
            .foregroundStyle(Color.muted)
            .accessibilityLabel(t("settings"))
        }
        .overlay(alignment: .bottom) {
            if copied {
                Text(t("recent_copied")).font(.outfit(.callout)).foregroundStyle(Color.text)
                    .padding(.horizontal, 16).padding(.vertical, 10)
                    .background(Color.panel, in: Capsule())
                    .overlay(Capsule().stroke(Color.line, lineWidth: 1))
                    .padding(.bottom, 24)
            }
        }
        .sheet(isPresented: $settings) {
            SettingsView(inUse: MobileVpnInUse()) { MobileSetVpn($0, dataDir) }
        }
        .alert(t("whats_new", appVersion), isPresented: Binding(get: { notes != nil }, set: { if !$0 { notes = nil } })) {
            Button("OK") {}
        } message: {
            Text(notes ?? "")
        }
        .onOpenURL { url in
            if let id = normalize(url.absoluteString) { playing = id }
        }
        // The player may have just added a channel to the list.
        .fullScreenCover(item: Binding(get: { playing.map(Channel.init) }, set: { playing = $0?.id }),
                         onDismiss: { recent = recents() }) { ch in
            PlayerScreen(id: ch.id)
        }
        // Only here, never in the middle of a channel.
        .task {
            recent = recents()
            notes = notesToShow()
            update = await newerVersion()
        }
    }

    @ViewBuilder private var form: some View {
        TextField("", text: $input, prompt: Text(t("input_hint")).foregroundColor(.muted))
            .font(.outfit(.body))
            .foregroundStyle(Color.text)
            .tint(.accent)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .submitLabel(.go)
            .focused($focused)
            .onSubmit(watch)
            .onChange(of: input) { _ in bad = false }
            .padding(.horizontal, 14)
            .frame(minHeight: 48)
            .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8)
                .stroke(bad ? Color.err : focused ? Color.accent : Color.line, lineWidth: 1))
        if bad {
            Text(t("err_bad_input")).font(.outfit(.footnote)).foregroundStyle(Color.err)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        Button(t("watch"), action: watch).buttonStyle(AccentButton())
    }

    // The channels this device played, under Watch. A long press copies the
    // whole link, to paste elsewhere (another device, a chat).
    @ViewBuilder private var recentList: some View {
        Text(t("recent")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 20)
        ForEach(recent) { e in
            HStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(e.name.isEmpty ? t("recent_unnamed", shortId(e.id)) : e.name)
                        .font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
                    Text(agoText(e.at) + " · " + shortId(e.id))
                        .font(.outfit(.footnote)).foregroundStyle(Color.muted).lineLimit(1)
                }
                Spacer(minLength: 8)
                Button {
                    MobileForget(dataDir, e.id)
                    recent = recents()
                } label: {
                    Image(systemName: "xmark").frame(width: 48, height: 56)
                }
                .foregroundStyle(Color.muted)
                .accessibilityLabel(t("recent_remove"))
            }
            .padding(.leading, 14)
            .frame(minHeight: 56)
            .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
            .contentShape(Rectangle())
            .onTapGesture { playing = e.id }
            .onLongPressGesture {
                UIPasteboard.general.string = "acestream://\(e.id)"
                copied = true
                Task {
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    copied = false
                }
            }
            .accessibilityAddTraits(.isButton)
        }
    }

    private func watch() {
        guard let id = normalize(input) else { bad = true; return }
        bad = false
        focused = false
        playing = id
    }
}

/// One channel this device played, as the core lists them (MobileHistory).
struct Recent: Decodable, Identifiable {
    let id: String
    let name: String
    let at: Int64
}

func recents() -> [Recent] {
    (try? JSONDecoder().decode([Recent].self, from: Data(MobileHistory(dataDir).utf8))) ?? []
}

/// How long ago a channel played. A clock moved back lands on "just now" too.
func agoText(_ at: Int64, now: Int64 = Int64(Date().timeIntervalSince1970)) -> String {
    let d = now - at
    switch d {
    case ..<60: return t("recent_now")
    case ..<3_600: return t("recent_minutes", d / 60)
    case ..<86_400: return t("recent_hours", d / 3_600)
    case ..<172_800: return t("recent_yesterday")
    default: return t("recent_days", d / 86_400)
    }
}

/// An unnamed channel is told apart by its id's ends.
func shortId(_ id: String) -> String {
    id.count <= 8 ? id : String(id.prefix(4)) + "…" + id.suffix(4)
}

/// The settings, in the launcher and over the player: the VPN and the upload, as on
/// Android (the decoder choice there is Android's own). inUse: this app goes through WARP now.
struct SettingsView: View {
    let inUse: Bool
    let onVpn: (String) -> Void
    @AppStorage(vpnModeKey) private var mode = "auto"
    @AppStorage(uploadLevelKey) private var upload = "unlimited"

    /// The slider's stop; an unknown level (an older or newer app wrote it) is the unlimited end, as the core reads it.
    private var uploadIndex: Binding<Double> {
        Binding(get: { Double(uploadLevels.firstIndex(of: upload) ?? uploadLevels.count - 1) },
                set: { upload = uploadLevels[Int($0.rounded())] })
    }

    /// The level as the slider shows it, the number written the app language's way ("0,5" in Spanish).
    private var uploadLabel: String {
        switch upload {
        case "off": t("upload_none")
        case "0.5", "1", "3", "5":
            t("upload_mbps", Double(upload)!.formatted(.number.locale(Locale(identifier: Bundle.main.preferredLocalizations[0]))))
        default: t("upload_unlimited")
        }
    }

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.bg.ignoresSafeArea()
            VStack(alignment: .leading, spacing: 12) {
                Text(t("settings")).font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink)
                    .padding(.bottom, 8)
                Text(t("vpn")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
                Picker(t("vpn"), selection: $mode) {
                    Text(t("vpn_auto")).tag("auto")
                    Text(t("vpn_on")).tag("on")
                    Text(t("vpn_off")).tag("off")
                }
                .pickerStyle(.segmented)
                Text(t("vpn_\(mode)_help")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                if inUse {
                    Text(t("vpn_in_use")).font(.outfit(.footnote)).foregroundStyle(Color.accent)
                }
                Text(t("upload")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
                    .padding(.top, 8)
                Slider(value: uploadIndex, in: 0...Double(uploadLevels.count - 1), step: 1)
                    .accessibilityValue(uploadLabel)
                Text(uploadLabel).font(.outfit(.footnote)).foregroundStyle(Color.ink)
            }
            .padding(24)
        }
        .onChange(of: mode) { onVpn($0) }
        .onChange(of: upload) { MobileSetUpload($0) }
        .presentationDetents([.medium, .large]) // large: room for the upload slider on small phones
    }
}

/// What changed in this version, from the core's changelog, once after each
/// update and never on a fresh install; nil for nothing to show.
private func notesToShow() -> String? {
    let seen = UserDefaults.standard.string(forKey: "notes_seen")
    UserDefaults.standard.set(appVersion, forKey: "notes_seen")
    guard let seen, seen != appVersion else { return nil }
    let lang = Bundle.main.preferredLocalizations.first == "es" ? "es" : "en"
    let items = MobileNotes(appVersion, lang).split(separator: "\n")
    return items.isEmpty ? nil : items.map { "• \($0)" }.joined(separator: "\n\n")
}

/// What the site publishes for /download/ios: the app has no store to update it.
struct Update: Decodable {
    let version: String
    let url: URL
}

/// The published version when it is newer than this one; nil when not, or when
/// the site is unreachable (the app works the same without it).
func newerVersion() async -> Update? {
    let request = URLRequest(url: URL(string: "https://canalpeer.com/app/ios.json")!, cachePolicy: .reloadIgnoringLocalCacheData)
    guard let (data, _) = try? await URLSession.shared.data(for: request),
          let latest = try? JSONDecoder().decode(Update.self, from: data),
          latest.version.compare(appVersion, options: .numeric) == .orderedDescending
    else { return nil }
    return latest
}
