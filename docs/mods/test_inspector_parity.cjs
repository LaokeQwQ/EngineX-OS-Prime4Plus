'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { build, inspect, tar, gzip, BOARD_CODES } = require('../site/mods.js');
const enc = new TextEncoder();

async function checked(manifest, files) {
  return (await build(manifest, files)).report;
}
function qml(data) { return { name: 'main.qml', data: typeof data === 'string' ? enc.encode(data) : data }; }
function manifest(extra = {}) {
  return { id: 'parity-test', name: 'Parity Test', version: '1.0.0', qmlFiles: { 'main.qml': 'qrc/Main.qml' }, ...extra };
}
function expectError(report, text) {
  assert.equal(report.ok, false, `expected failure, got ${JSON.stringify(report.errors)}`);
  assert.match(report.errors.join('\n'), new RegExp(text));
}
function retagTar(bytes, type) {
  const out = new Uint8Array(bytes);
  out[156] = type.charCodeAt(0);
  out.fill(32, 148, 156);
  let sum = 0;
  for (const b of out.subarray(0, 512)) sum += b;
  const field = Buffer.from(sum.toString(8).padStart(6, '0') + '\0 ');
  out.set(field, 148);
  return out;
}

// Shared with pkg/mods.TestInspectorArchiveParity. Render each member separately
// so directory records use real tar headers without using a system tar binary.
async function sharedCorpus() {
  const corpus = require('./testdata/inspector-parity.json');
  const failed = [];
  for (const tc of corpus.cases) {
    const man = { ...corpus.manifest, ...tc.fields };
    for (const k of tc.omit || []) delete man[k];
    const blocks = (tc.members || corpus.members).map((name) => {
      const dir = name.endsWith('/');
      const data = enc.encode(dir ? '' : name.endsWith('.json') ? JSON.stringify(man) : tc.page || 'Item {}\n');
      const member = tar([{ name, data }]).subarray(0, 512 + Math.ceil(data.length / 512) * 512);
      return dir ? retagTar(member, '5') : member;
    });
    const bytes = await gzip(Buffer.concat([...blocks, Buffer.alloc(1024)]));
    const r = await inspect(bytes, 'e');
    try {
      assert.equal(r.ok, tc.accept, 'errors: ' + JSON.stringify(r.errors));
      if (tc.reason) assert.ok(r.errors.some((e) => e.includes(tc.reason)), 'wrong rejection: ' + r.errors.join('; '));
      if (tc.publication) {
        for (const [locale, label, duplicate] of [
          ['e', 'Publication advice', 'duplicate'], ['s', '发布建议', '重复'], ['t', '發布建議', '重複'],
        ]) {
          const local = locale === 'e' ? r : await inspect(bytes, locale);
          assert.equal(local.ok, true);
          for (const key of tc.publication) {
            assert.ok(local.warnings.some((w) => w.includes(label) && w.includes(key === 'duplicate' ? duplicate : key)),
              'missing ' + locale + ' publication advice for ' + key);
          }
        }
      }
      console.log('PASS: ' + tc.case);
    } catch (e) {
      failed.push(tc.case);
      console.error('FAIL: ' + tc.case + ': ' + e.message.split('\n')[0]);
    }
  }
  console.log('Shared corpus: ' + (corpus.cases.length - failed.length) + '/' + corpus.cases.length);
  assert.deepEqual(failed, [], 'fixture mismatches');
  // Compare both directions: an omitted Go board and an extra browser alias
  // must each break the test rather than silently expanding the allowlist.
  const go = fs.readFileSync(path.join(__dirname, '../../internal/installer/proto/boards.go'), 'utf8');
  const codes = Array.from(go.matchAll(/\bCode:\s*"([^"]+)"/g), (m) => m[1]);
  assert.ok(codes.length > 0);
  assert.deepEqual([...BOARD_CODES].sort(), codes.sort(), 'board allowlist differs from Go');
}

// Shared with pkg/mods.TestTileEntryParity (#534).
async function tileCorpus() {
  const { cases } = require('./testdata/tile-parity.json');
  const failed = [];
  for (const tc of cases) {
    let text = tc.raw ?? JSON.stringify(tc.manifest);
    const files = Object.entries(tc.files).map(([name, text]) => ({ name, data: enc.encode(name === 'Tile.qml' ? text.padEnd(tc.pad || 0) : text) }));
    for (let i = 0; i < (tc.more?.count || 0); i++) {
      files.push({ name: `m${i}.qml`, data: enc.encode('Item{}'.padEnd(tc.more.bytes)) });
      text = text.replace('"qmlFiles":{', `"qmlFiles":{"m${i}.qml":"More/M${i}.qml",`);
    }
    const r = await inspect(await gzip(tar([{ name: 'mod.json', data: enc.encode(text) }, ...files])));
    const why = r.errors.join('; ');
    if (r.ok === tc.accept && (!tc.reason || why.includes(tc.reason))) continue;
    failed.push(tc.case);
    console.error(`FAIL: ${tc.case}: ${why || 'accepted'}`);
  }
  console.log(`Tile corpus: ${cases.length - failed.length}/${cases.length}`);
  assert.deepEqual(failed, [], 'tile mismatches');
}

