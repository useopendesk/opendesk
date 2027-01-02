import Foundation

/// Phone numbers as people write them (contracts/api.md "Contact phones").
enum PhoneNumbers {
    /// What makes two written numbers the same one, as the server tells: the digits, without a
    /// trunk `(0)` and without the `00` some write for `+`.
    static func key(_ raw: String) -> String {
        var digits = raw.replacingOccurrences(of: "(0)", with: "").filter { ("0" ... "9").contains($0) }
        if digits.hasPrefix("00") { digits.removeFirst(2) }
        return digits.isEmpty ? raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() : digits
    }

    /// What a form's rows hold as the API takes it: no blanks, and a number once however it is written.
    static func clean(_ rows: [String]) -> [String] {
        var seen = Set<String>()
        return rows.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty && seen.insert(key($0)).inserted }
    }

    /// Whether a search finds one of the numbers, however it is written.
    static func match(_ query: String, in numbers: [String]) -> Bool {
        let allowed = CharacterSet(charactersIn: "0123456789 +().-/")
        guard query.unicodeScalars.allSatisfy(allowed.contains) else { return false }
        let typed = query.replacingOccurrences(of: "(0)", with: "").filter(\.isNumber)
        let bare = String(typed.drop { $0 == "0" })
        let digits = bare.count >= 5 ? bare : typed
        return digits.count >= 4 && numbers.contains { key($0).contains(digits) }
    }
}
