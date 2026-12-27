import Testing

@testable import PreenFilterCore

@Suite struct FlowFactsTests {
    @Test func outermost() {
        #expect(
            outermostApp(ofProgram: "/Applications/A.app/Contents/Frameworks/B.app/Contents/MacOS/b")
                == "/Applications/A.app")
        #expect(outermostApp(ofProgram: "/x/Big.APP/y") == "/x/Big.APP")
        for path in [
            "/usr/bin/curl", "Applications/A.app/b", "/A.app", "/x/.app/b", "/a/../A.app/b", "/a//A.app/b",
            "/A.app/b/", "", "/x/A.apps/b",
        ] {
            #expect(outermostApp(ofProgram: path) == nil, "\(path)")
        }
    }

    @Test func addresses() {
        #expect(flow(to: "::ffff:127.0.0.1").address == [127, 0, 0, 1])
        for a in ["127.0.0.1", "127.255.255.254", "::1", "::ffff:127.0.0.1"] {
            #expect(flow(to: a).isLoopback && flow(to: a).isLocal, "\(a)")
        }
        for a in ["128.0.0.1", "::2", "::", "10.0.0.1"] { #expect(!flow(to: a).isLoopback, "\(a)") }
        for a in [
            "10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.0.1", "224.0.0.251",
            "239.255.255.250", "255.255.255.255", "fe80::1", "febf::1", "fc00::1", "fdff::1", "ff02::fb",
            "::ffff:192.168.0.1",
        ] {
            #expect(flow(to: a).isLocal, "\(a)")
        }
        for a in ["11.0.0.1", "172.15.0.1", "172.32.0.1", "192.169.0.1", "169.255.0.1", "240.0.0.1", "fec0::1", "2001:db8::1"] {
            #expect(!flow(to: a).isLocal, "\(a)")
        }
    }

    @Test func addressForms() {
        for bad in ["1.2.3", "01.2.3.4", "1.2.3.256", "fe80::1%en0", "1::2::3", "12345::", "1:2:3:4:5:6:7", " 1.2.3.4", "::1.2.3"] {
            #expect(parseAddress(bad) == nil, "\(bad)")
        }
        for good in ["2001:db8::1", "::", "::1", "1:2:3:4:5:6:7:8", "fe80::"] {
            #expect(addressText(parseAddress(good) ?? []) == good)
        }
    }

    @Test func subject() {
        var f = flow(app("a"))
        f.program = app("p")
        #expect(f.subject?.identifier == "a")
        f.app = nil
        #expect(f.subject?.identifier == "p")
        f.program = nil
        #expect(f.subject == nil)
    }
}
