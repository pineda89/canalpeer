import Mobile
import SwiftUI
import UIKit

/// A channel's logo, the name's initial until it loads or when there is none.
struct LogoView: View {
    let url: String
    let name: String
    @State private var image: UIImage?

    var body: some View {
        ZStack {
            if let image {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                RoundedRectangle(cornerRadius: 4).fill(Color.white.opacity(0.19))
                Text(initial).font(.outfit(.caption, .bold)).foregroundStyle(Color.muted)
            }
        }
        .frame(width: 40, height: 26)
        .task(id: url) {
            image = Logos.shared.cached(url)
            if image == nil { image = await Logos.shared.load(url) }
        }
        .accessibilityHidden(true)
    }

    private var initial: String {
        name.first { $0.isLetter || $0.isNumber }.map { String($0).uppercased() } ?? "·"
    }
}

/// The core fetches the logos and keeps them on disk; this keeps small images in memory.
/// One fetch per URL however many rows show it: offline, each would wait its full timeout.
@MainActor final class Logos {
    static let shared = Logos()
    private let cache = NSCache<NSString, UIImage>()
    private var failed = Set<String>() // not an image: the initial stays
    private var pending: [String: (op: Operation, waiters: [UUID: CheckedContinuation<UIImage?, Never>])] = [:]
    private let queue: OperationQueue = {
        let q = OperationQueue()
        q.maxConcurrentOperationCount = 3
        return q
    }()

    init() { cache.countLimit = 400 }

    func cached(_ url: String) -> UIImage? { cache.object(forKey: url as NSString) }

    func load(_ url: String) async -> UIImage? {
        if url.isEmpty || failed.contains(url) { return nil }
        let token = UUID()
        return await withTaskCancellationHandler {
            await withCheckedContinuation { c in
                if let cached = cached(url) { return c.resume(returning: cached) }
                if pending[url] != nil { pending[url]!.waiters[token] = c; return }
                let op = BlockOperation {
                    // A failed download is the core's to remember (a 4xx) or retry (offline).
                    let data = MobileLogo(cacheDir, url, nil)
                    let img = data.flatMap { UIImage(data: $0) }
                    let small = img.flatMap { $0.preparingThumbnail(of: fit($0.size)) } ?? img
                    Task { @MainActor in self.finish(url, small, notImage: data != nil && img == nil) }
                }
                pending[url] = (op, [token: c])
                queue.addOperation(op)
            }
        } onCancel: {
            Task { @MainActor in self.drop(url, token) }
        }
    }

    private func finish(_ url: String, _ img: UIImage?, notImage: Bool) {
        if let img { cache.setObject(img, forKey: url as NSString) }
        if notImage { failed.insert(url) }
        pending.removeValue(forKey: url)?.waiters.values.forEach { $0.resume(returning: img) }
    }

    // A row scrolled away: nobody else waiting means no fetch.
    private func drop(_ url: String, _ token: UUID) {
        guard let c = pending[url]?.waiters.removeValue(forKey: token) else { return }
        c.resume(returning: nil)
        if pending[url]?.waiters.isEmpty == true, let op = pending.removeValue(forKey: url)?.op { op.cancel() }
    }
}

// Twice a row's 40×26 pt logo at 3x, aspect kept.
private func fit(_ s: CGSize) -> CGSize {
    let k = min(1, 240 / max(s.width, s.height, 1))
    return CGSize(width: s.width * k, height: s.height * k)
}
