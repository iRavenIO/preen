import SwiftUI
import PreenKit

/// The head of every page: the title with the actions at the top right, and one lead sentence. The title stands alone, so
/// that it, the lead, the tools and the cards begin at the same place, `Metrics.pageEdge`.
struct PageHead<Actions: View>: View {
    let title: String
    let lead: String
    @ViewBuilder var actions: Actions

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            HStack(spacing: Gap.m) {
                Text(title).font(Typo.title).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                    .recordFrame("page-title")
                Spacer(minLength: Gap.m)
                HStack(spacing: Gap.s) { actions }.fixedSize()
            }
            if !lead.isEmpty {
                Text(lead).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable, alignment: .leading)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The head of a list page (Apps, Extensions, Updates): the title with the actions at the top right, one lead
/// sentence, and one row of tools below.
struct ListPageHead<Actions: View, Tools: View>: View {
    let title: String
    let lead: String
    @ViewBuilder var actions: Actions
    @ViewBuilder var tools: Tools

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            PageHead(title: title, lead: lead) { actions }
            tools.padding(.top, Gap.s)
        }
        .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The filters on a line of their own, and under them the sort at the left and the search at the right. Without filters
/// there is one line.
struct ListTools<Filters: View, Sort: View, Search: View>: View {
    @ViewBuilder var filters: Filters
    @ViewBuilder var sort: Sort
    @ViewBuilder var search: Search

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            if Filters.self != EmptyView.self { filters }
            HStack(spacing: Gap.s) {
                sort
                Spacer(minLength: Gap.s)
                search.frame(minWidth: 180, maxWidth: 290)
            }
        }
    }
}

/// "Sort by" as one button that opens its choices, the same on every list page. A picture draws the button alone.
struct SortChoice<Value: Hashable>: View {
    let choices: [Value]
    @Binding var chosen: Value
    let title: (Value) -> String
    @Environment(\.staticRender) private var staticRender
    @Environment(\.forceFocusRing) private var forcedRing

    init(choices: [Value], chosen: Binding<Value>, title: @escaping (Value) -> String) {
        self.choices = choices; self._chosen = chosen; self.title = title
    }

    var body: some View {
        Group {
            if staticRender {
                face
            } else {
                Menu {
                    Picker("Sort by", selection: $chosen) {
                        ForEach(choices, id: \.self) { Text(title($0)).tag($0) }
                    }
                    .pickerStyle(.inline).labelsHidden()
                } label: { face }
                .menuStyle(.button).buttonStyle(PressableStyle(ringed: true)).menuIndicator(.hidden)
            }
        }
        .fixedSize()
        // One stop for the screen reader: what the list is sorted by, and the press of the menu. macOS drops a value
        // on the menu itself and on an element of its own, but keeps it on the two parts of the menu taken as one.
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Sort by")
        .accessibilityValue(title(chosen))
        .recordFrame("sort-by")
        .testMark("sort-by", title(chosen))
    }

    private var face: some View {
        HStack(spacing: Gap.tight) {
            Text("Sort by").foregroundStyle(Palette.secondary)
            Text(title(chosen)).foregroundStyle(Palette.text)
            Image(systemName: "chevron.up.chevron.down").font(Typo.icon(.s)).foregroundStyle(Palette.secondary)
        }
        .font(Typo.buttonSmall).lineLimit(1)
        .padding(.horizontal, PartSize.buttonPadding)
        .frame(height: Metrics.control)
        .background(Capsule().fill(Palette.chip))
        .contentShape(Capsule())
    }
}

extension SortChoice where Value: RawRepresentable, Value.RawValue == String {
    init(choices: [Value], chosen: Binding<Value>) { self.init(choices: choices, chosen: chosen) { $0.rawValue } }
}

// MARK: Rows that belong together

/// Where a row stands in its `ListCard`: the first and the last follow the corners of the card.
struct CardPlace: Equatable {
    var first = false
    var last = false
    /// True in a list that stands inside another card and has no ground of its own.
    var bare = false
    /// The place of the head of a row that is open: what it opened is below it, so its lower corners are square.
    var opened: CardPlace { CardPlace(first: first, last: false, bare: bare) }

    var shape: UnevenRoundedRectangle {
        let r = bare ? Radius.small : Radius.tile
        let top = first || bare ? r : 0, bottom = last || bare ? r : 0
        return UnevenRoundedRectangle(topLeadingRadius: top, bottomLeadingRadius: bottom, bottomTrailingRadius: bottom,
                                      topTrailingRadius: top, style: .continuous)
    }
}

private struct CardPlaceKey: EnvironmentKey { static let defaultValue: CardPlace? = nil }

extension EnvironmentValues {
    /// Set for a row in a `ListCard`: `rowCard` then draws no ground of its own.
    var cardPlace: CardPlace? {
        get { self[CardPlaceKey.self] }
        set { self[CardPlaceKey.self] = newValue }
    }
}

