// 화면에서 쓸 Go 기능을 window.runner 로 노출한다 (main.go 의 App 메서드)
import { Call, Events } from '/wails/runtime.js';

const go = (method) => (...args) => Call.ByName(`main.App.${method}`, ...args);

window.runner = {
  // 등록 목록 읽기 / 저장, 실행 중인 id 목록
  list: go('List'),
  save: go('Save'),
  running: go('Running'),
  // 프로세스 제어
  start: go('Start'),
  stop: go('Stop'),
  restart: go('Restart'),
  // 일자별 로그 (명령마다 경로가 다를 수 있어서 명령 정보 p 를 넘긴다, day = '2026-12-08')
  days: go('Days'), // 로그가 있는 날짜 목록 (최신순)
  readLog: go('ReadLog'), // (p, day) → { text: 끝부분 2MB, cut }
  search: go('Search'), // (p, day, query) → { lines, total }
  deleteDay: go('DeleteDay'),
  removeLog: go('RemoveLog'), // 명령 삭제 시 로그 + 백업 모두
  openLog: go('OpenLog'), // (p, day) OS 기본 프로그램으로 열기
  // 포트
  ports: go('Ports'),
  killPid: go('KillPid'),
  // 폴더 / 파일 선택 창, 확인 / 알림 창
  pickDir: go('PickDir'),
  pickLogFile: go('PickLogFile'),
  confirm: go('Confirm'),
  alert: go('Alert'),
  // Go → 화면 이벤트: 새 로그, 실행 상태 변경
  onLog: (cb) => Events.On('log:data', (e) => cb(e.data)),
  onStatus: (cb) => Events.On('proc:status', (e) => cb(e.data)),
};
