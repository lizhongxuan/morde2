import Foundation

@main
enum MordeOpenMausBotContractTests {
    static func main() throws {
        let base: [String: Any] = [
            "title": "Run command?", "subtitle": "echo local-test", "tool": "Bash",
            "options": ["Allow", "Deny"], "requestId": "request-123", "requestType": "permission"
        ]
        func card(_ changes: [String: Any] = [:], remove: [String] = []) throws -> MordeOpenMausCard {
            var value = base
            changes.forEach { value[$0.key] = $0.value }
            remove.forEach { value.removeValue(forKey: $0) }
            return try JSONDecoder().decode(MordeOpenMausCard.self, from: JSONSerialization.data(withJSONObject: value))
        }
        let ordinary = try card()
        precondition(ordinary.canRespond)
        let refused = try [
            card(["requestType": "question"]), card(["answered": "allow"]), card(["expired": true]),
            card(["stopped": true]), card(["dismissed": true]), card(["held": "awaiting review"]),
            card(["skillRequest": ["action": "update"]]), card(["unknownFutureField": true]),
            card(remove: ["options"]), card(["subtitle": ""]), card(["options": []]),
            card(["options": ["Allow"]]), card(["options": ["Allow", "Always allow"]]),
            card(["answered": true]), card(["held": ["reason": "pending"]]),
        ]
        precondition(refused.allSatisfy { !$0.canRespond })
        print("OpenMausBot ordinary approval policy: 16 checks passed")
    }
}
