import XCTest
@testable import HammockKit

/// The address bar filling in an address from the Group's history.
final class AddressCompletionTests: XCTestCase {
    private let history = ["https://www.github.com/acme/widgets", "https://example.com/docs", "http://localhost:3000/api", "file:///Users/me/a.html"]

    func testShowsAddressesWithoutSchemeOrWWW() {
        XCTAssertEqual(AddressCompletion.display("https://www.github.com/acme"), "github.com/acme")
        XCTAssertEqual(AddressCompletion.display("file:///Users/me/a.html"), "/Users/me/a.html")
    }

    func testCompletesToTheSiteUntilASlashIsTyped() {
        XCTAssertEqual(AddressCompletion.complete("git", with: history), "github.com/")
        XCTAssertEqual(AddressCompletion.complete("github.com/a", with: history), "github.com/acme/widgets")
        XCTAssertEqual(AddressCompletion.complete("local", with: history), "localhost:3000/")
    }

    func testKeepsWhatWasTypedAsTyped() {
        XCTAssertEqual(AddressCompletion.complete("GitH", with: history), "GitHub.com/")
    }

    func testMatchesTheWholeAddressToo() {
        XCTAssertEqual(AddressCompletion.complete("https://ex", with: history), "https://example.com/")
        XCTAssertEqual(AddressCompletion.complete("/Users/me/", with: history), "/Users/me/a.html")
    }

    func testGoesToTheSiteWithItsOwnScheme() {
        XCTAssertEqual(AddressCompletion.url(for: "localhost:3000/", in: history), "http://localhost:3000/")
        XCTAssertEqual(AddressCompletion.url(for: "github.com/acme/widgets", in: history), "https://www.github.com/acme/widgets")
        XCTAssertEqual(AddressCompletion.url(for: "github.com/", in: history), "https://www.github.com/")
        XCTAssertNil(AddressCompletion.url(for: "github.com/acme", in: history))
        XCTAssertNil(AddressCompletion.url(for: "unknown.example/", in: history))
    }

    func testLeavesSearchesAndUnknownsAlone() {
        XCTAssertNil(AddressCompletion.complete("git hub", with: history))
        XCTAssertNil(AddressCompletion.complete("nothing", with: history))
        XCTAssertNil(AddressCompletion.complete("", with: history))
        XCTAssertNil(AddressCompletion.complete("example.com/docs", with: history)) // all typed already
    }
}
