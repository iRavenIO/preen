import Foundation
import Testing
@testable import PreenKit

// The states of the root helper: the one function that derives
// them, the requirement text, and the reading of the helper's replies. Nothing
// here registers a helper or opens a connection.

func helperHello(build: String = "00000042", bundle: String = "/Applications/Preen.app", status: String = "ok",
                 admin: Bool = true, protocolVersion: Int = 1,
                 access: HelperHello.Access = .init(trash: "yes", tcc: "yes")) -> HelperHello {
    HelperHello(protocolVersion: protocolVersion, build: build, bundle: bundle, floor: "00000010", status: status,
                person: .init(uid: 501, admin: admin), access: access)
}

private func facts(team: Bool = true, place: Bool = true, status: HelperServiceStatus = .enabled, hello: HelloProbe = .notAsked,
                   tries: Int = 0) -> HelperFacts {
    HelperFacts(hasTeam: team, inPlace: place, status: status, hello: hello, appBuild: "00000042",
                appBundlePath: "/Applications/Preen.app", updateTries: tries)
}

struct HelperStateTests {
    // One test for each state.
    @Test func noTeamIsUnsigned() {
        #expect(HelperRules.state(facts(team: false)) == .unsigned)
    }

    @Test func notInApplicationsIsWrongPlace() {
        #expect(HelperRules.state(facts(place: false)) == .wrongPlace)
    }

    @Test func notRegisteredAndNotFoundAreNotInstalled() {
        #expect(HelperRules.state(facts(status: .notRegistered)) == .notInstalled)
        #expect(HelperRules.state(facts(status: .notFound)) == .notInstalled)
    }

    @Test func requiresApprovalNeedsApproval() {
        #expect(HelperRules.state(facts(status: .requiresApproval)) == .needsApproval)
    }

    @Test func enabledWithNoAnswerYetIsStarting() {
        #expect(HelperRules.state(facts(hello: .notAsked)) == .starting)
        #expect(HelperRules.state(facts(hello: .silent(times: 1))) == .starting)
    }

    @Test func enabledAndTheSameBuildAndBundleIsReady() {
        #expect(HelperRules.state(facts(hello: .answered(helperHello()))) == .ready)
    }

    @Test func aDifferentBuildOrBundleIsUpdating() {
        #expect(HelperRules.state(facts(hello: .answered(helperHello(build: "00000041")))) == .updating)
        #expect(HelperRules.state(facts(hello: .answered(helperHello(bundle: "/Users/x/Preen.app")))) == .updating)
        #expect(HelperRules.state(facts(hello: .answered(helperHello(protocolVersion: 2)))) == .updating)
    }

    @Test func theHelperRefusingAnOlderBuildIsOlderThanBefore() {
        #expect(HelperRules.state(facts(hello: .answered(helperHello(status: "older-than-before")))) == .olderThanBefore)
        #expect(HelperRules.state(facts(hello: .refused(code: "older-than-before"))) == .olderThanBefore)
    }

    @Test func silentTwiceIsNoAnswer() {
        #expect(HelperRules.state(facts(hello: .silent(times: 2))) == .noAnswer)
        #expect(HelperRules.state(facts(hello: .silent(times: 3))) == .noAnswer)
    }

    @Test func stillDifferentAfterAnUpdateIsNoAnswer() {
        #expect(HelperRules.state(facts(hello: .answered(helperHello(build: "00000041")), tries: 1)) == .noAnswer)
        #expect(HelperRules.state(facts(hello: .answered(helperHello(bundle: "/x/Preen.app")), tries: 1)) == .noAnswer)
        // A match after an update is ready.
        #expect(HelperRules.state(facts(hello: .answered(helperHello()), tries: 1)) == .ready)
    }

    @Test func aHelloThatSaysNotAdminIsNotAdmin() {
        #expect(HelperRules.state(facts(hello: .answered(helperHello(admin: false)))) == .notAdmin)
        #expect(HelperRules.state(facts(hello: .refused(code: "not-admin"))) == .notAdmin)
        // Not an administrator wins over a different build: there is nothing to update for them.
        #expect(HelperRules.state(facts(hello: .answered(helperHello(build: "1", admin: false)))) == .notAdmin)
    }

    @Test func anyOtherErrorReplyIsNoAnswer() {
        #expect(HelperRules.state(facts(hello: .refused(code: "no-person"))) == .noAnswer)
        #expect(HelperRules.state(facts(hello: .refused(code: "bad-request"))) == .noAnswer)
    }

