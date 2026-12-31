import SwiftUI

/// Settings › Statuses: the steps a ticket goes through, each with its built-in status and the
/// ones the workspace added under it (contracts/api.md "Ticket statuses"). The built-in one is
/// renamed, recoloured and hidden; the workspace's own are also ordered and deleted.
struct StatusesSettings: View {
    @Environment(AppEnvironment.self) private var env
    @State private var editing: Edit?
    @State private var confirm: AccountConfirm?
    @State private var editMode: EditMode = .inactive

    private var canEdit: Bool { env.session.isAdmin }
    private var display: StatusDisplay { env.statusDisplay }
    private var own: [OwnStatus] { env.directory.statuses }

    struct Edit: Identifiable {
        var state: TicketState
        /// nil adds a status under `state`.
        var choice: StatusChoice?
        var id: String { (choice?.value ?? "new") + "/" + state.rawValue }
    }

    var body: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 12) {
                    Text("The steps a ticket goes through. Rename the built-in ones, or add your own under any of them. A ticket in one of yours still counts as the status it sits under, so lists, SLAs, reports and the API keep working.")
                        .font(ODFont.footnote)
                        .foregroundStyle(Theme.fg3)
                        .fixedSize(horizontal: false, vertical: true)
                    if !canEdit { SettingsReadOnlyNote() }
                }
                .listRowInsets(EdgeInsets(top: 4, leading: 4, bottom: 4, trailing: 4))
                .listRowBackground(Color.clear)
            }
            ForEach(TicketState.allCases) { state in
                Section {
                    row(display.choice(state))
                    ForEach(display.allChoices.filter { $0.state == state && $0.own != nil }) { row($0) }
                        .onMove(perform: canEdit ? { from, to in move(state, from: from, to: to) } : nil)
                } header: {
                    header(state)
                }
            }
        }
        .inboxListStyle()
        .environment(\.editMode, $editMode)
        .refreshable { await env.directory.refreshStatuses() }
        .motion(Motion.snappy, value: own.map(\.id))
        .accountTitle(SettingsPage.statuses.title)
        .toolbar {
            // Only the workspace's own statuses move, and only among the ones of their step.
            if canEdit, Dictionary(grouping: own, by: \.state).values.contains(where: { $0.count > 1 }) {
                ToolbarItem(placement: .topBarTrailing) {
                    Button(editMode.isEditing ? "Done" : "Reorder") {
                        withAnimation(Motion.snappy) { editMode = editMode.isEditing ? .inactive : .active }
                    }
                    .fontWeight(editMode.isEditing ? .semibold : .regular)
                }
            }
        }
        .sheet(item: $editing) { edit in
            StatusEditorSheet(state: edit.state, choice: edit.choice)
                .presentationDetents([.medium, .large])
                .presentationCornerRadius(Theme.Radius.sheet)
        }
        .accountConfirm($confirm)
        .task { await env.directory.refreshStatuses() }
    }

    private func header(_ state: TicketState) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(state.title).font(ODFont.sans(12.5, weight: .semibold)).foregroundStyle(Theme.fg2)
                Text(state.hint + ".")
                    .font(ODFont.footnote)
                    .foregroundStyle(Theme.fg3)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            if canEdit {
                Button { editing = Edit(state: state) } label: {
                    Image(systemName: "plus")
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(Theme.fg2)
                        .frame(width: 36, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Add a status under \(display.title(state))")
            }
        }
        .textCase(nil)
    }

    private func row(_ choice: StatusChoice) -> some View {
        let hidden = choice.own == nil && display.hidden(choice.state)
        return Button {
            if canEdit { editing = Edit(state: choice.state, choice: choice) }
        } label: {
            HStack(spacing: 12) {
                StatusIcon(choice, size: 17).opacity(hidden ? 0.5 : 1)
                Text(choice.label)
                    .font(ODFont.sans(15.5))
                    .foregroundStyle(hidden ? Theme.fg3 : Theme.fg)
                    .lineLimit(1)
                if choice.own == nil { TonePill(text: "Built-in", tone: .gray, height: 19) }
                Spacer(minLength: 6)
                if hidden {
                    Image(systemName: "eye.slash").font(.system(size: 13)).foregroundStyle(Theme.fg4).accessibilityLabel("Hidden from menus")
                } else if let id = choice.own?.id, let count = env.directory.counts?.custom[id], count > 0 {
                    Text(Format.plural(count, "ticket")).font(ODFont.sans(13)).foregroundStyle(Theme.fg3).monospacedDigit()
                }
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 50)
            .contentShape(Rectangle())
        }
        .buttonStyle(RowPressStyle())
        .inboxListRow()
        .contextMenu { if canEdit { menu(choice, hidden: hidden) } }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if canEdit, choice.own != nil {
                Button(role: .destructive) { askDelete(choice) } label: { Label("Delete", systemImage: "trash") }
            }
        }
        .accessibilityHint(canEdit ? "Edit \(choice.label)" : "")
    }

    @ViewBuilder
    private func menu(_ choice: StatusChoice, hidden: Bool) -> some View {
        Button { editing = Edit(state: choice.state, choice: choice) } label: { Label("Edit", systemImage: "pencil") }
        if choice.own != nil {
            Button(role: .destructive) { askDelete(choice) } label: { Label("Delete", systemImage: "trash") }
        } else {
            if choice.state.canHide {
                Button { override(choice.state) { $0.hidden = hidden ? nil : true } } label: {
                    Label(hidden ? "Show in menus" : "Hide from menus", systemImage: hidden ? "eye" : "eye.slash")
                }
            }
            if let changed = display.labels[choice.state.rawValue], changed.label != nil || changed.color != nil {
                Button {
                    override(choice.state) {
                        $0.label = nil
                        $0.color = nil
                    }
                } label: { Label("Reset to default", systemImage: "arrow.uturn.backward") }
            }
        }
    }

    // MARK: Actions

    private func override(_ state: TicketState, _ change: @escaping (inout DisplayOverride) -> Void) {
        Task {
            do { try await StatusWrites(env: env).builtIn(state, change) } catch { env.toasts.error(error) }
        }
    }

    private func move(_ state: TicketState, from: IndexSet, to: Int) {
        let before = own.filter { $0.state == state }.sorted { $0.position < $1.position }.map(\.id)
        var ids = before
        ids.move(fromOffsets: from, toOffset: to)
        guard ids != before else { return }
        Task {
            do { try await StatusWrites(env: env).reorder(state, ids) } catch { env.toasts.error(error) }
        }
    }

    private func askDelete(_ choice: StatusChoice) {
        guard let status = choice.own else { return }
        let count = env.directory.counts?.custom[status.id] ?? 0
        let into = display.title(choice.state)
        let moves = count == 0 ? "No ticket is in it now." : count == 1 ? "1 ticket in it moves to \(into)." : "\(count) tickets in it move to \(into)."
        confirm = AccountConfirm(
            title: "Delete \u{201C}\(status.name)\u{201D}?",
            message: "\(moves) Automations and views that use it use \(into) instead.",
            confirmTitle: "Delete status"
        ) {
            do {
                try await StatusWrites(env: env).delete(status)
                Haptics.success()
            } catch {
                env.toasts.error(error)
            }
        }
    }

    /// Statuses have no page of their own: a link to one opens the list.
    struct Detail: View {
        let id: String
        var body: some View { StatusesSettings() }
    }
}

