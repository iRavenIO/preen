import AppKit

/// Tells where an app was that has just ended. It only listens: it starts, ends and asks nothing.
@MainActor
enum AppEndWatcher {
    static func start(_ ended: @escaping @MainActor (String) -> Void) {
        let ws = NSWorkspace.shared.notificationCenter
        let key = NSWorkspace.applicationUserInfoKey
        let name = NSWorkspace.didTerminateApplicationNotification
        ws.addObserver(forName: name, object: nil, queue: .main) { note in
            guard let path = (note.userInfo?[key] as? NSRunningApplication)?.bundleURL?.path else { return }
            MainActor.assumeIsolated { ended(path) }
        }
    }
}
