# Home Router 디자인 시스템

Home Router는 집 안의 네트워크 상태를 확인하고 공유기 설정을 바꾸는 관리 화면이다. 숫자와 상태를 빠르게 비교할 수 있도록 배경은 밝은 회색, 패널은 흰색으로 유지한다. 보라색은 주요 동작, 선택 위치와 키보드 포커스를 표시한다.

UI 문구와 접근성 레이블은 영어로 작성한다. 날짜와 시간은 `en-GB`와 브라우저의 현지 시간대를 사용한다. 장치 이름, 사용자 메모, 원본 로그는 임의로 번역하지 않는다.

## 어디에서 바꾸나

| 변경할 내용 | 기준 파일 |
| --- | --- |
| 색상, 글꼴, 크기, 여백, 모서리, 전환 | [tokens.ts](../web/src/design-system/tokens.ts) |
| Ant Design 5 테마와 컴포넌트 설정 | [theme.ts](../web/src/design-system/theme.ts) |
| 페이지, 제목, 패널, 경로 탭 | [patterns.css](../web/src/design-system/patterns.css) |
| 관리 화면 제목과 갱신 정보, 작업 버튼 | [PageHeader.tsx](../web/src/design-system/PageHeader.tsx) |
| CSS 변수 생성과 Tailwind 유틸리티 | [tailwind.config.ts](../web/tailwind.config.ts) |
| 글꼴 로딩, 본문, 포커스, 동작 줄이기 | [index.css](../web/src/index.css) |

[main.tsx](../web/src/main.tsx)의 `ConfigProvider`가 로그인과 관리 화면 전체에 `routerTheme`을 적용한다. 알림은 같은 테마를 받도록 컴포넌트 안에서 `const { message } = App.useApp()`으로 가져온다. 여기서 `App`은 `antd`에서 가져온다.

## 토큰 사용법

`tokens.ts`의 색상 이름은 그대로 CSS 변수와 Tailwind 색상 이름에 붙는다. 예를 들어 주요 색은 CSS에서 `var(--router-accent)`, Tailwind에서 `text-router-accent`, 실제 색상 문자열을 요구하는 코드에서 `colors.accent`로 사용한다. CSS 변수는 빌드할 때 `:root`에 생성되므로 Drawer와 Modal에서도 쓸 수 있다.

| 역할 | 토큰 | 사용 예 |
| --- | --- | --- |
| 주요 동작 | `accent` (#6741B5), `accent-hover`, `accent-active` | 기본 버튼, 링크, 활성 탭 |
| 본문과 보조 정보 | `ink`, `secondary`, `muted` | 본문, 표 머리글, 갱신 시각 |
| 배경과 경계 | `page`, `surface`, `line`, `border`, `selected` | 페이지, 패널, 구분선, 입력 테두리, 선택 행 |
| 상태 | `success`, `warning`, `danger`, `info` | 상태 텍스트와 같은 이름의 `-bg` 배경 |
| 데이터 | `series`, `series-alt`, `series-warm`, `series-muted`, `track` | 보라색 주요 계열, 비교 계열, 막대 바탕 |
| 어두운 로그 | `console`, `console-text`, `console-muted`, `console-*` | 설정 원문, 로그와 우선순위 |
| 보안 | `severity-*`, `map-*` | 심각도, 지도 레이어, 수신·송신 범례 |

- 상태는 텍스트로도 전달한다. Ant Design `Tag`는 `success`, `warning`, `error`, `processing`을 사용한다. 정보성 태그는 Ant Design의 `processing`이 `info` 색상에 연결된다. 복구·정상은 초록색, 주의는 주황색, 오류는 빨간색이다.
- 트래픽 지도의 수신·송신은 각각 하늘색과 주황색으로 구분한다. 범례와 지도, 활동 기록은 같은 토큰을 사용한다. 새 색이 필요하면 `tokens.ts`에서 용도에 맞게 추가한다.
- 본문은 Geist와 시스템 한글 글꼴을 사용한다. 숫자는 고정 폭 숫자, IP·시각·설정 원문에는 필요에 따라 `var(--router-mono)`를 쓴다.
- 페이지 제목은 28px, 좁은 화면에서는 22px이다. 패널 제목은 16px, 본문은 14px, 보조 정보는 13px, 짧은 설명은 12px이다. 본문 굵기는 400, 강조는 500, 제목은 600을 기본으로 한다.
- 여백은 4px 단위다. `--router-space-1/2/3/4/5/6/8`은 각각 4/8/12/16/20/24/32px이다. 페이지의 섹션 간격은 20px, 패널 안쪽은 기본 24px, 좁은 화면은 16px이다. 컨트롤 반경은 8px, 패널 반경은 16px이다.

## 화면 조립

폼, 버튼, 표, 대화상자는 Ant Design을 사용한다. 아이콘은 `@ant-design/icons`에서 고른다. 표준 카드에는 `Card`를 쓰고, 차트나 통계처럼 자체 구조가 필요한 경우에는 의미에 맞는 HTML 요소에 공통 클래스를 붙인다.

```tsx
<div className="router-page">
  <PageHeader title="Network">
    <Button onClick={refresh}>Refresh</Button>
  </PageHeader>
  <section className="router-panel">
    <h2 className="router-heading">WAN</h2>
    <p className="text-router-muted">{lastUpdated}</p>
  </section>
</div>
```

- 로그인은 가운데 배치한 Ant Design `Card`를 사용한다. 관리 화면은 `router-page` 안에 `PageHeader`를 한 번 두고 제목 옆에 그 페이지 전체에 적용되는 작업만 배치한다. 탭에 속한 필터와 작업은 해당 탭 안에 둔다.
- `router-page`는 최대 1520px의 단일 열을 만든다. 바깥 여백은 [AppLayout](../web/src/components/layout/AppLayout.tsx)이 담당한다. 여러 패널을 쌓을 때는 `router-stack`을 쓴다. 표와 도구 모음은 같은 `router-panel` 안에 두고, 이미 `Card`를 쓰는 곳에는 패널을 중첩하지 않는다.
- 같은 화면의 보기 전환은 Ant Design `Tabs`를 쓴다. 주소가 바뀌는 탭은 [RouteTabs](../web/src/design-system/RouteTabs.tsx) 안에 React Router `NavLink`를 둔다. 현재 경로는 `aria-current="page"`로 표시되며 좁은 화면에서도 선택한 탭이 보이도록 가로 위치를 맞춘다.
- [대시보드](../web/src/pages/DashboardPage.tsx)에서 통계와 차트 조합을, [Network·System](../web/src/pages/health/Common.tsx)에서 갱신 상태와 패널 조합을, [포트 포워딩](../web/src/pages/PortForwardPage.tsx)에서 표와 대화상자 조합을 확인할 수 있다.

## 변경 후 확인

1. `web/`에서 `npm run build`로 타입 검사와 프로덕션 빌드를 확인한다.
2. 데스크톱과 모바일에서 제목, 긴 IP·도메인, 탭, 표를 확인한다. 넓은 표는 표 영역 안에서만 가로로 스크롤한다.
3. 키보드로 이동하며 포커스와 선택 상태를 구분할 수 있는지 확인한다. 데이터가 비었거나 로딩 중인 경우, 오류와 오래된 측정값도 확인한다.
4. 공통 토큰을 바꾸면 로그인과 관리 화면, 새로 열린 대화상자에도 적용되는지 확인한다.
