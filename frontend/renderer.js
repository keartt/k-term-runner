// 화면: 목록 / 버튼 / 로그 표시 / 검색 / 포트 화면 담당 (runner.js 의 window.runner 만 사용)
//
// 왼쪽 목록의 명령: { id, name, cmd, cwd, encoding, logFile, logMaxMB, logKeepDays }
//   logFile 이 비어 있으면 앱 데이터 폴더/logs/<id>.log 에 쌓인다
//   로그는 일자별 파일로 나뉜다 (logs.go). 날짜 버튼으로 하루치를 골라서 본다
//
// 앱이 가볍게 뜨도록 지금 보고 있는 명령 + 날짜의 로그만 들고 있다 (나머지는 파일에만 있음)

// 화면에 들고 있는 최대 줄 수. 넘치면 오래된 줄부터 버린다 (전체는 로그 파일에 있음)
const MAX_LINES = 50000;
// 로그창은 CHUNK 줄씩 <div> 블록으로 나눠 넣는다 (style.css 의 #log > div 참고)
// <pre> 하나에 몇만 줄을 넣으면 한 줄 붙일 때마다 전체 레이아웃을 다시 계산해서 버벅인다
const CHUNK = 500;

let procs = []; // 등록 목록
let running = new Set(); // 실행 중인 id
let currentId = null; // 지금 보고 있는 명령
let lastId = null; // 포트 화면으로 가기 전에 보던 명령 (돌아올 때 다시 선택)
let today = null; // 오늘 날짜 (날짜 목록의 첫 번째)
let day = null; // 보고 있는 날짜 (2026-12-08)
let lines = []; // 화면에 보이는 줄 (검색 중이면 일치하는 줄만)
let partial = ''; // 아직 줄바꿈이 안 온 마지막 조각
let cut = false; // 앞부분이 잘렸는지 (그날 로그가 2MB 넘음)
let query = ''; // 검색어 (소문자)
let matched = 0; // 검색 일치 수 (화면에는 최근 5000줄까지만)
let ready = false; // 로그를 다 불러왔는지 (불러오는 동안 들어온 로그는 버린다, 파일에는 남아 있음)
let loadSeq = 0; // 불러오기 요청 번호 (빨리 바꿔 누르면 늦게 온 이전 응답은 버린다)
let dayList = []; // 날짜 목록 [{ day, size }]
let desc = localStorage.getItem('order') === 'desc'; // true = 최신순
let editingId = null; // 수정 중인 id (null 이면 새로 추가)

