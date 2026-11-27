import SwiftUI

@main
struct ScoreOMRApp: App {
    var body: some Scene {
        WindowGroup("Dieza ScoreOMR") {
            RootView()
        }
#if os(macOS)
        .defaultSize(width: 980, height: 720)
#endif
    }
}

struct RootView: View {
    @AppStorage("consentGiven") private var consent = false
    @StateObject private var store = Store()
    @StateObject private var account = Account()

    var body: some View {
        Group {
            if !consent {
                ConsentView { consent = true }
            } else if account.token == nil {
                LoginView()
            } else if account.me == nil || !store.loaded {
                VStack(spacing: 12) {
                    if let e = account.errorText {
                        Text(e).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        Button("Повторить") { Task { await account.refresh() } }
                        Button("Выйти") { account.signOut() }
                    } else {
                        ProgressView()
                    }
                }
                .padding()
                .task { await account.refresh() }
            } else {
                JobsView()
                    .sheet(isPresented: $account.needsSubscription) {
                        PaywallView()
                            .environmentObject(store)
                            .environmentObject(account)
                    }
            }
        }
        .environmentObject(store)
        .environmentObject(account)
        .task(id: store.subscribed) { if store.subscribed { await account.refresh() } }
    }
}

/// Before the first upload: where the files go and what happens to them.
struct ConsentView: View {
    let accept: () -> Void

    var body: some View {
        VStack(spacing: 20) {
            Spacer()
            Text("♯")
                .font(.system(size: 64, weight: .bold))
                .foregroundStyle(.tint)
            Text("Dieza ScoreOMR").font(.largeTitle.bold())
            Text("Превращает PDF и фото нот в MusicXML для Sibelius, MuseScore и Finale.")
                .multilineTextAlignment(.center)
            VStack(alignment: .leading, spacing: 10) {
                Label("Ноты распознаёт сервер omr.dieza.net, поэтому выбранные файлы отправляются туда.", systemImage: "icloud.and.arrow.up")
                Label("Загруженные ноты могут использоваться для обучения движка распознавания. Не загружайте то, чем не готовы поделиться.", systemImage: "brain")
                Label("Вход через аккаунт dieza.net: Apple, Telegram, Google, Яндекс или почта.", systemImage: "person.crop.circle.badge.checkmark")
            }
            .font(.callout)
            Link("Политика конфиденциальности", destination: URL(string: "https://omr.dieza.net/privacy")!)
                .font(.callout)
            Spacer()
            Button("Согласен, продолжить", action: accept)
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
        }
        .padding(24)
        .frame(maxWidth: 520)
    }
}
