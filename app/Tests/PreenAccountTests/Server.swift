import Foundation
import Network

/// A made-up Odin on 127.0.0.1, one request a connection.
final class Server: @unchecked Sendable {
    struct Request {
        var method: String
        var path: String
        var head: String
        var body: String
    }

    struct Answer {
        var status = 200
        var headers: [String: String] = [:]
        var body = Data()
        /// Waits before the answer, in seconds.
        var delay = 0.0
        /// A length said that the body does not have, and the body sent again every 50 ms.
        var length: Int?
        var repeats = 0
        static func json(_ text: String, status: Int = 200) -> Answer {
            Answer(status: status, headers: ["Content-Type": "application/json"], body: Data(text.utf8))
        }
        static func error(_ status: Int, _ code: String, details: String = "{}") -> Answer {
            json(#"{"error":{"code":"\#(code)","message":"SERVER WORDS","request_id":"req_1","details":\#(details)}}"#, status: status)
        }
    }

    private let lock = NSLock()
    private var seen: [Request] = []
    private var routes: [String: Answer] = [:]
    private var sent = 0
    /// How many repeated pieces left the server.
    var pieces: Int { lock.withLock { sent } }
    private let listener: NWListener
    private let queue = DispatchQueue(label: "server")

    var requests: [Request] { lock.withLock { seen } }
    subscript(path: String) -> Answer? {
        get { lock.withLock { routes[path] } }
        set { lock.withLock { routes[path] = newValue } }
    }

    var url: URL { URL(string: "http://127.0.0.1:\(listener.port!.rawValue)")! }

    init() async throws {
        let parameters = NWParameters.tcp
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        listener = try NWListener(using: parameters)
        listener.newConnectionHandler = { [weak self] c in
            guard let self else { return }
            c.start(queue: self.queue)
            self.read(c, Data())
        }
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            listener.stateUpdateHandler = { [listener] state in
                if case .ready = state {
                    listener.stateUpdateHandler = nil
                    done.resume()
                }
            }
            listener.start(queue: queue)
        }
    }

    func stop() { listener.cancel() }

    /// Stops and returns when the port is closed, for tests that need a server that is gone.
    func stopped() async {
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            listener.stateUpdateHandler = { [listener] state in
                if case .cancelled = state {
                    listener.stateUpdateHandler = nil
                    done.resume()
                }
            }
            listener.cancel()
        }
    }

    private func read(_ c: NWConnection, _ before: Data) {
        c.receive(minimumIncompleteLength: 1, maximumLength: 1 << 16) { [weak self] data, _, end, error in
            guard let self else { return }
            let all = before + (data ?? Data())
            if let split = all.range(of: Data("\r\n\r\n".utf8)) {
                let head = String(decoding: all[..<split.lowerBound], as: UTF8.self)
                let length = head.lowercased().split(separator: "\r\n")
                    .first { $0.hasPrefix("content-length:") }
                    .flatMap { Int($0.dropFirst(15).trimmingCharacters(in: .whitespaces)) } ?? 0
                if all.count - split.upperBound >= length {
                    let line = head.split(separator: "\r\n").first?.split(separator: " ") ?? []
                    guard line.count > 1 else { return c.cancel() }
                    let target = String(line[1])
                    let path = String(target.prefix { $0 != "?" })
                    let answer = self.lock.withLock {
                        self.seen.append(Request(method: String(line[0]), path: target, head: head,
                                                 body: String(decoding: all[split.upperBound...], as: UTF8.self)))
                        return self.routes[path] ?? .error(404, "not_found")
                    }
                    return self.send(c, answer)
                }
            }
            if end || error != nil { return c.cancel() }
            self.read(c, all)
        }
    }

    private func send(_ c: NWConnection, _ answer: Answer) {
        var head = "HTTP/1.1 \(answer.status) X\r\nConnection: close\r\nContent-Length: \(answer.length ?? answer.body.count)\r\n"
        for (name, value) in answer.headers { head += "\(name): \(value)\r\n" }
        let first = Data((head + "\r\n").utf8) + answer.body
        queue.asyncAfter(deadline: .now() + answer.delay) { [weak self] in
            c.send(content: first, completion: .contentProcessed { error in
                guard error == nil, answer.repeats > 0 else { return c.cancel() }
                self?.again(c, answer.body, answer.repeats)
            })
        }
    }

    private func again(_ c: NWConnection, _ body: Data, _ left: Int) {
        queue.asyncAfter(deadline: .now() + 0.05) { [weak self] in
            c.send(content: body, completion: .contentProcessed { error in
                if error == nil, let self { self.lock.withLock { self.sent += 1 } }
                guard error == nil, left > 1 else { return c.cancel() }
                self?.again(c, body, left - 1)
            })
        }
    }
}
