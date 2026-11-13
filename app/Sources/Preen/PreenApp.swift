import SwiftUI

@main
struct PreenApp: App {
    var body: some Scene {
        Window("Preen", id: "main") {
            Text("Preen")
                .font(.system(size: 34, weight: .semibold, design: .rounded))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .frame(minWidth: 640, minHeight: 420)
                .preferredColorScheme(.dark)
        }
    }
}
