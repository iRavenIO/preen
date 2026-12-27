import SwiftUI
import PreenKit

/// The Similar photos page: before its run the words and the button, while comparing how far it is, then one card
/// per group with its pictures side by side. Calm look only. It opens no file: the small pictures come from the model.
struct FilesSimilarBody: View {
    let model: FilesModel

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            switch model.similarStage {
            case .notStarted, .listing:
                if model.offersSimilar { start(FilesText.similarIntro) } else { message(FilesText.similarUnsupported) }
            case .comparing(let done, let total):
                comparing(FilesText.similarComparing(done: done, total: total))
            case .grouping:
                comparing(FilesText.similarGrouping)
            case .cancelled:
                start(FilesText.similarCancelled)
            case .failed(let why):
                start(why)
            case .empty:
                notes
                start(FilesText.similarNothing)
            case .result:
                message(FilesText.similarPrivacy, centred: false)
                notes
                LazyVStack(alignment: .leading, spacing: Gap.sm) {
                    ForEach(model.similarGroups, id: \.keep) { FilesSimilarGroupView(model: model, group: $0) }
                }
            }
        }
        .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func message(_ text: String, centred: Bool = true) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
            .multilineTextAlignment(centred ? .center : .leading)
            .frame(maxWidth: .infinity, alignment: centred ? .center : .leading)
            .padding(.vertical, centred ? Gap.xl : 0)
            .recordFrame("files-sim-message")
    }

    private func start(_ text: String) -> some View {
        VStack(spacing: Gap.m) {
            Text(text).font(Typo.body).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true).frame(maxWidth: 520)
            Text(FilesText.similarPrivacy).font(Typo.caption).foregroundStyle(Palette.tertiary)
                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            Button { Task { await model.scanSimilar() } } label: { Text(FilesText.findSimilar) }
                .buttonStyle(PillButtonStyle(prominent: model.similarSelection.count == 0))
                .disabled(model.state != .list)
                .recordFrame("files-sim-find")
        }
        .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
    }

    private func comparing(_ line: String) -> some View {
        VStack(spacing: Gap.m) {
            Text(line).font(Typo.heading).foregroundStyle(Palette.text)
                .monospacedDigit().recordFrame("files-sim-progress")
            Text(FilesText.similarPrivacy).font(Typo.caption).foregroundStyle(Palette.secondary)
            Button("Cancel") { model.cancelComparing() }
                .buttonStyle(PillButtonStyle(prominent: false))
                .recordFrame("files-sim-cancel")
        }
        .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
    }

    @ViewBuilder private var notes: some View {
        let lines = (model.similarCapped ? [FilesText.similarCapped] : [])
            + model.similarNoteLines.map(\.text) + FilesText.similarFailureLines(model.similarFailures)
        if !lines.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(lines, id: \.self) { line in
                    Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .recordFrame("files-sim-notes")
        }
    }
}

/// One group: its pictures, wrapped onto as many lines as the width needs, and the one action of the group.
struct FilesSimilarGroupView: View {
    let model: FilesModel
    let group: PictureGroup

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.m) {
                Text("\(group.members.count) similar pictures").font(Typo.heading).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: Gap.s)
                Button(FilesText.similarSelectOthers) { model.selectAllButSuggested(group) }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(model.state != .list)
                    .recordFrame("files-sim-select:\(group.keep)")
            }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 180, maximum: 260), spacing: Gap.s, alignment: .top)],
                      alignment: .leading, spacing: Gap.s) {
                ForEach(group.members, id: \.id) { FilesSimilarTile(model: model, group: group, member: $0) }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
        .recordFrame("files-sim-group:\(group.keep)")
    }
}

/// One picture: its small copy, what it is, and its tick.
struct FilesSimilarTile: View {
    @Environment(\.renderNow) private var renderNow
    let model: FilesModel
    let group: PictureGroup
    let member: PictureMember

    var body: some View {
        if let item = model.similarItem(member.id) { tile(item) }
    }

    private func tile(_ item: ItemBody) -> some View {
        let can = model.canTickSimilar(item.id)
        let ticked = model.similarTicked.contains(item.id)
        let name = item.shownName
        return VStack(alignment: .leading, spacing: 3) {
            picture(item)
            Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                .help(item.shownPath)
            Text("\(member.pixelWidth) x \(member.pixelHeight) pixels, \(SizeText.format(item.sizeOnDisk))")
                .font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit().lineLimit(1)
            Text(FilesText.modifiedLine(item, now: renderNow ?? Date())).font(Typo.small).foregroundStyle(Palette.tertiary)
                .lineLimit(1)
            WrapLayout(spacing: Gap.xs, lineSpacing: Gap.xs) {
                if member.id == group.keep { StatusChip(text: FilesText.suggestedMark) }
                if member.sameFile { StatusChip(text: FilesText.sameFileMark(member, in: group)) }
                if item.files.live { StatusChip(text: FilesText.liveMark) }
            }
            HStack(spacing: Gap.s) {
                if can {
                    TickButton(state: ticked ? .on : .off, enabled: true, label: name,
                               value: ticked ? "Selected" : "Not selected") { model.toggleSimilar(item.id) }
                        .recordFrame("files-sim-tick:\(item.id)")
                } else {
                    Image(systemName: "lock").font(Typo.icon(.m)).foregroundStyle(Palette.secondary)
                        .frame(width: TickBox.target, height: TickBox.target)
                        .accessibilityLabel("\(name) cannot be selected")
                        .recordFrame("files-sim-notick:\(item.id)")
                }
                Spacer(minLength: 0)
                // An icon: the words do not fit beside the tick on a narrow tile.
                Button { FinderReveal.show(path: item.path) } label: { Image(systemName: "folder") }
                    .buttonStyle(ChipButtonStyle())
                    .help(AppRootText.showInFinder)
                    .accessibilityLabel("\(AppRootText.showInFinder) \(name)")
                    .recordFrame("files-sim-show:\(item.id)")
            }
            if let synced = model.similarSyncLine(item.id) { ReasonLine(text: synced, tier: .note) }
            if let reason = model.similarReason(item.id) { ReasonLine(text: reason, tier: .note) }
        }
        .padding(Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: can)
        .accessibilityElement(children: .contain)
        .recordFrame("files-sim-row:\(item.id)")
    }

    private func picture(_ item: ItemBody) -> some View {
        let thumbnails = model.thumbnails
        return ZStack {
            RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well)
            if let image = thumbnails.image(item.id) {
                Image(decorative: image, scale: 1).resizable().scaledToFit()
            } else if thumbnails.cannotShow(item.id) {
                Image(systemName: "photo").font(Typo.icon(.xl)).foregroundStyle(Palette.tertiary)
            }
        }
        .frame(height: 130).frame(maxWidth: .infinity)
        .clipShape(RoundedRectangle(cornerRadius: Radius.small, style: .continuous))
        .accessibilityElement()
        .accessibilityLabel("Picture \(item.shownName)")
        .onAppear { if let input = PictureInput(item) { thumbnails.want(input) } }
    }
}
