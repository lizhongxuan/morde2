import Foundation

enum MordeOpenMausProjectConversationCapability {
    static let feature = "openmausbot_project_conversation_v1"

    static func isAvailable(_ supportedFeatures: [String]) -> Bool {
        supportedFeatures.contains(feature)
    }

    static func isEnabled(_ availability: Bool?) -> Bool {
        availability == true
    }

    static let readOnlyMessage =
        "当前服务未明确开放 OpenMausBot 项目对话能力；确认前不能创建会话、发送、重试、编辑版本、分叉、审批或停止 Bot 任务。"
}

struct MordeOpenMausBot: Decodable, Identifiable, Equatable {
    let id: String
    let name: String
    let description: String
    let state: String
}

struct MordeOpenMausBotList: Decodable {
    let items: [MordeOpenMausBot]
}

struct MordeOpenMausConversation: Decodable, Identifiable, Equatable {
    let id: String
    let bot_id: String
    let title: String
    let state: String
    let created_at: String
    let updated_at: String
}

struct MordeOpenMausConversationList: Decodable {
    let items: [MordeOpenMausConversation]
}

enum MordeOpenMausRoutineScheduleType: String, Decodable {
    case cron
    case limit_reset
    case once
    case daily
    case interval
}

enum MordeOpenMausRoutineRunStatus: String, Decodable {
    case queued
    case running
    case waiting
    case completed
    case failed
    case cancelled
    case missed
}

struct MordeOpenMausRoutineRun: Decodable, Identifiable, Equatable {
    let id: String
    let status: MordeOpenMausRoutineRunStatus
    let scheduled_at: String
    let started_at: String?
    let finished_at: String?

    private enum CodingKeys: String, CodingKey { case id, status, scheduled_at, started_at, finished_at }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let id = try values.decode(String.self, forKey: .id)
        let status = try values.decode(MordeOpenMausRoutineRunStatus.self, forKey: .status)
        let scheduledAt = try values.decode(String.self, forKey: .scheduled_at)
        let startedAt = try values.decodeIfPresent(String.self, forKey: .started_at)
        let finishedAt = try values.decodeIfPresent(String.self, forKey: .finished_at)
        guard Self.validID(id), Self.validTimestamp(scheduledAt),
              startedAt == nil || Self.validTimestamp(startedAt!),
              finishedAt == nil || Self.validTimestamp(finishedAt!) else {
            throw DecodingError.dataCorruptedError(forKey: .id, in: values, debugDescription: "Bot routine run is invalid")
        }
        self.id = id
        self.status = status
        self.scheduled_at = scheduledAt
        self.started_at = startedAt
        self.finished_at = finishedAt
    }

    private static func validID(_ value: String) -> Bool {
        (1...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) ||
                $0 == 45 || $0 == 46 || $0 == 58 || $0 == 95
        }
    }

    fileprivate static func validTimestamp(_ value: String) -> Bool {
        validMordeOpenMausRoutineTimestamp(value)
    }
}

struct MordeOpenMausRoutine: Decodable, Identifiable, Equatable {
    let id: String
    let name: String
    let enabled: Bool
    let schedule_type: MordeOpenMausRoutineScheduleType
    let next_run_at: String?
    let updated_at: String
    let last_runs: [MordeOpenMausRoutineRun]

