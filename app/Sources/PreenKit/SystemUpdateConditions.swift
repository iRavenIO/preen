import Foundation
import IOKit.ps
import Network

/// The real power and connection of this Mac. Nothing is asked over the network.
public struct SystemUpdateConditions: UpdateConditions {
    /// On battery below this share nothing is downloaded by itself.
    public static let leastPercent = 30

    public init() {}

    public func hold() async -> UpdateHold? {
        let (percent, onBattery) = Self.battery()
        if let why = Self.hold(percent: percent, onBattery: onBattery, lowPower: ProcessInfo.processInfo.isLowPowerModeEnabled) { return why }
        let path = await Self.path()
        if path.status != .satisfied { return .offline }
        return path.isExpensive || path.isConstrained ? .metered : nil
    }

    static func hold(percent: Int, onBattery: Bool, lowPower: Bool) -> UpdateHold? {
        onBattery && (lowPower || percent < leastPercent) ? .battery : nil
    }

    /// A Mac without a battery reads as on mains.
    private static func battery() -> (Int, Bool) {
        guard let info = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
              let list = IOPSCopyPowerSourcesList(info)?.takeRetainedValue() as? [CFTypeRef] else { return (100, false) }
        for s in list {
            guard let d = IOPSGetPowerSourceDescription(info, s)?.takeUnretainedValue() as? [String: Any],
                  d[kIOPSTypeKey] as? String == kIOPSInternalBatteryType else { continue }
            let most = d[kIOPSMaxCapacityKey] as? Int ?? 100
            let percent = most > 0 ? (d[kIOPSCurrentCapacityKey] as? Int ?? 0) * 100 / most : 0
            return (percent, d[kIOPSPowerSourceStateKey] as? String == kIOPSBatteryPowerValue)
        }
        return (100, false)
    }

    /// The first answer of macOS about the connection.
    private static func path() async -> NWPath {
        let monitor = NWPathMonitor()
        defer { monitor.cancel() }
        let paths = AsyncStream<NWPath> { c in
            monitor.pathUpdateHandler = { c.yield($0) }
            monitor.start(queue: DispatchQueue(label: "preen.update-conditions"))
        }
        for await p in paths { return p }
        return monitor.currentPath
    }
}
