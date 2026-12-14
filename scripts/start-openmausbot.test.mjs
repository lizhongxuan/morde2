import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { createServer } from 'node:net';
import { copyFileSync, symlinkSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { managedSandboxCommand } from './start-openmausbot-sandbox.mjs';
import { prepareOpenMausBot } from './start-openmausbot.mjs';

const capability = 'A'.repeat(43);
const port = 49137;
const webhookPort = 49138;

function createManagedFixture(t, suffix = 'one') {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'morde2-openmausbot-boundary-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const instanceRoot = join(root, `instance-${suffix}`);
  const data = join(instanceRoot, 'data');
  const home = join(instanceRoot, 'home');
  mkdirSync(data, { recursive: true, mode: 0o700 });
  mkdirSync(home, { recursive: true, mode: 0o700 });
  writeFileSync(join(instanceRoot, 'instance.json'), JSON.stringify({
    version: 1,
    port,
    webhook_port: webhookPort,
    capability,
  }), { mode: 0o600 });
  const environment = {
    PATH: '/synthetic/bin',
    HOME: '/old-project/home',
    USERPROFILE: '/old-project/profile',
    XDG_CONFIG_HOME: '/old-project/config',
    XDG_CACHE_HOME: '/old-project/cache',
    XDG_DATA_HOME: '/old-project/data',
    XDG_STATE_HOME: '/old-project/state',
    OPENAI_API_KEY: 'synthetic-must-not-be-forwarded',
    ANTHROPIC_API_KEY: 'synthetic-must-not-be-forwarded',
    MORDE_OPENMAUSBOT_DATA_DIR: data,
    MORDE_OPENMAUSBOT_HOME: home,
    MORDE_OPENMAUSBOT_PORT: String(port),
    MORDE_OPENMAUSBOT_WEBHOOK_PORT: String(webhookPort),
    MORDE_OPENMAUSBOT_BRIDGE_TOKEN: capability,
    LANG: 'C.UTF-8',
    TZ: 'UTC',
  };
  return { data, environment, home, instanceRoot, root };
}

test('requires a matching Portal instance state before touching explicit directories', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'morde2-unmanaged-openmausbot-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const data = join(root, 'data');
  const home = join(root, 'home');
  mkdirSync(data, { mode: 0o755 });
  mkdirSync(home, { mode: 0o755 });
  writeFileSync(join(data, 'keep.txt'), 'synthetic old data');
  const environment = {
    MORDE_OPENMAUSBOT_DATA_DIR: data,
    MORDE_OPENMAUSBOT_HOME: home,
    MORDE_OPENMAUSBOT_BRIDGE_TOKEN: capability,
  };

  assert.throws(() => prepareOpenMausBot(environment), /created by the Morde2 instance manager/);
  assert.equal(readFileSync(join(data, 'keep.txt'), 'utf8'), 'synthetic old data');
  assert.equal(statSync(data).mode & 0o777, 0o755);
  assert.equal(statSync(home).mode & 0o777, 0o755);
  assert.throws(() => statSync(join(data, '.morde2-openmausbot-owner')), { code: 'ENOENT' });
});

