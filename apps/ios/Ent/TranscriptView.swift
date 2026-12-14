import SwiftUI
import UIKit
import EntKit

struct TranscriptView: UIViewControllerRepresentable {
    let model: SessionModel
    let jumpRequest: Int
    let onStuckChange: (Bool) -> Void
    let onInspect: (ToolCall) -> Void
    let onImage: (SessionImage) -> Void
    let onOpenURL: (URL) -> Void

    func makeUIViewController(context: Context) -> TranscriptViewController {
        let controller = TranscriptViewController()
        controller.jumpRequest = jumpRequest
        return controller
    }

    func updateUIViewController(_ controller: TranscriptViewController, context: Context) {
        let model = model
        controller.onStuckChange = onStuckChange
        controller.onInspect = onInspect
        controller.onImage = onImage
        controller.onOpenURL = onOpenURL
        controller.onLoadEarlier = { [weak model] in model?.loadEarlier() }
        controller.update(items: model.items, earlier: model.log.earlierAvailable, loadingEarlier: model.loadingEarlier)
        if controller.jumpRequest != jumpRequest {
            controller.jumpRequest = jumpRequest
            DispatchQueue.main.async { controller.scrollToBottom(animated: true) }
        }
    }
}

final class TranscriptViewController: UIViewController, UICollectionViewDelegate, UITextViewDelegate {
    enum Row: Hashable {
        case earlier
        case item(String)
    }

    var onStuckChange: ((Bool) -> Void)?
    var onInspect: ((ToolCall) -> Void)?
    var onImage: ((SessionImage) -> Void)?
    var onOpenURL: ((URL) -> Void)?
    var onLoadEarlier: (() -> Void)?
    var jumpRequest = 0

    private var collectionView: UICollectionView!
    private var dataSource: UICollectionViewDiffableDataSource<Int, Row>!
    private var items: [String: TranscriptItem] = [:]
    private var order: [String] = []
    private var renderings: [String: (item: TranscriptItem, text: NSAttributedString)] = [:]
    private var expanded: Set<String> = []
    private var earlier = false
    private var loadingEarlier = false
    private var generation = 0
    private var hasContent = false
    private var lastHeight: CGFloat = 0
    private var latest: (items: [TranscriptItem], earlier: Bool, loading: Bool) = ([], false, false)
    private var stuck = true {
        didSet {
            guard stuck != oldValue else { return }
            let value = stuck
            DispatchQueue.main.async { [weak self] in
                self?.onStuckChange?(value)
            }
        }
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        var configuration = UICollectionLayoutListConfiguration(appearance: .plain)
        configuration.showsSeparators = false
        configuration.backgroundColor = .systemBackground
        let layout = UICollectionViewCompositionalLayout.list(using: configuration)
        collectionView = UICollectionView(frame: view.bounds, collectionViewLayout: layout)
        collectionView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        collectionView.keyboardDismissMode = .interactive
        collectionView.alwaysBounceVertical = true
        collectionView.delegate = self
        collectionView.selfSizingInvalidation = .enabledIncludingConstraints
        collectionView.accessibilityIdentifier = "transcript"
        view.addSubview(collectionView)

        let earlierCell = UICollectionView.CellRegistration<EarlierCell, Bool> { cell, _, loading in
            cell.configure(loading: loading)
        }
        let userCell = UICollectionView.CellRegistration<UserCell, String> { [weak self] cell, _, id in
            guard let self, let item = self.items[id] else { return }
            cell.configure(item: item, text: self.text(for: item), onImage: { [weak self] in self?.onImage?($0) })
        }
        let assistantCell = UICollectionView.CellRegistration<AssistantCell, String> { [weak self] cell, _, id in
            guard let self, let item = self.items[id] else { return }
            cell.configure(text: self.text(for: item), delegate: self)
        }
        let noticeCell = UICollectionView.CellRegistration<NoticeCell, String> { [weak self] cell, _, id in
            guard let self, let item = self.items[id], case .notice(let text) = item.content else { return }
            cell.configure(text: text)
        }
        let toolCell = UICollectionView.CellRegistration<ToolGroupCell, String> { [weak self] cell, _, id in
            guard let self, let item = self.items[id] else { return }
            cell.configure(calls: item.tools, expanded: self.expanded.contains(id), onInspect: { [weak self] in self?.onInspect?($0) })
        }

        dataSource = UICollectionViewDiffableDataSource<Int, Row>(collectionView: collectionView) { [weak self] collectionView, indexPath, row in
            switch row {
            case .earlier:
                return collectionView.dequeueConfiguredReusableCell(using: earlierCell, for: indexPath, item: self?.loadingEarlier ?? false)
            case .item(let id):
                switch self?.items[id]?.content {
                case .user?:
                    return collectionView.dequeueConfiguredReusableCell(using: userCell, for: indexPath, item: id)
                case .assistant?:
                    return collectionView.dequeueConfiguredReusableCell(using: assistantCell, for: indexPath, item: id)
                case .tools?:
                    return collectionView.dequeueConfiguredReusableCell(using: toolCell, for: indexPath, item: id)
                default:
                    return collectionView.dequeueConfiguredReusableCell(using: noticeCell, for: indexPath, item: id)
                }
            }
        }

        registerForTraitChanges([UITraitPreferredContentSizeCategory.self]) { (controller: TranscriptViewController, _: UITraitCollection) in
            controller.renderings.removeAll()
            controller.render(controller.latest.items, earlier: controller.latest.earlier, loadingEarlier: controller.latest.loading, reconfigureAll: true)
        }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        let height = collectionView.bounds.height - collectionView.adjustedContentInset.bottom
        if abs(height - lastHeight) > 0.5 {
            lastHeight = height
            if stuck && hasContent { scrollToBottom(animated: false) }
        }
    }

