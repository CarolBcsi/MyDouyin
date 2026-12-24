import UIKit

// MARK: - Internal Helpers

/// Compact dark frosted badge pill with an optional colored dot or SF Symbol prefix.
@MainActor
private final class MediaOverlayPill: UIView {
    private let dotView = UIView()
    private let symbolView = UIImageView()
    private let label = UILabel()
    private let stack = UIStackView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        applyContinuousCorners(Theme.Radius.badge)
        backgroundColor = UIColor(white: 0.06, alpha: 0.70)

        dotView.layer.cornerRadius = 3
        dotView.isHidden = true
        dotView.translatesAutoresizingMaskIntoConstraints = false

        symbolView.contentMode = .scaleAspectFit
        symbolView.isHidden = true
        symbolView.translatesAutoresizingMaskIntoConstraints = false

        label.font = Theme.Font.tabularMeta(size: 11, weight: .semibold)
        label.textColor = .white

        stack.axis = .horizontal
        stack.alignment = .center
        stack.spacing = 4
        stack.addArrangedSubview(dotView)
        stack.addArrangedSubview(symbolView)
        stack.addArrangedSubview(label)
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)

        NSLayoutConstraint.activate([
            dotView.widthAnchor.constraint(equalToConstant: 6),
            dotView.heightAnchor.constraint(equalToConstant: 6),

            symbolView.widthAnchor.constraint(equalToConstant: 10),
            symbolView.heightAnchor.constraint(equalToConstant: 10),

            stack.topAnchor.constraint(equalTo: topAnchor, constant: 3),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -3),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 6),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -6),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        text: String,
        fill: UIColor = UIColor(white: 0.06, alpha: 0.70),
        ink: UIColor = .white,
        dotColor: UIColor? = nil,
        symbolName: String? = nil,
        symbolTint: UIColor = .white
    ) {
        backgroundColor = fill
        label.text = text
        label.textColor = ink

        if let dotColor {
            dotView.isHidden = false
            dotView.backgroundColor = dotColor
        } else {
            dotView.isHidden = true
        }

        if let symbolName {
            symbolView.isHidden = false
            let cfg = UIImage.SymbolConfiguration(pointSize: 9.5, weight: .semibold)
            symbolView.image = UIImage(systemName: symbolName, withConfiguration: cfg)
            symbolView.tintColor = symbolTint
        } else {
            symbolView.isHidden = true
        }
    }
}

private enum HongguoDotPalette {
    static let liveActionCoral = UIColor(hex: 0xFF5A4E)
    static let comicIndigo = UIColor(hex: 0x6366F1)
    static let scoreGold = UIColor(hex: 0xFBBF24)
}

// MARK: - 1. HeroSpotlightCell (16:9 Editorial Hero Banner)

@MainActor
final class HeroSpotlightCell: UICollectionViewCell {
    static let reuseId = "HeroSpotlightCell"

    private let cardFrame = UIView()
    private let artworkView = MediaArtworkView()
    private let bottomScrim = GradientView(
        colors: [.clear, UIColor(white: 0, alpha: 0.36), UIColor(white: 0, alpha: 0.80)],
        locations: [0.25, 0.62, 1.0]
    )
    private let metaBadge = MediaOverlayPill()
    private let titleLabel = UILabel()
    private let subtitleLabel = UILabel()
    private let ctaContainer = UIVisualEffectView(effect: UIBlurEffect(style: .systemThinMaterialDark))
    private let ctaIcon = UIImageView()
    private let ctaLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        cardFrame.backgroundColor = Theme.surface
        cardFrame.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(cardFrame)

        artworkView.applyContinuousCorners(18)
        artworkView.clipsToBounds = true
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        cardFrame.addSubview(artworkView)

        artworkView.addSubview(bottomScrim)
        bottomScrim.pin(to: artworkView)

        metaBadge.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(metaBadge)

        titleLabel.font = .systemFont(ofSize: 20, weight: .bold)
        titleLabel.textColor = .white
        titleLabel.numberOfLines = 2
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(titleLabel)

        subtitleLabel.font = Theme.Font.caption()
        subtitleLabel.textColor = UIColor(white: 1.0, alpha: 0.78)
        subtitleLabel.numberOfLines = 1
        subtitleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        subtitleLabel.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(subtitleLabel)

        ctaContainer.applyContinuousCorners(16)
        ctaContainer.clipsToBounds = true
        ctaContainer.layer.borderWidth = 0.5
        ctaContainer.layer.borderColor = UIColor(white: 1.0, alpha: 0.24).cgColor
        ctaContainer.setContentCompressionResistancePriority(.required, for: .horizontal)
        ctaContainer.setContentHuggingPriority(.required, for: .horizontal)
        ctaContainer.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(ctaContainer)

        let playCfg = UIImage.SymbolConfiguration(pointSize: 11, weight: .bold)
        ctaIcon.image = UIImage(systemName: "play.fill", withConfiguration: playCfg)
        ctaIcon.tintColor = .white
        ctaIcon.setContentCompressionResistancePriority(.required, for: .horizontal)
        ctaIcon.translatesAutoresizingMaskIntoConstraints = false

        ctaLabel.font = .systemFont(ofSize: 12.5, weight: .semibold)
        ctaLabel.textColor = .white
        ctaLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        ctaLabel.setContentHuggingPriority(.required, for: .horizontal)
        ctaLabel.translatesAutoresizingMaskIntoConstraints = false

        let ctaStack = UIStackView(arrangedSubviews: [ctaIcon, ctaLabel])
        ctaStack.axis = .horizontal
        ctaStack.alignment = .center
        ctaStack.spacing = 5
        ctaStack.translatesAutoresizingMaskIntoConstraints = false
        ctaContainer.contentView.addSubview(ctaStack)

        NSLayoutConstraint.activate([
            cardFrame.topAnchor.constraint(equalTo: contentView.topAnchor),
            cardFrame.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            cardFrame.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            cardFrame.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: cardFrame.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: cardFrame.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: cardFrame.trailingAnchor),
            artworkView.bottomAnchor.constraint(equalTo: cardFrame.bottomAnchor),

            metaBadge.leadingAnchor.constraint(equalTo: artworkView.leadingAnchor, constant: 16),
            metaBadge.bottomAnchor.constraint(equalTo: titleLabel.topAnchor, constant: -8),

            titleLabel.leadingAnchor.constraint(equalTo: artworkView.leadingAnchor, constant: 16),
            titleLabel.trailingAnchor.constraint(lessThanOrEqualTo: ctaContainer.leadingAnchor, constant: -12),
            titleLabel.bottomAnchor.constraint(equalTo: subtitleLabel.topAnchor, constant: -4),

            subtitleLabel.leadingAnchor.constraint(equalTo: artworkView.leadingAnchor, constant: 16),
            subtitleLabel.trailingAnchor.constraint(lessThanOrEqualTo: ctaContainer.leadingAnchor, constant: -12),
            subtitleLabel.bottomAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: -16),

            ctaContainer.trailingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: -16),
            ctaContainer.bottomAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: -16),
            ctaContainer.heightAnchor.constraint(equalToConstant: 32),

            ctaStack.leadingAnchor.constraint(equalTo: ctaContainer.contentView.leadingAnchor, constant: 12),
            ctaStack.trailingAnchor.constraint(equalTo: ctaContainer.contentView.trailingAnchor, constant: -12),
            ctaStack.centerYAnchor.constraint(equalTo: ctaContainer.contentView.centerYAnchor),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.cardFrame.applyCardChrome(cornerRadius: 18)
        }
        cardFrame.applyCardChrome(cornerRadius: 18)
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.cardFrame.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.985, y: 0.985) : .identity
            }
        }
    }

    func configure(with card: MediaCard) {
        let accent = Theme.accent(for: card.source)
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            topLeftText: card.badge.isEmpty ? card.source.label : card.badge,
            topLeftAccent: accent.withAlphaComponent(0.92),
            progress: card.progressFraction,
            progressAccent: accent,
            showBottomScrim: false,
            coverURL: card.coverURL
        )

        titleLabel.text = card.title
        subtitleLabel.text = card.subtitle.isEmpty ? card.author : card.subtitle

        if !card.score.isEmpty {
            let metaText = card.categoryTag.isEmpty ? card.score : "\(card.score) · \(card.categoryTag)"
            metaBadge.isHidden = false
            metaBadge.configure(
                text: metaText,
                fill: UIColor(white: 0.08, alpha: 0.66),
                ink: .white,
                symbolName: "star.fill",
                symbolTint: HongguoDotPalette.scoreGold
            )
        } else if !card.categoryTag.isEmpty {
            let extra = card.viewerCountText.isEmpty ? card.publishedText : card.viewerCountText
            let text = extra.isEmpty ? card.categoryTag : "\(card.categoryTag) · \(extra)"
            metaBadge.isHidden = false
            metaBadge.configure(text: text)
        } else {
            metaBadge.isHidden = true
        }

        switch card.source.content {
        case .reader, .comic:
            ctaLabel.text = "立即阅读"
            ctaIcon.image = UIImage(systemName: "book.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .bold))
        case .feed:
            ctaLabel.text = "阅读全文"
            ctaIcon.image = UIImage(systemName: "doc.text.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .bold))
        case .audio:
            ctaLabel.text = "立即收听"
            ctaIcon.image = UIImage(systemName: "headphones", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .bold))
        default:
            ctaLabel.text = "立即播放"
            ctaIcon.image = UIImage(systemName: "play.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .bold))
        }
    }
}

// MARK: - 2. ShortVideoCardCell (3:4 Portrait Card for Douyin / TikTok)

@MainActor
final class ShortVideoCardCell: UICollectionViewCell {
    static let reuseId = "ShortVideoCardCell"

    private let artworkView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let avatarView = AvatarBadgeView()
    private let authorLabel = UILabel()
    private let heartIcon = UIImageView()
    private let likesLabel = UILabel()
    private var aspectConstraint: NSLayoutConstraint?
    /// The sizes and gaps under the cover, each with its constant at the usual size.
    private var scaledConstraints: [(constraint: NSLayoutConstraint, usual: CGFloat)] = []
    private var scale: CGFloat = 0

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        artworkView.applyContinuousCorners(Theme.Radius.card)
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(artworkView)

        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 2
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(titleLabel)

        avatarView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(avatarView)

        authorLabel.textColor = Theme.textSecondary
        authorLabel.lineBreakMode = .byTruncatingTail
        authorLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        authorLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(authorLabel)

        heartIcon.tintColor = Theme.textTertiary
        heartIcon.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(heartIcon)

        likesLabel.textColor = Theme.textSecondary
        likesLabel.setContentHuggingPriority(.required, for: .horizontal)
        likesLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        likesLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(likesLabel)

        setCoverRatio(3.0 / 4.0)

        let scaled = [
            titleLabel.topAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: Theme.Space.sm),
            titleLabel.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 2),
            titleLabel.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -2),

            avatarView.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 6),
            avatarView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 2),
            avatarView.widthAnchor.constraint(equalToConstant: 16),
            avatarView.heightAnchor.constraint(equalToConstant: 16),
            avatarView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2),

            authorLabel.leadingAnchor.constraint(equalTo: avatarView.trailingAnchor, constant: 5),
            authorLabel.trailingAnchor.constraint(lessThanOrEqualTo: heartIcon.leadingAnchor, constant: -6),
            heartIcon.trailingAnchor.constraint(equalTo: likesLabel.leadingAnchor, constant: -3),
            likesLabel.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -2),
        ]
        scaledConstraints = scaled.map { ($0, $0.constant) }
        setScale(1)

        NSLayoutConstraint.activate(scaled + [
            artworkView.topAnchor.constraint(equalTo: contentView.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            authorLabel.centerYAnchor.constraint(equalTo: avatarView.centerYAnchor),
            heartIcon.centerYAnchor.constraint(equalTo: avatarView.centerYAnchor),
            likesLabel.centerYAnchor.constraint(equalTo: avatarView.centerYAnchor),
        ])
    }

    /// Everything under the cover grows together, so its height is the usual one times `scale`.
    private func setScale(_ scale: CGFloat) {
        guard scale != self.scale else { return }
        self.scale = scale
        let title = Theme.Font.cardTitleCompact(), meta = Theme.Font.meta()
        titleLabel.font = title.withSize(title.pointSize * scale)
        authorLabel.font = meta.withSize(meta.pointSize * scale)
        likesLabel.font = Theme.Font.tabularMeta(size: 11 * scale, weight: .medium)
        heartIcon.image = UIImage(
            systemName: "heart",
            withConfiguration: UIImage.SymbolConfiguration(pointSize: 10.5 * scale, weight: .medium)
        )
        for (constraint, usual) in scaledConstraints { constraint.constant = usual * scale }
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.contentView.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.975, y: 0.975) : .identity
            }
        }
    }

    /// Width over height of the cover; a note keeps its own shape in a waterfall.
    private func setCoverRatio(_ ratio: CGFloat) {
        let multiplier = 1 / max(ratio, 0.01)
        if let aspectConstraint, abs(aspectConstraint.multiplier - multiplier) < 0.001 { return }
        aspectConstraint?.isActive = false
        let constraint = artworkView.heightAnchor.constraint(equalTo: artworkView.widthAnchor, multiplier: multiplier)
        constraint.priority = .defaultHigh
        constraint.isActive = true
        aspectConstraint = constraint
    }

    func configure(with card: MediaCard, coverRatio: CGFloat = 3.0 / 4.0, scale: CGFloat = 1) {
        setCoverRatio(coverRatio)
        setScale(scale)
        let accent = Theme.accent(for: card.source)
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            // Douyin's badge is often the duration again; the corner already shows it.
            topLeftText: card.badge.isEmpty
                || card.badge.drop(while: { $0 == "0" }) == card.formattedDuration.drop(while: { $0 == "0" })
                ? nil : card.badge,
            bottomRightText: card.formattedDuration.isEmpty ? nil : card.formattedDuration,
            progress: card.progressFraction,
            progressAccent: accent,
            badgeScale: scale,
            coverURL: card.coverURL
        )
        titleLabel.text = card.title
        avatarView.configure(name: card.author, mood: card.artworkMood, fontSize: 9 * scale, avatarURL: card.authorAvatarURL)
        authorLabel.text = card.author
        likesLabel.text = card.likeCountText
        heartIcon.isHidden = card.likeCountText.isEmpty
    }
}

// MARK: - 3. DramaPosterCardCell (3:4 / 2:3 / 1:1 Poster Card)

@MainActor
final class DramaPosterCardCell: UICollectionViewCell {
    static let reuseId = "DramaPosterCardCell"

    private let artworkView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let metaLabel = UILabel()
    private var aspectConstraint: NSLayoutConstraint?

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        artworkView.applyContinuousCorners(12)
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(artworkView)

        titleLabel.font = Theme.Font.cardTitleCompact()
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(titleLabel)

        metaLabel.font = Theme.Font.meta()
        metaLabel.textColor = Theme.textSecondary
        metaLabel.numberOfLines = 1
        metaLabel.lineBreakMode = .byTruncatingTail
        metaLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(metaLabel)

        let defaultAspect = artworkView.heightAnchor.constraint(equalTo: artworkView.widthAnchor, multiplier: 4.0 / 3.0)
        defaultAspect.priority = .defaultHigh
        aspectConstraint = defaultAspect

        NSLayoutConstraint.activate([
            artworkView.topAnchor.constraint(equalTo: contentView.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            defaultAspect,

            titleLabel.topAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: 7),
            titleLabel.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 2),
            titleLabel.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -2),

