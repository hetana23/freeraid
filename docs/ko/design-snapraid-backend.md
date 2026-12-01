# 설계: SnapRAID + mergerfs 스토리지 백엔드

- 상태: **승인됨** (2026-11-20, §결정 사항의 제안안 채택)
- 대상 로드맵: Phase 1 — real storage
- 관련 코드: `internal/storage` (`Backend`, `Disk`, `ArrayStatus`), `internal/storage/discovery`
- 관련 문서: [design-os-image.md](design-os-image.md) — OS 는 USB 로 부팅해 RAM 에서 동작한다 (§3.1)

---

## 1. 목표와 범위

### 목표
1. 크기가 다른 디스크를 섞어 **SnapRAID 패리티(스냅샷 방식)** 로 보호하고, **mergerfs** 로 하나의 폴더(`/mnt/user`)처럼 보이게 한다.
2. 디스크 할당·포맷·교체처럼 **되돌릴 수 없는 작업은 전부 계획 → 미리보기 → 확인 → 실행** 순서를 거친다.
3. 패리티 동기화(sync)·검사(scrub)·복구(fix)는 **백그라운드 작업(Job)** 으로 돌고, 진행률이 UI 하단 상태 바에 나온다.
4. 설정의 원본은 `freeraid.yaml` 하나다. `snapraid.conf` 와 마운트 설정은 **여기서 생성되는 결과물** 이고 손으로 고치지 않는다.

### 하지 않는 것 (이 설계 범위 밖)
- 실시간 패리티 (NonRAID 백엔드에서 다룸)
- 캐시 풀과 mover (별도 설계)
- 공유 폴더(SMB/NFS) 설정 — 이 백엔드는 `/mnt/user` 까지만 책임진다
- 디스크 암호화(LUKS)

---

## 2. 배경: SnapRAID와 mergerfs를 고른 이유와 특성

| 항목 | SnapRAID | 의미 |
|---|---|---|
| 패리티 방식 | 스냅샷 — `sync` 를 실행한 시점의 데이터만 보호 | sync 이후 바뀐 파일은 다음 sync 전까지 보호되지 않음 → UI에 **"마지막 동기화 이후 변경"** 을 반드시 보여야 함 |
| 디스크 형식 | 디스크마다 독립된 일반 파일시스템 | 패리티 수보다 많은 디스크가 죽어도 나머지 디스크의 데이터는 그대로 읽힘 |
| 패리티 수 | 1~6개 | 기본 1개, 데이터 디스크가 많아지면 2개 권장 |
| 패리티 크기 | 패리티 디스크는 **가장 큰 데이터 디스크 이상** 이어야 함 | 할당 단계에서 검증 |
| 메타데이터 | content 파일 (파일 목록·체크섬) | 여러 디스크에 사본을 둬야 함 |
| 주요 명령 | `sync`, `scrub`, `status`, `diff`, `fix`, `check`, `smart`, `up`/`down` | 각각 Job 또는 상태 조회로 매핑 |

mergerfs는 여러 디스크의 폴더를 하나로 합쳐 보여 주는 FUSE 파일시스템이다. 새 파일을 어느 디스크에 쓸지는 **create 정책** 으로 정한다 (`mspmfs`, `epmfs`, `mfs`, `lfs`, `pfrd` 등).

두 프로그램 모두 사용자 공간 도구라 커널 모듈이 필요 없고, 파일 단위로 동작하므로 **기존 데이터가 든 디스크도 포맷 없이 가져올 수 있다**(§7.1 가져오기).

---

## 3. 디스크 배치

```
/dev/disk/by-id/ata-…VK1000AA  ──▶ /mnt/parity1   (ext4, 패리티 파일 1개)
/dev/disk/by-id/ata-…VK2000BB  ──▶ /mnt/disk1     (XFS)
/dev/disk/by-id/ata-…ZDH3000C  ──▶ /mnt/disk2     (XFS)
/dev/disk/by-id/ata-…K8G4000D  ──▶ /mnt/disk3     (XFS)
                                       │
                 mergerfs: /mnt/disk1:/mnt/disk2:/mnt/disk3
                                       ▼
                                   /mnt/user      ← 공유 폴더가 보는 경로
```

