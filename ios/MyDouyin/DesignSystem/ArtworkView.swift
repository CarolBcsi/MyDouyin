import UIKit

/// Loads one remote image at a time for a view: a new URL cancels the old load,
/// and a load that finishes after the view moved on is dropped.
@MainActor
final class RemoteImageLoader {
    private(set) var url: URL?
    private var task: Task<Void, Never>?
    private var loaded = false

    /// Shows `url` through `apply`: nil first (the fallback art), then the image,
    /// `animated` when it had to be fetched. The same URL again is a no-op.
    func load(
        _ url: URL?,
        targetPixelSize: CGSize? = nil,
        apply: @escaping @MainActor (UIImage?, _ animated: Bool) -> Void
    ) {
        if url == self.url, url != nil, task != nil || loaded { return }
        task?.cancel()
        task = nil
        loaded = false
        self.url = url
        guard let url else {
            apply(nil, false)
            return
        }
        if let cached = ImagePipeline.shared.cachedImage(for: url) {
            loaded = true
            apply(cached, false)
            return
        }
        apply(nil, false)
        task = Task { [weak self] in
            let image = try? await ImagePipeline.shared.image(for: url, targetPixelSize: targetPixelSize)
            guard let self, !Task.isCancelled, self.url == url else { return }
            self.task = nil
            self.loaded = image != nil
            if let image { apply(image, true) }
        }
    }

    func cancel() {
        load(nil) { _, _ in }
    }
}

/// `UIImageView` whose loaded bitmap size never overrides its card's aspect-ratio constraints.
private final class NonIntrinsicImageView: UIImageView {
    override var intrinsicContentSize: CGSize {
        CGSize(width: UIView.noIntrinsicMetric, height: UIView.noIntrinsicMetric)
    }
}

/// Cover artwork view showing a quiet neutral surface while loading or without a cover,
/// and fading in the remote image once fetched.
@MainActor
final class MediaArtworkView: UIView {

    private let bookSpineView = UIView()
    private let remoteImageView = NonIntrinsicImageView()
    private let remoteLoader = RemoteImageLoader()
    private let bottomScrimLayer = CAGradientLayer()

    private let topLeftBadge = PillBadgeView()
    private let topRightBadge = PillBadgeView()
    private let bottomRightBadge = PillBadgeView()
    private let progressTrack = UIView()
    private let progressFill = UIView()
    private var progressFillWidth: NSLayoutConstraint?

    private var wantsBottomScrim = true

