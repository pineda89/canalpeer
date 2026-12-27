import Mobile
import SwiftUI

/// The entry screen. Portrait phone: Abrir enlace on top, tabs below and the lists
/// walked by levels. Landscape or iPad: the TV's tree | channels | mini and details.
struct GuideView: View {
    @StateObject private var model = GuideModel()
    @StateObject private var player = PlayerModel() // one player and one VideoView for the whole app
    @AppStorage("picture") private var picture = Picture.fit
    @State private var full = false
    @State private var focus = false // Canales: scroll the pane to the playing channel once its rows are in
    @State private var node: GuideNode = .openLink
    @State private var rows: [ListChannel] = [] // the pane's, except Live's (the poll's)
    @State private var rowsFor: GuideNode? // the node rows were loaded for
    @State private var selected: String? // the channel shown in the details column
    @State private var expanded = Set<String>()
    @State private var query = ""
    @State private var tick = 0 // the player closed: Recientes may have changed
    @State private var settings = false
    @State private var manage: Manage?
    @State private var update: Update?
    @State private var notes: String?
    @State private var copied = false
    @Environment(\.horizontalSizeClass) private var hSize
    @Environment(\.verticalSizeClass) private var vSize
    @Environment(\.scenePhase) private var scenePhase

    private var portrait: Bool { hSize == .compact && vSize == .regular }

    private struct Load: Hashable {
        let node: GuideNode
        let version: Int
        let tick: Int
    }

