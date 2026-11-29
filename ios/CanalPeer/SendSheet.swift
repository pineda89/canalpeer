import Network
import SwiftUI

/// A CanalPeer TV on the LAN, as it advertises itself (_canalpeer._tcp). DLNA
/// TVs are Android's only: finding them takes multicast, which iOS gives only
/// to apps Apple approved for it.
struct TV: Identifiable {
    let name: String
    let endpoint: NWEndpoint
    var id: String { name }
}

private final class TVFinder: ObservableObject {
    @Published var tvs: [TV] = []
    private var browser: NWBrowser?

    func start() {
        let b = NWBrowser(for: .bonjour(type: "_canalpeer._tcp", domain: nil), using: .tcp)
        b.browseResultsChangedHandler = { [weak self] results, _ in
            self?.tvs = results.compactMap { r in
                guard case let .service(name, _, _, _) = r.endpoint else { return nil }
                return TV(name: name, endpoint: r.endpoint)
            }.sorted { $0.name.lowercased() < $1.name.lowercased() }
        }
        b.start(queue: .main)
        browser = b
    }

    func stop() {
        browser?.cancel()
        browser = nil
    }
}

/// POSTs to the TV's receiver; true on 200. A plain connection, as Android's:
/// the receiver listens on IPv4 only, and the system's HTTP refuses cleartext.
func post(_ tv: TV, _ path: String, _ body: String = "") async -> Bool {
    await withCheckedContinuation { done in
        let params = NWParameters.tcp
        (params.defaultProtocolStack.internetProtocol as? NWProtocolIP.Options)?.version = .v4
        let c = NWConnection(to: tv.endpoint, using: params)
        var finished = false // every callback runs on the main queue
        func finish(_ ok: Bool) {
            guard !finished else { return }
            finished = true
            c.cancel()
            done.resume(returning: ok)
        }
        c.stateUpdateHandler = { state in
            switch state {
            case .ready:
                let b = Data(body.utf8)
                let head = "POST \(path) HTTP/1.0\r\nHost: canalpeer\r\nContent-Type: application/json\r\nContent-Length: \(b.count)\r\n\r\n"
                c.send(content: Data(head.utf8) + b, completion: .contentProcessed { _ in })
                c.receive(minimumIncompleteLength: 12, maximumLength: 512) { data, _, _, _ in
                    let status = data.flatMap { String(data: $0, encoding: .utf8) }?.split(separator: " ").dropFirst().first
                    finish(status == "200") // "HTTP/1.0 200 OK"
                }
            case .failed: finish(false)
            default: break
            }
        }
        c.start(queue: .main)
        DispatchQueue.main.asyncAfter(deadline: .now() + 4) { finish(false) }
    }
}

/// Send to TV: looks for CanalPeer TVs while open; one that took the channel goes to sent.
struct SendSheet: View {
    let id: String
    let sent: (TV) -> Void
    @StateObject private var finder = TVFinder()
    @State private var busy = false
    @State private var failed: String?

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.bg.ignoresSafeArea()
            VStack(alignment: .leading, spacing: 12) {
                Text(t("send_to_tv")).font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink)
                    .padding(.bottom, 8)
                if finder.tvs.isEmpty {
                    Text(t("send_searching")).font(.outfit(.body)).foregroundStyle(Color.muted)
                }
                ForEach(finder.tvs) { tv in
                    Button {
                        busy = true
                        failed = nil
                        Task {
                            let ok = await post(tv, "/play", "{\"id\":\"\(id)\"}")
                            busy = false
                            if ok { sent(tv) } else { failed = tv.name }
                        }
                    } label: {
                        HStack {
                            Text(tv.name).font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
                            Spacer()
                            Text(t("send_kind_canalpeer")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                        }
                        .padding(.horizontal, 14).frame(minHeight: 56)
                        .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
                    }
                    .disabled(busy)
                }
                if let failed {
                    Text(t("send_failed", failed)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                }
            }
            .padding(24)
        }
        .presentationDetents([.medium])
        .onAppear { finder.start() }
        .onDisappear { finder.stop() }
    }
}

/// The phone after sending the channel to a TV: which TV, and Stop. Closing
/// leaves the TV playing.
struct PlayingOn: View {
    let tv: TV
    let close: () -> Void
    @State private var busy = false
    @State private var failed = false

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            VStack(spacing: 20) {
                Image(systemName: "tv").font(.system(size: 44)).foregroundStyle(Color.accent).accessibilityHidden(true)
                Text(t("playing_on", tv.name)).font(.outfit(.title3)).foregroundStyle(Color.text)
                    .multilineTextAlignment(.center)
                Button(t("send_stop")) {
                    busy = true
                    failed = false
                    Task {
                        let ok = await post(tv, "/stop")
                        busy = false
                        if ok { close() } else { failed = true }
                    }
                }
                .buttonStyle(AccentButton()).disabled(busy)
                if failed {
                    Text(t("send_failed", tv.name)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                }
            }
            .frame(maxWidth: 420).padding(24)
        }
        .overlay(alignment: .topLeading) {
            Button(action: close) {
                Image(systemName: "xmark").font(.system(size: 24)).frame(width: 56, height: 56)
            }
            .foregroundStyle(Color.ink).padding(.horizontal).accessibilityLabel(t("stop"))
        }
        .onTapGesture {} // the player's tap-for-controls stays under this screen
    }
}