    /// Shows the image whole on black, as a player does a video of another shape, rather than filling the view with it.
    var isLetterboxed = false {
        didSet {
            remoteImageView.contentMode = isLetterboxed ? .scaleAspectFit : .scaleAspectFill
            backgroundColor = isLetterboxed ? .black : Theme.surfaceElevated
        }
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = Theme.surfaceElevated
        clipsToBounds = true
        applyContinuousCorners(Theme.Radius.card)

        remoteImageView.contentMode = .scaleAspectFill
        remoteImageView.clipsToBounds = true
        remoteImageView.isHidden = true
        remoteImageView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(remoteImageView)

        bookSpineView.backgroundColor = Theme.hairline
        bookSpineView.isHidden = true
        bookSpineView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(bookSpineView)

        bottomScrimLayer.colors = [
            UIColor.clear.cgColor,
            UIColor(white: 0, alpha: 0.18).cgColor,
            UIColor(white: 0, alpha: 0.68).cgColor,
        ]
        bottomScrimLayer.locations = [0.35, 0.70, 1.0]
        bottomScrimLayer.isHidden = true
        layer.addSublayer(bottomScrimLayer)

        for badge in [topLeftBadge, topRightBadge, bottomRightBadge] {
            badge.translatesAutoresizingMaskIntoConstraints = false
            badge.isHidden = true
            addSubview(badge)
        }

        progressTrack.backgroundColor = Theme.hairlineStrong
        progressTrack.isHidden = true
        progressTrack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(progressTrack)

        progressFill.backgroundColor = .white
        progressFill.translatesAutoresizingMaskIntoConstraints = false
        progressTrack.addSubview(progressFill)

        progressFillWidth = progressFill.widthAnchor.constraint(equalTo: progressTrack.widthAnchor, multiplier: 0.001)

        NSLayoutConstraint.activate([
            remoteImageView.topAnchor.constraint(equalTo: topAnchor),
            remoteImageView.leadingAnchor.constraint(equalTo: leadingAnchor),
            remoteImageView.trailingAnchor.constraint(equalTo: trailingAnchor),
            remoteImageView.bottomAnchor.constraint(equalTo: bottomAnchor),

            bookSpineView.topAnchor.constraint(equalTo: topAnchor),
            bookSpineView.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 8),
            bookSpineView.bottomAnchor.constraint(equalTo: bottomAnchor),
            bookSpineView.widthAnchor.constraint(equalToConstant: 2),

            topLeftBadge.topAnchor.constraint(equalTo: topAnchor, constant: Theme.Space.sm),
            topLeftBadge.leadingAnchor.constraint(equalTo: leadingAnchor, constant: Theme.Space.sm),

            topRightBadge.topAnchor.constraint(equalTo: topAnchor, constant: Theme.Space.sm),
            topRightBadge.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -Theme.Space.sm),

            bottomRightBadge.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -Theme.Space.sm),
            bottomRightBadge.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -Theme.Space.sm),

            progressTrack.leadingAnchor.constraint(equalTo: leadingAnchor),
            progressTrack.trailingAnchor.constraint(equalTo: trailingAnchor),
            progressTrack.bottomAnchor.constraint(equalTo: bottomAnchor),
            progressTrack.heightAnchor.constraint(equalToConstant: 3),

            progressFill.leadingAnchor.constraint(equalTo: progressTrack.leadingAnchor),
            progressFill.topAnchor.constraint(equalTo: progressTrack.topAnchor),
            progressFill.bottomAnchor.constraint(equalTo: progressTrack.bottomAnchor),
            progressFillWidth!,
        ])
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        bottomScrimLayer.frame = bounds
    }

    func configure(
        mood: ArtworkMood,
        monogram: String,
        topLeftText: String? = nil,
        topLeftAccent: UIColor? = nil,
        topRightText: String? = nil,
        bottomRightText: String? = nil,
        progress: CGFloat = 0,
        progressAccent: UIColor? = nil,
        bookStyle: Bool = false,
        showBottomScrim: Bool = true,
        badgeScale: CGFloat = 1,
        coverURL: URL? = nil
    ) {
        _ = mood
        _ = monogram
        bookSpineView.isHidden = !bookStyle
        wantsBottomScrim = showBottomScrim

        configureBadge(topLeftBadge, text: topLeftText, tint: topLeftAccent, scale: badgeScale)
        configureBadge(topRightBadge, text: topRightText, tint: nil, scale: badgeScale)
        configureBadge(bottomRightBadge, text: bottomRightText, tint: nil, scale: badgeScale)

        if progress > 0.01 {
            progressTrack.isHidden = false
            progressFill.backgroundColor = progressAccent ?? .white
            progressFillWidth?.isActive = false
            progressFillWidth = progressFill.widthAnchor.constraint(
                equalTo: progressTrack.widthAnchor,
                multiplier: min(max(progress, 0.04), 1.0)
            )
            progressFillWidth?.isActive = true
        } else {
            progressTrack.isHidden = true
        }

        setImageURL(coverURL)
    }

    /// Shows the image at `url` over the neutral surface, fading it in once loaded.
    /// nil, or a failed load, leaves the quiet neutral surface. A new call cancels the
    /// previous load, so a reused cell never shows the cover of the card it held before.
    func setImageURL(_ url: URL?) {
        let targetSize: CGSize?
        if bounds.width > 0, bounds.height > 0 {
            let scale = max(window?.windowScene?.screen.scale ?? traitCollection.displayScale, 2.0)
            targetSize = CGSize(width: bounds.width * scale, height: bounds.height * scale)
        } else {
            targetSize = nil
        }
        remoteLoader.load(url, targetPixelSize: targetSize) { [weak self] image, animated in
            self?.showRemoteImage(image, animated: animated)
        }
        applyArtworkVisibility()
    }

    func prepareForReuse() {
        setImageURL(nil)
    }

    private func showRemoteImage(_ image: UIImage?, animated: Bool) {
        remoteImageView.image = image
        remoteImageView.isHidden = image == nil
        applyArtworkVisibility()
        guard image != nil, animated else {
            remoteImageView.alpha = 1
            return
        }
        remoteImageView.alpha = 0
        UIView.animate(withDuration: 0.22, delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
            self.remoteImageView.alpha = 1
        }
    }

    private func applyArtworkVisibility() {
        let covered = remoteImageView.image != nil
        bottomScrimLayer.isHidden = !(wantsBottomScrim && covered)
        bookSpineView.backgroundColor = covered ? UIColor(white: 1.0, alpha: 0.16) : Theme.hairline
        progressTrack.backgroundColor = covered ? UIColor(white: 1.0, alpha: 0.22) : Theme.hairlineStrong
    }

    private func configureBadge(_ badge: PillBadgeView, text: String?, tint: UIColor?, scale: CGFloat) {
        if let text, !text.isEmpty {
            badge.isHidden = false
            badge.configure(text: text, fill: tint ?? UIColor(white: 0.06, alpha: 0.68), ink: .white, scale: scale)
        } else {
            badge.isHidden = true
        }
    }

    static func palette(for mood: ArtworkMood) -> (UIColor, UIColor, UIColor, UIColor) {
        switch mood {
        case .crimsonGold:
            return (UIColor(hex: 0x3D141C), UIColor(hex: 0x7A2430), UIColor(hex: 0x1E1216), UIColor(hex: 0xE6A15C))
        case .midnightCyan:
            return (UIColor(hex: 0x0C1E2C), UIColor(hex: 0x143D52), UIColor(hex: 0x09131B), UIColor(hex: 0x38D9D2))
        case .obsidianEmber:
            return (UIColor(hex: 0x1E1818), UIColor(hex: 0x4A251B), UIColor(hex: 0x121011), UIColor(hex: 0xFF6B4A))
        case .slateCobalt:
            return (UIColor(hex: 0x131D30), UIColor(hex: 0x1E3A63), UIColor(hex: 0x0D1320), UIColor(hex: 0x4DA3FF))
        case .forestJade:
            return (UIColor(hex: 0x0F2620), UIColor(hex: 0x1B4D3E), UIColor(hex: 0x0A1814), UIColor(hex: 0x34D399))
        case .violetNoir:
            return (UIColor(hex: 0x1D1633), UIColor(hex: 0x3A2766), UIColor(hex: 0x110E1F), UIColor(hex: 0xA78BFA))
        case .warmOchre:
            return (UIColor(hex: 0x2F2214), UIColor(hex: 0x614424), UIColor(hex: 0x1B140C), UIColor(hex: 0xF5B971))
        case .inkPorcelain:
            return (UIColor(hex: 0x252B36), UIColor(hex: 0x3D4657), UIColor(hex: 0x171B22), UIColor(hex: 0xB8C4D9))
        case .coralRose:
            return (UIColor(hex: 0x351727), UIColor(hex: 0x732A4E), UIColor(hex: 0x1A0D14), UIColor(hex: 0xFB7299))
        case .indigoMist:
            return (UIColor(hex: 0x171B36), UIColor(hex: 0x2B336B), UIColor(hex: 0x0D1021), UIColor(hex: 0x818CF8))
        }
    }
}

