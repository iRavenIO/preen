import AppKit
import SwiftUI
import PreenKit

/// The words of the account screens, the offer and the quiet line that leads to them.
public enum AccountViewText {
    public static let title = "Account and updates"
    public static let why = "Sign in to get newer data."
    public static let offerTitle = "Your Preen account"
    public static let offer = "With an account Preen gets all its data, and looks for newer data every day. Preen also works without one."
    public static let notNow = "Not Now"
    public static let make = "Make an Account"
    public static let signIn = "Sign In"
    public static let close = "Close"
    public static let address = "Mail address"
    public static let password = "Password"
    public static let name = "Your name"
    public static let makeNow = "Make the Account"
    public static let have = "Sign In Instead"
    public static let forgot = "Forgotten Password"
    public static func with(_ provider: String) -> String { "Sign in with \(provider)" }
    public static let noWay = "This server has no sign-in that Preen can use."
    public static let asking = "Asking the server..."
    public static let working = "Working..."
    public static let secondCode = "Code of your second factor"
    public static let goOn = "Continue"
    public static let chooseOwn = "Somebody else set your password. Choose your own to go on."
    public static let newPassword = "New password"
    public static func openLink(_ email: String) -> String { "Open the link in the newest mail to \(email)." }
    public static let openFirstLink = "Open the link in the mail you got when you made the account."
    public static let opened = "I Opened the Link"
    public static let sendAgain = "Send Again"
    public static let cancel = "Cancel"
    public static let signedIn = "Signed in"
    public static let signOut = "Sign Out"
    public static let delete = "Delete Account..."
    public static let deleteQuestion = "Delete your account?"
    public static let deleteDetail = "This cannot be undone. Preen keeps protecting with the data it has."
    public static let deleteYes = "Delete Account"
    public static let keep = "Keep Account"
    public static let line = "Sign in to get newer rules."
}

/// "Account and updates" of Settings, and "Server" in a build for companies.
struct AccountSettingsView: View {
    let server: ServerModel

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            AccountSection(server: server)
            if server.choosable { ServerSection(server: server) }
        }
    }
}

/// Signing in, or the signed-in account, in Settings and in the window for signing in.
struct AccountSection: View {
    let server: ServerModel
    var registering = false
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        SettingsSection(AccountViewText.title, note: server.account?.problem) {
            switch server.status {
            case .looking: quiet(ServerText.looking)
            case .unreachable: quiet(server.whyUnreachable)
            case .managedWrong: quiet(ServerText.managedWrong)
            case .ready:
                if let account = server.account {
                    AccountForm(account: account, updates: server.updates, registering: registering).id(ObjectIdentifier(account))
                }
            }
        }
        .task { if !staticRender { await server.look() } }
    }

    private func quiet(_ words: String) -> some View {
        SettingsRow(words) { EmptyView() }
    }
}

/// The address of the server. A company's setting cannot be changed here.
struct ServerSection: View {
    let server: ServerModel
    @State private var address = ""
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        SettingsSection(ServerText.title, note: server.addressProblem) {
            let used = server.setting.address?.absoluteString ?? ""
            if server.setting.isManaged {
                SettingsRow(used.isEmpty ? ServerText.managedWrong : used, detail: ServerText.managed) { EmptyView() }
            } else {
                SettingsRow(used) { EmptyView() }
                HStack(spacing: Gap.m) {
                    AccountField(label: ServerText.address, text: $address, submit: use)
                    Button(ServerText.use, action: use).buttonStyle(ChipButtonStyle()).disabled(address.isEmpty)
                }
                .settingsRowRoom()
                if server.setting.source == .chosen {
                    HStack {
                        Spacer()
                        Button(ServerText.useStandard) { Task { await server.useStandard() } }
                            .buttonStyle(ChipButtonStyle())
                    }
                    .settingsRowRoom()
                }
            }
        }
    }

    private func use() {
        let typed = address
        Task {
            await server.use(address: typed)
            if server.addressProblem == nil { address = "" }
        }
    }
}

/// One text field of the account screens.
struct AccountField: View {
    let label: String
    @Binding var text: String
    var secret = false
    var submit: () -> Void = {}
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        Group {
            if staticRender {
                Text(label).foregroundStyle(Palette.tertiary)
            } else {
                Group {
                    if secret { SecureField("", text: $text) } else { TextField("", text: $text) }
                }
                .textFieldStyle(.plain).fieldHint(label, shown: text.isEmpty)
                .foregroundStyle(Palette.text)
                .accessibilityLabel(label)
                .onSubmit(submit)
            }
        }
        .font(Typo.body)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.chip))
    }
}