    private func text(for item: TranscriptItem) -> NSAttributedString {
        if let cached = renderings[item.id], cached.item == item { return cached.text }
        let text = TranscriptRenderer.render(item, category: traitCollection.preferredContentSizeCategory)
        renderings[item.id] = (item, text)
        return text
    }

    func update(items newItems: [TranscriptItem], earlier: Bool, loadingEarlier: Bool) {
        loadViewIfNeeded()
        let unchanged = latest.earlier == earlier && latest.loading == loadingEarlier && latest.items == newItems
        if unchanged && hasContent { return }
        latest = (newItems, earlier, loadingEarlier)
        render(newItems, earlier: earlier, loadingEarlier: loadingEarlier, reconfigureAll: false)
    }

    private func render(_ newItems: [TranscriptItem], earlier: Bool, loadingEarlier: Bool, reconfigureAll: Bool) {
        generation += 1
        let current = generation
        let category = traitCollection.preferredContentSizeCategory
        let needed = newItems.filter { item in
            guard TranscriptRenderer.needsText(item) else { return false }
            guard let cached = renderings[item.id] else { return true }
            return cached.item != item
        }
        if needed.isEmpty {
            apply(newItems, earlier: earlier, loadingEarlier: loadingEarlier, reconfigureAll: reconfigureAll)
            return
        }
        Task.detached(priority: .userInitiated) {
            nonisolated(unsafe) let rendered = needed.map { ($0, TranscriptRenderer.render($0, category: category)) }
            await MainActor.run { [weak self] in
                guard let self else { return }
                for (item, text) in rendered where category == self.traitCollection.preferredContentSizeCategory {
                    self.renderings[item.id] = (item, text)
                }
                guard current == self.generation else { return }
                self.apply(newItems, earlier: earlier, loadingEarlier: loadingEarlier, reconfigureAll: reconfigureAll)
            }
        }
    }