/// The writes behind the page. The directory and the account are read again after each, so every
/// list and picker follows.
@MainActor
struct StatusWrites {
    let env: AppEnvironment
    private var api: APIClient { env.session.api }

    func create(_ state: TicketState, name: String, tone: Tone) async throws {
        let _: OwnStatus = try await api.post("v1/ticket-statuses", body: ["state": state.rawValue, "name": name, "color": tone.rawValue])
        await env.directory.refreshStatuses()
    }

    func update(_ status: CustomStatus, name: String, tone: Tone) async throws {
        let _: OwnStatus = try await api.patch("v1/ticket-statuses/\(status.id)", body: ["name": name, "color": tone.rawValue])
        await env.directory.refreshStatuses()
        env.inbox.reload()
    }

    func delete(_ status: CustomStatus) async throws {
        try await api.delete("v1/ticket-statuses/\(status.id)")
        await env.directory.load()
        env.inbox.reload()
    }

    func reorder(_ state: TicketState, _ ids: [String]) async throws {
        let _: Page<OwnStatus> = try await api.post("v1/ticket-statuses/reorder", body: JSONValue.object([
            "state": .string(state.rawValue), "ids": .array(ids.map(JSONValue.string)),
        ]))
        await env.directory.refreshStatuses()
    }

    /// Changes how a built-in status shows. The labels are stored as one object, so the newest one is changed.
    func builtIn(_ state: TicketState, _ change: (inout DisplayOverride) -> Void) async throws {
        let info: WSWorkspaceInfo = try await api.get("v1/workspace")
        var labels = info.values.statusLabels
        var value = labels[state.rawValue] ?? DisplayOverride()
        change(&value)
        labels[state.rawValue] = value.wsCleaned
        let _: EmptyBody = try await api.patch("v1/workspace", body: JSONValue.object(["settings": .object(["status_labels": try JSONValue.from(labels)])]))
        try await env.session.loadMe()
    }
}

