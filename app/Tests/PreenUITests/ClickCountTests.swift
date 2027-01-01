import AppKit
import Testing
@testable import PreenUI

@MainActor @Suite struct ClickCountTests {
    @Test func aKeyIsOneClick() throws {
        let key = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
            windowNumber: 0, context: nil, characters: " ", charactersIgnoringModifiers: " ", isARepeat: false, keyCode: 49))
        #expect(clicks(of: key) == 1)
    }

    @Test func anEventOfTheSystemIsOneClickAndSoIsNone() throws {
        let system = try #require(NSEvent.otherEvent(with: .appKitDefined, location: .zero, modifierFlags: [], timestamp: 0,
            windowNumber: 0, context: nil, subtype: 0, data1: 0, data2: 0))
        #expect(clicks(of: system) == 1)
        #expect(clicks(of: nil) == 1)
    }

    @Test(arguments: [1, 2, 3]) func aMouseButtonSaysItsCount(_ count: Int) throws {
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let event = try #require(NSEvent.mouseEvent(with: type, location: .zero, modifierFlags: [], timestamp: 0,
                windowNumber: 0, context: nil, eventNumber: 0, clickCount: count, pressure: 1))
            #expect(clicks(of: event) == count)
        }
    }
}
