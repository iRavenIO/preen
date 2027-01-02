import Foundation
import PreenKit
import UserNotifications

/// Posts the alerts as macOS notifications. A notification has only words, and
/// nothing on it removes or frees anything. One kind has buttons: the message
/// about updates that are ready, with "Quit and Install" and "Later". A click
/// on a notification calls `onOpen` with the screen the alert names and its detail (for a
/// blocked site, the id of its card of "Blocked").
///
/// A process without a bundle identifier (a test, `swift run`) has no
/// notification centre: there it never asks, says "not allowed" and posts nothing.
public final class SystemAlertPoster: NSObject, AlertPoster, UNUserNotificationCenterDelegate, @unchecked Sendable {
    /// Called on the main actor when the person clicks an alert.
    @MainActor public var onOpen: (@MainActor (AlertTarget, String) -> Void)?

    /// Called on the main actor when the person presses a button of a notification.
    @MainActor public var onButton: (@MainActor (AlertButton) async -> Void)?

    private static let updatesCategory = "preen.updates"
    private let hasBundle: Bool

    public override init() {
        hasBundle = Bundle.main.bundleIdentifier != nil
        super.init()
        guard hasBundle else { return }
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        // "Quit and Install" closes apps, so a locked Mac asks for its password first.
        center.setNotificationCategories([UNNotificationCategory(identifier: Self.updatesCategory, actions: [
            UNNotificationAction(identifier: AlertButton.quitAndInstall.rawValue, title: UpdatesText.quitAndInstall,
                                 options: .authenticationRequired),
            UNNotificationAction(identifier: AlertButton.later.rawValue, title: UpdatesText.later),
        ], intentIdentifiers: [])])
    }

    public func allowed() async -> Bool {
        guard hasBundle else { return false }
        let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        return status == .authorized || status == .provisional
    }

    public func permission() async -> NotificationPermission {
        guard hasBundle else { return .denied }
        switch await UNUserNotificationCenter.current().notificationSettings().authorizationStatus {
        case .notDetermined: return .notAsked
        case .authorized, .provisional, .ephemeral: return .allowed
        default: return .denied
        }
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
        content.userInfo = ["target": alert.target.rawValue, "detail": alert.detail]
        if !alert.buttons.isEmpty { content.categoryIdentifier = Self.updatesCategory }
        // Mostly one identifier per kind: a newer alert of the same kind takes the place of the older one.
        let request = UNNotificationRequest(identifier: alert.identifier, content: content, trigger: nil)
        try? await UNUserNotificationCenter.current().add(request)
    }

    /// macOS shows nothing for the app in front unless its delegate says so.
    public func userNotificationCenter(_ center: UNUserNotificationCenter,
                                       willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }

    public func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        if let button = AlertButton(rawValue: response.actionIdentifier) {
            await pressed(button)
            return
        }
        let raw = response.notification.request.content.userInfo["target"] as? String
        guard let target = raw.flatMap(AlertTarget.init(rawValue:)) else { return }
        let detail = response.notification.request.content.userInfo["detail"] as? String ?? ""
        await MainActor.run { onOpen?(target, detail) }
    }

    @MainActor private func pressed(_ button: AlertButton) async { await onButton?(button) }
}
