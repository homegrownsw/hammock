import Foundation
import Testing
@testable import HammockKit

/// Pictures on the web that a message shows, fetched when asked for.
@MainActor
@Suite(.serialized) struct WebPicturesTests {
    /// The network, here: what each path answers with, and what was asked for.
    private final class Net: URLProtocol {
        nonisolated(unsafe) static var asked: [URLRequest] = []
        static let png = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]) + Data(count: 100_000)

        override class func canInit(with request: URLRequest) -> Bool { true }
        override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
        override func stopLoading() {}
        override func startLoading() {
            Self.asked.append(request)
            let url = request.url!
            let to: String? = switch url.path() {
            case "/moved.png": "https://cdn.example/a.png"
            case "/router.png": "https://192.168.1.1/a.png"
            case "/clear.png": "http://cdn.example/a.png"
            default: nil
            }
            func answer(_ status: Int, _ headers: [String: String] = [:]) -> HTTPURLResponse {
                HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: headers)!
            }
            if let to {
                client?.urlProtocol(self, wasRedirectedTo: URLRequest(url: URL(string: to)!), redirectResponse: answer(302, ["Location": to]))
                return
            }
            let (status, headers, body): (Int, [String: String], Data) = switch url.path() {
            case "/a.png": (200, ["Set-Cookie": "id=1"], Self.png)
            case "/page.png": (200, ["Content-Type": "image/png"], Data(repeating: 0x3C, count: 100_000))
            case "/huge.png": (200, ["Content-Length": "\(WebPictures.limit + 1)"], Self.png)
            default: (404, [:], Self.png)
            }
            client?.urlProtocol(self, didReceive: answer(status, headers), cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: body)
            client?.urlProtocolDidFinishLoading(self)
        }
    }

    private let pictures = WebPictures(protocols: [Net.self])

    init() { Net.asked = [] }

    @Test func oneIsFetchedOnceAndKept() async {
        let ref = "web:https://example.com/a.png?q=1"
        #expect(pictures.picture(ref) == nil)
        #expect(Net.asked.isEmpty)
        #expect(await pictures.load(ref) == Net.png)
        #expect(await pictures.load(ref) == Net.png)
        #expect(pictures.picture(ref) == Net.png)
        // Another query is another picture.
        #expect(pictures.picture("web:https://example.com/a.png?q=2") == nil)
        #expect(Net.asked.map { $0.url?.absoluteString } == ["https://example.com/a.png?q=1"])
    }

    @Test func theRequestSaysNothingAboutYou() async {
        _ = await pictures.load("web:https://example.com/a.png?q=1")
        _ = await pictures.load("web:https://example.com/a.png?q=2")
        #expect(Net.asked.count == 2)
        for r in Net.asked { #expect(Set((r.allHTTPHeaderFields ?? [:]).keys).isDisjoint(with: ["Cookie", "Referer", "Authorization"])) }
    }

    @Test func onlyAPictureIsTaken() async {
        for path in ["gone.png", "page.png", "huge.png"] {
            #expect(await pictures.load("web:https://example.com/\(path)") == nil, "\(path)")
            #expect(pictures.picture("web:https://example.com/\(path)") == nil, "\(path)")
        }
    }

    @Test func aRedirectStaysOnHTTPSAndOutOfThisNetwork() async {
        #expect(await pictures.load("web:https://example.com/moved.png") == Net.png)
        #expect(await pictures.load("web:https://example.com/router.png") == nil)
        #expect(await pictures.load("web:https://example.com/clear.png") == nil)
        #expect(Net.asked.compactMap { $0.url?.host() } == ["example.com", "cdn.example", "example.com", "example.com"])
        for to in ["https://[::1]/a", "https://router/a", "https://nas.local/a", "https://localhost./a", "https://me:pw@cdn.example/a"] {
            #expect(!WebPictures.follows(URL(string: "https://example.com/a")!, URL(string: to)!), "\(to)")
        }
        // Where you were told it would load from.
        #expect(WebPictures.follows(URL(string: "https://nas.local/a")!, URL(string: "https://nas.local/b")!))
    }

    @Test func onlyHTTPSWithNoNameOrPasswordIsFetched() {
        #expect(WebPictures.address("web:https://example.com/a.png") != nil)
        for ref in ["https://example.com/a.png", "web:http://example.com/a.png", "web:https://me:pw@example.com/a.png", "web:file:///tmp/a.png", "web:"] {
            #expect(WebPictures.address(ref) == nil, "\(ref)")
        }
    }

    @Test func anSVGIsKnownByItsFirstElement() {
        #expect(AgentWebBridge.mediaType(Data("\u{FEFF}<?xml version=\"1.0\"?>\n<!-- a -->\n<svg xmlns=\"x\"/>".utf8)) == "image/svg+xml")
        #expect(AgentWebBridge.mediaType(Data("<html><svg></svg></html>".utf8)) == "")
    }
}
