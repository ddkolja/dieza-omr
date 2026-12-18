import AuthenticationServices
import Security
import SwiftUI

/// The Dieza account: the same on the site and in the app (Sign in with Apple or Telegram).
@MainActor
final class Account: ObservableObject {
    @Published var token: String? = Keychain.read()
    @Published var me: Me?
    @Published var errorText: String?
    /// Set when the server answers that recognition needs the subscription: the app offers the free week.
    @Published var needsSubscription = false

    struct Me: Decodable {
        let id: String
        let name: String
        let methods: [String]
        let entitled: Bool
    }

    init() { API.token = token }

    /// The account id as a UUID: it ties App Store purchases to the account (appAccountToken).
    var appAccountToken: UUID? {
        guard let h = me?.id, h.count == 32 else { return nil }
        let i = Array(h)
        return UUID(uuidString: [0..<8, 8..<12, 12..<16, 16..<20, 20..<32].map { String(i[$0]) }.joined(separator: "-"))
    }

    func refresh() async {
        guard token != nil else { return }
        do {
            me = try await API.shared.me()
            errorText = nil
        } catch let e as APIError where e.code == "login" {
            signOut()
        } catch {
            errorText = error.localizedDescription
        }
    }

    func signedIn(_ t: String) async {
        token = t
        API.token = t
        Keychain.save(t)
        await refresh()
    }

    func signInApple(_ result: Result<ASAuthorization, Error>) {
        guard case .success(let auth) = result,
              let cred = auth.credential as? ASAuthorizationAppleIDCredential,
              let data = cred.identityToken, let jwt = String(data: data, encoding: .utf8) else {
            if case .failure(let e) = result, (e as? ASAuthorizationError)?.code != .canceled {
                errorText = e.localizedDescription
            }
            return
        }
        let name = [cred.fullName?.givenName, cred.fullName?.familyName].compactMap { $0 }.joined(separator: " ")
        Task {
            do { await signedIn(try await API.shared.signInApple(jwt, name: name.isEmpty ? nil : name)) }
            catch { errorText = error.localizedDescription }
        }
    }

    /// dieza.net/login: Telegram, Google, Яндекс, VK, почта — тот же аккаунт, что на всём dieza.net.
    func signInWeb(_ session: WebAuthenticationSession) {
        Task {
            do {
                let url = try await session.authenticate(using: URL(string: "https://omr.dieza.net/auth/login?app=1")!,
                                                         callbackURLScheme: "scoreomr", preferredBrowserSession: .ephemeral)
                guard let t = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "token" })?.value
                else { throw APIError(message: "Вход не завершён") }
                await signedIn(t)
            } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
            } catch {
                errorText = error.localizedDescription
            }
        }
    }

    func signOut() {
        token = nil
        me = nil
        API.token = nil
        Keychain.save(nil)
    }

    func deleteAccount() async {
        do {
            try await API.shared.deleteMe()
            signOut()
        } catch { errorText = error.localizedDescription }
    }
}

enum Keychain {
    private static let query: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
                                               kSecAttrService as String: "net.dieza.scoreomr", kSecAttrAccount as String: "token"]

    static func read() -> String? {
        var q = query
        q[kSecReturnData as String] = true
        var out: AnyObject?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    static func save(_ value: String?) {
        SecItemDelete(query as CFDictionary)
        guard let value else { return }
        var q = query
        q[kSecValueData as String] = Data(value.utf8)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(q as CFDictionary, nil)
    }
}

struct LoginView: View {
    @EnvironmentObject private var account: Account
    @Environment(\.webAuthenticationSession) private var webAuth
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        VStack(spacing: 18) {
            Spacer()
            Text("♯").font(.system(size: 56, weight: .bold)).foregroundStyle(.tint)
            Text("Dieza ScoreOMR").font(.title.bold())
            Text("Один аккаунт dieza.net — для приложения и всех сайтов dieza.net: подписка и проекты общие.")
                .multilineTextAlignment(.center).foregroundStyle(.secondary)
            SignInWithAppleButton(.signIn) { $0.requestedScopes = [.fullName] } onCompletion: { account.signInApple($0) }
                .signInWithAppleButtonStyle(scheme == .dark ? .white : .black)
                .frame(height: 48).frame(maxWidth: 360)
            Button { account.signInWeb(webAuth) } label: {
                Text("Telegram, Google, Яндекс, почта…").frame(maxWidth: .infinity).frame(height: 36)
            }
            .buttonStyle(.bordered)
            .frame(maxWidth: 360)
            if let e = account.errorText { Text(e).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
            Spacer()
            Link("Конфиденциальность", destination: URL(string: "https://omr.dieza.net/privacy")!).font(.caption)
        }
        .padding(24)
        .frame(maxWidth: 520)
        .frame(maxWidth: .infinity)
    }
}

struct AccountView: View {
    @EnvironmentObject private var account: Account
    @Environment(\.dismiss) private var dismiss
    @State private var confirmDelete = false

    private let names = ["apple": "Apple", "telegram": "Telegram", "dieza": "dieza.net", "sso": "dieza.net"]

    var body: some View {
        NavigationStack {
            Form {
                Section("Аккаунт") {
                    Text(account.me?.name ?? "")
                    Text("Способы входа: " + (account.me?.methods.map { names[$0] ?? $0 }.joined(separator: ", ") ?? ""))
                        .foregroundStyle(.secondary)
                }
                Section("Подписка") {
                    Link("Управление подпиской", destination: URL(string: "https://apps.apple.com/account/subscriptions")!)
                }
                Section {
                    Button("Выйти") { account.signOut(); dismiss() }
                    Button("Удалить аккаунт", role: .destructive) { confirmDelete = true }
                } footer: {
                    Text("Удаление стирает аккаунт dieza.net целиком (на всех сайтах dieza.net) и все проекты распознавания. Подписку App Store отменяйте в настройках подписок Apple.")
                }
            }
            .formStyle(.grouped)
            .navigationTitle("Аккаунт")
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Готово") { dismiss() } } }
            .confirmationDialog("Удалить аккаунт dieza.net и все проекты?", isPresented: $confirmDelete, titleVisibility: .visible) {
                Button("Удалить", role: .destructive) { Task { await account.deleteAccount(); dismiss() } }
            }
        }
        .frame(minWidth: 360, minHeight: 420)
    }
}