| 결정 | 선택 | 이유 |
|---|---|---|
| 디스크 식별 | `/dev/disk/by-id` 이름 (discovery의 `Disk.ID`) | `sdX` 는 부팅마다 바뀔 수 있음 |
| 파티션 | GPT, 디스크 전체를 쓰는 파티션 1개 | 단순함. 다른 OS에서 꺼내 읽기 쉬움 |
| 파티션 라벨 | `FR-PARITY1`, `FR-DISK1` … | 사람이 디스크를 꺼내 봐도 역할을 알 수 있음. 마운트는 라벨이 아니라 by-id 로 함 |
| 데이터 디스크 파일시스템 | **XFS** (기본값, 설정으로 ext4/btrfs 선택 가능) | 큰 파일과 큰 디스크에 강하고 검증된 선택 |
| 패리티 디스크 파일시스템 | **ext4**, 예약 공간 0%, 큰 파일 최적화 | 파일 하나만 담으므로 예약 공간이 낭비 |
| content 파일 | (패리티 수 + 1)개 사본을 서로 다른 디스크에 — 데이터 디스크 먼저(슬롯 순), 모자라면 패리티 디스크. 패리티가 없으면 없음 | SnapRAID 권장 사항. sync 마다 크게 다시 쓰이므로 부팅 USB 에는 절대 두지 않음 |
| 풀 경로 | `/mnt/user` | Unraid 사용자가 익숙한 경로 |

**시스템 디스크(`Disk.System == true`)는 어떤 경우에도 할당할 수 없다.** API·플래너 양쪽에서 거부한다.

### 3.1 RAM 부팅과의 관계

OS 는 USB 에서 RAM 으로 올라가 실행되므로 ([design-os-image.md](design-os-image.md)) 다음이 성립한다.

| 항목 | 결과 |
|---|---|
| OS 전용 디스크 | 없음. 내부 디스크는 전부 할당 가능하고, 시스템 디스크로 걸러지는 것은 `/boot` 에 마운트된 부팅 USB 뿐 (discovery 가 이미 처리) |
| 생성 파일 | `snapraid.conf`, mount 유닛은 RAM 의 `/etc` 에 **매 부팅마다** `freeraid.yaml` 에서 다시 생성 — "설정 원본은 하나" 원칙과 일치 |
| 시스템 데이터 | 작업 기록·영구 로그·설정 백업은 USB 가 아니라 `/mnt/user/system/` 에 저장 (어레이 시작 이후) |
| Docker / VM | `/var/lib/docker`, appdata, VM 디스크가 RAM 이면 재부팅 때 사라지므로 캐시 풀이나 어레이에 둔다. 그래서 **어레이가 시작된 뒤에만** Docker·libvirt 를 시작한다 |
| 어레이 중지 | Docker·VM 이 어레이 경로를 쓰고 있으므로 `stop` 은 이들을 먼저 멈춘다 (§6.2) |

---

## 4. 설정 (`freeraid.yaml`)

```yaml
storage:
  backend: snapraid
  snapraid:
    parity:
      - ata-WDC_WD80EFZZ_VK1000AA          # parity1 (by-id)
    data:
      - { slot: disk1, id: ata-WDC_WD80EFZZ_VK2000BB }
      - { slot: disk2, id: ata-ST4000VN008_ZDH3000C }
      - { slot: disk3, id: ata-HGST_HUS726T6TALE_K8G4000D }
    filesystem: xfs                        # 새로 포맷하는 데이터 디스크
    exclude: ["*.tmp", "/lost+found/", ".Trash-*/"]
    pool:
      mount: /mnt/user
      create_policy: mspmfs                # mspmfs(기본) | epmfs | mfs | lfs | pfrd
      min_free: 4G                         # 이보다 여유가 적은 디스크엔 새 파일을 쓰지 않음 (모든 디스크가 미만이면 풀 쓰기 실패)
    schedule:
      sync: "0 3 * * *"                    # 매일 03:00
      scrub: "0 5 * * 0"                   # 매주 일요일 05:00
      scrub_percent: 8                     # 한 번에 전체의 8% 검사 → 약 3개월에 한 바퀴
      scrub_older_than_days: 10
    safety:
      max_deleted_before_sync: 50          # 이보다 많이 지워졌으면 자동 sync 중단 (§6.3)
```

- 슬롯 이름(`disk1`)과 디스크 ID를 분리해 둔다. 디스크를 교체하면 **슬롯은 그대로, ID만 바뀐다.**
- 이 파일은 백엔드만 고친다. 사용자가 손으로 고친 경우 데몬 시작 시 검증하고, 잘못됐으면 어레이를 시작하지 않고 UI에 이유를 보여 준다.

