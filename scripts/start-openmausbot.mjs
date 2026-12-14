import { managedSandboxCommand } from './start-openmausbot-sandbox.mjs';
import { createHash } from 'node:crypto';
import {
  chmodSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  writeFileSync,
} from 'node:fs';
import { spawn } from 'node:child_process';
import { basename, dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const projectRoot = fileURLToPath(new URL('../', import.meta.url));
const ownerMarkerName = '.morde2-openmausbot-owner';
const instanceStateName = 'instance.json';
const capabilityPattern = /^[A-Za-z0-9_-]{43,128}$/;

function contains(parent, child) {
  const path = relative(parent, child);
  return path === '' || (path !== '..' && !path.startsWith(`..${sep}`) && !isAbsolute(path));
}

function parsePort(environment, name, fallback) {
  const value = environment[name];
  if (value === undefined) return fallback;
  const normalized = value.trim();
  if (!/^\d+$/.test(normalized)) throw new Error(`${name} must be an integer port`);
  return Number(normalized);
}

function canonicalTarget(path) {
  let current = resolve(path);
  const missing = [];
  for (;;) {
    try {
      const info = lstatSync(current);
      if (missing.length === 0 && info.isSymbolicLink()) {
        throw new Error('OpenMausBot data and HOME directories cannot be symlinks');
      }
      if (!info.isDirectory()) throw new Error('OpenMausBot data and HOME paths must be directories');
      return resolve(realpathSync(current), ...missing);
    } catch (error) {
      if (error?.code !== 'ENOENT') throw error;
      const parent = dirname(current);
      if (parent === current) throw new Error('Cannot resolve OpenMausBot data and HOME paths');
      missing.unshift(basename(current));
      current = parent;
    }
  }
}

function assertExistingRealDirectory(path) {
  const info = lstatSync(path);
  if (!info.isDirectory() || info.isSymbolicLink()) {
    throw new Error('OpenMausBot data and HOME directories must be real directories');
  }
  if (resolve(realpathSync(path)) !== path) {
    throw new Error('OpenMausBot data and HOME directories must use their canonical paths');
  }
}

function readMatchingManagerState(instanceRoot, { bridgeToken, port, webhookPort, platform }) {
  const statePath = join(instanceRoot, instanceStateName);
  let info;
  try {
    info = lstatSync(statePath);
  } catch (error) {
    if (error?.code === 'ENOENT') {
      throw new Error('OpenMausBot directories must be created by the Morde2 instance manager');
    }
    throw error;
  }
  if (!info.isFile() || info.isSymbolicLink()) {
    throw new Error('OpenMausBot instance state must be a regular file');
  }
  if (info.size > 4096) throw new Error('OpenMausBot instance state is too large');
  if (platform !== 'win32' && (info.mode & 0o077) !== 0) {
    throw new Error('OpenMausBot instance state permissions must be private');
  }

  let state;
  try {
    const contents = readFileSync(statePath);
    if (contents.byteLength > 4096) throw new Error('state is too large');
    state = JSON.parse(contents.toString('utf8'));
  } catch {
    throw new Error('OpenMausBot instance state is invalid');
  }

  const expectedKeys = ['capability', 'port', 'version', 'webhook_port'];
  if (!state || typeof state !== 'object' || Array.isArray(state) ||
    Object.keys(state).sort().join(',') !== expectedKeys.join(',') ||
    state.version !== 1 || state.port !== port || state.webhook_port !== webhookPort ||
    state.capability !== bridgeToken) {
    throw new Error('OpenMausBot directories do not match a Morde2-managed instance');
  }
}

function ownershipMarkerContents(path, role, { bridgeToken, port, webhookPort }) {
  return `${createHash('sha256')
    .update(`morde2-openmausbot-owner-v1\0${role}\0${path}\0${bridgeToken}\0${port}\0${webhookPort}`)
    .digest('hex')}\n`;
}

function ensureOwnershipMarker(path, role, identity, platform = process.platform) {
  const marker = join(path, ownerMarkerName);
  const expected = ownershipMarkerContents(path, role, identity);

  let info;
  try {
    info = lstatSync(marker);
  } catch (error) {
    if (error?.code !== 'ENOENT') throw error;
  }

  if (info) {
    if (!info.isFile() || info.isSymbolicLink() || info.size > 128) {
      throw new Error('OpenMausBot directory ownership marker is invalid');
    }
    if (readFileSync(marker, 'utf8') !== expected) {
      throw new Error('OpenMausBot directory belongs to another Morde2 instance');
    }
    if (platform !== 'win32' && (info.mode & 0o077) !== 0) chmodSync(marker, 0o600);
    return;
  }

  // The Portal has already created the sibling data/home paths and matching
  // instance.json. A marker is added only after that ownership proof succeeds.
  try {
    writeFileSync(marker, expected, { flag: 'wx', mode: 0o600 });
  } catch (error) {
    if (error?.code !== 'EEXIST') throw error;
    const created = lstatSync(marker);
    if (!created.isFile() || created.isSymbolicLink() || created.size > 128 || readFileSync(marker, 'utf8') !== expected) {
      throw new Error('OpenMausBot directory ownership marker changed during startup');
    }
    if (platform !== 'win32' && (created.mode & 0o077) !== 0) chmodSync(marker, 0o600);
  }
}

function ensurePrivateDirectory(path, platform = process.platform, containmentRoot = undefined) {
  if (containmentRoot) {
    const absolutePath = resolve(path);
    if (!contains(containmentRoot, absolutePath)) {
      throw new Error('OpenMausBot HOME configuration paths must stay inside the managed HOME');
    }
    for (let current = absolutePath; contains(containmentRoot, current); current = dirname(current)) {
      if (current === containmentRoot) break;
      try {
        const ancestor = lstatSync(current);
        if (ancestor.isSymbolicLink()) {
          throw new Error('OpenMausBot HOME configuration paths cannot contain symlinks');
        }
      } catch (error) {
        if (error?.code !== 'ENOENT') throw error;
      }
    }
  }
  mkdirSync(path, { recursive: true, mode: 0o700 });
  const info = lstatSync(path);
  if (!info.isDirectory() || info.isSymbolicLink()) {
    throw new Error('OpenMausBot data and HOME directories must be real directories');
  }
  const actual = realpathSync(path);
  if (containmentRoot && !contains(containmentRoot, actual)) {
    throw new Error('OpenMausBot HOME configuration paths must stay inside the managed HOME');
  }
  if (platform !== 'win32') chmodSync(actual, 0o700);
  return actual;
}

/**
 * Validate a Portal-created instance and prepare its private runtime environment.
 * Kept separate from process startup so boundary checks can be tested using only
 * synthetic instance state and temporary directories.
 */
export function prepareOpenMausBot(environment = process.env, options = {}) {
  const root = resolve(options.projectRoot ?? projectRoot);
  const platform = options.platform ?? process.platform;
  const configuredData = environment.MORDE_OPENMAUSBOT_DATA_DIR ??
    join(root, '.local/morde2/openmausbot-instances/manual/data');
  const configuredHome = environment.MORDE_OPENMAUSBOT_HOME ??
    join(root, '.local/morde2/openmausbot-instances/manual/home');
  const bridgeToken = environment.MORDE_OPENMAUSBOT_BRIDGE_TOKEN?.trim() ?? '';
  const modelGatewayURL = environment.OMB_MORDE_MODEL_GATEWAY_URL?.trim() ?? '';
  const rawModelIDs = environment.OMB_MORDE_MODEL_IDS ?? '';

  if (Number(process.versions.node.split('.')[0]) < 24) {
    throw new Error('OpenMausBot requires Node.js 24 or newer');
  }
  if (!capabilityPattern.test(bridgeToken)) {
    throw new Error('A per-instance Morde bridge capability is required');
  }
  if (modelGatewayURL) {
    let parsed;
    try { parsed = new URL(modelGatewayURL); } catch { throw new Error('The Morde model gateway URL is invalid'); }
    const host = parsed.hostname.replace(/^\[|\]$/g, '').toLowerCase();
    if (parsed.protocol !== 'http:' || !['127.0.0.1', '::1'].includes(host) || parsed.pathname !== '/api/model/v1' ||
      parsed.username || parsed.password || parsed.search || parsed.hash) {
      throw new Error('The Morde model gateway must use its loopback HTTP address');
    }
  } else if (rawModelIDs) {
    throw new Error('Morde model IDs require a model gateway URL');
  }
  const modelIDs = rawModelIDs ? rawModelIDs.split(',') : [];
  if (modelIDs.length > 512 || modelIDs.some((id) => !/^p[a-z0-9]{7}$/.test(id)) || new Set(modelIDs).size !== modelIDs.length) {
    throw new Error('Morde model connection IDs are invalid');
  }

  const port = parsePort(environment, 'MORDE_OPENMAUSBOT_PORT', 48899);
  const webhookPort = parsePort(environment, 'MORDE_OPENMAUSBOT_WEBHOOK_PORT', port + 1);
  const validPort = (value) => Number.isInteger(value) && value >= 1024 && value <= 65535;
  if (!isAbsolute(configuredData) || !isAbsolute(configuredHome)) {
    throw new Error('OpenMausBot data and HOME paths must be absolute');
  }
  if (!validPort(port) || !validPort(webhookPort) || port === webhookPort) {
    throw new Error('OpenMausBot and webhook ports must be distinct integers between 1024 and 65535');
  }

  const dataTarget = canonicalTarget(configuredData);
  const homeTarget = canonicalTarget(configuredHome);
  if (contains(dataTarget, homeTarget) || contains(homeTarget, dataTarget)) {
    throw new Error('OpenMausBot data and HOME directories must be separate and non-overlapping');
  }
  const legacyDataRoot = join(realpathSync(root), '.local/morde2/openmausbot');
  if (contains(legacyDataRoot, dataTarget) || contains(legacyDataRoot, homeTarget)) {
    throw new Error('The legacy OpenMausBot directory cannot be used by Morde2');
  }
  if (basename(dataTarget) !== 'data' || basename(homeTarget) !== 'home' || dirname(dataTarget) !== dirname(homeTarget)) {
    throw new Error('OpenMausBot data and HOME must be sibling directories created for one Morde2 instance');
  }

  // Do not create, chmod, or otherwise touch explicit paths until the Portal's
  // sibling state proves they belong to this capability and these ports.
  assertExistingRealDirectory(dataTarget);
  assertExistingRealDirectory(homeTarget);
  const instanceRoot = dirname(dataTarget);
  const identity = { bridgeToken, port, webhookPort };
  readMatchingManagerState(instanceRoot, { ...identity, platform });
  ensureOwnershipMarker(dataTarget, 'data', identity, platform);
  ensureOwnershipMarker(homeTarget, 'home', identity, platform);

  const data = ensurePrivateDirectory(dataTarget, platform);
  const userHome = ensurePrivateDirectory(homeTarget, platform);
  const xdgConfig = ensurePrivateDirectory(join(userHome, '.config'), platform, userHome);
  const xdgCache = ensurePrivateDirectory(join(userHome, '.cache'), platform, userHome);
  const xdgData = ensurePrivateDirectory(join(userHome, '.local/share'), platform, userHome);
  const xdgState = ensurePrivateDirectory(join(userHome, '.local/state'), platform, userHome);
  const temp = ensurePrivateDirectory(join(userHome, 'tmp'), platform, userHome);

  // Keep Bot state and user-level configuration separate from the copied Morde project.
  // Only pass a minimal environment; never inherit legacy HOME/XDG/provider credentials.
  // Deliberately omit OMB_LAN so both HTTP listeners use their loopback defaults.
  const childEnvironment = {
    PATH: environment.PATH || '/usr/bin:/bin',
    HOME: userHome,
    USERPROFILE: userHome,
    XDG_CONFIG_HOME: xdgConfig,
    XDG_CACHE_HOME: xdgCache,
    XDG_DATA_HOME: xdgData,
    XDG_STATE_HOME: xdgState,
    TMPDIR: temp,
    TMP: temp,
    TEMP: temp,
    LANG: environment.LANG || 'en_US.UTF-8',
    TZ: environment.TZ || 'Asia/Shanghai',
    OMB_DATA_DIR: data,
    OMB_PORT: String(port),
    OMB_WEBHOOK_PORT: String(webhookPort),
    OMB_LOOPBACK_TRUST: 'service',
    OMB_MORDE_MANAGED: '1',
    OMB_MORDE_BRIDGE_DIGEST: createHash('sha256').update(bridgeToken).digest('hex'),
    OPENSSL_CONF: '/dev/null',
    OMB_MORDE_BRIDGE_ROTATION: '1',
    OMB_OFF_THE_GRID: '1',
    OMB_TELEMETRY: '0',
    OMB_DAILY_CHECKIN: '0',
    NODE_DISABLE_COMPILE_CACHE: '1',
  };
  if (modelGatewayURL) {
    const ownerID = environment.OMB_MORDE_OWNER_ID;
    if (ownerID !== undefined) {
      if (!/^u[a-z0-9]{7}$/.test(ownerID)) throw new Error('Invalid Morde model owner');
      childEnvironment.OMB_MORDE_OWNER_ID = ownerID;
    }
    childEnvironment.OMB_MORDE_MODEL_GATEWAY_URL = modelGatewayURL;
    childEnvironment.OMB_MORDE_MODEL_IDS = modelIDs.join(',');
  }
  if (environment.SystemRoot) childEnvironment.SystemRoot = environment.SystemRoot;

  return {
    childEnvironment,
    data,
    home: userHome,
    port,
    runtime: join(root, 'runtime/openmausbot'),
    webhookPort,
  };
}

function startOpenMausBot() {
  let prepared;
  let command;
  try {
    if (process.env.MORDE_OPENMAUSBOT_BRIDGE_TOKEN !== undefined || process.stdin.isTTY) {
      throw new Error('Managed startup requires a private credential pipe');
    }
    const secret = readFileSync(0, 'utf8');
    prepared = prepareOpenMausBot({ ...process.env, MORDE_OPENMAUSBOT_BRIDGE_TOKEN: secret });
    command = managedSandboxCommand(prepared);
  } catch (error) {
    console.error(`Bot 启动配置无效: ${error.message}`);
    process.exitCode = 1;
    return;
  }

  const child = spawn(command.executable, [...command.args, '--experimental-strip-types', join(prepared.runtime, 'server/index.ts')], {
    cwd: prepared.runtime,
    env: prepared.childEnvironment,
    stdio: ['ignore', 'inherit', 'inherit'],
  });

  let shutdownTimer;
  let stopping = false;
  child.once('error', (error) => {
    console.error(`Bot 服务无法启动: ${error.message}`);
    process.exitCode = 1;
  });
  child.once('close', (code) => {
    if (shutdownTimer) clearTimeout(shutdownTimer);
    if (code !== null && code >= 0) process.exitCode = code;
    else if (process.exitCode === undefined) process.exitCode = 1;
  });

  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.on(signal, () => {
      if (stopping) {
        child.kill('SIGKILL');
        return;
      }
      stopping = true;
      child.kill(signal);
      shutdownTimer = setTimeout(() => {
        if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
      }, 30_000);
      shutdownTimer.unref();
    });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  startOpenMausBot();
}