test('claims only the state-matched sibling data and HOME directories and isolates child environment', (t) => {
  const fixture = createManagedFixture(t);
  writeFileSync(join(fixture.data, 'synthetic-existing-state.txt'), 'preserve');
  const prepared = prepareOpenMausBot(fixture.environment);

  assert.equal(prepared.data, fixture.data);
  assert.equal(prepared.home, fixture.home);
  assert.equal(prepared.childEnvironment.OMB_DATA_DIR, fixture.data);
  assert.equal(prepared.childEnvironment.HOME, fixture.home);
  assert.equal(prepared.childEnvironment.USERPROFILE, fixture.home);
  assert.equal(prepared.childEnvironment.OMB_PORT, String(port));
  assert.equal(prepared.childEnvironment.OMB_WEBHOOK_PORT, String(webhookPort));
  assert.equal(JSON.stringify(prepared.childEnvironment).includes(capability), false);
  assert.match(prepared.childEnvironment.OMB_MORDE_BRIDGE_DIGEST, /^[a-f0-9]{64}$/);
  assert.equal('OPENAI_API_KEY' in prepared.childEnvironment, false);
  assert.equal('ANTHROPIC_API_KEY' in prepared.childEnvironment, false);
  assert.equal(prepared.childEnvironment.XDG_CONFIG_HOME, join(fixture.home, '.config'));
  assert.equal(readFileSync(join(fixture.data, 'synthetic-existing-state.txt'), 'utf8'), 'preserve');

  if (process.platform !== 'win32') {
    assert.equal(statSync(fixture.data).mode & 0o777, 0o700);
    assert.equal(statSync(fixture.home).mode & 0o777, 0o700);
    assert.equal(statSync(join(fixture.data, '.morde2-openmausbot-owner')).mode & 0o777, 0o600);
    assert.equal(statSync(join(fixture.home, '.morde2-openmausbot-owner')).mode & 0o777, 0o600);
  }

  assert.doesNotThrow(() => prepareOpenMausBot(fixture.environment));
});

test('rejects directories when the manager state belongs to a different capability or port', (t) => {
  const fixture = createManagedFixture(t);
  const wrongCapabilityEnvironment = {
    ...fixture.environment,
    MORDE_OPENMAUSBOT_BRIDGE_TOKEN: 'B'.repeat(43),
  };
  assert.throws(() => prepareOpenMausBot(wrongCapabilityEnvironment), /do not match a Morde2-managed instance/);
  assert.throws(() => statSync(join(fixture.data, '.morde2-openmausbot-owner')), { code: 'ENOENT' });

  const wrongPortEnvironment = {
    ...fixture.environment,
    MORDE_OPENMAUSBOT_PORT: String(port + 10),
  };
  assert.throws(() => prepareOpenMausBot(wrongPortEnvironment), /do not match a Morde2-managed instance/);
});

test('rejects copied ownership markers from a different path', (t) => {
  const first = createManagedFixture(t, 'first');
  const second = createManagedFixture(t, 'second');
  prepareOpenMausBot(first.environment);
  copyFileSync(join(first.data, '.morde2-openmausbot-owner'), join(second.data, '.morde2-openmausbot-owner'));

  assert.throws(() => prepareOpenMausBot(second.environment), /belongs to another Morde2 instance/);
});

test('rejects the legacy single-instance directory even if an instance state is present', (t) => {
  const fixture = createManagedFixture(t);
  const legacyRoot = join(fixture.root, '.local/morde2/openmausbot');
  const data = join(legacyRoot, 'data');
  const home = join(legacyRoot, 'home');
  mkdirSync(data, { recursive: true, mode: 0o700 });
  mkdirSync(home, { recursive: true, mode: 0o700 });
  writeFileSync(join(legacyRoot, 'instance.json'), JSON.stringify({
    version: 1,
    port,
    webhook_port: webhookPort,
    capability,
  }), { mode: 0o600 });

  assert.throws(() => prepareOpenMausBot({
    ...fixture.environment,
    MORDE_OPENMAUSBOT_DATA_DIR: data,
    MORDE_OPENMAUSBOT_HOME: home,
  }, { projectRoot: fixture.root }), /legacy OpenMausBot directory/);
  assert.throws(() => statSync(join(data, '.morde2-openmausbot-owner')), { code: 'ENOENT' });
  assert.throws(() => statSync(join(home, '.morde2-openmausbot-owner')), { code: 'ENOENT' });
});

test('rejects swapped data and HOME roles before filesystem mutation', (t) => {
  const fixture = createManagedFixture(t);
  const environment = {
    ...fixture.environment,
    MORDE_OPENMAUSBOT_DATA_DIR: fixture.home,
    MORDE_OPENMAUSBOT_HOME: fixture.data,
  };

  assert.throws(() => prepareOpenMausBot(environment), /sibling directories created for one Morde2 instance/);
  assert.throws(() => statSync(join(fixture.data, '.morde2-openmausbot-owner')), { code: 'ENOENT' });
  assert.throws(() => statSync(join(fixture.home, '.morde2-openmausbot-owner')), { code: 'ENOENT' });
});