### 생성되는 파일 (직접 수정 금지)

모두 RAM 의 `/etc` 에 생성되므로 재부팅하면 사라지고, 부팅 때마다 다시 만든다.

| 파일 | 내용 | 생성 시점 |
|---|---|---|
| `/etc/snapraid.conf` | `parity`, `content`, `data`, `exclude` 줄 | 부팅 후 어레이 시작 전, 설정 변경 시 |
| systemd mount 유닛 (`mnt-disk1.mount` …) | by-id → `/mnt/diskN` 마운트 | 어레이 시작 시 |
| systemd mount 유닛 (`mnt-user.mount`) | mergerfs 풀 | 모든 디스크 마운트 후 |

생성기는 **순수 함수** 로 만든다: `Render(cfg) → []File`. 같은 설정이면 항상 같은 결과가 나오므로 골든 파일 테스트로 검증한다.

---

## 5. 상태 모델

기존 `storage.ArrayStatus` 를 그대로 쓰고, 스냅샷 패리티에 필요한 필드를 더한다.

```go
type ArrayStatus struct {
    // … 기존 필드 (State, ParityMode, Protected, Size/Used, Disks, ParityCheck)

    LastSync      *time.Time `json:"lastSync"`      // 마지막으로 성공한 sync
    PendingChange *Changes   `json:"pendingChange"` // 마지막 sync 이후 변경 (snapraid diff)
    LastScrub     *time.Time `json:"lastScrub"`
    ScrubbedPct   float64    `json:"scrubbedPct"`   // 최근 N일 안에 검사된 비율
}

type Changes struct {
    Added, Removed, Updated, Moved int
    CheckedAt time.Time
}
```

| 화면 표시 | 계산 |
|---|---|
| `Protected` | 어레이 시작됨 **그리고** 패리티 디스크 정상 **그리고** 마지막 sync 성공 |
| 헤더 배지 Warning | `PendingChange` 가 있고 마지막 sync가 24시간보다 오래됨, 또는 scrub이 30일 넘게 안 됨 |
| 헤더 배지 Error | 디스크 누락, `status` 가 오류 블록 보고, 마지막 sync 실패 |
| 하단 상태 바 | 실행 중인 Job (`패리티 동기화 42% · 남은 시간 1시간 20분`) |
| 디스크 사용량 | 마운트된 경로의 `statfs` (디스크를 깨우지 않음) |

`snapraid diff` 와 `status` 는 디스크를 읽으므로 **잠든 디스크를 깨운다.** 그래서 폴링하지 않고, (1) sync 직전, (2) 사용자가 새로고침을 눌렀을 때, (3) 하루 한 번만 실행하고 결과를 캐시한다.

---

## 6. 작업 모델

### 6.1 계획 → 미리보기 → 확인 → 실행

> **구현됨 (VM 에서 확인):** `internal/plan`(저장소·만료·1회 실행·삭제 확인 체크), `storage.Planner`, API `POST /storage/plans`, `GET /storage/plans/{id}`, `POST /storage/plans/{id}/apply`, UI 미리보기 대화상자. 첫 작업은 `stop`, `start`, `force-sync`(바로 실행하는 sync API 의 `force` 는 거부). VM 에서 정지·시작, 지문 불일치 거부(미리보기 뒤 디스크 마운트 해제), 삭제 60개 후 강제 동기화, 작업 중 계획 거부를 확인했다.

모든 변경은 두 번의 API 호출로 나뉜다.

```
POST /api/v1/storage/plans          { "op": "create_array", … }
  → 201 { id, expiresAt, steps[], warnings[], destroys[] }

POST /api/v1/storage/plans/{id}/apply   { "acknowledged": true }   ← destroys 가 있을 때 필수
  → 202 { jobId }
```

```go
type Plan struct {
    ID        string
    Op        Op           // create_array, start, stop, add_disk, replace_disk, …
    Steps     []Step       // 사람이 읽는 단계 목록 = UI 미리보기
    Warnings  []string     // "disk2 에 기존 파티션이 있습니다" 등
    Destroys  []DiskRef    // 데이터가 지워지는 디스크 (확인 대상)
    Fingerprint string     // 계획을 만들 당시 디스크 상태의 해시
    ExpiresAt time.Time    // 10분
}

type Step struct {
    Title       string   // "disk2 (ZDH3000C) 를 XFS 로 포맷"
    Destructive bool
    Estimate    time.Duration
}
```