    // The order of the checks.
    @Test func unsignedComesBeforeWrongPlaceAndBeforeTheService() {
        #expect(HelperRules.state(facts(team: false, place: false, status: .enabled)) == .unsigned)
        #expect(HelperRules.state(facts(place: false, status: .enabled, hello: .answered(helperHello()))) == .wrongPlace)
        #expect(HelperRules.state(facts(place: false, status: .requiresApproval)) == .wrongPlace)
    }

    @Test func theHelloIsIgnoredUnlessTheServiceIsEnabled() {
        #expect(HelperRules.state(facts(status: .notRegistered, hello: .answered(helperHello()))) == .notInstalled)
        #expect(HelperRules.state(facts(status: .requiresApproval, hello: .answered(helperHello()))) == .needsApproval)
    }

    @Test func buildNumbersAreComparedAsNumbers() {
        #expect(HelperRules.sameBuild("00000042", "42"))
        #expect(HelperRules.sameBuild("00000042", "00000042"))
        #expect(!HelperRules.sameBuild("00000042", "00000043"))
        #expect(!HelperRules.sameBuild("", ""))
        #expect(!HelperRules.sameBuild("abc", "42"))
        #expect(HelperRules.sameBuild("dev", "dev"))
    }

    @Test func onlyApplicationsPreenIsInPlace() {
        #expect(HelperPlace.isApplications("/Applications/Preen.app"))
        #expect(HelperPlace.isApplications("/Applications/Preen.app/"))
        #expect(!HelperPlace.isApplications("/Applications/Preen 2.app"))
        #expect(!HelperPlace.isApplications("/Users/someone/Downloads/Preen.app"))
        #expect(!HelperPlace.isApplications("/private/var/folders/ab/T/AppTranslocation/1234/d/Preen.app"))
        #expect(!HelperPlace.isApplications("/Applications/Preen.app/../Other.app"))
        #expect(!HelperPlace.isApplications(""))
    }
}

// MARK: The requirement

struct HelperRequirementTests {
    @Test func theRequirementIsTheOneOfDesign13_2() {
        let expected = #"identifier "dev.koushamad.preen.helper" and anchor apple generic"#
            + " and certificate 1[field.1.2.840.113635.100.6.2.6]"
            + " and certificate leaf[field.1.2.840.113635.100.6.1.13]"
            + #" and certificate leaf[subject.OU] = "AAAAAAAAAA""#
        #expect(HelperRequirement.text(team: "AAAAAAAAAA") == expected)
    }

    @Test func aTeamIsTenUpperCaseLettersOrDigits() {
        #expect(HelperRequirement.isTeam("AAAAAAAAAA"))
        #expect(HelperRequirement.isTeam("A1B2C3D4E5"))
        #expect(HelperRequirement.isTeam("0123456789"))
        for bad in ["", "AAAAAAAAA", "AAAAAAAAAAA", "aaaaaaaaaa", "AAAAAAAAA\"", "AAAA AAAAA", "AAAAAAAAA\n", "ÄAAAAAAAAA",
                    "AAAAAAAAA]", "AAAAAAAAA-"] {
            #expect(!HelperRequirement.isTeam(bad), "\(bad.debugDescription) is not a team")
            #expect(HelperRequirement.text(team: bad) == nil)
        }
    }

    @Test func aTeamCannotChangeTheTextAroundIt() {
        let text = HelperRequirement.text(team: "AAAAAAAAAA") ?? ""
        #expect(text.filter { $0 == "\"" }.count == 4)
        #expect(!text.contains("info["), "no build clause: the floor is the helper's side")
    }
}

// MARK: What the helper sends

struct HelperWireTests {
    // The shape that core/helper/wire.go makes for hello.
    private let goHello = #"{"id":"app-1","type":"hello","protocol":1,"build":"00000042","bundle":"/Applications/Preen.app","floor":"00000010","status":"ok","person":{"uid":501,"admin":true},"access":{"trash":"yes","tcc":"no"}}"#
    // The shape of errReply.
    private let goError = #"{"id":"app-1","type":"error","code":"no-person","message":"no person to act for"}"#

    @Test func theHelloOfTheGoSideIsRead() {
        guard case .hello(let h)? = HelperWire.decodeHelloReply(Data(goHello.utf8)) else { Issue.record("no hello"); return }
        #expect(h.protocolVersion == 1 && h.build == "00000042" && h.bundle == "/Applications/Preen.app")
        #expect(h.floor == "00000010" && h.status == "ok")
        #expect(h.person == .init(uid: 501, admin: true))
        #expect(h.access == .init(trash: "yes", tcc: "no"))
    }

