import { createHash } from "node:crypto";
import { lstatSync, readFileSync, realpathSync } from "node:fs";
import type { ServerResponse } from "node:http";
import { basename, dirname, join } from "node:path";

function privateFile(path: string, limit: number): string {
  const info = lstatSync(path);
  if (!info.isFile() || (info.mode & 0o077) !== 0 || info.size > limit) throw new Error("Invalid managed file");
  return readFileSync(path, "utf8");
}

function readCommittedToken(env: NodeJS.ProcessEnv, path: string): string {
  const value = JSON.parse(privateFile(path, 4096));
  if (Object.keys(value).sort().join(",") !== "capability,port,version,webhook_port" || value.version !== 1 ||
      value.port !== Number(env.OMB_PORT) || value.webhook_port !== Number(env.OMB_WEBHOOK_PORT) ||
      typeof value.capability !== "string" || !/^[A-Za-z0-9_-]{43,128}$/u.test(value.capability)) {
    throw new Error("Invalid bridge binding");
  }
  const root = dirname(path);
  for (const dir of [root, join(root, "home"), join(root, "data")]) {
    const info = lstatSync(dir);
    if (!info.isDirectory() || (info.mode & 0o077) !== 0 || realpathSync(dir) !== dir) throw new Error("Invalid managed directory");
    if (dir === root) continue;
    const digest = createHash("sha256").update(["morde2-openmausbot-owner-v1", basename(dir), dir,
      value.capability, value.port, value.webhook_port].join("\0")).digest("hex");
    if (privateFile(join(dir, ".morde2-openmausbot-owner"), 65) !== digest + "\n") throw new Error("Invalid managed owner");
  }
  return value.capability;
}

export function createMordeBridgeRotation(env: NodeJS.ProcessEnv) {
  if (env.OMB_MORDE_BRIDGE_ROTATION !== "1" || env.OMB_MORDE_MANAGED !== "1") return undefined;
  const root = dirname(env.OMB_DATA_DIR ?? "");
  if (!env.OMB_MORDE_BRIDGE_TOKEN || env.OMB_DATA_DIR !== join(root, "data") || env.HOME !== join(root, "home")) {
    throw new Error("Missing managed bridge binding");
  }
  const path = join(root, "instance.json");
  const streams = new Set<ServerResponse>();
  const retired = new Set<string>();
  let identity = "";
  let token = env.OMB_MORDE_BRIDGE_TOKEN;
  const disconnect = () => {
    for (const stream of streams) stream.destroy();
    streams.clear();
  };
  function current(): string {
    try {
      // The manager commits both role markers before atomically replacing instance.json.
      const info = lstatSync(path, { bigint: true });
      const revision = [info.dev, info.ino, info.ctimeNs].join("/");
      if (revision !== identity) {
        const next = readCommittedToken(env, path);
        if (next !== token) {
          if (!identity || retired.has(createHash("sha256").update(next).digest("hex"))) throw new Error("Invalid bridge generation");
          retired.add(createHash("sha256").update(token).digest("hex"));
          token = next;
          disconnect();
        }
        identity = revision;
      }
      if (env.OMB_MORDE_BRIDGE_TOKEN !== token) env.OMB_MORDE_BRIDGE_TOKEN = token;
      return token;
    } catch {
      // Undefined would re-enable the standalone loopback identity.
      env.OMB_MORDE_BRIDGE_TOKEN = "";
      disconnect();
      return "";
    }
  }
  if (!current()) throw new Error("Could not verify managed bridge binding");
  const timer = setInterval(current, 1000);
  timer.unref();
  return {
    current,
    track(stream: ServerResponse) {
      streams.add(stream);
      stream.once("close", () => streams.delete(stream));
    },
    close() {
      clearInterval(timer);
      disconnect();
    },
  };
}
