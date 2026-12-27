import Foundation

/// The words of the network filter.
public enum FilterText {
    public static let title = "Network filter"
    public static let openSettings = "Open System Settings"
    public static let update = "Update"
    public static let show = "Show"
    public static let turnOnReason = "turn the network filter on"
    public static let turnOffReason = "turn the network filter off"
    public static let restart = "Restart your Mac to finish."
    public static let restartAfterRemove = "The network filter turns off after a restart. Restart your Mac to finish."

    public static let busyForRemove = "The network filter is being changed. The helper stays. Try again in a moment."
    public static let monitorIsOff = "Real-time protection is off now. Turn it on again under Malware."
    public static func helperStays(_ why: String) -> String {
        "The helper stays, because the network filter could not be turned off. \(why)"
    }

    public static func extensionStays(_ why: String) -> String {
        "The helper stays. The network filter is off, but its extension could not be removed. \(why)"
    }

    public static func line(_ state: FilterState) -> String {
        switch state {
        case .notBundled: "This copy of Preen has no network filter."
        case .notInApplications: "Move Preen to the Applications folder first."
        case .needsHelper: "The network filter needs Preen's helper."
        case .helperTooOld: "Update Preen's helper to use the network filter."
        case .notAdmin: "Only an administrator of this Mac can turn the network filter on."
        case .off: "Blocks single apps from the network. Preen can only do this with a network filter, which macOS asks you to allow."
        case .turningOn: "Turning the network filter on."
        case .waitingForApproval: "Switch on Preen's network filter in System Settings, under Network Extensions."
        case .turnedOff: "The network filter is turned off in System Settings."
        case .notAllowed: "The network filter is allowed but off. Turn it on to finish."
        case .unknown: "macOS did not say whether the network filter is on."
        case .notConnected: "The filter is on, but it is not connected to Preen's helper."
        case .takingRules: "The filter is on. Preen is waiting for it to take the rules."
        case .on: "The network filter is on."
        case .fault: "The network filter has a fault. Rules for apps may not work."
        case .noRules: "Apps are not blocked: the filter has no rules."
        case .older: "The network filter is from an older Preen. Your changes to rules for apps do not reach it until it is updated."
        case .newer: "The network filter is from a newer Preen than this one."
        case .afterRestart: restart
        }
    }

    public static func sentence(for error: MonitorError) -> String {
        switch error {
        case .missingEntitlement: "This copy of Preen is not allowed to use a network filter."
        case .wrongPlace: line(.notInApplications)
        case .notFound: "macOS did not find the network filter inside Preen."
        case .missingIdentifier: "The network filter inside Preen has no name, so macOS refused it."
        case .duplicate: "macOS found the network filter twice and refused it."
        case .unknownCategory: "macOS does not know this kind of filter."
        case .badSignature: "The signature of the network filter is not valid."
        case .invalid: "macOS checked the network filter and refused it."
        case .forbidden: "A rule on this Mac does not allow the network filter."
        case .cancelled: "The request was cancelled."
        case .superseded: "A newer request took the place of this one."
        case .needsAuthorization: "macOS needs an administrator to allow this."
        case .newerInstalled: line(.newer)
        case .other: "macOS could not do this with the network filter."
        }
    }

    public static func sentence(for error: FilterError) -> String {
        switch error {
        case .notAllowed: "macOS was not allowed to change the network filter."
        case .invalid: "macOS refused the settings of the network filter."
        case .stale: "The filter's settings changed meanwhile. Try again."
        case .cannotRemove: "macOS does not let Preen remove this filter."
        case .internalFault: "macOS had a fault while it saved the filter. Try again."
        case .other: "macOS could not change the network filter."
        }
    }
}
