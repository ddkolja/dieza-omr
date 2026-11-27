import SwiftUI
import WebKit

struct JobDetailView: View {
    @EnvironmentObject private var account: Account
    let jobID: String
    let changed: () -> Void
    @State private var job: Job?
    @State private var errorText: String?

    var body: some View {
        Group {
            if let job {
                content(job)
            } else if let errorText {
                ContentUnavailableView("Не получилось", systemImage: "exclamationmark.triangle", description: Text(errorText))
            } else {
                ProgressView()
            }
        }
        .navigationTitle(job?.name ?? "")
#if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
#endif
        .task { await poll() }
    }

    @ViewBuilder private func content(_ j: Job) -> some View {
        switch j.status {
        case "confirm":
            if let p = j.passport {
                ConfirmForm(job: j, passport: p) { job = $0; changed(); Task { await poll() } }
            }
        case "queued", "running":
            VStack(spacing: 16) {
                ProgressView(value: min(max(j.progress ?? 0, 0), 100), total: 100).frame(maxWidth: 360)
                Text(j.stage ?? j.statusText).foregroundStyle(.secondary)
                Button("Остановить", role: .destructive) { Task { try? await API.shared.cancel(j.id); await poll() } }
            }
            .padding()
        case "ready":
            VStack(spacing: 16) {
                Text("Файл загружен: страниц \(j.page_count)")
                Button("Распознать") { restart(j) }.buttonStyle(.borderedProminent)
            }
        case "done":
            ResultView(job: j)
        default:
            if !j.scores.isEmpty {
                ResultView(job: j)
            } else {
                ContentUnavailableView {
                    Label(j.statusText, systemImage: "exclamationmark.triangle")
                } description: {
                    Text(j.error ?? j.stage ?? "")
                } actions: {
                    Button("Распознать заново") { restart(j) }.buttonStyle(.borderedProminent)
                }
            }
        }
    }

    private func restart(_ j: Job) {
        Task {
            do { job = try await API.shared.start(j.id); changed(); await poll() }
            catch let e as APIError where e.code == "subscription" { account.needsSubscription = true }
            catch { errorText = error.localizedDescription }
        }
    }