    private func apply(_ newItems: [TranscriptItem], earlier: Bool, loadingEarlier: Bool, reconfigureAll: Bool) {
        let previous = items
        let previousFirst = order.first
        let previousLoading = self.loadingEarlier
        let hadEarlierRow = self.earlier
        var seen = Set<String>()
        var nextOrder: [String] = []
        var nextItems: [String: TranscriptItem] = [:]
        for item in newItems where seen.insert(item.id).inserted {
            nextOrder.append(item.id)
            nextItems[item.id] = item
        }
        items = nextItems
        order = nextOrder
        self.earlier = earlier
        self.loadingEarlier = loadingEarlier
        let live = Set(nextOrder)
        renderings = renderings.filter { live.contains($0.key) }
        expanded = expanded.intersection(live)

        var snapshot = NSDiffableDataSourceSnapshot<Int, Row>()
        snapshot.appendSections([0])
        if earlier { snapshot.appendItems([.earlier]) }
        snapshot.appendItems(nextOrder.map { Row.item($0) })
        var reconfigure = nextOrder.filter { id in
            guard let old = previous[id] else { return false }
            return reconfigureAll || old != nextItems[id]
        }.map { Row.item($0) }
        if earlier && hadEarlierRow && previousLoading != loadingEarlier { reconfigure.append(.earlier) }
        if !reconfigure.isEmpty { snapshot.reconfigureItems(reconfigure) }

        let first = !hasContent
        hasContent = !nextOrder.isEmpty
        if let previousFirst, !first, nextOrder.first != previousFirst, live.contains(previousFirst) {
            let oldHeight = collectionView.contentSize.height
            let oldOffset = collectionView.contentOffset.y
            dataSource.apply(snapshot, animatingDifferences: false)
            collectionView.layoutIfNeeded()
            collectionView.contentOffset.y = oldOffset + collectionView.contentSize.height - oldHeight
            return
        }
        let follow = stuck
        let animate = !first && view.window != nil && !UIAccessibility.isReduceMotionEnabled
        dataSource.apply(snapshot, animatingDifferences: animate) { [weak self] in
            guard let self, follow else { return }
            self.scrollToBottom(animated: animate)
        }
        if first && hasContent {
            scrollToBottom(animated: false)
            DispatchQueue.main.async { [weak self] in
                guard let self, self.stuck else { return }
                self.scrollToBottom(animated: false)
            }
        }
    }

    func scrollToBottom(animated: Bool) {
        guard isViewLoaded, collectionView.numberOfSections > 0, collectionView.numberOfItems(inSection: 0) > 0 else { return }
        collectionView.layoutIfNeeded()
        let inset = collectionView.adjustedContentInset
        let target = max(-inset.top, collectionView.contentSize.height - collectionView.bounds.height + inset.bottom)
        if abs(collectionView.contentOffset.y - target) > 0.5 {
            collectionView.setContentOffset(CGPoint(x: 0, y: target), animated: animated)
        }
        stuck = true
    }

    func scrollViewDidScroll(_ scrollView: UIScrollView) {
        guard scrollView.isTracking || scrollView.isDragging || scrollView.isDecelerating else { return }
        let distance = scrollView.contentSize.height - scrollView.bounds.height + scrollView.adjustedContentInset.bottom - scrollView.contentOffset.y
        stuck = distance < 80
        if earlier, !loadingEarlier, scrollView.contentOffset.y + scrollView.adjustedContentInset.top < 200 {
            onLoadEarlier?()
        }
    }

    func scrollViewShouldScrollToTop(_ scrollView: UIScrollView) -> Bool {
        stuck = false
        return true
    }

    func collectionView(_ collectionView: UICollectionView, shouldSelectItemAt indexPath: IndexPath) -> Bool {
        switch dataSource.itemIdentifier(for: indexPath) {
        case .earlier?: return !loadingEarlier
        case .item(let id)?:
            if case .tools? = items[id]?.content { return true }
            return false
        case nil: return false
        }
    }