/// Signing in, making an account and the signed-in account. The password lives in
/// this view's state only: emptied after a sign-in, when the screen goes away and
/// after 15 minutes.
struct AccountForm: View {
    let account: AccountModel
    let updates: DataUpdateModel?
    @State var registering = false
    @State private var email = ""
    @State private var name = ""
    @State private var password = ""
    @State private var code = ""
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        // One view, not a Group: the modifiers below are for the form, not for each row.
        VStack(alignment: .leading, spacing: 0) {
            if let notice = account.notice { SettingsRow(notice) { EmptyView() } }
            switch account.state {
            case .hidden: EmptyView()
            case .signedOut: signedOut
            case .unreadable:
                SettingsRow(AccountText.unreadable) { Button("Try Again") { Task { await account.loadMethods() } } }
            case .working: SettingsRow(AccountViewText.working) { cancelButton }
            case .secondFactor: secondFactor
            case .newPassword: newPassword
            case .proving(let email): proving(email)
            case .signedIn(let user): signedIn(user)
            }
        }
        .task { if !staticRender { await account.loadMethods() } }
        .onChange(of: account.state) { _, state in
            switch state {
            case .working: break
            case .secondFactor: code = ""
            // What was typed is the given password, or one that was refused.
            case .newPassword: password = ""; code = ""
            case .proving: code = ""; registering = false
            default: password = ""; code = ""
            }
        }
        .task(id: password.isEmpty) {
            guard !password.isEmpty, !staticRender,
                  (try? await Task.sleep(for: .seconds(AccountModel.proofTime))) != nil else { return }
            password = ""
        }
        .onDisappear { password = ""; code = "" }
    }

    @ViewBuilder private var signedOut: some View {
        if account.deleting != nil {
            SettingsRow(AccountText.words(.signInAgain)) { cancelButton }
        } else {
            SettingsRow(AccountViewText.why) { EmptyView() }
        }
        if let problem = account.methodsProblem {
            SettingsRow(problem) { EmptyView() }
        } else if let methods = account.methods {
            if methods.isEmpty {
                SettingsRow(AccountViewText.noWay) { EmptyView() }
            } else {
                ways(methods)
            }
        } else {
            SettingsRow(AccountViewText.asking) { EmptyView() }
        }
    }

    @ViewBuilder private func ways(_ methods: SignInMethods) -> some View {
        let making = registering && methods.registration && account.deleting == nil
        if registering && !methods.registration { SettingsRow(AccountText.words(.closed)) { EmptyView() } }
        if methods.password {
            VStack(spacing: Gap.s) {
                AccountField(label: AccountViewText.address, text: $email)
                if making { AccountField(label: AccountViewText.name, text: $name) }
                AccountField(label: AccountViewText.password, text: $password, secret: true, submit: submit)
            }
            .settingsRowRoom()
            HStack(spacing: Gap.m) {
                if !making {
                    Button(AccountViewText.forgot) { Task { await account.forgotPassword(email: email) } }
                        .buttonStyle(ChipButtonStyle())
                }
                Spacer()
                if methods.registration && account.deleting == nil {
                    Button(making ? AccountViewText.have : AccountViewText.make) {
                        password = ""
                        registering.toggle()
                    }
                    .buttonStyle(ChipButtonStyle())
                }
                Button(making ? AccountViewText.makeNow : AccountViewText.signIn, action: submit)
                    .buttonStyle(ChipButtonStyle())
            }
            .settingsRowRoom()
        }
        // The model takes no provider yet, so one button stands for all of them.
        if let provider = methods.providers.first {
            HStack {
                Spacer()
                Button(AccountViewText.with(provider.name)) { Task { await account.signInWithProvider() } }
                    .buttonStyle(ChipButtonStyle())
            }
            .settingsRowRoom()
        }
    }

    @ViewBuilder private var secondFactor: some View {
        SettingsRow(AccountViewText.secondCode) { EmptyView() }
        HStack(spacing: Gap.m) {
            AccountField(label: AccountViewText.secondCode, text: $code, submit: enter)
            Button(AccountViewText.goOn, action: enter).buttonStyle(ChipButtonStyle())
            cancelButton
        }
        .settingsRowRoom()
    }

    @ViewBuilder private var newPassword: some View {
        SettingsRow(AccountViewText.chooseOwn) { EmptyView() }
        HStack(spacing: Gap.m) {
            AccountField(label: AccountViewText.newPassword, text: $password, secret: true, submit: choose)
            Button(AccountViewText.goOn, action: choose).buttonStyle(ChipButtonStyle())
            cancelButton
        }
        .settingsRowRoom()
    }

    @ViewBuilder private func proving(_ email: String) -> some View {
        SettingsRow(account.canSendAgain ? AccountViewText.openLink(email) : AccountViewText.openFirstLink) { EmptyView() }
        HStack(spacing: Gap.m) {
            Spacer()
            Button(AccountViewText.opened) { check() }.buttonStyle(ChipButtonStyle())
            if account.canSendAgain {
                Button(AccountViewText.sendAgain) { Task { await account.sendAgain() } }.buttonStyle(ChipButtonStyle())
            }
            cancelButton
        }
        .settingsRowRoom()
        // Only while this is on the screen.
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            if !password.isEmpty { check() }
        }
        .task {
            guard !staticRender, (try? await Task.sleep(for: .seconds(account.proofLeft))) != nil else { return }
            password = ""
            await account.endProof()
        }
    }

    private var cancelButton: some View {
        Button(AccountViewText.cancel) {
            password = ""
            code = ""
            Task { await account.cancel() }
        }
        .buttonStyle(ChipButtonStyle())
    }

    @ViewBuilder private func signedIn(_ user: AccountUser) -> some View {
        SettingsRow(user.email.isEmpty ? AccountViewText.signedIn : user.email) {
            Button(AccountViewText.signOut) {
                updates?.cancel()
                Task { await account.signOut() }
            }
            .buttonStyle(ChipButtonStyle())
        }
        SettingsRow(DataPageText.inSettings) { EmptyView() }
        if updates == nil { SettingsRow(ServerText.noData) { EmptyView() } }
        if account.confirmingDelete {
            SettingsRow(AccountViewText.deleteQuestion, detail: AccountViewText.deleteDetail) {
                HStack(spacing: Gap.s) {
                    Button(AccountViewText.keep) { account.keepAccount() }.buttonStyle(ChipButtonStyle())
                    Button(AccountViewText.deleteYes) { Task { await account.delete() } }
                        .buttonStyle(DestructiveButtonStyle())
                }
            }
        } else {
            HStack {
                Spacer()
                Button(AccountViewText.delete) { account.askDelete() }.buttonStyle(ChipButtonStyle())
            }
            .settingsRowRoom()
        }
    }

    private func submit() {
        let (email, name, password) = (email, name, password)
        let making = registering && account.methods?.registration == true && account.deleting == nil
        Task {
            if making { await account.register(email: email, name: name, password: password) }
            else { await account.signIn(email: email, password: password) }
        }
    }

    private func check() {
        let password = password
        Task { await account.checkProof(password: password) }
    }

    private func choose() {
        let password = password
        Task { await account.newPassword(password) }
    }

    private func enter() {
        let entered = code
        code = ""
        Task { await account.secondFactor(code: entered) }
    }
}

