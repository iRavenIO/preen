import PreenKit
import SwiftUI

/// The words of the lock.
public enum OwnerLockText {
    public static let section = "Password"
    public static let locked = "Locked"
    public static let lockNow = "Lock Now"
    public static let unlock = "Unlock…"
    public static let askAgain = "Ask for the password again"
    public static let lockedDetail = "Administrator actions ask for Touch ID or your password."
    public static let everyTimeDetail = "Every administrator action asks for Touch ID or your password."
    public static let openDetail = "Administrator actions do not ask until then. Preen locks earlier when the screen locks or the Mac sleeps."
    public static let settingDetail = "How long Preen remembers that it was you. It always asks again after the screen locked or the Mac slept."

    public static func unlocked(until: Date) -> String {
        "Unlocked until \(until.formatted(date: .omitted, time: .shortened))"
    }

    @MainActor static func title(_ lock: OwnerLockModel) -> String { lock.openUntil.map(unlocked(until:)) ?? locked }

    public static func name(_ time: OwnerLockTime) -> String {
        switch time {
        case .everyTime: "Every time"
        case .one: "After 1 minute"
        case .hour: "After 1 hour"
        default: "After \(time.rawValue) minutes"
        }
    }
}

/// The lock at the foot of the sidebar: an open or a closed padlock. It opens the panel below.
struct OwnerLockRow: View {
    let lock: OwnerLockModel
    var selection: Namespace.ID
    var rail = false
    var dims = true
    @State private var shown = false

    var body: some View {
        VStack(spacing: 0) {
            Rectangle().fill(Palette.hairline).frame(height: 1)
            SidebarRow(id: lock.openUntil == nil ? "lock" : "lock-open", title: OwnerLockText.title(lock), chosen: false,
                       selection: selection, rail: rail, dims: dims) { shown = true }
                .popover(isPresented: $shown, arrowEdge: .trailing) { OwnerLockPanel(lock: lock) }
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
        }
    }
}

/// What the lock says and offers: lock now, unlock, and how long a check counts.
struct OwnerLockPanel: View {
    let lock: OwnerLockModel
    static let width: CGFloat = 320

    private var detail: String {
        if lock.openUntil != nil { return OwnerLockText.openDetail }
        return lock.canUnlock ? OwnerLockText.lockedDetail : OwnerLockText.everyTimeDetail
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(OwnerLockText.title(lock)).font(Typo.heading).foregroundStyle(Palette.text)
                Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if lock.openUntil != nil {
                Button(OwnerLockText.lockNow) { lock.lockNow() }.buttonStyle(ChipButtonStyle())
            } else if lock.canUnlock {
                Button(OwnerLockText.unlock) { Task { await lock.unlock() } }.buttonStyle(ChipButtonStyle())
                    .disabled(lock.asking)
            }
            Rectangle().fill(Palette.hairline).frame(height: 1)
            HStack {
                Text(OwnerLockText.askAgain).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                OwnerLockChoice(lock: lock)
            }
            if let line = lock.line {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(Gap.m)
        .frame(width: Self.width, alignment: .leading)
    }
}

/// The time, chosen from a menu. A longer one asks for the password before it holds.
struct OwnerLockChoice: View {
    let lock: OwnerLockModel

    var body: some View {
        SettingsChoice(OwnerLockText.askAgain, choices: OwnerLockTime.allCases,
                       chosen: Binding(get: { lock.time }, set: { next in Task { await lock.choose(next) } }),
                       name: OwnerLockText.name)
            .disabled(lock.asking)
    }
}

/// The same choice in Settings.
struct OwnerLockSettings: View {
    let lock: OwnerLockModel

    var body: some View {
        SettingsSection(OwnerLockText.section) {
            SettingsRow(OwnerLockText.askAgain, detail: OwnerLockText.settingDetail, status: lock.line) {
                OwnerLockChoice(lock: lock)
            }
        }
    }
}
