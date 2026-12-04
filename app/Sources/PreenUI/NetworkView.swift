import AppKit
import SwiftUI
import PreenKit

/// The Network screen: the map, the engine's quiet lines, then the connections by app. It only reads.
struct NetworkView: View {
    let model: NetworkModel

    var body: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                header
                content
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onAppear { model.start() }
        .onDisappear { model.stop() }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(NetworkText.title).font(Typo.title).foregroundStyle(Palette.text)
            Text(NetworkText.subtitle).font(Typo.lead).foregroundStyle(Palette.secondary)
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .idle, .loading:
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
                quiet(NetworkText.loading)
            }
        case .failed(let message):
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(message).font(Typo.body).foregroundStyle(Palette.secondary)
                Button { Task { await model.retry() } } label: { Text(NetworkText.tryAgain) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("network-try-again")
            }
        case .shown:
            VStack(alignment: .leading, spacing: Gap.m) {
                mapArea
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(Array(model.notes.enumerated()), id: \.offset) { _, line in quiet(line) }
                    if model.refreshFailed { quiet(NetworkText.refreshFailed) }
                    if model.truncated { quiet(NetworkText.truncated) }
                }
            }
            if model.groups.isEmpty {
                Text(NetworkText.empty).font(Typo.body).foregroundStyle(Palette.secondary)
            } else {
                VStack(alignment: .leading, spacing: Gap.l) {
                    ForEach(model.groups) { NetworkGroupView(group: $0) }
                }
            }
        }
    }

    @ViewBuilder private var mapArea: some View {
        if let map = model.map, map.available {
            NetworkMapView(map: map, points: model.points)
        } else {
            quiet(NetworkText.noMap)
        }
    }

    private func quiet(_ line: String) -> some View {
        Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }
}

/// One app and its connections.
struct NetworkGroupView: View {
    let group: NetGroup

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                // The engine sends no app path yet, so the icon is the app's letter.
                AppIcon(path: "", name: group.name, size: 22)
                Text(DisplayText.safe(group.name)).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1)
                Text(NetworkText.connections(group.rows.count)).font(Typo.caption).foregroundStyle(Palette.secondary)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Gap.xs)
            .accessibilityElement(children: .combine)
            RowStack {
                ForEach(group.rows) { NetworkRowView(row: $0) }
            }
        }
    }
}

/// One connection: host, address, country, port and kind.
struct NetworkRowView: View {
    let row: NetRow

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 3) {
                Text(DisplayText.safe(NetworkText.host(row))).font(Typo.rowTitle)
                    .foregroundStyle(row.host?.isEmpty == false ? Palette.text : Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                Text(DisplayText.safe(row.ip)).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Text(DisplayText.safe(NetworkText.place(row))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: 150, alignment: .leading)
            Text(DisplayText.safe(NetworkText.port(row))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .monospacedDigit().lineLimit(1).frame(width: 90, alignment: .leading)
            Text(NetworkText.kind(row)).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: 100, alignment: .leading)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .accessibilityElement(children: .combine)
    }
}
