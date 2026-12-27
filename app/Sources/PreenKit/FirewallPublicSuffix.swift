import Foundation

/// A small built-in list of two-label public suffixes, such as `co.uk`. A name directly under one of them is a
/// registrable domain of its own, so the Block sheet must never offer the suffix itself as a domain.
public enum FirewallPublicSuffix {
    public static let twoLabel: Set<String> = [
        "co.uk", "org.uk", "ac.uk", "gov.uk", "me.uk", "net.uk",
        "com.au", "net.au", "org.au", "edu.au", "gov.au",
        "co.nz", "org.nz", "net.nz",
        "co.jp", "ne.jp", "or.jp", "ac.jp", "go.jp",
        "com.br", "net.br", "org.br",
        "com.cn", "net.cn", "org.cn", "gov.cn",
        "com.tr", "org.tr", "net.tr",
        "co.in", "net.in", "org.in",
        "co.za", "org.za",
        "com.mx", "com.ar", "com.sg", "com.hk", "com.tw",
        "co.kr", "or.kr", "co.il", "com.ua", "com.pl",
        "co.ir", "ac.ir", "org.ir", "gov.ir",
        "com.sa", "com.eg", "co.id", "com.my", "com.ph", "com.vn", "co.th", "com.pk", "com.ng", "co.ke",
    ]

    /// True when the last two labels of `labels` are a listed suffix.
    static func endsInSuffix(_ labels: [Substring]) -> Bool {
        guard labels.count >= 2 else { return false }
        return twoLabel.contains(labels.suffix(2).joined(separator: "."))
    }
}
