import Foundation
import NetworkExtension

// macOS makes the provider named in Info.plist when the filter is turned on.
autoreleasepool { NEProvider.startSystemExtensionMode() }
dispatchMain()