(async () => {
  await sharedCorpus();
  await tileCorpus();
  let report = await checked(manifest(), [qml('Item { width: 1 }')]);
  assert.equal(report.ok, true, report.errors.join('; '));

  report = await checked(manifest(), [qml(new Uint8Array(524289).fill(65))]);
  expectError(report, 'exceeds 512 KiB');

  report = await checked(manifest(), [qml(new Uint8Array())]);
  expectError(report, 'is empty');

  report = await checked(manifest(), [qml(Uint8Array.from([0xff, 0xfe, 0x00]))]);
  expectError(report, 'not valid UTF-8');

  report = await checked(manifest(), [qml('Item { width: 1')]);
  expectError(report, 'unclosed');
  report = await checked(manifest(), [qml('Item { text: "unterminated }')]);
  expectError(report, 'unclosed string literal');
  report = await checked(manifest(), [qml('Item { /* unterminated')]);
  expectError(report, 'unclosed multi-line comment');

  report = await checked(manifest({ qmlFiles: { 'main.qml': 'qrc/Main.qml', 'other.qml': 'qrc/Main.qml' } }), [qml('Item {}'), { name: 'other.qml', data: enc.encode('Item {}') }]);
  assert.equal(report.ok, true, report.errors.join('; '));
  assert.match(report.warnings.join('\n'), /Publication advice: duplicate QML destination/);
  report = await checked(manifest({ qmlFiles: { 'main.qml': 'qrc/Main.txt' } }), [qml('Item {}')]);
  expectError(report, 'must end with .qml');

  report = await checked(manifest({ minEngineVersion: '1.2', maxEngineVersion: '1.0.0' }), [qml('Item {}')]);
  expectError(report, 'minEngineVersion');
  report = await checked(manifest({ minEngineVersion: '1.0.0', maxEngineVersion: '2.0.0', supportedBoards: ['prime-4', 'sc6000'] }), [qml('Item {}')]);
  expectError(report, 'supportedBoards');
  report = await checked(manifest({ minEngineVersion: '1.0.0', maxEngineVersion: '2.0.0', supportedBoards: ['jc11', 'JP13'] }), [qml('Item {}')]);
  assert.equal(report.ok, true, report.errors.join('; '));
  report = await checked(manifest({ supportedBoards: ['ok', 42] }), [qml('Item {}')]);
  expectError(report, 'supportedBoards');

  const regular = tar([{ name: 'parity-test/mod.json', data: enc.encode(JSON.stringify(manifest())) }, qml('Item {}')]);
  report = await inspect(await gzip(retagTar(regular, '2')));
  expectError(report, 'unsupported archive entry type');
  report = await inspect(await gzip(retagTar(regular, '3')));
  expectError(report, 'unsupported archive entry type');

  // Dot task 23 r2 finding 1: tar type 7 (contiguous file) is rejected by the deck installer.
  report = await inspect(await gzip(retagTar(regular, '7')));
  expectError(report, 'unsupported archive entry type 7');

  // Finding 2: names that differ only by "./" segments extract to the same path on the deck.
  const mj = { name: 'parity-test/mod.json', data: enc.encode(JSON.stringify(manifest())) };
  report = await inspect(await gzip(tar([mj, { name: 'parity-test/./main.qml', data: enc.encode('Item {}') }, { name: 'parity-test/main.qml', data: enc.encode('Item {}') }])));
  expectError(report, 'duplicate archive path');
  report = await inspect(await gzip(tar([mj, { name: './parity-test/main.qml', data: enc.encode('Item {}') }, { name: 'parity-test/./main.qml', data: enc.encode('Item {}') }])));
  expectError(report, 'duplicate archive path');
  report = await inspect(await gzip(tar([mj, { name: 'parity-test/./main.qml', data: enc.encode('Item {}') }])));
  assert.equal(report.ok, true, report.errors.join('; '));

  // A normalized source is still validated, not merely found by name.
  report = await checked(manifest({ qmlFiles: { 'a/./main.qml': 'Deck/Main.qml' } }),
    [{ name: 'a/main.qml', data: enc.encode('Item {') }]);
  expectError(report, 'unclosed');

  const many = [{ name: 'parity-test/mod.json', data: enc.encode(JSON.stringify({ id: 'parity-test', name: 'x', version: '1.0.0', script: 'run.sh' })) }, { name: 'parity-test/run.sh', data: enc.encode('#!/bin/sh') }];
  for (let i = 0; i < 4095; i++) many.push({ name: `parity-test/assets/${i}.txt`, data: new Uint8Array() });
  report = await inspect(await gzip(tar(many)));
  expectError(report, 'too many entries');

  const bomb = [{ name: 'parity-test/mod.json', data: enc.encode(JSON.stringify({ id: 'parity-test', name: 'x', version: '1.0.0', script: 'run.sh' })) }, { name: 'parity-test/run.sh', data: new Uint8Array(33 * 1024 * 1024) }];
  report = await inspect(await gzip(tar(bomb)));
  expectError(report, '32 MiB');

  // The deck's json.Unmarshal rejects a BOM and a manifest over 64 KiB.
  const mjBytes = (data) => ({ name: 'parity-test/mod.json', data });
  const qmlMember = { name: 'parity-test/main.qml', data: enc.encode('Item {}') };
  const goodJson = JSON.stringify(manifest());
  report = await inspect(await gzip(tar([mjBytes(Buffer.concat([Buffer.from([0xef, 0xbb, 0xbf]), enc.encode(goodJson)])), qmlMember])));
  expectError(report, 'invalid JSON');
  report = await inspect(await gzip(tar([mjBytes(enc.encode(goodJson.replace('"Parity Test"', '"' + 'x'.repeat(70000) + '"'))), qmlMember])));
  expectError(report, '64 KiB');

  console.log('PASS: board list matches Go; existing inspector regression suite passed');
})().catch((err) => { console.error(err.stack || err); process.exitCode = 1; });
