import XCTest
@testable import HammockKit

final class ScheduleComingTextTests: XCTestCase {
    private var cal: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "Europe/London")!
        return c
    }()
    private let locale = Locale(identifier: "en_GB")

    private func at(_ y: Int, _ m: Int, _ d: Int, _ h: Int, _ min: Int) -> Date {
        cal.date(from: DateComponents(year: y, month: m, day: d, hour: h, minute: min))!
    }

    func testTodayTomorrowThenWeekdaysThenDates() {
        let now = at(2026, 11, 4, 10, 0) // a Wednesday
        let runs = [at(2026, 11, 4, 17, 0), at(2026, 11, 5, 8, 30), at(2026, 11, 9, 8, 30), at(2026, 11, 16, 8, 30), at(2027, 1, 4, 8, 30)]
        // (The time as the locale writes it: 08:30 or 8:30, by macOS version.)
        var style = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, calendar: cal)
        style.timeZone = cal.timeZone
        let t1700 = runs[0].formatted(style), t0830 = runs[1].formatted(style)
        XCTAssertEqual(Schedule.comingText(runs, now: now, calendar: cal, locale: locale),
                       "Today \(t1700), Tomorrow \(t0830), Mon \(t0830), Mon 16 Nov \(t0830), 4 Jan 2027 \(t0830)")
    }

    func testNoneIsEmpty() {
        XCTAssertEqual(Schedule.comingText([], calendar: cal, locale: locale), "")
    }
}
