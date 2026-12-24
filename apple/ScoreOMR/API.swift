import Foundation

/// Client of the Dieza engine on omr.dieza.net. The visitor's workspace is the server's cookie (a year long).
struct APIError: LocalizedError {
    let message: String
    var code: String? = nil
    var errorDescription: String? { message }
}

struct Export: Codable, Identifiable, Hashable {
    let name: String
    let id: String?
    let kind: String?
    var isMusicXML: Bool { name.hasSuffix(".musicxml") }

    enum CodingKeys: String, CodingKey { case name, id, kind }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        kind = try c.decodeIfPresent(String.self, forKey: .kind)
        if let s = try? c.decodeIfPresent(String.self, forKey: .id) {
            id = s
        } else if let n = try? c.decodeIfPresent(Int64.self, forKey: .id) {
            id = String(n)
        } else {
            id = nil
        }
    }
}

struct Passport: Codable, Hashable {
    var title: String?
    var composer: String?
    var lyricist: String?
    var kind_ru: String?
    var parts: [String]?
    var meter: String?
    var fifths: Int?
    var mode: String?
    var tempo: String?
    var bpm: Int?
    var language: String?
}

struct Job: Codable, Identifiable, Hashable {
    let id: String
    let name: String
    let status: String
    let stage: String?
    let progress: Double?
    let page_count: Int
    let created_at: Double?
    let error: String?
    let warnings: [String]?
    let exports: [Export]?
    let passport: Passport?
    let unmetered: Bool?

    var isActive: Bool { status == "queued" || status == "running" }
    var scores: [Export] {
        (exports ?? []).filter { $0.kind == "score" || ($0.kind == nil && ($0.name.hasSuffix(".musicxml") || $0.name.hasSuffix(".mxl"))) }
    }
    var statusText: String {
        switch status {
        case "ready": return "Загружено"
        case "queued": return "В очереди"
        case "running": return "Распознаётся"
        case "confirm": return "Нужна проверка"
        case "done": return "Готово"
        case "error": return "Ошибка"
        case "interrupted": return "Остановлено"
        default: return status
        }
    }
}

struct UploadFile {
    let name: String
    let data: Data
}

struct API {
    static let shared = API()
    /// The App Store subscription's signed transaction; the server opens recognition with it (app/appstore.py).
    nonisolated(unsafe) static var entitlement: String?
    /// The account's sign-in token (Account.swift).
    nonisolated(unsafe) static var token: String?
    let base = URL(string: "https://omr.dieza.net")!
    private let session: URLSession = {
        let c = URLSessionConfiguration.default
        c.httpCookieStorage = .shared
        c.httpCookieAcceptPolicy = .always
        c.timeoutIntervalForRequest = 300
        return URLSession(configuration: c)
    }()

    private func send(_ method: String, _ path: String, json: Encodable? = nil) async throws -> Data {
        var r = URLRequest(url: base.appending(path: path))
        r.httpMethod = method
        if let json {
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
            r.httpBody = try JSONEncoder().encode(json)
        }
        return try await run(r)
    }

    private func run(_ r: URLRequest) async throws -> Data {
        var r = r
        if let e = API.entitlement { r.setValue(e, forHTTPHeaderField: "X-Dieza-AppStore") }
        if let t = API.token { r.setValue("Bearer \(t)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await session.data(for: r)
        guard let http = resp as? HTTPURLResponse else { throw APIError(message: "Нет ответа сервера") }
        guard (200..<300).contains(http.statusCode) else {
            struct Detail: Decodable { let detail: String; let code: String? }
            let d = try? JSONDecoder().decode(Detail.self, from: data)
            throw APIError(message: d?.detail ?? "Ошибка сервера (\(http.statusCode))", code: d?.code)
        }
        return data
    }

    func me() async throws -> Account.Me {
        try JSONDecoder().decode(Account.Me.self, from: await send("GET", "api/me"))
    }

    func signInApple(_ jwt: String, name: String?) async throws -> String {
        struct Body: Encodable { let identity_token: String; let name: String? }
        struct Out: Decodable { let token: String }
        return try JSONDecoder().decode(Out.self, from: await send("POST", "api/auth/apple", json: Body(identity_token: jwt, name: name))).token
    }

    func deleteMe() async throws {
        _ = try await send("DELETE", "api/me")
    }

    func jobs() async throws -> [Job] {
        try JSONDecoder().decode([Job].self, from: await send("GET", "api/jobs"))
    }

    func job(_ id: String) async throws -> Job {
        try JSONDecoder().decode(Job.self, from: await send("GET", "api/jobs/\(id)"))
    }

    func upload(_ files: [UploadFile]) async throws -> Job {
        let boundary = "dieza-\(UUID().uuidString)"
        var body = Data()
        for f in files {
            let name = f.name.replacingOccurrences(of: "\"", with: "'")
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"files\"; filename=\"\(name)\"\r\nContent-Type: application/octet-stream\r\n\r\n".utf8))
            body.append(f.data)
            body.append(Data("\r\n".utf8))
        }
        body.append(Data("--\(boundary)--\r\n".utf8))
        var r = URLRequest(url: base.appending(path: "api/jobs"))
        r.httpMethod = "POST"
        r.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        r.httpBody = body
        return try JSONDecoder().decode(Job.self, from: await run(r))
    }

    func start(_ id: String) async throws -> Job {
        struct Start: Encodable { let pages = "all"; let language = "auto"; let layout = "original" }
        return try JSONDecoder().decode(Job.self, from: await send("POST", "api/jobs/\(id)/start", json: Start()))
    }

    func confirm(_ id: String, _ p: Passport) async throws -> Job {
        try JSONDecoder().decode(Job.self, from: await send("POST", "api/jobs/\(id)/confirm", json: p))
    }

    func cancel(_ id: String) async throws {
        _ = try await send("POST", "api/jobs/\(id)/cancel")
    }

    func delete(_ id: String) async throws {
        _ = try await send("DELETE", "api/jobs/\(id)")
    }

    func preview(_ id: String, page: Int) async throws -> Data {
        var c = URLComponents(url: base.appending(path: "api/jobs/\(id)/preview/\(page)"), resolvingAgainstBaseURL: false)!
        c.queryItems = [URLQueryItem(name: "thumbnail", value: "true")]
        return try await run(URLRequest(url: c.url!))
    }

    /// Downloads a result into a temporary file named for the user, ready to share or save.
    func download(path: String, as name: String) async throws -> URL {
        let data = try await send("GET", path)
        let dir = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let url = dir.appending(path: name.replacingOccurrences(of: "/", with: "-"))
        try data.write(to: url)
        return url
    }

    /// The typeset score as SVG pages.
    func reviewPages(_ id: String, index: Int) async throws -> [String] {
        let data = try await send("GET", "api/jobs/\(id)/review/\(index)")
        guard let o = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let key = o["key"] as? String else { throw APIError(message: "Просмотр недоступен") }
        let count = (o["page_count"] as? Int) ?? (o["pages"] as? [Any])?.count ?? (o["pages"] as? Int) ?? 0
        var pages: [String] = []
        for n in 1...max(1, min(count, 32)) {
            pages.append(String(decoding: try await send("GET", "api/jobs/\(id)/review/\(key)/\(n).svg"), as: UTF8.self))
        }
        return pages
    }
}