/// The offer after the first start: once, and only when the server answered. Opened by a button it begins with the form.
struct AccountOfferView: View {
    let server: ServerModel
    let close: () -> Void
    /// Nil on the first page; else whether the form makes an account.
    @State var making: Bool?

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            Text(AccountViewText.offerTitle).font(Typo.title).foregroundStyle(Palette.text)
            if let making {
                AccountSection(server: server, registering: making)
                HStack {
                    Spacer()
                    Button(AccountViewText.close, action: close).buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
                }
            } else {
                Text(AccountViewText.offer).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: Gap.m) {
                    Button(AccountViewText.notNow, action: close).buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
                    Spacer()
                    Button(AccountViewText.signIn) { making = false }.buttonStyle(ChipButtonStyle())
                    Button(AccountViewText.make) { making = true }.buttonStyle(ChipButtonStyle())
                }
            }
        }
        .padding(Gap.l)
        .frame(width: 460)
    }
}

private struct AccountOffer: ViewModifier {
    let server: ServerModel
    @State private var shown = false

    func body(content: Content) -> some View {
        content
            .onChange(of: server.offers, initial: true) { _, offers in
                guard offers else { return }
                shown = true
                server.offerShown()
            }
            .sheet(isPresented: $shown) { AccountOfferView(server: server) { shown = false } }
            // On a view of its own: one view shows one sheet.
            .background {
                Color.clear.sheet(isPresented: Bindable(server).showsAccount) {
                    AccountOfferView(server: server, close: { server.showsAccount = false }, making: false)
                }
            }
    }
}

extension View {
    public func accountOffer(_ server: ServerModel) -> some View { modifier(AccountOffer(server: server)) }
}

/// One quiet line on a page whose rules could be newer. Only with a server set up
/// and nobody signed in. Its button opens the window for signing in.
struct NewerRulesLine: View {
    @Environment(ServerModel.self) private var server: ServerModel?

    var body: some View {
        if server?.account?.state == .signedOut {
            HStack(spacing: Gap.s) {
                Text(AccountViewText.line).font(Typo.caption).foregroundStyle(Palette.secondary)
                Button(AccountViewText.signIn) { server?.showsAccount = true }.buttonStyle(ChipButtonStyle())
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, Gap.xs)
        }
    }
}