안전 규칙:
1. `Destroys` 가 비어 있지 않으면, 지워지는 디스크를 (슬롯·용량·모델·장치로) 보여 주고 **"데이터가 지워지는 것을 이해했다"** 를 명시적으로 체크해야 실행된다. (처음에는 시리얼 끝 4자리 입력이었으나, 사용자 대부분이 디스크 시리얼을 모른다는 피드백으로 2026-11-21 체크 방식으로 바꿨다.)
2. 실행 직전에 디스크 상태를 다시 읽어 `Fingerprint` 를 비교한다. 그 사이 디스크가 바뀌었으면(빠짐, 꽂힘, 파티션 변경) **실행을 거부하고 새 계획을 요구** 한다.
3. 계획은 10분 뒤 만료된다.
4. 플래너는 디스크를 건드리지 않는다 — 읽기만 한다. 실제 명령은 Apply 이후 Job 안에서만 실행된다.

### 6.2 작업 종류

| Op | 파괴적 | 하는 일 |
|---|---|---|
| `create_array` | ✅ | 디스크 파티션·포맷 → 설정 저장 → 시작 → 첫 sync Job |
| `import_array` | ❌ | 이미 데이터가 있는 디스크를 포맷 없이 등록 (§7.1) |
| `start` / `stop` | ❌ | 마운트 + 풀 → Docker·VM 시작 / Docker·VM 정지 → 풀 해제 → 언마운트 (실행 중인 Job 이 있으면 stop 거부) |
| `add_data_disk` | ✅ (새 디스크만) | 포맷 → 슬롯 추가 → sync |
| `add_parity_disk` | ✅ (새 디스크만) | 포맷 → 패리티 추가 → sync |
| `replace_disk` | ✅ (새 디스크만) | 새 디스크 포맷 → 슬롯에 연결 → `snapraid fix -d slot` → `check` |
| `remove_data_disk` | ❌ | 데이터를 다른 디스크로 옮긴 뒤 슬롯 제거 → sync (Phase 3) |
| `sync` / `scrub` | ❌ | Job 만 실행 (계획 없이 바로 가능) |

### 6.3 Job 실행기

```go
type Job struct {
    ID, Kind   string
    State      JobState  // queued, running, succeeded, failed, cancelled
    Progress   float64   // 0–100
    Speed      uint64    // bytes/s
    ETA        time.Duration
    Log        []string  // 마지막 200줄
    StartedAt, EndedAt time.Time
    Error      string
}
```

- **스토리지 Job은 한 번에 하나만** 실행한다 (전역 잠금). sync 도중 디스크 교체 같은 충돌을 원천 차단한다.
- `snapraid` 출력의 진행률 줄(퍼센트, MB, MB/s, ETA)을 파싱해 `Progress/Speed/ETA` 를 갱신한다. 파서는 실제 출력 샘플로 테스트한다.
- 취소는 `SIGINT` 를 보낸다. SnapRAID는 SIGINT를 받으면 그때까지의 진행을 저장하고 끝나므로, 다음 sync가 이어서 진행된다.
- Job 기록은 `/mnt/user/system/jobs.json` 에 최근 50개만 남긴다 (재부팅 후 "마지막 sync 결과" 표시용). USB 수명 때문에 부팅 USB 에는 쓰지 않는다. 어레이가 내려가 있는 동안의 기록은 RAM 에만 있다가 어레이가 시작되면 합쳐서 저장한다.
- UI 전달은 지금처럼 폴링으로 시작하고, 나중에 WebSocket/SSE로 바꾼다.

**자동 sync 보호 장치:** 예약된 sync 전에 `snapraid diff` 를 돌려 삭제된 파일이 `max_deleted_before_sync` 를 넘으면 sync를 **하지 않고** 알림을 보낸다. 디스크가 빠졌거나 실수로 대량 삭제했을 때 패리티까지 그 상태로 덮어써서 복구 수단을 잃는 사고를 막는다. 사용자가 UI에서 확인하면 그때 sync 한다.

---

## 7. 주요 흐름

### 7.1 기존 디스크 가져오기 (`import_array`)