/// Rows that belong together, in one card: one hairline between two rows, a hover on the whole row. Each row draws its own
/// part of the card, so a long list is built as it scrolls into view. A picture builds all rows at once.
/// With `bare` the list stands inside another card: rows and hairlines only, never a card inside a card.
struct ListCard<Item, ID: Hashable, Row: View>: View {
    private let items: [Item]
    private let id: KeyPath<Item, ID>
    private let bare: Bool
    private let lazy: Bool
    private let lineStart: CGFloat?
    private let lineEnd: CGFloat?
    private let row: (Item) -> Row
    @Environment(\.staticRender) private var staticRender

    /// `lazy` for a long list inside another card. `lineEnd` is the room right of the hairlines, for a bare list that
    /// reaches the edge of its card. `lineStart` is the room left of them, where the rows begin further in.
    init(_ items: [Item], id: KeyPath<Item, ID>, bare: Bool = false, lazy: Bool = false, lineStart: CGFloat? = nil,
         lineEnd: CGFloat? = nil,
         @ViewBuilder row: @escaping (Item) -> Row) {
        self.items = items; self.id = id; self.bare = bare; self.lazy = lazy || !bare; self.lineStart = lineStart; self.lineEnd = lineEnd; self.row = row
    }

    var body: some View {
        if staticRender || !lazy {
            VStack(alignment: .leading, spacing: 0) { rows }
        } else {
            LazyVStack(alignment: .leading, spacing: 0) { rows }
        }
    }

    private var rows: some View {
        let first = items.first?[keyPath: id], last = items.last?[keyPath: id]
        return ForEach(items, id: id) { item in
            let own = item[keyPath: id]
            row(item).modifier(CardRow(place: CardPlace(first: own == first, last: own == last, bare: bare), lineStart: lineStart, lineEnd: lineEnd))
        }
    }
}

extension ListCard where Item: Identifiable, ID == Item.ID {
    init(_ items: [Item], bare: Bool = false, lazy: Bool = false, lineStart: CGFloat? = nil, lineEnd: CGFloat? = nil,
         @ViewBuilder row: @escaping (Item) -> Row) {
        self.init(items, id: \.id, bare: bare, lazy: lazy, lineStart: lineStart, lineEnd: lineEnd, row: row)
    }
}

/// One row's part of the card: the ground, the edge and the hairline below it.
private struct CardRow: ViewModifier {
    let place: CardPlace
    var lineStart: CGFloat?
    var lineEnd: CGFloat?
    @Environment(\.onRaised) private var onRaised
    func body(content: Content) -> some View {
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .environment(\.cardPlace, place)
            .environment(\.onCard, true)
            .background { if !place.bare { place.shape.fill(Palette.tile) } }
            .overlay(alignment: .bottom) {
                if !place.last {
                    Rectangle().fill(onRaised ? Palette.hairlineRaised : Palette.hairline).frame(height: 1)
                        .padding(.leading, lineStart ?? (place.bare ? Gap.s : Gap.m))
                        .padding(.trailing, lineEnd ?? (place.bare ? Gap.s : Gap.m))
                }
            }
            .overlay {
                if !place.bare {
                    CardEdge(place: place).stroke(Palette.hairline, lineWidth: 1).allowsHitTesting(false)
                }
            }
    }
}

/// The line around a card, as far as one row carries it: both sides, and the top or the bottom with its corners.
private struct CardEdge: Shape {
    let place: CardPlace
    func path(in r: CGRect) -> Path {
        let x0 = r.minX + 0.5, x1 = r.maxX - 0.5, y0 = r.minY + 0.5, y1 = r.maxY - 0.5
        let c = min(Radius.tile - 0.5, r.width / 2, r.height / 2)
        // The points of a side reach the edge of the row, so that the sides of two rows meet.
        let top = place.first ? y0 + c : r.minY, bottom = place.last ? y1 - c : r.maxY
        var p = Path()
        p.move(to: CGPoint(x: x0, y: bottom))
        p.addLine(to: CGPoint(x: x0, y: top))
        if place.first {
            p.addArc(tangent1End: CGPoint(x: x0, y: y0), tangent2End: CGPoint(x: x0 + c, y: y0), radius: c)
            p.addLine(to: CGPoint(x: x1 - c, y: y0))
            p.addArc(tangent1End: CGPoint(x: x1, y: y0), tangent2End: CGPoint(x: x1, y: y0 + c), radius: c)
        } else {
            p.move(to: CGPoint(x: x1, y: top))
        }
        p.addLine(to: CGPoint(x: x1, y: bottom))
        if place.last {
            p.addArc(tangent1End: CGPoint(x: x1, y: y1), tangent2End: CGPoint(x: x1 - c, y: y1), radius: c)
            p.addLine(to: CGPoint(x: x0 + c, y: y1))
            p.addArc(tangent1End: CGPoint(x: x0, y: y1), tangent2End: CGPoint(x: x0, y: y1 - c), radius: c)
        }
        return p
    }
}
