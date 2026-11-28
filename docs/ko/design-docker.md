# Docker 앱 (Docker + Compose)

- 상태: **구상** (2026-11-28) — 구현 전. 숫자·패키지 이름은 구현 때 실제로 확인
- 관련: [design-cache-pool.md](design-cache-pool.md) (저장 위치, SSD 수명, 백업), [design-snapraid-backend.md](design-snapraid-backend.md) (패리티와 자주 바뀌는 파일), [design-shares.md](design-shares.md) (nobody:users 소유권), [design-os-image.md](design-os-image.md) (RAM OS, 가볍고 빠르게)

## 1. 목표

- **단일 컨테이너**(웹 화면에서 이미지·포트·폴더만 고르는 방식)와 **Compose 스택**(사용자가 `compose.yaml` 을 그대로 붙여넣는 방식)을 모두 지원한다.
- 처음 쓰는 사람은 앱 카탈로그에서 고르기만 하고, 익숙한 사람은 기존 compose 파일을 그대로 가져온다.
- **가볍고 빠르게:** 앱이 하나도 없으면 Docker 엔진도 돌지 않는다.

## 2. 핵심 결정

| 항목 | 결정 | 이유 |
|---|---|---|
| 내부 모델 | **모든 앱 = Compose 프로젝트 하나.** 단일 컨테이너 화면도 서비스 1개짜리 compose 파일을 만든다 | 관리 방식이 하나로 통일된다. 시작·정지·업데이트·로그가 모두 `docker compose -p <앱>` 하나로 처리되고, 단일 컨테이너 앱을 나중에 compose 로 열어 고칠 수 있다 |
| 엔진 | Debian 패키지 `docker.io` + Compose v2 (`docker compose`). 패키지 이름·버전은 구현 때 확인 | 보안 업데이트가 OS 이미지 업데이트(§design-os-image 6)와 같은 흐름. 외부 저장소 키 관리 불필요 |
| 엔진 기동 | dockerd·containerd 는 **앱이 있을 때만** freeraidd 가 켠다. 어레이 시작 뒤 → 앱 시작, 앱 정지 → 어레이 정지 (기존 AfterStart/BeforeStop 훅) | RAM·CPU 절약. 데이터 경로가 어레이에 있어 순서가 중요 |
| 상태 조회 | `/var/run/docker.sock` 에 **Docker Engine API 를 HTTP 로 직접** (Go 표준 라이브러리) | Docker SDK 의존성(수십 MB 모듈) 없이 목록·상태·CPU/메모리·로그. Compose 동작(up/down/pull)만 CLI 사용 |
| compose 파일 위치 | `/boot/config/apps/<앱>/compose.yaml` (+ `.env`) | 작은 텍스트라 USB 에 둬도 쓰기가 드물다. 설정 백업에 앱 정의가 같이 들어가고, 어레이를 바꿔도 앱 목록이 남는다 |
| Docker 데이터 (이미지·레이어) | **캐시 풀(SSD)** 이 있으면 거기, 없으면 고른 데이터 디스크 하나에 **직접** (`/mnt/diskN/system/docker`) — mergerfs 풀 경로는 쓰지 않음 | overlay2 는 FUSE(mergerfs) 위에서 동작하지 않거나 매우 느리다 |
| 앱 설정 데이터 (`appdata`) | 기본 `/mnt/cache/appdata/<앱>` (캐시 풀). 캐시가 없으면 데이터 디스크 하나에 직접 | 아래 §3 |
| 패리티 | Docker 데이터·appdata 는 **SnapRAID 에서 제외**, 대신 **appdata 정기 백업**(앱을 잠깐 멈추고 어레이로 복사, 기본 매주) | 계속 바뀌는 데이터가 패리티에 섞이면 다른 디스크 파일의 복구까지 망친다 (VM 에서 확인한 실제 사례). 백업본은 패리티로 보호됨 |
| 파일 소유자 | 템플릿 기본 `PUID=65534`, `PGID=100` (nobody:users) | 공유 폴더(SMB)와 소유자가 같아 앱이 만든 파일을 공유에서 바로 고칠 수 있다 |
| 로그 | daemon.json: `log-driver json-file`, `max-size 10m`, `max-file 3` | 로그가 디스크를 채우지 않게 |
| 재시작 | daemon.json: `live-restore: true` | freeraidd 재시작·dockerd 업데이트 때 컨테이너가 끊기지 않게 |
| 네트워크 | 기본 bridge + 포트 매핑. 고급: host, macvlan(컨테이너가 LAN IP 를 직접 받음) | 처음엔 단순하게. 포트 충돌 검사: 80/443(관리 화면), 445(SMB), 22(SSH), 이미 쓰는 앱 포트 |
| 업데이트 | 하루 한 번 레지스트리에서 이미지 digest 만 비교 → "업데이트 있음" 표시. 적용은 사용자가 (앱별 자동 업데이트 선택 가능) | 자동 업데이트가 앱을 깨뜨리는 사고 방지. 적용 = pull → 재생성, 실패하면 이전 이미지로 되돌리기 |
| 카탈로그 | 커뮤니티 저장소의 compose 템플릿 (변수: 포트, 폴더, PUID/PGID, 시간대). 나중에 Unraid 템플릿(XML) 가져오기 | 템플릿도 compose 라 내부 모델과 같다 |