> **구현됨 (VM 에서 확인):** op 이름은 `import`, 어레이가 없는 `host` 백엔드가 제공한다. 검사(시스템 디스크·파티션 1·xfs/ext4/btrfs·다른 마운트·패리티 ≥ 가장 큰 데이터·USB 쓰기 가능) → `config.Save`(새 파일 → fsync → `.bak` → 교체) → 종료 코드 75 로 재시작 → systemd 가 SnapRAID 백엔드로 다시 띄움. VM 에서 예전 SnapRAID 디스크를 포맷 없이 가져와, 재시작 후 기존 content 파일로 바로 증분 sync 가 되는 것을 확인했다.
이미 SnapRAID나 다른 NAS(예: Unraid의 XFS 디스크)를 쓰던 사람이 **포맷 없이** 넘어오는 경로. 커뮤니티 확산에 가장 중요하다.

1. 디스크 탐색 → 파일시스템이 있는 디스크를 후보로 표시
2. 사용자가 역할 지정 (패리티로 쓸 디스크는 "패리티 재생성 필요" 경고)
3. 계획: 마운트만 하고 포맷 없음 → 첫 sync Job (전체 패리티 계산, 오래 걸림)

### 7.2 디스크 교체
1. 고장 감지: 디스크 누락 또는 SMART 실패 → 헤더 Error, 해당 슬롯 `missing/failed`
2. 어레이는 **나머지 디스크로 계속 동작** (mergerfs는 남은 디스크만으로 풀을 구성). 고장 디스크의 파일만 안 보인다.
3. 사용자가 새 디스크 꽂음 → 교체 마법사 → `replace_disk` 계획 (새 디스크 삭제 확인)
4. Job: 포맷 → 마운트 → `snapraid fix -d disk2` → `snapraid check -d disk2` → sync

> **구현됨 (VM 에서 확인):** 두 부분으로 나눈다.
> - `replace` 계획 (`{"slot", "id", "filesystem"}`): 새 디스크 포맷 → 설정에서 슬롯의 ID 교체 + `rebuild: [disk2]` 표시 → 저장 → 재시작. 거부 조건: 패리티 없음, 예전 디스크가 아직 연결됨(복사 방식 업그레이드는 나중에), 없거나 복구 중인 디스크 수 > 패리티 수, 새 디스크가 시스템·마운트됨·멤버, 데이터면 패리티보다 큼 또는 SnapRAID 기록상 사용량(+1 GB)보다 작음, 패리티면 가장 큰 데이터보다 작음.
> - 복구 Job (`rebuild`): 재시작 후 어레이가 올라오면 **자동으로** 시작. `snapraid fix -d <이름>` (패리티는 SnapRAID 이름 `parity`, `2-parity` …) → 데이터면 `check -d` → 표시 해제(USB 저장) → 풀에 다시 연결. 실패·취소·전원 차단이면 표시가 USB 에 남아 다음 시작 때 이어서 실행 (fix 는 이미 맞는 파일을 건너뜀). 대시보드에 "복구 다시 시작" 버튼.
> - 복구가 끝날 때까지: 데이터 디스크는 **풀에서 뺌** (반쯤 복구된 파일을 보여주거나 새 파일이 섞이지 않게), 동기화·검사는 **강제 동기화까지 거부** (빈 디스크를 패리티에 써서 복구 수단을 잃는 사고 방지), 디스크 추가 거부.
> - **VM 에서 배운 것:**
>   - 첫 시도에서 300 MB 파일 하나가 "unrecoverable" 이었다. 원인은 freeRaid 자신의 `system/jobs.json`: 다른 디스크에 있고 sync Job 이 끝날 때 다시 쓰여, 같은 패리티 블록을 쓰는 disk2 파일을 되살릴 수 없게 됐다 → `snapraid.conf` 에 항상 `exclude /system/` (SnapRAID 패리티는 파일 단위라 제외한 파일은 패리티에 영향 없음). 같은 이유로 **동기화 이후에 바뀐 파일은 다른 디스크의 복구도 망칠 수 있다** — 사용자 안내에 넣을 것
>   - fix 는 일부 파일을 되살리지 못하면 exit 1 ("unrecoverable 파일" 줄). 다시 해도 같으므로 표시를 지우고 마무리하며, 잃은 파일 목록을 Job 오류로 보여준다
>   - 교체 후 diff/status 가 "UUID is changed for disks: 'disk2'" 를 `WARNING!` 으로 낸다 → 안내일 뿐이므로 보호장치에서 제외 (안 그러면 복구 뒤 sync 가 막힘)
>   - fix 는 파일 시각(mtime)까지 되살린다. 복구 직후 diff 에 변경 39개가 보였고 이어진 sync 로 정리됨
>   - 디스크가 빠진 채 재부팅하면 복구 Job 을 시작하지 않고 대기 (모든 디스크가 있어야 함)