            metaLabel.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 2),
            metaLabel.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 2),
            metaLabel.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -2),
            metaLabel.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2),
        ])
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.contentView.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.975, y: 0.975) : .identity
            }
        }
    }

    func configure(with card: MediaCard, aspectOverride: MediaAspect? = nil) {
        let aspect = aspectOverride ?? card.aspect
        let multiplier: CGFloat
        switch aspect {
        case .poster: multiplier = 3.0 / 2.0
        case .square: multiplier = 1.0
        case .landscape: multiplier = 9.0 / 16.0
        default: multiplier = 4.0 / 3.0
        }

        if let current = aspectConstraint, abs(current.multiplier - multiplier) > 0.01 {
            current.isActive = false
            let updated = artworkView.heightAnchor.constraint(equalTo: artworkView.widthAnchor, multiplier: multiplier)
            updated.priority = .defaultHigh
            updated.isActive = true
            aspectConstraint = updated
        }

        let accent = Theme.accent(for: card.source)
        let bottomTag: String? = {
            if !card.score.isEmpty { return "★ \(card.score)" }
            if card.source.isComicMode {
                if !card.badge.isEmpty { return card.badge }
                if card.totalEpisodes > 1 { return "全\(card.totalEpisodes)话" }
                return nil
            }
            if card.totalEpisodes > 1 { return "全\(card.totalEpisodes)集" }
            if !card.badge.isEmpty { return card.badge }
            return nil
        }()

        let hongguoWatchStatus = card.source == .hongguo
            ? (card.extra["watchStatus"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            : ""
        let hongguoSeasonCount = card.source == .hongguo
            ? max(card.extra["seasonCount"]?.intValue ?? 0, card.extra["trackedSeasons"]?.arrayValue?.count ?? 0)
            : 0
        let topLeftTag: String? = {
            guard card.source == .hongguo else { return nil }
            if hongguoSeasonCount > 1 { return "共\(hongguoSeasonCount)季" }
            if card.badge.contains("共"), card.badge.contains("季") { return card.badge }
            if !hongguoWatchStatus.isEmpty { return hongguoWatchStatus }
            return nil
        }()
        let topLeftAccent: UIColor? = {
            guard topLeftTag != nil else { return nil }
            if hongguoSeasonCount > 1 || (card.badge.contains("共") && card.badge.contains("季")) {
                return accent.withAlphaComponent(0.90)
            }
            switch hongguoWatchStatus {
            case "继续观看": return accent.withAlphaComponent(0.90)
            case "已看完": return Theme.positive.withAlphaComponent(0.86)
            case "已追剧": return Theme.warning.withAlphaComponent(0.86)
            default: return UIColor(white: 0.10, alpha: 0.74)
            }
        }()

        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            topLeftText: topLeftTag,
            topLeftAccent: topLeftAccent,
            bottomRightText: bottomTag,
            progress: card.progressFraction,
            progressAccent: accent,
            bookStyle: card.source.isReaderMode || card.source.isComicMode,
            coverURL: card.coverURL
        )

        titleLabel.text = card.title

        if card.source == .hongguo {
            if !hongguoWatchStatus.isEmpty {
                metaLabel.text = card.subtitle.isEmpty ? hongguoWatchStatus : card.subtitle
            } else if !card.likeCountText.isEmpty {
                metaLabel.text = card.likeCountText
            } else if !card.publishedText.isEmpty {
                metaLabel.text = card.publishedText
            } else {
                metaLabel.text = card.subtitle
            }
        } else if card.source.isReaderMode {
            metaLabel.text = card.episode > 1 ? "读至第 \(card.episode) 章" : card.author
        } else if card.source.isComicMode {
            metaLabel.text = card.episode > 1 ? "读至第 \(card.episode) 话" : (card.subtitle.isEmpty ? card.author : card.subtitle)
        } else if card.source.isAudioMode {
            metaLabel.text = "\(card.author) · \(card.viewerCountText)"
        } else {
            metaLabel.text = [card.categoryTag, card.publishedText].filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }
}

// MARK: - 4. LandscapeVideoCardCell (16:9 Card for Bilibili / YouTube / History)

@MainActor
final class LandscapeVideoCardCell: UICollectionViewCell {
    static let reuseId = "LandscapeVideoCardCell"

    /// A Bilibili-app style card: a white tile with the cover's counts on it, two title lines
    /// always reserved so a row lines up, and the uploader's avatar and name at the foot.
    private let tileView = UIView()
    private let artworkView = MediaArtworkView()
    private let modeIconView = UIImageView()
    private let statsStack = UIStackView()
    private let titleLabel = UILabel()
    private let badgeLabel = PaddedBadgeLabel()
    private let avatarView = AvatarBadgeView()
    private let authorLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        tileView.backgroundColor = Theme.surface
        tileView.applyContinuousCorners(10)
        tileView.clipsToBounds = true
        tileView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(tileView)

        artworkView.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(artworkView)

        modeIconView.contentMode = .scaleAspectFit
        modeIconView.applyContinuousCorners(5)
        modeIconView.clipsToBounds = true
        modeIconView.isHidden = true
        modeIconView.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(modeIconView)

        statsStack.axis = .horizontal
        statsStack.alignment = .center
        statsStack.spacing = 10
        statsStack.translatesAutoresizingMaskIntoConstraints = false
        artworkView.addSubview(statsStack)

        titleLabel.font = .systemFont(ofSize: 13.5, weight: .regular)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 2
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(titleLabel)

        badgeLabel.font = .systemFont(ofSize: 10, weight: .medium)
        badgeLabel.setContentHuggingPriority(.required, for: .horizontal)
        badgeLabel.setContentCompressionResistancePriority(.required, for: .horizontal)

        avatarView.translatesAutoresizingMaskIntoConstraints = false
        avatarView.widthAnchor.constraint(equalToConstant: 16).isActive = true
        avatarView.heightAnchor.constraint(equalToConstant: 16).isActive = true

        authorLabel.font = .systemFont(ofSize: 11.5, weight: .regular)
        authorLabel.textColor = Theme.textSecondary
        authorLabel.lineBreakMode = .byTruncatingTail
        authorLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        let footer = UIStackView(arrangedSubviews: [badgeLabel, avatarView, authorLabel])
        footer.axis = .horizontal
        footer.alignment = .center
        footer.spacing = 5
        footer.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(footer)

        let aspectConstraint = artworkView.heightAnchor.constraint(equalTo: artworkView.widthAnchor, multiplier: 10.0 / 16.0)
        aspectConstraint.priority = .defaultHigh
        // Two lines' worth, so one-line titles keep the row's footers level.
        let titleHeight = ceil(titleLabel.font.lineHeight * 2)

        NSLayoutConstraint.activate([
            tileView.topAnchor.constraint(equalTo: contentView.topAnchor),
            tileView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            tileView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            tileView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: tileView.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: tileView.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: tileView.trailingAnchor),
            aspectConstraint,

            modeIconView.topAnchor.constraint(equalTo: artworkView.topAnchor, constant: 8),
            modeIconView.trailingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: -8),
            modeIconView.widthAnchor.constraint(equalToConstant: 20),
            modeIconView.heightAnchor.constraint(equalToConstant: 20),

            statsStack.leadingAnchor.constraint(equalTo: artworkView.leadingAnchor, constant: 7),
            statsStack.bottomAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: -6),
            statsStack.trailingAnchor.constraint(lessThanOrEqualTo: artworkView.trailingAnchor, constant: -52),

            titleLabel.topAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: 7),
            titleLabel.leadingAnchor.constraint(equalTo: tileView.leadingAnchor, constant: 8),
            titleLabel.trailingAnchor.constraint(equalTo: tileView.trailingAnchor, constant: -8),
            titleLabel.heightAnchor.constraint(equalToConstant: titleHeight),

            footer.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 6),
            footer.leadingAnchor.constraint(equalTo: tileView.leadingAnchor, constant: 8),
            footer.trailingAnchor.constraint(lessThanOrEqualTo: tileView.trailingAnchor, constant: -8),
            footer.heightAnchor.constraint(equalToConstant: 16),
            footer.bottomAnchor.constraint(equalTo: tileView.bottomAnchor, constant: -9),
        ])
    }

    private static func statView(symbol: String, text: String) -> UIView {
        let icon = UIImageView(image: UIImage(
            systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 10, weight: .semibold)
        ))
        icon.tintColor = .white
        let label = UILabel()
        label.text = text
        label.font = Theme.Font.tabularMeta(size: 11, weight: .medium)
        label.textColor = .white
        let stack = UIStackView(arrangedSubviews: [icon, label])
        stack.spacing = 3
        stack.alignment = .center
        stack.layer.shadowColor = UIColor.black.cgColor
        stack.layer.shadowOpacity = 0.35
        stack.layer.shadowRadius = 2
        stack.layer.shadowOffset = .zero
        return stack
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.contentView.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.975, y: 0.975) : .identity
            }
        }
    }

    func configure(with card: MediaCard, showModeBadge: Bool = false) {
        let accent = Theme.accent(for: card.source)
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            bottomRightText: card.formattedDuration.isEmpty ? nil : card.formattedDuration,
            progress: card.progressFraction,
            progressAccent: accent,
            coverURL: card.coverURL
        )

        modeIconView.isHidden = !showModeBadge
        if showModeBadge {
            ModeIcon.apply(card.source, to: modeIconView)
        }

        titleLabel.text = card.title

        statsStack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if let views = card.extra["viewCount"]?.stringValue {
            statsStack.addArrangedSubview(Self.statView(symbol: "play.rectangle", text: views))
        }
        if let danmaku = card.extra["danmakuCount"]?.stringValue {
            statsStack.addArrangedSubview(Self.statView(symbol: "text.bubble", text: danmaku))
        }

        badgeLabel.isHidden = card.badge.isEmpty
        badgeLabel.text = card.badge
        badgeLabel.textColor = accent
        badgeLabel.backgroundColor = accent.withAlphaComponent(0.1)

        avatarView.isHidden = card.author.isEmpty
        avatarView.configure(name: card.author, mood: card.artworkMood, fontSize: 8, avatarURL: card.authorAvatarURL)
        authorLabel.text = card.author.isEmpty ? card.subtitle : card.author
    }
}

/// A small tinted tag (Bilibili's recommend reason) with its text inset from its fill.
@MainActor
private final class PaddedBadgeLabel: UILabel {
    override init(frame: CGRect) {
        super.init(frame: frame)
        layer.cornerRadius = 3
        clipsToBounds = true
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var intrinsicContentSize: CGSize {
        let size = super.intrinsicContentSize
        return CGSize(width: size.width + 8, height: size.height + 3)
    }

    override func drawText(in rect: CGRect) {
        super.drawText(in: rect.insetBy(dx: 4, dy: 0))
    }
}

// MARK: - 5. LiveRoomCardCell (16:9 Live Room Card)

/// Resolved broadcast status for a live room card, matching Desktop MyLive semantics.
enum LiveBroadcastState: Equatable, Sendable {
    case live
    case replay
    case offline

    var sortRank: Int {
        switch self {
        case .live: return 0
        case .replay: return 1
        case .offline: return 2
        }
    }

    var badgeText: String {
        switch self {
        case .live: return "LIVE"
        case .replay: return "轮播"
        case .offline: return "未开播"
        }
    }
}

extension MediaCard {
    /// Resolves a live room's broadcast state from the Go core payload (`extra["state"]` and
    /// formatted `badge` such as `"[虎牙] 直播中"` / `"[斗鱼] 轮播中"` / `"[B站] 未开播"`),
    /// falling back to `isLive` when no finer state is carried.
    var liveBroadcastState: LiveBroadcastState {
        if let rawState = (extra["liveStatus"]?.stringValue ?? extra["state"]?.stringValue)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased(),
           !rawState.isEmpty {
            switch rawState {
            case "live":
                return .live
            case "replay":
                return .replay
            case "offline", "unknown":
                return .offline
            default:
                break
            }
        }

        let trimmedBadge = badge.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedBadge.isEmpty {
            let lower = trimmedBadge.lowercased()
            if trimmedBadge.contains("轮播") || lower.contains("replay") {
                return .replay
            }
            if trimmedBadge.contains("未开播") || trimmedBadge.contains("离线") || trimmedBadge.contains("下播") || lower.contains("offline") {
                return .offline
            }
            if trimmedBadge.contains("直播中") || trimmedBadge.contains("开播中") || trimmedBadge == "直播" || lower == "live" || lower.hasSuffix(" live") {
                return .live
            }
        }

        return isLive ? .live : .offline
    }

    /// Platform label for a live room card's top-right tag when `categoryTag` is empty.
    var livePlatformTag: String? {
        let category = categoryTag.trimmingCharacters(in: .whitespacesAndNewlines)
        if !category.isEmpty { return category }

        if let platform = extra["platform"]?.stringValue?
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased(),
           !platform.isEmpty {
            switch platform {
            case "huya": return "虎牙"
            case "douyu": return "斗鱼"
            case "bilibili", "bili": return "B站"
            case "douyin": return "抖音"
            case "twitch": return "Twitch"
            default: return platform
            }
        }

        let trimmedBadge = badge.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedBadge.hasPrefix("["),
           let closing = trimmedBadge.firstIndex(of: "]"),
           closing > trimmedBadge.index(after: trimmedBadge.startIndex) {
            let inside = String(trimmedBadge[trimmedBadge.index(after: trimmedBadge.startIndex)..<closing])
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if !inside.isEmpty { return inside }
        }
        return nil
    }
}

@MainActor
final class LiveRoomCardCell: UICollectionViewCell {
    static let reuseId = "LiveRoomCardCell"

    /// The same white tile as `LandscapeVideoCardCell`, so a live grid reads like a video grid.
    private let tileView = UIView()
    private let artworkView = MediaArtworkView()
    private let livePill = MediaOverlayPill()
    private let viewerPill = MediaOverlayPill()
    private let titleLabel = UILabel()
    private let avatarView = AvatarBadgeView()
    private let streamerLabel = UILabel()
    private let qualityLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        tileView.backgroundColor = Theme.surface
        tileView.applyContinuousCorners(10)
        tileView.clipsToBounds = true
        tileView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(tileView)

        artworkView.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(artworkView)

        livePill.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(livePill)

        viewerPill.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(viewerPill)

        titleLabel.font = .systemFont(ofSize: 13.5, weight: .regular)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(titleLabel)

        avatarView.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(avatarView)

        streamerLabel.font = .systemFont(ofSize: 11.5, weight: .regular)
        streamerLabel.textColor = Theme.textSecondary
        streamerLabel.lineBreakMode = .byTruncatingTail
        streamerLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        streamerLabel.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(streamerLabel)

        qualityLabel.font = Theme.Font.tabularMeta(size: 11, weight: .regular)
        qualityLabel.textColor = Theme.textTertiary
        qualityLabel.setContentHuggingPriority(.required, for: .horizontal)
        qualityLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        qualityLabel.translatesAutoresizingMaskIntoConstraints = false
        tileView.addSubview(qualityLabel)

        let aspectConstraint = artworkView.heightAnchor.constraint(equalTo: artworkView.widthAnchor, multiplier: 10.0 / 16.0)
        aspectConstraint.priority = .defaultHigh

        NSLayoutConstraint.activate([
            tileView.topAnchor.constraint(equalTo: contentView.topAnchor),
            tileView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            tileView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            tileView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: tileView.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: tileView.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: tileView.trailingAnchor),
            aspectConstraint,

            livePill.topAnchor.constraint(equalTo: artworkView.topAnchor, constant: 8),
            livePill.leadingAnchor.constraint(equalTo: artworkView.leadingAnchor, constant: 8),

            viewerPill.trailingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: -8),
            viewerPill.bottomAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: -8),

            titleLabel.topAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: 7),
            titleLabel.leadingAnchor.constraint(equalTo: tileView.leadingAnchor, constant: 8),
            titleLabel.trailingAnchor.constraint(equalTo: tileView.trailingAnchor, constant: -8),

            avatarView.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 6),
            avatarView.leadingAnchor.constraint(equalTo: tileView.leadingAnchor, constant: 8),
            avatarView.widthAnchor.constraint(equalToConstant: 16),
            avatarView.heightAnchor.constraint(equalToConstant: 16),
            avatarView.bottomAnchor.constraint(equalTo: tileView.bottomAnchor, constant: -9),

            streamerLabel.leadingAnchor.constraint(equalTo: avatarView.trailingAnchor, constant: 5),
            streamerLabel.centerYAnchor.constraint(equalTo: avatarView.centerYAnchor),
            streamerLabel.trailingAnchor.constraint(lessThanOrEqualTo: qualityLabel.leadingAnchor, constant: -6),

            qualityLabel.centerYAnchor.constraint(equalTo: avatarView.centerYAnchor),
            qualityLabel.trailingAnchor.constraint(equalTo: tileView.trailingAnchor, constant: -8),
        ])
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.contentView.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.975, y: 0.975) : .identity
            }
        }
    }

    func configure(with card: MediaCard) {
        let broadcastState = card.liveBroadcastState
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            topRightText: card.livePlatformTag,
            coverURL: card.coverURL
        )

        switch broadcastState {
        case .live:
            livePill.configure(
                text: broadcastState.badgeText,
                fill: Theme.danger,
                ink: .white,
                dotColor: .white
            )
            artworkView.alpha = 1.0
            titleLabel.textColor = Theme.textPrimary
            streamerLabel.textColor = Theme.textSecondary
        case .replay:
            livePill.configure(
                text: broadcastState.badgeText,
                fill: UIColor(white: 0.16, alpha: 0.78),
                ink: UIColor(white: 1.0, alpha: 0.90),
                dotColor: Theme.warning
            )
            artworkView.alpha = 1.0
            titleLabel.textColor = Theme.textPrimary
            streamerLabel.textColor = Theme.textSecondary
        case .offline:
            livePill.configure(
                text: broadcastState.badgeText,
                fill: UIColor(white: 0.08, alpha: 0.72),
                ink: UIColor(white: 1.0, alpha: 0.74),
                dotColor: nil
            )
            artworkView.alpha = 0.65
            titleLabel.textColor = Theme.textSecondary
            streamerLabel.textColor = Theme.textTertiary
        }

        if broadcastState == .offline || card.viewerCountText.isEmpty {
            viewerPill.isHidden = true
        } else {
            viewerPill.isHidden = false
            viewerPill.configure(
                text: card.viewerCountText,
                symbolName: "person.2.fill",
                symbolTint: UIColor(white: 1.0, alpha: 0.85)
            )
        }
        titleLabel.text = card.title
        avatarView.configure(name: card.author, mood: card.artworkMood, fontSize: 9, avatarURL: card.authorAvatarURL)
        streamerLabel.text = card.author
        qualityLabel.text = card.publishedText.isEmpty ? card.subtitle : card.publishedText
    }
}

// MARK: - 6. BookListRowCell (Editorial Fanqie Novel Row)

@MainActor
final class BookListRowCell: UICollectionViewCell {
    static let reuseId = "BookListRowCell"

    private let cardContainer = UIView()
    private let artworkView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let authorLabel = UILabel()
    private let scoreBadge = PillBadgeView()
    private let categoryBadge = PillBadgeView()
    private let subtitleLabel = UILabel()
    private let progressTrack = UIView()
    private let progressFill = UIView()
    private var progressFillWidth: NSLayoutConstraint?
    private let progressLabel = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        cardContainer.backgroundColor = Theme.surface
        cardContainer.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(cardContainer)

        artworkView.applyContinuousCorners(8)
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(artworkView)

        titleLabel.font = .systemFont(ofSize: 15.5, weight: .semibold)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(titleLabel)

        authorLabel.font = Theme.Font.meta()
        authorLabel.textColor = Theme.textSecondary
        authorLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        let metaRow = UIStackView(arrangedSubviews: [authorLabel, scoreBadge, categoryBadge, UIView()])
        metaRow.axis = .horizontal
        metaRow.alignment = .center
        metaRow.spacing = 6
        metaRow.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(metaRow)

        subtitleLabel.font = Theme.Font.caption()
        subtitleLabel.textColor = Theme.textSecondary
        subtitleLabel.numberOfLines = 2
        subtitleLabel.lineBreakMode = .byTruncatingTail
        subtitleLabel.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(subtitleLabel)

        progressTrack.backgroundColor = Theme.well
        progressTrack.applyContinuousCorners(1.5)
        progressTrack.clipsToBounds = true
        progressTrack.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(progressTrack)

        progressFill.backgroundColor = Theme.accent(for: .fanqie)
        progressFill.translatesAutoresizingMaskIntoConstraints = false
        progressTrack.addSubview(progressFill)

        let initialWidth = progressFill.widthAnchor.constraint(equalTo: progressTrack.widthAnchor, multiplier: 0.01)
        progressFillWidth = initialWidth

        progressLabel.font = Theme.Font.tabularMeta(size: 11, weight: .medium)
        progressLabel.textColor = Theme.textTertiary
        progressLabel.setContentHuggingPriority(.required, for: .horizontal)
        progressLabel.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(progressLabel)

