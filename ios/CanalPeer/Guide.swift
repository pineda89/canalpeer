import Foundation
import Mobile

// The core's lists JSON (MobileLists, ListGroups, ListChannels, Live) as data, and the
// guide's model. Derived values (label, status, Live state) come from the core: only mapped here.

struct NestedInfo: Decodable {
    let shown: String
    let err: String
}

struct ListInfo: Decodable, Identifiable {
    let id: String
    let url: String
    let name: String
    let channels: Int
    let groups: Int
    let unsupported: Int
    let fetchedAt: Int64
    let failedSince: Int64
    let err: String
    let shown: String
    let label: String
    let status: String
    let broken: [NestedInfo]
    let slots: Int // of the 20: itself and the lists it points to

    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: Keys.self)
        func s(_ k: Keys) -> String { (try? c.decodeIfPresent(String.self, forKey: k)) ?? "" }
        func n(_ k: Keys) -> Int64 { (try? c.decodeIfPresent(Int64.self, forKey: k)) ?? 0 }
        id = try c.decode(String.self, forKey: .id)
        url = s(.url); name = s(.name); err = s(.err); shown = s(.shown); label = s(.label); status = s(.status)
        channels = Int(n(.channels)); groups = Int(n(.groups)); unsupported = Int(n(.unsupported))
        fetchedAt = n(.fetchedAt); failedSince = n(.failedSince)
        broken = (try? c.decodeIfPresent([NestedInfo].self, forKey: .broken)) ?? [] // a nil slice is null
        slots = c.contains(.slots) ? Int(n(.slots)) : 1
    }

    private enum Keys: String, CodingKey {
        case id, url, name, channels, groups, unsupported, fetchedAt, failedSince, err, shown, label, status, broken, slots
    }
}

struct GroupRow: Decodable {
    let name: String
    let count: Int
}

struct ListChannel: Decodable, Identifiable {
    let id: String
    let name: String
    let logo: String
    var peers: Int

    init(id: String, name: String, logo: String = "", peers: Int = 0) {
        self.id = id; self.name = name; self.logo = logo; self.peers = peers
    }

    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: Keys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        logo = try c.decodeIfPresent(String.self, forKey: .logo) ?? ""
        peers = try c.decodeIfPresent(Int.self, forKey: .peers) ?? 0
    }

    private enum Keys: String, CodingKey { case id, name, logo, peers }
}

enum LiveState {
    case rows([ListChannel]), waiting(Int), noData, nobody
}

private struct LiveJSON: Decodable {
    let state: String?
    let channels: [ListChannel]?
    let waiting: Int?
    let peers: [String: Int]?
}

/// The core's Live answer: what the screen says, and every checked channel's peers (absent = never checked).
func parseLive(_ json: String) -> (LiveState, [String: Int]) {
    guard let o = try? JSONDecoder().decode(LiveJSON.self, from: Data(json.utf8)) else { return (.nobody, [:]) }
    let state: LiveState = switch o.state {
    case "rows": .rows(o.channels ?? [])
    case "waiting": .waiting(o.waiting ?? 0)
    case "noData": .noData
    default: .nobody
    }
    return (state, o.peers ?? [:])
}

func decode<T: Decodable>(_ json: String) -> [T] {
    (try? JSONDecoder().decode([T].self, from: Data(json.utf8))) ?? []
}

enum GuideNode: Hashable {
    case openLink, live, recent, search(String), list(String), group(String, String), lists, manage
}

/// Where a channel was chosen from: zapping moves through it (Task 12).
struct PlayContext {
    let node: GuideNode
    let rows: [ListChannel]
    var index: Int
}

private let liveEvery: UInt64 = 60 // s: the core answers from its cache and refreshes the stale behind
private let waitingEvery: UInt64 = 5 // s: the first refresh lands within its 20 s budget