/// Compact badge pill with tabular numeric font for durations, scores, and LIVE indicators.
@MainActor
final class PillBadgeView: UIView {
    private let label = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        applyContinuousCorners(Theme.Radius.badge)
        label.setContentCompressionResistancePriority(.required, for: .horizontal)
        label.setContentHuggingPriority(.required, for: .horizontal)
        label.translatesAutoresizingMaskIntoConstraints = false
        addSubview(label)
        NSLayoutConstraint.activate([
            label.topAnchor.constraint(equalTo: topAnchor, constant: 3),
            label.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -3),
            label.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 6),
            label.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -6),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(text: String, fill: UIColor, ink: UIColor, scale: CGFloat = 1) {
        backgroundColor = fill
        label.font = Theme.Font.tabularMeta(size: 11 * scale, weight: .semibold)
        label.text = text
        label.textColor = ink
    }
}

/// Circular editorial monogram avatar, or the remote avatar once it loads.
@MainActor
final class AvatarBadgeView: UIView {
    private let gradient = CAGradientLayer()
    private let initialLabel = UILabel()
    private let imageView = NonIntrinsicImageView()
    private let remoteLoader = RemoteImageLoader()
    private var isSquareAvatar = false

    override init(frame: CGRect) {
        super.init(frame: frame)
        clipsToBounds = true
        gradient.startPoint = CGPoint(x: 0, y: 0)
        gradient.endPoint = CGPoint(x: 1, y: 1)
        layer.addSublayer(gradient)

        initialLabel.font = .systemFont(ofSize: 14, weight: .semibold)
        initialLabel.textColor = .white
        initialLabel.textAlignment = .center
        initialLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(initialLabel)

        imageView.contentMode = .scaleAspectFill
        imageView.clipsToBounds = true
        imageView.isHidden = true
        imageView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(imageView)

        NSLayoutConstraint.activate([
            initialLabel.centerXAnchor.constraint(equalTo: centerXAnchor),
            initialLabel.centerYAnchor.constraint(equalTo: centerYAnchor),

            imageView.topAnchor.constraint(equalTo: topAnchor),
            imageView.leadingAnchor.constraint(equalTo: leadingAnchor),
            imageView.trailingAnchor.constraint(equalTo: trailingAnchor),
            imageView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if isSquareAvatar {
            layer.cornerRadius = min(8, bounds.height * 0.22)
            layer.cornerCurve = .continuous
        } else {
            layer.cornerRadius = bounds.height / 2
            layer.cornerCurve = .circular
        }
        gradient.frame = bounds
    }

    func configure(name: String, mood: ArtworkMood, fontSize: CGFloat = 14, avatarURL: URL? = nil, square: Bool = false) {
        isSquareAvatar = square
        setNeedsLayout()
        let p = MediaArtworkView.palette(for: mood)
        gradient.colors = [p.1.cgColor, p.3.cgColor]
        initialLabel.font = .systemFont(ofSize: fontSize, weight: .semibold)
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        initialLabel.text = trimmed.first.map(String.init) ?? "M"
        setImageURL(avatarURL)
    }

    /// Shows the avatar at `url` over the monogram; nil or a failed load keeps the monogram.
    func setImageURL(_ url: URL?) {
        let scale = max(window?.windowScene?.screen.scale ?? traitCollection.displayScale, 2.0)
        let side = max(bounds.width, bounds.height, 48) * scale
        let targetSize = CGSize(width: side, height: side)
        remoteLoader.load(url, targetPixelSize: targetSize) { [weak self] image, animated in
            guard let self else { return }
            self.imageView.image = image
            self.imageView.isHidden = image == nil
            self.initialLabel.isHidden = image != nil
            guard image != nil, animated else {
                self.imageView.alpha = 1
                return
            }
            self.imageView.alpha = 0
            UIView.animate(withDuration: 0.2) { self.imageView.alpha = 1 }
        }
    }

    func prepareForReuse() {
        setImageURL(nil)
    }
}
