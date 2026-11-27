import StoreKit
import SwiftUI

/// The monthly subscription, first week free (both set in App Store Connect).
@MainActor
final class Store: ObservableObject {
    static let productID = "net.dieza.scoreomr.monthly"
    @Published var product: Product?
    @Published var subscribed = false
    @Published var loaded = false
    @Published var errorText: String?
    private var updates: Task<Void, Never>?

    init() {
        updates = Task { [weak self] in
            for await _ in Transaction.updates { await self?.refresh() }
        }
        Task { await load() }
    }

    func load() async {
        do {
            product = try await Product.products(for: [Self.productID]).first
            errorText = product == nil ? "Подписка сейчас недоступна. Попробуйте позже." : nil
        } catch {
            errorText = error.localizedDescription
        }
        await refresh()
        loaded = true
    }

    func refresh() async {
#if DEBUG
        // store screenshots: a demo workspace without a purchase
        if let c = UserDefaults.standard.string(forKey: "demoCookie") {
            HTTPCookieStorage.shared.cookies?.forEach { HTTPCookieStorage.shared.deleteCookie($0) }
            HTTPCookieStorage.shared.setCookie(HTTPCookie(properties: [.domain: "omr.dieza.net", .path: "/", .name: "omr_visitor", .value: c, .secure: "TRUE", .expires: Date().addingTimeInterval(86400)])!)
            subscribed = true
            return
        }
        if UserDefaults.standard.bool(forKey: "demoPaywall") { errorText = nil; return }
        if UserDefaults.standard.bool(forKey: "demoUnlocked") { subscribed = true; return }
#endif
        var active = false
        var jws: String?
        for await r in Transaction.currentEntitlements {
            if case .verified(let t) = r, t.productID == Self.productID, t.revocationDate == nil {
                active = true
                jws = r.jwsRepresentation
            }
        }
        API.entitlement = jws
        subscribed = active
    }

    func buy(account: UUID?) async {
        guard let product else { return }
        do {
            let options: Set<Product.PurchaseOption> = account.map { [.appAccountToken($0)] } ?? []
            if case .success(let r) = try await product.purchase(options: options), case .verified(let t) = r {
                await t.finish()
            }
            await refresh()
        } catch {
            errorText = error.localizedDescription
        }
    }

    func restore() async {
        do { try await AppStore.sync() } catch { errorText = error.localizedDescription }
        await refresh()
    }
}

struct PaywallView: View {
    @EnvironmentObject private var store: Store
    @EnvironmentObject private var account: Account
    @Environment(\.dismiss) private var dismiss
    @State private var busy = false

    private var canBuy: Bool {
#if DEBUG
        if UserDefaults.standard.bool(forKey: "demoPaywall") { return true }
#endif
        return store.product != nil
    }

    private var priceLine: String {
        guard let p = store.product else { return "Первая неделя бесплатно, затем 5 € в месяц" }
        return "Первая неделя бесплатно, затем \(p.displayPrice) в месяц"
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 18) {
                Text("♯").font(.system(size: 56, weight: .bold)).foregroundStyle(.tint)
                Text("Распознавание нот").font(.title.bold())
                VStack(alignment: .leading, spacing: 10) {
                    Label("PDF и фото нот превращаются в MusicXML", systemImage: "doc.viewfinder")
                    Label("Файлы открываются в Sibelius, MuseScore и Finale", systemImage: "music.note.list")
                    Label("Хор, клавир, песни и другие ноты", systemImage: "music.quarternote.3")
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Text(priceLine).font(.headline).multilineTextAlignment(.center)
                Button {
                    busy = true
                    Task {
                        await store.buy(account: account.appAccountToken); busy = false; await account.refresh()
                        if store.subscribed || account.me?.entitled == true { account.needsSubscription = false }
                    }
                } label: {
                    Text(busy ? "Подождите…" : "Попробовать бесплатно").frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .disabled(!canBuy || busy)
                Button("Восстановить покупку") {
                    Task { await store.restore(); await account.refresh() }
                }
                Button("Не сейчас") { account.needsSubscription = false }
                if let e = store.errorText { Text(e).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
                Text("Подписка продлевается автоматически каждый месяц, плата списывается с учётной записи Apple. Отменить можно в настройках подписок не позже чем за 24 часа до конца текущего периода. Неиспользованная часть бесплатной недели сгорает при оформлении.")
                    .font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center)
                HStack(spacing: 16) {
                    Link("Условия использования", destination: URL(string: "https://www.apple.com/legal/internet-services/itunes/dev/stdeula/")!)
                    Link("Конфиденциальность", destination: URL(string: "https://omr.dieza.net/privacy")!)
                }
                .font(.caption)
            }
            .padding(24)
            .frame(maxWidth: 520)
            .frame(maxWidth: .infinity)
        }
    }
}
