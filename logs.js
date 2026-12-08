// 로그 파일 정리: 크기가 넘치면 옆으로 옮기고(rotate), 오래된 백업은 지운다
// Spring 의 logging.logback.rollingpolicy (max-file-size / max-history) 와 같은 방식
//   api.log  →  api.log.2026-12-08_153000  (백업)  →  보관 일수가 지나면 삭제
const fs = require('node:fs');
const path = require('node:path');

const DEFAULT_MAX_MB = 50; // 로그 파일 최대 크기
const DEFAULT_KEEP_DAYS = 7; // 백업 보관 일수 (0 = 백업 없이 바로 삭제)
const DAY = 24 * 60 * 60 * 1000;
const STAMP = /^\d{4}-\d{2}-\d{2}_\d{6}$/;

// 2026-12-08_153000 (로컬 시간)
function stamp(d = new Date()) {
  const z = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${z(d.getMonth() + 1)}-${z(d.getDate())}_${z(d.getHours())}${z(d.getMinutes())}${z(d.getSeconds())}`;
}

// 숫자 설정값: 비어 있으면 기본값, 0 이상 숫자만 인정
function num(v, def) {
  const n = Number(v);
  return v === undefined || v === '' || v === null || !Number.isFinite(n) || n < 0 ? def : n;
}

// file 의 백업 파일 목록 (같은 폴더의 file.<날짜>)
function backups(file) {
  const dir = path.dirname(file);
  const base = path.basename(file) + '.';
  let names;
  try {
    names = fs.readdirSync(dir);
  } catch {
    return [];
  }
  return names.filter((n) => n.startsWith(base) && STAMP.test(n.slice(base.length))).map((n) => path.join(dir, n));
}

// 크기가 넘치면 백업으로 옮기고, 오래된 백업을 지운다. 옮겼으면 백업 경로(또는 '삭제')를 돌려준다
// 쓰는 쪽은 매번 appendFile 로 열고 닫기 때문에 실행 중에도 rename 해도 된다 (다음 쓰기가 새 파일을 만든다)
function rotate(file, { maxMB, keepDays } = {}, now = new Date()) {
  const max = num(maxMB, DEFAULT_MAX_MB);
  const keep = num(keepDays, DEFAULT_KEEP_DAYS);
  let result = null;

  let size = 0;
  try {
    size = fs.statSync(file).size;
  } catch {
    // 아직 파일이 없음
  }
  if (max > 0 && size > max * 1024 * 1024) {
    if (keep > 0) {
      result = `${file}.${stamp(now)}`;
      fs.renameSync(file, result);
    } else {
      fs.writeFileSync(file, ''); // 보관 안 함 → 그냥 비운다
      result = '삭제';
    }
  }

  for (const b of backups(file)) {
    try {
      if (now - fs.statSync(b).mtimeMs > keep * DAY) fs.rmSync(b, { force: true });
    } catch {
      // 다른 곳에서 이미 지움
    }
  }
  return result;
}

module.exports = { rotate, backups, stamp, DEFAULT_MAX_MB, DEFAULT_KEEP_DAYS };