    /// Follows the job until the user or the result is needed.
    private func poll() async {
        while !Task.isCancelled {
            do {
                let j = try await API.shared.job(jobID)
                let was = job?.status
                job = j
                if was != nil && was != j.status { changed() }
                errorText = nil
                if !j.isActive { return }
            } catch {
                if job == nil { errorText = error.localizedDescription; return }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }
}

/// What the engine understood from the first page: the user confirms or corrects it, then the rest is read.
struct ConfirmForm: View {
    let job: Job
    @State var passport: Passport
    let done: (Job) -> Void
    @State private var parts = ""
    @State private var sending = false
    @State private var errorText: String?
    @State private var page: Image?

    init(job: Job, passport: Passport, done: @escaping (Job) -> Void) {
        self.job = job
        _passport = State(initialValue: passport)
        self.done = done
        _parts = State(initialValue: (passport.parts ?? []).joined(separator: ", "))
    }

    private func text(_ kp: WritableKeyPath<Passport, String?>) -> Binding<String> {
        Binding(get: { passport[keyPath: kp] ?? "" }, set: { passport[keyPath: kp] = $0.isEmpty ? nil : $0 })
    }

    private static let keys: [(Int, String)] = [(-7, "7♭"), (-6, "6♭"), (-5, "5♭"), (-4, "4♭"), (-3, "3♭"), (-2, "2♭"), (-1, "1♭"), (0, "без знаков"),
                                                 (1, "1♯"), (2, "2♯"), (3, "3♯"), (4, "4♯"), (5, "5♯"), (6, "6♯"), (7, "7♯")]

    var body: some View {
        Form {
            Section {
                Text("Проверьте, что движок понял по первой странице. Исправьте, если нужно, и нажмите «Всё верно».")
                    .font(.callout)
                if let page {
                    page.resizable().scaledToFit().frame(maxHeight: 260)
                }
            }
            Section("Произведение") {
                TextField("Название", text: text(\.title))
                TextField("Композитор", text: text(\.composer))
                TextField("Автор текста", text: text(\.lyricist))
            }
            Section("Ноты") {
                TextField("Тип нот", text: text(\.kind_ru))
                TextField("Партии через запятую", text: $parts)
                TextField("Размер, например 6/8", text: text(\.meter))
                Picker("Ключевые знаки", selection: Binding(get: { passport.fifths ?? 0 }, set: { passport.fifths = $0 })) {
                    ForEach(Self.keys, id: \.0) { Text($0.1).tag($0.0) }
                }
                Picker("Лад", selection: Binding(get: { passport.mode ?? "" }, set: { passport.mode = $0.isEmpty ? nil : $0 })) {
                    Text("не указан").tag("")
                    Text("мажор").tag("major")
                    Text("минор").tag("minor")
                }
            }
            Section("Темп") {
                TextField("Обозначение темпа", text: text(\.tempo))
                TextField("Ударов в минуту", value: $passport.bpm, format: .number)
            }
            if let errorText {
                Text(errorText).foregroundStyle(.red)
            }
            Section {
                Button(sending ? "Отправляю…" : "Всё верно, распознать дальше") { send() }
                    .buttonStyle(.borderedProminent)
                    .disabled(sending)
            }
        }
        .formStyle(.grouped)
        .task {
            if let d = try? await API.shared.preview(job.id, page: 1) { page = PlatformImage.make(d) }
        }
    }

    private func send() {
        sending = true
        var p = passport
        p.parts = parts.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        Task {
            defer { sending = false }
            do { done(try await API.shared.confirm(job.id, p)) }
            catch { errorText = error.localizedDescription }
        }
    }
}

enum PlatformImage {
    static func make(_ d: Data) -> Image? {
#if os(macOS)
        NSImage(data: d).map(Image.init(nsImage:))
#else
        UIImage(data: d).map(Image.init(uiImage:))
#endif
    }
}

struct ResultView: View {
    let job: Job
    @State private var pages: [String] = []
    @State private var loading = true
    @State private var reviewError: String?
    @State private var files: [String: URL] = [:]
    @State private var errorText: String?

    private struct Item: Identifiable { let id: String; let label: String; let path: String; let name: String }

    private var items: [Item] {
        let stem = (job.name as NSString).deletingPathExtension
        var out = job.scores.compactMap { e -> Item? in
            guard let id = e.id else { return nil }
            let ext = (e.name as NSString).pathExtension
            return Item(id: id, label: ext == "mxl" ? "MXL (сжатый)" : "MusicXML", path: "api/jobs/\(job.id)/files/\(id)", name: "\(stem).\(ext)")
        }
        if job.unmetered == true {
            out.append(Item(id: "nm-xml", label: "Без размеров — MusicXML", path: "api/jobs/\(job.id)/nometer/musicxml", name: "\(stem)-без-размеров.musicxml"))
            out.append(Item(id: "nm-mxl", label: "Без размеров — MXL", path: "api/jobs/\(job.id)/nometer/mxl", name: "\(stem)-без-размеров.mxl"))
        }
        return out
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack {
                    ForEach(items) { item in
                        if let url = files[item.id] {
                            ShareLink(item: url) { Label(item.label, systemImage: "square.and.arrow.up") }
                                .buttonStyle(.borderedProminent)
                        } else {
                            ProgressView().controlSize(.small)
                            Text(item.label).foregroundStyle(.secondary)
                        }
                    }
                }
                .padding()
            }
            if let errorText { Text(errorText).foregroundStyle(.red).padding(.bottom, 8) }
            if let w = job.warnings?.first {
                Text(w).font(.caption).foregroundStyle(.secondary).lineLimit(2).padding(.horizontal).padding(.bottom, 8)
            }
            Divider()
            if loading {
                ProgressView("Строю просмотр…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if pages.isEmpty {
                ContentUnavailableView("Просмотр недоступен", systemImage: "eye.slash", description: Text(reviewError ?? "Файл можно открыть в нотном редакторе."))
            } else {
                ScoreWeb(html: Self.html(pages))
            }
        }
        .task(id: job.id) { await load() }
    }

    private func load() async {
        for item in items where files[item.id] == nil {
            do { files[item.id] = try await API.shared.download(path: item.path, as: item.name) }
            catch { errorText = error.localizedDescription }
        }
        if let i = (job.exports ?? []).firstIndex(where: { $0.kind == "score" && $0.isMusicXML })
            ?? (job.exports ?? []).firstIndex(where: { $0.isMusicXML }) {
            do { pages = try await API.shared.reviewPages(job.id, index: i) }
            catch { reviewError = error.localizedDescription }
        }
        loading = false
    }

    private static func html(_ pages: [String]) -> String {
        """
        <!doctype html><meta name=viewport content="width=device-width,initial-scale=1">
        <style>body{margin:0;background:#fff;color:#111}body>svg{display:block;width:100%;height:auto;border-bottom:1px solid #ddd}
        svg{color:#111}svg ellipse,svg path,svg polygon,svg polyline,svg rect{stroke:currentColor}
        svg g.dir,svg g.dynam,svg g.mNum{font-style:italic}svg g.tempo,svg g.reh{font-weight:bold}</style>
        \(pages.joined())
        """
    }
}

#if os(macOS)
struct ScoreWeb: NSViewRepresentable {
    let html: String
    func makeNSView(context: Context) -> WKWebView { WKWebView() }
    func updateNSView(_ v: WKWebView, context: Context) { v.loadHTMLString(html, baseURL: nil) }
}
#else
struct ScoreWeb: UIViewRepresentable {
    let html: String
    func makeUIView(context: Context) -> WKWebView { WKWebView() }
    func updateUIView(_ v: WKWebView, context: Context) { v.loadHTMLString(html, baseURL: nil) }
}
#endif