test('Makefile keeps Bot and PC startup targets independent', (t) => {
  const makefile = readFileSync(new URL('../Makefile', import.meta.url), 'utf8');
  assert.match(makefile, /^pc:\s*$/m);
  assert.match(makefile, /^bot:\s*$/m);
  assert.doesNotMatch(makefile, /^pc:[^\n]+$/m);
  assert.doesNotMatch(makefile, /^bot:[^\n]+$/m);
  assert.match(makefile, /node scripts\/start-openmausbot\.mjs/);
});

test('Darwin enforces the managed process policy across two users and a synthetic project directory', {
  skip: process.platform !== 'darwin', timeout: 20_000,
}, async t => {
  const listeners = [];
  t.after(() => { for (const listener of listeners) listener.close(); });
  for (let i = 0; i < 4; i++) {
    const server = createServer(socket => socket.end());
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    listeners.push(server);
  }
  const [gateway, ownerA, ownerB, project] = listeners.map(server => server.address().port);
  const spaces = ['user-a', 'user-b', 'project'].map((name, i) => {
    const fixture = createManagedFixture(t, name);
    const prepared = prepareOpenMausBot(fixture.environment);
    const file = join(prepared.data, 'private');
    writeFileSync(file, name);
    return { ...prepared, file, port: [ownerA, ownerB, project][i] };
  });
  for (const space of spaces) {
    const others = spaces.filter(item => item !== space);
    const alias = join(space.home, 'foreign');
    symlinkSync(others[0].file, alias);
    space.childEnvironment.OMB_MORDE_MODEL_GATEWAY_URL = `http://127.0.0.1:${gateway}/api/model/v1`;
    const { executable, args } = managedSandboxCommand(space);
    const probe = `
      import assert from 'node:assert/strict';
      import { spawnSync } from 'node:child_process';
      import { readFileSync, writeFileSync, statSync } from 'node:fs';
      import { connect } from 'node:net';
      const { own, foreign, denied, allowed } = JSON.parse(process.argv[1]);
      writeFileSync(own, 'own');
      assert.equal(readFileSync(own, 'utf8'), 'own');
      const forbidden = err => ['EPERM', 'EACCES'].includes(err?.code);
      for (const path of foreign) {
        assert.throws(() => readFileSync(path), forbidden);
        assert.throws(() => writeFileSync(path, 'forbidden'), forbidden);
      }
      assert.throws(() => statSync(foreign[0]), forbidden);
      for (const exe of [process.execPath, '/usr/bin/true']) assert.ok(forbidden(spawnSync(exe, ['-v']).error));
      const attempt = port => new Promise(resolve => {
        const socket = connect(port, '127.0.0.1');
        socket.once('connect', () => { socket.destroy(); resolve('connected'); });
        socket.once('error', e => resolve(e.code));
      });
      for (const p of allowed) assert.equal(await attempt(p), 'connected');
      for (const p of denied) assert.equal(await attempt(p), 'EPERM');
      assert.equal(process.env.OMB_MORDE_BRIDGE_TOKEN, undefined);
    `;
    const input = { own: space.file, foreign: [...others.map(x => x.file), alias],
      denied: others.map(x => x.port), allowed: [gateway, space.port] };
    const child = spawn(executable, [...args, '--input-type=module', '-e', probe, JSON.stringify(input)], {
      cwd: space.runtime, env: space.childEnvironment, stdio: ['ignore', 'ignore', 'pipe'],
    });
    let errors = '';
    child.stderr.on('data', chunk => { errors += chunk; });
    const [status] = await once(child, 'close');
    assert.equal(status, 0, errors);
  }
});
