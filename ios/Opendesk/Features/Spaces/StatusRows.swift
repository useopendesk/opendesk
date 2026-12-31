import SwiftUI

/// Under a menu row that mixes statuses (My tickets, Unassigned, and those of one ticket inbox): how
/// many of its tickets are in each. Folded, as it starts, one line of status marks with their
/// numbers; the chevron opens it into a row per status. Either way a status opens the list with it
/// picked. The fold is the member's, per row and place, on this device. Any other row shows alone, and so does another workspace's, whose statuses aren't loaded.
struct StatusRows<Row: View>: View {
    @Environment(AppEnvironment.self) private var env
    let row: SpaceRowModel
    /// Where the row sits: a section's id, or a Space's.
    let place: String
    /// A status was opened: the sheet closes.
    let onOpen: () -> Void
    /// The row itself, no longer selected while one of its statuses is the one open.
    @ViewBuilder let content: (SpaceRowModel) -> Row

    /// The rows unfolded.
    @State private var unfolded: Set<String> = []

    var body: some View {
        let statuses = self.statuses
        if statuses.isEmpty {
            content(row)
        } else {
            let open = unfolded.contains(foldKey)
            let yields = open && statuses.contains(where: \.selected)
            VStack(spacing: 0) {
                HStack(spacing: 0) {
                    content(yields ? deselected : row)
                    Button {
                        Haptics.selection()
                        withAnimation(Motion.snappy) { toggle() }
                    } label: {
                        Image(systemName: "chevron.right")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(Theme.fg3)
                            .rotationEffect(.degrees(open ? 90 : 0))
                            .frame(width: 40, height: 46)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(row.title) by status")
                    .accessibilityValue(open ? "Open" : "Folded")
                }
                if !open {
                    FlowLayout(spacing: 2) {
                        ForEach(statuses) { status in
                            Button { pick(status) } label: {
                                HStack(spacing: 5) {
                                    SpaceRowMarkView(mark: status.mark)
                                    Text("\(status.count ?? 0)")
                                        .font(ODFont.mono(12.5, weight: status.selected ? .medium : .regular))
                                        .monospacedDigit()
                                        .foregroundStyle(status.selected ? Theme.fg : Theme.fg2)
                                        .contentTransition(.numericText())
                                }
                                .padding(.horizontal, 7)
                                .frame(height: 30)
                                .background(status.selected ? Theme.active : .clear, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(TapScaleStyle())
                            .accessibilityLabel("\(status.title), \(status.count ?? 0)")
                            .accessibilityAddTraits(status.selected ? .isSelected : [])
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.leading, 39)
                    .padding(.trailing, 14)
                    .padding(.bottom, 8)
                }
            }
            .background(row.selected && !yields ? Theme.hover : .clear)
            .onAppear { unfolded = ViewSections.folded(key: storageKey) }
            if open {
                ForEach(statuses) { status in
                    Button { pick(status) } label: {
                        SpaceRowView(row: status, height: 38).padding(.leading, 32)
                    }
                    .buttonStyle(RowPressStyle())
                    .background(status.selected ? Theme.hover : .clear)
                }
            }
        }
    }

    private func pick(_ status: SpaceRowModel) {
        guard let scope = row.destination.inboxScope, case let .status(choice) = status.mark else { return }
        Haptics.selection()
        env.inbox.setScope(scope, states: [choice.value])
        env.router.show(.tickets, [])
        onOpen()
    }

    private var statuses: [SpaceRowModel] {
        guard row.workspaceID == env.session.workspace?.id, let scope = row.destination.inboxScope, let key = scope.statusKey,
              let counts = env.directory.counts?.states?[key] else { return [] }
        let here = env.router.shownArea == .tickets && env.inbox.scope == scope && env.inbox.filters.states.count == 1
        let picked = here ? env.inbox.filters.states.first : nil
        return env.statusDisplay.allChoices.compactMap { choice in
            let count = counts[choice.value] ?? 0
            guard count > 0 || choice.value == picked else { return nil }
            var model = SpaceRowModel(id: row.id + "/" + choice.value, title: choice.label, mark: .status(choice), count: count, workspaceID: row.workspaceID, destination: row.destination, selected: choice.value == picked)
            model.isNew = choice.value == TicketState.new.rawValue
            return model
        }
    }

    private var deselected: SpaceRowModel {
        var row = row
        row.selected = false
        return row
    }

    // MARK: Fold

    private var foldKey: String { place + "|" + (row.destination.inboxScope?.statusKey ?? row.id) }

    private var storageKey: String {
        "inbox.statusRows." + env.session.api.instance.storageKey + "." + (env.session.workspace?.id ?? "") + "." + (env.session.user?.id ?? "")
    }

    private func toggle() {
        // Read again: other rows keep theirs in the same place.
        unfolded = ViewSections.folded(key: storageKey)
        if unfolded.remove(foldKey) == nil { unfolded.insert(foldKey) }
        ViewSections.setFolded(unfolded, key: storageKey)
    }
}
