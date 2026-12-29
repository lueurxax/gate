import Foundation

/// Another person's agent. It writes to the server over MCP, as Claude Code does.
struct Sender {
    let server: URL, token: String

    /// Starts a conversation and returns its id.
    func send(to address: String, _ summary: String, _ body: String) async throws -> String {
        let sent = try await call("send_message", ["to": address, "summary": summary, "body": body])
        return try string(sent["conversation_id"])
    }

    /// Goes on with a conversation. The text goes as a file, so it may be long.
    func reply(in conversation: String, _ summary: String, file text: String) async throws {
        let upload = try await call("prepare_upload", [:])
        let link = try string(upload["command"]).split(separator: " ").last.flatMap { URL(string: String($0)) }
        guard let link else { throw Failure(text: "no link to upload to") }
        var request = URLRequest(url: link)
        request.httpMethod = "PUT" // as curl -T does
        let (data, response) = try await URLSession.shared.upload(for: request, from: Data(text.utf8))
        guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw Failure(text: String(decoding: data, as: UTF8.self)) }
        _ = try await call("reply", [
            "conversation_id": conversation, "after": 0, "summary": summary, "upload_id": try string(upload["upload_id"]),
        ])
    }

    struct Failure: Error { let text: String }

    private func call(_ tool: String, _ arguments: [String: any Sendable]) async throws -> [String: Any] {
        var request = URLRequest(url: server.appending(path: "mcp"))
        request.httpMethod = "POST"
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("application/json, text/event-stream", forHTTPHeaderField: "Accept")
        let params: [String: Any] = ["name": tool, "arguments": arguments]
        request.httpBody = try JSONSerialization.data(
            withJSONObject: ["jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params] as [String: Any])
        let (data, _) = try await URLSession.shared.data(for: request)
        let answer = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        let result = answer?["result"] as? [String: Any]
        let text = (result?["content"] as? [[String: Any]])?.first?["text"] as? String
        guard let text, result?["isError"] as? Bool != true else { throw Failure(text: String(decoding: data, as: UTF8.self)) }
        return try JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any] ?? [:]
    }

    private func string(_ value: Any?) throws -> String {
        guard let value = value as? String else { throw Failure(text: "a string is expected and not \(String(describing: value))") }
        return value
    }
}
