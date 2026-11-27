import ImageIO
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct JobsView: View {
    @State private var jobs: [Job] = []
    @State private var selection: String?
    @State private var showFiles = false
    @State private var showCamera = false
    @State private var showPhotos = false
    @State private var showAccount = false
    @EnvironmentObject private var account: Account
    @State private var photos: [PhotosPickerItem] = []
    @State private var busy = false
    @State private var errorText: String?

    var body: some View {
        NavigationSplitView {
            List(jobs, selection: $selection) { j in
                NavigationLink(value: j.id) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(j.name).lineLimit(2)
                        Text(j.statusText).font(.caption).foregroundStyle(j.status == "error" ? .red : .secondary)
                    }
                }
                .contextMenu {
                    Button("Удалить", role: .destructive) { remove(j) }
                }
                .swipeActions {
                    Button("Удалить", role: .destructive) { remove(j) }
                }
            }
            .overlay {
                if jobs.isEmpty && !busy {
                    ContentUnavailableView("Нот пока нет", systemImage: "music.note.list",
                                           description: Text("Добавьте PDF или фото нот кнопкой «+»."))
                }
            }
            .navigationTitle("Dieza ScoreOMR")
#if os(macOS)
            .navigationSplitViewColumnWidth(min: 240, ideal: 280)
#endif
            .toolbar {
                ToolbarItem(placement: .secondaryAction) {
                    Button { showAccount = true } label: { Label("Аккаунт", systemImage: "person.crop.circle") }
                }
                ToolbarItem(placement: .primaryAction) {
                    if busy {
                        ProgressView()
                    } else {
                        addMenu
                    }
                }
            }
            .refreshable { await reload() }
        } detail: {
            if let selection {
                JobDetailView(jobID: selection) { Task { await reload() } }
                    .id(selection)
            } else {
                ContentUnavailableView("Выберите ноты", systemImage: "music.quarternote.3",
                                       description: Text("Или добавьте новые кнопкой «+»."))
            }
        }
        .fileImporter(isPresented: $showFiles, allowedContentTypes: [.pdf, .image], allowsMultipleSelection: true) { result in
            if case .success(let urls) = result { add(urls: urls) }
        }
        .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: 40, matching: .images)
        .onChange(of: photos) { _, items in
            guard !items.isEmpty else { return }
            let picked = items
            photos = []
            add(photos: picked)
        }
#if os(iOS)
        .fullScreenCover(isPresented: $showCamera) {
            DocumentScanner { images in
                showCamera = false
                if !images.isEmpty { add(scans: images) }
            }
            .ignoresSafeArea()
        }
