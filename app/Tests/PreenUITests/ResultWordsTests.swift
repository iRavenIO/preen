import Testing
@testable import PreenKit
@testable import PreenUI

// The words of the pages the design review changed.

@MainActor
@Suite struct ResultWordsTests {
    @Test func aResultWithNothingSelectedHasNoTickAndSaysSo() {
        let none = ResultsView.head(selected: 0, privacy: false)
        #expect(none.word == "Found" && !none.ticked)
        #expect(!ResultsView.head(selected: 0, privacy: true).ticked)
        #expect(ResultsView.head(selected: 2, privacy: false).ticked)
        #expect(ResultsView.lead(total: 33_000_000_000, items: 9, groups: 3, selected: 0, privacy: false, canClean: true)
                == "In 3 groups. Nothing is selected yet. Choose what to clean. Nothing is removed until you press Clean.")
    }

    @Test func theAppsLeadIsTrueForTheChoiceAndTheTab() {
        #expect(AppsReviewView.lead(filter: .permissions, permanent: false) == "What each app may use on this Mac.")
        #expect(AppsReviewView.lead(filter: .all, permanent: false).hasSuffix("Both go to the Trash."))
        let on = AppsReviewView.lead(filter: .all, permanent: true)
        #expect(on.hasSuffix("Delete Permanently is on: the Trash keeps no copy of what is deleted.") && !on.contains("Both go"))
    }
}