/// The guide's data. Every Mobile call runs detached: a list refresh holds the store's lock while it writes.
@MainActor final class GuideModel: ObservableObject {
    @Published private(set) var lists: [ListInfo] = []
    @Published private(set) var groups: [String: [GroupRow]] = [:]
    @Published private(set) var live: LiveState?
    @Published private(set) var peers: [String: Int] = [:]
    @Published private(set) var version = 0 // each reload: the pane reads its rows again
    private(set) var recentAt: [String: Int64] = [:] // id → when it played, for Recientes' details
    var playing: PlayContext?
    private var poll: Task<Void, Never>?
    private var refreshingStale = false

    func reload() async {
        let (l, g) = await Task.detached {
            let l: [ListInfo] = decode(MobileLists(dataDir))
            var g: [String: [GroupRow]] = [:]
            for i in l { g[i.id] = decode(MobileListGroups(dataDir, i.id)) }
            return (l, g)
        }.value
        lists = l
        groups = g
        version += 1
    }

    /// Downloads the lists older than 1 h, then shows them. One at a time: at launch the guide asks twice.
    func refreshStale() async {
        guard !refreshingStale else { return }
        refreshingStale = true
        defer { refreshingStale = false }
        await Task.detached { MobileListsRefreshStale(dataDir) }.value
        await reload()
    }

    /// A node's rows from the stored copies; Live's come from the poll.
    func channels(_ node: GuideNode) async -> [ListChannel] {
        switch node {
        case .live:
            if case let .rows(r) = live { return r }
            return []
        case .recent:
            let e: [Recent] = await Task.detached { decode(MobileHistory(dataDir)) }.value
            recentAt = Dictionary(e.map { ($0.id, $0.at) }, uniquingKeysWith: { a, _ in a })
            return e.map { ListChannel(id: $0.id, name: $0.name) }
        case let .search(q):
            if q.isEmpty { return [] }
            return await Task.detached { decode(MobileListSearch(dataDir, q)) }.value
        case let .group(list, name):
            return await Task.detached { decode(MobileListChannels(dataDir, list, name)) }.value
        default:
            return []
        }
    }

    /// Polls Live while the app is in the foreground: each poll lets the core refresh its stalest counts.
    func startLive() {
        guard poll == nil else { return }
        poll = Task { [weak self] in
            while !Task.isCancelled {
                let (l, p) = await Task.detached { parseLive(MobileLive(dataDir, cacheDir)) }.value
                guard let self, !Task.isCancelled else { return }
                live = l
                peers = p
                let wait: UInt64 = if case .waiting = l { waitingEvery } else { liveEvery }
                try? await Task.sleep(nanoseconds: wait * 1_000_000_000)
            }
        }
    }

    func stopLive() {
        poll?.cancel()
        poll = nil
    }

    /// Add (original nil) or edit: the core decides rename vs re-download. The error code, nil when saved.
    func save(_ original: ListInfo?, name: String, url: String) async -> String? {
        let err = await Task.detached { () -> String? in
            var e: NSError?
            if let original { _ = MobileListsEdit(dataDir, original.id, url, name, &e) } else { _ = MobileListsAdd(dataDir, url, name, &e) }
            return e.map(\.localizedDescription) // gomobile: the Go error's text, a code
        }.value
        if err == nil { await reload() }
        return err
    }

    /// The error code, nil when removed (already gone counts as removed).
    func remove(_ id: String) async -> String? {
        let err = await Task.detached { () -> String? in
            var e: NSError?
            MobileListsRemove(dataDir, id, &e)
            return e?.localizedDescription
        }.value
        await reload()
        return err == "not_found" ? nil : err
    }

    func refresh(_ id: String) async {
        await Task.detached { _ = MobileListsRefresh(dataDir, id, true) }.value
        await reload()
    }

    func forget(_ id: String) async {
        await Task.detached { MobileForget(dataDir, id) }.value
    }
}

/// The Gestionar listas sheet, with a link to add when it opens for one.
struct Manage: Identifiable {
    var prefill = ""
    var id: String { prefill }
}