    func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        collectionView.deselectItem(at: indexPath, animated: false)
        switch dataSource.itemIdentifier(for: indexPath) {
        case .earlier?:
            onLoadEarlier?()
        case .item(let id)?:
            if expanded.contains(id) { expanded.remove(id) } else { expanded.insert(id) }
            var snapshot = dataSource.snapshot()
            snapshot.reconfigureItems([.item(id)])
            dataSource.apply(snapshot, animatingDifferences: !UIAccessibility.isReduceMotionEnabled)
            UIImpactFeedbackGenerator(style: .light).impactOccurred()
        case nil:
            break
        }
    }

    func collectionView(_ collectionView: UICollectionView, contextMenuConfigurationForItemsAt indexPaths: [IndexPath], point: CGPoint) -> UIContextMenuConfiguration? {
        guard let indexPath = indexPaths.first, case .item(let id)? = dataSource.itemIdentifier(for: indexPath), let item = items[id] else { return nil }
        let text: String
        switch item.content {
        case .user(let body, _, _): text = body
        case .tools(let calls): text = calls.map { call in call.detail.isEmpty ? call.phrase : call.detail }.joined(separator: "\n")
        default: return nil
        }
        guard !text.isEmpty else { return nil }
        return UIContextMenuConfiguration(identifier: nil, previewProvider: nil) { _ in
            UIMenu(children: [
                UIAction(title: "Copy", image: UIImage(systemName: "doc.on.doc")) { _ in
                    UIPasteboard.general.string = text
                }
            ])
        }
    }

    func textView(_ textView: UITextView, primaryActionFor textItem: UITextItem, defaultAction: UIAction) -> UIAction? {
        guard case .link(let url) = textItem.content else { return defaultAction }
        return UIAction { [weak self] _ in self?.onOpenURL?(url) }
    }
}

enum TranscriptRenderer {
    static func needsText(_ item: TranscriptItem) -> Bool {
        switch item.content {
        case .assistant, .user: true
        default: false
        }
    }

