import AVFoundation
import UIKit
import XCTest
@testable import MyDouyin

/// A 图文 post's pictures turn by themselves over its music until one is turned to by hand: the post then
/// stays there, the music going on, until played on (#1388).
@MainActor
final class DouyinPhotoPost1388Tests: XCTestCase {
    private var window: UIWindow?

    override func tearDown() async throws {
        window?.isHidden = true
        window = nil
        MockURLProtocol.reset()
    }

    private func picture(_ i: Int) -> Data {
        UIGraphicsImageRenderer(size: CGSize(width: 300, height: 400)).pngData { context in
            [UIColor.systemBlue, .systemGreen, .systemOrange][i].setFill()
            context.fill(CGRect(x: 0, y: 0, width: 300, height: 400))
            ("图 \(i + 1)" as NSString).draw(at: CGPoint(x: 90, y: 160), withAttributes: [.font: UIFont.boldSystemFont(ofSize: 60), .foregroundColor: UIColor.white])
        }
    }

    /// A feed on a post of three pictures, playing.
    private func openPost() async throws -> (feed: ShortFeedViewController, stage: ShortPhotoStageView, player: AVPlayer) {
        let harness = try DouyinHarness()
        let clip = try await DouyinHarness.clip()
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let photos = try (0..<3).map { i in
            let file = folder.appendingPathComponent("\(i).png")
            try picture(i).write(to: file)
            return #"{"url":"\#(file.absoluteString)","width":300,"height":400}"#
        }
        MockURLProtocol.route("/api/v1/play", 200, Data(#"{"sessionId":"s","source":"douyin","id":"post","streamUrl":"\#(clip.absoluteString)","streamType":"progressive","danmaku":{},"actions":{},"photos":[\#(photos.joined(separator: ","))]}"#.utf8))
        let feed = ShortFeedViewController(
            items: [harness.card("post", extra: ["photoCount": .int(3)]), harness.card("next")], store: harness.store, router: harness.router
        )
        window = harness.show(feed)
        await waitFor("the pictures", in: window) { feed.view.shown(ShortPhotoStageView.self).contains { $0.turnsPictures && $0.isPlaying } }
        let stage = try XCTUnwrap(feed.view.shown(ShortPhotoStageView.self).first { $0.turnsPictures })
        let player = try XCTUnwrap(feed.view.shown(UIView.self).compactMap { ($0.layer as? AVPlayerLayer)?.player }.first { $0.currentItem != nil })
        return (feed, stage, player)
    }

    /// Turns by hand to picture `page`, as a swipe does.
    private func turn(_ stage: ShortPhotoStageView, to page: Int) {
        stage.scrollViewWillBeginDragging(stage.scrollView)
        var target = CGPoint(x: stage.bounds.width * CGFloat(page), y: 0)
        withUnsafeMutablePointer(to: &target) {
            stage.scrollViewWillEndDragging(stage.scrollView, withVelocity: .zero, targetContentOffset: $0)
        }
        stage.scrollView.contentOffset = target
    }

    func testPicturesTurnUntilOneIsTurnedToByHandAndTheMusicGoesOn() async throws {
        let (feed, stage, player) = try await openPost()
        let play = try XCTUnwrap(MockURLProtocol.captured(path: "/api/v1/play").first)
        XCTAssertEqual(play.request.value(forHTTPHeaderField: "X-MyDouyin-Photos"), "1")
        XCTAssertEqual(stage.page, 0)
        await waitFor("the second picture by itself", in: window, timeout: 6) { stage.page == 1 }
        XCTAssertFalse(stage.isHeld)

        turn(stage, to: 2)
        XCTAssertTrue(stage.isHeld)
        try await Task.sleepCompat(milliseconds: Int(ShortPhotoStageView.dwell * 1000) + 800)
        XCTAssertEqual(stage.page, 2, "it stays on the picture turned to")
        XCTAssertEqual(feed.currentPageIndex, 0, "and on the post")
        XCTAssertGreaterThan(player.rate, 0, "the music goes on")

        // The music's end starts it over, not the next post.
        NotificationCenter.default.post(name: AVPlayerItem.didPlayToEndTimeNotification, object: player.currentItem)
        XCTAssertEqual(feed.currentPageIndex, 0)
        XCTAssertEqual(stage.page, 2)

        stage.playOn()
        await waitFor("the pictures to go on", in: window, timeout: 6) { stage.page == 0 }
    }

    func testADragThatTurnsNothingLeavesThePicturesTurning() async throws {
        let (_, stage, _) = try await openPost()
        turn(stage, to: 0)
        XCTAssertFalse(stage.isHeld)
        await waitFor("the second picture", in: window, timeout: 6) { stage.page == 1 }
    }
}