const $ = (id) => document.getElementById(id);
const logEl = $('log');
const current = () => procs.find((p) => p.id === currentId);
const matches = (line) => line.toLowerCase().includes(query);
const dayLabel = (d) => (d === today ? '오늘' : d);
const size = (n) => (n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)}MB` : `${Math.ceil(n / 1024)}KB`);

// 들어온 텍스트를 줄 단위로 쪼갠다. 새로 완성된 줄 목록을 돌려준다
function splitText(text) {
  const parts = (partial + text).split(/\r?\n/);
  partial = parts.pop(); // 마지막 조각은 줄이 아직 안 끝났을 수 있으니 보관
  return parts;
}

// ===== 로그 그리기 =====
// WARN / ERROR 줄만 <span> 으로 감싸 색을 입힌다. 나머지 줄은 이어 붙여 텍스트 하나로
// (줄마다 요소를 만들면 몇만 줄에서 느려진다). 레벨 글자는 대문자 단어만 본다
const LEVEL = /\b(?:(ERROR|FATAL|SEVERE)|(WARN|WARNING))\b/;
function paint(list) {
  const frag = document.createDocumentFragment();
  let plain = '';
  for (const line of list) {
    const m = LEVEL.exec(line);
    if (!m) {
      plain += line + '\n';
      continue;
    }
    if (plain) frag.append(plain);
    plain = '';
    // textContent 로 넣어야 로그 안의 <태그> 가 HTML 로 해석되지 않는다
    frag.append(Object.assign(document.createElement('span'), { className: m[1] ? 'e' : 'w', textContent: line + '\n' }));
  }
  if (plain) frag.append(plain);
  return frag;
}

let edgeLines = 0; // 끝 블록(오래된순: 맨 아래, 최신순: 맨 위)에 들어 있는 줄 수

// 줄을 시간순으로 받아서 끝 블록에 붙인다. 최신순이면 뒤집어서 위에 붙인다
function addLines(list) {
  let i = 0;
  while (i < list.length) {
    let chunk = desc ? logEl.firstElementChild : logEl.lastElementChild;
    if (!chunk || edgeLines >= CHUNK) {
      chunk = document.createElement('div');
      desc ? logEl.prepend(chunk) : logEl.append(chunk);
      edgeLines = 0;
    }
    const part = list.slice(i, i + CHUNK - edgeLines);
    desc ? chunk.prepend(paint(part.reverse())) : chunk.append(paint(part));
    edgeLines += part.length;
    i += part.length;
  }
}

// 새 로그가 붙는 쪽 끝에 붙어 있는지 (사용자가 스크롤해서 다른 곳을 보는 중이면 false)
const atEdge = () =>
  desc ? logEl.scrollTop <= 5 : logEl.scrollTop + logEl.clientHeight >= logEl.scrollHeight - 5;
const scrollToEdge = () => (logEl.scrollTop = desc ? 0 : logEl.scrollHeight);

// 처음부터 다시 그린다 (날짜/정렬 변경, 오래된 줄 잘라낼 때)
function renderLog() {
  queued = [];
  needFull = false;
  logEl.replaceChildren();
  edgeLines = 0;
  addLines(lines);
  updateCount();
  scrollToEdge();
  updateLive();
}

// 줄 수 표시: 검색 중이면 일치 수
function updateCount() {
  const el = $('count');
  if (query) {
    el.textContent = `${matched}건 일치`;
    el.title = matched > lines.length ? `최근 ${lines.length}건만 표시` : '';
  } else {
    el.textContent = `${lines.length}줄${cut ? ' (앞부분 생략)' : ''}`;
    el.title = cut ? '그날 로그의 끝부분 2MB 만 표시. 전체는 검색하거나 파일 열기로' : '';
  }
}

// 새 줄만 끝에 덧붙인다. 다른 곳을 보는 중이면 화면을 움직이지 않는다
// (덧붙이기만 하므로 드래그로 선택해 둔 영역도 풀리지 않는다)
function appendLog(list) {
  const stick = atEdge();
  addLines(list);
  updateCount();
  if (stick) scrollToEdge();
  updateLive();
}

// 하단 추적 상태: 실시간 / 자동 스크롤 멈춤 (프로세스 중지와는 별개) / 지난 로그
function updateLive() {
  const el = $('live');
  const edge = atEdge();
  const past = day !== today;
  el.textContent = past ? '지난 로그' : edge ? '실시간' : '자동 스크롤 멈춤';
  el.className = past ? 'off' : edge ? '' : 'paused';
  $('toEdge').hidden = edge;
  $('toEdge').lastChild.textContent = desc ? '맨 위로' : '맨 아래로';
  $('toEdge').firstChild.style.rotate = desc ? '180deg' : '';
}
logEl.addEventListener('scroll', updateLive, { passive: true });
$('toEdge').onclick = () => {
  scrollToEdge();
  updateLive();
};

// 들어온 줄은 모아 두었다가 화면 프레임마다 한 번만 그린다
// (창이 숨겨져 있으면 프레임이 멈춰서 그리지 않고 모아만 둔다 → 다시 열 때 한 번에 그림)
let queued = [];
let needFull = false; // 오래된 줄이 잘려서 전체를 다시 그려야 함
let frame = 0;
function queueLines(added, trimmed) {
  needFull ||= trimmed;
  if (!needFull) queued = queued.concat(added);
  if (queued.length > CHUNK * 10) needFull = true; // 너무 많이 밀렸으면 그냥 전체 다시 그리기
  frame ||= requestAnimationFrame(() => {
    frame = 0;
    if (needFull) return renderLog();
    const list = queued;
    queued = [];
    appendLog(list);
  });
}

// 실시간 로그 (오늘 로그를 보고 있을 때만 화면에 붙인다)
function onLog({ id, text }) {
  if (id !== currentId || day !== today || !ready) return;
  let added = splitText(text);
  if (query) {
    added = added.filter(matches);
    matched += added.length;
  }
  lines.push(...added);
  // 한도의 1.2배를 넘을 때만 한 번에 잘라낸다 (매번 자르면 매번 전체 다시 그리기가 돼서 느림)
  const trimmed = lines.length > MAX_LINES * 1.2;
  if (trimmed) lines.splice(0, lines.length - MAX_LINES);
  queueLines(added, trimmed);
}

// ===== 일자별 로그 =====

// 날짜 버튼 다시 불러오기. 보던 날짜가 없어졌으면 오늘로
async function loadDays() {
  const p = current();
  const list = p ? await runner.days(p) : [];
  dayList = list;
  today = list[0]?.day ?? null;
  if (!list.some((d) => d.day === day)) day = today;
  $('days').replaceChildren(
    ...list.map((d) => {
      const b = document.createElement('button');
      b.append(dayLabel(d.day) + ' ');
      b.append(Object.assign(document.createElement('small'), { textContent: size(d.size) }));
      b.classList.toggle('active', d.day === day);
      b.onclick = () => {
        day = d.day;
        loadDays();
        loadLog();
      };
      return b;
    }),
  );
  updateScope();
}

// 검색창 옆 안내: 검색이 화면 일부가 아니라 그날 로그 전체에서 된다는 걸 보여준다
function updateScope() {
  const d = dayList.find((x) => x.day === day);
  $('scope').textContent = !d ? '' : query ? `${dayLabel(day)} 전체에서 검색` : `${dayLabel(day)} · ${size(d.size)}`;
}

// 보고 있는 날짜의 로그를 불러온다. 검색 중이면 그날 로그 전체에서 검색 (화면에 없는 앞부분 포함)
async function loadLog() {
  const p = current();
  const seq = ++loadSeq;
  ready = false;
  partial = '';
  cut = false;
  if (!p || !day) {
    lines = [];
  } else if (query) {
    const r = await runner.search(p, day, query);
    if (seq !== loadSeq) return;
    lines = r.lines;
    matched = r.total;
  } else {
    const r = await runner.readLog(p, day);
    if (seq !== loadSeq) return;
    lines = splitText(r.text).slice(-MAX_LINES);
    cut = r.cut;
  }
  ready = true;
  renderLog();
}

// 왼쪽 목록 + 버튼 활성/비활성 갱신
function renderList() {
  $('list').replaceChildren(
    ...(procs.length ? [] : [Object.assign(document.createElement('li'), { className: 'placeholder', textContent: '아직 등록된 명령이 없습니다' })]),
    ...procs.map((p) => {
      const on = running.has(p.id);
      const li = document.createElement('li');
      li.title = `${p.name}\n${p.cmd}`;
      li.append(
        Object.assign(document.createElement('b'), { textContent: p.name }),
        Object.assign(document.createElement('span'), { className: 'state', textContent: on ? '실행 중' : '중지됨' }),
        Object.assign(document.createElement('code'), { textContent: p.cmd }),
      );
      li.classList.toggle('active', p.id === currentId);
      li.classList.toggle('running', on);
      li.onclick = () => select(p.id);
      // 키보드: Tab 으로 와서 Enter / Space 로 선택
      li.tabIndex = 0;
      li.onkeydown = (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          select(p.id);
        }
      };
      return li;
    }),
  );
  $('portsBtn').classList.toggle('active', !$('portView').hidden);
  $('portsBtn').title = $('portView').hidden ? '' : '한 번 더 누르면 명령 화면으로';

  const p = current();
  const isRunning = !!p && running.has(p.id);
  $('logView').classList.toggle('none', !procs.length);
  $('title').textContent = p ? p.name : '왼쪽에서 명령을 추가하세요';
  $('cmd').textContent = p?.cmd ?? '';
  $('cmd').title = p?.cmd ?? '';
  $('cwd').textContent = p?.cwd || '홈 폴더';
  $('cwd').parentElement.hidden = !p;
  $('badge').hidden = !p;
  $('badge').textContent = isRunning ? '실행 중' : '중지됨';
  $('badge').classList.toggle('running', isRunning);
  $('encoding').textContent = p ? (p.encoding || 'utf-8').toUpperCase() : '';
  // 지금 할 수 있는 동작 하나만 강조: 중지 상태 → 시작, 실행 중 → 재시작
  $('start').classList.toggle('primary', !!p && !isRunning);
  $('restart').classList.toggle('primary', isRunning);
  $('start').disabled = !p || isRunning;
  $('stop').disabled = !isRunning;
  $('restart').disabled = !p;
  $('edit').disabled = !p;
  $('remove').disabled = !p || isRunning; // 실행 중에는 삭제 불가
  $('remove').title = isRunning ? '실행 중에는 삭제할 수 없습니다. 먼저 중지하세요' : '';
  $('openLog').disabled = !p;
  $('deleteDay').disabled = !p;
  $('order').textContent = desc ? '최신순 ↓' : '오래된순 ↑';
  updateLive();
}

// 왼쪽에서 명령 선택 → 오늘 로그 화면
async function select(id) {
  currentId = id;
  day = null;
  $('logView').hidden = false;
  $('portView').hidden = true;
  renderList();
  await loadDays();
  loadLog();
}

// ===== 더보기 메뉴 =====
// 바깥을 누르거나 메뉴 안 버튼을 누르면 닫는다
document.addEventListener('click', (e) => {
  for (const m of document.querySelectorAll('details.menu[open]')) {
    if (!m.contains(e.target) || e.target.closest('.menu > div button')) m.open = false;
  }
});

// ===== 로그 화면 버튼 =====
$('start').onclick = () => runner.start(current());
$('stop').onclick = () => runner.stop(currentId);
$('restart').onclick = () => runner.restart(current());
$('openLog').onclick = () => runner.openLog(current(), day);
$('order').onclick = () => {
  desc = !desc;
  localStorage.setItem('order', desc ? 'desc' : 'asc');
  renderList();
  renderLog();
};
$('deleteDay').onclick = async () => {
  const msg =
    day === today
      ? '오늘 로그를 비울까요? (실행 중이면 이후 로그는 계속 쌓입니다)'
      : `${day} 로그 파일을 삭제할까요?`;
  if (!(await runner.confirm(msg))) return;
  await runner.deleteDay(current(), day);
  await loadDays();
  loadLog();
};
$('remove').onclick = async () => {
  const p = current();
  // 로그 파일 경로를 직접 지정한 경우는 사용자가 관리하는 파일이라 지우지 않는다
  const msg = p.logFile
    ? `'${p.name}' 을(를) 삭제할까요? (로그 파일 ${p.logFile} 은 남겨 둡니다)`
    : `'${p.name}' 을(를) 삭제할까요? 로그 파일도 지워집니다.`;
  if (!(await runner.confirm(msg))) return;
  if (!p.logFile) await runner.removeLog(p);
  procs = procs.filter((x) => x.id !== p.id);
  await runner.save(procs);
  select(procs[0]?.id ?? null);
};

// ===== 검색 =====
// 입력이 멈추고 300ms 뒤에 그날 로그 전체에서 검색 (파일을 읽으므로 글자마다 하지 않는다)
let searchTimer;
$('search').oninput = (e) => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    query = e.target.value.trim().toLowerCase();
    updateScope();
    loadLog();
  }, 300);
};
// Ctrl+F (Windows) / Cmd+F (mac) → 지금 화면의 검색창으로
document.addEventListener('keydown', (e) => {
  // Esc → 열린 더보기 메뉴 닫기
  if (e.key === 'Escape') for (const m of document.querySelectorAll('details.menu[open]')) m.open = false;
  if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
    e.preventDefault();
    $($('portView').hidden ? 'search' : 'portSearch').select();
  }
});

// ===== 포트 관리 화면 =====
let portList = [];

async function loadPorts() {
  $('portRows').replaceChildren(row(['조회 중...']));
  try {
    portList = await runner.ports();
  } catch (e) {
    portList = [];
    $('portRows').replaceChildren(row([`조회 실패: ${e.message}`]));
    return;
  }
  renderPorts();
}

// 표의 한 줄 만들기 (값은 textContent 로 넣어서 HTML 로 해석되지 않게)
function row(cells) {
  const tr = document.createElement('tr');
  for (const c of cells) {
    const td = document.createElement('td');
    if (c instanceof Node) td.append(c);
    else td.textContent = c;
    if (cells.length === 1) td.colSpan = 5; // 안내 문구 한 칸짜리 줄은 표 전체 폭으로
    tr.append(td);
  }
  return tr;
}

function renderPorts() {
  const q = $('portSearch').value.trim().toLowerCase();
  const shown = portList.filter((p) => !q || `${p.port} ${p.pid} ${p.name} ${p.addr}`.toLowerCase().includes(q));
  $('portRows').replaceChildren(
    ...shown.map((p) => {
      const kill = document.createElement('button');
      kill.textContent = '종료';
      kill.className = 'danger';
      kill.onclick = async () => {
        if (!(await runner.confirm(`${p.port} 포트의 ${p.name} (PID ${p.pid}) 를 강제 종료할까요?`))) return;
        const err = await runner.killPid(p.pid);
        if (err) await runner.alert(`종료 실패: ${err}`);
        loadPorts();
      };
      return row([p.port, p.addr, p.pid, p.name, kill]);
    }),
  );
  if (!shown.length) $('portRows').replaceChildren(row([q ? '일치하는 포트가 없습니다' : '열린 포트가 없습니다']));
}

// 포트 화면에서 한 번 더 누르면 보던 명령 화면으로 돌아간다 (명령이 없어도 안내 화면으로)
$('portsBtn').onclick = () => {
  if (!$('portView').hidden) return select(procs.some((p) => p.id === lastId) ? lastId : (procs[0]?.id ?? null));
  lastId = currentId;
  currentId = null;
  $('logView').hidden = true;
  $('portView').hidden = false;
  renderList();
  loadPorts();
};
$('portRefresh').onclick = loadPorts;
$('portSearch').oninput = renderPorts;

// ===== 추가 / 수정 창 =====
// form.name 은 폼 자체의 name 속성이라 입력칸은 form.elements 로 꺼낸다
const form = $('form').querySelector('form').elements;
function openForm(p) {
  editingId = p ? p.id : null;
  $('formTitle').textContent = p ? '명령 수정' : '명령 추가';
  $('formNote').hidden = !p || !running.has(p.id);
  form.name.value = p?.name ?? '';
  form.cmd.value = p?.cmd ?? '';
  form.cwd.value = p?.cwd ?? '';
  form.logFile.value = p?.logFile ?? '';
  form.logMaxMB.value = p?.logMaxMB ?? '';
  form.logKeepDays.value = p?.logKeepDays ?? '';
  form.encoding.value = p?.encoding ?? 'utf-8';
  $('form').showModal();
}
$('add').onclick = $('addEmpty').onclick = () => openForm(null);
$('edit').onclick = () => openForm(current()); // 수정 내용은 다음 시작부터 적용
$('pickDir').onclick = async () => {
  const dir = await runner.pickDir();
  if (dir) form.cwd.value = dir;
};
// 로그 파일 찾기: 입력된 값 → 작업 폴더/이름.log 순으로 기본 위치를 잡아 준다
$('pickLog').onclick = async () => {
  const name = `${form.name.value.trim() || 'app'}.log`;
  const def = form.logFile.value.trim() || (form.cwd.value.trim() ? `${form.cwd.value.trim()}/${name}` : name);
  const file = await runner.pickLogFile(def);
  if (file) form.logFile.value = file;
};
// dialog 가 닫히면 어떤 버튼으로 닫혔는지(returnValue) 보고 저장
$('form').addEventListener('close', async () => {
  if ($('form').returnValue !== 'save') return;
  const data = {
    name: form.name.value.trim(),
    cmd: form.cmd.value.trim(),
    cwd: form.cwd.value.trim(),
    logFile: form.logFile.value.trim(),
    encoding: form.encoding.value,
    logMaxMB: form.logMaxMB.value, // 비우면 기본값 (logs.go: 50MB, 7일)
    logKeepDays: form.logKeepDays.value,
  };

  let p;
  if (editingId) {
    p = procs.find((x) => x.id === editingId);
    Object.assign(p, data);
    // 로그 파일 경로를 바꿨으면 새 파일 내용으로 화면이 다시 채워진다 (select)
    // (실행 중이면 지금 프로세스는 이전 파일에 계속 쓰므로, 재시작 후에 반영)
  } else {
    p = { id: Date.now().toString(36), ...data }; // id 는 기본 로그 파일 이름으로도 쓰인다
    procs.push(p);
  }
  await runner.save(procs);
  select(p.id);
});

// ===== 시작 =====
async function init() {
  procs = await runner.list();
  running = new Set(await runner.running());
  runner.onLog(onLog);
  runner.onStatus(({ id, running: on }) => {
    on ? running.add(id) : running.delete(id);
    renderList();
  });
  select(procs[0]?.id ?? null);
}
init();
// mac(WKWebView)은 창이 뜰 때 포커스를 임의의 버튼에 둬서 외곽선이 보인다 → 처음 포커스는 버린다
window.addEventListener('focus', () => document.activeElement?.closest('summary, button')?.blur(), { once: true });
setTimeout(() => document.activeElement?.closest('summary, button')?.blur(), 500);
