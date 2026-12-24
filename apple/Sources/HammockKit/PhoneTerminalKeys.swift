import Foundation

/// The phone terminal's key bar and keyboard, the part worth testing:
/// ⌥ as meta, and a hardware keyboard's keys.
public enum PhoneTerminalKeys {
    /// Meta: Esc, then what the key sends (⌥ from the key bar, or held on
    /// a hardware keyboard), as terminals send ⌥ set to Esc+.
    public static func meta(_ data: Data) -> Data {
        var d = Data([0x1B])
        d.append(data)
        return d
    }

    /// ⌥ held with a letter on a hardware keyboard, as meta: Esc and the
    /// letter (a capital with ⇧). `characters` is what the key types with
    /// ⌥, `ignoringModifiers` without. Nil for anything else, and where the
    /// layout types a plain ASCII character with ⌥ (@ is ⌥L on a German
    /// keyboard): that's typed as it is.
    public static func optionLetter(characters: String, ignoringModifiers: String, shift: Bool) -> Data? {
        guard ignoringModifiers.count == 1, let c = ignoringModifiers.unicodeScalars.first,
              c.isASCII, CharacterSet.letters.contains(c) else { return nil }
        if let typed = characters.unicodeScalars.first, characters.unicodeScalars.count == 1,
           typed.isASCII, typed.value >= 0x20, typed.value < 0x7F,
           String(typed).lowercased() != ignoringModifiers.lowercased() {
            return nil
        }
        let letter = shift ? ignoringModifiers.uppercased() : ignoringModifiers.lowercased()
        return meta(Data(letter.utf8))
    }

    /// The Mac's key code for a hardware keyboard's key that types no text
    /// (its USB HID usage, a UIKeyboardHIDUsage): the arrows, Home and Page
    /// Up (Fn and an arrow on an iPad's keyboard), F1 to F12 and the like.
    /// Nil for the rest.
    public static func macKeyCode(hidUsage: Int) -> UInt16? { macKeyCodes[hidUsage] }

    /// Of those, the ones that go again and again while held.
    public static func repeats(macKeyCode: UInt16) -> Bool {
        // The arrows, Delete both ways, Page Up and Page Down.
        [0x7E, 0x7D, 0x7B, 0x7C, 0x33, 0x75, 0x74, 0x79].contains(macKeyCode)
    }

    private static let macKeyCodes: [Int: UInt16] = [
        0x28: 0x24, 0x29: 0x35, 0x2A: 0x33, 0x2B: 0x30, // Return, Esc, Delete, Tab
        0x52: 0x7E, 0x51: 0x7D, 0x50: 0x7B, 0x4F: 0x7C, // up, down, left, right
        0x4A: 0x73, 0x4D: 0x77, 0x4B: 0x74, 0x4E: 0x79, 0x4C: 0x75, 0x49: 0x72, // Home, End, Page Up, Page Down, Delete Forward, Insert
        0x3A: 0x7A, 0x3B: 0x78, 0x3C: 0x63, 0x3D: 0x76, 0x3E: 0x60, 0x3F: 0x61, // F1 to F6
        0x40: 0x62, 0x41: 0x64, 0x42: 0x65, 0x43: 0x6D, 0x44: 0x67, 0x45: 0x6F, // F7 to F12
    ]

    /// What ⌃ and a key send: a letter's control code, and those of space,
    /// [ \ ] ^ and _ (⌃[ is Esc). Nil for a key with none.
    public static func control(_ key: String) -> Data? {
        guard key.unicodeScalars.count == 1, let s = key.lowercased().unicodeScalars.first else { return nil }
        if s == " " { return Data([0]) }
        guard ("a"..."z").contains(s) || "[\\]^_".unicodeScalars.contains(s) else { return nil }
        return Data([UInt8(s.value & 0x1F)])
    }

    /// The same for a hardware keyboard's key: `ignoringModifiers` leaves ⇧
    /// out too, so ⌃_ comes as ⇧ and "-", and ⌃^ as ⇧ and "6".
    public static func control(characters: String, ignoringModifiers: String, shift: Bool) -> Data? {
        if let d = control(ignoringModifiers) ?? control(characters) { return d }
        // Already the code itself.
        if characters.unicodeScalars.count == 1, let s = characters.unicodeScalars.first, s.value < 0x20 { return Data([UInt8(s.value)]) }
        guard shift else { return nil }
        return ["-": "_", "6": "^", "2": " "][ignoringModifiers].flatMap { control($0) }
    }
}