    static func render(_ item: TranscriptItem, category: UIContentSizeCategory) -> NSAttributedString {
        let traits = UITraitCollection(preferredContentSizeCategory: category)
        let body = UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits)
        switch item.content {
        case .assistant(let text):
            return markdown(text, traits: traits)
        case .user(let text, _, _):
            return NSAttributedString(string: text, attributes: [.font: body, .foregroundColor: UIColor.label])
        case .notice(let text):
            return NSAttributedString(string: text, attributes: [.font: UIFont.preferredFont(forTextStyle: .footnote, compatibleWith: traits), .foregroundColor: UIColor.secondaryLabel])
        case .tools:
            return NSAttributedString()
        }
    }

    static func markdown(_ source: String, traits: UITraitCollection) -> NSAttributedString {
        let body = UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits)
        let mono = UIFont.monospacedSystemFont(ofSize: (body.pointSize * 0.86).rounded(), weight: .regular)
        let result = NSMutableAttributedString()
        let spacing = body.pointSize * 0.55
        for (index, block) in Markdown.blocks(source).enumerated() {
            if index > 0 {
                result.append(NSAttributedString(string: "\n", attributes: [.font: body, .paragraphStyle: paragraph(spacingBefore: spacing)]))
            }
            let start = result.length
            switch block {
            case .heading(let level, let text):
                let style: UIFont.TextStyle = level <= 1 ? .title2 : level == 2 ? .title3 : .headline
                result.append(inline(text, base: bold(UIFont.preferredFont(forTextStyle: style, compatibleWith: traits)), mono: mono))
            case .paragraph(let text):
                result.append(inline(text, base: body, mono: mono))
            case .code(_, let text):
                result.append(NSAttributedString(string: text.isEmpty ? " " : text, attributes: [
                    .font: mono,
                    .foregroundColor: UIColor.label,
                    .backgroundColor: UIColor.secondarySystemBackground
                ]))
            case .bullet(let depth, let marker, let text):
                let indent = CGFloat(depth) * 18
                let style = NSMutableParagraphStyle()
                style.firstLineHeadIndent = indent
                style.headIndent = indent + 20
                style.tabStops = [NSTextTab(textAlignment: .left, location: indent + 20)]
                style.paragraphSpacingBefore = 2
                let line = NSMutableAttributedString(string: marker + "\t", attributes: [.font: body, .foregroundColor: UIColor.secondaryLabel])
                line.append(inline(text, base: body, mono: mono))
                line.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: line.length))
                result.append(line)
            case .quote(let text):
                let style = NSMutableParagraphStyle()
                style.firstLineHeadIndent = 12
                style.headIndent = 12
                let quote = NSMutableAttributedString(attributedString: inline(text, base: body, mono: mono, color: .secondaryLabel))
                quote.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: quote.length))
                result.append(quote)
            case .rule:
                result.append(NSAttributedString(string: String(repeating: "─", count: 16), attributes: [.font: body, .foregroundColor: UIColor.tertiaryLabel]))
            case .table(let rows):
                let text = rows.map { $0.joined(separator: "  │  ") }.joined(separator: "\n")
                result.append(NSAttributedString(string: text, attributes: [.font: mono, .foregroundColor: UIColor.label]))
            }
            if case .code = block {
                let style = NSMutableParagraphStyle()
                style.lineBreakMode = .byCharWrapping
                result.addAttribute(.paragraphStyle, value: style, range: NSRange(location: start, length: result.length - start))
            }
        }
        detectLinks(in: result)
        return result
    }

    static func inline(_ text: String, base: UIFont, mono: UIFont, color: UIColor = .label) -> NSAttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        guard let parsed = try? AttributedString(markdown: text, options: options) else {
            return NSAttributedString(string: text, attributes: [.font: base, .foregroundColor: color])
        }
        let output = NSMutableAttributedString()
        for run in parsed.runs {
            let piece = String(parsed[run.range].characters)
            var font = base
            var attributes: [NSAttributedString.Key: Any] = [.foregroundColor: color]
            if let intent = run.inlinePresentationIntent {
                if intent.contains(.code) {
                    font = mono
                    attributes[.backgroundColor] = UIColor.secondarySystemFill
                }
                var symbolic: UIFontDescriptor.SymbolicTraits = []
                if intent.contains(.stronglyEmphasized) { symbolic.insert(.traitBold) }
                if intent.contains(.emphasized) { symbolic.insert(.traitItalic) }
                if !symbolic.isEmpty, let descriptor = font.fontDescriptor.withSymbolicTraits(font.fontDescriptor.symbolicTraits.union(symbolic)) {
                    font = UIFont(descriptor: descriptor, size: font.pointSize)
                }
                if intent.contains(.strikethrough) {
                    attributes[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
                }
            }
            if let link = run.link {
                attributes[.link] = link
            }
            attributes[.font] = font
            output.append(NSAttributedString(string: piece, attributes: attributes))
        }
        return output
    }

    static func bold(_ font: UIFont) -> UIFont {
        guard let descriptor = font.fontDescriptor.withSymbolicTraits(.traitBold) else { return font }
        return UIFont(descriptor: descriptor, size: font.pointSize)
    }

    static func paragraph(spacingBefore: CGFloat) -> NSParagraphStyle {
        let style = NSMutableParagraphStyle()
        style.paragraphSpacingBefore = spacingBefore
        return style
    }

    private static let detector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue)

    static func detectLinks(in text: NSMutableAttributedString) {
        guard let detector, text.length < 200_000 else { return }
        let whole = NSRange(location: 0, length: text.length)
        for match in detector.matches(in: text.string, range: whole) {
            guard let url = match.url, url.scheme == "http" || url.scheme == "https" else { continue }
            if text.attribute(.link, at: match.range.location, effectiveRange: nil) == nil {
                text.addAttribute(.link, value: url, range: match.range)
            }
        }
    }
}

