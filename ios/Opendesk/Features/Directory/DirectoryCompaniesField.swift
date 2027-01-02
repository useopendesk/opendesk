import SwiftUI

/// The companies in the contact form: the primary, which their tickets and templates use, and the others.
struct DirectoryCompanies: Equatable {
    var primary: CompanyRef?
    var others: [CompanyRef] = []

    /// Every company, the primary first.
    var all: [CompanyRef] { (primary.map { [$0] } ?? []) + others }

    /// The same companies in the same places, whatever their names are by now.
    func matches(_ other: DirectoryCompanies) -> Bool {
        primary?.id == other.primary?.id && others.map(\.id) == other.others.map(\.id)
    }

    mutating func add(_ company: CompanyRef) {
        guard !all.contains(where: { $0.id == company.id }) else { return }
        if all.isEmpty { primary = company } else { others.append(company) }
    }

    /// Without its primary a contact has none until someone picks the next.
    mutating func remove(_ id: String) {
        if primary?.id == id { primary = nil }
        others.removeAll { $0.id == id }
    }

    /// The one before it takes its place in the list, so neither is lost.
    mutating func makePrimary(_ id: String) {
        guard let index = others.firstIndex(where: { $0.id == id }) else { return }
        let next = others[index]
        if let primary { others[index] = primary } else { others.remove(at: index) }
        primary = next
    }
}

/// The contact form's companies: the primary first, saved with the form.
struct DirectoryCompaniesField: View {
    /// The server's limit, the primary included.
    private static let most = 21

    @Binding var companies: DirectoryCompanies
    /// Off on a server that keeps one company.
    var takesMore = true

    @State private var picking = false

    var body: some View {
        let rows = companies.all
        VStack(alignment: .leading, spacing: 6) {
            Text(rows.count > 1 ? "Companies" : "Company").font(ODFont.sans(13, weight: .medium)).foregroundStyle(Theme.fg2)
            VStack(spacing: 0) {
                if takesMore, !rows.isEmpty {
                    ForEach(rows) { company in
                        if company.id != rows.first?.id { Hairline(inset: 13) }
                        line(company, alone: rows.count == 1)
                    }
                    if rows.count < Self.most {
                        Hairline(inset: 13)
                        addButton
                    }
                } else {
                    single
                }
            }
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous).strokeBorder(Theme.line, lineWidth: 1))
            if rows.count > 1 {
                Text(
                    companies.primary == nil
                        ? "Pick the one their tickets, templates and reports should use. They show up under each of them."
                        : "Their tickets, templates and reports use the primary company. They show up under each of them."
                )
                .font(ODFont.footnote)
                .foregroundStyle(Theme.fg3)
            }
        }
        .motion(Motion.snappy, value: rows.map(\.id))
        .sheet(isPresented: $picking) {
            CompanyPickerSheet(selected: rows, allowsNone: !takesMore) { company in
                if takesMore {
                    if let company { companies.add(company) }
                } else {
                    companies.primary = company
                }
            }
            .presentationDetents([.medium, .large])
            .presentationCornerRadius(Theme.Radius.sheet)
        }
    }

    private func line(_ company: CompanyRef, alone: Bool) -> some View {
        HStack(spacing: 4) {
            name(company)
            Spacer(minLength: 4)
            if company.id == companies.primary?.id {
                if !alone { Text("Primary").font(ODFont.sans(13)).foregroundStyle(Theme.fg3).padding(.horizontal, 6) }
            } else {
                Button("Make primary") {
                    Haptics.selection()
                    companies.makePrimary(company.id)
                }
                .font(ODFont.sans(13, weight: .medium))
                .foregroundStyle(Theme.fg2)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 6)
                .frame(height: 46)
                .contentShape(Rectangle())
                .buttonStyle(TapScaleStyle())
                .accessibilityLabel("Make \(company.name) primary")
            }
            Button {
                Haptics.tap()
                companies.remove(company.id)
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(Theme.fg3)
                    .frame(width: 36, height: 46)
                    .contentShape(Rectangle())
            }
            .buttonStyle(TapScaleStyle())
            .accessibilityLabel("Remove \(company.name)")
        }
        .padding(.leading, 13)
        .padding(.trailing, 4)
    }

    private func name(_ company: CompanyRef) -> some View {
        HStack(spacing: 10) {
            DirectoryAvatar(name: company.name, url: company.avatarURL, seed: company.id, size: 24, square: true)
            Text(company.name).font(ODFont.sans(16)).foregroundStyle(Theme.fg).lineLimit(1)
        }
    }

    private var addButton: some View {
        Button {
            Haptics.tap()
            picking = true
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "plus").font(.system(size: 12, weight: .semibold))
                Text("Add company").font(ODFont.sans(14.5, weight: .medium))
                Spacer()
            }
            .foregroundStyle(Theme.fg2)
            .padding(.horizontal, 13)
            .frame(height: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(RowPressStyle())
    }

    /// The whole field is one button while there is nothing to list.
    private var single: some View {
        Button { picking = true } label: {
            HStack(spacing: 10) {
                if let company = companies.primary {
                    name(company)
                } else {
                    Text("No company").font(ODFont.sans(16)).foregroundStyle(Theme.fg4)
                }
                Spacer()
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 12, weight: .semibold)).foregroundStyle(Theme.fg4)
            }
            .padding(.horizontal, 13)
            .frame(height: 46)
            .contentShape(Rectangle())
        }
        .buttonStyle(RowPressStyle())
    }
}