## 3. 저장 위치와 디스크 대기 모드

```
/mnt/cache/                 캐시 풀 (SSD, 패리티 없음) — 없으면 /mnt/diskN 하나에 직접
  system/docker/            Docker 이미지·레이어 (data-root)
  appdata/<앱>/             앱 설정·DB (Plex 메타데이터, Immich DB …)
/mnt/user/<공유>/           미디어·사진 등 큰 파일 → 패리티 보호, 앱에는 필요한 폴더만 연결
/mnt/user/backups/appdata/  appdata 정기 백업 (패리티 보호)
/boot/config/apps/<앱>/     compose.yaml, .env
```

- appdata 를 HDD 에 두면 앱이 계속 읽고 써서 디스크가 잠들지 못한다 → **SSD 캐시 풀을 강하게 권장**. 캐시 풀(ROADMAP 3단계)이 Docker 의 선행 작업
- 앱에 연결할 수 있는 폴더는 `/mnt/user/<공유>`, `/mnt/cache/appdata/<앱>` 로 제한 (`/`, `/boot`, `/etc` 연결은 경고 후 고급 모드에서만)

## 4. 화면

- **앱 목록:** 상태, CPU·메모리, 포트·웹 화면 링크, 업데이트 표시, 시작/정지/재시작, 로그
- **앱 추가:** ① 카탈로그 ② 간단 폼(이미지, 포트, 폴더, 환경 변수 → compose 로 저장) ③ compose 붙여넣기(문법 검사 + 위험 항목 경고: `privileged`, 호스트 경로, `network_mode: host`)
- **앱 편집:** 폼으로 만든 앱도 compose 편집기로 열 수 있음 (반대는 서비스 1개일 때만)
- 계획 → 미리보기 → 실행: 삭제(appdata 도 지울지 선택, 기본 남김), 업데이트, 데이터 위치 변경

## 5. API (초안)

| 요청 | 설명 |
|---|---|
| `GET /api/v1/apps` | 앱(프로젝트) 목록 + 컨테이너 상태 (지금은 mock) |
| `POST /api/v1/apps` `{name, compose, env}` | 앱 만들기 (검사 후 USB 저장 → up) |
| `PUT /api/v1/apps/{name}` | compose 바꾸기 → 재생성 |
| `POST /api/v1/apps/{name}/start` · `stop` · `restart` | |
| `POST /api/v1/apps/{name}/update` | pull → 재생성 (Job) |
| `GET /api/v1/apps/{name}/logs?tail=200` | |
| `DELETE /api/v1/apps/{name}` | 계획을 거쳐 실행 |

## 6. 구현 순서

1. 캐시 풀(SSD 1개 또는 btrfs RAID1 2개) — 선행
2. 엔진: 패키지, daemon.json, data-root 위치, 앱이 있을 때만 켜기, 어레이 시작/정지 순서
3. Engine API 로 목록·상태·로그 (mock 대체)
4. compose 앱 만들기·편집·삭제·업데이트, 포트 충돌 검사
5. 간단 폼 → compose 생성
6. appdata 백업 스케줄, SnapRAID 제외 경로 자동 추가
7. 카탈로그

## 7. 확인할 것 (구현 때)

- Debian 13 의 compose v2 패키지 이름·버전, `docker compose` 플러그인 경로
- RAM OS 에서 `/var/lib/docker` 대신 data-root 를 디스크로 돌렸을 때 부팅 순서 (어레이 마운트 전 dockerd 기동 금지)
- 이미지 크기 증가분 (docker.io + containerd + compose) — 목표 내인지 측정
