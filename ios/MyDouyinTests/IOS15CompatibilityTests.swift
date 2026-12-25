import UIKit
import XCTest
@testable import MyDouyin

final class IOS15CompatibilityTests: XCTestCase {

    func testBundleMinimumOSVersionIs15_0() {
        let minOS = Bundle.main.infoDictionary?["MinimumOSVersion"] as? String
        XCTAssertEqual(minOS, "15.0", "MyDouyin app bundle must declare MinimumOSVersion 15.0")
    }

    @MainActor
    func testSymbolTheSystemLacksFallsBack() {
        XCTAssertEqual(compatSymbol("no.such.symbol", fallback: "speedometer"), "speedometer")
        XCTAssertEqual(compatSymbol("magnifyingglass", fallback: "speedometer"), "magnifyingglass")
        for tab in AppTab.allCases {
            XCTAssertNotNil(UIImage(systemName: tab.symbolName), tab.title)
            XCTAssertNotNil(UIImage(systemName: tab.selectedSymbolName), tab.title)
        }
    }

    func testUnfairLockThreadSafeMutationAndRead() async {
        let lock = UnfairLock(initialState: 0)
        let iterationsPerTask = 500
        let taskCount = 8

        await withTaskGroup(of: Void.self) { group in
            for _ in 0..<taskCount {
                group.addTask {
                    for _ in 0..<iterationsPerTask {
                        lock.withLock { value in
                            value += 1
                        }
                    }
                }
            }
        }

        let finalCount = lock.withLock { $0 }
        XCTAssertEqual(finalCount, iterationsPerTask * taskCount)

        let swapped = lock.withLock { value -> Int in
            let previous = value
            value = 42
            return previous
        }
        XCTAssertEqual(swapped, iterationsPerTask * taskCount)
        XCTAssertEqual(lock.withLock { $0 }, 42)
    }

    @MainActor
    func testTraitChangeObserverInvokesCallbackWhenUserInterfaceStyleChanges() {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 100, height: 100))
        let host = UIView(frame: window.bounds)
        host.overrideUserInterfaceStyle = .dark
        window.addSubview(host)
        window.makeKeyAndVisible()
        addTeardownBlock { @MainActor in
            window.isHidden = true
            host.removeFromSuperview()
        }

        var styleCallbackCount = 0
        let observer = host.installCompatTraitObserver(kind: .userInterfaceStyle) {
            styleCallbackCount += 1
        }
        host.layoutIfNeeded()
        XCTAssertEqual(observer.traitCollection.userInterfaceStyle, .dark)
        styleCallbackCount = 0

        // Same user interface style (matching all other color traits) must not fire the callback.
        let sameDarkTraits = UITraitCollection(traitsFrom: [
            observer.traitCollection,
            UITraitCollection(userInterfaceStyle: .dark),
        ])
        observer.traitCollectionDidChange(sameDarkTraits)
        XCTAssertEqual(styleCallbackCount, 0)

        // Changing from light to dark must fire the callback.
        let previousLightTraits = UITraitCollection(traitsFrom: [
            observer.traitCollection,
            UITraitCollection(userInterfaceStyle: .light),
        ])
        observer.traitCollectionDidChange(previousLightTraits)
        XCTAssertEqual(styleCallbackCount, 1)

        // Switching host override to light must resolve observer to light and fire when compared to dark.
        host.overrideUserInterfaceStyle = .light
        host.layoutIfNeeded()
        XCTAssertEqual(observer.traitCollection.userInterfaceStyle, .light)
        styleCallbackCount = 0
        let previousDarkTraits = UITraitCollection(traitsFrom: [
            observer.traitCollection,
            UITraitCollection(userInterfaceStyle: .dark),
        ])
        observer.traitCollectionDidChange(previousDarkTraits)
        XCTAssertEqual(styleCallbackCount, 1)
    }

    @MainActor
    func testTraitChangeObserverInvokesCallbackWhenHorizontalSizeClassChanges() {
        let host = UIView(frame: CGRect(x: 0, y: 0, width: 100, height: 100))
        var sizeClassCallbackCount = 0
        let observer = host.installCompatTraitObserver(kind: .horizontalSizeClass) {
            sizeClassCallbackCount += 1
        }

        let currentSizeClass = observer.traitCollection.horizontalSizeClass
        let otherSizeClass: UIUserInterfaceSizeClass = (currentSizeClass == .compact) ? .regular : .compact

        observer.traitCollectionDidChange(nil)
        XCTAssertEqual(sizeClassCallbackCount, 0)

        observer.traitCollectionDidChange(UITraitCollection(horizontalSizeClass: currentSizeClass))
        XCTAssertEqual(sizeClassCallbackCount, 0)

        observer.traitCollectionDidChange(UITraitCollection(horizontalSizeClass: otherSizeClass))
        XCTAssertEqual(sizeClassCallbackCount, 1)
    }
}
