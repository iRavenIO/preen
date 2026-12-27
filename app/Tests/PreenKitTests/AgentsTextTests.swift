import Foundation
import Testing
@testable import PreenKit

@Suite struct AgentsTextTests {
    @Test func hiddenCharactersAreShownAsCodes() {
        #expect(AgentsText.visible("a\u{202E}b\u{200B}c\u{E0041}\u{200D}\n\td") == "a<U+202E>b<U+200B>c<U+E0041><U+200D><U+000A> d")
        #expect(AgentsText.visible("plain ~/x") == "plain ~/x")
        // Persian and emoji stay readable; a joiner between Latin letters or in a row does not pass.
        for t in ["\u{645}\u{6CC}\u{200C}\u{62E}\u{648}\u{627}\u{647}\u{645}", "\u{1F468}\u{200D}\u{1F4BB}", "\u{2764}\u{FE0F}\u{200D}\u{1F525}"] {
            #expect(AgentsText.visible(t) == t)
        }
        #expect(AgentsText.visible("a\u{200C}b") == "a<U+200C>b")
        #expect(AgentsText.visible("\u{645}\u{200C}\u{200C}\u{62E}") == "\u{645}<U+200C><U+200C>\u{62E}")
    }

    @Test func everyShownTextOfAnEventIsMadeVisible() {
        let hidden = "x\\u202ey"
        let file = AgentsJSON.file(display: hidden, agent: hidden)
            .replacingOccurrences(of: "Why.", with: hidden)
        guard case .agentsFile(let f) = AgentsJSON.event(file),
              case .agentsPlanRefused(let r) = AgentsJSON.event(AgentsJSON.refused("kept", hidden)) else { Issue.record("not decoded"); return }
        for s in [f.displayPath, f.agent, f.findings[0].reason, r.detail] { #expect(s == "x<U+202E>y") }
    }

    @Test func aFindingWithoutALineAndTheTitleOfAJob() {
        #expect(AgentsText.line(AgentsFinding(reason: "Why.", line: 0)) == "Why.")
        #expect(AgentsText.line(AgentsFinding(reason: "Why.", line: 4)) == "Line 4: Why.")
        guard case .agentsJob(let j) = AgentsJSON.event(AgentsJSON.job(kind: "cron")) else { Issue.record("not decoded"); return }
        let w = AgentsText.when(j)
        #expect(w.lowercased() == j.when.lowercased() && w.first?.isLowercase != true)
    }

    @Test func noTextHoldsThePath() {
        let path = "/private/secret-place/AGENTS.md"
        guard case .agentsFile(let f) = AgentsJSON.event(AgentsJSON.file(path: path, display: "shown", extra: ",\"unreadable\":true")),
              case .agentsJob(let j) = AgentsJSON.event(AgentsJSON.job(kind: "launchd", path: path)) else { Issue.record("not decoded"); return }
        let prompt = AgentsMovePrompt(planID: "p", path: path, displayPath: "shown", agent: "Codex", size: 12,
                                      modified: Date(timeIntervalSince1970: 0), dryRun: true)
        let words = [AgentsText.notChecked(f), AgentsText.jobPlace(j), AgentsText.line(j.findings[0])] + AgentsText.moveFacts(prompt)
        #expect(!words.contains { $0.contains("secret-place") })
    }

    @Test func theFixedWords() {
        #expect(AgentsText.title == "AI agent files")
        #expect(AgentsText.lead == "Coding agents follow what is written in these files. Preen looks for lines that someone else may have planted.")
        #expect(AgentsText.rulesMissing == "The rules for this check are not in this version of Preen.")
        #expect(AgentsText.rulesMissingMore == "Nothing was checked, so no file is called clean.")
        #expect(AgentsText.jobsLead == "Preen cannot tell who set these up.")
    }
}

// The samples of the engine's own tests of `ordinary` (core/agentcheck), and one for each character it added.
@Suite struct AgentsHiddenCharacterTests {
    @Test(arguments: [
        ("\u{0645}\u{06CC}\u{200C}\u{062E}\u{0648}\u{0627}\u{0647}\u{0645}", "\u{0645}\u{06CC}\u{200C}\u{062E}\u{0648}\u{0627}\u{0647}\u{0645}"),
        ("\u{26A0}\u{FE0F} x", "\u{26A0}\u{FE0F} x"),
        ("a\u{200C}b", "a<U+200C>b"),
        ("\u{0645}\u{202E}", "\u{0645}<U+202E>"),
        ("\u{200C}x", "<U+200C>x"),
        // A half space after a foreign word, a digit or a bracket, before a letter that joins.
        ("API\u{200C}\u{0647}\u{0627}", "API\u{200C}\u{0647}\u{0627}"),
        ("\u{06F2}\u{200C}\u{0645}", "\u{06F2}\u{200C}\u{0645}"),
        ("(\u{0641})\u{200C}\u{0647}\u{0627}", "(\u{0641})\u{200C}\u{0647}\u{0627}"),
        ("API\u{200C}s", "API<U+200C>s"),
        ("API\u{200D}\u{0647}", "API<U+200D>\u{0647}"),
        ("\u{0645}\u{06CC}\u{200C}\u{200C}\u{0634}", "\u{0645}\u{06CC}<U+200C><U+200C>\u{0634}"),
        ("a\u{034F}b", "a<U+034F>b"),
        ("a\u{206A}\u{206F}b", "a<U+206A><U+206F>b"),
        ("a\u{FE0F}", "a<U+FE0F>"),
        ("x\u{3164}\u{E0100}", "x<U+3164><U+E0100>"),
        ("1\u{FE0F}\u{20E3}", "1\u{FE0F}\u{20E3}"),
        ("\u{1F469}\u{200D}\u{1F4BB}", "\u{1F469}\u{200D}\u{1F4BB}"),
        ("\u{2764}\u{FE0F}\u{200D}\u{1F525}", "\u{2764}\u{FE0F}\u{200D}\u{1F525}"),
    ])
    func followsTheEngine(input: String, want: String) {
        #expect(Array(AgentsText.visible(input).unicodeScalars) == Array(want.unicodeScalars))
    }
}
