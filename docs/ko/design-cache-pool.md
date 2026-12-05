# 캐시 풀 (SSD)

> 화면 이름은 **SSD 풀** 이다 (2026-12-05). Synology·QNAP 의 "SSD 캐시"(블록 캐시)와 헷갈리지 않게 바꿨다. 설정 키와 경로(`cache`, `/mnt/cache`)는 그대로.

- 상태: **구상** (2026-11-28) — 구현 전. Docker·VM 의 선행 작업
- 관련: [design-docker.md](design-docker.md), [design-vms.md](design-vms.md), [design-snapraid-backend.md](design-snapraid-backend.md), [design-shares.md](design-shares.md)

## 1. 왜 필요한가

SnapRAID 어레이는 **잘 바뀌지 않는 큰 파일**(사진·영상·백업)에 맞춰져 있다. 계속 바뀌는 데이터를 어레이에 두면 두 가지가 나빠진다.

1. **복구가 망가진다.** 스냅샷 패리티는 마지막 동기화 시점 기준이라, 그 뒤 바뀐 파일은 같은 패리티 블록을 쓰는 **다른 디스크 파일의 복구까지** 망친다 — VM 에서 실제로 300 MB 파일 하나를 잃었다 (`system/jobs.json` 이 원인, design-snapraid-backend.md §7.2).
2. **느리고 디스크가 잠들지 못한다.** mergerfs(FUSE)를 거치고, 앱이 계속 읽고 써서 HDD 가 쉬지 못한다.

그래서 앱 데이터(Docker), VM 디스크, 시스템 데이터는 **패리티 밖의 빠른 저장소** 에 둔다. 그것이 캐시 풀이다.

## 2. 목표와 범위

- SSD(SATA/NVMe) 1개 또는 2개(미러)로 캐시 풀을 만든다.
- 기본 용도: **앱·VM·시스템 데이터 저장소**. 어레이 쓰기 캐시(Mover)는 선택 사항이며 뒤 단계.
- **SSD 수명을 설계 기준으로 삼는다** (§6).
- 가볍게: 캐시가 없어도 freeRaid 는 그대로 동작한다 (Docker·VM 은 데이터 디스크 하나에 직접 두는 덜 좋은 방법으로).

하지 않는 것 (1차): ZFS 풀 (Debian 에서 별도 커널 모듈·라이선스 문제, 이미지 크기), SSD 3개 이상, HDD 캐시, 블록 단위 캐시(dm-cache/bcache — §6 참고).

## 3. 구성

| SSD 수 | 파일시스템 | 보호 | 비고 |
|---|---|---|---|
| 1개 | **XFS** (기본) 또는 ext4 | 없음 → 앱·VM **정기 백업** 이 보호 수단 | 쓰기 증폭이 가장 적다 |
| 2개 | **btrfs RAID1** (데이터·메타데이터 모두 미러) | SSD 하나 고장까지 | `noatime,compress=zstd:1` (압축으로 쓰기량 감소), 월 1회 `btrfs scrub` |

- 마운트: `/mnt/cache` (systemd 마운트 유닛, by-id, 어레이 디스크와 같은 방식). 여러 풀은 나중에 `/mnt/<이름>`
- 크기가 다른 SSD 2개의 btrfs RAID1 은 작은 쪽 용량만 쓴다 → 계획 화면에 표시
- 파일 소유자: `nobody:users` (공유·Docker 와 같음)

## 4. 무엇을 두나 — 공유의 저장 방식

공유마다 데이터가 어디 있는지 정한다.

| 방식 | 데이터 위치 | 접근 경로 | 패리티 | 기본 대상 |
|---|---|---|---|---|
| **어레이** (기본) | 데이터 디스크들 | `/mnt/user/<공유>` (mergerfs) | 보호 | 사진·영상·문서 |
| **캐시 전용** | 캐시 풀만 | `/mnt/cache/<공유>` **직접** (FUSE 우회) | 없음 (백업으로 보호) | `appdata`, `domains`, `isos`, `system` |
| **캐시 → 어레이** (2단계, 선택) | 새 파일은 캐시, 밤에 어레이로 이동(Mover) | `/mnt/user/<공유>` | 이동 후 보호 | 큰 파일을 자주 올리는 공유 |

