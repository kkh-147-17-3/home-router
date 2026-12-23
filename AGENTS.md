# Home Router 작업 지침

## 웹 UI

- UI를 추가하거나 수정하기 전에 [디자인 시스템](docs/design-system.md)을 읽고 해당 화면에서 쓰는 공통 패턴을 확인한다.
- 사용자에게 표시하는 UI 문구, 접근성 레이블, 상태 메시지와 날짜·시간은 영어로 작성한다. 사용자 입력과 저장된 원본 기록은 보존한다.
- Ant Design 5와 보라색 기본 테마를 유지한다. `web/src/design-system/`의 `tokens.ts`, `theme.ts`, `patterns.css`, `PageHeader.tsx`를 먼저 재사용한다.
- 관리 화면은 `router-page`와 `PageHeader`로 시작한다. 상태와 데이터 시각화에는 용도별 토큰을 사용하고 알림은 `App.useApp()`에서 가져온다.
- 새 공통 규칙이 필요하면 디자인 시스템 코드와 문서를 함께 갱신한다. 페이지마다 전역 테마나 같은 용도의 색상·간격을 따로 정의하지 않는다.
- 변경 후 `web/`에서 `npm run build`를 실행하고, 영향을 받는 화면의 데스크톱·모바일 배치와 키보드 포커스를 확인한다.
