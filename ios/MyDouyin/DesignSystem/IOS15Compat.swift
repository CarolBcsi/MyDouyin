import os
import UIKit

/// iOS 15-compatible unfair lock replacing `OSAllocatedUnfairLock` (iOS 16+).
final class UnfairLock<State>: @unchecked Sendable {
    private let lockPtr: UnsafeMutablePointer<os_unfair_lock_s>
    private var state: State

    init(initialState: State) {
        self.lockPtr = .allocate(capacity: 1)
        self.lockPtr.initialize(to: os_unfair_lock_s())
        self.state = initialState
    }

    deinit {
        lockPtr.deinitialize(count: 1)
        lockPtr.deallocate()
    }

    @discardableResult
    func withLock<R>(_ body: (inout State) throws -> R) rethrows -> R {
        os_unfair_lock_lock(lockPtr)
        defer { os_unfair_lock_unlock(lockPtr) }
        return try body(&state)
    }
}

extension Task where Success == Never, Failure == Never {
    /// iOS 15-compatible sleep in milliseconds (replaces `Task.sleep(for: .milliseconds(_))`).
    static func sleepCompat(milliseconds: Int) async throws {
        let clamped = max(milliseconds, 0)
        try await Task.sleep(nanoseconds: UInt64(clamped) * 1_000_000)
    }

    /// iOS 15-compatible sleep in seconds (replaces `Task.sleep(for: .seconds(_))`).
    static func sleepCompat(seconds: Int) async throws {
        let clamped = max(seconds, 0)
        try await Task.sleep(nanoseconds: UInt64(clamped) * 1_000_000_000)
    }

    /// iOS 15-compatible sleep in fractional seconds.
    static func sleepCompat(seconds: Double) async throws {
        let clamped = max(seconds, 0)
        try await Task.sleep(nanoseconds: UInt64(clamped * 1_000_000_000))
    }
}

/// Hidden helper view that bridges `traitCollectionDidChange(_:)` on iOS 15–16
/// so views and view controllers observe dynamic color / size-class changes
/// identically across iOS 15, 16, and 17+.
@MainActor
final class TraitChangeObserverView: UIView {
    enum Kind {
        case userInterfaceStyle
        case horizontalSizeClass
    }

    private let kind: Kind
    private let handler: () -> Void

    init(kind: Kind, handler: @escaping () -> Void) {
        self.kind = kind
        self.handler = handler
        super.init(frame: .zero)
        isHidden = true
        isUserInteractionEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    @available(iOS, deprecated: 17.0)
    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard let previousTraitCollection else { return }
        switch kind {
        case .userInterfaceStyle:
            if traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) {
                handler()
            }
        case .horizontalSizeClass:
            if previousTraitCollection.horizontalSizeClass != traitCollection.horizontalSizeClass {
                handler()
            }
        }
    }
}

@MainActor
protocol CompatTraitObservable: AnyObject {}

extension UIView: CompatTraitObservable {}
extension UIViewController: CompatTraitObservable {}

extension CompatTraitObservable where Self: UIView {
    func observeUserInterfaceStyleChange(_ handler: @escaping @MainActor (Self) -> Void) {
        if #available(iOS 17.0, *) {
            registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (target: Self, _) in
                handler(target)
            }
        } else {
            installCompatTraitObserver(kind: .userInterfaceStyle) { [weak self] in
                guard let self else { return }
                handler(self)
            }
        }
    }

    func observeHorizontalSizeClassChange(_ handler: @escaping @MainActor (Self) -> Void) {
        if #available(iOS 17.0, *) {
            registerForTraitChanges([UITraitHorizontalSizeClass.self]) { (target: Self, _) in
                handler(target)
            }
        } else {
            installCompatTraitObserver(kind: .horizontalSizeClass) { [weak self] in
                guard let self else { return }
                handler(self)
            }
        }
    }
}

extension CompatTraitObservable where Self: UIViewController {
    func observeUserInterfaceStyleChange(_ handler: @escaping @MainActor (Self) -> Void) {
        if #available(iOS 17.0, *) {
            registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (target: Self, _) in
                handler(target)
            }
        } else {
            view.installCompatTraitObserver(kind: .userInterfaceStyle) { [weak self] in
                guard let self else { return }
                handler(self)
            }
        }
    }

    func observeHorizontalSizeClassChange(_ handler: @escaping @MainActor (Self) -> Void) {
        if #available(iOS 17.0, *) {
            registerForTraitChanges([UITraitHorizontalSizeClass.self]) { (target: Self, _) in
                handler(target)
            }
        } else {
            view.installCompatTraitObserver(kind: .horizontalSizeClass) { [weak self] in
                guard let self else { return }
                handler(self)
            }
        }
    }
}

extension UIView {
    @discardableResult
    func installCompatTraitObserver(
        kind: TraitChangeObserverView.Kind,
        handler: @escaping @MainActor () -> Void
    ) -> TraitChangeObserverView {
        let observer = TraitChangeObserverView(kind: kind, handler: handler)
        addSubview(observer)
        return observer
    }
}

/// `name` where the system has that SF Symbol, else `fallback`: a symbol newer than the system
/// makes no image, which left its button or row blank on iOS 15.
func compatSymbol(_ name: String, fallback: String) -> String {
    UIImage(systemName: name) == nil ? fallback : name
}

extension NSCollectionLayoutGroup {
    /// iOS 15-compatible wrapper for `horizontal(layoutSize:repeatingSubitem:count:)` (iOS 16+).
    static func horizontalCompat(
        layoutSize: NSCollectionLayoutSize,
        repeatingSubitem subitem: NSCollectionLayoutItem,
        count: Int
    ) -> NSCollectionLayoutGroup {
        if #available(iOS 16.0, *) {
            return .horizontal(layoutSize: layoutSize, repeatingSubitem: subitem, count: count)
        }
        return .horizontal(layoutSize: layoutSize, subitem: subitem, count: count)
    }
}

extension UISheetPresentationController {
    /// Applies a custom fractional height detent on iOS 16+, falling back to `.medium()` / `.large()` on iOS 15.
    func applyCompatCustomDetent(
        identifier: String,
        fraction: CGFloat,
        maxHeight: CGFloat? = nil
    ) {
        if #available(iOS 16.0, *) {
            let detent = UISheetPresentationController.Detent.custom(identifier: .init(identifier)) { context in
                let proposed = context.maximumDetentValue * fraction
                if let maxHeight {
                    return min(proposed, maxHeight)
                }
                return proposed
            }
            detents = [detent]
            selectedDetentIdentifier = detent.identifier
        } else {
            detents = [.medium(), .large()]
            selectedDetentIdentifier = .medium
        }
    }
}
