import XCTest
@testable import MordeTaskPolicies

private struct MordeOpenMausRoutineEnabledReceiptFixture: Decodable {
    let bot_id: String
    let id: String
    let enabled: Bool
    let updated_at: Int64
    let next_run_at: Int64?
}

final class MordeOpenMausBotContractTests: XCTestCase {
    func testProjectConversationCapabilityRequiresTheExactAdvertisedFeature() {
        XCTAssertTrue(MordeOpenMausProjectConversationCapability.isAvailable([
            "openmausbot_project_conversation_v1",
        ]))
        XCTAssertFalse(MordeOpenMausProjectConversationCapability.isAvailable([]))
        XCTAssertFalse(MordeOpenMausProjectConversationCapability.isAvailable([
            "project_budget_execution", "conversation_auto_routing_v1",
        ]))
        XCTAssertFalse(MordeOpenMausProjectConversationCapability.isAvailable([
            "openmausbot_project_conversation_v10", "x_openmausbot_project_conversation_v1",
        ]))
    }

    func testProjectConversationCapabilityStateFailsClosedUntilConfirmed() {
        XCTAssertFalse(MordeOpenMausProjectConversationCapability.isEnabled(nil))
        XCTAssertFalse(MordeOpenMausProjectConversationCapability.isEnabled(false))
        XCTAssertTrue(MordeOpenMausProjectConversationCapability.isEnabled(true))
        XCTAssertTrue(MordeOpenMausProjectConversationCapability.readOnlyMessage.contains(
            "不能创建会话、发送、重试、编辑版本、分叉、审批或停止"))
    }

