import Foundation
import Observation

/// The Place field of the Add Rule sheet: the text typed, the matches of `geo_search`, the one picked.
/// A search waits 250 ms without a key and needs 2 characters; an answer for older text is dropped. The pause is
/// handed in, so tests do not sleep.
@MainActor @Observable
public final class GeoSearchModel {
    /// The pause after the last key before a search is sent.
    public static let pause: Duration = .milliseconds(250)
    /// The fewest characters a search is sent for.
    public static let minimum = 2
    /// The most matches listed under the field.
    public static let shown = 8
    /// The most matches asked of the engine.
    public static let limit = 20

    /// The text in the field.
    public private(set) var text = ""
    /// The matches listed under the field, at most eight.
    public private(set) var results: [GeoPlace] = []
    /// The place picked; nil until one is.
    public private(set) var picked: GeoPlace?
    /// The match the arrow keys point at.
    public private(set) var highlight = 0
    /// False once the engine said that it has no country names; the window then offers its own.
    public private(set) var countriesAvailable = true
    /// True when the last search for the text shown found nothing.
    public private(set) var noMatch = false

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    /// Counts the texts typed: an answer for an older one is dropped.
    @ObservationIgnored private var generation = 0

    public init(client: any EngineService, sleep: @escaping @Sendable (Duration) async throws -> Void) {
        self.client = client; self.sleep = sleep
    }

    private var query: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The person typed: the old matches and the pick go, a new search is due.
    public func setText(_ t: String) {
        guard t != text else { return }
        text = t
        generation += 1
        picked = nil
        noMatch = false
        results = []; highlight = 0
    }

    /// Waits the pause, then sends `geo_search` for the text, when it has at least two characters and did not change
    /// in the meantime. An answer for text that changed since is dropped.
    public func search() async {
        let g = generation
        guard query.count >= Self.minimum else {
            results = []; noMatch = false; highlight = 0
            return
        }
        do { try await sleep(Self.pause) } catch { return }
        guard g == generation, picked == nil else { return }
        let q = String(query.prefix(64))
        let page = try? await client.geoSearch(query: q, limit: Self.limit)
        guard g == generation, picked == nil else { return }
        countriesAvailable = page?.countriesAvailable ?? true
        let own = countriesAvailable ? [] : Self.countries(matching: q)
        results = Array((own + (page?.places ?? [])).prefix(Self.shown))
        highlight = 0
        noMatch = page != nil && results.isEmpty
    }

    /// The countries of the system whose name holds the text, for a rule made before Preen has the country table.
    static func countries(matching query: String) -> [GeoPlace] {
        Locale.Region.isoRegions.map(\.identifier).filter { $0.count == 2 && $0.allSatisfy(\.isLetter) }
            .map { ($0, FirewallText.countryName($0)) }
            .filter { $0.1 != $0.0 && $0.1.localizedCaseInsensitiveContains(query) }
            .sorted { $0.1.localizedStandardCompare($1.1) == .orderedAscending }
            .map { GeoPlace(kind: "country", value: $0.0, name: $0.1, country: $0.0, countryName: $0.1) }
    }

    /// Picks one match: it shows as a chip and the list goes.
    public func pick(_ p: GeoPlace) {
        picked = p
        results = []
        noMatch = false
        highlight = 0
    }

    /// Picks the match the arrow keys point at.
    public func pickHighlighted() {
        guard results.indices.contains(highlight) else { return }
        pick(results[highlight])
    }

    /// The "x" of the chip: the pick goes, the text stays for a new search.
    public func clear() {
        picked = nil
        generation += 1
    }

    /// Moves the highlight one match down (`by` 1) or up (`by` -1), staying inside the list.
    public func move(by step: Int) {
        guard !results.isEmpty else { return }
        highlight = min(max(0, highlight + step), results.count - 1)
    }

    /// The rule of the picked place: a country by its code, a city by its "CC/Name". Nil before a pick.
    public func rule(action: String, direction: String) -> FwNewRule? {
        guard let p = picked, !p.value.isEmpty else { return nil }
        if p.isCity { return FwNewRule(action: action, kind: "city", value: p.value, direction: direction) }
        return FwNewRule(action: action, kind: "country", value: p.value.uppercased(), direction: direction)
    }
}