    private enum CodingKeys: String, CodingKey { case id, name, enabled, schedule_type, next_run_at, updated_at, last_runs }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let id = try values.decode(String.self, forKey: .id)
        let name = try values.decode(String.self, forKey: .name)
        let enabled = try values.decode(Bool.self, forKey: .enabled)
        let scheduleType = try values.decode(MordeOpenMausRoutineScheduleType.self, forKey: .schedule_type)
        let nextRunAt = try values.decode(String?.self, forKey: .next_run_at)
        let updatedAt = try values.decode(String.self, forKey: .updated_at)
        let lastRuns = try values.decode([MordeOpenMausRoutineRun].self, forKey: .last_runs)
        guard Self.validID(id), !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              name.unicodeScalars.count <= 120, nextRunAt == nil || MordeOpenMausRoutineRun.validTimestamp(nextRunAt!),
              MordeOpenMausRoutineRun.validTimestamp(updatedAt), lastRuns.count <= 5,
              Set(lastRuns.map(\.id)).count == lastRuns.count else {
            throw DecodingError.dataCorruptedError(forKey: .id, in: values, debugDescription: "Bot routine is invalid")
        }
        self.id = id
        self.name = name
        self.enabled = enabled
        self.schedule_type = scheduleType
        self.next_run_at = nextRunAt
        self.updated_at = updatedAt
        self.last_runs = lastRuns
    }

    private static func validID(_ value: String) -> Bool {
        (1...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) ||
                $0 == 45 || $0 == 46 || $0 == 58 || $0 == 95
        }
    }
}

struct MordeOpenMausRoutinePage: Decodable, Equatable {
    let bot_id: String
    let items: [MordeOpenMausRoutine]
    let truncated: Bool
    let as_of: String

    private enum CodingKeys: String, CodingKey { case bot_id, items, truncated, as_of }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let botID = try values.decode(String.self, forKey: .bot_id)
        let items = try values.decode([MordeOpenMausRoutine].self, forKey: .items)
        let truncated = try values.decode(Bool.self, forKey: .truncated)
        let asOf = try values.decode(String.self, forKey: .as_of)
        guard Self.validBotID(botID), items.count <= 100,
              MordeOpenMausRoutineRun.validTimestamp(asOf), Set(items.map(\.id)).count == items.count else {
            throw DecodingError.dataCorruptedError(forKey: .items, in: values, debugDescription: "Bot routine page is invalid")
        }
        self.bot_id = botID
        self.items = items
        self.truncated = truncated
        self.as_of = asOf
    }

    func matches(botID: String) -> Bool { bot_id == botID }

    private static func validBotID(_ value: String) -> Bool {
        let prefix = "bot_"
        guard value.hasPrefix(prefix) else { return false }
        let digest = value.dropFirst(prefix.count)
        return digest.utf8.count == 32 && digest.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 97 && $0 <= 102)
        }
    }
}

private func validMordeOpenMausRoutineTimestamp(_ value: String) -> Bool {
    guard value.utf8.count <= 64 else { return false }
    let formatter = ISO8601DateFormatter()
    if formatter.date(from: value) != nil { return true }
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.date(from: value) != nil
}

enum MordeOpenMausDelegatedTaskState: String, Decodable {
    case claimed
    case working
    case waiting
    case done
    case failed
    case unknown

    var label: String {
        switch self {
        case .claimed: return "已接收"
        case .working: return "执行中"
        case .waiting: return "等待中"
        case .done: return "上游标记已结束"
        case .failed: return "失败"
        case .unknown: return "状态未知"
        }
    }
}

struct MordeOpenMausDelegatedTaskWaiter: Decodable, Equatable {
    enum Kind: String, Decodable {
        case bot
        case person
    }

    let kind: Kind
    let name: String?

    private enum CodingKeys: String, CodingKey { case kind, name }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let kind = try values.decode(Kind.self, forKey: .kind)
        let name = try values.decodeIfPresent(String.self, forKey: .name)
        guard name == nil || (name!.unicodeScalars.count <= 256) else {
            throw DecodingError.dataCorruptedError(forKey: .name, in: values, debugDescription: "Delegated task waiter name is too long")
        }
        self.kind = kind
        self.name = name
    }
}

struct MordeOpenMausDelegatedTaskEvidence: Decodable, Identifiable, Equatable {
    let message_id: String
    let tool_name: String
    let ok: Bool
    let turn_id: String?

    var id: String { message_id }