    func testMordeBusinessBotConversationAndMessageContractsDecode() throws {
        let bots = try JSONDecoder().decode(MordeOpenMausBotList.self, from: Data(#"{"items":[{"id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"Scout","description":"","state":"active"}]}"#.utf8))
        XCTAssertEqual(bots.items.map(\.id), ["bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"])

        let conversations = try JSONDecoder().decode(MordeOpenMausConversationList.self,
            from: Data(#"{"items":[{"id":"c12345678","bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","title":"New chat","state":"active","created_at":"2026-12-13T00:00:00Z","updated_at":"2026-12-13T00:00:00Z"}]}"#.utf8))
        XCTAssertEqual(conversations.items.first?.bot_id, bots.items.first?.id)

        let page = try JSONDecoder().decode(MordeOpenMausMessagePage.self,
            from: Data(#"{"items":[{"id":"message_12345678","role":"user","kind":"text","text":"hello","sendId":"morde_id","client_message_id":"client123456","delivery_state":"queued"}],"deliveries":[{"client_message_id":"client123456","state":"queued","queued":true,"updated_at":"2026-12-13T00:00:00Z"}],"has_more":false,"active_leaf_id":null}"#.utf8))
        XCTAssertEqual(page.items.first?.client_message_id, "client123456")
        XCTAssertEqual(page.items.first?.delivery_state, "queued")
        XCTAssertEqual(page.deliveries.first?.state, "queued")
        XCTAssertTrue(page.deliveries.first?.queued == true)
        XCTAssertNil(page.active_leaf_id)
    }

    func testPendingSendIsAccountScopedAndKeepsTheSameRetryIdentity() throws {
        let scope = String(repeating: "a", count: 64)
        let outgoing = MordeOpenMausPendingSend.make(scopeKey: scope,
            botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", conversationID: "c12345678", text: "synthetic message")

        XCTAssertTrue(outgoing.isValid(for: scope))
        XCTAssertEqual(outgoing.id, outgoing.clientMessageID)
        XCTAssertEqual(outgoing.idempotencyKey, outgoing.clientMessageID)
        XCTAssertFalse(outgoing.isValid(for: String(repeating: "b", count: 64)))

        let encoded = try JSONEncoder().encode(outgoing)
        let restored = try JSONDecoder().decode(MordeOpenMausPendingSend.self, from: encoded)
        XCTAssertEqual(restored.clientMessageID, outgoing.clientMessageID)
        XCTAssertEqual(restored.idempotencyKey, outgoing.idempotencyKey, "a retry reuses the stored request identity")
    }

    func testPendingSendRejectsUnsafeIDsAndEmptyText() {
        let scope = String(repeating: "f", count: 64)
        let unsafeConversation = MordeOpenMausPendingSend(clientMessageID: "client123456", idempotencyKey: "client123456",
            scopeKey: scope, botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", conversationID: "../messages", text: "hello")
        let emptyText = MordeOpenMausPendingSend(clientMessageID: "client123456", idempotencyKey: "client123456",
            scopeKey: scope, botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", conversationID: "c12345678", text: " \n")
        XCTAssertFalse(unsafeConversation.isValid(for: scope))
        XCTAssertFalse(emptyText.isValid(for: scope))
    }

    func testOpenMausBotRequestActionsRequireAnAuthoritativeOrdinaryPendingRequest() throws {
        let permission = try JSONDecoder().decode(MordeOpenMausRequest.self, from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","request_id":"req:123","message_id":"message_12345678","kind":"permission","state":"pending","title":"Allow file access?","summary":"Read one project file","options":["Allow","Deny"],"tool":"read_file","answered":"","answered_text":"","read_only_reason":""}"#.utf8))
        XCTAssertTrue(permission.canRespond)

        let question = try JSONDecoder().decode(MordeOpenMausRequest.self, from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","request_id":"req45678","message_id":"message_12345678","kind":"question","state":"pending","title":"Choose a target","summary":"Which environment?","options":[],"tool":"","answered":"","answered_text":"","read_only_reason":""}"#.utf8))
        XCTAssertTrue(question.canRespond)

        let unexpectedChoices = try JSONDecoder().decode(MordeOpenMausRequest.self,
            from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","request_id":"reqchoices","message_id":"message_12345678","kind":"permission","state":"pending","title":"Unexpected choices","summary":"","options":["Delete", "Allow"],"tool":"delete_file","answered":"","answered_text":"","read_only_reason":""}"#.utf8))
        XCTAssertFalse(unexpectedChoices.canRespond)

        let unsupported = try JSONDecoder().decode(MordeOpenMausRequest.self, from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","request_id":"req78901","message_id":"message_12345678","kind":"unknown","state":"read_only","title":"Unsupported request","summary":"","options":[],"tool":"","answered":"","answered_text":"","read_only_reason":"This request type is read-only in Morde."}"#.utf8))
        XCTAssertFalse(unsupported.canRespond)

        let settled = try JSONDecoder().decode(MordeOpenMausRequest.self, from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","request_id":"reqsettled","message_id":"message_12345678","kind":"permission","state":"settled","title":"Already handled","summary":"","options":[],"tool":"","answered":"Allow","answered_text":"","read_only_reason":""}"#.utf8))
        XCTAssertFalse(settled.canRespond)

        let accepted = try JSONDecoder().decode(MordeOpenMausRequestActionReceipt.self,
            from: Data(#"{"request_id":"req:123","state":"submitted"}"#.utf8))
        let unknown = try JSONDecoder().decode(MordeOpenMausRequestActionReceipt.self,
            from: Data(#"{"client_message_id":"client123456","state":"unknown"}"#.utf8))
        XCTAssertEqual(accepted.state, "submitted")
        XCTAssertEqual(unknown.state, "unknown")
        XCTAssertEqual(unknown.client_message_id, "client123456")
    }

    func testMessageCardRequestIDAcceptsOnlyPathSafeCharacters() throws {
        let valid = try JSONDecoder().decode(MordeOpenMausCard.self,
            from: Data(#"{"requestId":"req:123_abc-xyz.1","requestType":"question"}"#.utf8))
        let unsafe = try JSONDecoder().decode(MordeOpenMausCard.self,
            from: Data(#"{"requestId":"../request","requestType":"question"}"#.utf8))
        XCTAssertTrue(valid.hasRequestIdentity)
        XCTAssertFalse(unsafe.hasRequestIdentity)
    }

    func testDelegatedTaskPageDecodesOnlyReadOnlyProjectedFieldsAndBindsItsConversation() throws {
        let page = try JSONDecoder().decode(MordeOpenMausDelegatedTaskPage.self, from: Data(#"""
        {
          "main_bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
          "conversation_id":"c12345678",
          "truncated":false,
          "as_of":"2026-12-13T00:00:00Z",
          "items":[{
            "delegation_id":"handoff:001.alpha",
            "parent_message_id":"message_12345678",
            "collaborator_bot_id":"bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
            "collaborator_name":"Review Bot",
            "title":"Review the plan",
            "state":"waiting",
            "state_at":"2026-12-13T00:00:00Z",
            "waiting_on":{"kind":"person","name":"Reviewer"},
            "why":"Waiting for a decision",
            "details_available":true,
            "status_consistent":false,
            "result_report":"The Bot says it reviewed the plan.",
            "result_verified":false,
            "evidence":[{"message_id":"toolmsg_12345678","tool_name":"read_file","ok":true,"turn_id":"turn_12345678","input":"must not be projected"}],
            "evidence_truncated":false,
            "can_stop":false,
            "stop_unavailable_reason":"no_guarded_active_turn_snapshot",
            "private_upstream_field":"must be ignored"
          }]
        }
        """#.utf8))

        XCTAssertTrue(page.matches(botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", conversationID: "c12345678"))
        XCTAssertFalse(page.matches(botID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", conversationID: "c12345678"))
        XCTAssertFalse(page.matches(botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", conversationID: "c87654321"))
        XCTAssertEqual(page.items.first?.state, .waiting)
        XCTAssertEqual(page.items.first?.waiting_on?.kind, .person)
        XCTAssertFalse(page.items.first?.status_consistent ?? true)
        XCTAssertEqual(page.items.first?.result_report, "The Bot says it reviewed the plan.")
        XCTAssertEqual(page.items.first?.evidence.first?.tool_name, "read_file")
        XCTAssertEqual(page.items.first?.evidence.first?.turn_id, "turn_12345678")
    }

    func testDelegatedTaskPageFailsClosedForUnknownStateAndUnsafeControls() {
        let validTask = #"{"delegation_id":"handoff:001","parent_message_id":"message_12345678","collaborator_bot_id":"bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","collaborator_name":"Review Bot","title":"Review the plan","state":"working","state_at":"2026-12-13T00:00:00Z","why":"","details_available":true,"status_consistent":true,"result_report":"","result_verified":false,"evidence":[],"evidence_truncated":false,"can_stop":false,"stop_unavailable_reason":"no_guarded_active_turn_snapshot"}"#
        let pagePrefix = #"{"main_bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","items":["#
        let pageSuffix = #"],"truncated":false,"as_of":"2026-12-13T00:00:00Z"}"#
        let invalidCases = [
            validTask.replacingOccurrences(of: "\"state\":\"working\"", with: "\"state\":\"paused\""),
            validTask.replacingOccurrences(of: "\"result_verified\":false", with: "\"result_verified\":true"),
            validTask.replacingOccurrences(of: "\"can_stop\":false", with: "\"can_stop\":true"),
            validTask.replacingOccurrences(of: "\"stop_unavailable_reason\":\"no_guarded_active_turn_snapshot\"", with: "\"stop_unavailable_reason\":\"available\""),
            validTask.replacingOccurrences(of: "\"state_at\":\"2026-12-13T00:00:00Z\"", with: "\"state_at\":\"not-a-timestamp\""),
        ]
        for invalidTask in invalidCases {
            let json = pagePrefix + invalidTask + pageSuffix
            XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausDelegatedTaskPage.self, from: Data(json.utf8)))
        }
    }

    func testDelegatedTaskPageRejectsDuplicateEvidenceIdentity() {
        let json = #"{"main_bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","conversation_id":"c12345678","truncated":false,"as_of":"2026-12-13T00:00:00Z","items":[{"delegation_id":"handoff:001","parent_message_id":"message_12345678","collaborator_bot_id":"bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","collaborator_name":"Review Bot","title":"Review the plan","state":"working","state_at":"2026-12-13T00:00:00Z","why":"","details_available":true,"status_consistent":true,"result_report":"","result_verified":false,"evidence":[{"message_id":"toolmsg_12345678","tool_name":"read_file","ok":true},{"message_id":"toolmsg_12345678","tool_name":"write_file","ok":true}],"evidence_truncated":false,"can_stop":false,"stop_unavailable_reason":"no_guarded_active_turn_snapshot"}]}"#
        XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausDelegatedTaskPage.self, from: Data(json.utf8)))
    }

    func testBotRoutinePageDecodesOnlyBoundedStatusAndBindsItsBot() throws {
        let page = try JSONDecoder().decode(MordeOpenMausRoutinePage.self, from: Data(#"""
        {
          "bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
          "truncated":false,
          "as_of":"2026-12-13T00:00:00Z",
          "items":[
            {
              "id":"routine_morning",
              "name":"Morning check",
              "enabled":true,
              "schedule_type":"daily",
              "next_run_at":"2026-12-14T08:00:00Z",
              "updated_at":"2026-12-12T08:00:00Z",
              "last_runs":[{
                "id":"run_001",
                "status":"completed",
                "scheduled_at":"2026-12-13T08:00:00Z",
                "started_at":"2026-12-13T08:00:02Z",
                "finished_at":"2026-12-13T08:01:00Z",
                "prompt":"must not be projected",
                "output":"must not be projected",
                "error":"must not be projected",
                "attachments":["must not be projected"]
              }]
            },
            {
              "id":"routine_once",
              "name":"One time check",
              "enabled":false,
              "schedule_type":"once",
              "next_run_at":null,
              "updated_at":"2026-12-11T08:00:00Z",
              "last_runs":[]
            }
          ]
        }
        """#.utf8))

        XCTAssertTrue(page.matches(botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
        XCTAssertFalse(page.matches(botID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
        XCTAssertEqual(page.items.count, 2)
        XCTAssertEqual(page.items.first?.schedule_type, .daily)
        XCTAssertTrue(page.items.first?.enabled ?? false)
        XCTAssertEqual(page.items.first?.last_runs.first?.status, .completed)
        XCTAssertEqual(page.items.first?.last_runs.first?.finished_at, "2026-12-13T08:01:00Z")
        XCTAssertNil(page.items.last?.next_run_at)
        XCTAssertEqual(page.items.last?.schedule_type, .once)
    }

    func testRoutineEnableActionWireContractUsesUnixMilliseconds() throws {
        let expectedUpdatedAt: Int64 = 1_797_000_123_456
        let requestData = try JSONSerialization.data(withJSONObject: [
            "enabled": false,
            "expected_updated_at": expectedUpdatedAt,
        ], options: [.sortedKeys])
        let request = try XCTUnwrap(JSONSerialization.jsonObject(with: requestData) as? [String: Any])
        XCTAssertEqual(Set(request.keys), Set(["enabled", "expected_updated_at"]))
        XCTAssertEqual(request["enabled"] as? Bool, false)
        XCTAssertEqual(request["expected_updated_at"] as? Int64, expectedUpdatedAt)

        let receipt = try JSONDecoder().decode(MordeOpenMausRoutineEnabledReceiptFixture.self,
            from: Data(#"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","id":"routine:daily_check","enabled":false,"updated_at":1797000123457,"next_run_at":null}"#.utf8))
        XCTAssertEqual(receipt.bot_id, "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
        XCTAssertEqual(receipt.id, "routine:daily_check")
        XCTAssertFalse(receipt.enabled)
        XCTAssertEqual(receipt.updated_at, expectedUpdatedAt + 1)
        XCTAssertNil(receipt.next_run_at)

        let stringTimestamp = #"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","id":"routine:daily_check","enabled":false,"updated_at":"2026-12-13T00:00:00Z","next_run_at":null}"#
        XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausRoutineEnabledReceiptFixture.self,
            from: Data(stringTimestamp.utf8)))
    }

    func testBotRoutinePageRejectsUnknownScheduleRunStatesAndInvalidDates() {
        let run = #"{"id":"run_001","status":"completed","scheduled_at":"2026-12-13T08:00:00Z"}"#
        let item = #"{"id":"routine_001","name":"Morning check","enabled":true,"schedule_type":"daily","next_run_at":null,"updated_at":"2026-12-12T08:00:00Z","last_runs":["# + run + "]}"
        let pagePrefix = #"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","items":["#
        let pageSuffix = #"],"truncated":false,"as_of":"2026-12-13T00:00:00Z"}"#
        let invalidItems = [
            item.replacingOccurrences(of: "\"schedule_type\":\"daily\"", with: "\"schedule_type\":\"weekly\""),
            item.replacingOccurrences(of: "\"status\":\"completed\"", with: "\"status\":\"unknown\""),
            item.replacingOccurrences(of: "\"scheduled_at\":\"2026-12-13T08:00:00Z\"", with: "\"scheduled_at\":\"invalid\""),
        ]
        for invalidItem in invalidItems {
            let json = pagePrefix + invalidItem + pageSuffix
            XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausRoutinePage.self, from: Data(json.utf8)))
        }

        let invalidBotPage = pagePrefix.replacingOccurrences(
            of: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", with: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaG") + item + pageSuffix
        XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausRoutinePage.self, from: Data(invalidBotPage.utf8)))
    }

    func testBotRoutinePageRejectsDuplicateRoutineAndRunIDs() {
        let routine = #"{"id":"routine_001","name":"Morning check","enabled":true,"schedule_type":"daily","next_run_at":null,"updated_at":"2026-12-12T08:00:00Z","last_runs":[]}"#
        let duplicateRoutinePage = #"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","items":["# + routine + "," + routine + #"],"truncated":false,"as_of":"2026-12-13T00:00:00Z"}"#
        XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausRoutinePage.self, from: Data(duplicateRoutinePage.utf8)))

        let duplicateRuns = #"{"id":"routine_001","name":"Morning check","enabled":true,"schedule_type":"daily","next_run_at":null,"updated_at":"2026-12-12T08:00:00Z","last_runs":[{"id":"run_001","status":"completed","scheduled_at":"2026-12-13T08:00:00Z"},{"id":"run_001","status":"failed","scheduled_at":"2026-12-12T08:00:00Z"}]}"#
        let duplicateRunPage = #"{"bot_id":"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","items":["# + duplicateRuns + #"],"truncated":false,"as_of":"2026-12-13T00:00:00Z"}"#
        XCTAssertThrowsError(try JSONDecoder().decode(MordeOpenMausRoutinePage.self, from: Data(duplicateRunPage.utf8)))
    }
}
