import EndpointSecurity
import PreenMonitorCore

/// The one place that reads the arguments of a program. The check of the sources allows it nowhere else, and
/// nothing in the app reads the environment of a program.
enum ESArguments {
    /// Call while the message is being handled: it keeps no pointer into it.
    static func read(_ message: UnsafePointer<es_message_t>) -> (args: [String], cut: Bool) {
        // The library gets a pointer into the message itself, never to a copy of the event: its header does
        // not say that a copy works. The members of the union `event` all begin where it begins.
        guard let event = message.pointer(to: \.event) else { return ([], true) }
        let exec = UnsafeRawPointer(event).assumingMemoryBound(to: es_event_exec_t.self)
        let count = Int(clamping: es_exec_arg_count(exec))
        return followArguments(count: count) { index in
            let token = es_exec_arg(exec, UInt32(index))
            guard let data = token.data else { return [] }
            return data.withMemoryRebound(to: UInt8.self, capacity: token.length) {
                [UInt8](UnsafeBufferPointer(start: $0, count: min(token.length, followMaxArgsBytes + 1)))
            }
        }
    }
}