    @Test func theErrorReplyIsRead() {
        guard case .error(let e)? = HelperWire.decodeHelloReply(Data(goError.utf8)) else { Issue.record("no error"); return }
        #expect(e.code == "no-person" && e.message == "no person to act for")
    }

    @Test func anErrorWithoutAnIDIsRead() {
        let raw = #"{"type":"error","code":"bad-request","message":"x"}"#
        guard case .error(let e)? = HelperWire.decodeHelloReply(Data(raw.utf8)) else { Issue.record("no error"); return }
        #expect(e.code == "bad-request")
    }

    @Test func aReplyThatIsNotAHelloOrAnErrorIsNothing() {
        for raw in ["", "hello", "[]", #"{"type":"ok"}"#, #"{"type":"hello"}"#, #"{"type":"hello","build":"1"}"#,
                    #"{"type":"error","code":"x"}"#, #"{"id":"a"}"#] {
            #expect(HelperWire.decodeHelloReply(Data(raw.utf8)) == nil, "\(raw)")
        }
    }

    @Test func aNewFieldInTheHelloIsIgnored() {
        let raw = goHello.replacingOccurrences(of: #""type":"hello""#, with: #""type":"hello","later":1"#)
        #expect(HelperWire.decodeHelloReply(Data(raw.utf8)) != nil)
    }

    @Test func theHeadOfAMessageIsItsIDAndType() {
        let h = HelperWire.head(Data(goHello.utf8))
        #expect(h?.id == "app-1" && h?.type == "hello")
        #expect(HelperWire.head(Data("x".utf8)) == nil)
        #expect(HelperWire.head(Data(#"{"type":"item"}"#.utf8))?.id == nil)
    }

    @Test func theHelloRequestHoldsOnlyAnIDAndTheOp() throws {
        let r = HelperWire.helloRequest(id: "app-7")
        #expect(r.id == "app-7")
        let object = try JSONSerialization.jsonObject(with: r.json) as? [String: String]
        #expect(object == ["op": "hello", "id": "app-7"])
    }

    @Test func theLineForEveryoneSaysWhatTheAccessMeans() {
        #expect(HelperText.plainAccess(.init(trash: "yes", tcc: "no")) == "The helper cannot read protected folders.")
        #expect(HelperText.plainAccess(.init(trash: "yes", tcc: "yes")) == "The helper can read protected folders.")
        #expect(HelperText.plainAccess(.init(trash: "yes", tcc: "unknown")).hasPrefix("Preen does not know yet"))
        #expect(HelperText.needsAccess(.init(trash: "no", tcc: "yes")))
        #expect(!HelperText.needsAccess(.init(trash: "yes", tcc: "unknown")) && !HelperText.needsAccess(.init(trash: "yes", tcc: "yes")))
    }

    @Test func accessLinesNameWhatTheHelloReports() {
        #expect(HelperText.accessLines(.init(trash: "yes", tcc: "yes")) == [
            "Helper: Full Disk Access on", "Can open your Trash folder: yes", "Can open the privacy database folder: yes"])
        #expect(HelperText.accessLines(.init(trash: "no", tcc: "yes")).first == "Helper: Full Disk Access off")
        #expect(HelperText.accessLines(.init(trash: "yes", tcc: "unknown")).first == "Helper: Full Disk Access unknown")
        #expect(HelperText.accessLines(.init(trash: "weird", tcc: "yes"))[1] == "Can open your Trash folder: not known")
    }

    @Test func everyStateHasItsTextAndItsButton() {
        #expect(HelperText.row(.notInstalled, canRemove: false).actions == [.install])
        #expect(HelperText.row(.needsApproval, canRemove: true).actions == [.openLoginItems])
        #expect(HelperText.row(.ready, canRemove: true) == HelperText.Row(text: "The helper is on. It runs only while Preen needs it.", actions: [.remove], spinning: false))
        #expect(HelperText.row(.noAnswer, canRemove: true).text == "The helper did not start. Press Reinstall Helper. If it still does not start, restart the Mac.")
        #expect(HelperText.row(.noAnswer, canRemove: true).actions == [.reinstall, .remove])
        #expect(HelperText.row(.notAdmin, canRemove: true).text == "The helper works only for an administrator of this Mac.")
        #expect(HelperText.row(.starting, canRemove: true).spinning)
        #expect(HelperText.row(.wrongPlace, canRemove: false).actions.isEmpty)
        #expect(HelperText.row(.wrongPlace, canRemove: true).actions == [.remove])
        #expect(HelperText.row(.unsigned, canRemove: true).actions.isEmpty)
    }
}