- 캐시를 처음 만들 때 `appdata`, `domains`, `isos`, `system` **폴더**를 캐시에 만든다 (Unraid 와 같은 이름 — 넘어오는 사람에게 익숙). SMB 공유로 자동 공개하지는 않는다 — 앱·VM 데이터가 네트워크에 기본으로 열리지 않게. 필요하면 같은 이름의 캐시 공유를 만들면 그 폴더가 공유된다.
- 캐시 전용 공유도 SMB 로 열 수 있다. smb.conf 의 경로가 `/mnt/cache/<공유>` 를 직접 가리킨다 (Unraid 의 exclusive share 와 같은 효과). 캐시가 마운트되지 않았으면 그 공유만 smb.conf 에서 빠진다 (빈 마운트 지점 = RAM 에 쓰는 일 방지). 저장 방식은 만든 뒤 바꿀 수 없다 (파일이 남겨지므로).
- freeRaid 자신의 `system/` (작업 기록 등)도 캐시가 있으면 캐시로 옮긴다. 이미 SnapRAID 에서 제외돼 있지만 HDD 를 깨우지 않게.
- **어레이로의 이동 (캐시 → 어레이):** mergerfs 는 쓰기 정책이 마운트 전체에 하나라 공유별 캐시 우선을 바로 할 수 없다. 공유별 mergerfs 마운트를 따로 두는 방식 등을 2단계에서 설계한다. 켤 때 "SSD 쓰기가 크게 늘어납니다" 안내 (§6).

## 5. 고장과 백업

- **SSD 1개 구성:** 캐시가 고장 나면 앱·VM 데이터를 잃는다. 그래서 캐시 전용 공유는 **정기 백업이 기본으로 켜진다** — appdata(Docker, design-docker.md), VM 디스크·정의·TPM/UEFI 상태(design-vms.md)를 앱·VM 을 잠깐 멈추거나 게스트 에이전트로 얼린 뒤 어레이의 `backups` 공유로 복사 (어레이에 들어가면 패리티 보호). 기본 주 1회, 보관 4개
- **캐시가 없거나 마운트 실패:** 어레이는 정상으로 시작. Docker·VM 은 시작하지 않고 대시보드에 문제 표시 (빈 마운트 지점에 앱이 데이터를 쓰는 일 방지 — SMB 와 같은 원칙)
- **btrfs RAID1 에서 SSD 하나 고장:** 성능 저하 상태로 계속 동작(`degraded` 마운트는 사용자 확인 후), 교체 마법사(`btrfs replace`)

## 6. SSD 수명

### 왜 시놀로지 SSD 캐시는 빨리 닳나
시놀로지 SSD 캐시는 **블록 캐시** 다. 읽기·쓰기 캐시면 볼륨의 모든 쓰기가 SSD 를 먼저 거치고, 읽기 캐시도 자주 읽는 블록을 SSD 에 **쓴다** — 읽기만 해도 닳는다. 여기에 캐시 메타데이터 갱신과 btrfs CoW·RAID1 이 겹친다.

freeRaid 캐시 풀은 **파일시스템 풀** 이라 **정한 데이터만** SSD 에 쓴다. 읽기로 인한 쓰기도, 어레이 쓰기가 SSD 를 거치는 일도 없다 (Mover 를 켜기 전에는). 그래도 Docker DB·로그, VM 디스크는 그 자체로 계속 쓰므로 아래 대책을 둔다.

### 쓰기 줄이기
| 대책 | 내용 |
|---|---|
| 용도 제한 | 기본은 캐시 전용 공유(앱·VM·시스템)만. Mover 는 공유별 선택, 기본 꺼짐 |
| 파일시스템 | SSD 1개는 XFS. btrfs 는 `noatime`, `compress=zstd:1`. VM 디스크 폴더는 CoW 끄기 선택(`chattr +C`, 대신 체크섬 보호 없음 — 화면에 설명) |
| Docker | 루프 이미지(docker.img) + btrfs 조합 금지 (쓰기 폭증으로 알려진 구성). data-root 디렉터리 방식, 로그 10 MB × 3 제한 |
| VM | raw 이미지 기본 (qcow2 보다 메타데이터 쓰기 적음), `cache=none` |
| OS | 시스템 로그는 이미 RAM, 스왑 없음, 마운트는 `noatime` |

### 오래 쓰기
- 매주 `fstrim` (systemd 타이머), VM 안의 TRIM 전달(discard=unmap) — 마모 평준화에 도움
- 선택: SSD 공간의 10% 를 비워 두는 오버프로비저닝 (풀 생성 때)

