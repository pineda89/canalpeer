import AVFoundation
import Mobile
import SwiftUI

@main
struct CanalPeerApp: App {
    @UIApplicationDelegateAdaptor private var appDelegate: AppDelegate

    init() {
        // Plays with the silent switch on, like any video app.
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        MobileSetVpn(vpnMode, dataDir) // before anything goes out
        MobileSetUpload(uploadLevel)
        MobileReportOpen("ios", appVersion, vpnMode, dataDir)
        MobileSync(cacheDir)
    }

    var body: some Scene {
        WindowGroup { GuideView() }
    }
}

/// Owns the allowed orientations, so the player's full-screen button can pin landscape.
final class AppDelegate: NSObject, UIApplicationDelegate {
    static var orientations: UIInterfaceOrientationMask = .allButUpsideDown

    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        Self.orientations
    }
}

struct Channel: Identifiable { let id: String }

let cacheDir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].path

/// Where the core keeps the played channels and WARP's account: persistent
/// (iOS may empty the caches), and out of the backups so it never leaves the device.
let dataDir: String = {
    var dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    var values = URLResourceValues()
    values.isExcludedFromBackup = true
    try? dir.setResourceValues(values)
    return dir.path
}()

/// How the app reaches the network: "auto" (direct, WARP if nothing connects), "on" or "off".
let vpnModeKey = "vpn_mode"
var vpnMode: String { UserDefaults.standard.string(forKey: vpnModeKey) ?? "auto" }

/// How much the app shares with other viewers, a slider from none to unlimited (the core's ids).
let uploadLevelKey = "upload_level"
let uploadLevels = ["off", "0.5", "1", "3", "5", "unlimited"]
var uploadLevel: String { UserDefaults.standard.string(forKey: uploadLevelKey) ?? "unlimited" }

/// The core's own parsing: a content id or any acestream:// link, nil if neither.
func normalize(_ s: String) -> String? {
    var err: NSError?
    let id = MobileNormalize(s.trimmingCharacters(in: .whitespacesAndNewlines), &err)
    return err == nil && !id.isEmpty ? id : nil
}

let appVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""

/// A text in the viewer's language. The texts are Android's own
/// (scripts/ios-strings.py), under the same names.
func t(_ key: String, _ args: CVarArg...) -> String {
    String(format: NSLocalizedString(key, comment: ""), arguments: args)
}
