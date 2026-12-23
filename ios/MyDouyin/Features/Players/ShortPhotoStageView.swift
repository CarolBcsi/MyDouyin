import UIKit

/// A 抖音 图文 post's pictures over its music (#1388). They turn by themselves until the reader turns one:
/// the post then stays on that picture, its music going on, until played on after a pause or left.
@MainActor
final class ShortPhotoStageView: UIView, UIScrollViewDelegate {
    /// How long each picture shows before the next, as on the desktop (albumDwell in internal/app/album.go).
    static let dwell: TimeInterval = 3.5
    /// Past this many the pictures are counted, not drawn as segments.
    private static let maxSegments = 20

    /// Empty, over the feed cell's tap surface: it takes the swipes there, and the pictures, under the captions
    /// and their shade, move with it.
    let scrollView = UIScrollView()
    private let strip = UIView()
    /// Which picture of how many, for the foot of the cell's overlay.
    let progress = UIStackView()

    private(set) var urls: [URL] = []
    private(set) var page = 0
    private(set) var isHeld = false
    var isPlaying = false {
        didSet { if isPlaying != oldValue { scheduleTurn() } }
    }

    private var pictures: [UIImageView] = []
    private var loaders: [RemoteImageLoader] = []
    private let segments = UIStackView()
    private let counter = UILabel()
    private var turnTask: Task<Void, Never>?
    private var pageBeforeDrag = 0
    private var heldBeforeDrag = false

    var turnsPictures: Bool { urls.count > 1 }

    /// Whether a swipe moving that way has a picture to bring in. At rest on the last one, or the first, it has
    /// none and is the feed's (#1439).
    func hasPicture(toward velocityX: CGFloat) -> Bool {
        let x = scrollView.contentOffset.x
        return velocityX < 0 ? x < scrollView.contentSize.width - scrollView.bounds.width - 1 : x > 1
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        isHidden = true
        backgroundColor = .black
        isAccessibilityElement = true
        accessibilityTraits = .image
        scrollView.isPagingEnabled = true
        scrollView.showsHorizontalScrollIndicator = false
        scrollView.contentInsetAdjustmentBehavior = .never
        scrollView.scrollsToTop = false
        scrollView.delegate = self
        scrollView.isHidden = true
        addSubview(strip)

        progress.axis = .horizontal
        progress.alignment = .center
        progress.spacing = 10
        progress.isHidden = true
        progress.isUserInteractionEnabled = false
        segments.axis = .horizontal
        segments.distribution = .fillEqually
        segments.spacing = 4
        counter.font = Theme.Font.tabularMeta(size: 12, weight: .medium)
        counter.textColor = .white
        counter.setContentHuggingPriority(.required, for: .horizontal)
        counter.setContentCompressionResistancePriority(.required, for: .horizontal)
        progress.addArrangedSubview(segments)
        progress.addArrangedSubview(counter)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    /// Shows `urls` from the first; the same ones again go on where they are.
    func show(_ urls: [URL]) {
        guard urls != self.urls else { return }
        self.urls = urls
        pictures.forEach { $0.removeFromSuperview() }
        pictures = urls.map { _ in
            let view = UIImageView()
            view.contentMode = .scaleAspectFit
            strip.addSubview(view)
            return view
        }
        loaders = urls.map { _ in RemoteImageLoader() }
        segments.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if urls.count <= Self.maxSegments {
            for _ in urls {
                let bar = UIView()
                bar.layer.cornerRadius = 1.25
                bar.heightAnchor.constraint(equalToConstant: 2.5).isActive = true
                segments.addArrangedSubview(bar)
            }
        }
        isHidden = urls.isEmpty
        progress.isHidden = !turnsPictures
        scrollView.isHidden = !turnsPictures
        setNeedsLayout()
        restart()
    }

    /// Back to the first picture, turning by itself: the post was left.
    func restart() {
        isHeld = false
        page = 0
        scrollView.setContentOffset(.zero, animated: false)
        pageChanged()
        scheduleTurn()
    }

    /// Played on after a pause: the pictures turn by themselves again.
    func playOn() {
        guard isHeld else { return }
        isHeld = false
        updateProgress()
        scheduleTurn()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard scrollView.frame.size != bounds.size || scrollView.contentSize.width != bounds.width * CGFloat(urls.count) else { return }
        scrollView.frame = bounds
        strip.frame = bounds
        scrollView.contentSize = CGSize(width: bounds.width * CGFloat(urls.count), height: bounds.height)
        for (i, view) in pictures.enumerated() {
            view.frame = CGRect(x: bounds.width * CGFloat(i), y: 0, width: bounds.width, height: bounds.height)
        }
        scrollView.contentOffset = CGPoint(x: bounds.width * CGFloat(page), y: 0)
        strip.bounds.origin.x = scrollView.contentOffset.x
    }

    func scrollViewDidScroll(_ scrollView: UIScrollView) {
        strip.bounds.origin.x = scrollView.contentOffset.x
    }

    // MARK: - Turning

    private func scheduleTurn() {
        turnTask?.cancel()
        turnTask = nil
        guard isPlaying, !isHeld, turnsPictures else { return }
        turnTask = Task { [weak self] in
            try? await Task.sleepCompat(milliseconds: Int(Self.dwell * 1000))
            guard !Task.isCancelled, let self else { return }
            // After the last one, from the first again, as a short video loops here.
            self.turn(to: (self.page + 1) % self.urls.count)
            self.scheduleTurn()
        }
    }

    private func turn(to next: Int) {
        page = next
        scrollView.setContentOffset(CGPoint(x: bounds.width * CGFloat(next), y: 0), animated: window != nil && next > 0)
        pageChanged()
    }

    private func pageChanged() {
        // The picture shown and the ones beside it.
        for i in [page, page + 1, page - 1] where urls.indices.contains(i) {
            loaders[i].load(urls[i]) { [weak view = pictures[i]] image, _ in view?.image = image }
        }
        accessibilityLabel = "第 \(page + 1) 张，共 \(urls.count) 张"
        updateProgress()
    }

    /// Lit up to the picture shown, or that one alone while it is held.
    private func updateProgress() {
        for (i, bar) in segments.arrangedSubviews.enumerated() {
            let lit = isHeld ? i == page : i <= page
            bar.backgroundColor = UIColor(white: 1, alpha: lit ? 1 : 0.35)
        }
        counter.text = "\(page + 1)/\(urls.count)"
    }

    func scrollViewWillBeginDragging(_ scrollView: UIScrollView) {
        pageBeforeDrag = page
        heldBeforeDrag = isHeld
        isHeld = true
        scheduleTurn()
    }

    func scrollViewWillEndDragging(_ scrollView: UIScrollView, withVelocity velocity: CGPoint, targetContentOffset: UnsafeMutablePointer<CGPoint>) {
        guard bounds.width > 0 else { return }
        page = min(max(Int((targetContentOffset.pointee.x / bounds.width).rounded()), 0), urls.count - 1)
        isHeld = heldBeforeDrag || page != pageBeforeDrag
        pageChanged()
        scheduleTurn()
    }
}