    private struct Shown: Equatable {
        let picture: Picture
        let size: CGSize
    }

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            if portrait { phone } else { wide }
        }
        // The video moves between the slots and full screen but is never re-created: a new drawable could cut the stream.
        .overlayPreferenceValue(VideoSlot.self) { slot in
            GeometryReader { g in
                let r = full ? CGRect(origin: .zero, size: g.size) : slot.map { g[$0] } ?? .zero
                ZStack {
                    VideoView(player: player.vlc)
                    if !full, let m = player.overlay {
                        Text(m).font(.outfit(.caption)).foregroundStyle(Color.text).multilineTextAlignment(.center).padding(8)
                    }
                }
                .allowsHitTesting(false)
                // A tap on the small video does it too, but not everyone finds that.
                .overlay(alignment: .bottomTrailing) {
                    if !full {
                        Button { full = true } label: {
                            Image(systemName: "arrow.up.left.and.arrow.down.right").foregroundStyle(Color.ink)
                                .frame(width: 44, height: 44).background(Color.bg.opacity(0.4), in: Circle())
                        }
                        .accessibilityLabel(t("fullscreen")).padding(4)
                    }
                }
                .frame(width: r.width, height: r.height)
                .position(x: r.midX, y: r.midY)
                .opacity(player.current == nil || r.isEmpty ? 0 : 1)
                .allowsHitTesting(!full && player.current != nil && !r.isEmpty)
                // The guide's slot and a phone held upright show it whole.
                .onChange(of: Shown(picture: full && r.width > r.height ? picture : .fit, size: r.size)) {
                    player.apply($0.picture, in: $0.size)
                }
            }
            .ignoresSafeArea()
        }
        .overlay {
            if full {
                PlayerScreen(model: player, onChannels: channels).simultaneousGesture(swipe)
            }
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
            SettingsView(inUse: MobileVpnInUse()) {
                MobileSetVpn($0, dataDir)
                player.restart() // a new route: the session restarts
            }
        }
        .sheet(item: $manage) { ManageListsView(model: model, prefill: $0.prefill) }
        .alert(t("whats_new", appVersion), isPresented: Binding(get: { notes != nil }, set: { if !$0 { notes = nil } })) {
            Button("OK") {}
        } message: {
            Text(notes ?? "")
        }
        .onOpenURL { url in
            if let id = normalize(url.absoluteString) { watch(id) }
        }
        .task(id: Load(node: node, version: model.version, tick: tick)) {
            let n = node
            let r = await model.channels(n)
            if !Task.isCancelled {
                rows = r
                rowsFor = n
            }
        }
        // Only here, never in the middle of a channel.
        .task {
            notes = notesToShow()
            await model.reload()
            if node == .openLink { node = model.lists.isEmpty ? .openLink : .live } // unless a tab was tapped meanwhile
            async let u = newerVersion()
            await model.refreshStale()
            update = await u
        }
        .onAppear { if scenePhase == .active { model.startLive() } }
        .onChange(of: scenePhase) {
            if $0 == .active { model.startLive() } else { model.stopLive() }
            if $0 == .active { player.back() }
            if $0 == .active { Task { await model.refreshStale() } }
            if $0 == .background { player.leave() } // nothing downloads or uploads there without the small window
        }
        .onChange(of: player.current) { UIApplication.shared.isIdleTimerDisabled = $0 != nil }
        // Stopped (and not showing which TV took it): back to the guide.
        .onChange(of: player.current == nil && player.sentTo == nil) {
            guard $0 else { return }
            full = false
            tick += 1
        }
        // Turning the phone while a channel plays: full screen.
        .onChange(of: portrait) { if !$0 && player.current != nil && UIDevice.current.userInterfaceIdiom == .phone { full = true } }
    }

    // MARK: portrait phone

    private var phone: some View {
        VStack(spacing: 0) {
            if player.current != nil {
                Color.black.aspectRatio(16 / 9, contentMode: .fit).frame(maxWidth: .infinity)
                    .anchorPreference(key: VideoSlot.self, value: .bounds) { $0 }
                    .contentShape(Rectangle())
                    .onTapGesture { full = true }
            } else {
                OpenLinkView(compact: true, onWatch: watch) { manage = Manage(prefill: $0) }
                    .overlay(alignment: .topTrailing) { gear }
            }
            tabs
            Divider().overlay(Color.line)
            switch node {
            case .openLink, .lists, .manage: listsLevel
            case let .list(id): groupsLevel(id)
            default: channelPane
            }
        }
    }

    private var gear: some View {
        Button { settings = true } label: {
            Image(systemName: "gearshape").font(.system(size: 20)).frame(width: 48, height: 48)
        }
        .foregroundStyle(Color.muted)
        .accessibilityLabel(t("settings"))
    }

    private var tabs: some View {
        HStack(spacing: 6) {
            tab(Text("● " + liveTitle), on: node == .live) { node = .live }
            tab(Text("↺ " + t("recent")), on: node == .recent) { node = .recent }
            tab(Text(t("guide_lists")), on: inLists) { node = .lists }
            tab(Text(Image(systemName: "magnifyingglass")), on: isSearch) { node = .search(query) }
                .accessibilityLabel(t("guide_search"))
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
    }

    private func tab(_ label: Text, on: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            label.font(.outfit(.subheadline, on ? .semibold : .regular)).lineLimit(1)
                .foregroundStyle(on ? Color.onAccent : Color.text)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(on ? Color.accent : Color.white.opacity(0.07), in: Capsule())
        }
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private var inLists: Bool {
        switch node {
        case .openLink, .lists, .manage, .list, .group: true
        default: false
        }
    }

    private var isSearch: Bool { if case .search = node { true } else { false } }

    private var liveTitle: String {
        if case let .rows(r) = model.live { return t("live_count", r.count) }
        return t("guide_live")
    }

    // The path back up the levels: Listas › list › group.
    private func crumb(_ list: String? = nil, _ group: String? = nil) -> some View {
        HStack(spacing: 6) {
            Button(t("guide_lists")) { node = .lists }
            if let list {
                Text("›").foregroundStyle(Color.muted)
                Button(label(list)) { node = .list(list) }.lineLimit(1)
            }
            if let group {
                Text("›").foregroundStyle(Color.muted)
                Text(groupName(group)).lineLimit(1)
            }
            Spacer(minLength: 0)
        }
        .font(.outfit(.footnote)).foregroundStyle(Color.accent)
        .padding(.horizontal, 12).padding(.vertical, 8)
    }

    // MARK: levels, shared by both layouts

    private var listsLevel: some View {
        List {
            ForEach(model.lists) { l in
                levelRow(l.label, count: l.channels) { expanded.insert(l.id); node = .list(l.id) }
            }
            levelRow("☰  " + t("guide_manage"), count: nil) { manage = Manage() }
            if let update {
                UpdateBanner(update: update).listRowBackground(Color.clear).listRowSeparator(.hidden)
            }
        }
        .listStyle(.plain).scrollContentBackground(.hidden)
    }

    private func groupsLevel(_ id: String) -> some View {
        VStack(spacing: 0) {
            if portrait { crumb(id) } else { title(label(id)) }
            List {
                ForEach(model.groups[id] ?? [], id: \.name) { g in
                    levelRow(groupName(g.name), count: g.count) { node = .group(id, g.name) }
                }
            }
            .listStyle(.plain).scrollContentBackground(.hidden)
        }
    }

    private func levelRow(_ text: String, count: Int?, action: @escaping () -> Void) -> some View {
        HStack(spacing: 8) {
            Text(text).font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
            Spacer(minLength: 8)
            if let count { Text("\(count)").font(.outfit(.footnote)).foregroundStyle(Color.muted) }
            Text("›").foregroundStyle(Color.muted)
        }
        .frame(minHeight: 40)
        .contentShape(Rectangle())
        .onTapGesture(perform: action)
        .listRowBackground(Color.clear)
        .listRowSeparatorTint(Color.line)
        .accessibilityAddTraits(.isButton)
    }

    private var shown: [ListChannel] {
        if node == .live, case let .rows(r) = model.live { return r }
        return node == .live || rowsFor != node ? [] : rows
    }

    private var channelPane: some View {
        VStack(spacing: 0) {
            switch node {
            case let .group(list, group): if portrait { crumb(list, group) } else { title(groupName(group) + " · " + label(list)) }
            case .live: if !portrait { title(liveTitle) }
            case .recent: if !portrait { title(t("recent")) }
            case .search: searchField
            default: EmptyView()
            }
            ScrollViewReader { p in
                List {
                    ForEach(Array(shown.enumerated()), id: \.offset) { i, r in channelRow(i, r) }
                }
                .listStyle(.plain).scrollContentBackground(.hidden)
                .onAppear { scrollToPlaying(p) }
                .onChange(of: shown.count) { _ in scrollToPlaying(p) }
                .onChange(of: focus) { _ in scrollToPlaying(p) }
            }
            .overlay {
                if shown.isEmpty, let e = emptyText {
                    Text(e).font(.outfit(.body)).foregroundStyle(Color.muted).multilineTextAlignment(.center).padding(24)
                }
            }
        }
    }

    private func title(_ s: String) -> some View {
        Text(s).font(.outfit(.headline, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 16).padding(.vertical, 10)
    }

    private var searchField: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").foregroundStyle(Color.muted)
            TextField("", text: $query, prompt: Text(t("search_hint")).foregroundColor(.muted))
                .font(.outfit(.body)).foregroundStyle(Color.text).tint(.accent)
                .autocorrectionDisabled().textInputAutocapitalization(.never).submitLabel(.search)
        }
        .padding(.horizontal, 12).frame(minHeight: 40)
        .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
        .padding(.horizontal, 12).padding(.vertical, 8)
        .task(id: query) {
            try? await Task.sleep(nanoseconds: 300_000_000)
            if !Task.isCancelled, isSearch { node = .search(query.trimmingCharacters(in: .whitespaces)) }
        }
    }

    private var emptyText: String? {
        switch node {
        case .live:
            switch model.live {
            case nil: "…"
            case let .waiting(n): t("live_waiting", n)
            case .noData: t("live_no_data")
            default: t(model.lists.isEmpty ? "lists_none" : "live_none")
            }
        case .recent: rowsFor == node ? t("recent_none") : nil
        case let .search(q) where !q.isEmpty: t("search_none")
        default: nil
        }
    }

    private func channelRow(_ i: Int, _ r: ListChannel) -> some View {
        HStack(spacing: 10) {
            LogoView(url: r.logo, name: name(r))
            VStack(alignment: .leading, spacing: 2) {
                Text(name(r)).font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
                if node == .recent, let at = model.recentAt[r.id] {
                    Text(agoText(at)).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                }
            }
            Spacer(minLength: 8)
            Text(model.peers[r.id].map(String.init) ?? "—").font(.outfit(.footnote)).foregroundStyle(Color.accent)
        }
        .frame(minHeight: 40)
        .contentShape(Rectangle())
        .onTapGesture { play(i) }
        .onLongPressGesture { if node == .recent { copy(r.id) } }
        .listRowBackground(r.id == (portrait ? player.current : selected) ? Color.accent.opacity(0.13) : Color.clear)
        .listRowSeparatorTint(Color.line)
        .accessibilityAddTraits(.isButton)
        .swipeActions(edge: .trailing) {
            if node == .recent {
                Button(t("recent_remove"), role: .destructive) {
                    Task {
                        await model.forget(r.id)
                        tick += 1
                    }
                }
            }
        }
    }

    // MARK: landscape and iPad: the TV's layout

    private var wide: some View {
        HStack(spacing: 0) {
            tree.frame(width: 220)
            Divider().overlay(Color.line)
            Group {
                switch node {
                case .openLink: ScrollView { OpenLinkView(onWatch: watch) { manage = Manage(prefill: $0) } }.scrollDismissesKeyboard(.interactively)
                case .lists, .manage: listsLevel
                case let .list(id): groupsLevel(id)
                default: channelPane
                }
            }
            .frame(maxWidth: .infinity)
            if node != .openLink || player.current != nil {
                Divider().overlay(Color.line)
                details.frame(width: 220)
            }
        }
    }

    private var tree: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                treeRow("▶  " + t("guide_open_link"), on: node == .openLink) { node = .openLink }
                treeRow("●  " + t("guide_live"), on: node == .live) { node = .live }
                treeRow("↺  " + t("recent"), on: node == .recent) { node = .recent }
                treeRow("⌕  " + t("guide_search"), on: isSearch) { node = .search(query) }
                ForEach(model.lists) { l in
                    let open = expanded.contains(l.id)
                    treeRow((open ? "▾  " : "▸  ") + l.label, on: node == .list(l.id)) {
                        if open { expanded.remove(l.id) } else { expanded.insert(l.id) }
                        node = .list(l.id)
                    }
                    if open {
                        ForEach(model.groups[l.id] ?? [], id: \.name) { g in
                            treeRow(groupName(g.name), on: node == .group(l.id, g.name), depth: 1) { node = .group(l.id, g.name) }
                        }
                    }
                }
                treeRow("☰  " + t("guide_manage"), on: false) { manage = Manage() }
                treeRow("⚙  " + t("settings"), on: false, muted: true) { settings = true }
                if let update { UpdateBanner(update: update).padding(10) }
            }
        }
    }

    private func treeRow(_ text: String, on: Bool, depth: Int = 0, muted: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(text).font(.outfit(.subheadline, on ? .semibold : .regular)).lineLimit(1)
                .foregroundStyle(muted || depth > 0 ? Color.muted : Color.text)
                .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
                .padding(.leading, CGFloat(10 + 18 * depth)).padding(.trailing, 8)
                .background(on ? Color.accent.opacity(0.13) : Color.clear)
        }
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    // The mini (the video lies over it) and the selected channel's details.
    private var details: some View {
        let r = shown.first { $0.id == selected }
        return VStack(alignment: .leading, spacing: 8) {
            ZStack {
                Rectangle().fill(Color.panel)
                if let r { LogoView(url: r.logo, name: name(r)) }
            }
            .aspectRatio(16 / 9, contentMode: .fit)
            .anchorPreference(key: VideoSlot.self, value: .bounds) { $0 }
            .onTapGesture { if player.current != nil { full = true } }
            if let r {
                Text(name(r)).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.ink).lineLimit(2)
                Text(info(r)).font(.outfit(.footnote)).foregroundStyle(Color.muted)
            }
            Spacer()
        }
        .padding(10)
    }

    private func info(_ r: ListChannel) -> String {
        var parts: [String] = []
        if let p = model.peers[r.id] { parts.append("● " + t("guide_peers", p)) }
        switch node {
        case let .group(list, group):
            parts.append(groupName(group))
            parts.append(label(list))
        case .recent:
            if let at = model.recentAt[r.id] { parts.append(agoText(at)) }
        default: break
        }
        return parts.joined(separator: " · ")
    }

    // MARK: actions

    // First tap loads the channel in place; a tap on the one playing goes full screen.
    private func play(_ i: Int) {
        let r = shown
        guard r.indices.contains(i) else { return }
        selected = r[i].id
        if r[i].id == player.current && !player.failed { return full = true }
        model.playing = PlayContext(node: node, rows: r, index: i)
        player.start(r[i].id)
    }

    /// A link from outside or typed in Abrir enlace: no context to zap through.
    private func watch(_ id: String) {
        model.playing = nil
        selected = id
        player.start(id)
    }

    // By position in the context, skipping copies of the playing channel (the core's rule).
    private func zap(_ delta: Int) {
        guard !player.vod, var ctx = model.playing,
              let ids = try? String(decoding: JSONEncoder().encode(ctx.rows.map(\.id)), as: UTF8.self) else { return }
        let i = MobileZapIndex(ids, ctx.index, delta)
        guard ctx.rows.indices.contains(i) else { return }
        ctx.index = i
        model.playing = ctx
        let r = ctx.rows[i]
        selected = r.id
        player.start(r.id)
        player.say(t("zap_position", i + 1, ctx.rows.count, name(r)))
    }

    // Full screen: swipe up = next, down = previous (Android's rule); from the left edge = back to the guide.
    private var swipe: some Gesture {
        DragGesture(minimumDistance: 20).onEnded { v in
            let dx = v.translation.width, dy = v.translation.height
            if abs(dy) > abs(dx) {
                if abs(dy) >= 60 { zap(dy < 0 ? 1 : -1) }
            } else if v.startLocation.x < 40 && dx >= 60 {
                channels()
            }
        }
    }

    // Back to the guide on the playing channel, in the context it was chosen from.
    private func channels() {
        full = false
        selected = player.current
        guard let ctx = model.playing else { return }
        switch ctx.node {
        case let .search(q): query = q
        case let .group(l, _): expanded.insert(l)
        default: break
        }
        node = ctx.node
        focus = true
    }

    private func scrollToPlaying(_ p: ScrollViewProxy) {
        guard focus, let id = player.current else { return }
        let s = shown
        let ctx = model.playing.flatMap { s.indices.contains($0.index) && s[$0.index].id == id ? $0.index : nil }
        guard let i = ctx ?? s.firstIndex(where: { $0.id == id }) else { return }
        focus = false
        p.scrollTo(i, anchor: .center)
    }

    // The whole link, to paste elsewhere (another device, a chat).
    private func copy(_ id: String) {
        UIPasteboard.general.string = "acestream://\(id)"
        copied = true
        Task {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            copied = false
        }
    }

    private func label(_ list: String) -> String { model.lists.first { $0.id == list }?.label ?? "" }
    private func groupName(_ g: String) -> String { g.isEmpty ? t("group_none") : g }
    private func name(_ r: ListChannel) -> String { r.name.isEmpty ? t("recent_unnamed", shortId(r.id)) : r.name }
}

/// Where the video sits when not full screen: the portrait top slot or the wide layout's mini.
private struct VideoSlot: PreferenceKey {
    static var defaultValue: Anchor<CGRect>?
    static func reduce(value: inout Anchor<CGRect>?, nextValue: () -> Anchor<CGRect>?) { value = value ?? nextValue() }
}