    private enum CodingKeys: String, CodingKey { case message_id, tool_name, ok, turn_id }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let messageID = try values.decode(String.self, forKey: .message_id)
        let toolName = try values.decode(String.self, forKey: .tool_name)
        let ok = try values.decode(Bool.self, forKey: .ok)
        let turnID = try values.decodeIfPresent(String.self, forKey: .turn_id)
        guard Self.validID(messageID), !toolName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              toolName.unicodeScalars.count <= 200,
              turnID == nil || Self.validID(turnID!, maximum: 128) else {
            throw DecodingError.dataCorruptedError(forKey: .message_id, in: values, debugDescription: "Delegated task evidence is invalid")
        }
        self.message_id = messageID
        self.tool_name = toolName
        self.ok = ok
        self.turn_id = turnID
    }

    private static func validID(_ value: String, maximum: Int = 128) -> Bool {
        (8...maximum).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) || $0 == 45 || $0 == 95
        }
    }
}

struct MordeOpenMausDelegatedTask: Decodable, Identifiable, Equatable {
    let delegation_id: String
    let parent_message_id: String
    let collaborator_bot_id: String
    let collaborator_name: String
    let title: String
    let state: MordeOpenMausDelegatedTaskState
    let state_at: String
    let waiting_on: MordeOpenMausDelegatedTaskWaiter?
    let why: String
    let details_available: Bool
    let status_consistent: Bool
    let result_report: String
    let evidence: [MordeOpenMausDelegatedTaskEvidence]
    let evidence_truncated: Bool

    var id: String { delegation_id }

    private enum CodingKeys: String, CodingKey {
        case delegation_id, parent_message_id, collaborator_bot_id, collaborator_name, title, state, state_at
        case waiting_on, why, details_available, status_consistent, result_report, result_verified
        case evidence, evidence_truncated, can_stop, stop_unavailable_reason
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let delegationID = try values.decode(String.self, forKey: .delegation_id)
        let parentMessageID = try values.decode(String.self, forKey: .parent_message_id)
        let collaboratorBotID = try values.decode(String.self, forKey: .collaborator_bot_id)
        let collaboratorName = try values.decode(String.self, forKey: .collaborator_name)
        let title = try values.decode(String.self, forKey: .title)
        let state = try values.decode(MordeOpenMausDelegatedTaskState.self, forKey: .state)
        let stateAt = try values.decode(String.self, forKey: .state_at)
        let waitingOn = try values.decodeIfPresent(MordeOpenMausDelegatedTaskWaiter.self, forKey: .waiting_on)
        let why = try values.decode(String.self, forKey: .why)
        let detailsAvailable = try values.decode(Bool.self, forKey: .details_available)
        let statusConsistent = try values.decode(Bool.self, forKey: .status_consistent)
        let report = try values.decode(String.self, forKey: .result_report)
        let resultVerified = try values.decode(Bool.self, forKey: .result_verified)
        let evidence = try values.decode([MordeOpenMausDelegatedTaskEvidence].self, forKey: .evidence)
        let evidenceTruncated = try values.decode(Bool.self, forKey: .evidence_truncated)
        let canStop = try values.decode(Bool.self, forKey: .can_stop)
        let stopReason = try values.decode(String.self, forKey: .stop_unavailable_reason)

        guard Self.validRequestID(delegationID), Self.validID(parentMessageID),
              Self.validID(collaboratorBotID), !collaboratorName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              collaboratorName.unicodeScalars.count <= 256, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              title.unicodeScalars.count <= 512, Self.validTimestamp(stateAt), why.unicodeScalars.count <= 160,
              report.unicodeScalars.count <= 20_000, evidence.count <= 50, resultVerified == false,
              canStop == false, stopReason == "no_guarded_active_turn_snapshot" else {
            throw DecodingError.dataCorruptedError(forKey: .delegation_id, in: values, debugDescription: "Delegated task violates the read-only response contract")
        }
        guard Set(evidence.map(\.message_id)).count == evidence.count else {
            throw DecodingError.dataCorruptedError(forKey: .evidence, in: values, debugDescription: "Delegated task evidence contains duplicate message IDs")
        }
        self.delegation_id = delegationID
        self.parent_message_id = parentMessageID
        self.collaborator_bot_id = collaboratorBotID
        self.collaborator_name = collaboratorName
        self.title = title
        self.state = state
        self.state_at = stateAt
        self.waiting_on = waitingOn
        self.why = why
        self.details_available = detailsAvailable
        self.status_consistent = statusConsistent
        self.result_report = report
        self.evidence = evidence
        self.evidence_truncated = evidenceTruncated
    }