final class AssistantCell: UICollectionViewListCell {
    private let textView = UITextView(usingTextLayoutManager: true)

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundConfiguration = .clear()
        textView.isScrollEnabled = false
        textView.isEditable = false
        textView.isSelectable = true
        textView.backgroundColor = .clear
        textView.textContainerInset = .zero
        textView.textContainer.lineFragmentPadding = 0
        textView.adjustsFontForContentSizeCategory = false
        textView.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(textView)
        NSLayoutConstraint.activate([
            textView.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 6),
            textView.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            textView.leadingAnchor.constraint(equalTo: contentView.readableContentGuide.leadingAnchor),
            textView.trailingAnchor.constraint(equalTo: contentView.readableContentGuide.trailingAnchor)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    func configure(text: NSAttributedString, delegate: UITextViewDelegate) {
        textView.delegate = delegate
        if textView.attributedText != text { textView.attributedText = text }
        accessibilityLabel = nil
        textView.accessibilityLabel = "Claude: " + text.string
    }
}

final class UserCell: UICollectionViewListCell {
    private let bubble = UIView()
    private let label = UILabel()
    private let fromLabel = UILabel()
    private let imagesButton = UIButton(configuration: .gray())
    private let stack = UIStackView()
    private var images: [SessionImage] = []
    private var onImage: ((SessionImage) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundConfiguration = .clear()
        bubble.backgroundColor = UIColor.tintColor.withAlphaComponent(0.14)
        bubble.layer.cornerRadius = 18
        bubble.layer.cornerCurve = .continuous
        label.numberOfLines = 0
        label.adjustsFontForContentSizeCategory = false
        label.translatesAutoresizingMaskIntoConstraints = false
        bubble.addSubview(label)
        NSLayoutConstraint.activate([
            label.topAnchor.constraint(equalTo: bubble.topAnchor, constant: 9),
            label.bottomAnchor.constraint(equalTo: bubble.bottomAnchor, constant: -9),
            label.leadingAnchor.constraint(equalTo: bubble.leadingAnchor, constant: 14),
            label.trailingAnchor.constraint(equalTo: bubble.trailingAnchor, constant: -14)
        ])
        fromLabel.font = UIFont.preferredFont(forTextStyle: .caption1)
        fromLabel.adjustsFontForContentSizeCategory = true
        fromLabel.textColor = .secondaryLabel
        imagesButton.addAction(UIAction { [weak self] _ in
            guard let self, let first = self.images.first else { return }
            self.onImage?(first)
        }, for: .touchUpInside)
        stack.axis = .vertical
        stack.alignment = .trailing
        stack.spacing = 4
        stack.translatesAutoresizingMaskIntoConstraints = false
        stack.addArrangedSubview(fromLabel)
        stack.addArrangedSubview(bubble)
        stack.addArrangedSubview(imagesButton)
        contentView.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 10),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            stack.trailingAnchor.constraint(equalTo: contentView.readableContentGuide.trailingAnchor),
            stack.leadingAnchor.constraint(greaterThanOrEqualTo: contentView.readableContentGuide.leadingAnchor, constant: 44)
        ])
        isAccessibilityElement = true
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    func configure(item: TranscriptItem, text: NSAttributedString, onImage: @escaping (SessionImage) -> Void) {
        guard case .user(let body, let images, let from) = item.content else { return }
        self.images = images
        self.onImage = onImage
        label.attributedText = text
        bubble.isHidden = body.isEmpty
        fromLabel.text = from
        fromLabel.isHidden = from.isEmpty
        imagesButton.isHidden = images.isEmpty
        var configuration = UIButton.Configuration.gray()
        configuration.image = UIImage(systemName: "photo")
        configuration.imagePadding = 6
        configuration.title = images.count == 1 ? "1 image" : "\(images.count) images"
        configuration.buttonSize = .small
        configuration.cornerStyle = .capsule
        imagesButton.configuration = configuration
        accessibilityLabel = (from.isEmpty ? "You" : from) + ": " + body
        accessibilityTraits = images.isEmpty ? .staticText : [.staticText, .button]
    }
}

