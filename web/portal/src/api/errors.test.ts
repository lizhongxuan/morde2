import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { ApiError } from "./client";
import { ERROR_MESSAGES, errorMessage, isTransientNetworkError, modelCheckErrorMessage, modelConnectionSaveErrorMessage } from "./errors";

const contractFixture = JSON.parse(readFileSync(
  resolve(process.cwd(), "../../server/openapi/fixtures/morde-client-v1.json"), "utf8",
)) as {
  error_codes: string[];
  errors: { status: number; client_message: string; retry_after?: string; body: { error: { code: string; message: string } } }[];
};

describe("portal error messages", () => {
  it("covers every API error code in the contract", () => {
    expect(Object.keys(ERROR_MESSAGES).sort()).toEqual(contractFixture.error_codes.slice().sort());
  });

  it.each(contractFixture.errors)("maps the $body.error.code response fixture", (fixture) => {
    const error = new ApiError({ code: fixture.body.error.code, status: fixture.status,
      message: fixture.body.error.message, retryAfter: fixture.retry_after ? Number(fixture.retry_after) : undefined });
    expect(errorMessage(error)).toBe(fixture.client_message);
  });

  it("does not expose an unrecognized API error's server message", () => {
    const error = new ApiError({ code: "new_code", status: 400, message: "private server detail" });
    expect(errorMessage(error)).toBe("请求未能完成，请检查填写内容");
    expect(errorMessage(error)).not.toContain("private server detail");
  });

  it("hides unknown runtime errors that contain paths, credentials, or non-user-facing text", () => {
    expect(errorMessage(new Error("数据库连接失败: postgres://private.internal/morde")))
      .toBe("操作未能完成，请检查状态后重试");
    expect(errorMessage(new Error("Authorization: Bearer local-test-secret")))
      .toBe("操作未能完成，请检查状态后重试");
    expect(errorMessage(new Error("connection reset by peer")))
      .toBe("操作未能完成，请检查状态后重试");
    expect(errorMessage(new Error("工作区恢复未完成，请重新读取状态。")))
      .toBe("工作区恢复未完成，请重新读取状态。");
  });

  it("uses a safe status-specific fallback for unknown server errors", () => {
    const error = new ApiError({ code: "unknown_server_error", status: 503, message: "private upstream detail" });
    expect(errorMessage(error)).toBe("服务暂时无法处理请求，请稍后重试");
    expect(errorMessage(error)).not.toContain("private upstream detail");
  });

  it("gives message-queue and idempotency conflicts a safe, actionable explanation", () => {
    expect(errorMessage(new ApiError({ code: "queue_full", status: 409, message: "message queue is full; try again later" })))
      .toBe("消息队列已满，稍后可沿原消息重试");
    expect(errorMessage(new ApiError({ code: "idempotency_conflict", status: 409, message: "request conflicts with an earlier operation" })))
      .toBe("请求编号已用于不同内容，请核对当前状态后再试");
  });

  it("keeps response request and trace IDs out of user-facing API error text", () => {
    const error = new ApiError({ code: "internal", status: 500, message: "private server detail", details: {
      request_id: "123e4567-e89b-42d3-a456-426614174000", trace_id: "a".repeat(32),
    } });
    expect(errorMessage(error)).toBe("服务暂时不可用，请稍后重试");
    expect(errorMessage(error)).not.toContain("123e4567-e89b-42d3-a456-426614174000");
    expect(errorMessage(error)).not.toContain('a'.repeat(32));
    expect(errorMessage(error)).not.toContain("private server detail");
  });

  it("hides parser internals when an API returns non-JSON content", () => {
    expect(errorMessage(new SyntaxError(`Unexpected token '<', "<!doctype "... is not valid JSON`)))
      .toBe("服务器响应格式异常，请稍后重试");
  });

  it("shows a readable message when the browser cannot reach the API", () => {
    expect(errorMessage(new TypeError("Failed to fetch"))).toBe("网络连接失败，请检查网络后重试");
  });

  it("classifies transport, parser, and server failures as transient without hiding client errors", () => {
    expect(isTransientNetworkError(new TypeError("Failed to fetch"))).toBe(true);
    expect(isTransientNetworkError(new SyntaxError("invalid JSON"))).toBe(true);
    expect(isTransientNetworkError(new ApiError({ code: "internal", status: 503, message: "unavailable" }))).toBe(true);
    expect(isTransientNetworkError(new ApiError({ code: "forbidden", status: 403, message: "forbidden" }))).toBe(false);
    expect(isTransientNetworkError(new Error("local validation failed"))).toBe(false);
  });

  it("distinguishes model budget and connection errors from host errors", () => {
    expect(modelCheckErrorMessage(new ApiError({ code: "quota_exceeded", status: 409, message: "quota exceeded" })))
      .toBe("模型调用额度不足或尚未配置，请在管理后台检查账号的模型预算。");
    expect(modelCheckErrorMessage(new ApiError({ code: "upstream_error", status: 502, message: "upstream error", details: { reason: "transport" } })))
      .toBe("无法连接模型服务，请检查网络或代理设置。");
  });

  it.each([
    ["base_url", "服务地址无效或未获服务端允许"],
    ["api_key", "API 密钥不能为空"],
    ["name", "显示名称和模型名"],
    ["model_connection", "上下文窗口"],
    ["body", "客户端与服务端的版本"],
  ])("explains a model save error for %s without exposing the server message", (field, expected) => {
    const error = new ApiError({ code: "invalid_argument", status: 400, message: "private-test-secret", details: { field } });
    expect(modelConnectionSaveErrorMessage(error)).toContain(expected);
    expect(modelConnectionSaveErrorMessage(error)).not.toContain("private-test-secret");
  });
});
