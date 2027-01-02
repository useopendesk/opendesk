import Foundation

// Where a ticket is (contracts/api.md "Ticket statuses"): the statuses with open split into new
// and in progress, each with the statuses the workspace added under it.

/// How far an open ticket is: nobody on the team replied to it or took it yet, or somebody did.
enum TicketProgress: String, LenientEnum {
    case new
    case inProgress = "in_progress"
    static let fallback = TicketProgress.inProgress
}

/// The steps a ticket goes through, in menu order.
enum TicketState: String, Codable, CaseIterable, Identifiable, Sendable {
    case new
    case inProgress = "in_progress"
    case pending
    case onHold = "on_hold"
    case solved, closed

    var id: String { rawValue }

    var title: String {
        switch self {
        case .new: "New"
        case .inProgress: "In progress"
        case .pending: "Pending"
        case .onHold: "On hold"
        case .solved: "Solved"
        case .closed: "Closed"
        }
    }

    var hint: String {
        switch self {
        case .new: "Nobody on the team has replied to it or taken it yet"
        case .inProgress: "A teammate replied to it or took it"
        case .pending: "Waiting for the customer to answer"
        case .onHold: "Waiting for something else, or snoozed"
        case .solved: "Done. It opens again when the customer writes back"
        case .closed: "Finished for good. A new message opens a new ticket"
        }
    }

    /// For menus, which take no drawn icons.
    var symbol: String {
        switch self {
        case .new: "smallcircle.filled.circle"
        case .inProgress: "play.circle"
        case .pending: "circle.lefthalf.filled"
        case .onHold: "pause.circle"
        case .solved, .closed: "checkmark.circle"
        }
    }

    /// The API status of the tickets in this step.
    var status: TicketStatus {
        switch self {
        case .new, .inProgress: .open
        case .pending: .pending
        case .onHold: .onHold
        case .solved: .solved
        case .closed: .closed
        }
    }

    var progress: TicketProgress? {
        switch self {
        case .new: .new
        case .inProgress: .inProgress
        default: nil
        }
    }

    /// Statuses the workspace may leave out of the menus: the ones tickets don't reach by themselves.
    var canHide: Bool { self == .pending || self == .onHold || self == .closed }

    init(_ status: TicketStatus, _ progress: TicketProgress?) {
        self = switch status {
        case .open: progress == .new ? .new : .inProgress
        case .pending: .pending
        case .onHold: .onHold
        case .solved: .solved
        case .closed: .closed
        }
    }
}

/// The workspace's own status a ticket is in, as the ticket carries it.
struct CustomStatus: Codable, Hashable, Sendable, Identifiable {
    var id: String
    var name: String
    var color: String?
}

/// One of the workspace's own statuses (`/v1/ticket-statuses`). Its step never changes.
struct OwnStatus: Codable, Hashable, Sendable, Identifiable {
    var id: String
    var state: TicketState
    var name: String
    var color: String?
    var position: Int

    var ref: CustomStatus { CustomStatus(id: id, name: name, color: color) }
}

extension Ticket {
    var state: TicketState { TicketState(status, progress) }

    /// A status change as the server makes it: a finished ticket opens again in progress, and one of
    /// the workspace's own statuses goes with the step it belongs to.
    mutating func move(to next: TicketStatus, progress wanted: TicketProgress? = nil) {
        let before = state
        let started = status != .open && (status.isDone || firstRespondedAt != nil)
        status = next
        progress = next == .open ? wanted ?? progress ?? (started ? .inProgress : .new) : nil
        if state != before { customStatus = nil }
    }
}

extension TicketFilters {
    /// The steps and own statuses a view lists, `status: open` reading as new and in progress.
    var pickedStates: Set<String> {
        if let state, !state.isEmpty { return Set(state) }
        return Set((status ?? []).flatMap { $0 == TicketStatus.open.rawValue ? [TicketState.new.rawValue, TicketState.inProgress.rawValue] : [$0] })
    }

    /// Saves the picked statuses: as plain `status` while they say no more than it can, else as `state`.
    mutating func setStates(_ values: [String], tracksProgress: Bool) {
        let open = [TicketState.new.rawValue, TicketState.inProgress.rawValue]
        let steps = values.compactMap(TicketState.init(rawValue:))
        let bothOpen = open.allSatisfy(values.contains)
        let plain = steps.count == values.count && (!tracksProgress || bothOpen || !open.contains(where: values.contains))
        state = plain || values.isEmpty ? nil : values
        guard plain, !values.isEmpty else { return status = nil }
        status = TicketStatus.allCases.filter { status in steps.contains { $0.status == status } }.map(\.rawValue)
    }
}

extension TicketPatch {
    /// Puts a ticket back where `ticket` was, for Undo. Changing the status of one nobody had took it, so it is let go.
    init(restoring ticket: Ticket, from now: Ticket? = nil) {
        status = ticket.status
        progress = ticket.progress
        if let own = ticket.customStatus {
            customStatus = .set(own)
        } else if now?.customStatus != nil {
            customStatus = .clear
        }
        if ticket.assignee == nil { assigneeID = .clear }
    }
}
