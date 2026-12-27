import Foundation

public enum DataPageText {
    public static let title = "Preen's data"
    public static let apps = "Apps"
    public static let server = "Server"
    public static let account = "Account"
    public static let notSignedIn = "Not signed in"
    public static func signedIn(_ address: String) -> String { address.isEmpty ? "Signed in" : "Signed in as \(address)" }
    public static let lastLook = "Last look"
    public static let checkNow = "Check now"
    public static let byItself = "Update by itself"
    public static let kinds = "Data on this Mac"
    public static let missing = "Not on this Mac yet"
    public static let builtIn = "Built in"
    public static let fromServer = "From the server"
    public static let inSettings = "Preen's data and newer versions of your apps are on the Updates page."

    public static let never = "Preen has not looked for newer data yet."
    public static let signInFirst = "Sign in to get newer data."
    public static let looking = "Looking for newer data."
    public static let upToDate = "Everything is up to date."
    public static let upToDateHere = "Everything this server has is up to date."
    public static let serverAway = "The server cannot be reached. Preen goes on with the data it has."
    public static func installed(_ n: Int) -> String {
        n == 0 ? upToDate : n == 1 ? "1 kind of data is new." : "\(n) kinds of data are new."
    }

    public static let whySignIn = "These come from the server after you sign in."
    public static let whyNoServer = "These come from the server, and it cannot be reached."
    public static let whyNotOffered = "This server does not have these."
    public static let whyNoData = ServerText.noData
    public static let whyNextLook = "These arrive with a look for newer data."
}

/// What "Preen's data" shows, worked out from the server model and a clock.
public struct DataPage: Equatable, Sendable {
    public struct Item: Equatable, Sendable, Identifiable {
        public var id: String
        public var name: String
        public var detail: String
    }

    public var host: String
    public var managed: Bool
    public var accountLine: String
    public var signedIn: Bool
    /// Whether the way to the account is offered.
    public var offersAccount: Bool
    public var sentence: String
    /// "today at 14:05"; nil before the first look.
    public var last: String?
    public var next: String?
    public var canCheck: Bool
    /// Nil where there is nothing to switch.
    public var byItself: Bool?
    public var installed: [Item]
    public var missing: [Item]
    public var why: String

    @MainActor
    public static func make(_ server: ServerModel, now: Date, calendar: Calendar = .current,
                            locale: Locale = .current) -> DataPage {
        let account = server.account, updates = server.updates
        let user = account?.user
        func when(_ date: Date) -> String {
            var day = Date.FormatStyle(date: .abbreviated, time: .omitted, locale: locale)
            var time = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale)
            day.timeZone = calendar.timeZone; time.timeZone = calendar.timeZone
            let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now),
                                               to: calendar.startOfDay(for: date)).day ?? 0
            let name = [0: "today", -1: "yesterday", 1: "tomorrow"][days] ?? "on " + date.formatted(day)
            return "\(name) at \(date.formatted(time))"
        }

        let wrong = server.status == .managedWrong
        // The model's plain sentence gives way to the page's, which says that the data stays.
        let reason = server.whyUnreachable == ServerText.unreachable ? nil : server.whyUnreachable
        let noSpace = server.status == .ready && account != nil && updates == nil
        let sentence: String
        if updates?.looking == true { sentence = DataPageText.looking }
        else if account?.problem == AccountText.words(.signedOut) { sentence = AccountText.words(.signedOut) }
        else if wrong { sentence = ServerText.managedWrong }
        else if server.status == .unreachable { sentence = reason ?? DataPageText.serverAway }
        else if noSpace { sentence = ServerText.noData }
        else if user == nil { sentence = DataPageText.signInFirst }
        else if updates == nil { sentence = ServerText.noData }
        else { sentence = updates?.lookResult ?? DataPageText.never }

        let rows = updates?.rows ?? []
        let kinds = rows.isEmpty
            ? server.kinds.map { DataRow(kind: $0.kind, date: $0.date, version: $0.version, source: $0.source) }
            : rows
        let installed = kinds.filter { $0.source != "none" }.map { row in
            let parts = [row.version.map { "Version \($0)" }, row.date,
                         row.source == "built-in" ? DataPageText.builtIn
                             : row.source == "update" ? DataPageText.fromServer : nil,
                         state(row.state), row.helperNote]
            return Item(id: row.kind, name: row.name, detail: parts.compactMap { $0 }.joined(separator: " · "))
        }
        let missing = kinds.filter { $0.source == "none" }.map { row in
            Item(id: row.kind, name: row.name,
                 detail: [DataUpdateText.purpose(of: row.kind), state(row.state)].compactMap { $0 }.joined(separator: " "))
        }
        let why = wrong ? ServerText.managedWrong
            : server.status == .unreachable ? reason ?? DataPageText.whyNoServer
            : noSpace ? DataPageText.whyNoData
            : user == nil ? DataPageText.whySignIn
            : !missing.isEmpty && kinds.allSatisfy({ $0.source != "none" || $0.state == .notOffered })
                ? DataPageText.whyNotOffered
            : updates == nil ? DataPageText.whyNoData : DataPageText.whyNextLook

        return DataPage(host: wrong ? ServerText.managedWrong : server.setting.host, managed: server.setting.isManaged,
                        accountLine: user.map { DataPageText.signedIn($0.email) } ?? DataPageText.notSignedIn,
                        signedIn: user != nil, offersAccount: user == nil && !wrong, sentence: sentence,
                        last: updates?.lastLook.map(when),
                        next: user == nil || updates?.byItself != true ? nil : updates?.nextLook.map(when),
                        canCheck: user != nil && updates != nil && updates?.running == false,
                        byItself: updates?.byItself, installed: installed, missing: missing, why: why)
    }

    static func state(_ state: DataRow.State) -> String? {
        switch state {
        case .notChecked: nil
        case .upToDate: "Up to date"
        case .notOffered: "This server does not have it."
        case .updating: "Updating..."
        case .updated: "Updated"
        case .failed(let words): words
        }
    }
}