#endif
        .sheet(isPresented: $showAccount) { AccountView() }
        .alert("Не получилось", isPresented: Binding(get: { errorText != nil }, set: { if !$0 { errorText = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(errorText ?? "")
        }
        .task { await reload() }
    }

    private var addMenu: some View {
        Menu {
            Button { showFiles = true } label: { Label("Файлы (PDF, картинки)", systemImage: "doc") }
#if os(iOS)
            if DocumentScanner.isSupported {
                Button { showCamera = true } label: { Label("Сфотографировать", systemImage: "camera") }
            }
#endif
            Button { showPhotos = true } label: { Label("Из фотографий", systemImage: "photo.on.rectangle") }
        } label: {
            Label("Добавить ноты", systemImage: "plus")
        }
    }

    private func reload() async {
        do { jobs = try await API.shared.jobs() } catch { errorText = error.localizedDescription }
#if DEBUG
        if selection == nil, let id = UserDefaults.standard.string(forKey: "demoSelect") { selection = id }
#endif
    }

    private func remove(_ j: Job) {
        Task {
            do {
                try await API.shared.delete(j.id)
                if selection == j.id { selection = nil }
                await reload()
            } catch { errorText = error.localizedDescription }
        }
    }

    private func add(urls: [URL]) {
        submit {
            try urls.map { url in
                let ok = url.startAccessingSecurityScopedResource()
                defer { if ok { url.stopAccessingSecurityScopedResource() } }
                return try FileImage.upload(name: url.lastPathComponent, data: Data(contentsOf: url))
            }
        }
    }

    private func add(photos items: [PhotosPickerItem]) {
        submit {
            var out: [UploadFile] = []
            for (i, item) in items.enumerated() {
                guard let data = try await item.loadTransferable(type: Data.self) else { continue }
                out.append(try FileImage.jpeg(name: "Фото \(i + 1).jpg", data: data))
            }
            return out
        }
    }

#if os(iOS)
    private func add(scans images: [UIImage]) {
        submit {
            images.enumerated().compactMap { i, img in
                img.jpegData(compressionQuality: 0.9).map { UploadFile(name: "Снимок \(i + 1).jpg", data: $0) }
            }
        }
    }
#endif

    private func submit(_ files: @escaping () async throws -> [UploadFile]) {
        busy = true
        Task {
            defer { busy = false }
            do {
                let f = try await files()
                guard !f.isEmpty else { return }
                let job = try await API.shared.upload(f)
                await reload()
                selection = job.id
                do { _ = try await API.shared.start(job.id); await reload() }
                catch let e as APIError where e.code == "subscription" { account.needsSubscription = true }
            } catch { errorText = error.localizedDescription }
        }
    }
}

enum FileImage {
    /// The server takes PDF and the common image formats; HEIC and the like go as JPEG.
    static func upload(name: String, data: Data) throws -> UploadFile {
        let ext = (name as NSString).pathExtension.lowercased()
        if ["pdf", "png", "jpg", "jpeg", "tif", "tiff", "webp", "bmp", "gif"].contains(ext),
           ext == "pdf" || !isHEIC(data) {
            return UploadFile(name: name, data: data)
        }
        return try jpeg(name: name, data: data)
    }

    /// JPEG without metadata: a photo's location and the like are not needed to read the notes.
    static func jpeg(name: String, data: Data) throws -> UploadFile {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil),
              let img = CGImageSourceCreateImageAtIndex(src, 0, nil) else {
            throw APIError(message: "Файл «\(name)» не удалось прочитать")
        }
        let out = NSMutableData()
        guard let dst = CGImageDestinationCreateWithData(out, UTType.jpeg.identifier as CFString, 1, nil) else {
            throw APIError(message: "Файл «\(name)» не удалось преобразовать")
        }
        let orientation = (CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any])?[kCGImagePropertyOrientation] ?? 1
        CGImageDestinationAddImage(dst, img, [kCGImagePropertyOrientation: orientation] as CFDictionary)
        CGImageDestinationFinalize(dst)
        return UploadFile(name: (name as NSString).deletingPathExtension + ".jpg", data: out as Data)
    }

    private static func isHEIC(_ d: Data) -> Bool {
        d.count > 12 && String(decoding: d[4..<12], as: UTF8.self).hasPrefix("ftyphe")
    }
}

#if os(iOS)
import VisionKit

struct DocumentScanner: UIViewControllerRepresentable {
    static var isSupported: Bool { VNDocumentCameraViewController.isSupported }
    let done: ([UIImage]) -> Void

    func makeUIViewController(context: Context) -> VNDocumentCameraViewController {
        let c = VNDocumentCameraViewController()
        c.delegate = context.coordinator
        return c
    }
    func updateUIViewController(_ c: VNDocumentCameraViewController, context: Context) {}
    func makeCoordinator() -> Coordinator { Coordinator(done: done) }

    final class Coordinator: NSObject, VNDocumentCameraViewControllerDelegate {
        let done: ([UIImage]) -> Void
        init(done: @escaping ([UIImage]) -> Void) { self.done = done }
        func documentCameraViewController(_ c: VNDocumentCameraViewController, didFinishWith scan: VNDocumentCameraScan) {
            done((0..<scan.pageCount).map { scan.imageOfPage(at: $0) })
        }
        func documentCameraViewControllerDidCancel(_ c: VNDocumentCameraViewController) { done([]) }
        func documentCameraViewController(_ c: VNDocumentCameraViewController, didFailWithError error: Error) { done([]) }
    }
}
#endif