### 7.3 부팅 시 시작
전체 부팅 순서는 [design-os-image.md §3](design-os-image.md) 참고. 어레이 부분은 다음과 같다.

1. USB 의 `freeraid.yaml` 검증 (깨졌으면 `.bak` 사용, 알림)
2. 디스크 탐색 결과와 by-id 대조
3. 누락 디스크가 있으면 어레이를 **degraded** 로 시작하고 알림
4. RAM 의 `/etc` 에 `snapraid.conf`, mount 유닛 생성
5. 디스크 마운트 → mergerfs 풀 마운트
6. `/mnt/user/system/` 준비 (작업 기록·로그 이어 쓰기)
7. Docker → VM 시작 (어레이 경로를 쓰므로 반드시 이 다음)

---

## 8. 코드 구조

```
internal/storage/
  storage.go              Backend (+ Planner, Jobs 인터페이스 추가)
  discovery/              (기존) lsblk + smartctl
  snapraid/
    backend.go            Backend 구현: Disks/Array = discovery + 설정 + 캐시된 status
    config.go             freeraid.yaml 의 storage.snapraid 섹션, 검증
    render.go             snapraid.conf / mount 유닛 생성 (순수 함수)
    planner.go            Op → Plan, 안전 규칙
    apply.go              Plan → 명령 순서
    parse.go              snapraid status/diff/진행률 출력 파서
  jobs/
    runner.go             단일 실행 잠금, 진행률, 취소, 기록
  sysexec/
    exec.go               명령 실행 추상화 (허용 목록)
```

```go
// 기존 Backend 는 읽기 전용으로 유지하고, 변경 가능한 백엔드만 추가 구현한다.
type Planner interface {
    Plan(ctx context.Context, req PlanRequest) (Plan, error)
    Apply(ctx context.Context, planID string, confirm Confirmation) (jobID string, err error)
}
```

### 명령 실행 추상화 (`sysexec`)
- 디스크를 건드리는 모든 명령(`sgdisk`, `mkfs.xfs`, `mkfs.ext4`, `mount`, `umount`, `snapraid`, `systemctl`)은 이 패키지를 통해서만 실행한다.
- **허용 목록** 밖의 명령은 실행 자체가 불가능하다.
- 실행 직전에 대상 장치가 시스템 디스크가 아닌지 **한 번 더** 확인한다 (플래너 검사와 이중 방어).
- 테스트에서는 가짜 실행기가 명령을 기록만 한다. "이 계획을 실행하면 정확히 이 명령들이 이 순서로 나간다"를 단위 테스트로 검증할 수 있다.

---

## 9. API 추가

| 메서드 | 경로 | 설명 |
|---|---|---|
| POST | `/api/v1/storage/plans` | 계획 생성 (읽기만, 안전) |
| GET | `/api/v1/storage/plans/{id}` | 계획 다시 보기 |
| POST | `/api/v1/storage/plans/{id}/apply` | 확인 값과 함께 실행 → Job ID |
| POST | `/api/v1/storage/sync`, `/scrub` | 바로 Job 실행 |
| GET | `/api/v1/jobs`, `/api/v1/jobs/{id}` | 진행률·로그 |
| POST | `/api/v1/jobs/{id}/cancel` | 취소 |
| POST | `/api/v1/storage/refresh` | diff/status 즉시 갱신 (디스크를 깨울 수 있음을 UI에서 안내) |

**인증이 없는 상태에서는 변경 API를 열지 않는다.** Phase 2의 웹 UI 인증이 들어오기 전까지는 `127.0.0.1` 에서만 받거나, 설정 플래그로 명시적으로 켰을 때만 동작하게 한다.

---

## 10. 테스트 전략

