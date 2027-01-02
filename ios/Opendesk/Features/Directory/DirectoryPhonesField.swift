import SwiftUI

/// One row of the contact form's phone numbers.
struct DirectoryPhoneRow: Identifiable, Equatable {
    let id = UUID()
    var text = ""

    var number: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
}

/// The contact form's phone numbers: one field a number, the primary first, saved with the form.
/// A call or a WhatsApp message from any of them lands on the contact.
struct DirectoryPhonesField: View {
    /// The server's limit, the primary included.
    private static let most = 21

    @Binding var rows: [DirectoryPhoneRow]
    var contactID: String?
    /// Off on a server that keeps one number.
    var takesMore = true

    @FocusState private var focused: UUID?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(rows.count > 1 ? "Phone numbers" : "Phone").font(ODFont.sans(13, weight: .medium)).foregroundStyle(Theme.fg2)
            VStack(spacing: 0) {
                ForEach($rows) { $row in
                    let index = rows.firstIndex { $0.id == row.id } ?? 0
                    if index > 0 { Hairline(inset: 13) }
                    line($row, index: index)
                }
                if takesMore, rows.count < Self.most, rows.contains(where: { !$0.number.isEmpty }) {
                    Hairline(inset: 13)
                    addButton
                }
            }
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous)
                    .strokeBorder(focused == nil ? Theme.line : Theme.lineStrong, lineWidth: focused == nil ? 1 : 1.5)
            )
            .motion(Motion.fade, value: focused)
            if rows.count > 1 {
                Text("Calls and WhatsApp messages from any of these numbers go to this contact.").font(ODFont.footnote).foregroundStyle(Theme.fg3)
            }
        }
        .motion(Motion.snappy, value: rows.map(\.id))
    }

    private func line(_ row: Binding<DirectoryPhoneRow>, index: Int) -> some View {
        let number = row.wrappedValue.number
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 4) {
                TextField(text: row.text) { Text("+44 20 7946 0000").foregroundStyle(Theme.fg4) }
                    .font(ODFont.sans(16))
                    .monospacedDigit()
                    .foregroundStyle(Theme.fg)
                    .textContentType(.telephoneNumber)
                    .keyboardType(.phonePad)
                    .focused($focused, equals: row.wrappedValue.id)
                    .frame(height: 46)
                    .accessibilityLabel(index == 0 ? "Phone" : "Phone \(index + 1)")
                if rows.count > 1 {
                    if index == 0 {
                        Text("Primary").font(ODFont.sans(13)).foregroundStyle(Theme.fg3).padding(.horizontal, 6)
                    } else if !number.isEmpty {
                        Button("Make primary") { makePrimary(row.wrappedValue.id) }
                            .font(ODFont.sans(13, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .padding(.horizontal, 6)
                            .frame(height: 46)
                            .contentShape(Rectangle())
                            .buttonStyle(TapScaleStyle())
                            .accessibilityLabel("Make \(number) primary")
                    }
                    Button { remove(row.wrappedValue.id) } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(Theme.fg3)
                            .frame(width: 36, height: 46)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(TapScaleStyle())
                    .accessibilityLabel(number.isEmpty ? "Remove" : "Remove \(number)")
                }
            }
            DirectoryAlsoOn(phone: number, contactID: contactID)
        }
        .padding(.leading, 13)
        .padding(.trailing, rows.count > 1 ? 4 : 13)
    }

    private var addButton: some View {
        Button(action: add) {
            HStack(spacing: 8) {
                Image(systemName: "plus").font(.system(size: 12, weight: .semibold))
                Text("Add number").font(ODFont.sans(14.5, weight: .medium))
                Spacer()
            }
            .foregroundStyle(Theme.fg2)
            .padding(.horizontal, 13)
            .frame(height: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(RowPressStyle())
    }

    /// An empty row is used before another one is added.
    private func add() {
        Haptics.tap()
        if let blank = rows.first(where: { $0.number.isEmpty }) {
            focused = blank.id
            return
        }
        let row = DirectoryPhoneRow()
        rows.append(row)
        Task { focused = row.id }
    }

    private func remove(_ id: UUID) {
        Haptics.tap()
        if focused == id { focused = nil }
        rows.removeAll { $0.id == id }
        if rows.isEmpty { rows = [DirectoryPhoneRow()] }
    }

    private func makePrimary(_ id: UUID) {
        guard let index = rows.firstIndex(where: { $0.id == id }), index > 0 else { return }
        Haptics.selection()
        rows.swapAt(0, index)
    }
}

/// Says who else has a number: people may share one, and its calls go to whoever was updated last.
private struct DirectoryAlsoOn: View {
    let phone: String
    let contactID: String?

    @Environment(AppEnvironment.self) private var env
    @State private var text: String?

    var body: some View {
        VStack(spacing: 0) {
            if let text {
                Text(text).font(ODFont.footnote).foregroundStyle(Theme.fg3).padding(.bottom, 10).padding(.trailing, 9)
            }
        }
        .motion(Motion.snappy, value: text)
        .task(id: phone) { await look() }
    }

    private func look() async {
        let key = PhoneNumbers.key(phone)
        guard DirectoryActions.telURL(phone) != nil, key.count >= 6 else {
            text = nil
            return
        }
        try? await Task.sleep(for: .milliseconds(400))
        guard !Task.isCancelled else { return }
        let query = [URLQueryItem(name: "q", value: phone), URLQueryItem(name: "limit", value: "20")]
        let page: Page<Contact>? = try? await env.session.api.get("v1/contacts", query: query)
        guard !Task.isCancelled else { return }
        let others = (page?.data ?? []).filter { $0.id != contactID && $0.allPhones.contains { PhoneNumbers.key($0) == key } }
        text = others.first.map { first in
            "Also on \(first.displayName)\(others.count > 1 ? " +\(others.count - 1)" : ""). Calls from it go to whoever was updated last."
        }
    }
}