        NSLayoutConstraint.activate([
            cardContainer.topAnchor.constraint(equalTo: contentView.topAnchor),
            cardContainer.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            cardContainer.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            cardContainer.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: cardContainer.topAnchor, constant: 12),
            artworkView.leadingAnchor.constraint(equalTo: cardContainer.leadingAnchor, constant: 12),
            artworkView.bottomAnchor.constraint(equalTo: cardContainer.bottomAnchor, constant: -12),
            artworkView.widthAnchor.constraint(equalToConstant: 72),
            artworkView.heightAnchor.constraint(equalToConstant: 96),

            titleLabel.topAnchor.constraint(equalTo: artworkView.topAnchor, constant: 1),
            titleLabel.leadingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: 12),
            titleLabel.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -12),

            metaRow.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 5),
            metaRow.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            metaRow.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -12),

            subtitleLabel.topAnchor.constraint(equalTo: metaRow.bottomAnchor, constant: 5),
            subtitleLabel.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            subtitleLabel.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -12),

            progressTrack.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            progressTrack.centerYAnchor.constraint(equalTo: progressLabel.centerYAnchor),
            progressTrack.trailingAnchor.constraint(equalTo: progressLabel.leadingAnchor, constant: -8),
            progressTrack.heightAnchor.constraint(equalToConstant: 3),

            progressFill.leadingAnchor.constraint(equalTo: progressTrack.leadingAnchor),
            progressFill.topAnchor.constraint(equalTo: progressTrack.topAnchor),
            progressFill.bottomAnchor.constraint(equalTo: progressTrack.bottomAnchor),
            initialWidth,

            progressLabel.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -12),
            progressLabel.bottomAnchor.constraint(equalTo: artworkView.bottomAnchor, constant: -1),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
        }
        cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.cardContainer.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.985, y: 0.985) : .identity
            }
        }
    }

    func configure(with card: MediaCard) {
        let accent = Theme.accent(for: card.source)
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            bookStyle: true,
            showBottomScrim: false,
            coverURL: card.coverURL
        )
        titleLabel.text = card.title
        authorLabel.text = card.author
        subtitleLabel.text = card.subtitle

        if card.score.isEmpty {
            scoreBadge.isHidden = true
        } else {
            scoreBadge.isHidden = false
            scoreBadge.configure(
                text: "\(card.score) 分",
                fill: accent.withAlphaComponent(0.14),
                ink: accent
            )
        }

        if card.categoryTag.isEmpty {
            categoryBadge.isHidden = true
        } else {
            categoryBadge.isHidden = false
            categoryBadge.configure(
                text: card.categoryTag,
                fill: Theme.surfaceElevated,
                ink: Theme.textSecondary
            )
        }

        let frac = card.progressFraction
        if frac > 0.01 {
            progressTrack.isHidden = false
            progressFill.backgroundColor = accent
            progressFillWidth?.isActive = false
            progressFillWidth = progressFill.widthAnchor.constraint(
                equalTo: progressTrack.widthAnchor,
                multiplier: min(max(frac, 0.05), 1.0)
            )
            progressFillWidth?.isActive = true
            progressLabel.text = "第 \(card.episode) 章 · \(Int(frac * 100))%"
        } else {
            progressTrack.isHidden = true
            progressLabel.text = card.viewerCountText.isEmpty ? "免费直读" : card.viewerCountText
        }
    }
}

// MARK: - 7. AudioRowCell (Editorial Ximalaya Audiobook / Podcast Row)

@MainActor
final class AudioRowCell: UICollectionViewCell {
    static let reuseId = "AudioRowCell"

    var onPlayTap: (() -> Void)?

    private let cardContainer = UIView()
    private let artworkView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let anchorLabel = UILabel()
    private let metaLabel = UILabel()
    private let playButton = UIButton(type: .system)
    private let playCircle = UIView()
    private let playIcon = UIImageView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        cardContainer.backgroundColor = Theme.surface
        cardContainer.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(cardContainer)

        artworkView.applyContinuousCorners(12)
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(artworkView)

        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail

        anchorLabel.font = Theme.Font.caption()
        anchorLabel.textColor = Theme.textSecondary
        anchorLabel.numberOfLines = 1
        anchorLabel.lineBreakMode = .byTruncatingTail

        metaLabel.font = Theme.Font.tabularMeta(size: 11.5, weight: .regular)
        metaLabel.textColor = Theme.textTertiary
        metaLabel.numberOfLines = 1

        let textStack = UIStackView(arrangedSubviews: [titleLabel, anchorLabel, metaLabel])
        textStack.axis = .vertical
        textStack.spacing = 3
        textStack.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(textStack)

        playCircle.layer.cornerRadius = 18
        playCircle.isUserInteractionEnabled = false
        playCircle.translatesAutoresizingMaskIntoConstraints = false

        playIcon.contentMode = .scaleAspectFit
        playIcon.translatesAutoresizingMaskIntoConstraints = false
        playCircle.addSubview(playIcon)

        playButton.addSubview(playCircle)
        playButton.translatesAutoresizingMaskIntoConstraints = false
        playButton.accessibilityLabel = "播放节目"
        playButton.addTarget(self, action: #selector(didTapPlay), for: .touchUpInside)
        cardContainer.addSubview(playButton)

        NSLayoutConstraint.activate([
            cardContainer.topAnchor.constraint(equalTo: contentView.topAnchor),
            cardContainer.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            cardContainer.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            cardContainer.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: cardContainer.topAnchor, constant: 12),
            artworkView.leadingAnchor.constraint(equalTo: cardContainer.leadingAnchor, constant: 12),
            artworkView.bottomAnchor.constraint(equalTo: cardContainer.bottomAnchor, constant: -12),
            artworkView.widthAnchor.constraint(equalToConstant: 64),
            artworkView.heightAnchor.constraint(equalToConstant: 64),

            textStack.leadingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: 12),
            textStack.centerYAnchor.constraint(equalTo: artworkView.centerYAnchor),
            textStack.trailingAnchor.constraint(lessThanOrEqualTo: playButton.leadingAnchor, constant: -8),

            playButton.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -8),
            playButton.centerYAnchor.constraint(equalTo: cardContainer.centerYAnchor),
            playButton.widthAnchor.constraint(equalToConstant: 44),
            playButton.heightAnchor.constraint(equalToConstant: 44),

            playCircle.centerXAnchor.constraint(equalTo: playButton.centerXAnchor),
            playCircle.centerYAnchor.constraint(equalTo: playButton.centerYAnchor),
            playCircle.widthAnchor.constraint(equalToConstant: 36),
            playCircle.heightAnchor.constraint(equalToConstant: 36),

            playIcon.centerXAnchor.constraint(equalTo: playCircle.centerXAnchor),
            playIcon.centerYAnchor.constraint(equalTo: playCircle.centerYAnchor),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
        }
        cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.cardContainer.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.985, y: 0.985) : .identity
            }
        }
    }

    func configure(with card: MediaCard, isPlaying: Bool = false, onPlayTap: (() -> Void)? = nil) {
        self.onPlayTap = onPlayTap
        let accent = Theme.accent(for: card.source)

        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            progress: card.progressFraction,
            progressAccent: accent,
            bookStyle: true,
            showBottomScrim: false,
            coverURL: card.coverURL
        )

        titleLabel.text = card.title
        anchorLabel.text = [card.author, card.categoryTag].filter { !$0.isEmpty }.joined(separator: " · ")

        let episodesPart = card.totalEpisodes > 0 ? "共 \(card.totalEpisodes) 期" : ""
        metaLabel.text = [episodesPart, card.viewerCountText].filter { !$0.isEmpty }.joined(separator: " · ")

        let symbolName = isPlaying ? "pause.fill" : "play.fill"
        let cfg = UIImage.SymbolConfiguration(pointSize: 13, weight: .bold)
        playIcon.image = UIImage(systemName: symbolName, withConfiguration: cfg)

        if isPlaying {
            playCircle.backgroundColor = accent
            playIcon.tintColor = Theme.accentOnFillInk(for: card.source)
            playButton.accessibilityLabel = "暂停播放 \(card.title)"
        } else {
            playCircle.backgroundColor = accent.withAlphaComponent(0.14)
            playIcon.tintColor = accent
            playButton.accessibilityLabel = "播放 \(card.title)"
        }
    }

    @objc private func didTapPlay() {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        onPlayTap?()
    }
}

// MARK: - 8. HongguoCompactRowCell (Compact Horizontal Row for Hongguo List Toggle)

@MainActor
final class HongguoCompactRowCell: UICollectionViewCell {
    static let reuseId = "HongguoCompactRowCell"

    private let cardContainer = UIView()
    private let artworkView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let categoryPill = MediaOverlayPill()
    private let scoreLabel = UILabel()
    private let episodeLabel = UILabel()
    private let subtitleLabel = UILabel()
    private let chevronView = UIImageView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        cardContainer.backgroundColor = Theme.surface
        cardContainer.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(cardContainer)

        artworkView.applyContinuousCorners(8)
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(artworkView)

        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(titleLabel)

        scoreLabel.font = Theme.Font.tabularMeta(size: 12, weight: .semibold)
        scoreLabel.textColor = Theme.accent(for: .hongguo)

        episodeLabel.font = Theme.Font.tabularMeta(size: 12, weight: .regular)
        episodeLabel.textColor = Theme.textSecondary

        let tagsRow = UIStackView(arrangedSubviews: [categoryPill, scoreLabel, episodeLabel, UIView()])
        tagsRow.axis = .horizontal
        tagsRow.alignment = .center
        tagsRow.spacing = 8
        tagsRow.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(tagsRow)

        subtitleLabel.font = Theme.Font.meta()
        subtitleLabel.textColor = Theme.textSecondary
        subtitleLabel.numberOfLines = 1
        subtitleLabel.lineBreakMode = .byTruncatingTail
        subtitleLabel.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(subtitleLabel)

        let cfg = UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold)
        chevronView.image = UIImage(systemName: "chevron.right", withConfiguration: cfg)
        chevronView.tintColor = Theme.textTertiary
        chevronView.translatesAutoresizingMaskIntoConstraints = false
        cardContainer.addSubview(chevronView)

        NSLayoutConstraint.activate([
            cardContainer.topAnchor.constraint(equalTo: contentView.topAnchor),
            cardContainer.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            cardContainer.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            cardContainer.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: cardContainer.topAnchor, constant: 10),
            artworkView.leadingAnchor.constraint(equalTo: cardContainer.leadingAnchor, constant: 10),
            artworkView.bottomAnchor.constraint(equalTo: cardContainer.bottomAnchor, constant: -10),
            artworkView.widthAnchor.constraint(equalToConstant: 56),
            artworkView.heightAnchor.constraint(equalToConstant: 74),

            titleLabel.topAnchor.constraint(equalTo: artworkView.topAnchor, constant: 3),
            titleLabel.leadingAnchor.constraint(equalTo: artworkView.trailingAnchor, constant: 12),
            titleLabel.trailingAnchor.constraint(lessThanOrEqualTo: chevronView.leadingAnchor, constant: -8),

            tagsRow.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 6),
            tagsRow.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            tagsRow.trailingAnchor.constraint(lessThanOrEqualTo: chevronView.leadingAnchor, constant: -8),

            subtitleLabel.topAnchor.constraint(equalTo: tagsRow.bottomAnchor, constant: 6),
            subtitleLabel.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            subtitleLabel.trailingAnchor.constraint(lessThanOrEqualTo: chevronView.leadingAnchor, constant: -8),

            chevronView.trailingAnchor.constraint(equalTo: cardContainer.trailingAnchor, constant: -14),
            chevronView.centerYAnchor.constraint(equalTo: cardContainer.centerYAnchor),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
        }
        cardContainer.applyCardChrome(cornerRadius: Theme.Radius.card)
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.cardContainer.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.985, y: 0.985) : .identity
            }
        }
    }

    func configure(with card: MediaCard) {
        let accent = Theme.accent(for: card.source)
        artworkView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            progress: card.progressFraction,
            progressAccent: accent,
            bookStyle: true,
            showBottomScrim: false,
            coverURL: card.coverURL
        )
        titleLabel.text = card.title

        let watchStatus = (card.extra["watchStatus"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !watchStatus.isEmpty {
            let statusDot: UIColor
            switch watchStatus {
            case "已看完": statusDot = Theme.positive
            case "继续观看": statusDot = HongguoDotPalette.liveActionCoral
            case "已追剧": statusDot = Theme.warning
            default: statusDot = Theme.textTertiary
            }
            categoryPill.configure(
                text: watchStatus,
                fill: Theme.surfaceElevated,
                ink: Theme.textPrimary,
                dotColor: statusDot
            )
        } else {
            let dotColor = card.categoryTag == "漫剧" ? HongguoDotPalette.comicIndigo : HongguoDotPalette.liveActionCoral
            categoryPill.configure(
                text: card.categoryTag.isEmpty ? "短剧" : card.categoryTag,
                fill: Theme.surfaceElevated,
                ink: Theme.textPrimary,
                dotColor: dotColor
            )
        }

        scoreLabel.text = card.score.isEmpty ? "" : "\(card.score) 分"
        scoreLabel.isHidden = card.score.isEmpty
        episodeLabel.text = card.badge.isEmpty ? "全\(card.totalEpisodes)集" : card.badge
        subtitleLabel.text = card.subtitle.isEmpty ? (watchStatus.isEmpty ? card.likeCountText : watchStatus) : card.subtitle
    }
}

// MARK: - 9. CinematicHeroCell (Full-Bleed Apple TV / Netflix Hero Carousel Item)

@MainActor
private final class HeroPlayButton: UIControl {
    private let blurView = UIVisualEffectView(effect: UIBlurEffect(style: .systemUltraThinMaterialDark))
    private let iconView = UIImageView()
    private var iconCenterXConstraint: NSLayoutConstraint!

    override init(frame: CGRect) {
        super.init(frame: frame)
        isAccessibilityElement = true
        accessibilityTraits = .button

        layer.cornerRadius = 22
        layer.cornerCurve = .continuous
        layer.borderWidth = 0.5
        clipsToBounds = true

        blurView.isUserInteractionEnabled = false
        blurView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(blurView)

        iconView.contentMode = .scaleAspectFit
        iconView.isUserInteractionEnabled = false
        iconView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(iconView)

        iconCenterXConstraint = iconView.centerXAnchor.constraint(equalTo: centerXAnchor, constant: 1.5)

        NSLayoutConstraint.activate([
            blurView.topAnchor.constraint(equalTo: topAnchor),
            blurView.leadingAnchor.constraint(equalTo: leadingAnchor),
            blurView.trailingAnchor.constraint(equalTo: trailingAnchor),
            blurView.bottomAnchor.constraint(equalTo: bottomAnchor),

            iconCenterXConstraint,
            iconView.centerYAnchor.constraint(equalTo: centerYAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.12) {
                self.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.92, y: 0.92) : .identity
                self.alpha = self.isHighlighted ? 0.78 : 1.0
            }
        }
    }

    func configure(symbolName: String, accessibilityLabel: String) {
        let cfg = UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)
        iconView.image = UIImage(systemName: symbolName, withConfiguration: cfg)
        iconCenterXConstraint.constant = (symbolName == "play.fill") ? 1.5 : 0
        self.accessibilityLabel = accessibilityLabel
    }

    func applyAppearance(isDark: Bool, traits: UITraitCollection) {
        blurView.effect = UIBlurEffect(style: .systemUltraThinMaterialDark)
        backgroundColor = UIColor(white: 1.0, alpha: isDark ? 0.08 : 0.12)
        layer.borderColor = UIColor(white: 1.0, alpha: 0.28).cgColor
        iconView.tintColor = .white
    }
}

@MainActor
final class CinematicHeroCell: UICollectionViewCell {
    static let reuseId = "CinematicHeroCell"

    var onPlay: (() -> Void)?
    var onCollect: (() -> Void)?

    // Full-bleed ambient color bleed behind Dynamic Island & floating Apple TV header
    private let ambientBackdropView = MediaArtworkView()
    private let ambientBlurView = UIVisualEffectView(effect: UIBlurEffect(style: .systemUltraThinMaterialDark))
    private let ambientTintView = UIView()

    // Crisp edge-to-edge hero artwork; portrait posters shift slightly below the Dynamic Island with a
    // top atmospheric scrim so actors' faces sit centered without fragile CALayer masks.
    private let artworkContainer = UIView()
    private let artworkView = MediaArtworkView()
    private let topBlendScrimView = GradientView()
    private var artworkTopConstraint: NSLayoutConstraint!
    private var usesPortraitFocalOffset = false

    private let darkVignetteView = GradientView()
    private let canvasMeltView = GradientView()

    private let textBlockStack = UIStackView()
    private let eyebrowStack = UIStackView()
    private let eyebrowDot = UIView()
    private let eyebrowLabel = UILabel()
    private let titleLabel = UILabel()

    private let playButton = HeroPlayButton()

    private let dotsStack = UIStackView()
    private var dotViews: [UIView] = []
    private var dotWidthConstraints: [NSLayoutConstraint] = []

