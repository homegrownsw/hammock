import Foundation
import Testing
@testable import HammockKit

/// The phone terminal's ⌥ (meta) and ⌃, and a hardware keyboard's keys.
struct PhoneTerminalKeysTests {
    @Test func metaIsEscFirst() {
        #expect(PhoneTerminalKeys.meta(Data("b".utf8)) == Data("\u{1b}b".utf8))
        #expect(PhoneTerminalKeys.meta(Data([0x7F])) == Data([0x1B, 0x7F]))
    }

    @Test func optionLetterFromAHardwareKeyboard() {
        // US layout: ⌥B types ∫, ⌥F ƒ: sent as Esc b, Esc f.
        #expect(PhoneTerminalKeys.optionLetter(characters: "∫", ignoringModifiers: "b", shift: false) == Data("\u{1b}b".utf8))
        #expect(PhoneTerminalKeys.optionLetter(characters: "ƒ", ignoringModifiers: "f", shift: false) == Data("\u{1b}f".utf8))
        // A dead key (⌥E) types nothing yet.
        #expect(PhoneTerminalKeys.optionLetter(characters: "", ignoringModifiers: "e", shift: false) == Data("\u{1b}e".utf8))
        #expect(PhoneTerminalKeys.optionLetter(characters: "ı", ignoringModifiers: "B", shift: true) == Data("\u{1b}B".utf8))
    }

    @Test func optionTypesTheLayoutsOwnCharacters() {
        // German: ⌥L is @, ⌥7 is |.
        #expect(PhoneTerminalKeys.optionLetter(characters: "@", ignoringModifiers: "l", shift: false) == nil)
        #expect(PhoneTerminalKeys.optionLetter(characters: "|", ignoringModifiers: "7", shift: false) == nil)
        #expect(PhoneTerminalKeys.optionLetter(characters: ".", ignoringModifiers: ".", shift: false) == nil)
    }

    @Test func controlCodes() {
        #expect(PhoneTerminalKeys.control("c") == Data([0x03]))
        #expect(PhoneTerminalKeys.control("C") == Data([0x03]))
        #expect(PhoneTerminalKeys.control(" ") == Data([0x00]))
        #expect(PhoneTerminalKeys.control("[") == Data([0x1B]))
        #expect(PhoneTerminalKeys.control("\\") == Data([0x1C]))
        #expect(PhoneTerminalKeys.control("_") == Data([0x1F]))
        for none in ["", "1", "é", "ab", "UIKeyInputF1"] { #expect(PhoneTerminalKeys.control(none) == nil) }
    }

    @Test func controlWithShiftFromAHardwareKeyboard() {
        func sent(_ characters: String, _ ignoring: String, shift: Bool) -> Data? {
            PhoneTerminalKeys.control(characters: characters, ignoringModifiers: ignoring, shift: shift)
        }
        #expect(sent("_", "-", shift: true) == Data([0x1F]))
        #expect(sent("\u{1f}", "-", shift: true) == Data([0x1F]))
        #expect(sent("", "-", shift: true) == Data([0x1F]))
        #expect(sent("", "6", shift: true) == Data([0x1E]))
        #expect(sent("\u{3}", "c", shift: false) == Data([0x03]))
        #expect(sent("1", "1", shift: false) == nil)
    }

    @Test(arguments: [
        (0x4A, "\u{1b}[H"), (0x4D, "\u{1b}[F"), (0x4B, "\u{1b}[5~"), (0x4E, "\u{1b}[6~"), (0x4C, "\u{1b}[3~"), (0x49, "\u{1b}[2~"),
        (0x3A, "\u{1b}OP"), (0x3D, "\u{1b}OS"), (0x3E, "\u{1b}[15~"), (0x45, "\u{1b}[24~"),
        (0x52, "\u{1b}[A"), (0x4F, "\u{1b}[C"), (0x29, "\u{1b}"), (0x2B, "\t"), (0x28, "\r"), (0x2A, "\u{7f}"),
    ])
    func hardwareKeysSendWhatAMacsDo(_ hid: Int, _ sends: String) throws {
        let t = TerminalEngine(cols: 20, rows: 4)
        let key = try #require(PhoneTerminalKeys.macKeyCode(hidUsage: hid))
        #expect(t.encodeKey(macKeyCode: key, mods: [], text: nil, unshifted: 0) == Data(sends.utf8))
    }

    @Test func keysThatTypeTextAreLeftToTheKeyboard() {
        #expect(PhoneTerminalKeys.macKeyCode(hidUsage: 0x04) == nil) // A
        #expect(PhoneTerminalKeys.macKeyCode(hidUsage: 0x2C) == nil) // space
    }

    @Test func homeAndEndFollowCursorKeyMode() {
        let t = TerminalEngine(cols: 20, rows: 4)
        #expect(t.encodeKey(macKeyCode: 0x73, mods: [], text: nil, unshifted: 0) == Data("\u{1b}[H".utf8))
        #expect(t.encodeKey(macKeyCode: 0x77, mods: [], text: nil, unshifted: 0) == Data("\u{1b}[F".utf8))
        t.write(Data("\u{1b}[?1h".utf8)) // application cursor keys
        #expect(t.encodeKey(macKeyCode: 0x73, mods: [], text: nil, unshifted: 0) == Data("\u{1b}OH".utf8))
        #expect(t.encodeKey(macKeyCode: 0x77, mods: [], text: nil, unshifted: 0) == Data("\u{1b}OF".utf8))
    }
}