| 단계 | 방법 | 확인하는 것 |
|---|---|---|
| 단위 | 골든 파일 | `render.go` 가 만드는 `snapraid.conf`, mount 유닛 |
| 단위 | 실제 출력 샘플 | `status`, `diff`, 진행률 파서 |
| 단위 | 가짜 실행기 | 계획 → 명령 순서, 시스템 디스크 거부, Fingerprint 불일치 거부 |
| 통합 | QEMU VM + 가상 디스크 5개 (크기 제각각) | 생성 → 파일 쓰기 → sync → 디스크 하나 지우기 → fix 로 복구 → 파일 체크섬 일치 |
| 수동 | 실제 하드웨어 | 스핀다운 중 상태 조회가 디스크를 깨우지 않는지, 실제 SMART |

통합 테스트 시나리오는 스크립트로 만들어 `make test-vm` 으로 반복 실행한다.

---

## 11. 구현 순서

1. **읽기 전용 연결:** 손으로 구성한 SnapRAID 어레이(VM)를 `snapraid` 백엔드가 읽어서 대시보드에 보여 줌 — `config.go`, `render.go`(검증용), `parse.go`, `backend.go`
   - **구현됨 (VM 에서 확인):** 설정 검증, `snapraid.conf`·마운트 유닛 생성, 부팅 시 자동 시작(마운트만, 포맷·sync 없음), 빠진 디스크는 건너뛰고 degraded, status/diff 파싱, 마지막 동기화(content 파일 시각), 갱신 API. 명령은 `internal/sysexec` 허용 목록(`snapraid`, `systemctl`)으로만 실행
   - **VM 에서 배운 것:**
     - mergerfs 를 셸에서 띄우면 그 세션이 끝날 때 함께 종료된다 → 풀은 반드시 systemd mount 유닛
     - SnapRAID 자체도 위험한 sync 를 막는다: 디스크의 기존 파일이 전부 사라졌으면 `diff` 가 경고하고 `sync` 는 `--force-empty` 없이는 거부한다. freeRaid 는 이 경고를 문제 목록에 올리고 "보호 중" 표시를 끈다
     - 데이터 디스크가 빠져도 `snapraid status` 는 동작하고(content 파일만 읽음) 빠진 디스크의 파일 수까지 알려 준다. `diff` 만 실패한다(exit 1, "Error accessing 'disk' ...") → status 는 항상 저장, 디스크가 빠졌으면 diff 를 건너뛰고 "확인 불가" 사유 표시, 빠진 디스크 안내에 "파일 N개, 교체하면 복구 가능" 추가 (구현됨, VM 확인)
2. **Job:** sync / scrub 실행·진행률·취소, 하단 상태 바 연동, 자동 sync 보호 장치
   - **구현됨 (VM 에서 확인):** `internal/jobs`(한 번에 하나, 기록 50개를 `/mnt/user/system/jobs.json` 에), `sysexec.Stream`(줄 단위 출력, 취소 시 SIGINT), cron 스케줄(기본 매일 03:00 sync, 일요일 05:00 scrub 8%), sync 보호장치(SnapRAID 경고·status 경고·삭제 50개 초과 시 거부, 확인 후 `--force-empty`), 변경 API 는 로그인 전까지 localhost 전용(`server.allow_remote_changes` 로 해제)
   - **VM 에서 배운 것:**
     - 중단된 sync 의 실제 문구는 "WARNING! The array is NOT fully synced." / "You have a sync in progress at 79%." 이고, 이때 `diff` 는 "변경 없음"이다(중단 시점 목록이 저장됨). status 를 읽지 않으면 "보호 중"으로 오판한다
     - SIGINT 로 취소하면 SnapRAID 는 상태를 저장하고 끝나며, 다음 sync 가 이어서 완료한다
     - sync 직후 전원이 끊기면 content 파일 두 개의 크기가 달라지는 경고가 나올 수 있다 → 보호장치가 sync 를 막고 사용자 확인을 받는다
     - mergerfs(FUSE) 위 파일은 디렉터리 fsync 가 실제 디스크까지 가지 않는다 → 작업 기록 저장 뒤 전역 `sync()`
     - 빠른 가상 디스크에서는 SnapRAID 가 속도·ETA 를 출력하지 않아, 그 형식은 아직 실물 디스크로 확인하지 못했다
     - content 파일이 있는 데이터 디스크가 가득 차면 sync 가 실패한다 ("Error writing the content file … No space left on device"). mergerfs `minfreespace` 는 풀을 통한 쓰기만 막으므로 디스크에 직접 쓰면 그대로 찬다 → content 파일 디스크의 여유 공간 경고와, 생성 시 여유 공간 기준 배치가 필요 (로드맵)