final class NoticeCell: UICollectionViewListCell {
    private let label = UILabel()

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundConfiguration = .clear()
        label.font = UIFont.preferredFont(forTextStyle: .footnote)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .secondaryLabel
        label.textAlignment = .center
        label.numberOfLines = 0
        label.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(label)
        NSLayoutConstraint.activate([
            label.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 8),
            label.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -8),
            label.leadingAnchor.constraint(equalTo: contentView.readableContentGuide.leadingAnchor),
            label.trailingAnchor.constraint(equalTo: contentView.readableContentGuide.trailingAnchor)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    func configure(text: String) {
        label.text = text
    }
}

final class EarlierCell: UICollectionViewListCell {
    private let label = UILabel()
    private let spinner = UIActivityIndicatorView(style: .medium)

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundConfiguration = .clear()
        label.font = UIFont.preferredFont(forTextStyle: .subheadline)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .tintColor
        label.text = "Show earlier messages"
        let stack = UIStackView(arrangedSubviews: [spinner, label])
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        contentView.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 12),
            stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -12),
            stack.centerXAnchor.constraint(equalTo: contentView.centerXAnchor)
        ])
        isAccessibilityElement = true
        accessibilityTraits = .button
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    func configure(loading: Bool) {
        if loading { spinner.startAnimating() } else { spinner.stopAnimating() }
        spinner.isHidden = !loading
        label.text = loading ? "Loading earlier messages…" : "Show earlier messages"
        accessibilityLabel = label.text
    }
}

final class ToolGroupCell: UICollectionViewListCell {
    private let card = UIView()
    private let icon = UIImageView()
    private let spinner = UIActivityIndicatorView(style: .medium)
    private let title = UILabel()
    private let chevron = UIImageView()
    private let rows = UIStackView()
    private let header = UIStackView()

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundConfiguration = .clear()
        card.backgroundColor = .secondarySystemBackground
        card.layer.cornerRadius = 12
        card.layer.cornerCurve = .continuous
        card.translatesAutoresizingMaskIntoConstraints = false
        icon.tintColor = .secondaryLabel
        icon.contentMode = .scaleAspectFit
        icon.preferredSymbolConfiguration = UIImage.SymbolConfiguration(textStyle: .footnote)
        icon.setContentHuggingPriority(.required, for: .horizontal)
        spinner.hidesWhenStopped = true
        title.font = UIFont.preferredFont(forTextStyle: .footnote)
        title.adjustsFontForContentSizeCategory = true
        title.textColor = .secondaryLabel
        title.numberOfLines = 2
        chevron.tintColor = .tertiaryLabel
        chevron.preferredSymbolConfiguration = UIImage.SymbolConfiguration(textStyle: .caption2, scale: .small)
        chevron.setContentHuggingPriority(.required, for: .horizontal)
        header.axis = .horizontal
        header.spacing = 8
        header.alignment = .center
        header.addArrangedSubview(spinner)
        header.addArrangedSubview(icon)
        header.addArrangedSubview(title)
        header.addArrangedSubview(chevron)
        rows.axis = .vertical
        rows.spacing = 2
        let column = UIStackView(arrangedSubviews: [header, rows])
        column.axis = .vertical
        column.spacing = 8
        column.translatesAutoresizingMaskIntoConstraints = false
        card.addSubview(column)
        contentView.addSubview(card)
        NSLayoutConstraint.activate([
            card.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 4),
            card.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -4),
            card.leadingAnchor.constraint(equalTo: contentView.readableContentGuide.leadingAnchor),
            card.trailingAnchor.constraint(equalTo: contentView.readableContentGuide.trailingAnchor),
            column.topAnchor.constraint(equalTo: card.topAnchor, constant: 10),
            column.bottomAnchor.constraint(equalTo: card.bottomAnchor, constant: -10),
            column.leadingAnchor.constraint(equalTo: card.leadingAnchor, constant: 12),
            column.trailingAnchor.constraint(equalTo: card.trailingAnchor, constant: -12)
        ])
        header.isAccessibilityElement = true
        header.accessibilityTraits = .button
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    func configure(calls: [ToolCall], expanded: Bool, onInspect: @escaping (ToolCall) -> Void) {
        let running = calls.contains { $0.status == .running }
        let failed = calls.contains { $0.status == .error }
        let last = calls.last
        if running { spinner.startAnimating() } else { spinner.stopAnimating() }
        icon.isHidden = running
        icon.image = UIImage(systemName: failed ? "exclamationmark.triangle.fill" : (last?.kind.symbol ?? "wrench.and.screwdriver"))
        icon.tintColor = failed ? .systemRed : .secondaryLabel
        let phrase = last?.phrase ?? ""
        title.text = calls.count == 1 ? phrase : "\(calls.count) steps · \(phrase)"
        chevron.image = UIImage(systemName: expanded ? "chevron.up" : "chevron.down")
        header.accessibilityLabel = calls.count == 1 ? phrase : "\(calls.count) steps. Latest: \(phrase)"
        header.accessibilityValue = running ? "Running" : (failed ? "Has errors" : nil)
        header.accessibilityHint = expanded ? "Collapses the steps" : "Shows each step"
        rows.arrangedSubviews.forEach { $0.removeFromSuperview() }
        rows.isHidden = !expanded
        guard expanded else { return }
        for call in calls {
            let row = ToolRow(call: call)
            row.addAction(UIAction { _ in onInspect(call) }, for: .touchUpInside)
            rows.addArrangedSubview(row)
        }
    }
}

