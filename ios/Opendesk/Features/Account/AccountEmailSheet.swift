import SwiftUI

/// A new sign-in email: the address, then proof of who is asking (the password, and a code when
/// two-factor is on). The account moves to it once the link sent there is opened.
struct AccountEmailSheet: View {
    /// The account has no password and its sign-in is not recent: signing in again answers that.
    let onReauth: (AccountStore.ReauthPrompt) -> Void

    @Environment(AppEnvironment.self) private var env
    @Environment(AccountStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var email = ""
    @State private var password = ""
    @State private var code = ""
    @State private var busy = false
    @State private var error: String?

    private var needsCode: Bool { env.session.user?.totpEnabled == true }
    private var address: String { email.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var ready: Bool {
        address.contains("@") && (!needsCode || code.trimmingCharacters(in: .whitespaces).count >= 6)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                AccountSheetHeader(title: "Change your sign-in email", subtitle: "We send a link to the new address. Your account moves to it when the link is opened, within 24 hours.") { dismiss() }
                ODTextField(label: "New email", text: $email, prompt: "you@company.com", contentType: .emailAddress, keyboard: .emailAddress, submitLabel: .next)
                VStack(alignment: .leading, spacing: 6) {
                    ODTextField(label: "Password", text: $password, secure: true, contentType: .password, submitLabel: needsCode ? .next : .done)
                    Text("Leave empty if your account has no password.")
                        .font(ODFont.footnote)
                        .foregroundStyle(Theme.fg3)
                }
                if needsCode {
                    ODTextField(label: "Code from your authenticator, or a recovery code", text: $code, prompt: "123456", contentType: .oneTimeCode, keyboard: .asciiCapable, submitLabel: .done)
                }
                FormError(text: error)
                Button(action: send) { ButtonLabel(title: "Send the link", busy: busy) }
                    .buttonStyle(InkButtonStyle())
                    .disabled(!ready || busy)
            }
            .padding(22)
            .motion(Motion.snappy, value: error)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(Theme.surface)
        .interactiveDismissDisabled(busy)
    }

    private func send() {
        guard ready, !busy else { return }
        busy = true
        error = nil
        let (address, password, code) = (address, password, code.trimmingCharacters(in: .whitespaces))
        let change: @MainActor () async throws -> Void = { [store, toasts = env.toasts] in
            try await store.changeEmail(to: address, password: password, code: code)
            toasts.show("Open the link we sent to \(address)", kind: .success)
        }
        Task {
            do {
                try await change()
                Haptics.success()
                dismiss()
            } catch let failure as APIError {
                Haptics.error()
                switch failure.code {
                case "invalid_credentials": error = "Your password is not right."
                case "invalid_code": error = "That code didn't work. Try the newest one, or a recovery code."
                case "reauth_required":
                    onReauth(AccountStore.ReauthPrompt(needsMFA: false, retry: change))
                    dismiss()
                default: error = failure.userMessage
                }
            } catch {
                Haptics.error()
                self.error = error.userMessage
            }
            busy = false
        }
    }
}