/// Add or edit a status: its name with a live pill, and its colour.
private struct StatusEditorSheet: View {
    let state: TicketState
    let choice: StatusChoice?

    @Environment(AppEnvironment.self) private var env
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var tone: Tone = .gray
    @State private var saving = false
    @State private var error: String?

    private var trimmed: String { name.split(whereSeparator: \.isWhitespace).joined(separator: " ") }

    private var problem: String? {
        let taken = env.statusDisplay.allChoices.contains { $0.value != choice?.value && $0.label.caseInsensitiveCompare(trimmed) == .orderedSame }
        return taken ? "Another status already has this name." : nil
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                AccountSheetHeader(title: choice == nil ? "New status" : "Edit status", subtitle: "Under \(state.title). \(state.hint).") { dismiss() }
                VStack(alignment: .leading, spacing: 8) {
                    ODTextField(label: "Name", text: $name, prompt: choice == nil ? "Waiting for parts" : state.title, submitLabel: .done)
                    HStack(spacing: 8) {
                        Text("Preview").font(ODFont.footnote).foregroundStyle(Theme.fg4)
                        StatusPill(choice: StatusChoice(value: "preview", state: state, label: trimmed.isEmpty ? state.title : trimmed, tone: tone))
                            .opacity(trimmed.isEmpty ? 0.6 : 1)
                    }
                    FormError(text: problem)
                }
                VStack(alignment: .leading, spacing: 8) {
                    Text("Colour").font(ODFont.sans(13, weight: .medium)).foregroundStyle(Theme.fg2)
                    InboxToneGrid(selection: Binding<Tone?>(get: { tone }, set: { if let next = $0 { tone = next } }))
                }
                FormError(text: error)
                Button(action: save) { ButtonLabel(title: choice == nil ? "Add status" : "Save status", busy: saving) }
                    .buttonStyle(InkButtonStyle())
                    .disabled(trimmed.isEmpty || problem != nil || saving)
            }
            .padding(22)
            .motion(Motion.snappy, value: error)
            .motion(Motion.snappy, value: problem)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(Theme.surface)
        .onAppear {
            name = choice?.label ?? ""
            tone = choice?.tone ?? state.tone
        }
        .onChange(of: name) { _, value in
            if value.count > 40 { name = String(value.prefix(40)) }
            error = nil
        }
    }

    private func save() {
        saving = true
        error = nil
        let name = trimmed
        let tone = tone
        let writes = StatusWrites(env: env)
        Task {
            do {
                if let own = choice?.own {
                    try await writes.update(own, name: name, tone: tone)
                } else if choice != nil {
                    try await writes.builtIn(state) {
                        $0.label = name == state.title ? nil : name
                        $0.color = tone == state.tone ? nil : tone.rawValue
                    }
                } else {
                    try await writes.create(state, name: name, tone: tone)
                }
                Haptics.success()
                env.toasts.show(choice == nil ? "Status \u{201C}\(name)\u{201D} added" : "Status saved", kind: .success)
                dismiss()
            } catch {
                Haptics.error()
                self.error = error.userMessage
            }
            saving = false
        }
    }
}
