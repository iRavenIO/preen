import Foundation
import PreenKit
import UserNotifications

/// Posts the alerts as macOS notifications. A notification has only words: no
/// button, no category, nothing that removes, frees or quits anything. A click
/// on it calls `onOpen` with the screen the alert names.
///
/// A process without a bundle identifier (a test, `swift run`) has no
/// notification centre: there it never asks, says "not allowed" and posts nothing.
public final class SystemAlertPoster: NSObject, AlertPoster, UNUserNotificationCenterDelegate, @unchecked Sendable {
    /// Called on the main actor when the person clicks an alert.
    @MainActor public var onOpen: (@MainActor (AlertTarget) -> Void)?

    private let hasBundle: Bool

    public override init() {
        hasBundle = Bundle.main.bundleIdentifier != nil
        super.init()
        if hasBundle { UNUserNotificationCenter.current().delegate = self }
    }

    public func allowed() async -> Bool {
        guard hasBundle else { return false }
        let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        return status == .authorized || status == .provisional
    }

    public func ask() async -> Bool {
        guard hasBundle else { return false }
        return (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound])) ?? false
    }

    public func post(_ alert: PostedAlert) async {
        guard hasBundle else { return }
        let content = UNMutableNotificationContent()
        content.title = alert.title
        content.body = alert.body
        content.userInfo = ["target": alert.target.rawValue]
        // One identifier per kind: a newer alert of the same kind takes the place of the older one.
        let request = UNNotificationRequest(identifier: "preen.\(alert.kind.rawValue)", content: content, trigger: nil)
        try? await UNUserNotificationCenter.current().add(request)
    }

    public func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let raw = response.notification.request.content.userInfo["target"] as? String
        guard let target = raw.flatMap(AlertTarget.init(rawValue:)) else { return }
        await MainActor.run { onOpen?(target) }
    }
}
