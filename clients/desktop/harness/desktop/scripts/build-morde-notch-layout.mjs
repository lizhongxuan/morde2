import { execFileSync } from 'node:child_process';
import { chmodSync, copyFileSync, mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

if (process.platform !== 'darwin') process.exit(0);

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, '..');
const source = resolve(root, 'mac/notch-layout/main.swift');
const output = resolve(root, 'bin/morde-screen-layout');
const icon = resolve(root, 'resources/morde-icon.png');
const currentArch = process.arch === 'x64' ? 'x86_64' : process.arch;
const archs = (process.env.MORDE_NOTCH_LAYOUT_ARCHS || currentArch).split(',').map((value) => value.trim()).filter(Boolean);
const sdk = execFileSync('xcrun', ['--show-sdk-path'], { encoding: 'utf8' }).trim();
if (!sdk) throw new Error('Could not locate the macOS SDK for the notch layout helper');
mkdirSync(dirname(output), { recursive: true });
const built = [];
for (const arch of archs) {
  if (!['arm64', 'x86_64'].includes(arch)) throw new Error(`Unsupported Mac architecture for notch layout helper: ${arch}`);
  const target = `${arch}-apple-macos12.0`;
  const path = archs.length === 1 ? output : `${output}.${arch}`;
  execFileSync('swiftc', ['-O', '-swift-version', '5', '-parse-as-library', '-target', target, '-sdk', sdk, source, '-framework', 'AppKit', '-o', path], { stdio: 'inherit' });
  built.push(path);
}
if (built.length > 1) {
  execFileSync('lipo', ['-create', ...built, '-output', output], { stdio: 'inherit' });
}
chmodSync(output, 0o755);
copyFileSync(icon, resolve(root, 'bin/morde-icon.png'));