### 지켜보기 (핵심)
- 디스크 화면에 **SSD 수명**: NVMe `Percentage Used`·`Data Units Written`, SATA `Wear_Leveling_Count`/`Media_Wearout_Indicator`/`Total_LBAs_Written` (제조사별 차이는 smartctl 이 정리해 주는 값 우선)
- **하루 평균 쓰기량** 과 **"지금 속도면 약 N년"** 예측 (제조사 TBW 를 모르면 수명 % 추세로)
- **누가 쓰나:** 컨테이너별(cgroup `io.stat`), VM 별(libvirt 블록 통계) 쓰기량 순위 — 범인을 알아야 대처할 수 있다
- 경고: 수명 80% (Warning), 90% (Error, "교체 준비"). 알림 기능이 생기면 메일·텔레그램으로
- 이 값들은 하루 한 번 읽는다 (SMART 조회도 캐시 — "가볍고 빠르게")

### 고를 때 안내
- VM·DB 용으로는 **DRAM 이 있고 TBW 정격이 높은** SSD, QLC 는 피하라고 안내
- 미러(2개)는 수명이 아니라 **고장 대비**. 두 SSD 를 같은 날 산 같은 모델이면 비슷한 때 닳으므로, 수명 경고는 미러에서도 그대로

## 7. 화면과 흐름

- **디스크 화면 → 캐시 풀 만들기:** 미할당 SSD 고르기 (HDD 는 경고) → 구성(1개 XFS / 2개 btrfs RAID1) 미리보기 → 지움 확인(체크박스) → 포맷·마운트·설정 저장 → 기본 공유 4개 만들기. 기존의 계획 → 미리보기 → 실행 흐름 그대로
- 캐시 상태 카드: 용량, 사용량, SSD 별 수명·온도, 하루 쓰기량, 상위 쓰기 앱/VM, 마지막 백업
- 공유 화면: 공유마다 저장 방식 표시 (어레이 / 캐시 전용 / 캐시 → 어레이)

## 8. 설정

```yaml
storage:
  snapraid:
    parity: [...]            # 기존 어레이
    data: [...]
    cache:                   # 구현됨 (1~3단계)
      devices: [nvme-Samsung_SSD_980_PRO_1TB_S5GX...]   # by-id, 1~2개
      filesystem: xfs        # 1개: xfs(기본) | ext4 | btrfs, 2개: btrfs-raid1
      # backup: { schedule: "0 4 * * 1", keep: 4 }      # 4단계 (Docker·VM 과 함께)
shares:
  - { name: appdata, storage: cache, access: private, users: [alice] }
  - { name: photos, storage: array, access: private, users: [alice] }
```

- `shares[].storage`: `array`(기본) | `cache` | `cache-array`(2단계)
- 캐시가 설정에 없으면 `storage: cache` 공유는 거부 (검증). 설정 파일에서 직접 고쳐 생긴 경우엔 공유만 꺼지고 어레이는 시작한다
- 캐시를 해제하려면 캐시 공유를 먼저 지워야 한다 (해제는 SSD 의 파일을 지우지 않음)
- 캐시 마운트 옵션: `noatime`, btrfs 는 `compress=zstd:1` (쓰기량 감소). `discard` 대신 주간 `fstrim.timer` (btrfs 는 커널 기본값인 `discard=async` 도 켜져 있음 — 묶어서 처리하므로 그대로 둠)

## 9. 구현 순서

1~3 은 구현됨 (VM 시험 기준).

1. 캐시 풀 만들기·가져오기 (1개 XFS, 2개 btrfs RAID1), 마운트 유닛, 설정, 상태 API — 어레이 백엔드의 포맷·계획 코드 재사용
2. 공유의 `storage: cache` (경로 `/mnt/cache/<공유>`, SMB 직접 경로), 기본 공유 4개
3. SSD 수명 표시·하루 쓰기량·경고, 주간 fstrim
4. 백업 스케줄 (Docker·VM 이 생기면 앱·VM 별로 확장)
5. Docker, VM (각 설계 문서)
6. (2단계) 캐시 → 어레이 Mover, btrfs 미러 교체 마법사

## 10. 열린 질문

- 캐시 → 어레이를 mergerfs 로 공유별 정책 없이 어떻게 할지 (공유별 마운트 vs freeRaid 가 직접 옮기기)
- ZFS 풀 지원 여부 (Unraid 7 은 지원) — 수요와 이미지 크기를 보고
- 캐시가 1개일 때 백업 대상이 어레이 공간을 얼마나 쓰는지 화면에 미리 보여주기
