import { realpathSync } from 'node:fs';
import { dirname, join } from 'node:path';

// The only interpolated values in Seatbelt source are checked numeric ports.
// In particular do not inject user-supplied paths into the profile language.
export function managedSandboxCommand({ runtime, home, data, port, webhookPort, childEnvironment }) {
  if (process.platform !== 'darwin') throw new Error('Managed process sandbox unavailable on this system');
  const gateway = childEnvironment.OMB_MORDE_MODEL_GATEWAY_URL;
  const destination = gateway ? Number(new URL(gateway).port || 80) : null;
  for (const number of [port, webhookPort, ...(gateway ? [destination] : [])]) {
    if (!Number.isInteger(number) || number < 1 || number > 65535) throw new Error('Invalid sandbox port');
  }
  if (port === webhookPort || port === destination || webhookPort === destination) {
    throw new Error('Overlapping sandbox ports');
  }
  const node = realpathSync(process.execPath);
  const code = realpathSync(runtime);
  if (code !== runtime || [code, home, data].some(path => /[*,\r\n]/u.test(path) ||
      path.startsWith(code + '/') || code.startsWith(path + '/'))) {
    throw new Error('Invalid sandbox paths');
  }
  const state = join(dirname(data), 'instance.json');
  const parents = new Set();
  for (const path of [code, home, data, node]) {
    for (let p = dirname(path); p !== '/'; p = dirname(p)) parents.add(p);
  }
  const ancestors = [...parents].map((_, index) => `(literal (param "P${index}"))`).join(' ');
  const policy = String.raw`(version 1)
(deny default)
(allow process-exec (literal (param "NODE")))
(allow sysctl-read)
(allow signal (target self))
(allow file-read-metadata ${ancestors}
  (subpath "/System") (subpath "/usr/lib") (subpath "/opt/homebrew") (subpath "/usr/local")
  (literal "/usr") (literal "/opt") (literal "/dev") (subpath "/private/var/db/timezone"))
(allow file-read* file-map-executable
  (literal "/") (literal (param "NODE")) (subpath "/System") (subpath "/usr/lib")
  (regex #"^/(opt/homebrew|usr/local)/(Cellar|opt)/.*/[^/]+[.]dylib$")
  (subpath "/private/var/db/timezone") (literal "/dev/null") (literal "/dev/urandom") (literal "/dev/random"))
(allow file-read* (subpath (param "CODE")) (literal (param "STATE")))
(allow file-read* file-write* (subpath (param "DATA")) (subpath (param "HOME")))
(deny file-write* (literal (param "DATA_MARKER")) (literal (param "HOME_MARKER")))
(allow network-bind network-inbound (local ip "localhost:${port}") (local ip "localhost:${webhookPort}"))
(allow network-outbound (remote ip "localhost:${port}"))
${destination ? `(allow network-outbound (remote ip "localhost:${destination}"))` : ''}`;
  const params = {
    ...Object.fromEntries([...parents].map((path, index) => [`P${index}`, path])),
    NODE: node, CODE: code, DATA: data, HOME: home, STATE: state,
    DATA_MARKER: join(data, '.morde2-openmausbot-owner'), HOME_MARKER: join(home, '.morde2-openmausbot-owner'),
  };
  const args = Object.entries(params).flatMap(([name, value]) => ['-D', `${name}=${value}`]);
  args.push('-p', policy, node, '--no-addons', '--disable-sigusr1');
  return { executable: '/usr/bin/sandbox-exec', args };
}