    private var currentCard: MediaCard?
    private var currentSource: ModeID = .hongguo
    private var currentCollected: Bool = false
    private var currentPageIndex: Int = 0
    private var currentPageCount: Int = 0

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func prepareForReuse() {
        super.prepareForReuse()
        onPlay = nil
        onCollect = nil
        currentCard = nil
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear
        contentView.clipsToBounds = true

        ambientBackdropView.applyContinuousCorners(0)
        ambientBackdropView.clipsToBounds = true
        ambientBackdropView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(ambientBackdropView)

        ambientBlurView.isUserInteractionEnabled = false
        ambientBlurView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(ambientBlurView)

        ambientTintView.backgroundColor = UIColor.black.withAlphaComponent(0.24)
        ambientTintView.isUserInteractionEnabled = false
        ambientTintView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(ambientTintView)

        artworkContainer.clipsToBounds = true
        artworkContainer.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(artworkContainer)

        artworkView.applyContinuousCorners(0)
        artworkView.clipsToBounds = true
        artworkView.translatesAutoresizingMaskIntoConstraints = false
        artworkContainer.addSubview(artworkView)

        topBlendScrimView.gradientLayer.colors = [
            UIColor.black.withAlphaComponent(0.72).cgColor,
            UIColor.black.withAlphaComponent(0.46).cgColor,
            UIColor.black.withAlphaComponent(0.14).cgColor,
            UIColor.black.withAlphaComponent(0.0).cgColor,
        ]
        topBlendScrimView.gradientLayer.locations = [0.0, 0.34, 0.68, 1.0]
        topBlendScrimView.isUserInteractionEnabled = false
        topBlendScrimView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(topBlendScrimView)

        darkVignetteView.gradientLayer.colors = [
            UIColor.black.withAlphaComponent(0.0).cgColor,
            UIColor.black.withAlphaComponent(0.0).cgColor,
            UIColor.black.withAlphaComponent(0.32).cgColor,
            UIColor.black.withAlphaComponent(0.74).cgColor,
        ]
        darkVignetteView.gradientLayer.locations = [0.0, 0.48, 0.75, 1.0]
        darkVignetteView.isUserInteractionEnabled = false
        darkVignetteView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(darkVignetteView)

        canvasMeltView.isUserInteractionEnabled = false
        canvasMeltView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(canvasMeltView)

        eyebrowDot.layer.cornerRadius = 2.5
        eyebrowDot.isHidden = true
        eyebrowDot.translatesAutoresizingMaskIntoConstraints = false

        eyebrowLabel.font = .systemFont(ofSize: 11.5, weight: .medium)
        eyebrowLabel.textColor = UIColor(white: 1.0, alpha: 0.80)
        eyebrowLabel.numberOfLines = 1
        eyebrowLabel.lineBreakMode = .byTruncatingTail
        eyebrowLabel.layer.shadowColor = UIColor.black.cgColor
        eyebrowLabel.layer.shadowOpacity = 0.36
        eyebrowLabel.layer.shadowRadius = 3
        eyebrowLabel.layer.shadowOffset = CGSize(width: 0, height: 1)
        eyebrowLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        eyebrowStack.axis = .horizontal
        eyebrowStack.alignment = .center
        eyebrowStack.spacing = 5
        eyebrowStack.addArrangedSubview(eyebrowDot)
        eyebrowStack.addArrangedSubview(eyebrowLabel)

        titleLabel.font = .systemFont(ofSize: 22, weight: .bold)
        titleLabel.textColor = .white
        titleLabel.textAlignment = .left
        titleLabel.numberOfLines = 2
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.layer.shadowColor = UIColor.black.cgColor
        titleLabel.layer.shadowOpacity = 0.40
        titleLabel.layer.shadowRadius = 4
        titleLabel.layer.shadowOffset = CGSize(width: 0, height: 1)
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        dotsStack.axis = .horizontal
        dotsStack.alignment = .center
        dotsStack.spacing = 5
        dotsStack.isUserInteractionEnabled = false

        textBlockStack.axis = .vertical
        textBlockStack.alignment = .leading
        textBlockStack.distribution = .fill
        textBlockStack.spacing = 4
        textBlockStack.isUserInteractionEnabled = false
        textBlockStack.addArrangedSubview(eyebrowStack)
        textBlockStack.addArrangedSubview(titleLabel)
        textBlockStack.addArrangedSubview(dotsStack)
        textBlockStack.setCustomSpacing(4, after: eyebrowStack)
        textBlockStack.setCustomSpacing(7, after: titleLabel)
        textBlockStack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(textBlockStack)

        playButton.translatesAutoresizingMaskIntoConstraints = false
        playButton.addTarget(self, action: #selector(didTapPlay), for: .touchUpInside)
        contentView.addSubview(playButton)

        artworkTopConstraint = artworkContainer.topAnchor.constraint(equalTo: contentView.topAnchor)

        NSLayoutConstraint.activate([
            ambientBackdropView.topAnchor.constraint(equalTo: contentView.topAnchor),
            ambientBackdropView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            ambientBackdropView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            ambientBackdropView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            ambientBlurView.topAnchor.constraint(equalTo: contentView.topAnchor),
            ambientBlurView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            ambientBlurView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            ambientBlurView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            ambientTintView.topAnchor.constraint(equalTo: contentView.topAnchor),
            ambientTintView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            ambientTintView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            ambientTintView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkTopConstraint,
            artworkContainer.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            artworkContainer.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            artworkContainer.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            artworkView.topAnchor.constraint(equalTo: artworkContainer.topAnchor),
            artworkView.leadingAnchor.constraint(equalTo: artworkContainer.leadingAnchor),
            artworkView.trailingAnchor.constraint(equalTo: artworkContainer.trailingAnchor),
            artworkView.bottomAnchor.constraint(equalTo: artworkContainer.bottomAnchor),

            topBlendScrimView.topAnchor.constraint(equalTo: contentView.topAnchor),
            topBlendScrimView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            topBlendScrimView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            topBlendScrimView.heightAnchor.constraint(equalToConstant: 168),

            darkVignetteView.topAnchor.constraint(equalTo: contentView.topAnchor),
            darkVignetteView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            darkVignetteView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            darkVignetteView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            canvasMeltView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            canvasMeltView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            canvasMeltView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),
            canvasMeltView.heightAnchor.constraint(equalToConstant: 112),

            eyebrowDot.widthAnchor.constraint(equalToConstant: 5),
            eyebrowDot.heightAnchor.constraint(equalToConstant: 5),

            dotsStack.heightAnchor.constraint(equalToConstant: 3.5),

            textBlockStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 20),
            textBlockStack.trailingAnchor.constraint(lessThanOrEqualTo: playButton.leadingAnchor, constant: -16),
            textBlockStack.widthAnchor.constraint(lessThanOrEqualToConstant: 480),
            textBlockStack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -22),

            playButton.widthAnchor.constraint(equalToConstant: 44),
            playButton.heightAnchor.constraint(equalToConstant: 44),
            playButton.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -20),
            playButton.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -24),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.updateTraitDependentColors()
        }
        updateTraitDependentColors()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.artworkView.alpha = self.isHighlighted ? 0.94 : 1.0
            }
        }
    }

    func configure(
        with card: MediaCard,
        isCollected: Bool,
        pageIndex: Int,
        pageCount: Int,
        onPlay: (() -> Void)?,
        onCollect: (() -> Void)?
    ) {
        self.onPlay = onPlay
        self.onCollect = onCollect
        self.currentCard = card
        self.currentSource = card.source
        self.currentCollected = isCollected
        self.currentPageIndex = pageIndex
        self.currentPageCount = pageCount

        usesPortraitFocalOffset = card.aspect != .landscape
        artworkTopConstraint.constant = usesPortraitFocalOffset ? 52 : 0
        ambientBackdropView.isHidden = !usesPortraitFocalOffset
        ambientBlurView.isHidden = !usesPortraitFocalOffset
        ambientTintView.isHidden = !usesPortraitFocalOffset
        topBlendScrimView.isHidden = !usesPortraitFocalOffset
        setNeedsLayout()

        if usesPortraitFocalOffset {
            ambientBackdropView.configure(
                mood: card.artworkMood,
                monogram: "",
                showBottomScrim: false,
                coverURL: card.coverURL
            )
        }
        artworkView.configure(
            mood: card.artworkMood,
            monogram: "",
            showBottomScrim: false,
            coverURL: card.coverURL
        )

        titleLabel.text = card.title

        configurePlayButton(for: card)
        updateCollected(isCollected, source: card.source)
        configurePageDots(index: pageIndex, count: pageCount)
        updateTraitDependentColors()
    }

    func updateCollected(_ collected: Bool, source: ModeID) {
        currentCollected = collected
        currentSource = source
    }

    private func configurePlayButton(for card: MediaCard) {
        let symbolName: String
        let actionLabel: String

        switch card.source.content {
        case .reader:
            symbolName = "book.fill"
            actionLabel = card.episode > 1 ? "续读 第 \(card.episode) 章" : "开始阅读"
        case .comic:
            symbolName = "book.fill"
            actionLabel = card.episode > 1 ? "继续阅读 第 \(card.episode) 话" : "开始阅读"
        case .audio:
            symbolName = "headphones"
            actionLabel = card.isLive ? "立即收听" : (card.episode > 1 ? "续听 第 \(card.episode) 期" : "立即收听")
        case _ where card.isLive || card.source == .live:
            symbolName = "play.fill"
            actionLabel = card.liveBroadcastState == .offline ? "查看直播间" : "进入直播"
        default:
            symbolName = "play.fill"
            actionLabel = card.progressSec > 0 ? "继续播放" : "立即播放"
        }

        playButton.configure(symbolName: symbolName, accessibilityLabel: "\(actionLabel) \(card.title)")
    }

    private func configureEyebrow(for card: MediaCard) {
        let baseColor = UIColor(white: 1.0, alpha: 0.84)
        let sepColor = UIColor(white: 1.0, alpha: 0.56)
        let starColor = HongguoDotPalette.scoreGold.withAlphaComponent(0.95)

        if card.isLive || card.source == .live {
            let state = card.liveBroadcastState
            eyebrowStack.isHidden = false
            switch state {
            case .live:
                eyebrowDot.isHidden = false
                eyebrowDot.backgroundColor = Theme.positive
            case .replay:
                eyebrowDot.isHidden = false
                eyebrowDot.backgroundColor = Theme.warning
            case .offline:
                eyebrowDot.isHidden = true
            }
            let platformOrCategory = card.livePlatformTag ?? ""
            let viewers = state == .offline ? "" : card.viewerCountText
            let parts = [state.badgeText, platformOrCategory, viewers].filter { !$0.isEmpty }
            eyebrowLabel.attributedText = NSAttributedString(
                string: parts.joined(separator: " · "),
                attributes: [
                    .font: UIFont.monospacedDigitSystemFont(ofSize: 11.5, weight: .medium),
                    .foregroundColor: baseColor,
                ]
            )
            return
        }

        eyebrowDot.isHidden = true
        var prefixParts: [String] = []
        switch card.source {
        case _ where card.source.group == .videoCommunity:
            if !card.badge.isEmpty { prefixParts.append(card.badge) }
            if !card.author.isEmpty { prefixParts.append(card.author) }
            else { prefixParts.append(card.source.label) }
        case _ where card.source.group == .vodDrama || [.drama, .reader, .comic, .audio].contains(card.source.content):
            if !card.categoryTag.isEmpty {
                prefixParts.append(card.categoryTag)
            } else if !card.badge.isEmpty {
                prefixParts.append(card.badge)
            } else {
                prefixParts.append(card.source.label)
            }
            if card.score.isEmpty, !card.badge.isEmpty, prefixParts.first != card.badge {
                prefixParts.append(card.badge)
            } else if card.totalEpisodes > 1 && card.source == .hongguo {
                prefixParts.append("全 \(card.totalEpisodes) 集")
            }
        default:
            if !card.categoryTag.isEmpty { prefixParts.append(card.categoryTag) }
            if !card.badge.isEmpty { prefixParts.append(card.badge) }
            if prefixParts.isEmpty { prefixParts.append(card.source.label) }
        }

        let baseText = prefixParts.joined(separator: " · ")
        let attributed = NSMutableAttributedString(
            string: baseText,
            attributes: [
                .font: UIFont.systemFont(ofSize: 11.5, weight: .medium),
                .foregroundColor: baseColor,
            ]
        )

        if !card.score.isEmpty {
            let separator = baseText.isEmpty ? "" : " · "
            attributed.append(NSAttributedString(
                string: separator,
                attributes: [
                    .font: UIFont.systemFont(ofSize: 11.5, weight: .medium),
                    .foregroundColor: sepColor,
                ]
            ))
            attributed.append(NSAttributedString(
                string: "★ ",
                attributes: [
                    .font: UIFont.systemFont(ofSize: 10.5, weight: .semibold),
                    .foregroundColor: starColor,
                ]
            ))
            attributed.append(NSAttributedString(
                string: card.score,
                attributes: [
                    .font: UIFont.monospacedDigitSystemFont(ofSize: 11.5, weight: .medium),
                    .foregroundColor: baseColor,
                ]
            ))
        }

        eyebrowLabel.attributedText = attributed
        eyebrowStack.isHidden = attributed.length == 0
    }

    private func configurePageDots(index: Int, count: Int) {
        let clampedCount = max(0, count)
        dotsStack.isHidden = clampedCount <= 1

        if dotViews.count != clampedCount {
            dotViews.forEach {
                dotsStack.removeArrangedSubview($0)
                $0.removeFromSuperview()
            }
            dotViews.removeAll()
            dotWidthConstraints.removeAll()

            for _ in 0..<clampedCount {
                let dot = UIView()
                dot.layer.cornerRadius = 1.75
                dot.layer.cornerCurve = .continuous
                dot.translatesAutoresizingMaskIntoConstraints = false
                let widthConstraint = dot.widthAnchor.constraint(equalToConstant: 3.5)
                NSLayoutConstraint.activate([
                    widthConstraint,
                    dot.heightAnchor.constraint(equalToConstant: 3.5),
                ])
                dotViews.append(dot)
                dotWidthConstraints.append(widthConstraint)
                dotsStack.addArrangedSubview(dot)
            }
        }

        for i in 0..<clampedCount {
            dotWidthConstraints[i].constant = (i == index) ? 14 : 3.5
        }
        updateDotColors()
    }

    private func updateTraitDependentColors() {
        let resolvedCanvas = Theme.canvas.resolvedColor(with: traitCollection)
        let isDark = traitCollection.userInterfaceStyle == .dark

        CATransaction.begin()
        CATransaction.setDisableActions(true)
        darkVignetteView.alpha = 1.0
        if isDark {
            canvasMeltView.alpha = 1.0
            canvasMeltView.gradientLayer.colors = [
                resolvedCanvas.withAlphaComponent(0.0).cgColor,
                resolvedCanvas.withAlphaComponent(0.32).cgColor,
                resolvedCanvas.withAlphaComponent(0.76).cgColor,
                resolvedCanvas.cgColor,
            ]
            canvasMeltView.gradientLayer.locations = [0.0, 0.38, 0.76, 1.0]
        } else {
            canvasMeltView.alpha = 0.0
        }
        CATransaction.commit()

        titleLabel.textColor = .white
        titleLabel.layer.shadowOpacity = 0.42
        eyebrowLabel.layer.shadowOpacity = 0.36

        if let currentCard {
            configureEyebrow(for: currentCard)
        }
        playButton.applyAppearance(isDark: isDark, traits: traitCollection)
        updateDotColors()
    }

    private func updateDotColors() {
        let activeColor = UIColor(white: 1.0, alpha: 0.92)
        let inactiveColor = UIColor(white: 1.0, alpha: 0.36)

        for (idx, dot) in dotViews.enumerated() {
            dot.backgroundColor = (idx == currentPageIndex) ? activeColor : inactiveColor
        }
    }

    @objc private func didTapPlay() {
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        onPlay?()
    }
}

// MARK: - 10. RankedPosterCardCell (Netflix Top 10 / Apple TV Top Charts Composite Card)

@MainActor
final class RankedPosterCardCell: UICollectionViewCell {
    static let reuseId = "RankedPosterCardCell"

    private let rankLabel = UILabel()
    private let posterView = MediaArtworkView()
    private let titleLabel = UILabel()
    private let metaLabel = UILabel()

    private var currentRank: Int = 1

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        rankLabel.textAlignment = .right
        rankLabel.adjustsFontSizeToFitWidth = true
        rankLabel.minimumScaleFactor = 0.62
        rankLabel.lineBreakMode = .byClipping
        rankLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(rankLabel)

        posterView.applyContinuousCorners(12)
        posterView.clipsToBounds = true
        posterView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(posterView)

        titleLabel.font = Theme.Font.cardTitleCompact()
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(titleLabel)

        metaLabel.font = Theme.Font.meta()
        metaLabel.textColor = Theme.textSecondary
        metaLabel.numberOfLines = 1
        metaLabel.lineBreakMode = .byTruncatingTail
        metaLabel.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(metaLabel)

        let aspectConstraint = posterView.heightAnchor.constraint(equalTo: posterView.widthAnchor, multiplier: 4.0 / 3.0)
        aspectConstraint.priority = .defaultHigh

        NSLayoutConstraint.activate([
            posterView.topAnchor.constraint(equalTo: contentView.topAnchor),
            posterView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 34),
            posterView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            aspectConstraint,

            rankLabel.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            rankLabel.trailingAnchor.constraint(equalTo: posterView.leadingAnchor, constant: 5),
            rankLabel.bottomAnchor.constraint(equalTo: posterView.bottomAnchor, constant: 7),

            titleLabel.topAnchor.constraint(equalTo: posterView.bottomAnchor, constant: 7),
            titleLabel.leadingAnchor.constraint(equalTo: posterView.leadingAnchor, constant: 2),
            titleLabel.trailingAnchor.constraint(equalTo: posterView.trailingAnchor, constant: -2),

            metaLabel.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 2),
            metaLabel.leadingAnchor.constraint(equalTo: posterView.leadingAnchor, constant: 2),
            metaLabel.trailingAnchor.constraint(equalTo: posterView.trailingAnchor, constant: -2),
            metaLabel.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2),
        ])

        observeUserInterfaceStyleChange { cell in
            cell.applyRankTypography()
        }
    }

    override var isHighlighted: Bool {
        didSet {
            UIView.animate(withDuration: 0.14) {
                self.contentView.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.975, y: 0.975) : .identity
            }
        }
    }

    func configure(with card: MediaCard, rank: Int) {
        currentRank = max(1, rank)
        applyRankTypography()

        let accent = Theme.accent(for: card.source)
        posterView.configure(
            mood: card.artworkMood,
            monogram: card.artworkMonogram,
            progress: card.progressFraction,
            progressAccent: accent,
            bookStyle: card.source.isReaderMode || card.source.isComicMode,
            showBottomScrim: card.progressFraction > 0.01,
            coverURL: card.coverURL
        )

        titleLabel.text = card.title

        switch card.source {
        case .hongguo:
            metaLabel.text = card.likeCountText.isEmpty ? card.categoryTag : card.likeCountText
        case _ where card.source.isReaderMode:
            metaLabel.text = card.viewerCountText.isEmpty ? card.author : card.viewerCountText
        case _ where card.source.isComicMode:
            metaLabel.text = card.subtitle.isEmpty ? card.author : card.subtitle
        case .bili, .youtube:
            metaLabel.text = card.viewerCountText.isEmpty ? card.author : card.viewerCountText
        default:
            metaLabel.text = [card.categoryTag, card.publishedText].filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }

    private func applyRankTypography() {
        let isDark = traitCollection.userInterfaceStyle == .dark
        let baseInk = Theme.textPrimary.resolvedColor(with: traitCollection)
        let fillColor = isDark ? UIColor(white: 1.0, alpha: 0.10) : baseInk.withAlphaComponent(0.08)
        let strokeColor = isDark ? UIColor(white: 1.0, alpha: 0.44) : baseInk.withAlphaComponent(0.34)

        rankLabel.attributedText = NSAttributedString(
            string: "\(currentRank)",
            attributes: [
                .font: UIFont.monospacedDigitSystemFont(ofSize: 58, weight: .heavy),
                .foregroundColor: fillColor,
                .strokeColor: strokeColor,
                .strokeWidth: -2.0,
            ]
        )
    }
}

// MARK: - 11. ZhihuFeedCardCell (Official Zhihu Mobile Q&A / Article Feed Row)

/// Presentation model for a single Zhihu-style Q&A or article feed card.
struct ZhihuFeedCardModel: Equatable, Sendable {
    let hotRank: Int?
    let momentText: String
    let title: String
    let authorName: String
    let authorHeadline: String
    let excerpt: String
    let hasMedia: Bool
    let isVideo: Bool
    let isQuestion: Bool
    let isPortraitMedia: Bool
    let upvoteText: String
    let collectText: String
    let commentText: String
    let questionMetaText: String

