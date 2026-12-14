import { ApiError } from "./client";

export const ERROR_MESSAGES: Record<string, string> = {
  invalid_argument: "请检查填写内容",
  unauthenticated: "登录已失效，请重新登录",
  forbidden: "没有执行此操作的权限",
  account_pending: "账号仍在审核中，暂不可登录",
  account_rejected: "账号未获批准，请联系管理员",
  account_disabled: "账号已停用，请联系管理员",
  not_found: "请求的内容不存在",
  conflict: "当前状态已变化，请刷新后核对",
  queue_full: "消息队列已满，稍后可沿原消息重试",
  quota_exceeded: "额度不足或尚未配置，请检查相关额度",
  capacity_exceeded: "当前资源容量不足",
  workspace_busy: "工作目录正在被其他主机使用",
  workspace_conflict: "工作区发生冲突，请刷新后核对",
  workspace_unavailable: "工作区文件暂时不可用，请稍后重试",
  transfer_expired: "文件传输已过期，请重新发起",
  invalid_state: "当前状态不允许此操作",
  idempotency_conflict: "请求编号已用于不同内容，请核对当前状态后再试",
  event_cursor_expired: "任务事件已过期，正在刷新最新状态",
  unsupported: "当前服务暂不支持此功能，请联系管理员确认服务端版本。",
  request_too_large: "提交内容超过大小限制",
  result_too_large: "任务结果超过可接收大小限制",
  rate_limited: "操作过于频繁，请稍后重试",
  internal: "服务暂时不可用，请稍后重试",
  upstream_error: "关联服务暂时不可用，请稍后重试",
  host_not_ready: "主机尚未就绪，请稍后重试",
  upstream_timeout: "关联服务响应超时，请先核对操作状态再重试",
};

function safeLocalErrorMessage(error: Error): string {
  const message = error.message.trim();
  const mayContainInternalData = /(?:\b[a-z][a-z0-9+.-]*:\/\/\S+|bearer\s+\S+|(?:api[_-]?key|access[_-]?token|refresh[_-]?token|password|secret|authorization)\s*[:=]\s*\S+|\/(?:Users|home|private|var|etc|tmp)\/|[A-Z]:\\|SQLSTATE|stack trace|panic:)/i.test(message);
  if (!message || message.length > 240 || mayContainInternalData || !/[\u3400-\u9fff]/u.test(message)) {
    return "操作未能完成，请检查状态后重试";
  }
  return message;
}

export function errorMessage(error: unknown): string {
  if (error instanceof SyntaxError) return "服务器响应格式异常，请稍后重试";
  if (error instanceof TypeError && /failed to fetch|networkerror|load failed|network request failed/i.test(error.message)) {
    return "网络连接失败，请检查网络后重试";
  }
  if (!(error instanceof ApiError)) return error instanceof Error ? safeLocalErrorMessage(error) : "操作未能完成，请检查状态后重试";
  // Unknown API error codes may carry internal server details. Keep those
  // messages and transport diagnostics out of user-facing notices.
  const fallback = error.status === 401 ? "登录已失效，请重新登录"
    : error.status === 403 ? "没有执行此操作的权限"
      : error.status === 404 ? "请求的内容不存在"
        : error.status === 409 || error.status === 412 ? "当前状态已变化，请刷新后核对"
          : error.status === 429 ? "操作过于频繁，请稍后重试"
            : error.status === 501 ? "当前服务端暂不支持此功能"
              : error.status >= 500 ? "服务暂时无法处理请求，请稍后重试"
                : "请求未能完成，请检查填写内容";
  const baseMessage = ERROR_MESSAGES[error.code] || fallback;
  return error.retryAfter && error.retryAfter > 0 ? `${baseMessage}（${error.retryAfter} 秒后可重试）` : baseMessage;
}

export function isTransientNetworkError(error: unknown): boolean {
  if (error instanceof SyntaxError) return true;
  if (error instanceof TypeError && /failed to fetch|networkerror|load failed|network request failed/i.test(error.message)) return true;
  return error instanceof ApiError && error.status >= 500;
}

export function modelConnectionSaveErrorMessage(error: unknown): string {
  if (error instanceof ApiError && error.code === "invalid_argument") {
    switch (error.details?.field) {
      case "base_url": return "服务地址无效或未获服务端允许，请检查 HTTPS 地址并联系管理员核对允许的域名。";
      case "api_key": return "API 密钥不能为空，且首尾不能有空格。";
      case "name": return "请检查显示名称和模型名是否为空或超出长度限制。";
      case "model_connection": return "上下文窗口需为 4096 到 2000000 的整数。";
      case "body": return "服务端无法识别提交内容，请检查 PC 客户端与服务端的版本是否匹配。";
    }
  }
  return errorMessage(error);
}

export function modelCheckErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === "quota_exceeded") return "模型调用额度不足或尚未配置，请在管理后台检查账号的模型预算。";
    if (error.code === "upstream_timeout") return "连接模型服务超时，请检查网络后重试。";
    if (error.code === "upstream_error") {
      switch (error.details?.reason) {
        case "transport": return "无法连接模型服务，请检查网络或代理设置。";
        case "authentication_rejected": return "模型服务拒绝了 API 密钥，请检查密钥是否有效。";
        case "access_rejected": return "模型服务拒绝访问，请检查账号和模型权限。";
        case "quota_exhausted": return "模型服务商的额度已用完，请检查服务商账号。";
        default: return "模型服务检查失败，请检查服务地址和模型配置。";
      }
    }
  }
  return errorMessage(error);
}
