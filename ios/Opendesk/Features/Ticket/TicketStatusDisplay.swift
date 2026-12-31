import SwiftUI

/// A status an agent can pick: the built-in one of a step (its value is the step), or one the
/// workspace added (its value is the id).
struct StatusChoice: Identifiable, Hashable {
    var value: String
    var state: TicketState
    var label: String
    var tone: Tone
    var own: CustomStatus?

    var id: String { value }
}

/// How a workspace shows its ticket statuses (contracts/api.md `WorkspaceSettings` and "Ticket
/// statuses"): the names and colours it gives the built-in ones, the ones it hides from the menus
/// agents pick from, the statuses it added, and the words for finishing a ticket. Finishing always
/// sets `solved`; it is named after solved's own label, so a workspace that labels it Closed reads
/// "Close" and "Send and close".
struct StatusDisplay {
    /// How finishing is named.
    enum Verb: Equatable {
        case solve, close
        /// A label of the workspace's own ("Done"): "Mark as Done".
        case mark(String)
    }

    var labels: [String: DisplayOverride]
    /// Sending and finishing on a segment of its own before Send.
    var finishButton: Bool
    var own: [OwnStatus]
    /// The server tells new tickets from the ones in progress. An older one has only open.
    var tracksProgress: Bool

    init(_ settings: WorkspaceSettings?, own: [OwnStatus] = [], tracksProgress: Bool = true) {
        labels = settings?.statusLabels ?? [:]
        finishButton = settings?.sendAndFinishButton ?? false
        self.own = own
        self.tracksProgress = tracksProgress
    }

    /// What finishing sets, whatever it is called.
    let finish = TicketStatus.solved

    private func override(_ state: TicketState) -> DisplayOverride? {
        labels[!tracksProgress && state.status == .open ? TicketStatus.open.rawValue : state.rawValue]
    }

    func title(_ state: TicketState) -> String {
        let label = override(state)?.label?.trimmingCharacters(in: .whitespaces) ?? ""
        if !label.isEmpty { return label }
        return !tracksProgress && state.status == .open ? TicketStatus.open.title : state.title
    }

    func tone(_ state: TicketState) -> Tone {
        override(state)?.color.map { Tone(label: $0) } ?? (!tracksProgress && state.status == .open ? .blue : state.tone)
    }

    /// The name of an API status, open counting as one.
    func title(_ status: TicketStatus) -> String {
        guard status == .open else { return title(TicketState(status, nil)) }
        let label = labels[status.rawValue]?.label?.trimmingCharacters(in: .whitespaces) ?? ""
        return label.isEmpty ? status.title : label
    }

    /// Left out of the status menus; solved never is, since it is how a ticket finishes.
    func hidden(_ status: TicketStatus) -> Bool { hidden(TicketState(status, nil)) }

    func hidden(_ state: TicketState) -> Bool { state.canHide && labels[state.rawValue]?.hidden == true }

    func choice(_ state: TicketState) -> StatusChoice {
        StatusChoice(value: state.rawValue, state: state, label: title(state), tone: tone(state))
    }

    private func choice(_ state: TicketState, _ status: CustomStatus) -> StatusChoice {
        StatusChoice(value: status.id, state: state, label: status.name, tone: status.color.flatMap { Tone(rawValue: $0) } ?? tone(state), own: status)
    }

    /// The status a ticket is in, with the workspace's name and colour for it.
    func of(_ ticket: Ticket) -> StatusChoice {
        ticket.customStatus.map { choice(ticket.state, $0) } ?? choice(ticket.state)
    }

    /// Every status in menu order: each step's built-in one, then the workspace's own.
    var allChoices: [StatusChoice] {
        TicketState.allCases.filter { tracksProgress || $0 != .new }.flatMap { state in
            [choice(state)] + own.filter { $0.state == state }.sorted { $0.position < $1.position }.map { choice(state, $0.ref) }
        }
    }

    /// The statuses an agent may pick, without the ones the workspace hides, keeping the ticket's own.
    func choices(for ticket: Ticket? = nil) -> [StatusChoice] {
        let now = ticket.map { of($0).value }
        return allChoices.filter { $0.own != nil || $0.value == now || !hidden($0.state) }
    }

    /// The status a step or a status id names, nil once it was deleted. Open reads as one.
    func named(_ value: String) -> StatusChoice? {
        if value == TicketStatus.open.rawValue { return StatusChoice(value: value, state: .new, label: title(TicketStatus.open), tone: .blue) }
        return allChoices.first { $0.value == value }
    }

    /// The change that puts a ticket in a status. A server without own statuses never sees a member it doesn't know.
    func patch(_ choice: StatusChoice) -> TicketPatch {
        var change = TicketPatch(status: choice.state.status)
        if tracksProgress { change.progress = choice.state.progress }
        if let status = choice.own { change.customStatus = .set(status) } else if !own.isEmpty { change.customStatus = .clear }
        return change
    }

    var verb: Verb {
        let name = labels[TicketStatus.solved.rawValue]?.label?.trimmingCharacters(in: .whitespaces) ?? ""
        switch name.lowercased() {
        case "", TicketStatus.solved.title.lowercased(): return .solve
        case TicketStatus.closed.title.lowercased(): return .close
        default: return .mark(name)
        }
    }

    /// The ticket header's button.
    var finishTitle: String {
        switch verb {
        case .solve: "Solve"
        case .close: "Close"
        case let .mark(status): "Mark as \(status)"
        }
    }

    /// A menu item that finishes the ticket.
    var finishCommand: String {
        switch verb {
        case .solve: "Solve ticket"
        case .close: "Close ticket"
        case let .mark(status): "Mark ticket as \(status)"
        }
    }

    func finishToast(_ number: Int) -> String {
        switch verb {
        case .solve: "Solved #\(number)"
        case .close: "Closed #\(number)"
        case let .mark(status): "Marked #\(number) as \(status)"
        }
    }

    /// The composer's finish segment: "Send and solve", "Add note and close".
    func sendAndFinish(note: Bool) -> String {
        let lead = note ? "Add note and" : "Send and"
        switch verb {
        case .solve: return "\(lead) solve"
        case .close: return "\(lead) close"
        case let .mark(status): return "\(lead) mark as \(status)"
        }
    }

    /// The toast after setting a status by hand.
    func statusToast(_ choice: StatusChoice, number: Int) -> String {
        choice.own == nil && choice.state == .solved ? finishToast(number) : "Marked #\(number) as \(choice.label)"
    }
}

extension AppEnvironment {
    /// The open workspace's status names, own and hidden statuses and finish words.
    var statusDisplay: StatusDisplay {
        StatusDisplay(session.workspace?.workspace.settings, own: directory.statuses, tracksProgress: directory.tracksProgress)
    }
}

/// The ring of the status a ticket is in, in the workspace's colour.
struct TicketStatusIcon: View {
    let ticket: Ticket
    var size: CGFloat = 14
    @Environment(AppEnvironment.self) private var env

    var body: some View { StatusIcon(env.statusDisplay.of(ticket), size: size) }
}

/// The status a ticket is in, by name.
struct TicketStatusPill: View {
    let ticket: Ticket
    var height: CGFloat = 20
    @Environment(AppEnvironment.self) private var env

    var body: some View { StatusPill(choice: env.statusDisplay.of(ticket), height: height) }
}
