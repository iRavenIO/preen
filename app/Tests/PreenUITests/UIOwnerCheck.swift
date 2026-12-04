import Foundation
@testable import PreenKit

/// The owner check of the UI tests. The real one opens the system's Touch ID or password window and waits
/// for a person, so no test may reach it. This one approves at once.
struct UIOwnerCheck: OwnerCheck {
    func confirm(reason: String) async -> OwnerCheckResult { .approved }
}