    private static func validID(_ value: String, minimum: Int = 8, maximum: Int = 128) -> Bool {
        (minimum...maximum).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) || $0 == 45 || $0 == 95
        }
    }

    private static func validRequestID(_ value: String) -> Bool {
        (1...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) ||
                $0 == 45 || $0 == 46 || $0 == 58 || $0 == 95
        }
    }

    fileprivate static func validTimestamp(_ value: String) -> Bool {
        guard value.utf8.count <= 64 else { return false }
        let formatter = ISO8601DateFormatter()
        if formatter.date(from: value) != nil { return true }
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.date(from: value) != nil
    }
}

struct MordeOpenMausDelegatedTaskPage: Decodable, Equatable {
    let main_bot_id: String
    let conversation_id: String
    let items: [MordeOpenMausDelegatedTask]
    let truncated: Bool
    let as_of: String

    private enum CodingKeys: String, CodingKey { case main_bot_id, conversation_id, items, truncated, as_of }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        let botID = try values.decode(String.self, forKey: .main_bot_id)
        let conversationID = try values.decode(String.self, forKey: .conversation_id)
        let items = try values.decode([MordeOpenMausDelegatedTask].self, forKey: .items)
        let truncated = try values.decode(Bool.self, forKey: .truncated)
        let asOf = try values.decode(String.self, forKey: .as_of)
        guard Self.validID(botID), Self.validID(conversationID), items.count <= 100,
              MordeOpenMausDelegatedTask.validTimestamp(asOf),
              Set(items.map(\.delegation_id)).count == items.count else {
            throw DecodingError.dataCorruptedError(forKey: .items, in: values, debugDescription: "Delegated task page is invalid")
        }
        self.main_bot_id = botID
        self.conversation_id = conversationID
        self.items = items
        self.truncated = truncated
        self.as_of = asOf
    }

    func matches(botID: String, conversationID: String) -> Bool {
        main_bot_id == botID && self.conversation_id == conversationID
    }

    private static func validID(_ value: String) -> Bool {
        (8...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) || $0 == 45 || $0 == 95
        }
    }
}

struct MordeOpenMausMessagePage: Decodable {
    let items: [MordeOpenMausMessage]
    let deliveries: [MordeOpenMausMessageDelivery]
    let has_more: Bool
    let active_leaf_id: String?
}

struct MordeOpenMausMessageDelivery: Decodable, Identifiable {
    let client_message_id: String
    let state: String
    let queued: Bool
    let updated_at: String

    var id: String { client_message_id }
}

struct MordeOpenMausSendReceipt: Decodable {
    let client_message_id: String
    let state: String
    let queued: Bool
}

struct MordeOpenMausRequest: Decodable, Identifiable, Equatable {
    let bot_id: String
    let conversation_id: String
    let request_id: String
    let message_id: String
    let kind: String
    let state: String
    let title: String
    let summary: String
    let options: [String]
    let tool: String
    let answered: String
    let answered_text: String
    let read_only_reason: String

    var id: String { request_id }

    var canRespond: Bool {
        guard state == "pending" else { return false }
        switch kind {
        case "permission": return !tool.isEmpty && options == ["Allow", "Deny"]
        case "question": return true
        default: return false
        }
    }
}

struct MordeOpenMausRequestActionReceipt: Decodable, Equatable {
    let request_id: String?
    let client_message_id: String?
    let state: String
}

