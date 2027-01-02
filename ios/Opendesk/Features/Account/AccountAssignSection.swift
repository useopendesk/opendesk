import SwiftUI

/// Whether the person takes a ticket nobody has by answering it or changing its status.
/// Saved to the account as soon as it changes, so it follows them to the web and every
/// other device (`PATCH /v1/me {assign_on_action}`).
struct AccountAssignSection: View {
    @Environment(AppEnvironment.self) private var env
    @State private var saving = false

    private var isOn: Bool { env.session.user?.assignOnAction ?? true }

    var body: some View {
        AccountSection(footer: "When you reply to a ticket nobody has, or change its status, it becomes yours. Turn this off to help out without taking tickets. Applies to your account, on every device, unless an admin turned it off for the workspace.") {
            AccountToggleRow(
                symbol: "person.crop.circle.badge.checkmark",
                tone: isOn ? .blue : .gray,
                title: "Assign me tickets I work on",
                isOn: Binding(get: { isOn }, set: { choose($0) }),
                disabled: saving
            )
        }
    }

    private func choose(_ on: Bool) {
        guard on != isOn, !saving else { return }
        saving = true
        Task {
            defer { saving = false }
            do {
                try await env.session.setAssignOnAction(on)
            } catch {
                env.toasts.error(error)
            }
        }
    }
}
