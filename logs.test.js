// 로그 정리(rotate) 테스트: node --test logs.test.js
const { test } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { rotate, backups } = require('./logs');

const MB = 1024 * 1024;
const tmp = () => fs.mkdtempSync(path.join(os.tmpdir(), 'kterm-'));

test('크기 이하면 그대로 둔다', () => {
  const file = path.join(tmp(), 'a.log');
  fs.writeFileSync(file, 'x'.repeat(100));
  assert.strictEqual(rotate(file, { maxMB: 1 }), null);
  assert.strictEqual(fs.statSync(file).size, 100);
});

test('크기를 넘으면 백업으로 옮긴다', () => {
  const file = path.join(tmp(), 'a.log');
  fs.writeFileSync(file, Buffer.alloc(MB + 1));
  const b = rotate(file, { maxMB: 1, keepDays: 7 }, new Date(2026, 11, 8, 15, 30, 0));
  assert.strictEqual(b, `${file}.2026-12-08_153000`);
  assert.ok(!fs.existsSync(file));
  assert.deepStrictEqual(backups(file), [b]);
});

test('보관 0일이면 백업 없이 비운다', () => {
  const file = path.join(tmp(), 'a.log');
  fs.writeFileSync(file, Buffer.alloc(MB + 1));
  assert.strictEqual(rotate(file, { maxMB: 1, keepDays: 0 }), '삭제');
  assert.strictEqual(fs.statSync(file).size, 0);
  assert.deepStrictEqual(backups(file), []);
});

test('보관 일수가 지난 백업만 지운다 (다른 파일은 건드리지 않음)', () => {
  const dir = tmp();
  const file = path.join(dir, 'a.log');
  const old = `${file}.2026-11-01_000000`;
  const recent = `${file}.2026-12-07_000000`;
  const other = path.join(dir, 'a.log.bak');
  for (const f of [file, old, recent, other]) fs.writeFileSync(f, 'x');
  const now = new Date(2026, 11, 8);
  fs.utimesSync(old, new Date(2026, 10, 1), new Date(2026, 10, 1));
  fs.utimesSync(recent, new Date(2026, 11, 7), new Date(2026, 11, 7));
  rotate(file, { maxMB: 50, keepDays: 7 }, now);
  assert.ok(!fs.existsSync(old));
  assert.ok(fs.existsSync(recent));
  assert.ok(fs.existsSync(other));
  assert.ok(fs.existsSync(file));
});

test('최대 크기 0 = 크기 제한 없음', () => {
  const file = path.join(tmp(), 'a.log');
  fs.writeFileSync(file, Buffer.alloc(MB + 1));
  assert.strictEqual(rotate(file, { maxMB: 0 }), null);
});