struct MordeOpenMausPendingSend: Codable, Equatable, Identifiable {
    let clientMessageID: String
    let idempotencyKey: String
    let scopeKey: String
    let botID: String
    let conversationID: String
    let text: String

    var id: String { clientMessageID }

    static func make(scopeKey: String, botID: String, conversationID: String, text: String) -> Self {
        let clientMessageID = UUID().uuidString.replacingOccurrences(of: "-", with: "")
        return Self(clientMessageID: clientMessageID, idempotencyKey: clientMessageID,
                    scopeKey: scopeKey, botID: botID, conversationID: conversationID, text: text)
    }

    func isValid(for expectedScopeKey: String) -> Bool {
        scopeKey == expectedScopeKey && Self.validScopeKey(scopeKey) &&
            Self.validPathID(botID) && Self.validPathID(conversationID) &&
            Self.validClientMessageID(clientMessageID) && Self.validIdempotencyKey(idempotencyKey) &&
            clientMessageID == idempotencyKey && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            text.utf8.count <= 100_000
    }

    private static func validScopeKey(_ value: String) -> Bool {
        value.utf8.count == 64 && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 97 && $0 <= 102)
        }
    }

    private static func validPathID(_ value: String) -> Bool {
        (8...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) || $0 == 45 || $0 == 95
        }
    }

    private static func validClientMessageID(_ value: String) -> Bool {
        validPathID(value)
    }

    private static func validIdempotencyKey(_ value: String) -> Bool {
        (8...128).contains(value.utf8.count) && value.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) ||
                $0 == 45 || $0 == 46 || $0 == 95 || $0 == 126
        }
    }
}

struct MordeOpenMausMessage: Decodable, Identifiable {
    let id: String
    let role: String
    let kind: String?
    let text: String?
    let card: MordeOpenMausCard?
    let client_message_id: String?
    let delivery_state: String?
}

struct MordeOpenMausCard: Decodable {
    let title: String?
    let subtitle: String?
    let requestId: String?
    let requestType: String?
    let answered: String?
    let expired: Bool?
    let stopped: Bool?
    let dismissed: Bool?
    let held: String?
    let tool: String?
    let options: [String]?
    let hasOnlyOrdinaryFields: Bool

    private struct Key: CodingKey {
        let stringValue: String
        let intValue: Int? = nil
        init?(stringValue: String) { self.stringValue = stringValue }
        init?(intValue: Int) { return nil }
    }
    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: Key.self)
        var fieldTypesAreKnown = true
        func read<T: Decodable>(_ type: T.Type, _ name: String) -> T? {
            do { return try fields.decodeIfPresent(type, forKey: Key(stringValue: name)!) }
            catch { fieldTypesAreKnown = false; return nil }
        }
        title = read(String.self, "title")
        subtitle = read(String.self, "subtitle")
        requestId = read(String.self, "requestId")
        requestType = read(String.self, "requestType")
        answered = read(String.self, "answered")
        expired = read(Bool.self, "expired")
        stopped = read(Bool.self, "stopped")
        dismissed = read(Bool.self, "dismissed")
        held = read(String.self, "held")
        tool = read(String.self, "tool")
        options = read([String].self, "options")
        let allowed = Set(["title", "subtitle", "options", "requestId", "requestType", "answered", "expired", "stopped", "dismissed", "held", "tool"])
        hasOnlyOrdinaryFields = fieldTypesAreKnown && fields.allKeys.allSatisfy { allowed.contains($0.stringValue) }
    }

    var hasRequestIdentity: Bool {
        guard let requestId, (1...128).contains(requestId.utf8.count) else { return false }
        return requestId.utf8.allSatisfy {
            ($0 >= 48 && $0 <= 57) || ($0 >= 65 && $0 <= 90) || ($0 >= 97 && $0 <= 122) ||
                $0 == 95 || $0 == 45 || $0 == 46 || $0 == 58
        }
    }
}

