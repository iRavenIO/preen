import SwiftUI
import PreenKit

/// The Place field of the Add Rule sheet: a search field "Country or city" with up to eight matches
/// under it. The arrow keys move, Return or a click picks. A picked place shows as a chip with a small "x".
struct FirewallPlaceField: View {
    let search: GeoSearchModel
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            if let p = search.picked {
                chip(p)
            } else {
                field
                if !search.results.isEmpty { matches }
                if search.noMatch {
                    Text(FirewallText.noPlace).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("fw-place-none", FirewallText.noPlace)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .testMark("fw-place-results", search.results.map(FirewallText.placeTitle).joined(separator: "|"))
        .testMark("fw-place-picked", search.picked.map(FirewallText.placeTitle) ?? "")
    }

    private var text: Binding<String> {
        Binding(get: { search.text }, set: { search.setText($0) })
    }

    @ViewBuilder private var field: some View {
        Group {
            if staticRender {
                Text(search.text.isEmpty ? FirewallText.placePrompt : search.text).font(Typo.body)
                    .foregroundStyle(search.text.isEmpty ? Palette.tertiary : Palette.text)
            } else {
                TextField("", text: text).textFieldStyle(.plain).font(Typo.body).fieldHint(FirewallText.placePrompt, shown: text.wrappedValue.isEmpty)
                    .foregroundStyle(Palette.text)
                    .accessibilityLabel(FirewallText.valueLabel)
                    .onSubmit { search.pickHighlighted() }
                    .onKeyPress(.downArrow) { search.move(by: 1); return .handled }
                    .onKeyPress(.upArrow) { search.move(by: -1); return .handled }
                    .task(id: search.text) { await search.search() }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.chip))
        .recordFrame("firewall-place-field")
    }

    private var matches: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(search.results.enumerated()), id: \.element.id) { i, p in
                Button { search.pick(p) } label: {
                    Text(FirewallText.placeTitle(p)).font(Typo.body).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.tail)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, Gap.m).padding(.vertical, Gap.xs)
                        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
                            .fill(i == search.highlight ? Palette.chip : Color.clear))
                        .contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .recordFrame("firewall-place:\(p.id)")
            }
        }
        .padding(Gap.xxs)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1))
        .testMark("fw-place-highlight", "\(search.highlight)")
    }

    private func chip(_ p: GeoPlace) -> some View {
        HStack(spacing: Gap.xs) {
            Text(FirewallText.placeTitle(p)).font(Typo.body).foregroundStyle(Palette.text).lineLimit(1)
            Button { search.clear() } label: {
                Image(systemName: "xmark").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
                    .frame(width: 16, height: 16).contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityLabel(FirewallText.clearPlace)
            .recordFrame("firewall-place-clear")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.xs)
        .background(Capsule().fill(Palette.chip))
    }
}