    init(card: MediaCard, hotRank: Int? = nil) {
        self.hotRank = hotRank
        let contentKind = (card.extra["contentKind"]?.stringValue ?? "").lowercased()
        let isVideo = contentKind == "video"
        let isQuestion = contentKind == "question"
        self.isVideo = isVideo
        self.isQuestion = isQuestion

        self.momentText = (card.extra["moment"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.title = card.title.trimmingCharacters(in: .whitespacesAndNewlines)
        self.authorName = card.author.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawHeadline = (card.extra["authorHeadline"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.authorHeadline = rawHeadline == self.authorName ? "" : rawHeadline

        let rawExcerpt = (card.extra["excerpt"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !rawExcerpt.isEmpty {
            self.excerpt = rawExcerpt
        } else {
            let sub = card.subtitle.trimmingCharacters(in: .whitespacesAndNewlines)
            self.excerpt = (sub != card.badge && sub != card.author && sub != self.momentText) ? sub : ""
        }

        self.hasMedia = card.coverURL != nil
        let aspectVal: Double = {
            if case .double(let d) = card.extra["posterAspect"] { return d }
            if let i = card.extra["posterAspect"]?.intValue { return Double(i) }
            return 0
        }()
        self.isPortraitMedia = !isVideo && ((aspectVal > 0 && aspectVal < 0.92) || contentKind == "gallery" || contentKind == "answer")

        let upvotes = max(0, card.extra["upvoteCount"]?.intValue ?? card.extra["likeCount"]?.intValue ?? card.extra["likes"]?.intValue ?? 0)
        let collects = max(0, card.extra["collectCount"]?.intValue ?? card.extra["collects"]?.intValue ?? 0)
        let comments = max(0, card.extra["commentCount"]?.intValue ?? card.extra["comments"]?.intValue ?? 0)

        self.upvoteText = upvotes > 0 ? Self.formatCount(upvotes) : (card.likeCountText.isEmpty ? "" : card.likeCountText)
        self.collectText = collects > 0 ? Self.formatCount(collects) : "收藏"
        self.commentText = comments > 0 ? Self.formatCount(comments) : (card.commentCountText.isEmpty ? "评论" : card.commentCountText)

        if isQuestion {
            let ansCount = card.extra["answerCount"]?.intValue ?? 0
            if !card.badge.isEmpty {
                self.questionMetaText = card.badge
            } else if ansCount > 0 {
                self.questionMetaText = "\(Self.formatCount(ansCount)) 回答"
            } else {
                self.questionMetaText = card.subtitle
            }
        } else {
            self.questionMetaText = ""
        }
    }

    static func formatCount(_ value: Int) -> String {
        guard value > 0 else { return "" }
        if value >= 10_000 {
            let wan = Double(value) / 10_000.0
            let formatted = String(format: "%.1f万", wan)
            return formatted.replacingOccurrences(of: ".0万", with: "万")
        }
        return "\(value)"
    }
}

@MainActor
final class ZhihuFeedCardCell: UICollectionViewCell {
    static let reuseId = "ZhihuFeedCardCell"

    private static let mutedInk = Theme.dynamic(
        light: UIColor(hex: 0x8590A6),
        dark: UIColor(white: 1.0, alpha: 0.48)
    )
    private static let excerptInk = Theme.dynamic(
        light: UIColor(hex: 0x191B1F, alpha: 0.86),
        dark: UIColor(white: 1.0, alpha: 0.84)
    )
    private static let separatorBandColor = Theme.dynamic(
        light: UIColor(hex: 0xF6F7F9),
        dark: UIColor(white: 1.0, alpha: 0.05)
    )

    var onTapAuthor: (() -> Void)?

    private let mainStack = UIStackView()
    private let momentLabel = UILabel()
    private let titleRow = UIStackView()
    private let rankLabel = UILabel()
    private let titleLabel = UILabel()

    private let authorControl = UIControl()
    private let avatarView = AvatarBadgeView()
    private let authorNameLabel = UILabel()
    private let authorHeadlineLabel = UILabel()

    private let excerptLabel = UILabel()

    private let mediaContainer = UIView()
    private let mediaImageView = UIImageView()
    private let playBadgeView = UIVisualEffectView(effect: UIBlurEffect(style: .systemThinMaterialDark))
    private let mediaLoader = RemoteImageLoader()
    private var mediaWidthConstraint: NSLayoutConstraint?
    private var mediaTrailingConstraint: NSLayoutConstraint?
    private var mediaHeightConstraint: NSLayoutConstraint!

    private let statsStack = UIStackView()
    private let upvoteStat = ZhihuFeedStatView(symbol: "arrowtriangle.up")
    private let collectStat = ZhihuFeedStatView(symbol: "star")
    private let commentStat = ZhihuFeedStatView(symbol: "bubble.right")
    private let questionMetaLabel = UILabel()

    private let bandView = UIView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func prepareForReuse() {
        super.prepareForReuse()
        mediaLoader.cancel()
        mediaImageView.image = nil
        onTapAuthor = nil
    }

    override var isHighlighted: Bool {
        didSet {
            contentView.backgroundColor = isHighlighted
                ? Theme.surfaceElevated
                : Theme.surface
        }
    }

    private func setup() {
        backgroundColor = .clear
        contentView.backgroundColor = Theme.surface

        mainStack.axis = .vertical
        mainStack.alignment = .fill
        mainStack.spacing = 8
        mainStack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(mainStack)

        momentLabel.font = .systemFont(ofSize: 12.5, weight: .regular)
        momentLabel.textColor = Self.mutedInk
        momentLabel.numberOfLines = 1
        momentLabel.isHidden = true
        mainStack.addArrangedSubview(momentLabel)

        titleRow.axis = .horizontal
        titleRow.alignment = .top
        titleRow.spacing = 8

        rankLabel.font = .monospacedDigitSystemFont(ofSize: 16, weight: .bold)
        rankLabel.textAlignment = .center
        rankLabel.setContentHuggingPriority(.required, for: .horizontal)
        rankLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        rankLabel.isHidden = true
        rankLabel.translatesAutoresizingMaskIntoConstraints = false
        rankLabel.widthAnchor.constraint(greaterThanOrEqualToConstant: 20).isActive = true

        titleLabel.font = .systemFont(ofSize: 17, weight: .bold)
        titleLabel.textColor = Theme.textPrimary
        titleLabel.numberOfLines = 2
        titleLabel.lineBreakMode = .byTruncatingTail

        titleRow.addArrangedSubview(rankLabel)
        titleRow.addArrangedSubview(titleLabel)
        mainStack.addArrangedSubview(titleRow)

        authorControl.addTarget(self, action: #selector(didTapAuthor), for: .touchUpInside)
        authorControl.translatesAutoresizingMaskIntoConstraints = false

        avatarView.isUserInteractionEnabled = false
        avatarView.translatesAutoresizingMaskIntoConstraints = false
        authorControl.addSubview(avatarView)

        authorNameLabel.font = .systemFont(ofSize: 13.5, weight: .regular)
        authorNameLabel.textColor = Theme.textSecondary
        authorNameLabel.lineBreakMode = .byTruncatingTail
        authorNameLabel.setContentHuggingPriority(.defaultHigh, for: .horizontal)
        authorNameLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        authorNameLabel.translatesAutoresizingMaskIntoConstraints = false
        authorControl.addSubview(authorNameLabel)

        authorHeadlineLabel.font = .systemFont(ofSize: 12.5, weight: .regular)
        authorHeadlineLabel.textColor = Self.mutedInk
        authorHeadlineLabel.lineBreakMode = .byTruncatingTail
        authorHeadlineLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        authorHeadlineLabel.translatesAutoresizingMaskIntoConstraints = false
        authorControl.addSubview(authorHeadlineLabel)

        NSLayoutConstraint.activate([
            authorControl.heightAnchor.constraint(equalToConstant: 22),

            avatarView.leadingAnchor.constraint(equalTo: authorControl.leadingAnchor),
            avatarView.centerYAnchor.constraint(equalTo: authorControl.centerYAnchor),
            avatarView.widthAnchor.constraint(equalToConstant: 20),
            avatarView.heightAnchor.constraint(equalToConstant: 20),

            authorNameLabel.leadingAnchor.constraint(equalTo: avatarView.trailingAnchor, constant: 6),
            authorNameLabel.centerYAnchor.constraint(equalTo: authorControl.centerYAnchor),
            authorNameLabel.trailingAnchor.constraint(lessThanOrEqualTo: authorControl.trailingAnchor),

            authorHeadlineLabel.leadingAnchor.constraint(equalTo: authorNameLabel.trailingAnchor, constant: 6),
            authorHeadlineLabel.centerYAnchor.constraint(equalTo: authorControl.centerYAnchor),
            authorHeadlineLabel.trailingAnchor.constraint(lessThanOrEqualTo: authorControl.trailingAnchor),
        ])
        mainStack.addArrangedSubview(authorControl)

        excerptLabel.font = .systemFont(ofSize: 15, weight: .regular)
        excerptLabel.textColor = Self.excerptInk
        excerptLabel.numberOfLines = 2
        excerptLabel.lineBreakMode = .byTruncatingTail
        mainStack.addArrangedSubview(excerptLabel)

        mediaContainer.backgroundColor = .clear
        mediaContainer.isHidden = true
        mediaContainer.translatesAutoresizingMaskIntoConstraints = false

        mediaImageView.contentMode = .scaleAspectFill
        mediaImageView.clipsToBounds = true
        mediaImageView.backgroundColor = Theme.surfaceElevated
        mediaImageView.applyContinuousCorners(8)
        mediaImageView.translatesAutoresizingMaskIntoConstraints = false
        mediaContainer.addSubview(mediaImageView)

        playBadgeView.applyContinuousCorners(20)
        playBadgeView.clipsToBounds = true
        playBadgeView.isHidden = true
        playBadgeView.translatesAutoresizingMaskIntoConstraints = false
        let playIcon = UIImageView(image: UIImage(
            systemName: "play.fill",
            withConfiguration: UIImage.SymbolConfiguration(pointSize: 16, weight: .bold)
        ))
        playIcon.tintColor = .white
        playIcon.translatesAutoresizingMaskIntoConstraints = false
        playBadgeView.contentView.addSubview(playIcon)
        mediaImageView.addSubview(playBadgeView)

        let hConstraint = mediaImageView.heightAnchor.constraint(equalToConstant: 196)
        hConstraint.priority = .defaultHigh
        mediaHeightConstraint = hConstraint
        let wConstraint = mediaImageView.widthAnchor.constraint(equalToConstant: 164)
        wConstraint.priority = .defaultHigh
        mediaWidthConstraint = wConstraint
        let tConstraint = mediaImageView.trailingAnchor.constraint(equalTo: mediaContainer.trailingAnchor)
        tConstraint.priority = .defaultHigh
        tConstraint.isActive = false
        mediaTrailingConstraint = tConstraint

        NSLayoutConstraint.activate([
            mediaImageView.topAnchor.constraint(equalTo: mediaContainer.topAnchor, constant: 2),
            mediaImageView.leadingAnchor.constraint(equalTo: mediaContainer.leadingAnchor),
            mediaImageView.bottomAnchor.constraint(equalTo: mediaContainer.bottomAnchor, constant: -2),
            hConstraint,
            wConstraint,

            playBadgeView.centerXAnchor.constraint(equalTo: mediaImageView.centerXAnchor),
            playBadgeView.centerYAnchor.constraint(equalTo: mediaImageView.centerYAnchor),
            playBadgeView.widthAnchor.constraint(equalToConstant: 40),
            playBadgeView.heightAnchor.constraint(equalToConstant: 40),
            playIcon.centerXAnchor.constraint(equalTo: playBadgeView.contentView.centerXAnchor, constant: 1),
            playIcon.centerYAnchor.constraint(equalTo: playBadgeView.contentView.centerYAnchor),
        ])
        mainStack.addArrangedSubview(mediaContainer)

        statsStack.axis = .horizontal
        statsStack.alignment = .center
        statsStack.spacing = 24
        statsStack.translatesAutoresizingMaskIntoConstraints = false

        questionMetaLabel.font = Theme.Font.tabularMeta(size: 13, weight: .regular)
        questionMetaLabel.textColor = Self.mutedInk
        questionMetaLabel.numberOfLines = 1
        questionMetaLabel.isHidden = true

        let spacer = UIView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)
        statsStack.addArrangedSubview(upvoteStat)
        statsStack.addArrangedSubview(collectStat)
        statsStack.addArrangedSubview(commentStat)
        statsStack.addArrangedSubview(questionMetaLabel)
        statsStack.addArrangedSubview(spacer)
        mainStack.addArrangedSubview(statsStack)
        mainStack.setCustomSpacing(10, after: excerptLabel)
        mainStack.setCustomSpacing(10, after: mediaContainer)

        bandView.backgroundColor = Self.separatorBandColor
        bandView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(bandView)

        NSLayoutConstraint.activate([
            mainStack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 14),
            mainStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            mainStack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),

            bandView.topAnchor.constraint(equalTo: mainStack.bottomAnchor, constant: 12),
            bandView.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            bandView.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            bandView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),
            bandView.heightAnchor.constraint(equalToConstant: 6),
        ])
    }

    @objc private func didTapAuthor() {
        onTapAuthor?()
    }

    func configure(with card: MediaCard, hotRank: Int? = nil, onTapAuthor: (() -> Void)? = nil) {
        self.onTapAuthor = onTapAuthor
        let model = ZhihuFeedCardModel(card: card, hotRank: hotRank)

        momentLabel.text = model.momentText
        momentLabel.isHidden = model.momentText.isEmpty

        if let rank = model.hotRank {
            rankLabel.isHidden = false
            rankLabel.text = "\(rank)"
            switch rank {
            case 1: rankLabel.textColor = UIColor(hex: 0xFF4D4F)
            case 2: rankLabel.textColor = UIColor(hex: 0xFF7A00)
            case 3: rankLabel.textColor = UIColor(hex: 0xFAAD14)
            default: rankLabel.textColor = Self.mutedInk
            }
        } else {
            rankLabel.isHidden = true
        }

        let titleParagraph = NSMutableParagraphStyle()
        titleParagraph.lineSpacing = 3
        titleParagraph.lineBreakMode = .byTruncatingTail
        titleLabel.attributedText = NSAttributedString(
            string: model.title,
            attributes: [
                .font: UIFont.systemFont(ofSize: 17, weight: .bold),
                .foregroundColor: Theme.textPrimary,
                .paragraphStyle: titleParagraph,
            ]
        )

        authorControl.isHidden = model.authorName.isEmpty
        if !model.authorName.isEmpty {
            avatarView.configure(
                name: model.authorName,
                mood: card.artworkMood,
                fontSize: 10,
                avatarURL: card.authorAvatarURL
            )
            authorNameLabel.text = model.authorName
            authorHeadlineLabel.text = model.authorHeadline
            authorHeadlineLabel.isHidden = model.authorHeadline.isEmpty
        }

        excerptLabel.isHidden = model.excerpt.isEmpty
        if !model.excerpt.isEmpty {
            let bodyParagraph = NSMutableParagraphStyle()
            bodyParagraph.lineSpacing = 4
            bodyParagraph.lineBreakMode = .byTruncatingTail
            excerptLabel.attributedText = NSAttributedString(
                string: model.excerpt,
                attributes: [
                    .font: UIFont.systemFont(ofSize: 15, weight: .regular),
                    .foregroundColor: Self.excerptInk,
                    .paragraphStyle: bodyParagraph,
                ]
            )
        }

        if let coverURL = card.coverURL {
            mediaContainer.isHidden = false
            playBadgeView.isHidden = !model.isVideo
            if model.isVideo {
                mediaWidthConstraint?.isActive = false
                mediaTrailingConstraint?.isActive = true
                mediaHeightConstraint.constant = 192
            } else if model.isPortraitMedia {
                mediaTrailingConstraint?.isActive = false
                mediaWidthConstraint?.constant = 160
                mediaWidthConstraint?.isActive = true
                mediaHeightConstraint.constant = 196
            } else {
                mediaTrailingConstraint?.isActive = false
                mediaWidthConstraint?.constant = 216
                mediaWidthConstraint?.isActive = true
                mediaHeightConstraint.constant = 132
            }
            let scale = max(traitCollection.displayScale, 2.0)
            mediaLoader.load(coverURL, targetPixelSize: CGSize(width: 360 * scale, height: 360 * scale)) { [weak self] image, animated in
                guard let self else { return }
                if animated, let image {
                    UIView.transition(with: self.mediaImageView, duration: 0.18, options: .transitionCrossDissolve) {
                        self.mediaImageView.image = image
                    }
                } else {
                    self.mediaImageView.image = image
                }
            }
        } else {
            mediaContainer.isHidden = true
            playBadgeView.isHidden = true
            mediaLoader.cancel()
            mediaImageView.image = nil
        }

        let showQuestionSummary = model.isQuestion && model.upvoteText.isEmpty && !model.questionMetaText.isEmpty
        upvoteStat.isHidden = showQuestionSummary
        collectStat.isHidden = showQuestionSummary
        commentStat.isHidden = showQuestionSummary
        questionMetaLabel.isHidden = !showQuestionSummary

        if showQuestionSummary {
            questionMetaLabel.text = model.questionMetaText
        } else {
            upvoteStat.setText(model.upvoteText.isEmpty ? "赞同" : model.upvoteText)
            collectStat.setText(model.collectText)
            commentStat.setText(model.commentText)
        }
    }
}

@MainActor
private final class ZhihuFeedStatView: UIStackView {
    private let iconView = UIImageView()
    private let label = UILabel()

    init(symbol: String) {
        super.init(frame: .zero)
        axis = .horizontal
        alignment = .center
        spacing = 5

        let ink = Theme.dynamic(light: UIColor(hex: 0x8590A6), dark: UIColor(white: 1.0, alpha: 0.48))
        let cfg = UIImage.SymbolConfiguration(pointSize: 12.5, weight: .regular)
        iconView.image = UIImage(systemName: symbol, withConfiguration: cfg)
        iconView.tintColor = ink
        iconView.contentMode = .scaleAspectFit
        iconView.translatesAutoresizingMaskIntoConstraints = false
        iconView.widthAnchor.constraint(equalToConstant: 14).isActive = true
        iconView.heightAnchor.constraint(equalToConstant: 14).isActive = true

        label.font = Theme.Font.tabularMeta(size: 13, weight: .regular)
        label.textColor = ink

        addArrangedSubview(iconView)
        addArrangedSubview(label)
    }

    required init(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func setText(_ text: String) {
        label.text = text
    }
}

// MARK: - 12. X / Twitter Mobile Timeline Components & Cells

/// Official X (Twitter) mobile light & dark color tokens.
enum XTimelinePalette {
    static let canvas = Theme.dynamic(light: UIColor(hex: 0xFFFFFF), dark: UIColor(hex: 0x000000))
    static let textPrimary = Theme.dynamic(light: UIColor(hex: 0x0F1419), dark: UIColor(hex: 0xE7E9EA))
    static let textSecondary = Theme.dynamic(light: UIColor(hex: 0x536471), dark: UIColor(hex: 0x71767B))
    static let hairline = Theme.dynamic(light: UIColor(hex: 0xEFF3F4), dark: UIColor(hex: 0x2F3336))
    static let cardBorder = Theme.dynamic(light: UIColor(hex: 0xCFD9DE), dark: UIColor(hex: 0x2F3336))
    static let mediaPlaceholder = Theme.dynamic(light: UIColor(hex: 0xE9EEF2), dark: UIColor(hex: 0x16181C))
    static let linkCardFallback = Theme.dynamic(light: UIColor(hex: 0x273532), dark: UIColor(hex: 0x1A2221))
    static let highlightFill = Theme.dynamic(light: UIColor(hex: 0xF7F9F9), dark: UIColor(hex: 0x16181C))
    static let xBlue = UIColor(hex: 0x1D9BF0)
    static let likePink = UIColor(hex: 0xF91880)
    static let repostGreen = UIColor(hex: 0x00BA7C)
    static let verifiedGold = UIColor(hex: 0xE2B719)
    static let verifiedGray = UIColor(hex: 0x829AAB)

    static func verifiedColor(for kind: String) -> UIColor? {
        switch kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "": return nil
        case "gold", "business": return verifiedGold
        case "gray", "grey", "government", "gov": return verifiedGray
        default: return xBlue
        }
    }
}

struct XTimelineMediaItem: Equatable, Sendable {
    let url: URL
    let width: Int
    let height: Int
    let isVideo: Bool

    var aspectRatio: CGFloat {
        guard width > 0, height > 0 else { return 16.0 / 10.0 }
        return CGFloat(width) / CGFloat(height)
    }
}

struct XTimelineLinkCard: Equatable, Sendable {
    let kind: String
    let url: URL?
    let domain: String
    let title: String
    let description: String
    let thumbURL: URL?
    let imageAspect: CGFloat
}

struct XTimelineTranslation: Equatable, Sendable {
    let text: String
    let sourceLang: String
    let provider: String

    var attribution: String {
        let prov = provider.isEmpty ? "Grok" : provider
        return "由 \(prov) 翻译"
    }
}

struct XTimelineQuotedPost: Equatable, Sendable {
    let id: String
    let authorId: String
    let authorToken: String
    let authorName: String
    let authorHandle: String
    let authorAvatarURL: URL?
    let authorVerified: String
    let authorAvatarSquare: Bool
    let timeText: String
    let text: String
    let posterURL: URL?
    let posterAspect: CGFloat
    let playable: Bool
    let translation: XTimelineTranslation?

    func asMediaCard(source: ModeID) -> MediaCard {
        var extra: [String: JSONValue] = [
            "contentKind": .string(playable ? "" : "gallery"),
            "fullText": .string(text),
            "authorHandle": .string(authorHandle),
            "authorVerified": .string(authorVerified),
            "authorAvatarSquare": .bool(authorAvatarSquare),
            "pubTime": .string(timeText),
            "playable": .bool(playable),
        ]
        if !authorToken.isEmpty {
            extra["authorToken"] = .string(authorToken)
        }
        if let authorAvatarURL {
            extra["authorAvatar"] = .string(authorAvatarURL.absoluteString)
        }
        return MediaCard(
            id: id,
            source: source,
            title: text.isEmpty ? authorName : text,
            subtitle: "",
            author: authorName,
            authorId: authorId,
            aspect: .landscape,
            badge: "",
            categoryTag: "",
            score: "",
            durationSec: 0,
            progressSec: 0,
            episode: 1,
            totalEpisodes: 1,
            isLive: false,
            isVertical: false,
            viewerCountText: "",
            likeCountText: "",
            commentCountText: "",
            publishedText: timeText,
            artworkMood: CoreMediaRepository.mood(seed: source.rawValue + "/" + id),
            artworkMonogram: CoreMediaRepository.monogram(authorName),
            coverURL: posterURL,
            extra: extra,
            authorAvatarURL: authorAvatarURL
        )
    }
}

/// Pure, testable view model parsed from a timeline `MediaCard`'s `extra` dictionary.
struct XTimelinePostModel: Equatable, Sendable {
    let authorName: String
    let authorHandle: String
    let authorVerified: String
    let authorAvatarSquare: Bool
    let repostedBy: String
    let pinned: Bool
    let timeText: String
    let compactTimeText: String
    let bodyText: String
    let translation: XTimelineTranslation?
    let media: [XTimelineMediaItem]
    let playable: Bool
    let videoBadge: String
    let mediaAspect: CGFloat
    let linkCard: XTimelineLinkCard?
    let quoted: XTimelineQuotedPost?
    let replyCount: Int
    let repostCount: Int
    let likeCount: Int
    let viewCount: Int
    let viewCountText: String
    let collectCount: Int
    let liked: Bool
    let reposted: Bool
    let collected: Bool
    let following: Bool

    /// The post's text and its x.com link, for the system share sheet.
    func shareItems(id: String) -> [Any] {
        let handle = authorHandle.trimmingCharacters(in: CharacterSet(charactersIn: "@"))
        let link = id.isEmpty ? nil : URL(string: "https://x.com/\(handle.isEmpty ? "i" : handle)/status/\(id)")
        return [bodyText] + (link.map { [$0] } ?? [])
    }

    init(card: MediaCard) {
        let extra = card.extra
        let rawName = card.author.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawHandle = (extra["authorHandle"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.authorName = rawName.isEmpty ? (rawHandle.isEmpty ? "X 用户" : rawHandle) : rawName
        if !rawHandle.isEmpty {
            self.authorHandle = rawHandle.hasPrefix("@") ? rawHandle : "@\(rawHandle)"
        } else if !card.authorId.isEmpty {
            self.authorHandle = card.authorId.hasPrefix("@") ? card.authorId : "@\(card.authorId)"
        } else {
            self.authorHandle = ""
        }
        self.authorVerified = (extra["authorVerified"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.authorAvatarSquare = extra["authorAvatarSquare"]?.boolValue == true
        self.repostedBy = (extra["repostedBy"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.pinned = extra["pinned"]?.boolValue == true

        let pub = (extra["pubTime"]?.stringValue ?? card.publishedText).trimmingCharacters(in: .whitespacesAndNewlines)
        self.timeText = pub
        self.compactTimeText = Self.compactTime(pub)

        let full = (extra["fullText"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let fallbackTitle = card.title.trimmingCharacters(in: .whitespacesAndNewlines)
        self.bodyText = !full.isEmpty ? full : fallbackTitle

        if case .object(let trObj) = extra["translation"],
           let trText = trObj["text"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines),
           !trText.isEmpty,
           trText != self.bodyText {
            self.translation = XTimelineTranslation(
                text: trText,
                sourceLang: trObj["sourceLang"]?.stringValue ?? "",
                provider: trObj["provider"]?.stringValue ?? ""
            )
        } else {
            self.translation = nil
        }

        let isPlayable = extra["playable"]?.boolValue == true
            || (extra["contentKind"]?.stringValue?.isEmpty == true && card.coverURL != nil && !card.badge.isEmpty && !card.badge.contains("图"))
        self.playable = isPlayable
        self.videoBadge = isPlayable ? card.badge : ""

        let measuredAspect: CGFloat = {
            if case .double(let d) = extra["posterAspect"], d > 0 { return CGFloat(d) }
            if let i = extra["posterAspect"]?.intValue, i > 0 { return CGFloat(i) }
            return 16.0 / 9.0
        }()
        self.mediaAspect = min(max(measuredAspect, 0.75), 1.91)

        var parsedMedia: [XTimelineMediaItem] = []
        if case .array(let arr) = extra["media"] {
            for item in arr.prefix(4) {
                if case .object(let dict) = item,
                   let rawURL = dict["url"]?.stringValue,
                   let u = URL(string: rawURL) {
                    parsedMedia.append(XTimelineMediaItem(
                        url: u,
                        width: dict["width"]?.intValue ?? 0,
                        height: dict["height"]?.intValue ?? 0,
                        isVideo: false
                    ))
                }
            }
        }
        if parsedMedia.isEmpty, let cover = card.coverURL {
            parsedMedia.append(XTimelineMediaItem(url: cover, width: 0, height: 0, isVideo: isPlayable))
        } else if isPlayable, !parsedMedia.isEmpty {
            let first = parsedMedia[0]
            parsedMedia[0] = XTimelineMediaItem(url: first.url, width: first.width, height: first.height, isVideo: true)
        }
        self.media = parsedMedia

        if case .object(let lc) = extra["linkCard"] {
            let urlStr = lc["url"]?.stringValue ?? ""
            let domain = (lc["domain"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let title = (lc["title"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let desc = (lc["description"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let thumbStr = lc["thumbUrl"]?.stringValue ?? ""
            let aspect: CGFloat = {
                if case .double(let d) = lc["imageAspect"], d > 0 { return CGFloat(d) }
                return 1.91
            }()
            if !urlStr.isEmpty || !title.isEmpty || !domain.isEmpty || !thumbStr.isEmpty {
                self.linkCard = XTimelineLinkCard(
                    kind: lc["kind"]?.stringValue ?? "link",
                    url: URL(string: urlStr),
                    domain: domain.isEmpty ? (URL(string: urlStr)?.host ?? "") : domain,
                    title: title,
                    description: desc,
                    thumbURL: URL(string: thumbStr),
                    imageAspect: aspect
                )
            } else {
                self.linkCard = nil
            }
        } else {
            self.linkCard = nil
        }

        if case .object(let q) = extra["quoted"],
           let qid = q["id"]?.stringValue, !qid.isEmpty {
            let qAvatar = (q["authorAvatar"]?.stringValue).flatMap(URL.init(string:))
            let qPoster = (q["posterUrl"]?.stringValue).flatMap(URL.init(string:))
            let qAspect: CGFloat = {
                if case .double(let d) = q["posterAspect"], d > 0 { return CGFloat(d) }
                return 16.0 / 9.0
            }()
            var qTrans: XTimelineTranslation?
            if case .object(let qt) = q["translation"],
               let qtText = qt["text"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines),
               !qtText.isEmpty {
                qTrans = XTimelineTranslation(
                    text: qtText,
                    sourceLang: qt["sourceLang"]?.stringValue ?? "",
                    provider: qt["provider"]?.stringValue ?? ""
                )
            }
            let rawQHandle = (q["authorHandle"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let normQHandle = rawQHandle.isEmpty ? "" : (rawQHandle.hasPrefix("@") ? rawQHandle : "@\(rawQHandle)")
            self.quoted = XTimelineQuotedPost(
                id: qid,
                authorId: q["authorId"]?.stringValue ?? "",
                authorToken: q["authorToken"]?.stringValue ?? "",
                authorName: q["authorName"]?.stringValue ?? normQHandle,
                authorHandle: normQHandle,
                authorAvatarURL: qAvatar,
                authorVerified: q["authorVerified"]?.stringValue ?? "",
                authorAvatarSquare: q["authorAvatarSquare"]?.boolValue == true,
                timeText: Self.compactTime(q["timeText"]?.stringValue ?? ""),
                text: (q["text"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
                posterURL: qPoster,
                posterAspect: qAspect,
                playable: q["playable"]?.boolValue == true,
                translation: qTrans
            )
        } else {
            self.quoted = nil
        }

        self.replyCount = max(0, extra["commentCount"]?.intValue ?? 0)
        self.repostCount = max(0, extra["repostCount"]?.intValue ?? 0)
        self.likeCount = max(0, extra["likeCount"]?.intValue ?? 0)
        let rawViews = max(0, extra["viewCount"]?.intValue ?? 0)
        self.viewCount = rawViews
        if rawViews > 0 {
            self.viewCountText = Self.formatCount(rawViews)
        } else if let s = extra["viewCount"]?.stringValue, !s.isEmpty {
            self.viewCountText = s
        } else {
            self.viewCountText = card.viewerCountText
        }
        self.collectCount = max(0, extra["collectCount"]?.intValue ?? 0)
        self.liked = extra["liked"]?.boolValue == true
        self.reposted = extra["reposted"]?.boolValue == true
        self.collected = extra["collected"]?.boolValue == true
        self.following = extra["following"]?.boolValue == true
    }

    static func compactTime(_ raw: String) -> String {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }
        if s.hasSuffix(" 分钟前") { return s.replacingOccurrences(of: " 分钟前", with: "分钟") }
        if s.hasSuffix("分钟前") { return s.replacingOccurrences(of: "分钟前", with: "分钟") }
        if s.hasSuffix(" 小时前") { return s.replacingOccurrences(of: " 小时前", with: "小时") }
        if s.hasSuffix("小时前") { return s.replacingOccurrences(of: "小时前", with: "小时") }
        if s.hasSuffix(" 天前") { return s.replacingOccurrences(of: " 天前", with: "天") }
        if s.hasSuffix("天前") { return s.replacingOccurrences(of: "天前", with: "天") }
        return s
    }

    static func formatCount(_ value: Int) -> String {
        guard value > 0 else { return "" }
        if value >= 100_000_000 {
            let yi = Double(value) / 100_000_000.0
            let formatted = String(format: "%.1f亿", yi)
            return formatted.replacingOccurrences(of: ".0亿", with: "亿")
        }
        if value >= 10_000 {
            let wan = Double(value) / 10_000.0
            let formatted = String(format: "%.1f万", wan)
            return formatted.replacingOccurrences(of: ".0万", with: "万")
        }
        return "\(value)"
    }
}

/// Highlights `@mentions`, `#hashtags`, `https://...`, and bare domain paths like `github.com/user/repo`
/// in X Blue (`#1D9BF0`) while attaching `.commentLink` URLs for interactive tapping.
enum XTimelineTextFormatter {
    private static let linkPattern = try? NSRegularExpression(
        pattern: #"(https?://[^\s<>"]+)|(?<![A-Za-z0-9_@])([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\.(?:com|org|net|io|ai|dev|app|co|me|cn|gg|tv|xyz|sh|so|to|cc)(?:/[^\s<>",，。！？)）】\]]*)?)|(?<![A-Za-z0-9_])(@[A-Za-z0-9_]{1,30})|(?<![\p{L}\p{N}_])(#[\p{L}\p{N}_]+)"#,
        options: []
    )

    static func attributed(
        _ text: String,
        font: UIFont,
        lineSpacing: CGFloat = 3.5,
        textColor: UIColor = XTimelinePalette.textPrimary
    ) -> NSAttributedString {
        let paragraph = NSMutableParagraphStyle()
        paragraph.lineSpacing = lineSpacing
        paragraph.lineBreakMode = .byWordWrapping
        let out = NSMutableAttributedString(
            string: text,
            attributes: [
                .font: font,
                .foregroundColor: textColor,
                .paragraphStyle: paragraph,
            ]
        )
        guard let regex = linkPattern, !text.isEmpty else { return out }
        let nsText = text as NSString
        let matches = regex.matches(in: text, range: NSRange(location: 0, length: nsText.length))
        for match in matches {
            let range = match.range
            let token = nsText.substring(with: range)
            var attrs: [NSAttributedString.Key: Any] = [.foregroundColor: XTimelinePalette.xBlue]
            if token.hasPrefix("http://") || token.hasPrefix("https://") {
                if let url = URL(string: token) { attrs[.commentLink] = url }
            } else if token.hasPrefix("@") {
                let handle = String(token.dropFirst())
                if let url = URL(string: "mydouyin://x-user/\(handle)") { attrs[.commentLink] = url }
            } else if token.hasPrefix("#") {
                let tag = String(token.dropFirst())
                var comps = URLComponents()
                comps.scheme = "mydouyin"
                comps.host = "search"
                comps.queryItems = [URLQueryItem(name: "q", value: tag)]
                if let url = comps.url { attrs[.commentLink] = url }
            } else if let url = URL(string: "https://\(token)") {
                attrs[.commentLink] = url
            }
            out.addAttributes(attrs, range: range)
        }
        return out
    }
}

/// Reusable 1/2/3/4-photo or video preview grid matching official X mobile geometry:
/// `12pt` outer continuous corners, `0.5pt` hairline border, `2pt` inner gutters,
/// and video play + mute pill badges.
@MainActor
final class XTimelineMediaGridView: UIView {
    var onTapImage: ((Int, [URL]) -> Void)?
    var onTapVideo: (() -> Void)?

    private var mediaItems: [XTimelineMediaItem] = []
    private var loaders: [RemoteImageLoader] = []
    private let gridContainer = UIView()
    private var heightConstraint: NSLayoutConstraint!

    override init(frame: CGRect) {
        super.init(frame: frame)
        applyContinuousCorners(12)
        clipsToBounds = true
        layer.borderWidth = 0.5
        layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: traitCollection).cgColor
        backgroundColor = XTimelinePalette.mediaPlaceholder

        gridContainer.translatesAutoresizingMaskIntoConstraints = false
        addSubview(gridContainer)

        heightConstraint = heightAnchor.constraint(equalToConstant: 200)
        heightConstraint.priority = .defaultHigh
        NSLayoutConstraint.activate([
            gridContainer.topAnchor.constraint(equalTo: topAnchor),
            gridContainer.leadingAnchor.constraint(equalTo: leadingAnchor),
            gridContainer.trailingAnchor.constraint(equalTo: trailingAnchor),
            gridContainer.bottomAnchor.constraint(equalTo: bottomAnchor),
            heightConstraint,
        ])

        observeUserInterfaceStyleChange { view in
            view.layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: view.traitCollection).cgColor
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func reset() {
        loaders.forEach { $0.cancel() }
        loaders.removeAll()
        gridContainer.subviews.forEach { $0.removeFromSuperview() }
        mediaItems = []
    }

    func configure(items: [XTimelineMediaItem], aspect: CGFloat, playable: Bool, videoBadge: String, maxSingleWidth: CGFloat = 310) {
        reset()
        guard !items.isEmpty else {
            isHidden = true
            return
        }
        isHidden = false
        mediaItems = Array(items.prefix(4))
        let urls = mediaItems.map(\.url)
        let gap: CGFloat = 2

        func makeTile(at index: Int, showVideoOverlay: Bool) -> UIControl {
            let tile = UIControl()
            tile.backgroundColor = XTimelinePalette.mediaPlaceholder
            tile.clipsToBounds = true
            tile.translatesAutoresizingMaskIntoConstraints = false
            tile.accessibilityLabel = showVideoOverlay ? "播放视频" : "图片 \(index + 1)"

            let iv = UIImageView()
            iv.contentMode = .scaleAspectFill
            iv.clipsToBounds = true
            iv.isUserInteractionEnabled = false
            iv.translatesAutoresizingMaskIntoConstraints = false
            tile.addSubview(iv)
            NSLayoutConstraint.activate([
                iv.topAnchor.constraint(equalTo: tile.topAnchor),
                iv.leadingAnchor.constraint(equalTo: tile.leadingAnchor),
                iv.trailingAnchor.constraint(equalTo: tile.trailingAnchor),
                iv.bottomAnchor.constraint(equalTo: tile.bottomAnchor),
            ])

            let loader = RemoteImageLoader()
            let scale = max(traitCollection.displayScale, 2.0)
            loader.load(mediaItems[index].url, targetPixelSize: CGSize(width: 480 * scale, height: 480 * scale)) { image, animated in
                if animated, let image {
                    UIView.transition(with: iv, duration: 0.16, options: .transitionCrossDissolve) {
                        iv.image = image
                    }
                } else {
                    iv.image = image
                }
            }
            loaders.append(loader)

            if showVideoOverlay {
                let playCircle = UIView()
                playCircle.backgroundColor = XTimelinePalette.xBlue.withAlphaComponent(0.92)
                playCircle.layer.cornerRadius = 24
                playCircle.layer.borderWidth = 2
                playCircle.layer.borderColor = UIColor.white.cgColor
                playCircle.isUserInteractionEnabled = false
                playCircle.translatesAutoresizingMaskIntoConstraints = false

                let playIcon = UIImageView(image: UIImage(
                    systemName: "play.fill",
                    withConfiguration: UIImage.SymbolConfiguration(pointSize: 18, weight: .bold)
                ))
                playIcon.tintColor = .white
                playIcon.translatesAutoresizingMaskIntoConstraints = false
                playCircle.addSubview(playIcon)
                tile.addSubview(playCircle)

                let mutePill = UIView()
                mutePill.backgroundColor = UIColor.black.withAlphaComponent(0.72)
                mutePill.layer.cornerRadius = 12
                mutePill.isUserInteractionEnabled = false
                mutePill.translatesAutoresizingMaskIntoConstraints = false
                let muteIcon = UIImageView(image: UIImage(
                    systemName: "speaker.slash.fill",
                    withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .semibold)
                ))
                muteIcon.tintColor = .white
                muteIcon.translatesAutoresizingMaskIntoConstraints = false
                mutePill.addSubview(muteIcon)
                tile.addSubview(mutePill)

                NSLayoutConstraint.activate([
                    playCircle.centerXAnchor.constraint(equalTo: tile.centerXAnchor),
                    playCircle.centerYAnchor.constraint(equalTo: tile.centerYAnchor),
                    playCircle.widthAnchor.constraint(equalToConstant: 48),
                    playCircle.heightAnchor.constraint(equalToConstant: 48),
                    playIcon.centerXAnchor.constraint(equalTo: playCircle.centerXAnchor, constant: 1.5),
                    playIcon.centerYAnchor.constraint(equalTo: playCircle.centerYAnchor),

                    mutePill.trailingAnchor.constraint(equalTo: tile.trailingAnchor, constant: -10),
                    mutePill.bottomAnchor.constraint(equalTo: tile.bottomAnchor, constant: -10),
                    mutePill.widthAnchor.constraint(equalToConstant: 24),
                    mutePill.heightAnchor.constraint(equalToConstant: 24),
                    muteIcon.centerXAnchor.constraint(equalTo: mutePill.centerXAnchor),
                    muteIcon.centerYAnchor.constraint(equalTo: mutePill.centerYAnchor),
                ])

                if !videoBadge.isEmpty {
                    let badge = UILabel()
                    badge.text = "  \(videoBadge)  "
                    badge.font = Theme.Font.tabularMeta(size: 11.5, weight: .semibold)
                    badge.textColor = .white
                    badge.backgroundColor = UIColor.black.withAlphaComponent(0.72)
                    badge.layer.cornerRadius = 4
                    badge.clipsToBounds = true
                    badge.translatesAutoresizingMaskIntoConstraints = false
                    tile.addSubview(badge)
                    NSLayoutConstraint.activate([
                        badge.leadingAnchor.constraint(equalTo: tile.leadingAnchor, constant: 10),
                        badge.bottomAnchor.constraint(equalTo: tile.bottomAnchor, constant: -10),
                        badge.heightAnchor.constraint(equalToConstant: 20),
                    ])
                }

                tile.addAction(UIAction { [weak self] _ in self?.onTapVideo?() }, for: .touchUpInside)
            } else {
                tile.addAction(UIAction { [weak self] _ in self?.onTapImage?(index, urls) }, for: .touchUpInside)
            }
            return tile
        }

        switch mediaItems.count {
        case 1:
            let item = mediaItems[0]
            let rawRatio = (item.width > 0 && item.height > 0) ? item.aspectRatio : aspect
            let clamped = min(max(rawRatio, 0.75), 1.91)
            let computedH = min(380, max(160, round(maxSingleWidth / clamped)))
            heightConstraint.constant = computedH
            let t0 = makeTile(at: 0, showVideoOverlay: playable || item.isVideo)
            gridContainer.addSubview(t0)
            NSLayoutConstraint.activate([
                t0.topAnchor.constraint(equalTo: gridContainer.topAnchor),
                t0.leadingAnchor.constraint(equalTo: gridContainer.leadingAnchor),
                t0.trailingAnchor.constraint(equalTo: gridContainer.trailingAnchor),
                t0.bottomAnchor.constraint(equalTo: gridContainer.bottomAnchor),
            ])

        case 2:
            heightConstraint.constant = 200
            let row = UIStackView(arrangedSubviews: [makeTile(at: 0, showVideoOverlay: false), makeTile(at: 1, showVideoOverlay: false)])
            row.axis = .horizontal
            row.distribution = .fillEqually
            row.spacing = gap
            row.translatesAutoresizingMaskIntoConstraints = false
            gridContainer.addSubview(row)
            NSLayoutConstraint.activate([
                row.topAnchor.constraint(equalTo: gridContainer.topAnchor),
                row.leadingAnchor.constraint(equalTo: gridContainer.leadingAnchor),
                row.trailingAnchor.constraint(equalTo: gridContainer.trailingAnchor),
                row.bottomAnchor.constraint(equalTo: gridContainer.bottomAnchor),
            ])

        case 3:
            heightConstraint.constant = 216
            let left = makeTile(at: 0, showVideoOverlay: false)
            let rightCol = UIStackView(arrangedSubviews: [makeTile(at: 1, showVideoOverlay: false), makeTile(at: 2, showVideoOverlay: false)])
            rightCol.axis = .vertical
            rightCol.distribution = .fillEqually
            rightCol.spacing = gap
            let row = UIStackView(arrangedSubviews: [left, rightCol])
            row.axis = .horizontal
            row.distribution = .fillEqually
            row.spacing = gap
            row.translatesAutoresizingMaskIntoConstraints = false
            gridContainer.addSubview(row)
            NSLayoutConstraint.activate([
                row.topAnchor.constraint(equalTo: gridContainer.topAnchor),
                row.leadingAnchor.constraint(equalTo: gridContainer.leadingAnchor),
                row.trailingAnchor.constraint(equalTo: gridContainer.trailingAnchor),
                row.bottomAnchor.constraint(equalTo: gridContainer.bottomAnchor),
            ])

        default:
            heightConstraint.constant = 224
            let topRow = UIStackView(arrangedSubviews: [makeTile(at: 0, showVideoOverlay: false), makeTile(at: 1, showVideoOverlay: false)])
            topRow.axis = .horizontal
            topRow.distribution = .fillEqually
            topRow.spacing = gap
            let bottomRow = UIStackView(arrangedSubviews: [makeTile(at: 2, showVideoOverlay: false), makeTile(at: 3, showVideoOverlay: false)])
            bottomRow.axis = .horizontal
            bottomRow.distribution = .fillEqually
            bottomRow.spacing = gap
            let col = UIStackView(arrangedSubviews: [topRow, bottomRow])
            col.axis = .vertical
            col.distribution = .fillEqually
            col.spacing = gap
            col.translatesAutoresizingMaskIntoConstraints = false
            gridContainer.addSubview(col)
            NSLayoutConstraint.activate([
                col.topAnchor.constraint(equalTo: gridContainer.topAnchor),
                col.leadingAnchor.constraint(equalTo: gridContainer.leadingAnchor),
                col.trailingAnchor.constraint(equalTo: gridContainer.trailingAnchor),
                col.bottomAnchor.constraint(equalTo: gridContainer.bottomAnchor),
            ])
        }
    }
}

/// Official X Link Card preview: 12pt rounded card with bottom dark pill title + `来自 <domain>` caption below.
@MainActor
final class XTimelineLinkCardView: UIView {
    var onTap: ((URL) -> Void)?

    private var linkURL: URL?
    private let cardControl = UIControl()
    private let thumbImageView = UIImageView()
    private let titlePill = UIView()
    private let titleLabel = UILabel()
    private let domainLabel = UILabel()
    private let loader = RemoteImageLoader()

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear

        cardControl.backgroundColor = XTimelinePalette.linkCardFallback
        cardControl.applyContinuousCorners(12)
        cardControl.clipsToBounds = true
        cardControl.layer.borderWidth = 0.5
        cardControl.layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: traitCollection).cgColor
        cardControl.addTarget(self, action: #selector(didTapCard), for: .touchUpInside)
        cardControl.translatesAutoresizingMaskIntoConstraints = false
        addSubview(cardControl)

        thumbImageView.contentMode = .scaleAspectFill
        thumbImageView.clipsToBounds = true
        thumbImageView.isUserInteractionEnabled = false
        thumbImageView.translatesAutoresizingMaskIntoConstraints = false
        cardControl.addSubview(thumbImageView)

        titlePill.backgroundColor = UIColor.black.withAlphaComponent(0.74)
        titlePill.applyContinuousCorners(6)
        titlePill.isUserInteractionEnabled = false
        titlePill.translatesAutoresizingMaskIntoConstraints = false
        cardControl.addSubview(titlePill)

        titleLabel.font = .systemFont(ofSize: 13, weight: .medium)
        titleLabel.textColor = .white
        titleLabel.numberOfLines = 1
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        titlePill.addSubview(titleLabel)

        domainLabel.font = .systemFont(ofSize: 13, weight: .regular)
        domainLabel.textColor = XTimelinePalette.textSecondary
        domainLabel.numberOfLines = 1
        domainLabel.lineBreakMode = .byTruncatingTail
        domainLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(domainLabel)

        let cardHeight = cardControl.heightAnchor.constraint(equalToConstant: 174)
        cardHeight.priority = .defaultHigh

        NSLayoutConstraint.activate([
            cardControl.topAnchor.constraint(equalTo: topAnchor),
            cardControl.leadingAnchor.constraint(equalTo: leadingAnchor),
            cardControl.trailingAnchor.constraint(equalTo: trailingAnchor),
            cardHeight,

            thumbImageView.topAnchor.constraint(equalTo: cardControl.topAnchor),
            thumbImageView.leadingAnchor.constraint(equalTo: cardControl.leadingAnchor),
            thumbImageView.trailingAnchor.constraint(equalTo: cardControl.trailingAnchor),
            thumbImageView.bottomAnchor.constraint(equalTo: cardControl.bottomAnchor),

            titlePill.leadingAnchor.constraint(equalTo: cardControl.leadingAnchor, constant: 10),
            titlePill.trailingAnchor.constraint(lessThanOrEqualTo: cardControl.trailingAnchor, constant: -10),
            titlePill.bottomAnchor.constraint(equalTo: cardControl.bottomAnchor, constant: -10),

            titleLabel.topAnchor.constraint(equalTo: titlePill.topAnchor, constant: 4),
            titleLabel.bottomAnchor.constraint(equalTo: titlePill.bottomAnchor, constant: -4),
            titleLabel.leadingAnchor.constraint(equalTo: titlePill.leadingAnchor, constant: 8),
            titleLabel.trailingAnchor.constraint(equalTo: titlePill.trailingAnchor, constant: -8),

            domainLabel.topAnchor.constraint(equalTo: cardControl.bottomAnchor, constant: 5),
            domainLabel.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 2),
            domainLabel.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -2),
            domainLabel.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])

        observeUserInterfaceStyleChange { view in
            view.cardControl.layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: view.traitCollection).cgColor
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func reset() {
        loader.cancel()
        thumbImageView.image = nil
        linkURL = nil
    }

    func configure(with card: XTimelineLinkCard?) {
        reset()
        guard let card else {
            isHidden = true
            return
        }
        isHidden = false
        linkURL = card.url
        let displayTitle = !card.title.isEmpty ? card.title : card.description
        titleLabel.text = displayTitle
        titlePill.isHidden = displayTitle.isEmpty
        domainLabel.text = card.domain.isEmpty ? "" : "来自 \(card.domain)"
        domainLabel.isHidden = card.domain.isEmpty
        if let thumbURL = card.thumbURL {
            let scale = max(traitCollection.displayScale, 2.0)
            loader.load(thumbURL, targetPixelSize: CGSize(width: 480 * scale, height: 280 * scale)) { [weak self] image, _ in
                self?.thumbImageView.image = image
            }
        }
    }

    @objc private func didTapCard() {
        guard let linkURL else { return }
        onTap?(linkURL)
    }
}

/// Official X Quoted Tweet inner card (`12pt` rounded, `0.5pt` border, `18pt` avatar + header + text + optional thumb).
@MainActor
final class XTimelineQuotedCardView: UIControl {
    var onTapQuoted: (() -> Void)?

    private let stack = UIStackView()
    private let avatarView = AvatarBadgeView()
    private let nameLabel = UILabel()
    private let verifiedView = UIImageView()
    private let metaLabel = UILabel()
    private let textLabel = UILabel()
    private let thumbView = UIImageView()
    private let thumbPlayBadge = UIImageView()
    private let thumbLoader = RemoteImageLoader()

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = XTimelinePalette.canvas
        applyContinuousCorners(12)
        clipsToBounds = true
        layer.borderWidth = 0.5
        layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: traitCollection).cgColor
        addTarget(self, action: #selector(didTap), for: .touchUpInside)

        avatarView.isUserInteractionEnabled = false
        avatarView.translatesAutoresizingMaskIntoConstraints = false
        avatarView.widthAnchor.constraint(equalToConstant: 18).isActive = true
        avatarView.heightAnchor.constraint(equalToConstant: 18).isActive = true

        nameLabel.font = .systemFont(ofSize: 14, weight: .bold)
        nameLabel.textColor = XTimelinePalette.textPrimary
        nameLabel.lineBreakMode = .byTruncatingTail
        nameLabel.setContentHuggingPriority(.required, for: .horizontal)
        nameLabel.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)

        verifiedView.contentMode = .scaleAspectFit
        verifiedView.image = UIImage(
            systemName: "checkmark.seal.fill",
            withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold)
        )
        verifiedView.setContentHuggingPriority(.required, for: .horizontal)
        verifiedView.setContentCompressionResistancePriority(.required, for: .horizontal)
        verifiedView.isHidden = true

        metaLabel.font = .systemFont(ofSize: 13.5, weight: .regular)
        metaLabel.textColor = XTimelinePalette.textSecondary
        metaLabel.lineBreakMode = .byTruncatingTail
        metaLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        let headerRow = UIStackView(arrangedSubviews: [avatarView, nameLabel, verifiedView, metaLabel, UIView()])
        headerRow.axis = .horizontal
        headerRow.alignment = .center
        headerRow.spacing = 4
        headerRow.isUserInteractionEnabled = false

        textLabel.font = .systemFont(ofSize: 14, weight: .regular)
        textLabel.textColor = XTimelinePalette.textPrimary
        textLabel.numberOfLines = 4
        textLabel.lineBreakMode = .byTruncatingTail
        textLabel.isUserInteractionEnabled = false

        thumbView.contentMode = .scaleAspectFill
        thumbView.clipsToBounds = true
        thumbView.applyContinuousCorners(8)
        thumbView.backgroundColor = XTimelinePalette.mediaPlaceholder
        thumbView.isUserInteractionEnabled = false
        thumbView.isHidden = true
        thumbView.translatesAutoresizingMaskIntoConstraints = false
        let thumbH = thumbView.heightAnchor.constraint(equalToConstant: 144)
        thumbH.priority = .defaultHigh
        thumbH.isActive = true

        thumbPlayBadge.image = UIImage(
            systemName: "play.circle.fill",
            withConfiguration: UIImage.SymbolConfiguration(pointSize: 32, weight: .medium)
        )
        thumbPlayBadge.tintColor = UIColor.white.withAlphaComponent(0.92)
        thumbPlayBadge.isHidden = true
        thumbPlayBadge.translatesAutoresizingMaskIntoConstraints = false
        thumbView.addSubview(thumbPlayBadge)
        NSLayoutConstraint.activate([
            thumbPlayBadge.centerXAnchor.constraint(equalTo: thumbView.centerXAnchor),
            thumbPlayBadge.centerYAnchor.constraint(equalTo: thumbView.centerYAnchor),
        ])

        stack.axis = .vertical
        stack.alignment = .fill
        stack.spacing = 6
        stack.isUserInteractionEnabled = false
        stack.addArrangedSubview(headerRow)
        stack.addArrangedSubview(textLabel)
        stack.addArrangedSubview(thumbView)
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor, constant: 10),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 10),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -10),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -10),
        ])

        observeUserInterfaceStyleChange { view in
            view.layer.borderColor = XTimelinePalette.cardBorder.resolvedColor(with: view.traitCollection).cgColor
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func reset() {
        thumbLoader.cancel()
        thumbView.image = nil
        avatarView.prepareForReuse()
    }

    func configure(with quoted: XTimelineQuotedPost?, source: ModeID) {
        reset()
        guard let quoted else {
            isHidden = true
            return
        }
        isHidden = false
        let mood = CoreMediaRepository.mood(seed: source.rawValue + "/" + quoted.id)
        avatarView.configure(
            name: quoted.authorName,
            mood: mood,
            fontSize: 9,
            avatarURL: quoted.authorAvatarURL,
            square: quoted.authorAvatarSquare
        )
        nameLabel.text = quoted.authorName
        if let vColor = XTimelinePalette.verifiedColor(for: quoted.authorVerified) {
            verifiedView.isHidden = false
            verifiedView.tintColor = vColor
        } else {
            verifiedView.isHidden = true
        }
        let metaParts = [quoted.authorHandle, quoted.timeText].filter { !$0.isEmpty }
        metaLabel.text = metaParts.joined(separator: " · ")

        let displayText = quoted.text
        textLabel.isHidden = displayText.isEmpty
        if !displayText.isEmpty {
            textLabel.attributedText = XTimelineTextFormatter.attributed(
                displayText,
                font: .systemFont(ofSize: 14, weight: .regular),
                lineSpacing: 2.5
            )
        }

        if let posterURL = quoted.posterURL {
            thumbView.isHidden = false
            thumbPlayBadge.isHidden = !quoted.playable
            let scale = max(traitCollection.displayScale, 2.0)
            thumbLoader.load(posterURL, targetPixelSize: CGSize(width: 400 * scale, height: 240 * scale)) { [weak self] image, _ in
                self?.thumbView.image = image
            }
        } else {
            thumbView.isHidden = true
            thumbPlayBadge.isHidden = true
        }
    }

    @objc private func didTap() {
        onTapQuoted?()
    }
}

/// Compact X engagement action button (icon + tabular count) with forgiving touch target.
@MainActor
final class XTimelineActionButton: UIButton {
    private let iconView = UIImageView()
    private let countLabel = UILabel()
    private let row = UIStackView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        iconView.contentMode = .scaleAspectFit
        iconView.isUserInteractionEnabled = false
        iconView.translatesAutoresizingMaskIntoConstraints = false
        iconView.widthAnchor.constraint(equalToConstant: 17).isActive = true
        iconView.heightAnchor.constraint(equalToConstant: 17).isActive = true

        countLabel.font = Theme.Font.tabularMeta(size: 12.5, weight: .regular)
        countLabel.isUserInteractionEnabled = false

        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 4
        row.isUserInteractionEnabled = false
        row.addArrangedSubview(iconView)
        row.addArrangedSubview(countLabel)
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(row)

        NSLayoutConstraint.activate([
            heightAnchor.constraint(equalToConstant: 28),
            row.leadingAnchor.constraint(equalTo: leadingAnchor),
            row.trailingAnchor.constraint(equalTo: trailingAnchor),
            row.centerYAnchor.constraint(equalTo: centerYAnchor),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        bounds.insetBy(dx: -8, dy: -8).contains(point)
    }

    func configure(symbol: String, tint: UIColor, text: String = "", accessibilityLabel: String) {
        let cfg = UIImage.SymbolConfiguration(pointSize: 15, weight: .regular)
        iconView.image = UIImage(systemName: symbol, withConfiguration: cfg)
        iconView.tintColor = tint
        countLabel.text = text
        countLabel.textColor = tint
        countLabel.isHidden = text.isEmpty
        self.accessibilityLabel = accessibilityLabel
        self.accessibilityValue = text.isEmpty ? nil : text
    }
}

/// Full-width 2-tab underlined switcher (`为你推荐` | `正在关注`) matching Official X Mobile.
@MainActor
final class XTimelineTabSwitcherCell: UICollectionViewCell {
    static let reuseId = "XTimelineTabSwitcherCell"

    private let stack = UIStackView()
    private let hairline = UIView()
    private var tabButtons: [UIButton] = []
    private var indicators: [UIView] = []
    private var options: [FilterOptionItem] = []
    private var onSelect: ((String) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = XTimelinePalette.canvas
        contentView.backgroundColor = XTimelinePalette.canvas

        stack.axis = .horizontal
        stack.distribution = .fillEqually
        stack.alignment = .fill
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)

        hairline.backgroundColor = XTimelinePalette.hairline
        hairline.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(hairline)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor),
            stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

            hairline.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            hairline.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.5),
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(options: [FilterOptionItem], selectedValue: String, onSelect: @escaping (String) -> Void) {
        self.options = options
        self.onSelect = onSelect
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        tabButtons.removeAll()
        indicators.removeAll()

        for (index, opt) in options.enumerated() {
            let isSelected = opt.value == selectedValue || (selectedValue.isEmpty && index == 0)
            let container = UIView()
            let button = UIButton(type: .system)
            button.tag = index
            button.titleLabel?.font = .systemFont(ofSize: 15, weight: isSelected ? .bold : .medium)
            button.setTitle(opt.label, for: .normal)
            button.setTitleColor(isSelected ? XTimelinePalette.textPrimary : XTimelinePalette.textSecondary, for: .normal)
            button.addTarget(self, action: #selector(didTapTab(_:)), for: .touchUpInside)
            button.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(button)

            let indicator = UIView()
            indicator.backgroundColor = XTimelinePalette.xBlue
            indicator.layer.cornerRadius = 1.5
            indicator.isHidden = !isSelected
            indicator.translatesAutoresizingMaskIntoConstraints = false
            container.addSubview(indicator)

            NSLayoutConstraint.activate([
                button.topAnchor.constraint(equalTo: container.topAnchor),
                button.leadingAnchor.constraint(equalTo: container.leadingAnchor),
                button.trailingAnchor.constraint(equalTo: container.trailingAnchor),
                button.bottomAnchor.constraint(equalTo: container.bottomAnchor),

                indicator.centerXAnchor.constraint(equalTo: container.centerXAnchor),
                indicator.bottomAnchor.constraint(equalTo: container.bottomAnchor),
                indicator.widthAnchor.constraint(equalToConstant: 60),
                indicator.heightAnchor.constraint(equalToConstant: 3),
            ])
            tabButtons.append(button)
            indicators.append(indicator)
            stack.addArrangedSubview(container)
        }
    }

    @objc private func didTapTab(_ sender: UIButton) {
        guard options.indices.contains(sender.tag) else { return }
        onSelect?(options[sender.tag].value)
    }
}

/// Official X / Twitter mobile single-column timeline post cell.
@MainActor
final class XTimelinePostCell: UICollectionViewCell {
    static let reuseId = "XTimelinePostCell"

    var onTapAuthor: (() -> Void)?
    var onTapReply: (() -> Void)?
    var onTapRepost: (() -> Void)?
    var onTapLike: (() -> Void)?
    var onTapBookmark: (() -> Void)?
    var onTapShare: ((UIView) -> Void)?
    var onTapImage: ((Int, [URL]) -> Void)?
    var onTapVideo: (() -> Void)?
    var onTapLink: ((URL) -> Void)?
    var onTapQuoted: ((XTimelineQuotedPost) -> Void)?

    private var currentModel: XTimelinePostModel?

    private let outerStack = UIStackView()
    private let socialContextRow = UIView()
    private let socialContextIcon = UIImageView()
    private let socialContextLabel = UILabel()

    private let mainRow = UIView()
    private let avatarButton = UIControl()
    private let avatarView = AvatarBadgeView()

    private let rightColumn = UIStackView()
    private let headerRow = UIStackView()
    private let nameLabel = UILabel()
    private let verifiedView = UIImageView()
    private let handleTimeLabel = UILabel()
    private let moreButton = UIButton(type: .system)

    private let bodyLabel = CommentBodyLabel()
    private let translationBox = UIStackView()
    private let translationAttrLabel = UILabel()
    private let translationTextLabel = UILabel()

    private let mediaGrid = XTimelineMediaGridView()
    private let linkCardView = XTimelineLinkCardView()
    private let quotedCardView = XTimelineQuotedCardView()

    private let actionsBar = UIStackView()
    private let replyButton = XTimelineActionButton()
    private let repostButton = XTimelineActionButton()
    private let likeButton = XTimelineActionButton()
    private let viewsButton = XTimelineActionButton()
    private let bookmarkButton = XTimelineActionButton()
    private let shareButton = XTimelineActionButton()

    private let hairline = UIView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        setup()
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func prepareForReuse() {
        super.prepareForReuse()
        avatarView.prepareForReuse()
        mediaGrid.reset()
        linkCardView.reset()
        quotedCardView.reset()
        onTapAuthor = nil
        onTapReply = nil
        onTapRepost = nil
        onTapLike = nil
        onTapBookmark = nil
        onTapShare = nil
        onTapImage = nil
        onTapVideo = nil
        onTapLink = nil
        onTapQuoted = nil
    }

    override var isHighlighted: Bool {
        didSet {
            contentView.backgroundColor = isHighlighted ? XTimelinePalette.highlightFill : XTimelinePalette.canvas
        }
    }

    private func setup() {
        backgroundColor = XTimelinePalette.canvas
        contentView.backgroundColor = XTimelinePalette.canvas

        outerStack.axis = .vertical
        outerStack.alignment = .fill
        outerStack.spacing = 4
        outerStack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(outerStack)

        // Optional reposted / pinned context row (icon right-aligned in 40pt avatar gutter)
        socialContextRow.isHidden = true
        socialContextIcon.contentMode = .scaleAspectFit
        socialContextIcon.tintColor = XTimelinePalette.textSecondary
        socialContextIcon.translatesAutoresizingMaskIntoConstraints = false
        socialContextLabel.font = .systemFont(ofSize: 12.5, weight: .semibold)
        socialContextLabel.textColor = XTimelinePalette.textSecondary
        socialContextLabel.lineBreakMode = .byTruncatingTail
        socialContextLabel.translatesAutoresizingMaskIntoConstraints = false
        socialContextRow.addSubview(socialContextIcon)
        socialContextRow.addSubview(socialContextLabel)
        NSLayoutConstraint.activate([
            socialContextRow.heightAnchor.constraint(equalToConstant: 18),
            socialContextIcon.trailingAnchor.constraint(equalTo: socialContextRow.leadingAnchor, constant: 40),
            socialContextIcon.centerYAnchor.constraint(equalTo: socialContextRow.centerYAnchor),
            socialContextIcon.widthAnchor.constraint(equalToConstant: 13),
            socialContextIcon.heightAnchor.constraint(equalToConstant: 13),
            socialContextLabel.leadingAnchor.constraint(equalTo: socialContextRow.leadingAnchor, constant: 50),
            socialContextLabel.trailingAnchor.constraint(equalTo: socialContextRow.trailingAnchor),
            socialContextLabel.centerYAnchor.constraint(equalTo: socialContextRow.centerYAnchor),
        ])
        outerStack.addArrangedSubview(socialContextRow)

        // Main row: 40pt left avatar + 10pt gap + right stack
        avatarButton.addTarget(self, action: #selector(didTapAuthor), for: .touchUpInside)
        avatarButton.translatesAutoresizingMaskIntoConstraints = false
        avatarView.isUserInteractionEnabled = false
        avatarView.translatesAutoresizingMaskIntoConstraints = false
        avatarButton.addSubview(avatarView)
        mainRow.addSubview(avatarButton)

        rightColumn.axis = .vertical
        rightColumn.alignment = .fill
        rightColumn.spacing = 8
        rightColumn.translatesAutoresizingMaskIntoConstraints = false
        mainRow.addSubview(rightColumn)

        // Header row: Bold Name + Verified + @handle · 38分钟 + trailing more
        nameLabel.font = .systemFont(ofSize: 15, weight: .bold)
        nameLabel.textColor = XTimelinePalette.textPrimary
        nameLabel.lineBreakMode = .byTruncatingTail
        nameLabel.setContentHuggingPriority(.required, for: .horizontal)
        nameLabel.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)

        verifiedView.contentMode = .scaleAspectFit
        verifiedView.image = UIImage(
            systemName: "checkmark.seal.fill",
            withConfiguration: UIImage.SymbolConfiguration(pointSize: 13.5, weight: .semibold)
        )
        verifiedView.setContentHuggingPriority(.required, for: .horizontal)
        verifiedView.setContentCompressionResistancePriority(.required, for: .horizontal)
        verifiedView.isHidden = true

        handleTimeLabel.font = .systemFont(ofSize: 14.5, weight: .regular)
        handleTimeLabel.textColor = XTimelinePalette.textSecondary
        handleTimeLabel.lineBreakMode = .byTruncatingTail
        handleTimeLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        let moreCfg = UIImage.SymbolConfiguration(pointSize: 14, weight: .regular)
        moreButton.setImage(UIImage(systemName: "ellipsis", withConfiguration: moreCfg), for: .normal)
        moreButton.tintColor = XTimelinePalette.textSecondary
        moreButton.setContentHuggingPriority(.required, for: .horizontal)
        moreButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        moreButton.accessibilityLabel = "更多"
        moreButton.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.onTapShare?(self.moreButton)
        }, for: .touchUpInside)

        let headerSpacer = UIView()
        headerSpacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        headerRow.axis = .horizontal
        headerRow.alignment = .center
        headerRow.spacing = 4
        headerRow.addArrangedSubview(nameLabel)
        headerRow.addArrangedSubview(verifiedView)
        headerRow.addArrangedSubview(handleTimeLabel)
        headerRow.addArrangedSubview(headerSpacer)
        headerRow.addArrangedSubview(moreButton)
        rightColumn.addArrangedSubview(headerRow)
        rightColumn.setCustomSpacing(3, after: headerRow)

        // Tweet body text
        bodyLabel.numberOfLines = 12
        bodyLabel.isUserInteractionEnabled = true
        let bodyTap = UITapGestureRecognizer(target: self, action: #selector(didTapBody(_:)))
        bodyTap.cancelsTouchesInView = false
        bodyLabel.addGestureRecognizer(bodyTap)
        rightColumn.addArrangedSubview(bodyLabel)

        // Optional inline translation block
        translationBox.axis = .vertical
        translationBox.alignment = .fill
        translationBox.spacing = 3
        translationBox.isHidden = true
        translationAttrLabel.font = .systemFont(ofSize: 12, weight: .medium)
        translationAttrLabel.textColor = XTimelinePalette.textSecondary
        translationTextLabel.font = .systemFont(ofSize: 14.5, weight: .regular)
        translationTextLabel.textColor = XTimelinePalette.textPrimary
        translationTextLabel.numberOfLines = 6
        translationBox.addArrangedSubview(translationAttrLabel)
        translationBox.addArrangedSubview(translationTextLabel)
        rightColumn.addArrangedSubview(translationBox)

        // Media grid
        mediaGrid.isHidden = true
        mediaGrid.onTapImage = { [weak self] idx, urls in self?.onTapImage?(idx, urls) }
        mediaGrid.onTapVideo = { [weak self] in self?.onTapVideo?() }
        rightColumn.addArrangedSubview(mediaGrid)

        // Link card
        linkCardView.isHidden = true
        linkCardView.onTap = { [weak self] url in self?.onTapLink?(url) }
        rightColumn.addArrangedSubview(linkCardView)

        // Quoted tweet card
        quotedCardView.isHidden = true
        quotedCardView.onTapQuoted = { [weak self] in
            guard let quoted = self?.currentModel?.quoted else { return }
            self?.onTapQuoted?(quoted)
        }
        rightColumn.addArrangedSubview(quotedCardView)

        // 6-icon X bottom engagement bar
        replyButton.addAction(UIAction { [weak self] _ in self?.onTapReply?() }, for: .touchUpInside)
        repostButton.addAction(UIAction { [weak self] _ in self?.onTapRepost?() }, for: .touchUpInside)
        likeButton.addAction(UIAction { [weak self] _ in self?.onTapLike?() }, for: .touchUpInside)
        viewsButton.isUserInteractionEnabled = false
        bookmarkButton.addAction(UIAction { [weak self] _ in self?.onTapBookmark?() }, for: .touchUpInside)
        shareButton.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.onTapShare?(self.shareButton)
        }, for: .touchUpInside)

        actionsBar.axis = .horizontal
        actionsBar.alignment = .center
        actionsBar.distribution = .equalSpacing
        for btn in [replyButton, repostButton, likeButton, viewsButton, bookmarkButton, shareButton] {
            actionsBar.addArrangedSubview(btn)
        }
        rightColumn.addArrangedSubview(actionsBar)

        outerStack.addArrangedSubview(mainRow)

        hairline.backgroundColor = XTimelinePalette.hairline
        hairline.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(hairline)

        NSLayoutConstraint.activate([
            outerStack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 12),
            outerStack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 16),
            outerStack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),

            avatarButton.topAnchor.constraint(equalTo: mainRow.topAnchor),
            avatarButton.leadingAnchor.constraint(equalTo: mainRow.leadingAnchor),
            avatarButton.widthAnchor.constraint(equalToConstant: 40),
            avatarButton.heightAnchor.constraint(equalToConstant: 40),

            avatarView.topAnchor.constraint(equalTo: avatarButton.topAnchor),
            avatarView.leadingAnchor.constraint(equalTo: avatarButton.leadingAnchor),
            avatarView.trailingAnchor.constraint(equalTo: avatarButton.trailingAnchor),
            avatarView.bottomAnchor.constraint(equalTo: avatarButton.bottomAnchor),

            rightColumn.topAnchor.constraint(equalTo: mainRow.topAnchor),
            rightColumn.leadingAnchor.constraint(equalTo: avatarButton.trailingAnchor, constant: 10),
            rightColumn.trailingAnchor.constraint(equalTo: mainRow.trailingAnchor),
            rightColumn.bottomAnchor.constraint(equalTo: mainRow.bottomAnchor),
            mainRow.bottomAnchor.constraint(greaterThanOrEqualTo: avatarButton.bottomAnchor),

            hairline.topAnchor.constraint(equalTo: outerStack.bottomAnchor, constant: 10),
            hairline.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            hairline.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.5),
        ])
    }

    @objc private func didTapAuthor() {
        onTapAuthor?()
    }

    @objc private func didTapBody(_ tap: UITapGestureRecognizer) {
        if let url = bodyLabel.link(at: tap.location(in: bodyLabel)) {
            onTapLink?(url)
        }
    }

    func configure(with card: MediaCard) {
        let model = XTimelinePostModel(card: card)
        currentModel = model

        if !model.repostedBy.isEmpty {
            socialContextRow.isHidden = false
            socialContextIcon.image = UIImage(systemName: "arrow.2.squarepath", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11.5, weight: .semibold))
            socialContextLabel.text = "\(model.repostedBy) 已转帖"
        } else if model.pinned {
            socialContextRow.isHidden = false
            socialContextIcon.image = UIImage(systemName: "pin.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .semibold))
            socialContextLabel.text = "已置顶"
        } else {
            socialContextRow.isHidden = true
        }

        avatarView.configure(
            name: model.authorName,
            mood: card.artworkMood,
            fontSize: 15,
            avatarURL: card.authorAvatarURL,
            square: model.authorAvatarSquare
        )

        nameLabel.text = model.authorName
        if let vColor = XTimelinePalette.verifiedColor(for: model.authorVerified) {
            verifiedView.isHidden = false
            verifiedView.tintColor = vColor
        } else {
            verifiedView.isHidden = true
        }
        let metaParts = [model.authorHandle, model.compactTimeText].filter { !$0.isEmpty }
        handleTimeLabel.text = metaParts.joined(separator: " · ")

        bodyLabel.isHidden = model.bodyText.isEmpty
        if !model.bodyText.isEmpty {
            bodyLabel.attributedText = XTimelineTextFormatter.attributed(
                model.bodyText,
                font: .systemFont(ofSize: 15, weight: .regular),
                lineSpacing: 3.5
            )
        }

        if let tr = model.translation {
            translationBox.isHidden = false
            translationAttrLabel.text = tr.attribution
            translationTextLabel.attributedText = XTimelineTextFormatter.attributed(
                tr.text,
                font: .systemFont(ofSize: 14.5, weight: .regular),
                lineSpacing: 3
            )
        } else {
            translationBox.isHidden = true
        }

        mediaGrid.configure(
            items: model.media,
            aspect: model.mediaAspect,
            playable: model.playable,
            videoBadge: model.videoBadge
        )
        linkCardView.configure(with: model.linkCard)
        quotedCardView.configure(with: model.quoted, source: card.source)

        replyButton.configure(
            symbol: "bubble.left",
            tint: XTimelinePalette.textSecondary,
            text: XTimelinePostModel.formatCount(model.replyCount),
            accessibilityLabel: "回复"
        )
        repostButton.configure(
            symbol: "arrow.2.squarepath",
            tint: model.reposted ? XTimelinePalette.repostGreen : XTimelinePalette.textSecondary,
            text: XTimelinePostModel.formatCount(model.repostCount),
            accessibilityLabel: model.reposted ? "取消转帖" : "转帖"
        )
        likeButton.configure(
            symbol: model.liked ? "heart.fill" : "heart",
            tint: model.liked ? XTimelinePalette.likePink : XTimelinePalette.textSecondary,
            text: XTimelinePostModel.formatCount(model.likeCount),
            accessibilityLabel: model.liked ? "取消喜欢" : "喜欢"
        )
        viewsButton.configure(
            symbol: "chart.bar",
            tint: XTimelinePalette.textSecondary,
            text: model.viewCountText,
            accessibilityLabel: "查看次数"
        )
        bookmarkButton.configure(
            symbol: model.collected ? "bookmark.fill" : "bookmark",
            tint: model.collected ? XTimelinePalette.xBlue : XTimelinePalette.textSecondary,
            accessibilityLabel: model.collected ? "取消书签" : "书签"
        )
        shareButton.configure(
            symbol: "square.and.arrow.up",
            tint: XTimelinePalette.textSecondary,
            accessibilityLabel: "分享"
        )
    }
}