final class ToolRow: UIControl {
    init(call: ToolCall) {
        super.init(frame: .zero)
        let icon = UIImageView(image: UIImage(systemName: call.status == .error ? "xmark.circle.fill" : call.kind.symbol))
        icon.tintColor = call.status == .error ? .systemRed : .secondaryLabel
        icon.preferredSymbolConfiguration = UIImage.SymbolConfiguration(textStyle: .caption1)
        icon.setContentHuggingPriority(.required, for: .horizontal)
        icon.widthAnchor.constraint(equalToConstant: 20).isActive = true
        let title = UILabel()
        title.font = UIFont.preferredFont(forTextStyle: .footnote)
        title.adjustsFontForContentSizeCategory = true
        title.textColor = .label
        title.text = call.phrase
        title.numberOfLines = 1
        let detail = UILabel()
        detail.font = UIFont.monospacedSystemFont(ofSize: UIFont.preferredFont(forTextStyle: .caption2).pointSize, weight: .regular)
        detail.textColor = .secondaryLabel
        detail.text = call.detail
        detail.numberOfLines = 2
        detail.isHidden = call.detail.isEmpty || call.detail == call.phrase
        let texts = UIStackView(arrangedSubviews: [title, detail])
        texts.axis = .vertical
        texts.spacing = 1
        let chevron = UIImageView(image: UIImage(systemName: "chevron.right"))
        chevron.tintColor = .tertiaryLabel
        chevron.preferredSymbolConfiguration = UIImage.SymbolConfiguration(textStyle: .caption2, scale: .small)
        chevron.setContentHuggingPriority(.required, for: .horizontal)
        let stack = UIStackView(arrangedSubviews: [icon, texts, chevron])
        stack.spacing = 8
        stack.alignment = .center
        stack.isUserInteractionEnabled = false
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor, constant: 6),
            stack.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -6),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor)
        ])
        isAccessibilityElement = true
        accessibilityLabel = call.phrase
        accessibilityValue = call.status == .error ? "Failed" : (call.status == .running ? "Running" : nil)
        accessibilityHint = "Shows the input and result"
        accessibilityTraits = .button
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override var isHighlighted: Bool {
        didSet { alpha = isHighlighted ? 0.5 : 1 }
    }
}