3. **가져오기:** `import_array` 계획 (포맷 없음 → 위험이 가장 낮은 첫 변경 작업)
4. **생성:** `create_array` (포맷 포함), 삭제 확인 UI
   - **구현됨 (VM 에서 확인):** op 이름 `create`(`host` 백엔드). 계획에서 시스템·마운트·크기를 검사하고 선택한 디스크 전부를 `Destroys` 로 표시, 실행 직전 디스크를 다시 검사해 하나라도 걸리면 아무것도 건드리지 않고 중단. 명령은 by-id 경로로 `wipefs --all` → `sgdisk --zap-all` → GPT 파티션 1개(이름 FR-…) → `udevadm settle` → 패리티 `mkfs.ext4 -m 0 -T largefile4`, 데이터 `mkfs.xfs`(또는 ext4/btrfs). 이후 설정 저장 → 재시작
   - **VM 에서 배운 것:** 새 어레이에서는 SnapRAID 가 "Content file … not found … No content file found. Assuming empty." 와 "Free space info will be valid after the first sync." 를 `WARNING!` 으로 낸다 → 처음에 보호장치가 첫 sync 를 막았다. content 파일이 하나도 없을 때만 정상으로 보고, 일부만 없으면 계속 경고하도록 구분
5. **교체:** `replace_disk` + 마법사 UI — 구현 (§7.2)
6. **추가:** `add_data_disk`, `add_parity_disk`
   - **구현됨 (VM 에서 확인):** op 이름 `add-disk` (`{"id", "role": "parity|data", "filesystem"}`). 검사: 디스크 존재·시스템 아님·마운트 안 됨·이미 멤버 아님, 패리티는 가장 큰 데이터 디스크 이상, 데이터는 가장 작은 패리티 이하. 다음 빈 슬롯(parityN/diskN)에 포맷 → 설정 저장 → 재시작. 디스크 1개(패리티 없음)로 시작한 어레이도 이 방법으로 패리티를 추가한다
   - **패리티 없는 어레이:** 패리티 0개 허용. snapraid.conf 를 만들지 않고 SnapRAID 명령·예약 작업도 실행하지 않으며, 화면에 "보호되지 않음" 표시
   - **VM 에서 배운 것:**
     - 패리티 1 + 데이터 1 에서 SnapRAID 가 "You must have at least 2 'content' files in different disks." 로 거부 → 데이터 디스크가 모자라면 패리티 디스크에도 content 사본을 둔다
     - 이미 마운트된 유닛에 `systemctl start` 는 아무 일도 하지 않아, 디스크를 추가해도 풀이 예전 디스크만 썼다 → 내용이 바뀐 마운트 유닛은 `systemctl restart` 로 다시 마운트
     - `min_free: 50G` 기본값이면 50 GB 보다 작은 디스크로 된 풀에는 파일을 하나도 쓸 수 없다 (ENOSPC) → 기본값을 mergerfs 기본값인 4G 로 낮추고, 모든 데이터 디스크가 기준 미만이면 문제로 표시

1단계는 2번(VM 테스트 환경)이 먼저 필요하다.

---

## 12. 결정 사항

| # | 질문 | 결정 |
|---|---|---|
| Q1 | 데이터 디스크 기본 파일시스템 | XFS (ext4, btrfs 는 선택) |
| Q2 | 풀 경로 | `/mnt/user` |
| Q3 | 새 파일 배치 기본 정책 | `mspmfs` (2026-12 변경, 처음엔 `epmfs`). 폴더가 있는 디스크 중 여유가 가장 큰 곳 — 폴더가 디스크 사이에 덜 흩어짐. `epmfs` 는 폴더가 있는 디스크가 모두 `min_free` 아래로 차면 다른 디스크가 비어 있어도 그 폴더에 쓰기가 실패했다. `mspmfs` 는 그때 상위 폴더로 올라가 다른 디스크에 폴더를 만들고 계속 쓴다 |
| Q4 | 자동 sync 기본 주기, 삭제 보호 임계값 | 매일 03:00, 삭제 50개 초과 시 중단 |
| Q5 | 인증 전 변경 API 노출 방식 | localhost 전용 |
| Q6 | 가져오기(import)를 생성(create)보다 먼저 만들지 | 예 — 포맷이 없어 위험이 낮고, 다른 NAS 사용자 유입에 중요 |
